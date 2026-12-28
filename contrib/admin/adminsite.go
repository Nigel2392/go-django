package admin

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Nigel2392/go-django/contrib/admin/searches"
	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	django "github.com/Nigel2392/go-django/src"
	srccomponents "github.com/Nigel2392/go-django/src/components"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/core/command"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/models"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware"
	"github.com/elliotchance/orderedmap/v2"
)

var _ django.AppConfig = (*Admin)(nil)

type Config struct {
	Templates         *tpl.Config
	Middleware        []middleware.Middleware
	Dependencies      []string
	Commands          []command.Command
	ContextProcessors []func(ctx.ContextWithRequest)
	HomeView          func(*Admin) views.View
	SearchView        func(*Admin) *searches.SearchView
	Authenticate      Authentication
}

type Admin struct {
	cfg         Config
	name        string
	ready       atomic.Bool
	home        views.View
	search      *searches.SearchView
	apps        *orderedmap.OrderedMap[string, *appNode]
	route       *mux.Route
	auth        *auth
	nameRegex   *regexp.Regexp
	djangoApp   *django.Application
	authErrOnce sync.Once
	Redirects   redirects
}

type appNode struct {
	djangoApp    djangoapps.BaseAppConfig
	app          App
	modelsByType *orderedmap.OrderedMap[string, Model]
	modelsByName map[string]Model
}

func NewAdmin(appName string, baseUrl string, cfg ...Config) *Admin {
	var _cfg = Config{
		Dependencies: []string{"messages"},
	}

	if len(cfg) > 0 {
		_cfg = cfg[0]
	}

	var admin = new(Admin{
		cfg:       _cfg,
		name:      appName,
		apps:      orderedmap.NewOrderedMap[string, *appNode](),
		route:     mux.NewRoute(mux.ANY, baseUrl, nil, appName),
		nameRegex: regexp.MustCompile(`^[a-z][a-z0-9_]+$`),
	})

	if _cfg.Authenticate != nil {
		admin.ConfigureAuthentication(_cfg.Authenticate)
	}

	if _cfg.HomeView != nil {
		admin.home = _cfg.HomeView(admin)
	}

	if _cfg.SearchView != nil {
		admin.search = _cfg.SearchView(admin)
	}

	admin.Redirects = redirects{admin: admin}

	if len(_cfg.Middleware) > 0 {
		admin.route.Use(_cfg.Middleware...)
	}

	admin.route.Use(admin.contextMiddleware)

	for hook := range HOOK_ADMIN_INIT.Iter {
		hook(admin)
	}

	return admin
}

func (a *Admin) Route() mux.Multiplexer {
	return a.route
}

func (a *Admin) Name() string {
	return a.name
}

func (a *Admin) ConfigureAuthentication(auth Authentication) {
	a.auth = newAuth(a, auth)
}

func (a *Admin) ensureAuth() {
	if a.auth == nil {
		if def := DefaultAuthentication(); def != nil {
			a.ConfigureAuthentication(def)
		}
	}
}

func (a *Admin) Dependencies() []string                     { return a.cfg.Dependencies }
func (a *Admin) Commands() []command.Command                { return a.cfg.Commands }
func (a *Admin) Processors() []func(ctx.ContextWithRequest) { return a.cfg.ContextProcessors }
func (a *Admin) Models() []attrs.Definer                    { return []attrs.Definer{} }

