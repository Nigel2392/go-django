//go:build test
// +build test

package twofactor_test

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Nigel2392/cache"
	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/contrib/twofactor"
	"github.com/Nigel2392/go-django/djester"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core"
	"github.com/Nigel2392/go-django/src/core/secrets"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/justinas/nosurf"
	_ "github.com/mattn/go-sqlite3"
)

// mockUser implements authentication.User directly without importing contrib/auth.
type mockUser struct {
	Key           string
	Label         string
	Authenticated bool
	Administrator bool
}

func (u *mockUser) IsAuthenticated() bool  { return u != nil && u.Authenticated }
func (u *mockUser) IsAdmin() bool          { return u != nil && u.Administrator }
func (u *mockUser) TwoFactorKey() string   { return u.Key }
func (u *mockUser) TwoFactorLabel() string { return u.Label }
func (u *mockUser) String() string         { return u.Label }

func TestTOTP_RFC6238Vectors(t *testing.T) {
	// RFC 6238 Appendix B SHA-1 test secret: ASCII "12345678901234567890"
	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

	vectors := []struct {
		unix int64
		want string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	}

	for _, tc := range vectors {
		at := time.Unix(tc.unix, 0).UTC()
		got, err := twofactor.TOTPCode(secret, at)
		if err != nil {
			t.Fatalf("TOTPCode(%d) error: %v", tc.unix, err)
		}
		if got != tc.want {
			t.Fatalf("TOTPCode(%d) = %q, want %q", tc.unix, got, tc.want)
		}
		formatted := got[:3] + " " + got[3:]
		step, ok := twofactor.VerifyTOTP(secret, formatted, at.Add(30*time.Second), 0)
		if !ok || step != tc.unix/30 {
			t.Fatalf("VerifyTOTP(+30s skew) = (%d, %v), want (%d, true)", step, ok, tc.unix/30)
		}
		if _, ok := twofactor.VerifyTOTP(secret, got, at, step); ok {
			t.Fatalf("VerifyTOTP allowed replay for step %d", step)
		}
	}

	if got := twofactor.FormatSecret("JBSWY3DPEHPK3PXP"); got != "JBSW Y3DP EHPK 3PXP" {
		t.Fatalf("FormatSecret = %q", got)
	}
	uri := twofactor.ProvisioningURI("My App", "alice@example.com", "JBSWY3DPEHPK3PXP")
	if !strings.HasPrefix(uri, "otpauth://totp/My%20App:alice@example.com?") ||
		!strings.Contains(uri, "secret=JBSWY3DPEHPK3PXP") ||
		!strings.Contains(uri, "issuer=My+App") {
		t.Fatalf("unexpected ProvisioningURI: %q", uri)
	}
}

func TestEncryptDecryptSecret(t *testing.T) {
	primary := []byte("short-key")
	newKey := []byte("brand-new-rotated-secret-key-with-arbitrary-length")

	enc, err := twofactor.EncryptSecret(primary, "user-42", "JBSWY3DPEHPK3PXP")
	if err != nil {
		t.Fatalf("EncryptSecret failed: %v", err)
	}
	if strings.Contains(enc, "JBSWY3DPEHPK3PXP") {
		t.Fatal("ciphertext leaked plaintext secret")
	}

	plain, err := twofactor.DecryptSecret(primary, nil, "user-42", enc)
	if err != nil || plain != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("DecryptSecret = (%q, %v), want plaintext", plain, err)
	}
	if _, err := twofactor.DecryptSecret(primary, nil, "user-99", enc); err == nil {
		t.Fatal("DecryptSecret succeeded with mismatched userKey AAD")
	}
	plain, err = twofactor.DecryptSecret(newKey, [][]byte{primary}, "user-42", enc)
	if err != nil || plain != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("DecryptSecret with fallback = (%q, %v), want plaintext", plain, err)
	}
}

func TestRecoveryCodes(t *testing.T) {
	key := []byte("test-recovery-secret-key")
	codes, err := twofactor.GenerateRecoveryCodes(8)
	if err != nil || len(codes) != 8 {
		t.Fatalf("GenerateRecoveryCodes = (%d, %v)", len(codes), err)
	}

	hashes := make([]string, len(codes))
	for i, c := range codes {
		if len(c) != 9 || c[4] != '-' {
			t.Fatalf("unexpected recovery code format: %q", c)
		}
		hashes[i] = twofactor.HashRecoveryCode(key, "u1", c)
	}

	if _, ok := twofactor.RedeemRecoveryCode(key, nil, "u2", hashes, codes[0]); ok {
		t.Fatal("recovery code redeemed for wrong user")
	}

	normalized := strings.ToLower(strings.ReplaceAll(codes[0], "-", ""))
	remaining, ok := twofactor.RedeemRecoveryCode(key, nil, "u1", hashes, normalized)
	if !ok || len(remaining) != 7 {
		t.Fatalf("RedeemRecoveryCode = (len=%d, %v), want (7, true)", len(remaining), ok)
	}
	if _, ok := twofactor.RedeemRecoveryCode(key, nil, "u1", remaining, codes[0]); ok {
		t.Fatal("recovery code was redeemed twice")
	}
}

var (
	reSecret        = regexp.MustCompile(`<code class="twofactor-secret__value">([^<]+)</code>`)
	reRecoveryCodes = regexp.MustCompile(`<li class="twofactor-codes__item">([^<]+)</li>`)
	reCSRFToken     = regexp.MustCompile(`name="csrf_token"\s+value="([^"]+)"`)
)

