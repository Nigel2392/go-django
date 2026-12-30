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
	"slices"
	"strings"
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
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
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

	sessionKeyPrefix = "twofactor:verified:"
	sessionKeyScopes = "twofactor:scopes"
)

//go:embed assets/*
var assetFS embed.FS

// Option configures the twofactor app.
type Option func(*App)

// WithIssuer sets the TOTP issuer label displayed in authenticator apps.
func WithIssuer(issuer string) Option {
	return func(a *App) {
		a.issuer.Set(issuer)
	}
}

// WithEnforceAdmin controls whether unenrolled admin users are forced to set up 2FA.
func WithEnforceAdmin(enforce bool) Option {
	return func(a *App) {
		a.EnforceAdmin.Set(enforce)
	}
}

// WithMaxAttempts sets the maximum failed verification attempts within the tracking period.
func WithMaxAttempts(n int64) Option {
	return func(a *App) {
		a.maxAttempts.Set(n)
	}
}

// WithRatePeriod sets the sliding tracking window for failed verification attempts.
func WithRatePeriod(d time.Duration) Option {
	return func(a *App) {
		a.ratePeriod.Set(d)
	}
}

// WithBanDuration sets how long a user is locked out after exceeding MaxAttempts.
func WithBanDuration(d time.Duration) Option {
	return func(a *App) {
		a.banDuration.Set(d)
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

// WithQRCodeFunc overrides the default inline SVG QR code renderer on the setup page.
func WithQRCodeFunc(fn func(uri string) template.HTML) Option {
	return func(a *App) {
		a.qrCodeFn = fn
	}
}

// WithNowFunc overrides the clock used for TOTP generation/verification (useful in tests).
func WithNowFunc(fn func() time.Time) Option {
	return func(a *App) {
		a.nowFn = fn
	}
}

type stateVal[T any] struct {
	v    T
	vSet bool
}

func newV[T any](v T) stateVal[T] {
	return stateVal[T]{
		v:    v,
		vSet: false,
	}
}

func (s *stateVal[T]) Set(v T) {
	s.v = v
	s.vSet = true
}

func (s *stateVal[T]) Value() T {
	return s.v
}

// App is the contrib/twofactor Django application config and scoped 2FA storage/verification service.
type App struct {
	*apps.DBRequiredAppConfig

	issuer       stateVal[string]
	EnforceAdmin stateVal[bool]
	maxAttempts  stateVal[int64]
	ratePeriod   stateVal[time.Duration]
	banDuration  stateVal[time.Duration]

	rateBackend rate.LimitBackend
	rateLimiter rate.RateLimit[string]
	userKeyFn   func(context.Context, authentication.User) (string, error)
	userLabelFn func(context.Context, authentication.User) string
	qrCodeFn    func(uri string) template.HTML
	nowFn       func() time.Time
}

// NewAppConfig creates a new decoupled two-factor authentication app.
// When an *admin.Admin app is installed, admin 2FA routes, checks, and account menu hooks
// are registered automatically; otherwise it operates purely as 2FA storage & verification.
func NewAppConfig(opts ...Option) django.AppConfig {
	attrs.RegisterModel(&TOTPDevice{})

	var app = &App{
		DBRequiredAppConfig: apps.NewDBAppConfig(AppName),
		issuer:              newV("Go-Django"),
		EnforceAdmin:        newV(true),
		maxAttempts:         newV[int64](rate.DEFAULT_MAX_ATTEMPTS),
		ratePeriod:          newV(5 * time.Minute),
		banDuration:         newV(15 * time.Minute),
		qrCodeFn: func(uri string) template.HTML {
			var svg, err = RenderQRCodeSVG(uri)
			if err != nil {
				logger.Errorf(context.Background(),

					"twofactor: failed to render QR code: %v", err)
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
			Desc: "Remove two-factor authentication device(s): reset-2fa [scope] <user_key>",
			Execute: func(_ command.Manager, _ any, args []string) error {
				var qs = queries.GetQuerySet(&TOTPDevice{}).WithContext(context.Background())
				switch len(args) {
				case 1:
					if args[0] == "" {
						return errors.New("usage: reset-2fa [scope] <user_key>")
					}
					qs = qs.Filter("UserKey", args[0])
				case 2:
					if args[1] == "" {
						return errors.New("usage: reset-2fa [scope] <user_key>")
					}
					qs = qs.Filter("Scope", args[0]).Filter("UserKey", args[1])
				default:
					return errors.New("usage: reset-2fa [scope] <user_key>")
				}
				var deleted, err = qs.Delete()
				if err != nil {
					return err
				}
				if deleted == 0 {
					return fmt.Errorf("twofactor: no device found for %v", args)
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
		if !app.issuer.vSet {
			if v, ok := settings.Get(APPVAR_2FA_ISSUER); ok {
				if s, ok := v.(string); ok && s != "" {
					app.issuer.v = s
				}
			}
		}
		if !app.EnforceAdmin.vSet {
			if v, ok := settings.Get(APPVAR_2FA_ENFORCE_ADMIN); ok {
				if b, ok := v.(bool); ok {
					app.EnforceAdmin.Set(b)
				}
			}
		}
		if !app.maxAttempts.vSet {
			if v, ok := settings.Get(APPVAR_2FA_MAX_ATTEMPTS); ok {
				switch n := v.(type) {
				case int:
					if n > 0 {
						app.maxAttempts.Set(int64(n))
					}
				case int64:
					if n > 0 {
						app.maxAttempts.Set(n)
					}
				}
			}
		}
		if !app.ratePeriod.vSet {
			if v, ok := settings.Get(APPVAR_2FA_RATE_PERIOD); ok {
				if d, ok := v.(time.Duration); ok && d > 0 {
					app.ratePeriod.Set(d)
				}
			}
		}
		if !app.banDuration.vSet {
			if v, ok := settings.Get(APPVAR_2FA_BAN_DURATION); ok {
				if d, ok := v.(time.Duration); ok && d > 0 {
					app.banDuration.Set(d)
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
				MaxAttempts: app.maxAttempts.v,
				Period:      app.ratePeriod.v,
				BanDuration: app.banDuration.v,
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

		core.SIGNAL_USER_LOGGED_OUT.Listen(context.Background(), func(_ context.Context, _ signals.Signal[core.UserWithRequest], ev core.UserWithRequest) error {
			if ev.Req != nil {
				ClearSession(ev.Req)
			}
			return nil
		})

		// Only register admin hooks when the admin app is installed.
		if _, ok := djangoapps.GetAppForName(admin.AdminSite.Name()); !ok {
			return nil
		}

		admin.HOOK_ADMIN_AUTH_ROUTE.RegisterHook(0, func(a *admin.Admin) httputils.URLBuilders {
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
			var user = authentication.Retrieve(r)
			var userKey, err = app.UserKey(r.Context(), user)
			if err != nil {
				logger.Errorf(r.Context(),

					"twofactor: failed to resolve user key: %v", err)
				http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
				return false
			}

			var scope = a.Name()
			if IsSessionVerified(r, scope, userKey) {
				return true
			}

			var device, devErr = DeviceForUser(r.Context(), scope, userKey)
			if devErr != nil {
				logger.Errorf(r.Context(),

					"twofactor: failed to load device: %v", devErr)
				http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
				return false
			}

			var next = httputils.SanitizeRedirectURL(r.URL.RequestURI())
			if device != nil && device.Confirmed {
				http.Redirect(w, r, withNextParam(a.Reverse(RouteVerify), next), http.StatusSeeOther)
				return false
			}

			if app.EnforceAdmin.v {
				http.Redirect(w, r, withNextParam(a.Reverse(RouteSetup), next), http.StatusSeeOther)
				return false
			}

			return true
		})

		admin.HOOK_TPL_FOOTER_MENU.RegisterHook(1, func(a *admin.Admin, r *http.Request, items components.Items[menu.MenuItem]) {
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

		return nil
	}

	return app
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

func aadKey(scope, userKey string) string {
	return scope + ":" + userKey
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

// BeginSetup loads an existing unconfirmed TOTPDevice for (scope, userKey) or creates a new one,
// returning the device and its plaintext Base32 secret. If a confirmed device already exists, it
// returns (device, "", nil) without exposing the secret.
func (a *App) BeginSetup(ctx context.Context, scope, userKey string) (*TOTPDevice, string, error) {
	var device, err = DeviceForUser(ctx, scope, userKey)
	if err != nil {
		return nil, "", err
	}
	if device != nil && device.Confirmed {
		return device, "", nil
	}

	var primary, fallbacks = a.secretKeys()
	var binding = aadKey(scope, userKey)
	if device != nil {
		var plain, dErr = DecryptSecret(primary, fallbacks, binding, device.Secret)
		return device, plain, dErr
	}

	var plainSecret, gErr = GenerateSecret()
	if gErr != nil {
		return nil, "", gErr
	}
	var encSecret, encErr = EncryptSecret(primary, binding, plainSecret)
	if encErr != nil {
		return nil, "", encErr
	}
	device = &TOTPDevice{
		Scope:     scope,
		UserKey:   userKey,
		Secret:    encSecret,
		Confirmed: false,
	}
	device, err = queries.GetQuerySet(&TOTPDevice{}).
		WithContext(ctx).
		Create(device)
	if err != nil {
		var existing, fetchErr = DeviceForUser(ctx, scope, userKey)
		if fetchErr != nil || existing == nil {
			return nil, "", err
		}
		if existing.Confirmed {
			return existing, "", nil
		}
		var plain, dErr = DecryptSecret(primary, fallbacks, binding, existing.Secret)
		return existing, plain, dErr
	}
	return device, plainSecret, nil
}

// ConfirmSetup verifies the first TOTP code for a pending device, marks it confirmed,
// persists hashed recovery codes inside a transaction with optimistic CAS, and returns the
// one-time plaintext recovery codes.
func (a *App) ConfirmSetup(ctx context.Context, scope, userKey, code string) ([]string, error) {
	var binding = aadKey(scope, userKey)
	if err := a.checkRateLimit(ctx, binding); err != nil {
		return nil, err
	}

	var primary, fallbacks = a.secretKeys()
	var codes []string
	var txErr = queries.RunInTransaction(ctx, func(txCtx context.Context, newQS queries.ObjectsFunc[*TOTPDevice]) (bool, error) {
		var row, err = newQS(&TOTPDevice{}).
			Filter("Scope", scope).
			Filter("UserKey", userKey).
			Get()
		if err != nil {
			return false, errors.New(trans.T(txCtx, "Invalid verification code"))
		}
		var current = row.Object
		if current.Confirmed {
			return false, errors.New(trans.T(txCtx, "Two-factor authentication is already enabled"))
		}

		var plainSecret, dErr = DecryptSecret(primary, fallbacks, binding, current.Secret)
		if dErr != nil {
			return false, dErr
		}

		var step, valid = VerifyTOTP(plainSecret, code, a.now(), current.LastUsedStep)
		if !valid {
			return false, errors.New(trans.T(txCtx, "Invalid verification code"))
		}

		var cErr error
		codes, cErr = GenerateRecoveryCodes(recoveryCodeCnt)
		if cErr != nil {
			return false, cErr
		}
		var hashed = make([]string, len(codes))
		for i, c := range codes {
			hashed[i] = HashRecoveryCode(primary, binding, c)
		}

		current.Confirmed = true
		current.LastUsedStep = step
		current.RecoveryCodes = drivers.JSON[[]string]{Data: hashed}
		var updated, uErr = newQS(&TOTPDevice{}).
			Select("Confirmed", "LastUsedStep", "RecoveryCodes", "UpdatedAt").
			Filter("ID", current.ID).
			Filter("Confirmed", false).
			Update(current)
		if uErr != nil {
			return false, uErr
		}
		if updated == 0 {
			return false, errors.New(trans.T(txCtx, "Two-factor authentication is already enabled"))
		}
		return true, nil
	})
	if txErr != nil {
		return nil, txErr
	}

	if a.rateLimiter != nil {
		_ = a.rateLimiter.Reset(ctx, binding)
	}
	return codes, nil
}

// VerifyCode verifies a TOTP or single-use recovery code for (scope, userKey) with
// cross-session rate limiting and transactional replay protection.
func (a *App) VerifyCode(ctx context.Context, scope, userKey, code string) error {
	var binding = aadKey(scope, userKey)
	if err := a.checkRateLimit(ctx, binding); err != nil {
		return err
	}

	var primary, fallbacks = a.secretKeys()
	var err = queries.RunInTransaction(ctx, func(txCtx context.Context, newQS queries.ObjectsFunc[*TOTPDevice]) (bool, error) {
		var row, err = newQS(&TOTPDevice{}).
			Filter("Scope", scope).
			Filter("UserKey", userKey).
			Get()
		if err != nil {
			return false, errors.New(trans.T(txCtx, "Invalid verification code"))
		}
		var device = row.Object
		if device == nil || !device.Confirmed {
			return false, errors.New(trans.T(txCtx, "Invalid verification code"))
		}

		var secret, dErr = DecryptSecret(primary, fallbacks, binding, device.Secret)
		if dErr != nil {
			return false, dErr
		}

		if step, ok := VerifyTOTP(secret, code, a.now(), device.LastUsedStep); ok {
			device.LastUsedStep = step
			var updated, uErr = newQS(&TOTPDevice{}).
				Select("LastUsedStep", "UpdatedAt").
				Filter("ID", device.ID).
				Filter("LastUsedStep__lt", step).
				Update(device)
			if uErr != nil {
				return false, uErr
			}
			if updated == 0 {
				return false, errors.New(trans.T(txCtx, "Invalid verification code"))
			}
			return true, nil
		}

		if remaining, ok := RedeemRecoveryCode(primary, fallbacks, binding, device.RecoveryCodes.Data, code); ok {
			var prevCodes = device.RecoveryCodes
			device.RecoveryCodes = drivers.JSON[[]string]{Data: remaining}
			var updated, uErr = newQS(&TOTPDevice{}).
				Select("RecoveryCodes", "UpdatedAt").
				Filter("ID", device.ID).
				Filter("RecoveryCodes", prevCodes).
				Update(device)
			if uErr != nil {
				return false, uErr
			}
			if updated == 0 {
				return false, errors.New(trans.T(txCtx, "Invalid verification code"))
			}
			return true, nil
		}

		return false, errors.New(trans.T(txCtx, "Invalid verification code"))
	})
	if err != nil {
		return err
	}

	if a.rateLimiter != nil {
		_ = a.rateLimiter.Reset(ctx, binding)
	}
	return nil
}

// Disable verifies a current TOTP or recovery code and deletes the device for (scope, userKey).
func (a *App) Disable(ctx context.Context, scope, userKey, code string) error {
	if err := a.VerifyCode(ctx, scope, userKey, code); err != nil {
		return err
	}
	_, err := queries.GetQuerySet(&TOTPDevice{}).
		WithContext(ctx).
		Filter("Scope", scope).
		Filter("UserKey", userKey).
		Delete()
	return err
}

func (a *App) checkRateLimit(ctx context.Context, key string) error {
	if a.rateLimiter == nil {
		return nil
	}
	if err := a.rateLimiter.Check(ctx, key); err != nil {
		if errors.Is(err, rate.ErrRateLimit) {
			return errors.New(trans.T(ctx, "Too many failed attempts. Please try again later."))
		}
		logger.Errorf(ctx,

			"twofactor: rate limit check failed: %v", err)
		return errors.New(trans.T(ctx, "Two-factor authentication error"))
	}
	return nil
}

// IsSessionVerified reports whether the request's session has passed 2FA for (scope, userKey).
func IsSessionVerified(r *http.Request, scope, userKey string) bool {
	if userKey == "" {
		return false
	}
	var sess = sessions.Retrieve(r)
	if sess == nil {
		return false
	}
	var val, _ = sess.Get(sessionKeyPrefix + scope).(string)
	return val == userKey
}

// MarkSessionVerified rotates the session token and records 2FA verification for (scope, userKey).
func MarkSessionVerified(r *http.Request, scope, userKey string) error {
	var sess = sessions.Retrieve(r)
	if sess == nil {
		return errors.New("twofactor: session middleware not configured")
	}
	if err := sess.RenewToken(); err != nil {
		return err
	}
	sess.Set(sessionKeyPrefix+scope, userKey)

	var raw, _ = sess.Get(sessionKeyScopes).(string)
	var scopes []string
	if raw != "" {
		scopes = strings.Split(raw, "\x00")
	}
	if !slices.Contains(scopes, scope) {
		scopes = append(scopes, scope)
		sess.Set(sessionKeyScopes, strings.Join(scopes, "\x00"))
	}
	return nil
}

// ClearSession removes 2FA verification state for the specified scopes, or all scopes if none are given.
func ClearSession(r *http.Request, scopes ...string) {
	var sess = sessions.Retrieve(r)
	if sess == nil {
		return
	}
	if len(scopes) > 0 {
		for _, s := range scopes {
			sess.Delete(sessionKeyPrefix + s)
		}
		return
	}
	var raw, _ = sess.Get(sessionKeyScopes).(string)
	if raw != "" {
		for _, s := range strings.Split(raw, "\x00") {
			sess.Delete(sessionKeyPrefix + s)
		}
	}
	sess.Delete(sessionKeyScopes)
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
