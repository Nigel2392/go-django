package twofactor

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"time"

	"github.com/Nigel2392/cache"
	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/icons"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/command"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/secrets"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/Nigel2392/mux/v2/middleware/sessions"
	"github.com/Nigel2392/rate"
)

const (
	AppName = "twofactor"

	APPVAR_2FA_ISSUER        = "TWO_FACTOR_ISSUER"
	APPVAR_2FA_ENFORCE_ADMIN = "TWO_FACTOR_ENFORCE_ADMIN"
	APPVAR_2FA_MAX_ATTEMPTS  = "TWO_FACTOR_MAX_ATTEMPTS"
	APPVAR_2FA_RATE_PERIOD   = "TWO_FACTOR_RATE_PERIOD"
	APPVAR_2FA_BAN_DURATION  = "TWO_FACTOR_BAN_DURATION"

	RouteVerify  = "twofactor_verify"
	RouteSetup   = "twofactor_setup"
	RouteDisable = "twofactor_disable"

	sessionKeyVerified = "twofactor:verified_user"
)

//go:embed assets/*
var assetFS embed.FS

// Option configures the twofactor app.
type Option func(*App)

// WithIssuer sets the TOTP issuer label displayed in authenticator apps.
func WithIssuer(issuer string) Option {
	return func(a *App) {
		a.issuer = issuer
		a.issuerSet = true
	}
}

// WithEnforceAdmin controls whether unenrolled admin users are forced to set up 2FA.
func WithEnforceAdmin(enforce bool) Option {
	return func(a *App) {
		a.EnforceAdmin = enforce
		a.enforceAdminSet = true
	}
}

// WithMaxAttempts sets the maximum failed verification attempts within the tracking period.
func WithMaxAttempts(n int64) Option {
	return func(a *App) {
		a.maxAttempts = n
		a.maxAttemptsSet = true
	}
}

// WithRatePeriod sets the sliding tracking window for failed verification attempts.
func WithRatePeriod(d time.Duration) Option {
	return func(a *App) {
		a.ratePeriod = d
		a.ratePeriodSet = true
	}
}

// WithBanDuration sets how long a user is locked out after exceeding MaxAttempts.
func WithBanDuration(d time.Duration) Option {
	return func(a *App) {
		a.banDuration = d
		a.banDurationSet = true
	}
}

// WithRateBackend sets the cache backend used by the default rate limiter.
func WithRateBackend(backend rate.LimitBackend) Option {
	return func(a *App) {
		a.rateBackend = backend
	}
}

// WithRateLimiter overrides the rate.RateLimit[string] used to throttle 2FA verification.
func WithRateLimiter(limiter rate.RateLimit[string]) Option {
	return func(a *App) {
		a.rateLimiter = limiter
	}
}

// WithUserKeyFunc overrides how a stable user identifier is extracted from authentication.User.
func WithUserKeyFunc(fn func(context.Context, authentication.User) (string, error)) Option {
	return func(a *App) {
		a.userKeyFn = fn
	}
}

// WithUserLabelFunc overrides the account label placed in otpauth:// URIs.
func WithUserLabelFunc(fn func(context.Context, authentication.User) string) Option {
	return func(a *App) {
		a.userLabelFn = fn
	}
}

// WithQRCodeFunc optionally renders a QR code snippet (e.g. inline SVG) for the otpauth:// URI.
func WithQRCodeFunc(fn func(uri string) template.HTML) Option {
	return func(a *App) {
		a.qrCodeFn = fn
	}
}

// WithAdminSites limits admin hooks to the specified *admin.Admin instances.
// When omitted, 2FA hooks apply to all admin sites.
func WithAdminSites(sites ...*admin.Admin) Option {
	return func(a *App) {
		a.adminSites = make(map[*admin.Admin]struct{}, len(sites))
		for _, s := range sites {
			if s != nil {
				a.adminSites[s] = struct{}{}
			}
		}
	}
}

// WithNowFunc overrides the clock used for TOTP generation/verification (useful in tests).
func WithNowFunc(fn func() time.Time) Option {
	return func(a *App) {
		a.nowFn = fn
	}
}