func sessionCookieValue(client *http.Client, rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || client.Jar == nil {
		return ""
	}
	for _, c := range client.Jar.Cookies(u) {
		if c.Name == "session" {
			return c.Value
		}
	}
	return ""
}

func TestAdminIntegration(t *testing.T) {
	db, err := drivers.Open(
		context.Background(),
		"sqlite3",
		"file:twofactor_test?mode=memory&cache=shared&_busy_timeout=5000",
		drivers.SQLDBOption(func(_ string, sqlDB *sql.DB) error {
			sqlDB.SetMaxOpenConns(1)
			return nil
		}),
	)
	if err != nil {
		t.Fatalf("open sqlite test db: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	var mu sync.Mutex
	now := time.Unix(1_700_000_010, 0).UTC()
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}
	currentTime := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	adm := admin.NewAdmin(admin.AdminSite.Name(), "/staff2fa", admin.Config{
		Dependencies: []string{"messages", "session"},
		HomeView:     admin.HomeView,
		Authenticate: admin.ViewAuthentication{
			LoginHandler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("custom-login-page"))
			},
			LogoutFn: func(r *http.Request) error {
				_ = core.SIGNAL_USER_LOGGED_OUT.Send(r.Context(), core.UserWithRequest{Req: r})
				return nil
			},
		},
	})

	otherAdm := admin.NewAdmin("otheradmin", "/otheradmin", admin.Config{
		Dependencies: []string{"messages", "session"},
		HomeView:     admin.HomeView,
		Authenticate: admin.ViewAuthentication{
			LoginHandler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("other-login-page"))
			},
		},
	})

	tfApp := twofactor.NewAppConfig(
		twofactor.WithIssuer("TestAdmin"),
		twofactor.WithMaxAttempts(3),
		twofactor.WithNowFunc(currentTime),
		twofactor.WithRateBackend(cache.NewMemoryCache(time.Minute)),
	).(*twofactor.App)

	prevGlobal := django.Global
	t.Cleanup(func() { django.Global = prevGlobal })

	dj := &djester.Tester{
		Settings: map[string]any{
			django.APPVAR_ALLOWED_HOSTS:  []string{"*"},
			django.APPVAR_DISABLE_NOSURF: true,
			django.APPVAR_DEBUG:          true,
			django.APPVAR_DATABASE:       db,
			secrets.APPVAR_SECRET_KEY:    "test-secret-key-for-twofactor-suite",
		},
		Apps: []djester.AppInitFuncOrAppConfig{
			session.NewAppConfig,
			messages.NewAppConfig,
			adm,
			otherAdm,
			tfApp,
		},
		Auth: &djester.TesterAuth{
			UnauthenticatedUser: func() authentication.User {
				return &mockUser{Authenticated: false}
			},
			Users: map[string]authentication.User{
				"normal": &mockUser{Key: "normal-1", Label: "normal@example.com", Authenticated: true, Administrator: false},
				"admin":  &mockUser{Key: "admin-1", Label: "boss@example.com", Authenticated: true, Administrator: true},
				"opt":    &mockUser{Key: "opt-1", Label: "opt@example.com", Authenticated: true, Administrator: true},
				"cli":    &mockUser{Key: "cli-1", Label: "cli@example.com", Authenticated: true, Administrator: true},
				"race0":  &mockUser{Key: "race-0", Label: "race0@example.com", Authenticated: true, Administrator: true},
				"race1":  &mockUser{Key: "race-1", Label: "race1@example.com", Authenticated: true, Administrator: true},
				"race2":  &mockUser{Key: "race-2", Label: "race2@example.com", Authenticated: true, Administrator: true},
				"victim": &mockUser{Key: "victim-1", Label: "victim@example.com", Authenticated: true, Administrator: true},
				"xss":    &mockUser{Key: "xss-1", Label: `<script>alert("xss")</script>`, Authenticated: true, Administrator: true},
				"csrf":   &mockUser{Key: "csrf-1", Label: "csrf@example.com", Authenticated: true, Administrator: true},
			},
		},
	}

	if err := dj.Setup(djester.TW(t)); err != nil {
		t.Fatalf("dj.Setup failed: %v", err)
	}
	dj.Client().CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	t.Cleanup(func() { _ = dj.Close() })

	t.Run("EnforcedFlowAndRateLimit", func(t *testing.T) {
		// 1. Unauthenticated requests to 2fa routes redirect to login
		for _, p := range []string{"/staff2fa/2fa/setup/", "/staff2fa/2fa/verify/", "/staff2fa/2fa/disable/"} {
			resp, err := dj.Get(p, nil, nil)
			if err != nil {
				t.Fatalf("GET %s: %v", p, err)
			}
			if resp.StatusCode != http.StatusFound || !strings.HasPrefix(resp.Header.Get("Location"), "/staff2fa/login/") {
				t.Fatalf("unauthenticated GET %s = (%d, %q), want 302 to login", p, resp.StatusCode, resp.Header.Get("Location"))
			}
		}

		// 2. Non-admin authenticated user redirected to relogin
		if _, err := dj.Login("normal"); err != nil {
			t.Fatalf("login normal: %v", err)
		}
		resp, err := dj.Get("/staff2fa/2fa/setup/", nil, nil)
		if err != nil {
			t.Fatalf("GET setup: %v", err)
		}
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/staff2fa/relogin/") {
			t.Fatalf("non-admin GET setup = (%d, %q), want 303 to relogin", resp.StatusCode, resp.Header.Get("Location"))
		}

		// 3. Enforced admin without 2FA redirected from /staff2fa/ to setup
		if _, err := dj.Login("admin"); err != nil {
			t.Fatalf("login admin: %v", err)
		}
		resp, _ = dj.Get("/staff2fa/", nil, nil)
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/staff2fa/2fa/setup/?_next=%2Fstaff2fa%2F" {
			t.Fatalf("unenrolled admin GET /staff2fa/ = (%d, %q)", resp.StatusCode, resp.Header.Get("Location"))
		}

		// 4. GET setup page renders login styling, QR slot, and secret
		resp, _ = dj.Get("/staff2fa/2fa/setup/", nil, url.Values{"_next": {"/staff2fa/"}})
		body, _ := resp.HTML()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET setup = %d, want 200\n%s", resp.StatusCode, body)
		}
		if !strings.Contains(body, "admin/css/login.css") || !strings.Contains(body, "login-container") || !strings.Contains(body, `aria-label="QR Code"`) || !strings.Contains(body, "<svg ") {
			t.Fatalf("setup template missing expected admin login styling/SVG QR:\n%s", body)
		}
		m := reSecret.FindStringSubmatch(body)
		if len(m) != 2 {
			t.Fatalf("could not extract secret from setup page:\n%s", body)
		}
		secret := strings.ReplaceAll(m[1], " ", "")

		// 5. Invalid setup code stays 200 with form error
		resp, _ = dj.PostForm("/staff2fa/2fa/setup/", nil, url.Values{"_next": {"/staff2fa/"}}, map[string]any{"code": "000000"})
		body, _ = resp.HTML()
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Invalid verification code") {
			t.Fatalf("invalid setup code = (%d), expected error in body:\n%s", resp.StatusCode, body)
		}

		// 6. Valid TOTP code confirms device and shows 8 recovery codes once
		setupCode, err := twofactor.TOTPCode(secret, currentTime())
		if err != nil {
			t.Fatalf("TOTPCode: %v", err)
		}
		resp, _ = dj.PostForm("/staff2fa/2fa/setup/", nil, url.Values{"_next": {"/staff2fa/"}}, map[string]any{"code": setupCode})
		body, _ = resp.HTML()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("valid setup POST = %d, want 200 recovery codes page\n%s", resp.StatusCode, body)
		}
		matches := reRecoveryCodes.FindAllStringSubmatch(body, -1)
		if len(matches) != 8 {
			t.Fatalf("expected 8 recovery codes, got %d:\n%s", len(matches), body)
		}
		recoveryCode0 := matches[0][1]

		// 7. Session is now verified: admin home returns 200 and footer menu links to Two-Factor Auth
		resp, _ = dj.Get("/staff2fa/", nil, nil)
		body, _ = resp.HTML()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /staff2fa/ after setup = %d, want 200", resp.StatusCode)
		}
		if !strings.Contains(body, "/staff2fa/2fa/setup/") {
			t.Fatalf("expected admin footer menu to contain 2FA management link")
		}
		accIdx := strings.Index(body, "Account Details")
		tfIdx := strings.Index(body, "/staff2fa/2fa/setup/")
		logoutIdx := strings.Index(body, "/staff2fa/logout/")
		if accIdx < 0 || tfIdx <= accIdx || logoutIdx <= tfIdx {
			t.Fatalf("expected Two-Factor Auth inside Account Details dropdown before Logout (acc=%d tf=%d logout=%d)", accIdx, tfIdx, logoutIdx)
		}

		// 8. Verified session visiting /staff2fa/2fa/setup/ sees manage page inside full admin base layout (not login card)
		resp, _ = dj.Get("/staff2fa/2fa/setup/", nil, nil)
		body, _ = resp.HTML()
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "/staff2fa/2fa/disable/") || !strings.Contains(body, `id="sidebar"`) || strings.Contains(body, "admin/css/login.css") {
			t.Fatalf("verified GET setup = %d, expected admin base manage page without login.css:\n%s", resp.StatusCode, body)
		}

		// Verified session visiting /staff2fa/2fa/disable/ also renders inside full admin base layout
		resp, _ = dj.Get("/staff2fa/2fa/disable/", nil, nil)
		body, _ = resp.HTML()
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="sidebar"`) || strings.Contains(body, "admin/css/login.css") {
			t.Fatalf("verified GET disable = %d, expected admin base disable page without login.css:\n%s", resp.StatusCode, body)
		}

		// 9. Logout clears 2FA session; re-login requires 2FA verify
		if _, err := dj.Logout(); err != nil {
			t.Fatalf("logout: %v", err)
		}
		if _, err := dj.Login("admin"); err != nil {
			t.Fatalf("re-login admin: %v", err)
		}
		resp, _ = dj.Get("/staff2fa/", nil, nil)
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/staff2fa/2fa/verify/?_next=%2Fstaff2fa%2F" {
			t.Fatalf("re-logged session GET /staff2fa/ = (%d, %q)", resp.StatusCode, resp.Header.Get("Location"))
		}

		// Unverified session cannot access setup or disable directly
		resp, _ = dj.Get("/staff2fa/2fa/setup/", nil, nil)
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/staff2fa/2fa/verify/") {
			t.Fatalf("unverified GET setup = (%d, %q), want redirect to verify", resp.StatusCode, resp.Header.Get("Location"))
		}
		resp, _ = dj.Get("/staff2fa/2fa/disable/", nil, nil)
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/staff2fa/2fa/verify/") {
			t.Fatalf("unverified GET disable = (%d, %q), want redirect to verify", resp.StatusCode, resp.Header.Get("Location"))
		}

		// Replay of the exact code used during setup must be rejected
		resp, _ = dj.PostForm("/staff2fa/2fa/verify/", nil, url.Values{"_next": {"/staff2fa/"}}, map[string]any{"code": setupCode})
		body, _ = resp.HTML()
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Invalid verification code") {
			t.Fatalf("replayed TOTP code was not rejected: status=%d", resp.StatusCode)
		}

		// Advance clock by 30s -> valid TOTP succeeds and resets rate limit
		advance(30 * time.Second)
		nextCode, _ := twofactor.TOTPCode(secret, currentTime())
		resp, _ = dj.PostForm("/staff2fa/2fa/verify/", nil, url.Values{"_next": {"/staff2fa/"}}, map[string]any{"code": nextCode})
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/staff2fa/" {
			t.Fatalf("valid verify POST = (%d, %q), want 303 to /staff2fa/", resp.StatusCode, resp.Header.Get("Location"))
		}
		resp, _ = dj.Get("/staff2fa/", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /staff2fa/ after verify = %d, want 200", resp.StatusCode)
		}

		// 10. Single-use recovery code works once, then rejected on replay
		_, _ = dj.Logout()
		_, _ = dj.Login("admin")
		resp, _ = dj.PostForm("/staff2fa/2fa/verify/", nil, url.Values{"_next": {"/staff2fa/"}}, map[string]any{"code": recoveryCode0})
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/staff2fa/" {
			t.Fatalf("recovery code verify = (%d, %q), want 303", resp.StatusCode, resp.Header.Get("Location"))
		}

		_, _ = dj.Logout()
		_, _ = dj.Login("admin")
		resp, _ = dj.PostForm("/staff2fa/2fa/verify/", nil, nil, map[string]any{"code": recoveryCode0})
		body, _ = resp.HTML()
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Invalid verification code") {
			t.Fatalf("replayed recovery code was not rejected: status=%d", resp.StatusCode)
		}

		// 11. Nigel2392/rate blocks after MaxAttempts (3) even across a brand-new session
		for i := 0; i < 2; i++ {
			resp, _ = dj.PostForm("/staff2fa/2fa/verify/", nil, nil, map[string]any{"code": "999999"})
			body, _ = resp.HTML()
			if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Invalid verification code") {
				t.Fatalf("attempt %d expected invalid code error, got status=%d", i+2, resp.StatusCode)
			}
		}

		// Fresh cookie jar simulates opening a new session to bypass session-only limits
		jar, _ := cookiejar.New(nil)
		dj.Client().Jar = jar
		if _, err := dj.Login("admin"); err != nil {
			t.Fatalf("fresh session login: %v", err)
		}
		advance(30 * time.Second)
		validWhileBanned, _ := twofactor.TOTPCode(secret, currentTime())
		resp, _ = dj.PostForm("/staff2fa/2fa/verify/", nil, nil, map[string]any{"code": validWhileBanned})
		body, _ = resp.HTML()
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Too many failed attempts") {
			t.Fatalf("expected rate limit block across new session, got status=%d\n%s", resp.StatusCode, body)
		}
	})

	t.Run("OptionalModeAndDisable", func(t *testing.T) {
		tfApp.EnforceAdmin.Set(false)
		t.Cleanup(func() { tfApp.EnforceAdmin.Set(true) })

		_, _ = dj.Logout()
		if _, err := dj.Login("opt"); err != nil {
			t.Fatalf("login opt: %v", err)
		}

		// Unenrolled admin accesses /staff2fa/ directly when EnforceAdmin is false
		resp, _ := dj.Get("/staff2fa/", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("optional mode unenrolled GET /staff2fa/ = %d, want 200", resp.StatusCode)
		}

		// Voluntarily enroll
		resp, _ = dj.Get("/staff2fa/2fa/setup/", nil, nil)
		body, _ := resp.HTML()
		m := reSecret.FindStringSubmatch(body)
		if len(m) != 2 {
			t.Fatalf("missing secret in setup page")
		}
		secret := strings.ReplaceAll(m[1], " ", "")
		code, _ := twofactor.TOTPCode(secret, currentTime())
		resp, _ = dj.PostForm("/staff2fa/2fa/setup/", nil, nil, map[string]any{"code": code})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("confirm setup = %d, want 200", resp.StatusCode)
		}

		// Once enrolled, new session IS challenged even though EnforceAdmin is false
		_, _ = dj.Logout()
		_, _ = dj.Login("opt")
		resp, _ = dj.Get("/staff2fa/", nil, nil)
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/staff2fa/2fa/verify/") {
			t.Fatalf("enrolled admin in optional mode GET /staff2fa/ = (%d, %q), want redirect to verify", resp.StatusCode, resp.Header.Get("Location"))
		}

		// Verify, then disable 2FA
		advance(30 * time.Second)
		code2, _ := twofactor.TOTPCode(secret, currentTime())
		resp, _ = dj.PostForm("/staff2fa/2fa/verify/", nil, nil, map[string]any{"code": code2})
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("verify status = %d, want 303", resp.StatusCode)
		}

		advance(30 * time.Second)
		code3, _ := twofactor.TOTPCode(secret, currentTime())
		resp, _ = dj.PostForm("/staff2fa/2fa/disable/", nil, nil, map[string]any{"code": code3})
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/staff2fa/" {
			t.Fatalf("disable status = (%d, %q), want 303 to /staff2fa/", resp.StatusCode, resp.Header.Get("Location"))
		}

		dev, err := twofactor.DeviceForUser(context.Background(), admin.AdminSite.Name(), "opt-1")
		if err != nil || dev != nil {
			t.Fatalf("expected device deleted after disable, got (%v, %v)", dev, err)
		}
	})

	t.Run("Reset2FACommandAndScopedStorage", func(t *testing.T) {
		_, _ = dj.Logout()
		if _, err := dj.Login("cli"); err != nil {
			t.Fatalf("login cli: %v", err)
		}
		resp, _ := dj.Get("/staff2fa/2fa/setup/", nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET setup = %d", resp.StatusCode)
		}
		dev, err := twofactor.DeviceForUser(context.Background(), admin.AdminSite.Name(), "cli-1")
		if err != nil || dev == nil {
			t.Fatalf("expected admin device to exist: (%v, %v)", dev, err)
		}

		// Use twofactor directly as scoped storage/engine for a separate "frontend" surface on the SAME userKey!
		feDev, feSecret, err := tfApp.BeginSetup(context.Background(), "frontend", "cli-1")
		if err != nil || feDev == nil || feSecret == "" {
			t.Fatalf("frontend BeginSetup failed: (%v, %q, %v)", feDev, feSecret, err)
		}
		feCode, _ := twofactor.TOTPCode(feSecret, currentTime())
		feCodes, err := tfApp.ConfirmSetup(context.Background(), "frontend", "cli-1", feCode)
		if err != nil || len(feCodes) != 8 {
			t.Fatalf("frontend ConfirmSetup failed: (%d, %v)", len(feCodes), err)
		}
		// Frontend code must NOT validate against admin scope
		advance(30 * time.Second)
		feCode2, _ := twofactor.TOTPCode(feSecret, currentTime())
		if err := tfApp.VerifyCode(context.Background(), admin.AdminSite.Name(), "cli-1", feCode2); err == nil {
			t.Fatal("frontend TOTP code validated against admin scope!")
		}
		if err := tfApp.VerifyCode(context.Background(), "frontend", "cli-1", feCode2); err != nil {
			t.Fatalf("frontend VerifyCode failed: %v", err)
		}

		// Scoped reset-2fa removes ONLY "frontend", leaving admin intact
		cmds := tfApp.Commands()
		if len(cmds) != 1 || cmds[0].Name() != "reset-2fa" {
			t.Fatalf("unexpected commands: %v", cmds)
		}
		if err := cmds[0].Exec(nil, []string{"frontend", "cli-1"}); err != nil {
			t.Fatalf("scoped reset-2fa failed: %v", err)
		}
		if d, _ := twofactor.DeviceForUser(context.Background(), "frontend", "cli-1"); d != nil {
			t.Fatal("expected frontend device deleted")
		}
		if d, _ := twofactor.DeviceForUser(context.Background(), admin.AdminSite.Name(), "cli-1"); d == nil {
			t.Fatal("scoped reset-2fa deleted admin device!")
		}

		// Unscoped reset-2fa removes remaining devices for cli-1
		if err := cmds[0].Exec(nil, []string{"cli-1"}); err != nil {
			t.Fatalf("reset-2fa failed: %v", err)
		}
		dev, err = twofactor.DeviceForUser(context.Background(), admin.AdminSite.Name(), "cli-1")
		if err != nil || dev != nil {
			t.Fatalf("expected device deleted after reset-2fa, got (%v, %v)", dev, err)
		}
		if err := cmds[0].Exec(nil, []string{"cli-1"}); err == nil {
			t.Fatal("expected error when resetting non-existent user")
		}
	})

	t.Run("Security_HeadersOpenRedirectsAndSessionRotation", func(t *testing.T) {
		jar, _ := cookiejar.New(nil)
		dj.Client().Jar = jar
		if _, err := dj.Login("victim"); err != nil {
			t.Fatalf("login victim: %v", err)
		}

		// 1. Open redirect attempts on unconfirmed verify -> setup redirect
		evilTargets := []string{
			"https://evil.com/phish",
			"//evil.com/phish",
			`/\evil.com`,
			"javascript:alert(1)",
			"///evil.com",
			"%2f%2fevil.com",
		}
		for _, evil := range evilTargets {
			resp, _ := dj.Get("/staff2fa/2fa/verify/", nil, url.Values{"_next": {evil}})
			loc := resp.Header.Get("Location")
			if loc != "/staff2fa/2fa/setup/" {
				t.Fatalf("verify->setup forwarded unsafe _next %q as %q", evil, loc)
			}
			if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Pragma") != "no-cache" {
				t.Fatalf("missing no-store headers on verify redirect: Cache-Control=%q Pragma=%q", resp.Header.Get("Cache-Control"), resp.Header.Get("Pragma"))
			}
		}

		// 2. Setup page must set no-store headers and rotate session token on confirmation
		tokenBeforeSetup := sessionCookieValue(dj.Client().Client, dj.Server().URL)
		resp, _ := dj.Get("/staff2fa/2fa/setup/", nil, url.Values{"_next": {"https://evil.com"}})
		if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Pragma") != "no-cache" {
			t.Fatalf("setup page missing no-store headers: %v", resp.Header)
		}
		body, _ := resp.HTML()
		m := reSecret.FindStringSubmatch(body)
		if len(m) != 2 {
			t.Fatalf("missing secret on setup page")
		}
		secret := strings.ReplaceAll(m[1], " ", "")
		code, _ := twofactor.TOTPCode(secret, currentTime())

		resp, _ = dj.PostForm("/staff2fa/2fa/setup/", nil, url.Values{"_next": {"https://evil.com"}}, map[string]any{"code": code})
		body, _ = resp.HTML()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("setup confirm = %d, want 200", resp.StatusCode)
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("recovery codes page missing Cache-Control: no-store")
		}
		if strings.Contains(body, "evil.com") {
			t.Fatalf("recovery codes ContinueURL leaked unsafe _next:\n%s", body)
		}
		tokenAfterSetup := sessionCookieValue(dj.Client().Client, dj.Server().URL)
		if tokenBeforeSetup == "" || tokenAfterSetup == "" || tokenBeforeSetup == tokenAfterSetup {
			t.Fatalf("session token did not rotate on setup: before=%q after=%q", tokenBeforeSetup, tokenAfterSetup)
		}

		// 3. Stored DB secret & recovery codes must never be plaintext
		matches := reRecoveryCodes.FindAllStringSubmatch(body, -1)
		if len(matches) != 8 {
			t.Fatalf("expected 8 recovery codes, got %d", len(matches))
		}
		dev, err := twofactor.DeviceForUser(context.Background(), admin.AdminSite.Name(), "victim-1")
		if err != nil || dev == nil {
			t.Fatalf("load victim device: %v", err)
		}
		if strings.Contains(dev.Secret, secret) {
			t.Fatal("DB stored plaintext TOTP secret!")
		}
		for _, mc := range matches {
			for _, stored := range dev.RecoveryCodes.Data {
				if strings.EqualFold(stored, mc[1]) || strings.Contains(stored, strings.ReplaceAll(mc[1], "-", "")) {
					t.Fatal("DB stored plaintext recovery code!")
				}
			}
		}

		// 4. Verified user cannot overwrite secret via POST /2fa/setup/
		origSecret := dev.Secret
		advance(30 * time.Second)
		resp, _ = dj.PostForm("/staff2fa/2fa/setup/", nil, nil, map[string]any{"code": "123456"})
		devAfter, _ := twofactor.DeviceForUser(context.Background(), admin.AdminSite.Name(), "victim-1")
		if devAfter.Secret != origSecret {
			t.Fatal("verified POST /2fa/setup/ modified confirmed device secret!")
		}

		// 5. Unverified user cannot disable even with a valid TOTP code, nor overwrite secret via POST /2fa/setup/
		_, _ = dj.Logout()
		_, _ = dj.Login("victim")
		tokenBeforeVerify := sessionCookieValue(dj.Client().Client, dj.Server().URL)

		validNow, _ := twofactor.TOTPCode(secret, currentTime())
		resp, _ = dj.PostForm("/staff2fa/2fa/disable/", nil, nil, map[string]any{"code": validNow})
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/staff2fa/2fa/verify/") {
			t.Fatalf("unverified POST disable = (%d, %q), want redirect to verify", resp.StatusCode, resp.Header.Get("Location"))
		}
		if d, _ := twofactor.DeviceForUser(context.Background(), admin.AdminSite.Name(), "victim-1"); d == nil {
			t.Fatal("unverified POST disable deleted device!")
		}
		resp, _ = dj.PostForm("/staff2fa/2fa/setup/", nil, nil, map[string]any{"code": validNow})
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/staff2fa/2fa/verify/") {
			t.Fatalf("unverified POST setup = (%d, %q), want redirect to verify", resp.StatusCode, resp.Header.Get("Location"))
		}

		// 6. Open redirect attacks on POST /2fa/verify/ must fall back to /staff2fa/ + rotate session token
		for _, evil := range evilTargets {
			advance(30 * time.Second)
			c, _ := twofactor.TOTPCode(secret, currentTime())
			resp, _ = dj.PostForm("/staff2fa/2fa/verify/", nil, url.Values{"_next": {evil}}, map[string]any{"code": c})
			if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/staff2fa/" {
				t.Fatalf("verify POST with unsafe _next %q redirected to %q (status %d), want /staff2fa/", evil, resp.Header.Get("Location"), resp.StatusCode)
			}
			tokenAfterVerify := sessionCookieValue(dj.Client().Client, dj.Server().URL)
			if tokenAfterVerify == "" || tokenAfterVerify == tokenBeforeVerify {
				t.Fatalf("session token did not rotate on verify: before=%q after=%q", tokenBeforeVerify, tokenAfterVerify)
			}
			// Re-login to test next evil target
			_, _ = dj.Logout()
			_, _ = dj.Login("victim")
			tokenBeforeVerify = sessionCookieValue(dj.Client().Client, dj.Server().URL)
		}

		// 7. Rate-limited user submitting valid recovery code must NOT consume it!
		for i := 0; i < 3; i++ {
			_, _ = dj.PostForm("/staff2fa/2fa/verify/", nil, nil, map[string]any{"code": "000000"})
		}
		// 4th attempt is rate-limited even with a valid recovery code
		resp, _ = dj.PostForm("/staff2fa/2fa/verify/", nil, nil, map[string]any{"code": matches[0][1]})
		body, _ = resp.HTML()
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Too many failed attempts") {
			t.Fatalf("expected rate limit rejection, got status=%d", resp.StatusCode)
		}
		devCheck, _ := twofactor.DeviceForUser(context.Background(), admin.AdminSite.Name(), "victim-1")
		if len(devCheck.RecoveryCodes.Data) != 8 {
			t.Fatalf("rate-limited request consumed recovery code! remaining=%d, want 8", len(devCheck.RecoveryCodes.Data))
		}
	})

	t.Run("Security_ConcurrentReplayRaceConditions", func(t *testing.T) {
		// Helper to create an isolated HTTP client logged in as userAlias
		newLoggedInClient := func(userAlias string) *http.Client {
			jar, _ := cookiejar.New(nil)
			c := &http.Client{
				Jar: jar,
				CheckRedirect: func(*http.Request, []*http.Request) error {
					return http.ErrUseLastResponse
				},
			}
			resp, err := c.Post(dj.Server().URL+django.Reverse("djester:login", userAlias), "", nil)
			if err != nil {
				t.Fatalf("login %s: %v", userAlias, err)
			}
			_ = resp.Body.Close()
			return c
		}

		// 1. Concurrent POST /2fa/setup/ confirmation race on race0: only 1 of 6 goroutines may confirm
		setupClient := newLoggedInClient("race0")
		rGet, err := setupClient.Get(dj.Server().URL + "/staff2fa/2fa/setup/")
		if err != nil {
			t.Fatalf("GET setup: %v", err)
		}
		setupBytes := readBody(rGet)
		m := reSecret.FindStringSubmatch(setupBytes)
		if len(m) != 2 {
			t.Fatalf("missing secret for race0")
		}
		secret0 := strings.ReplaceAll(m[1], " ", "")
		setupCode0, _ := twofactor.TOTPCode(secret0, currentTime())

		const setupN = 6
		setupClients := make([]*http.Client, setupN)
		for i := range setupN {
			setupClients[i] = newLoggedInClient("race0")
		}
		var setupWins atomic.Int32
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range setupN {
			wg.Add(1)
			go func(c *http.Client) {
				defer wg.Done()
				<-start
				resp, err := c.PostForm(dj.Server().URL+"/staff2fa/2fa/setup/", url.Values{"code": {setupCode0}})
				if err != nil {
					return
				}
				b := readBody(resp)
				if ms := reRecoveryCodes.FindAllStringSubmatch(b, -1); len(ms) == 8 {
					setupWins.Add(1)
				}
			}(setupClients[i])
		}
		close(start)
		wg.Wait()
		if setupWins.Load() != 1 {
			t.Fatalf("concurrent setup confirmations = %d, want exactly 1", setupWins.Load())
		}

		// 2. Concurrent TOTP replay race on race1 (clean rate limit bucket): 8 goroutines submit the EXACT same valid TOTP code
		r1Client := newLoggedInClient("race1")
		r1Get, _ := r1Client.Get(dj.Server().URL + "/staff2fa/2fa/setup/")
		r1Body := readBody(r1Get)
		secret := strings.ReplaceAll(reSecret.FindStringSubmatch(r1Body)[1], " ", "")
		r1SetupCode, _ := twofactor.TOTPCode(secret, currentTime())
		r1Conf, _ := r1Client.PostForm(dj.Server().URL+"/staff2fa/2fa/setup/", url.Values{"code": {r1SetupCode}})
		_ = r1Conf.Body.Close()

		advance(30 * time.Second)
		sharedTOTP, _ := twofactor.TOTPCode(secret, currentTime())
		const totpN = 8
		totpClients := make([]*http.Client, totpN)
		for i := range totpN {
			totpClients[i] = newLoggedInClient("race1")
		}
		var totpWins atomic.Int32
		start2 := make(chan struct{})
		for i := range totpN {
			wg.Add(1)
			go func(c *http.Client) {
				defer wg.Done()
				<-start2
				resp, err := c.PostForm(dj.Server().URL+"/staff2fa/2fa/verify/", url.Values{"code": {sharedTOTP}})
				if err != nil {
					return
				}
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusSeeOther && resp.Header.Get("Location") == "/staff2fa/" {
					totpWins.Add(1)
				}
			}(totpClients[i])
		}
		close(start2)
		wg.Wait()
		if totpWins.Load() != 1 {
			t.Fatalf("concurrent TOTP replay wins = %d, want exactly 1", totpWins.Load())
		}

		// 3. Concurrent recovery code replay race on race2 (fresh rate limiter bucket!)
		r2Client := newLoggedInClient("race2")
		r2Get, _ := r2Client.Get(dj.Server().URL + "/staff2fa/2fa/setup/")
		r2Body := readBody(r2Get)
		r2Secret := strings.ReplaceAll(reSecret.FindStringSubmatch(r2Body)[1], " ", "")
		r2SetupCode, _ := twofactor.TOTPCode(r2Secret, currentTime())
		r2Conf, _ := r2Client.PostForm(dj.Server().URL+"/staff2fa/2fa/setup/", url.Values{"code": {r2SetupCode}})
		r2ConfBody := readBody(r2Conf)
		r2Rec := reRecoveryCodes.FindAllStringSubmatch(r2ConfBody, -1)[0][1]

		const recN = 8
		recClients := make([]*http.Client, recN)
		for i := range recN {
			recClients[i] = newLoggedInClient("race2")
		}
		var recWins atomic.Int32
		start3 := make(chan struct{})
		for i := range recN {
			wg.Add(1)
			go func(c *http.Client) {
				defer wg.Done()
				<-start3
				resp, err := c.PostForm(dj.Server().URL+"/staff2fa/2fa/verify/", url.Values{"code": {r2Rec}})
				if err != nil {
					return
				}
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusSeeOther && resp.Header.Get("Location") == "/staff2fa/" {
					recWins.Add(1)
				}
			}(recClients[i])
		}
		close(start3)
		wg.Wait()
		if recWins.Load() != 1 {
			t.Fatalf("concurrent recovery code replay wins = %d, want exactly 1", recWins.Load())
		}
	})

	t.Run("Security_XSSMalformedInputMultiSiteAndCSRF", func(t *testing.T) {
		jar, _ := cookiejar.New(nil)
		dj.Client().Jar = jar
		if _, err := dj.Login("xss"); err != nil {
			t.Fatalf("login xss: %v", err)
		}

		// 1. XSS payload in user label must be escaped on setup page
		resp, _ := dj.Get("/staff2fa/2fa/setup/", nil, nil)
		body, _ := resp.HTML()
		if strings.Contains(body, `<script>alert("xss")</script>`) {
			t.Fatalf("XSS payload rendered unescaped in setup page:\n%s", body)
		}

		// 2. Malformed inputs & SQLi payloads must be rejected safely (never 500 or 303)
		for _, bad := range []string{"", "123", "abcdef", "' OR 1=1--", strings.Repeat("9", 100)} {
			resp, _ = dj.PostForm("/staff2fa/2fa/setup/", nil, nil, map[string]any{"code": bad})
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("malformed code %q returned status %d, want 200 form error", bad, resp.StatusCode)
			}
		}

		// 3. Multi-admin site scope isolation: /otheradmin/ is independently gated under its own scope ("otheradmin")
		resp, _ = dj.Get("/otheradmin/", nil, nil)
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/otheradmin/2fa/setup/") {
			t.Fatalf("GET /otheradmin/ = (%d, %q), want 303 redirect to /otheradmin/2fa/setup/", resp.StatusCode, resp.Header.Get("Location"))
		}

		// 4. Empty userKey never satisfies IsSessionVerified
		req, _ := http.NewRequest(http.MethodGet, "/", nil)
		if twofactor.IsSessionVerified(req, admin.AdminSite.Name(), "") {
			t.Fatal("IsSessionVerified returned true for empty userKey")
		}

		// 5. Real CSRF enforcement via nosurf over TLS (strict origin/referer + masked csrf_token)
		csrfHandler := nosurf.New(dj.App.Mux)
		csrfHandler.SetFailureHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "csrf-failed: "+nosurf.Reason(r).Error(), http.StatusBadRequest)
		}))
		csrfSrv := httptest.NewTLSServer(csrfHandler)
		t.Cleanup(csrfSrv.Close)
		csrfJar, _ := cookiejar.New(nil)
		csrfClient := csrfSrv.Client()
		csrfClient.Jar = csrfJar
		csrfClient.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}

		// Authenticate csrf user via djester and copy session cookie to the CSRF-enforced client
		if _, err := dj.Login("csrf"); err != nil {
			t.Fatalf("login csrf: %v", err)
		}
		uMain, _ := url.Parse(dj.Server().URL)
		uSrv, _ := url.Parse(csrfSrv.URL)
		csrfJar.SetCookies(uSrv, dj.Client().Jar.Cookies(uMain))

		// GET /staff2fa/2fa/setup/ through nosurf -> extracts real masked csrf_token rendered by {{ csrf_field }}
		rSetup, err := csrfClient.Get(csrfSrv.URL + "/staff2fa/2fa/setup/")
		if err != nil {
			t.Fatalf("csrf GET setup: %v", err)
		}
		setupHTML := readBody(rSetup)
		tokenMatch := reCSRFToken.FindStringSubmatch(setupHTML)
		if len(tokenMatch) != 2 {
			t.Fatalf("setup template did not render csrf_token input:\n%s", setupHTML)
		}
		csrfSecret := strings.ReplaceAll(reSecret.FindStringSubmatch(setupHTML)[1], " ", "")
		csrfCode, _ := twofactor.TOTPCode(csrfSecret, currentTime())

		// POST WITHOUT csrf_token (even with matching Referer) MUST be rejected with 400 Bad Request
		reqNoCSRF, _ := http.NewRequest(http.MethodPost, csrfSrv.URL+"/staff2fa/2fa/setup/", strings.NewReader(url.Values{"code": {csrfCode}}.Encode()))
		reqNoCSRF.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		reqNoCSRF.Header.Set("Referer", csrfSrv.URL+"/staff2fa/2fa/setup/")
		rNoCSRF, err := csrfClient.Do(reqNoCSRF)
		if err != nil {
			t.Fatalf("POST without csrf: %v", err)
		}
		_ = rNoCSRF.Body.Close()
		if rNoCSRF.StatusCode != http.StatusBadRequest {
			t.Fatalf("POST /2fa/setup/ without csrf_token = %d, want 400 Bad Request", rNoCSRF.StatusCode)
		}

		// POST WITH valid csrf_token from {{ csrf_field }} MUST succeed
		reqWithCSRF, _ := http.NewRequest(http.MethodPost, csrfSrv.URL+"/staff2fa/2fa/setup/", strings.NewReader(url.Values{
			"csrf_token": {tokenMatch[1]},
			"code":       {csrfCode},
		}.Encode()))
		reqWithCSRF.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		reqWithCSRF.Header.Set("Referer", csrfSrv.URL+"/staff2fa/2fa/setup/")
		rWithCSRF, err := csrfClient.Do(reqWithCSRF)
		if err != nil {
			t.Fatalf("POST with csrf: %v", err)
		}
		confHTML := readBody(rWithCSRF)
		if rWithCSRF.StatusCode != http.StatusOK || len(reRecoveryCodes.FindAllStringSubmatch(confHTML, -1)) != 8 {
			t.Fatalf("POST /2fa/setup/ with valid csrf_token failed: status=%d body=%s", rWithCSRF.StatusCode, confHTML)
		}
	})
}

func readBody(resp *http.Response) string {
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}
