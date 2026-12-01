package admin2

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"runtime"
	"sync/atomic"

	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/core/command"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/models"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware"
	"github.com/elliotchance/orderedmap/v2"
)

var _ django.AppConfig = (*Admin)(nil)

type appNode struct {
	djangoApp    djangoapps.BaseAppConfig
	app          App
	modelsByType *orderedmap.OrderedMap[string, Model]
	modelsByName map[string]Model
}

type Config struct {
	Templates         *tpl.Config
	Middleware        []middleware.Middleware
	Dependencies      []string
	Commands          []command.Command
	ContextProcessors []func(ctx.ContextWithRequest)
}

type Admin struct {
	cfg   Config
	name  string
	ready atomic.Bool
	apps  *orderedmap.OrderedMap[string, *appNode]
	route *mux.Route
}

func NewAdmin(appName string, baseUrl string, cfg ...Config) *Admin {
	var _cfg = Config{
		Dependencies: []string{"messages"},
	}

	if len(cfg) > 0 {
		_cfg = cfg[0]
	}

	var admin = new(Admin{
		cfg:   _cfg,
		name:  appName,
		apps:  orderedmap.NewOrderedMap[string, *appNode](),
		route: mux.NewRoute(mux.ANY, baseUrl, nil, appName),
	})

	if len(_cfg.Middleware) > 0 {
		admin.route.Use(_cfg.Middleware...)
	}

	admin.route.Use(admin.contextMiddleware)

	for hook := range HooksOf[HookAdminInitialized](ADMIN_INIT) {
		hook(admin)
	}

	return admin
}

func (a *Admin) Name() string {
	return a.name
}

func (a *Admin) Dependencies() []string                     { return a.cfg.Dependencies }
func (a *Admin) Commands() []command.Command                { return a.cfg.Commands }
func (a *Admin) Processors() []func(ctx.ContextWithRequest) { return a.cfg.ContextProcessors }
func (a *Admin) Models() []attrs.Definer                    { return []attrs.Definer{} }

func (a *Admin) Register(app App, configs ...ModelConfig) error {
	a.checkNotReady()

	appName := app.GetName()
	_, ok := a.apps.Get(appName)
	if ok {
		return fmt.Errorf("app %q already registered to %T", app.GetName(), a)
	}

	djangoApp, ok := djangoapps.GetAppForName(appName)
	if !ok {
		return fmt.Errorf("app %q is not registered to djangoapps", app.GetName())
	}

	node := new(appNode{
		app:          app,
		djangoApp:    djangoApp,
		modelsByType: orderedmap.NewOrderedMap[string, Model](),
		modelsByName: make(map[string]Model),
	})

	err := app.OnRegister(a)
	if err != nil {
		return errors.Wrapf(err, "failed to call OnRegister for app %q", appName)
	}

	for hook := range HooksOf[HookAdminAppRegistered](ADMIN_APP_REGISTERED) {
		if err := hook(a, app); err != nil {
			return errors.Wrapf(err, "failed to call APP_REGISTERED hook for app %q", appName)
		}
	}

	for _, cfg := range configs {
		model, err := app.Register(cfg)
		if err != nil {
			return errors.Wrapf(err, "error during onregister: %T", cfg)
		}

		for hook := range HooksOf[HookAdminModelRegistered](ADMIN_MODEL_REGISTERED) {
			err := hook(a, app, model)
			if err != nil {
				return errors.Wrapf(err,
					"failed to call MODEL_REGISTERED hook for app %q and model %q",
					appName, model.GetName(),
				)
			}
		}

		node.modelsByType.Set(model.ContentType().Model(), model)
		node.modelsByName[model.GetName()] = model
	}

	a.apps.Set(appName, node)
	return nil
}

func (a *Admin) Initialize(settings django.Settings) error {
	a.checkNotReady()
	firstInit()
	return nil
}

func (a *Admin) OnReady() error {
	a.checkNotReady()
	return nil
}