func (a *Admin) Register(app App, configs ...ModelConfigOrModel) error {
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

	for hook := range HOOK_ADMIN_APP_REGISTERED.Iter {
		if err := hook(a, app); err != nil {
			return errors.Wrapf(err, "failed to call APP_REGISTERED hook for app %q", appName)
		}
	}

	for _, cfg := range configs {
		model, err := app.Register(cfg)
		if err != nil {
			return errors.Wrapf(err, "error during onregister: %T", cfg)
		}

		if reg, ok := model.(OnRegisterModel); ok {
			reg.OnRegister(app)
		}

		for hook := range HOOK_ADMIN_MODEL_REGISTERED.Iter {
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

	if settings != nil {
		a.djangoApp = settings.App()
	}

	a.authErrOnce.Do(func() {
		autherrors.OnAuthenticationError(func(w http.ResponseWriter, r *http.Request, app *django.Application, authError *autherrors.AuthenticationError) (written bool) {
			if a.djangoApp != nil && app != nil && app != a.djangoApp {
				return false
			}

			var path = strings.Trim(r.URL.Path, "/")
			var _, matched, _ = a.route.Match(mux.ANY, path)
			if !matched {
				return false
			}

			var redirectURL, err = a.ReverseErr("login")
			if err != nil {
				return false
			}

			var nextURL = authError.NextURL
			if nextURL != "" {
				redirectURL = fmt.Sprintf(
					"%s?_next=%s",
					redirectURL,
					url.QueryEscape(nextURL),
				)
			}

			http.Redirect(w, r, redirectURL, http.StatusFound)
			return true
		})
	})

	return nil
}

func (a *Admin) OnReady() error {
	a.checkNotReady()

	firstInit()

	a.ensureAuth()

	if a.auth == nil {
		return fmt.Errorf(
			"Admin.OnReady: auth was not set with myAdmin.ConfigureAuthentication(...)",
		)
	}

	for front := a.apps.Front(); front != nil; front = front.Next() {
		if err := front.Value.app.OnReady(a); err != nil {
			return errors.Wrapf(err, "failed to call OnReady for app %q", front.Value.app.GetName())
		}
	}

	a.ready.Store(true)
	return nil
}

func (a *Admin) BuildRouting(root mux.Multiplexer) {
	a.checkNotReady()

	a.ensureAuth()

	root.AddRoute(a.route)

	if a.auth != nil {
		// First initialize routes which do not require authentication
		a.route.Get(
			"login/", http.HandlerFunc(a.auth.LogInHandler),
			"login", // <name>:login
		)
		a.route.Post(
			"login/", http.HandlerFunc(a.auth.LogInHandler),
			"login", // <name>:login
		)

		// logout views
		a.route.Get(
			"logout/", http.HandlerFunc(a.auth.LogoutHandler),
			"logout", // <name>:logout
		)
		a.route.Post(
			"logout/", http.HandlerFunc(a.auth.LogoutHandler),
			"logout", // <name>:logout
		)

		// re-login (permission error)
		a.route.Get(
			"relogin/", http.HandlerFunc(a.auth.ReLogInHandler),
			"relogin", // <name>:relogin
		)

		if _, ok := reflect.TypeOf(a.auth.Authentication).MethodByName("BuildRouting"); ok {
			if err := httputils.BuildRouting(a.route, a.auth.Authentication, a); err != nil {
				panic(fmt.Errorf("failed to build auth routes for %T: %w", a.auth.Authentication, err))
			}
		}

		for hook := range HOOK_ADMIN_AUTH_ROUTE.Iter {
			if builders := hook(a); builders != nil {
				if err := httputils.BuildRouting(a.route, builders, a); err != nil {
					panic(fmt.Errorf("failed to build auth routes from HOOK_ADMIN_AUTH_ROUTE: %w", err))
				}
			}
		}

		// Add authentication/administrator middleware to all subsequent routes added
		a.route.Use(
			a.auth.authenticatedMiddleware,
		)
	}

	if a.home != nil {
		a.route.Get(
			"", views.Serve(a.home), "home",
		)
	}

	if a.search != nil {
		a.route.Get(
			"search/", views.Serve(a.search),
			"search", // <name>:search
		)
	}

	for hook := range HOOK_ADMIN_ROUTE.Iter {
		hook(a, a.route)
	}

	serveHook := func(app *appNode) func(r *http.Request) *http.Request {
		return func(r *http.Request) *http.Request {
			ctx := djangoapps.ContextWithApp(
				r.Context(),
				app.djangoApp,
			)

			ctx = contextWith(ctx, contextKeyAdmin, a)

			return r.WithContext(ctx)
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
	funcs := a.templateFuncs()
	funcs["getCookie"] = func(string) string {
		return ""
	}
	funcs["templ"] = func(obj any) (html template.HTML, err error) {
		defer func() {
			if r := recover(); r != nil {
				panic(fmt.Sprintf("panic during rendering of `templ.Component`: %v\n%s", r, string(debug.Stack())))
			}
		}()

		var buf = new(bytes.Buffer)
		switch v := obj.(type) {
		case srccomponents.Component:
			err = v.Render(context.Background(), buf)
		case func(ctx context.Context, w io.Writer) error:
			err = v(context.Background(), buf)
		}
		return template.HTML(buf.String()), err
	}

	baseCfg := &tpl.Config{
		AppName: a.name,
		FS:      tplFS,
		Bases: []string{
			"admin/skeleton.tmpl",
			"admin/messages.tmpl",
			"admin/base.tmpl",
		},
		Matches: filesystem.MatchAnd(
			filesystem.MatchPrefix("admin/"),
			filesystem.MatchExt(".tmpl"),
		),
		Funcs: funcs,
		RequestFuncs: func(r *http.Request) template.FuncMap {
			return template.FuncMap{
				"getCookie": func(name string) string {
					var cookie, err = r.Cookie(name)
					if err != nil {
						return ""
					}
					return cookie.Value
				},
				"templ": func(obj any) (html template.HTML, err error) {
					defer func() {
						if r := recover(); r != nil {
							panic(fmt.Sprintf("panic during rendering of `templ.Component`: %v\n%s", r, string(debug.Stack())))
						}
					}()

					var buf = new(bytes.Buffer)
					switch v := obj.(type) {
					case srccomponents.Component:
						err = v.Render(r.Context(), buf)
					case func(ctx context.Context, w io.Writer) error:
						err = v(r.Context(), buf)
					}
					return template.HTML(buf.String()), err
				},
			}
		},
	}

	if a.cfg.Templates != nil {
		baseCfg = tpl.MergeConfig(baseCfg, a.cfg.Templates)
		baseCfg.AppName = a.name
	}

	if baseCfg.RequestFuncs != nil {
		tpl.RequestFuncs(baseCfg.RequestFuncs)
	}

	return baseCfg
}

func (a *Admin) SearchableModels(r *http.Request) []*searches.SearchOptions {
	var search = make([]*searches.SearchOptions, 0)
	for front := a.apps.Front(); front != nil; front = front.Next() {
		for head := front.Value.modelsByType.Front(); head != nil; head = head.Next() {
			searchable, ok := head.Value.(SearchableModel)
			if !ok {
				continue
			}

			// Exclude models the current user lacks list permission for via the model's PermissionTester so search does not leak unauthorized models.
			if !head.Value.PermissionTester().HasPermission(r, PERM_VIEW_LIST) {
				continue
			}

			opts := searchable.SearchOptions(r)
			if opts == nil {
				continue
			}

			if !opts.CanSearch(r) {
				continue
			}

			search = append(search, opts)
		}
	}

	return search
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
		// Attach the Admin instance to request context so downstream routes and hooks resolve the active admin site.
		r = r.WithContext(contextWith(r.Context(), contextKeyAdmin, a))
		for hook := range HOOK_ADMIN_ROUTE_CONTEXT.Iter {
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
	for head := a.apps.Front(); head != nil; head = head.Next() {

		var appName = head.Value.app.GetName()
		if !a.nameRegex.MatchString(appName) {
			messages = append(messages, checks.Criticalf(
				fmt.Sprintf("%s.app_name_invalid", a.name),
				"App name does not match regex %v", appName,
				"",
				a.nameRegex,
			))
		}

		_, ok := djangoapps.GetAppForName(appName)
		if !ok {
			messages = append(messages, checks.Criticalf(
				fmt.Sprintf("%s.app_not_registered", a.name),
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

			var modelName = front.Value.GetName()
			if !a.nameRegex.MatchString(modelName) {
				messages = append(messages, checks.Criticalf(
					fmt.Sprintf("%s.model_name_invalid", a.name),
					"Model name does not match regex %v", modelName,
					"",
					a.nameRegex,
				))
			}

			var implementsSave, implementsDelete = models.ImplementsMethods(front.Value.GetObject())
			if !implementsSave || !implementsDelete {
				messages = append(messages, checks.Warningf(
					fmt.Sprintf("%s.model_not_fully_implemented", a.name),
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

	for hook := range HOOK_ADMIN_CHECK.Iter {
		messages = append(messages, hook(a)...)
	}

	return messages
}