// App is the contrib/twofactor Django application config.
type App struct {
	*apps.DBRequiredAppConfig

	issuer          string
	issuerSet       bool
	EnforceAdmin    bool
	enforceAdminSet bool
	maxAttempts     int64
	maxAttemptsSet  bool
	ratePeriod      time.Duration
	ratePeriodSet   bool
	banDuration     time.Duration
	banDurationSet  bool

	rateBackend rate.LimitBackend
	rateLimiter rate.RateLimit[string]
	userKeyFn   func(context.Context, authentication.User) (string, error)
	userLabelFn func(context.Context, authentication.User) string
	qrCodeFn    func(uri string) template.HTML
	adminSites  map[*admin.Admin]struct{}
	nowFn       func() time.Time
}

// NewAppConfig creates a new decoupled two-factor authentication app.
func NewAppConfig(opts ...Option) django.AppConfig {
	attrs.RegisterModel(&TOTPDevice{})

	var app = &App{
		DBRequiredAppConfig: apps.NewDBAppConfig(AppName),
		issuer:              "Go-Django",
		EnforceAdmin:        true,
		maxAttempts:         rate.DEFAULT_MAX_ATTEMPTS,
		ratePeriod:          5 * time.Minute,
		banDuration:         15 * time.Minute,
		qrCodeFn: func(uri string) template.HTML {
			var svg, err = RenderQRCodeSVG(uri)
			if err != nil {
				logger.Errorf("twofactor: failed to render QR code: %v", err)
				return ""
			}
			return svg
		},
		nowFn: time.Now,
	}

	for _, opt := range opts {
		if opt != nil {
			opt(app)
		}
	}

	app.Deps = []string{"session"}
	app.ModelObjects = []attrs.Definer{&TOTPDevice{}}
	app.Cmd = []command.Command{
		&command.Cmd[any]{
			ID:   "reset-2fa",
			Desc: "Remove the two-factor authentication device for a user key",
			Execute: func(_ command.Manager, _ any, args []string) error {
				if len(args) != 1 || args[0] == "" {
					return errors.New("usage: reset-2fa <user_key>")
				}
				var deleted, err = queries.GetQuerySet(&TOTPDevice{}).
					WithContext(context.Background()).
					Filter("UserKey", args[0]).
					Delete()
				if err != nil {
					return err
				}
				if deleted == 0 {
					return fmt.Errorf("twofactor: no device found for user key %q", args[0])
				}
				return nil
			},
		},
	}

	var tplSubFS, err = fs.Sub(assetFS, "assets/templates")
	if err != nil {
		panic(err)
	}
	var staticSubFS, sErr = fs.Sub(assetFS, "assets/static")
	if sErr != nil {
		panic(sErr)
	}

	static.AddFS(
		staticSubFS,
		filesystem.MatchAnd(
			filesystem.MatchPrefix("twofactor/"),
			filesystem.MatchSuffix(".css"),
		),
	)

	app.Init = func(settings django.Settings, db drivers.Database) error {
		if !app.issuerSet {
			if v, ok := settings.Get(APPVAR_2FA_ISSUER); ok {
				if s, ok := v.(string); ok && s != "" {
					app.issuer = s
				}
			}
		}
		if !app.enforceAdminSet {
			if v, ok := settings.Get(APPVAR_2FA_ENFORCE_ADMIN); ok {
				if b, ok := v.(bool); ok {
					app.EnforceAdmin = b
				}
			}
		}
		if !app.maxAttemptsSet {
			if v, ok := settings.Get(APPVAR_2FA_MAX_ATTEMPTS); ok {
				switch n := v.(type) {
				case int:
					if n > 0 {
						app.maxAttempts = int64(n)
					}
				case int64:
					if n > 0 {
						app.maxAttempts = n
					}
				}
			}
		}
		if !app.ratePeriodSet {
			if v, ok := settings.Get(APPVAR_2FA_RATE_PERIOD); ok {
				if d, ok := v.(time.Duration); ok && d > 0 {
					app.ratePeriod = d
				}
			}
		}
		if !app.banDurationSet {
			if v, ok := settings.Get(APPVAR_2FA_BAN_DURATION); ok {
				if d, ok := v.(time.Duration); ok && d > 0 {
					app.banDuration = d
				}
			}
		}

		if app.rateLimiter == nil {
			var backend = app.rateBackend
			if backend == nil {
				if def := cache.Default(); def != nil {
					backend = def
				} else {
					backend = cache.NewMemoryCache(time.Minute)
				}
			}
			app.rateLimiter = &rate.Limit[rate.ACL[string], rate.ACL[string], any, string]{
				Domain:      []string{AppName, "verify"},
				MaxAttempts: app.maxAttempts,
				Period:      app.ratePeriod,
				BanDuration: app.banDuration,
				Cache:       backend,
			}
		}

		if !django.AppInstalled("migrator") {
			var schemaEditor, err = migrator.GetSchemaEditor(db.Driver())
			if err != nil {
				return fmt.Errorf("twofactor: get schema editor: %w", err)
			}
			var table = migrator.NewModelTable(&TOTPDevice{})
			if err := schemaEditor.CreateTable(context.Background(), table, true); err != nil {
				return fmt.Errorf("twofactor: create table: %w", err)
			}
			for _, index := range table.Indexes() {
				if err := schemaEditor.AddIndex(context.Background(), table, index, true); err != nil {
					return fmt.Errorf("twofactor: create index %s: %w", index.Name(), err)
				}
			}
		}

		admin.HOOK_ADMIN_AUTH_ROUTE.RegisterHook(0, func(a *admin.Admin) httputils.URLBuilders {
			if !app.appliesTo(a) {
				return nil
			}
			if adminTpl := a.Templates(); adminTpl != nil {
				tpl.Add(tpl.Config{
					AppName: templateKey(a),
					FS: filesystem.NewMultiFS(
						filesystem.NewMatchFS(
							tplSubFS,
							filesystem.MatchAnd(
								filesystem.MatchPrefix("twofactor/"),
								filesystem.MatchSuffix(".tmpl"),
							),
						),
						filesystem.NewMatchFS(
							adminTpl.FS,
							adminTpl.Matches,
						),
					),
					Bases: adminTpl.Bases,
					Funcs: adminTpl.Funcs,
				})
			}
			return []httputils.MultiplexerBuilder[mux.Multiplexer]{
				httputils.HandlerBuilder[mux.Multiplexer](
					"2fa/verify/", http.HandlerFunc(app.verifyHandler), RouteVerify, http.MethodGet, http.MethodPost,
				),
				httputils.HandlerBuilder[mux.Multiplexer](
					"2fa/setup/", http.HandlerFunc(app.setupHandler), RouteSetup, http.MethodGet, http.MethodPost,
				),
				httputils.HandlerBuilder[mux.Multiplexer](
					"2fa/disable/", http.HandlerFunc(app.disableHandler), RouteDisable, http.MethodGet, http.MethodPost,
				),
			}
		})

		admin.HOOK_ADMIN_AUTH_CHECK.RegisterHook(0, func(a *admin.Admin, w http.ResponseWriter, r *http.Request) bool {
			if !app.appliesTo(a) {
				return true
			}

			var user = authentication.Retrieve(r)
			var userKey, err = app.UserKey(r.Context(), user)
			if err != nil {
				logger.Errorf("twofactor: failed to resolve user key: %v", err)
				http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
				return false
			}

			if IsSessionVerified(r, userKey) {
				return true
			}

			var device, devErr = DeviceForUser(r.Context(), userKey)
			if devErr != nil {
				logger.Errorf("twofactor: failed to load device: %v", devErr)
				http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
				return false
			}

			var next = httputils.SanitizeRedirectURL(r.URL.RequestURI())
			if device != nil && device.Confirmed {
				http.Redirect(w, r, withNextParam(a.Reverse(RouteVerify), next), http.StatusSeeOther)
				return false
			}

			if app.EnforceAdmin {
				http.Redirect(w, r, withNextParam(a.Reverse(RouteSetup), next), http.StatusSeeOther)
				return false
			}

			return true
		})

		admin.HOOK_TPL_FOOTER_MENU.RegisterHook(1, func(a *admin.Admin, r *http.Request, items components.Items[menu.MenuItem]) {
			if !app.appliesTo(a) {
				return
			}
			var user = authentication.Retrieve(r)
			if user == nil || !user.IsAuthenticated() {
				return
			}
			var item = &menu.Item{
				ItemName: "twofactor_setup",
				Label:    trans.T(r.Context(), "Two-Factor Auth"),
				Logo: icons.Icon("icon-shield", map[string]string{
					"width":  "32",
					"height": "32",
				}),
				Link: func() string {
					return a.Reverse(RouteSetup)
				},
			}
			for _, existing := range items.All() {
				if dropdown, ok := existing.(*menu.DropdownItem); ok && dropdown.ItemName == "account_details" && dropdown.Menu != nil {
					var n = len(dropdown.Menu.Items)
					if n > 0 {
						if last, ok := dropdown.Menu.Items[n-1].(*menu.Item); ok && last.ItemName == "logout" {
							dropdown.Menu.Items = append(dropdown.Menu.Items[:n-1], item, last)
							return
						}
					}
					dropdown.Menu.Items = append(dropdown.Menu.Items, item)
					return
				}
			}
			items.Append(item)
		})

		core.SIGNAL_USER_LOGGED_OUT.Listen(context.Background(), func(_ context.Context, _ signals.Signal[core.UserWithRequest], ev core.UserWithRequest) error {
			if ev.Req != nil {
				ClearSession(ev.Req)
			}
			return nil
		})

		return nil
	}

	return app
}

