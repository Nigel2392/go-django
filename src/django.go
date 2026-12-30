package django

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	goErrs "errors"

	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	"github.com/Nigel2392/go-django/src/components"
	core "github.com/Nigel2392/go-django/src/core"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/core/command"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles/mhttp"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	utils_text "github.com/Nigel2392/go-django/src/utils/text"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/hosts"
	"github.com/Nigel2392/mux/v2/middleware"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/justinas/nosurf"
	"github.com/pkg/errors"
)

type (
	Locale       = string
	Untranslated = string
	Translation  = string
)

// AppConfig is the interface that must be implemented by all Django applications.
//
// The AppConfig interface is used to define the structure of a Django application.
//
// It can be used to define routes, middleware, templates, and other options / handlers.
//
// The implementation of this interface can be found in [./src/apps/apps.go].
type AppConfig interface {
	djangoapps.BaseAppConfig

	// Models is used to define the models for the app.
	//
	// These models can then be used throughout the go-django application.
	Models() []attrs.Definer

	// Check is used to check the application for any issues.
	Check(ctx context.Context, settings Settings) []checks.Message

	// Initialize your application.
	//
	// This can be used to retrieve variables / objects from settings (like a database).
	//
	// Generally we recommend you use this method for your applications
	// as opposed to doing stuff in toplevel init().
	//
	// Depending on the order of the registered applications, apps can depend on one- another.
	//
	// For example, this is used internally for authentication.
	//
	// I.E.: The 'sessions' app must always be registered before 'auth' in order for the auth app to work.
	Initialize(settings Settings) error
}

type appsStruct struct{}

func (a appsStruct) Len() int {
	return djangoapps.Count()
}

func (a appsStruct) Keys(yield func(string) bool) {
	djangoapps.Keys(yield)
}

func (a appsStruct) Iter(yield func(string, AppConfig) bool) {
	for appName, app := range djangoapps.Apps {
		if !yield(appName, app.(AppConfig)) {
			break
		}
	}
}

// The global application struct.
//
// This is a singleton object.
//
// It can only be configured once, any calls to the
// initialization function will return the old instance.
//
// This allows for any registered application to freely call the initializer function
// to work with the application instance.
//
// The application object should only be initialized once by calling `(*Application).Initialize()`
type Application struct {
	Settings    Settings
	Apps        appsStruct
	apps        []func() (AppConfig, error)
	Mux         *mux.Mux
	Log         logger.Log
	Commands    command.Registry
	models      map[reflect.Type]string
	flags       AppFlag
	quitter     func() error
	initialized *atomic.Bool
}

type Option func(*Application) error
type AppFlag uint64

var (
	Global         *Application
	AppInstalled   = Global.AppInstalled
	Reverse        = Global.Reverse
	ReverseContext = Global.ReverseContext
	Static         = Global.Static
	Media          = Global.Media
	Task           = Global.Task
)

const (
	FlagSkipDepsCheck AppFlag = 1 << iota
	FlagSkipCmds
	FlagSkipChecks
)

func GetApp[T AppConfig](name string) T {
	var app, ok = djangoapps.GetAppForName(name)
	assert.True(ok, "App %s not found", name)
	a, ok := app.(T)
	assert.True(ok, "Invalid app type: %T", app)
	return a
}

func GetAppForModel(model attrs.Definer) (AppConfig, bool) {
	var app, ok = djangoapps.GetAppForModel(model)
	if !ok {
		return nil, false
	}

	return app.(AppConfig), true
}

func GetIP(r *http.Request) string {
	return hosts.GetIP(
		r, djangoapps.CONFIG.Get(
			APPVAR_REQUESTS_PROXIED,
			false,
		),
	)
}

func App(opts ...Option) *Application {
	if Global == nil {
		djangoapps.ResetRegistry()
		Global = &Application{
			apps: make([]func() (AppConfig, error), 0),
			Mux:  mux.New(),
			Commands: command.NewRegistry(
				"django",
				flag.ContinueOnError,
			),
			initialized: new(atomic.Bool),
			models:      make(map[reflect.Type]string),
		}

		AppInstalled = Global.AppInstalled
		Reverse = Global.Reverse
		ReverseContext = Global.ReverseContext
		Static = Global.Static
		Media = Global.Media
		Task = Global.Task
	}

	for i, opt := range opts {
		if opt == nil {
			continue
		}

		if err := opt(Global); err != nil {
			assert.Fail("Error initializing django application %d: %s", i, err)
		}
	}

	djangoapps.CONFIG.ApplicationSettings = Global.Settings

	return Global
}

