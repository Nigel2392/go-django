# `contrib/twofactor`

Scoped TOTP two-factor authentication (RFC 6238) storage, verification engine, and automatic admin integration for Go-Django — completely decoupled from `contrib/auth`.

## Quick Start

Add `twofactor.NewAppConfig()` to `django.Apps(...)` alongside `session` (and `admin` if you want automatic admin 2FA):

```go
import (
    "github.com/Nigel2392/go-django/contrib/admin"
    "github.com/Nigel2392/go-django/contrib/messages"
    "github.com/Nigel2392/go-django/contrib/session"
    "github.com/Nigel2392/go-django/contrib/twofactor"
    django "github.com/Nigel2392/go-django/src"
    "github.com/Nigel2392/go-django/src/core/secrets"
)

app := django.App(
    django.Configure(map[string]any{
        secrets.APPVAR_SECRET_KEY: "your-secret-key",
        // Optional settings:
        // twofactor.APPVAR_2FA_ISSUER:        "My App",
        // twofactor.APPVAR_2FA_ENFORCE_ADMIN: true,
    }),
    django.Apps(
        session.NewAppConfig,
        messages.NewAppConfig,
        admin.AdminSite, // optional — admin hooks auto-register only when an *admin.Admin app is installed
        twofactor.NewAppConfig(),
    ),
)
```

### Requirements

- **`session` app** (declared as a dependency) for per-session scoped 2FA verification state.
- **`secrets.APPVAR_SECRET_KEY`** for encrypting TOTP secrets at rest (AES-256-GCM with `scope:userKey`-bound AAD; supports `secrets.APPVAR_SECRET_KEY_FALLBACKS` for key rotation) and hashing recovery codes (HMAC-SHA256).
- **Database table**:
  - Without `migrator`: the `twofactor_totp_devices` table and unique `(scope, user_key)` index are created automatically during initialization.
  - With `migrator`: run `makemigrations` and `migrate` once to create `twofactor_totp_devices`.

## Using as Standalone Storage / Frontend 2FA

`TOTPDevice` is keyed by `(Scope, UserKey)`, so admin sites (`scope = adm.Name()`) and custom surfaces (`scope = "frontend"`, `"api"`, etc.) are completely isolated in DB rows, session markers, AAD encryption bindings, and rate-limiter buckets.

If no `*admin.Admin` app is installed, `contrib/twofactor` registers zero admin hooks and operates purely as 2FA storage and verification:

```go
tf := django.GetApp[*twofactor.App](twofactor.AppName)

// 1. Start enrollment (creates or reuses pending device)
dev, secret, err := tf.BeginSetup(ctx, "frontend", userKey)
uri := twofactor.ProvisioningURI("My Store", userEmail, secret)
qrSVG, _ := twofactor.RenderQRCodeSVG(uri)

// 2. Confirm first 6-digit code -> returns 8 one-time recovery codes
recoveryCodes, err := tf.ConfirmSetup(ctx, "frontend", userKey, code)
_ = twofactor.MarkSessionVerified(r, "frontend", userKey)

// 3. Challenge on subsequent logins
if !twofactor.IsSessionVerified(r, "frontend", userKey) {
    if err := tf.VerifyCode(ctx, "frontend", userKey, submittedCode); err == nil {
        _ = twofactor.MarkSessionVerified(r, "frontend", userKey)
    }
}

// 4. Disable 2FA
err = tf.Disable(ctx, "frontend", userKey, submittedCode)
twofactor.ClearSession(r, "frontend")
```

## Automatic Admin Integration

When any `*admin.Admin` app is installed, `contrib/twofactor` automatically hooks into it using `scope = adm.Name()`:

1. **`admin.HOOK_ADMIN_AUTH_ROUTE`** mounts `<admin>/2fa/setup/`, `<admin>/2fa/verify/`, and `<admin>/2fa/disable/`.
   - Pre-auth/onboarding views (`verify`, `setup`, `recovery_codes`) use the login shell (`skeleton` + `admin/css/login.css`).
   - Post-auth management views (`manage`, `disable`) render inside the full admin `base` layout with sidebar and breadcrumbs.
2. **`admin.HOOK_ADMIN_AUTH_CHECK`** gates protected admin routes until `IsSessionVerified(r, adm.Name(), userKey)` is true (redirecting unenrolled users to `2fa/setup/` when `EnforceAdmin` is `true`, and enrolled users to `2fa/verify/`).
3. **`admin.HOOK_TPL_FOOTER_MENU`** inserts **Two-Factor Auth** inside the **Account Details** dropdown right before **Logout**.
4. **`core.SIGNAL_USER_LOGGED_OUT`** clears all 2FA scopes from the session on logout.

## Auth Decoupling

Users are resolved solely from `authentication.Retrieve(r)` (`github.com/Nigel2392/mux/v2/middleware/authentication`) with zero `contrib/auth` imports:

- **User key**: `WithUserKeyFunc` -> `TwoFactorKey() string` -> `attrs.PrimaryKey(ctx, user)` -> `attrs.ToString(user)`
- **Account label** (`otpauth://`): `WithUserLabelFunc` -> `TwoFactorLabel() string` -> `Email` / `Username` field -> `attrs.ToString(user)`

## Configuration

### Settings (`django.Configure`)

| Setting | Type | Default | Description |
| --- | --- | --- | --- |
| `twofactor.APPVAR_2FA_ISSUER` | `string` | `"Go-Django"` | Issuer name shown in authenticator apps |
| `twofactor.APPVAR_2FA_ENFORCE_ADMIN` | `bool` | `true` | Require unenrolled admins to set up 2FA |
| `twofactor.APPVAR_2FA_MAX_ATTEMPTS` | `int` / `int64` | `5` | Failed attempts allowed before lockout |
| `twofactor.APPVAR_2FA_RATE_PERIOD` | `time.Duration` | `5m` | Sliding window for failed attempts |
| `twofactor.APPVAR_2FA_BAN_DURATION` | `time.Duration` | `15m` | Lockout duration once limit is exceeded |

### Functional Options (`twofactor.NewAppConfig(...)`)

- `WithIssuer(string)`
- `WithEnforceAdmin(bool)`
- `WithMaxAttempts(int64)`
- `WithRatePeriod(time.Duration)`
- `WithBanDuration(time.Duration)`
- `WithRateBackend(rate.LimitBackend)` — defaults to `cache.Default()` if configured, else an in-memory cache
- `WithRateLimiter(rate.RateLimit[string])` — custom `github.com/Nigel2392/rate` limiter
- `WithUserKeyFunc(func(context.Context, authentication.User) (string, error))`
- `WithUserLabelFunc(func(context.Context, authentication.User) string)`
- `WithQRCodeFunc(func(uri string) template.HTML)` — override the default built-in inline SVG QR code renderer (`RenderQRCodeSVG`)

## CLI Recovery

Remove a user's 2FA device across all scopes or for a specific scope:

```bash
go run ./src reset-2fa <user_key>
go run ./src reset-2fa <scope> <user_key>
```