func (a *App) appliesTo(adm *admin.Admin) bool {
	if len(a.adminSites) == 0 {
		return true
	}
	var _, ok = a.adminSites[adm]
	return ok
}

func (a *App) now() time.Time {
	if a.nowFn != nil {
		return a.nowFn()
	}
	return time.Now()
}

func (a *App) secretKeys() ([]byte, [][]byte) {
	var primary = secrets.SECRET_KEY().Bytes()
	var fallbacks = secrets.SECRET_KEY_FALLBACKS()
	var fb = make([][]byte, len(fallbacks))
	for i, k := range fallbacks {
		fb[i] = k.Bytes()
	}
	return primary, fb
}

// UserKey extracts a stable string identifier from authentication.User without coupling to contrib/auth.
func (a *App) UserKey(ctx context.Context, user authentication.User) (string, error) {
	if user == nil {
		return "", errors.New("twofactor: nil user")
	}
	if a.userKeyFn != nil {
		return a.userKeyFn(ctx, user)
	}
	if kp, ok := user.(interface{ TwoFactorKey() string }); ok {
		if k := kp.TwoFactorKey(); k != "" {
			return k, nil
		}
	}
	if definer, ok := user.(attrs.Definer); ok {
		if pk := attrs.PrimaryKey(ctx, definer); pk != nil {
			if s := attrs.ToString(pk); s != "" && s != "0" {
				return s, nil
			}
		}
	}
	if s := attrs.ToString(user); s != "" {
		return s, nil
	}
	return "", fmt.Errorf("twofactor: cannot derive user key for %T", user)
}