func (a *Application) App(name string) AppConfig {
	var app, ok = djangoapps.GetAppForName(name)
	assert.True(ok, "App %s not found", name)
	return app.(AppConfig)
}

// Config returns the value of the key from the settings
// Shortcut for Application.Settings.Get(key)
func (a *Application) Config(key string) interface{} {
	return djangoapps.CONFIG.Get[interface{}](key)
}

func (a *Application) newAppRegisterFunc(appType any) func() (AppConfig, error) {
	return func() (app AppConfig, err error) {
		switch v := appType.(type) {
		case AppConfig:
			app = v
		case func() AppConfig:
			app = v()

		case func() (AppConfig, error):
			app, err = v()

		default:
			var rVal = reflect.ValueOf(appType)

			assert.True(rVal.Kind() == reflect.Func, "Invalid type")

			assert.True(
				rVal.Type().NumIn() == 0 || rVal.Type().NumIn() == 1 && rVal.Type().In(0).IsVariadic(),
				"Invalid type, must be variadic func(...args) AppConfig or func() AppConfig",
			)

			var retValList = rVal.Call(nil)

			var (
				appVal any
				err    error
			)
			switch len(retValList) {
			case 2:
				appVal = retValList[0].Interface()
				err, _ = retValList[1].Interface().(error)
			case 1:
				appVal = retValList[0].Interface()
			}

			if err != nil {
				return nil, err
			}

			var ok bool
			app, ok = appVal.(AppConfig)
			assert.True(ok, "Invalid return type: %T", appVal)
		}

		var appName = app.Name()
		assert.Truthy(appName, "App name cannot be empty")

		var _, ok = djangoapps.GetAppForName(appName)
		assert.False(ok, "App %s already registered", appName)

		return app, err
	}
}

func (a *Application) Register(apps ...any) {
	for _, appType := range apps {
		a.apps = append(a.apps, a.newAppRegisterFunc(appType))
	}
}

func (a *Application) ServerError(err error, w http.ResponseWriter, r *http.Request) {
	if r != nil {
		if _, ok := ctx.RequestInfoFromContext(r.Context()); !ok {
			r, _ = attachRequestInfo(r, GetIP(r))
		}
	}
	var serverError = except.GetServerError(err)
	if serverError == nil {
		a.veryBadServerError(err, w, r)
		return
	}

	a.Log.Errorf(r.Context(),
		"Error serving request (%d: %s) %s",
		serverError.StatusCode(),
		utils_text.Trunc(r.URL.String(), 75),
		serverError.UserMessage(),
	)

	a.handleErrorCodePure(w, r, serverError)
}

func (a *Application) veryBadServerError(err error, w http.ResponseWriter, r *http.Request) {
	a.Log.Errorf(r.Context(),
		"An unexpected error occurred: %s (%s)", err, r.URL.String())
	http.Error(w, "An unexpected error occurred", http.StatusInternalServerError)
}

func (a *Application) handleErrorCodePure(w http.ResponseWriter, r *http.Request, err except.ServerError) {
	var (
		code    = err.StatusCode()
		message = err.UserMessage()
	)

	assert.False(code == 0, "code cannot be 0")

	var handler, ok = a.Settings.Get(APPVAR_ErrorCode(code))
	if handler != nil && ok {
		handler.(func(http.ResponseWriter, *http.Request, except.ServerError))(w, r, err)
		return
	}

	var markedWriter = &markedResponseWriter{
		ResponseWriter: w,
	}

	for hook := range HOOK_SERVER_ERROR.GetIter {
		hook(markedWriter, r, a, err)
	}

	if !markedWriter.wasWritten {
		http.Error(w, message, int(code))
	}
}

func (a *Application) Reverse(name string, args ...any) string {
	return a.ReverseContext(context.Background(), name, args...)
}

func (a *Application) ReverseContext(ctx context.Context, name string, args ...any) string {
	var rt, err = a.Mux.ReverseContext(ctx, name, args...)

	if err != nil {
		assert.Fail("Error reversing URL %s: %s", name, err)
	}

	if len(rt) == 0 {
		assert.Fail("Reversed URL is empty for route %q", name)
	}

	return rt
}