func (a *Admin) BuildRouting(root mux.Multiplexer) {
	a.checkNotReady()

	root.AddRoute(a.route)

	for hook := range HooksOf[HookAdminRoute](ADMIN_ROUTE) {
		hook(a, a.route)
	}

	serveHook := func(app *appNode) func(r *http.Request) *http.Request {
		return func(r *http.Request) *http.Request {
			return r.WithContext(
				djangoapps.ContextWithApp(
					r.Context(),
					app.djangoApp,
				),
			)
		}
	}

	for front := a.apps.Front(); front != nil; front = front.Next() {
		front.Value.app.BuildRouting(
			mux.NewNamespace(a.route, mux.NamespaceOptions{
				OnRouteServe: serveHook(front.Value),
			}),
		)
	}
}

func (a *Admin) Templates() *tpl.Config {
	if a.cfg.Templates != nil {
		return a.cfg.Templates
	}

	return &tpl.Config{
		AppName: a.name,
		FS:      tplFS,
		Bases: []string{
			"admin/skeleton.tmpl",
			"admin/messages.tmpl",
			"admin/base.tmpl",
		},
		Matches: filesystem.MatchAnd(
			filesystem.MatchPrefix("admin/"),
			filesystem.MatchOr(
				filesystem.MatchExt(".tmpl"),
			),
		),
		Funcs: a.templateFuncs(),
	}
}

func (a *Admin) checkNotReady() {
	if a.ready.Load() {
		pc, _, _, ok := runtime.Caller(1)
		if !ok {
			panic("adminsite was utilised when ready, could not track origin")
		}

		fun := runtime.FuncForPC(pc)
		if fun == nil {
			panic("adminsite was utilised when ready, could not track origin")
		}

		panic(fmt.Errorf("cannot call %q when *Admin is already loaded", fun.Name()))
	}
}

func (a *Admin) contextMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for hook := range HooksOf[HookAdminRouteContext](ADMIN_ROUTE_CONTEXT) {
			w, r, next = hook(a, w, r, next)
			if w == nil || r == nil || next == nil {
				// assume hook hijacked the route
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func (a *Admin) Check(ctx context.Context, settings django.Settings) []checks.Message {
	var messages = make([]checks.Message, 0)
	var nameRegex = regexp.MustCompile(`^[a-zA-Z0-9_]+$`)
	for head := a.apps.Front(); head != nil; head = head.Next() {

		var appName = head.Value.app.GetName()
		if !nameRegex.MatchString(appName) {
			messages = append(messages, checks.Criticalf(
				"admin.app_name_invalid",
				"App name does not match regex %v", appName,
				"",
				nameRegex,
			))
		}

		_, ok := djangoapps.GetAppForName(appName)
		if !ok {
			messages = append(messages, checks.Criticalf(
				"admin.app_not_registered",
				"App %q is not registered in djangoapps",
				nil, "",
				appName,
			))
		}

		checker, ok := head.Value.app.(checks.Checker)
		if ok {
			messages = append(
				messages,
				checker.Check(ctx)...,
			)
		}

		for front := head.Value.modelsByType.Front(); front != nil; front = front.Next() {
			var implementsSave, implementsDelete = models.ImplementsMethods(front.Value.GetObject())
			if !implementsSave || !implementsDelete {
				messages = append(messages, checks.Warningf(
					"admin.model_not_fully_implemented",
					"Model %q is not fully implemented, canSave: %t, canDelete: %t",
					front.Value.GetObject(),
					"Implement both models.ContextSaver and models.ContextDeleter interfaces to"+
						" avoid issues with saving or deleting instances of this model.",
					front.Value.GetName(), implementsSave, implementsDelete,
				))
			}

			if checker, ok := front.Value.(checks.Checker); ok {
				messages = append(
					messages,
					checker.Check(ctx)...,
				)
			}
		}
	}

	return messages
}