// UserLabel extracts a display label for the otpauth:// provisioning URI.
func (a *App) UserLabel(ctx context.Context, user authentication.User) string {
	if user == nil {
		return ""
	}
	if a.userLabelFn != nil {
		return a.userLabelFn(ctx, user)
	}
	if lp, ok := user.(interface{ TwoFactorLabel() string }); ok {
		if l := lp.TwoFactorLabel(); l != "" {
			return l
		}
	}
	if definer, ok := user.(attrs.Definer); ok {
		var defs = definer.FieldDefs(ctx)
		for _, name := range []string{"Email", "Username"} {
			if f, ok := defs.Field(name); ok {
				if s := attrs.ToString(f.GetValue()); s != "" {
					return s
				}
			}
		}
	}
	return attrs.ToString(user)
}

// IsSessionVerified reports whether the request's session has passed 2FA for userKey.
func IsSessionVerified(r *http.Request, userKey string) bool {
	if userKey == "" {
		return false
	}
	var sess = sessions.Retrieve(r)
	if sess == nil {
		return false
	}
	var val, _ = sess.Get(sessionKeyVerified).(string)
	return val == userKey
}

// ClearSession removes 2FA verification state from the request's session.
func ClearSession(r *http.Request) {
	if sess := sessions.Retrieve(r); sess != nil {
		sess.Delete(sessionKeyVerified)
	}
}

func templateKey(adm *admin.Admin) string {
	return AppName + ":" + adm.Name()
}

func withNextParam(baseURL, next string) string {
	if next == "" {
		return baseURL
	}
	var u, err = url.Parse(baseURL)
	if err != nil {
		return baseURL
	}
	var q = u.Query()
	q.Set("_next", next)
	u.RawQuery = q.Encode()
	return u.String()
}