func (a *Application) staticURL() string {
	var staticURL = []byte(
		djangoapps.CONFIG.Get(
			APPVAR_STATIC_URL,
			"/static/",
		),
	)
	if staticURL[len(staticURL)-1] != '/' {
		staticURL = append(staticURL, '/')
	}
	return string(staticURL)
}

func (a *Application) mediaURL() string {
	var mediaURL = []byte(
		djangoapps.CONFIG.Get(
			APPVAR_MEDIA_URL,
			"/media/",
		),
	)
	if mediaURL[len(mediaURL)-1] != '/' {
		mediaURL = append(mediaURL, '/')
	}
	return string(mediaURL)
}

func (a *Application) urlFunc(path string, fn func() string) string {
	var u, err = url.Parse(path)
	if err != nil {
		panic(errors.Wrapf(err, "Invalid static URL path '%s'", path))
	}

	if u.Scheme != "" || u.Host != "" {
		return path
	}

	if strings.HasPrefix(path, "/") {
		return path
	}

	var staticUrl = fn()
	return fmt.Sprintf("%s%s", staticUrl, path)
}

func (a *Application) Static(path string) string {
	return a.urlFunc(path, a.staticURL)
}

func (a *Application) Media(path string) string {
	return a.urlFunc(path, a.mediaURL)
}

func (a *Application) Task(description string, fn func(*Application) error) error {
	var (
		startTime = time.Now()
		w         = a.Log.NameSpace("Task")
	)

	w.Infof(context.Background(),

		"Starting task: %s", description)

	var (
		err       = fn(a)
		timeTaken = time.Since(startTime)
	)
	if err != nil {
		w.Errorf(context.Background(),

			"Task failed: %s (%s)", description, timeTaken)
	} else {
		w.Infof(context.Background(),

			"Task completed: %s (%s)", description, timeTaken)
	}

	return err
}

func (a *Application) AppInstalled(name string) bool {
	_, ok := djangoapps.GetAppForName(name)
	return ok
}

func (a *Application) Flagged(flag AppFlag) bool {
	return (a.flags & flag) != 0
}

func chainMessages(ctx context.Context, sort bool, messages ...[]checks.Message) ([]checks.Message, int) {
	if len(messages) == 0 {
		return []checks.Message{}, 0
	}

	var totalLen = 0
	for _, msgs := range messages {
		totalLen += len(msgs)
	}

	var (
		offset       = 0
		allMessages  = make([]checks.Message, totalLen)
		seriousCount = 0
	)

	for _, msgs := range messages {

		copy(allMessages[offset:], msgs)
		offset += len(msgs)

		for _, msg := range msgs {
			if msg.IsSerious() && !msg.Silenced(ctx) {
				seriousCount++
			}
		}
	}

	if sort {
		slices.SortStableFunc(allMessages, func(a, b checks.Message) int {
			if a.Type > b.Type {
				return 1
			}
			if a.Type < b.Type {
				return -1
			}
			//switch {
			//case a.Hint == "" && b.Hint != "":
			//	return -1
			//case a.Hint != "" && b.Hint == "":
			//	return 1
			//}
			return strings.Compare(b.ID, a.ID)
		})
	}

	return allMessages, seriousCount
}

func (a *Application) logCheckMessages(ctx context.Context, whenChecks string, msgs ...[]checks.Message) (loggedSerious bool) {
	var messages, seriousCount = chainMessages(
		ctx, true, msgs...,
	)

	if seriousCount > 0 {
		a.Log.Errorf(ctx,

			"%s have failed and %d %q error(s) were found",
			whenChecks, seriousCount, checks.SERIOUS_TYPE,
		)
	}

	for _, msg := range messages {
		if !msg.Silenced(ctx) {
			a.Log.Log(ctx,

				msg.Type, msg.String(ctx))
		}
	}

	return seriousCount > 0
}

