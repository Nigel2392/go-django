# `contrib/twofactor`

TOTP two-factor authentication (RFC 6238) for Go-Django admin sites, completely decoupled from `contrib/auth`.

## Quick Start

Add `twofactor.NewAppConfig()` to `django.Apps(...)` alongside `session` and your `admin` site:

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
        admin.AdminSite,
        twofactor.NewAppConfig(),
    ),
)
```

### Requirements

- **`session` app** (declared as a dependency) for storing per-session 2FA verification state.
- **`secrets.APPVAR_SECRET_KEY`** for encrypting TOTP secrets at rest (AES-256-GCM with `UserKey`-bound AAD; supports `secrets.APPVAR_SECRET_KEY_FALLBACKS` for key rotation) and hashing recovery codes (HMAC-SHA256).
- **Database table**:
  - Without `migrator`: the `twofactor_totp_devices` table and unique index are created automatically during app initialization.
  - With `migrator`: run `makemigrations` and `migrate` once to create `twofactor_totp_devices`.

## How It Works

`contrib/twofactor` hooks directly into `contrib/admin` without importing `contrib/auth`:

1. **`admin.HOOK_ADMIN_AUTH_ROUTE`** mounts three pre-auth routes on every matching `*admin.Admin` site (each handler independently enforces authentication and admin access):
   - `<admin>/2fa/setup/` (`twofactor_setup`) — enroll a TOTP authenticator, confirm with a 6-digit code, display 8 single-use recovery codes once, or view active 2FA status.
   - `<admin>/2fa/verify/` (`twofactor_verify`) — verify a 6-digit TOTP code or recovery code after login.
   - `<admin>/2fa/disable/` (`twofactor_disable`) — confirm a valid code to remove the user's TOTP device.
2. **`admin.HOOK_ADMIN_AUTH_CHECK`** intercepts protected admin routes after login:
   - Verified session -> allowed through.
   - Confirmed device, unverified session -> redirected to `<admin>/2fa/verify/?_next=...`.
   - No confirmed device and `EnforceAdmin == true` (default) -> redirected to `<admin>/2fa/setup/?_next=...`.
   - No confirmed device and `EnforceAdmin == false` -> allowed through (users can still opt in via the footer menu).
3. **`admin.HOOK_TPL_FOOTER_MENU`** adds a **Two-Factor Auth** link to the admin sidebar footer menu.
4. **`core.SIGNAL_USER_LOGGED_OUT`** automatically clears the session's 2FA verification marker on logout.

## Auth Decoupling

Users are read solely via `authentication.Retrieve(r)` (`github.com/Nigel2392/mux/v2/middleware/authentication`).

- **User key** (stored in `TOTPDevice.UserKey` and matched against the session):
  1. `WithUserKeyFunc(...)` if provided
  2. `user.(interface{ TwoFactorKey() string })` if implemented
  3. `attrs.PrimaryKey(ctx, user)` if the user implements `attrs.Definer`
  4. `attrs.ToString(user)` fallback
- **Account label** (shown in `otpauth://totp/<issuer>:<label>`):
  1. `WithUserLabelFunc(...)` if provided
  2. `user.(interface{ TwoFactorLabel() string })` if implemented
  3. `Email` or `Username` field on `attrs.Definer`
  4. `attrs.ToString(user)` fallback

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

Options override settings when specified:

- `WithIssuer(string)`
- `WithEnforceAdmin(bool)`
- `WithMaxAttempts(int64)`
- `WithRatePeriod(time.Duration)`
- `WithBanDuration(time.Duration)`
- `WithRateBackend(rate.LimitBackend)` — defaults to `cache.Default()` if configured, else an in-memory cache
- `WithRateLimiter(rate.RateLimit[string])` — supply a custom `github.com/Nigel2392/rate` limiter (e.g. Redis-backed or with custom ACLs)
- `WithUserKeyFunc(func(context.Context, authentication.User) (string, error))`
- `WithUserLabelFunc(func(context.Context, authentication.User) string)`
- `WithQRCodeFunc(func(uri string) template.HTML)` — override the default built-in inline SVG QR code renderer (`RenderQRCodeSVG`) on the setup page
- `WithAdminSites(...*admin.Admin)` — restrict 2FA hooks to specific admin site instances

## Security Properties

- **Replay protection**: `TOTPDevice.LastUsedStep` rejects any TOTP code from the same or earlier 30-second window.
- **Cross-session rate limiting**: powered by `github.com/Nigel2392/rate` keyed by `UserKey`, so opening new sessions cannot bypass attempt limits. Successful verification resets the counter.
- **Session fixation protection**: `sess.RenewToken()` is called upon completing setup or verification.
- **Setup & disable protection**: an already-enrolled user must have a 2FA-verified session before accessing `2fa/setup/` or `2fa/disable/`.
- **Encrypted secrets & hashed recovery codes**: TOTP secrets are stored AES-256-GCM encrypted (AAD bound to `UserKey`); recovery codes are stored HMAC-SHA256 hashed and deleted on first use.

## CLI Recovery

If an admin loses both their authenticator and recovery codes, remove their device via the registered command:

```bash
go run ./src reset-2fa <user_key>
```