func (a *Application) Initialize() error {

	if a.initialized.Load() {
		return nil
	}

	if err := assert.False(a.Settings == nil, "Settings cannot be nil"); err != nil {
		return err
	}

	if a.Log == nil {
		var (
			level   = djangoapps.CONFIG.Get(APPVAR_LOG_LEVEL, logger.GetLevel())
			prefix  = djangoapps.CONFIG.Get(APPVAR_LOG_PREFIX, "django")
			handler = djangoapps.CONFIG.Get[slog.Handler](APPVAR_LOG_HANDLER)
		)

		if handler != nil {
			a.Log = logger.New(
				handler,
				logger.WithLevel(level),
				logger.WithPrefix(prefix),
			)
		} else {
			a.Log = &logger.Logger{
				Level:      level,
				OutputTime: true,
				Prefix:     prefix,
				WrapPrefix: logger.ColoredLogWrapper,
			}
			a.Log.SetOutput(
				logger.OutputAll,
				djangoapps.CONFIG.Get[io.Writer](APPVAR_LOG_OUTPUT, os.Stdout),
			)
		}

		for ns, nsLevel := range djangoapps.CONFIG.Get[map[string]logger.LogLevel](APPVAR_LOG_NAMESPACE_LEVELS) {
			a.Log.SetNamespaceLevel(ns, nsLevel)
		}

		for ns, nsHandler := range djangoapps.CONFIG.Get[map[string]slog.Handler](APPVAR_LOG_NAMESPACE_HANDLERS) {
			a.Log.AddNamespaceHandler(ns, nsHandler)
		}

		if slowThreshold := djangoapps.CONFIG.Get[time.Duration](APPVAR_LOG_SQL_SLOW_THRESHOLD); slowThreshold > 0 {
			drivers.LOG_SQL_SLOW_THRESHOLD = slowThreshold
		}

		logger.Setup(a.Log)
	}

	var c = context.Background()
	var shouldErr bool
	if !a.Flagged(FlagSkipChecks) {
		shouldErr = a.logCheckMessages(
			c, "Startup checks",
			checks.RunCheck(c, checks.TagSettings, a, a.Settings),
			checks.RunCheck(c, checks.TagSecurity, a, a.Settings),
		)
		if shouldErr {
			return errors.New("Startup checks failed")
		}
	}

	a.Mux.NotFoundHandler = func(w http.ResponseWriter, r *http.Request) {
		err := except.NewServerError(http.StatusNotFound, "Page not found")
		a.ServerError(err, w, r)
	}

	// default middleware
	a.Mux.Use(
		// middleware.Recoverer(a.veryBadServerError),
		middleware.AllowedHosts(
			djangoapps.CONFIG.Get(APPVAR_ALLOWED_HOSTS, []string{"*"})...,
		),
		a.loggerMiddleware,         // logs routes when enabled
		ContextDataStoreMiddleware, // basically attaches a map[string]interface{} to the request.
	)

	if djangoapps.CONFIG.Get(APPVAR_RECOVERER, true) {
		a.Mux.Use(
			middleware.Recoverer(a.ServerError),
		)
	}

	// if memory serves me correct, this HAS to be used after the recoverer.
	// TODO: re-test
	a.Mux.Use(middleware.BufferMiddleware(func(w http.ResponseWriter, r *http.Request) http.ResponseWriter {
		if static.Request(r) {
			return w
		}

		return middleware.NewBufferedWriter(w)
	}))

	// add a handler for the static route
	var staticUrl = a.staticURL()
	if staticUrl != "" {
		a.Log.Debugf(context.Background(),

			"Initializing static files at %q",
			staticUrl,
		)

		// yeesh this took me way too long to realise.
		var handler http.Handler = static.EntryHandler
		var maxAge = djangoapps.CONFIG.Get(APPVAR_STATIC_ROUTE_CACHING_MAXAGE, 3600)
		if maxAge > 0 {
			handler = middleware.Cache(maxAge)(handler)
		} else {
			handler = middleware.NoCache(handler)
		}

		var rt = a.Mux.Handle(
			mux.GET,
			fmt.Sprintf("%s*", staticUrl),
			http.StripPrefix(staticUrl, handler),
		)

		// middleware will run before any other,
		// this is to allow easily identifying which
		// route is a static route, and to allow
		// for possibly disabling / enabling some features.
		rt.Preprocess(static.MarkerMiddleware)
	}

	// add a handler for the static route
	var mediaURL = a.mediaURL()
	if len(mediafiles.MapRegistry()) > 0 && mediaURL != "" {
		a.Log.Debugf(context.Background(),

			"Initializing media files at %q",
			mediaURL,
		)

		var rt = a.Mux.Handle(
			mux.GET,
			fmt.Sprintf("%s*", mediaURL),
			http.StripPrefix(mediaURL, mhttp.Serve(djangoapps.CONFIG.Get(
				APPVAR_MEDIA_BACKEND,
				"",
			))),
		)

		// middleware will run before any other,
		// this is to allow easily identifying which
		// route is a static route, and to allow
		// for possibly disabling / enabling some features.
		rt.Preprocess(static.MarkerMiddleware)
	}

	tpl.Processors(func(val any) {
		var ctx, ok = val.(ctx.Context)
		if !ok {
			return
		}
		ctx.Set("Application", a)
		ctx.Set("Settings", a.Settings)
	})

	tpl.Funcs(template.FuncMap{
		"safe": func(s string) template.HTML {
			return template.HTML(s)
		},
		"json": func(v any) string {
			var b, _ = json.Marshal(v)
			return string(b)
		},
		"static": a.Static,
		"media":  a.Media,
		"repeat": func(str any, cnt any) template.HTML {
			var s = fmt.Sprintf("%v", str)
			var count = reflect.ValueOf(cnt).Int()
			if count <= 0 {
				return ""
			}
			var buf = new(bytes.Buffer)
			for i := int64(0); i < count; i++ {
				buf.WriteString(s)
			}
			return template.HTML(buf.String())
		},
		"make": func(args ...any) []any {
			return args
		},
		"toString": func(v any) string {
			return attrs.ToString(v)
		},
		"pk": func(v attrs.Definer) any {
			return attrs.PrimaryKey(context.Background(), v)
		},
		"cType": func(v attrs.Definer) any {
			return contenttypes.DefinitionForObject(v)
		},
		"add_url_params": func(u string, params ...string) (string, error) {
			var url, err = url.Parse(u)
			if err != nil {
				return "", errors.Wrapf(err, "could not parse %q", u)
			}

			if url.RawQuery == "" {
				url.RawQuery = strings.Join(params, "&")
			} else {
				url.RawQuery = url.RawQuery + "&" + strings.Join(params, "&")
			}

			return url.String(), nil
		},
		"url": func(name string, args ...any) (template.URL, error) {
			u, err := a.Mux.ReverseContext(context.Background(), name, args...)
			return template.URL(u), err
			// return reverseTemplateURL(a.Mux, context.Background(), name, args...)
		},
		"field": func(obj attrs.Definer, name string) any {
			return attrs.Define(context.Background(), obj).Get(name)
		},
		"has_object_perm": permissions.HasObjectPermission,
		"has_perm":        permissions.HasPermission,
		"component": func(name string, args ...interface{}) template.HTML {
			var c = components.Render(name, args...)
			var buf = new(bytes.Buffer)
			var ctx = context.Background()
			c.Render(ctx, buf)
			return template.HTML(buf.String())
		},
		"Translate": func(ctx any, s any, args ...any) string {
			var c context.Context
			switch v := ctx.(type) {
			case context.Context:
				c = v
			case *http.Request:
				c = v.Context()
			case string:
				return trans.T(context.Background(), v, append([]any{s}, args...)...)
			case nil:
				c = context.Background()
			default:
				panic(fmt.Sprintf("Invalid context type %T for Translate function", ctx))
			}

			var rS = reflect.ValueOf(s)
			if rS.Kind() != reflect.String {
				panic(fmt.Sprintf("Invalid string type %T for Translate function", s))
			}

			return trans.T(c, rS.String(), args...)
		},
		"i18n": func() template.FuncMap {
			return template.FuncMap{
				"current_language": func(ctx any) (trans.Tag, error) {
					var c context.Context
					switch v := ctx.(type) {
					case context.Context:
						c = v
					case *http.Request:
						c = v.Context()
					case nil:
						c = context.Background()
					default:
						return trans.Und, fmt.Errorf("Invalid context type %T for current_language function", ctx)
					}
					return trans.LocaleFromContext(c), nil
				},
				"accept_languages": func() ([]trans.Tag, error) {
					return trans.AcceptLanguagesErr()
				},
				"configured_locales": func() ([]trans.Tag, error) {
					return trans.ConfiguredLocales()
				},
			}
		},
	})

	// If the request is available it is possible to base some fuctions on said request.
	tpl.RequestFuncs(func(req *http.Request) template.FuncMap {
		base := template.FuncMap{
			"csrf_token": func() template.HTML {
				return template.HTML(nosurf.Token(req))
			},
			"csrf_field": func(cookieName ...string) template.HTML {
				var cookie string
				if len(cookieName) > 0 && cookieName[0] != "" {
					cookie = cookieName[0]
				} else {
					cookie = nosurf.CookieName
				}
				return template.HTML(fmt.Sprintf(
					`<input type="hidden" name="%s" value="%s">`,
					cookie, nosurf.Token(req),
				))
			},
			"request": func() *http.Request {
				return req
			},
			"user": func() interface{} {
				return authentication.Retrieve(req)
			},
			"has_object_perm": func(obj interface{}, perms ...string) bool {
				return permissions.HasObjectPermission(req, obj, perms...)
			},
			"has_perm": func(perm ...string) bool {
				return permissions.HasPermission(req, perm...)
			},
			"url": func(name string, args ...any) (template.URL, error) {
				u, err := a.Mux.ReverseContext(req.Context(), name, args...)
				return template.URL(u), err
			},
			"language": func() Locale {
				return trans.LocaleFromContext(req.Context()).String()
			},
			"T": func(s string, args ...any) string {
				return trans.T(req.Context(), s, args...)
			},
			"P": func(single, plural string, count int, args ...any) string {
				return trans.P(req.Context(), single, plural, count, args...)
			},
			"i18n": func() template.FuncMap {
				return template.FuncMap{
					"current_language": func() trans.Tag {
						return trans.LocaleFromContext(req.Context())
					},
					"accept_languages": func() ([]trans.Tag, error) {
						return trans.AcceptLanguagesErr()
					},
					"configured_locales": func() ([]trans.Tag, error) {
						return trans.ConfiguredLocales()
					},
				}
			},
			"component": func(name string, args ...interface{}) template.HTML {
				var c = components.Render(name, args...)
				var buf = new(bytes.Buffer)
				c.Render(req.Context(), buf)
				return template.HTML(buf.String())
			},
		}

		return base
	})

	a.Commands.Register(sqlShellCommand)
	a.Commands.Register(runChecksCommand)

	for _, appFunc := range a.apps {
		var app, err = appFunc()
		if err != nil {
			return fmt.Errorf("Initialize: %w", err)
		}

		djangoapps.RegisterApp(app.Name(), app)
	}

	// Lock the dbtype registry to prevent any changes
	//
	// This is done before any models are registered
	// to ensure that all dbtypes are registered
	// before they can be used.
	dbtype.Lock()

	if err := core.BeforeModelsReady.Send(c, a); err != nil {
		return errors.Wrap(err, "Error sending BeforeModelsReady signal")
	}

	var allModels = make([]attrs.Definer, 0)
	// Register all models in the contenttypes registry before
	// actually setting up the models themselves.
	// This is done to ensure that all models are registered
	// and lazy / deferred relations can be resolved
	for _, app := range a.Apps.Iter {
		var models = app.Models()
		for _, model := range models {
			djangoapps.RegisterModel(model, app)
			contenttypes.Register(&contenttypes.ContentTypeDefinition{
				ContentObject: model,
			})
			allModels = append(allModels, model)
		}
	}

	// Register all models in the attrs registry
	// after all models have been registered
	// to the contenttypes registry
	for _, model := range allModels {
		attrs.RegisterModel(model)
	}

	if err := core.OnModelsReady.Send(c, a); err != nil {
		return errors.Wrap(err, "Error sending OnModelsReady signal")
	}

	// Send a reset definitions signal to the attrs package
	// This is to ensure that all static definitions are reset
	// and all (reverse) fields are included the next time the static definitions
	// are set up for the model.
	if err := attrs.ResetDefinitions.Send(c, nil); err != nil {
		return errors.Wrap(err, "Error sending ResetDefinitions signal")
	}

	// First app loop to initialze and register commands
	for _, app := range a.Apps.Iter {
		var deps = app.Dependencies()

		if !a.Flagged(FlagSkipDepsCheck) {
			for _, dep := range deps {
				var _, ok = djangoapps.GetAppForName(dep)
				if !ok {
					return errors.Errorf("Dependency %q not found for app %q", dep, app.Name())
				}
			}
		}

		if err := app.Initialize(a.Settings); err != nil {
			return errors.Wrapf(err, "Error initializing app %s", app.Name())
		}

		var commands = app.Commands()
		for _, cmd := range commands {
			a.Commands.Register(cmd)
		}
	}

	if !a.Flagged(FlagSkipChecks) {
		if messages := checks.RunCheck(c, checks.TagCommands, a, a.Settings, a.Commands.Commands()); len(messages) > 0 {
			shouldErr = a.logCheckMessages(c, "Command checks", messages)
			if shouldErr {
				return errors.New("Command checks failed")
			}
		}
	}

	// Check if running commands is disabled
	if !a.Flagged(FlagSkipCmds) {

		if len(os.Args) == 2 && slices.Contains([]string{"help", "--help", "-h"}, os.Args[1]) {
			os.Args[1] = "help"
		}

		var fs = flag.NewFlagSet("django", flag.ContinueOnError)
		fs.SetOutput(os.Stdout)

		var flagVerbose = fs.Bool("v", false, "Enable verbose output")

		fs.Parse(os.Args[1:])

		if *flagVerbose {
			a.Log.SetLevel(logger.DBG)
		}

		var commandsRan = true
		var err = a.Commands.ExecCommand(fs.Args())
		switch {
		case errors.Is(err, command.ErrNoCommand):
			commandsRan = false
			err = nil

		case errors.Is(err, command.ErrShouldExit):
			return err

		case errors.Is(err, command.ErrUnknownCommand):
			a.Log.Fatalf(context.Background(),

				1, "Error running command: %s", err)
			return nil

		case errors.Is(err, flag.ErrHelp):
			os.Exit(0)
			return nil

		case err != nil:
			return err
		}

		if !djangoapps.CONFIG.Get(APPVAR_CONTINUE_AFTER_COMMANDS, false) && commandsRan {
			return command.ErrShouldExit
		}

		if commandsRan {
			a.Log.Infof(context.Background(),

				"Commands executed, continuing with application initialization")
		}
	}

	// Second app loop to build routing and templates
	var groups = make([][]checks.Message, 0, a.Apps.Len())
	for _, app := range a.Apps.Iter {

		// This basically ensures that each route in the app (and subroutes)
		// get assigned a middleware to set up the app- specific request context variables.
		app.BuildRouting(a.Mux.Namespace(mux.NamespaceOptions{
			OnRouteServe: func(r *http.Request) *http.Request {
				return r.WithContext(djangoapps.ContextWithApp(
					r.Context(), app,
				))
			},
		}))

		var processors = app.Processors()
		tpl.RequestProcessors(processors...)

		var templates = app.Templates()
		if templates != nil {
			tpl.Add(*templates)
		}

		if !a.Flagged(FlagSkipChecks) {
			groups = append(
				groups,
				app.Check(c, a.Settings),
			)
		}
	}

	if !a.Flagged(FlagSkipChecks) {
		shouldErr = a.logCheckMessages(
			c, "Application checks", groups...,
		)
		if shouldErr {
			return errors.New("Application checks failed")
		}
	}

	// Third app loop to call OnReady() for each app, AFTER
	// all apps have been fully setup.
	for _, app := range a.Apps.Iter {
		if err := app.OnReady(); err != nil {
			return err
		}
	}

	a.initialized.Store(true)

	if err := core.OnDjangoReady.Send(c, a); err != nil {
		e, ok := signals.SignalError(err)
		if ok {
			return errors.Wrap(goErrs.Join(e.Related...), "Error sending OnDjangoReady signal")
		}
		return errors.Wrap(err, "Error sending OnDjangoReady signal")
	}

	return nil
}

func (a *Application) Quit() error {
	if a.quitter != nil {
		return a.quitter()
	}
	return nil
}

func (a *Application) middlewareBuiltins() []func(http.Handler) http.Handler {
	var mw = make([]func(http.Handler) http.Handler, 0)

	mw = append(
		mw, RequestSignalMiddleware,
	)

	if !djangoapps.CONFIG.Get(APPVAR_DISABLE_NOSURF, false) {
		mw = append(mw, func(h http.Handler) http.Handler {
			var hnd = nosurf.New(h)
			hnd.SetBaseCookie(http.Cookie{
				Path:     "/",
				MaxAge:   nosurf.MaxAge,
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
			})
			hnd.ExemptFunc(func(r *http.Request) bool {
				csrfToken := r.Header.Get("X-CSRF-Token")
				return nosurf.VerifyToken(nosurf.Token(r), csrfToken)
			})
			for hook := range HOOK_SETUP_NOSURF.GetIter {
				hook(a, hnd)
			}
			return hnd
		})
	}

	return mw
}

func (a *Application) Serve() error {
	if !a.initialized.Load() {
		if err := a.Initialize(); err != nil {
			return err
		}
	}

	var httpHandler http.Handler = a.Mux
	for _, mw := range a.middlewareBuiltins() {
		httpHandler = mw(httpHandler)
	}

	//	var originalHandler = httpHandler
	//	httpHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	//		r = r.WithContext(drivers.SetLogSQLContext(r.Context(), false))
	//		originalHandler.ServeHTTP(w, r)
	//	})

	var (
		HOST        = djangoapps.CONFIG.Get(APPVAR_HOST, "localhost")
		PORT        = djangoapps.CONFIG.Get(APPVAR_PORT, "8080")
		TLS_PORT    = djangoapps.CONFIG.Get(APPVAR_TLS_PORT, "")
		TLSCert     = djangoapps.CONFIG.Get[string](APPVAR_TLS_CERT)
		TLSKey      = djangoapps.CONFIG.Get[string](APPVAR_TLS_KEY)
		TLSConfig   = djangoapps.CONFIG.Get[*tls.Config](APPVAR_TLS_CONFIG)
		addr_http   = fmt.Sprintf("%s:%s", HOST, PORT)
		addr_https  = fmt.Sprintf("%s:%s", HOST, TLS_PORT)
		server_http = &http.Server{
			Addr:      addr_http,
			Handler:   httpHandler,
			TLSConfig: TLSConfig,
		}
		server_https = &http.Server{
			Addr:      addr_https,
			Handler:   httpHandler,
			TLSConfig: TLSConfig,
		}
		listening_https = TLSCert != "" && TLSKey != "" && TLS_PORT != ""
		listening_http  = PORT != "" && PORT != "0"
	)

	for h := range HOOK_SERVER_STARTUP.GetIter {
		if err := h(a); err != nil {
			return err
		}
	}

	a.quitter = func() (err error) {
		var (
			err1, err2 error
		)

		if listening_https {
			a.Log.Logf(context.Background(),

				logger.INF, "Shutting down http server")
			err1 = server_http.Shutdown(context.Background())
		}

		if err1 != nil {
			err = errors.Wrap(err1, "Error closing http server")
			// err1 is now err
		}

		if listening_http {
			a.Log.Logf(context.Background(),

				logger.INF, "Shutting down https server")
			err2 = server_https.Shutdown(context.Background())
		}

		if err2 != nil {
			// err = errors.Wrap(err2, "Error closing https server")
			if err != nil {
				err = goErrs.Join(err, err2)
			} else {
				err = err2
			}
		}

		for hook := range HOOK_SERVER_SHUTDOWN.GetIter {
			e := hook(a) // func(*Application) error
			if e != nil {
				if err != nil {
					err = goErrs.Join(err, e)
				} else {
					err = e
				}
			}
		}

		a.quitter = nil
		return err
	}

	var (
		chanCt = 0
		errCh  = make(chan error, 2)
	)

	if listening_https {
		chanCt++

		a.Log.Logf(context.Background(),

			logger.INF, "Listening on https://%s (TLS)", addr_https)

		if TLS_PORT == "" || TLS_PORT == "0" {
			a.Log.Fatalf(context.Background(),

				1, "TLS_PORT must be set to a valid port number, got %q", TLS_PORT)
		}

		// Start https server, if it exits close http server
		go func() {
			errCh <- server_https.ListenAndServeTLS(TLSCert, TLSKey)
			server_http.Close()
		}()
	}

	if listening_http {
		chanCt++

		a.Log.Logf(context.Background(),

			logger.INF, "Listening on http://%s", addr_http)

		// Start http server, if it exits close https server
		go func() {
			errCh <- server_http.ListenAndServe()
			server_https.Close()
		}()
	}

	if chanCt == 0 {
		a.Log.Fatalf(context.Background(),

			1, "Server cannot be started, no valid ports found: %q, %q", PORT, TLS_PORT)
	}

	// Wait for both servers to exit
	var err error
	for i := 0; i < chanCt; i++ {
		if e := <-errCh; e != nil {
			err = e
		}
	}

	return err
}
