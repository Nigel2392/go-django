//go:build test
// +build test

package admin

import (
	"context"
	stderrors "errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin/searches"
	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/mux/v2"
)

func newAuthTestEnv(t *testing.T, authImpl Authentication) *testEnv {
	t.Helper()

	outsideApp := apps.NewAppConfig("outside")
	outsideApp.Routing = func(m mux.Multiplexer) {
		m.Get("/outside-protected/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			autherrors.Fail(http.StatusUnauthorized, "outside auth required", r.URL.Path)
		}), "outside_protected")
	}

	return newTestEnv(t, "staff", "/staff",
		withAdminConfig(Config{
			Dependencies: []string{"messages"},
			HomeView:     HomeView,
			SearchView:   SearchView,
			Authenticate: authImpl,
		}),
		withExtraApps(outsideApp),
		withAdminApp(&Application{
			Name:            "testapp",
			Label:           "Test App",
			EnableIndexView: true,
		}, newTestSearchableListModelConfig[*TestItem](
			ModelOptions[*TestItem]{Model: &TestItem{}},
			AdminListView[*TestItem]{},
			func(r *http.Request, adm *Admin, m Model) *searches.SearchOptions {
				return defaultTestSearchOptions(adm, m, []string{"Name"}, searches.NewSearchField("Name__icontains"))
			},
		)),
	)
}

func TestAuthMiddlewareRedirectsUnauthenticatedAndNonAdmin(t *testing.T) {
	perms := newMockPermissionTester(false)
	env := newAuthTestEnv(t, newMockFormAuth())
	env.SetPermissions(perms)

	protectedPaths := []string{
		"/staff/",
		"/staff/apps/testapp/",
		"/staff/apps/testapp/test_item/",
		"/staff/search/",
	}

	// 1. Unauthenticated requests redirect 302 to /staff/login/?_next=<path>
	env.SetUser(&TestUser{Username: "anon", LoggedIn: false, IsAdministrator: false})
	for _, path := range protectedPaths {
		t.Run("unauthenticated:"+path, func(t *testing.T) {
			rec := env.Get(path)
			if rec.Code != http.StatusFound {
				t.Fatalf("GET %s status = %d, want 302 Found", path, rec.Code)
			}
			loc := rec.Header().Get("Location")
			wantLoc := "/staff/login/?_next=" + url.QueryEscape(path)
			if loc != wantLoc {
				t.Fatalf("GET %s Location = %q, want %q", path, loc, wantLoc)
			}
			if strings.Contains(loc, "/admin/") {
				t.Fatalf("redirect Location %q leaked /admin/", loc)
			}
		})
	}

	// Verify outside-admin 401 is NOT hijacked by admin's AUTH_ERROR_HOOK
	outRec := env.Get("/outside-protected/")
	if outRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected non-admin auth error to stay 401, got %d (Location=%q)", outRec.Code, outRec.Header().Get("Location"))
	}

	// 2. Authenticated non-admin without staff:access_admin redirects 303 to /staff/relogin/?_next=<path>
	env.SetUser(&TestUser{Username: "normal", LoggedIn: true, IsAdministrator: false})
	for _, path := range protectedPaths {
		t.Run("non-admin:"+path, func(t *testing.T) {
			rec := env.Get(path)
			if rec.Code != http.StatusSeeOther {
				t.Fatalf("GET %s status = %d, want 303 SeeOther", path, rec.Code)
			}
			loc := rec.Header().Get("Location")
			wantLoc := "/staff/relogin/?_next=" + url.QueryEscape(path)
			if loc != wantLoc {
				t.Fatalf("GET %s Location = %q, want %q", path, loc, wantLoc)
			}
		})
	}

	// 3. Authenticated user with staff:access_admin can access /staff/
	perms.Grant("staff:access_admin")
	rec := env.Get("/staff/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /staff/ with staff:access_admin status = %d, want 200 OK", rec.Code)
	}

	// 4. Authenticated superuser (IsAdmin) can access protected routes
	perms.Deny("staff:access_admin")
	env.SetUser(&TestUser{Username: "super", LoggedIn: true, IsAdministrator: true})
	for _, path := range protectedPaths {
		rec := env.Get(path)
		if rec.Code != http.StatusOK {
			t.Fatalf("superuser GET %s status = %d, want 200 OK\nbody: %s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestAuthLoginFormGetAndPost(t *testing.T) {
	perms := newMockPermissionTester(false)
	formAuth := newMockFormAuth()
	env := newAuthTestEnv(t, formAuth)
	env.SetPermissions(perms)

	var loginFailedFired bool
	recv, err := core.SIGNAL_LOGIN_FAILED.Listen(t.Context(), func(_ context.Context, _ signals.Signal[*http.Request], _ *http.Request) error {
		loginFailedFired = true
		return nil
	})
	if err != nil {
		t.Fatalf("failed to listen to SIGNAL_LOGIN_FAILED: %v", err)
	}
	t.Cleanup(func() {
		_ = core.SIGNAL_LOGIN_FAILED.Disconnect(context.Background(), recv)
	})

	// Unauthenticated GET /staff/login/
	rec := env.Get("/staff/login/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /staff/login/ status = %d, want 200 OK\n%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "admin/css/login.css") {
		t.Fatalf("expected login page to include admin/css/login.css")
	}
	if strings.Contains(body, `action="/admin/`) || strings.Contains(body, `href="/admin/`) {
		t.Fatalf("login page leaked hardcoded /admin/ route:\n%s", body)
	}
	doc := env.ParseHTML(rec)
	action, exists := doc.Find("form").Attr("action")
	if !exists || action != "/staff/login/" {
		t.Fatalf("login form action = %q (exists=%v), want /staff/login/", action, exists)
	}

	// Unauthenticated GET /staff/login/?_next=/staff/apps/testapp/ preserves next in LoginURL
	recNext := env.Get("/staff/login/?_next=%2Fstaff%2Fapps%2Ftestapp%2F")
	if recNext.Code != http.StatusOK {
		t.Fatalf("GET /staff/login/?_next=... status = %d, want 200 OK", recNext.Code)
	}
	docNext := env.ParseHTML(recNext)
	actionNext, _ := docNext.Find("form").Attr("action")
	if actionNext != "/staff/login/?_next=%2Fstaff%2Fapps%2Ftestapp%2F" {
		t.Fatalf("login form action with next = %q", actionNext)
	}

	// Invalid POST re-renders 200 with error and fires SIGNAL_LOGIN_FAILED
	badRec := env.PostForm("/staff/login/", url.Values{
		"username": {"admin"},
		"password": {"wrong"},
	})
	if badRec.Code != http.StatusOK {
		t.Fatalf("invalid login POST status = %d, want 200 OK", badRec.Code)
	}
	if !loginFailedFired {
		t.Fatal("expected core.SIGNAL_LOGIN_FAILED to fire on invalid login")
	}
	if !strings.Contains(badRec.Body.String(), "invalid credentials") {
		t.Fatalf("expected invalid credentials error in rendered login form")
	}

	// Valid POST without next redirects to /staff/
	goodRec := env.PostForm("/staff/login/", url.Values{
		"username": {"admin"},
		"password": {"secret"},
	})
	if goodRec.Code != http.StatusSeeOther {
		t.Fatalf("valid login POST status = %d, want 303 SeeOther\n%s", goodRec.Code, goodRec.Body.String())
	}
	if loc := goodRec.Header().Get("Location"); loc != "/staff/" {
		t.Fatalf("valid login POST Location = %q, want /staff/", loc)
	}
	if formAuth.LoginCalls != 1 {
		t.Fatalf("expected LoginCalls == 1, got %d", formAuth.LoginCalls)
	}

	// Valid POST with ?_next= redirects to next
	formAuth.CurrentUser = nil
	env.SetUser(&TestUser{LoggedIn: false})
	goodNextRec := env.PostForm("/staff/login/?_next=%2Fstaff%2Fsearch%2F", url.Values{
		"username": {"admin"},
		"password": {"secret"},
	})
	if goodNextRec.Code != http.StatusSeeOther || goodNextRec.Header().Get("Location") != "/staff/search/" {
		t.Fatalf("valid login POST with next = (%d, %q), want (303, /staff/search/)", goodNextRec.Code, goodNextRec.Header().Get("Location"))
	}

	// Already authenticated admin hitting GET /staff/login/ redirects to home or next
	env.SetUser(&TestUser{Username: "admin", LoggedIn: true, IsAdministrator: true})
	authRec := env.Get("/staff/login/")
	if authRec.Code != http.StatusSeeOther || authRec.Header().Get("Location") != "/staff/" {
		t.Fatalf("authenticated admin GET /staff/login/ = (%d, %q), want (303, /staff/)", authRec.Code, authRec.Header().Get("Location"))
	}
	authNextRec := env.Get("/staff/login/?_next=%2Fstaff%2Fapps%2Ftestapp%2F")
	if authNextRec.Code != http.StatusSeeOther || authNextRec.Header().Get("Location") != "/staff/apps/testapp/" {
		t.Fatalf("authenticated admin GET /staff/login/?_next=... = (%d, %q)", authNextRec.Code, authNextRec.Header().Get("Location"))
	}

	// Already authenticated non-admin hitting GET /staff/login/ redirects to relogin with next
	env.SetUser(&TestUser{Username: "normal", LoggedIn: true, IsAdministrator: false})
	nonAdminRec := env.Get("/staff/login/?_next=%2Fstaff%2Fapps%2Ftestapp%2F")
	if nonAdminRec.Code != http.StatusSeeOther || nonAdminRec.Header().Get("Location") != "/staff/relogin/?_next=%2Fstaff%2Fapps%2Ftestapp%2F" {
		t.Fatalf("authenticated non-admin GET /staff/login/?_next=... = (%d, %q)", nonAdminRec.Code, nonAdminRec.Header().Get("Location"))
	}
	nonAdminNoNext := env.Get("/staff/login/")
	if nonAdminNoNext.Code != http.StatusSeeOther || nonAdminNoNext.Header().Get("Location") != "/staff/relogin/?_next=%2Fstaff%2Flogin%2F" {
		t.Fatalf("authenticated non-admin GET /staff/login/ = (%d, %q)", nonAdminNoNext.Code, nonAdminNoNext.Header().Get("Location"))
	}
}

func TestAuthReloginAndLogout(t *testing.T) {
	perms := newMockPermissionTester(false)
	formAuth := newMockFormAuth()
	env := newAuthTestEnv(t, formAuth)
	env.SetPermissions(perms)

	// Unauthenticated GET /staff/relogin/ -> 302 to /staff/login/
	env.SetUser(&TestUser{LoggedIn: false})
	unauthRelogin := env.Get("/staff/relogin/?_next=%2Fstaff%2F")
	if unauthRelogin.Code != http.StatusFound || unauthRelogin.Header().Get("Location") != "/staff/login/?_next=%2Fstaff%2F" {
		t.Fatalf("unauth GET /staff/relogin/ = (%d, %q)", unauthRelogin.Code, unauthRelogin.Header().Get("Location"))
	}

	// Authenticated non-admin GET /staff/relogin/?_next=/staff/apps/testapp/ -> 200 with dynamic logout+login links
	env.SetUser(&TestUser{Username: "normal", LoggedIn: true, IsAdministrator: false})
	reloginRec := env.Get("/staff/relogin/?_next=%2Fstaff%2Fapps%2Ftestapp%2F")
	if reloginRec.Code != http.StatusOK {
		t.Fatalf("GET /staff/relogin/ status = %d, want 200 OK\n%s", reloginRec.Code, reloginRec.Body.String())
	}
	reloginBody := reloginRec.Body.String()
	if !strings.Contains(reloginBody, "admin/css/login.css") {
		t.Fatal("relogin page missing admin/css/login.css")
	}
	if strings.Contains(reloginBody, `action="/admin/`) || strings.Contains(reloginBody, `href="/admin/`) {
		t.Fatalf("relogin page leaked hardcoded /admin/ route:\n%s", reloginBody)
	}
	reloginDoc := env.ParseHTML(reloginRec)
	href, ok := reloginDoc.Find("a.button").Attr("href")
	if !ok {
		t.Fatal("relogin page missing a.button link")
	}
	if !strings.HasPrefix(href, "/staff/logout/?_next=") {
		t.Fatalf("unexpected relogin button href prefix: %q", href)
	}
	parsedHref, err := url.Parse(href)
	if err != nil {
		t.Fatalf("failed to parse relogin href %q: %v", href, err)
	}
	if gotNext := parsedHref.Query().Get("_next"); gotNext != "/staff/login/?_next=/staff/apps/testapp/" {
		t.Fatalf("unexpected decoded next query in relogin href: got %q, want %q", gotNext, "/staff/login/?_next=/staff/apps/testapp/")
	}

	// Authenticated non-admin with access_admin permission hitting relogin gets 200 OK
	// (prevents infinite redirect loop when a staff user lacks a specific view/model permission)
	perms.Grant("staff:access_admin")
	permRelogin := env.Get("/staff/relogin/?_next=%2Fstaff%2Fsearch%2F")
	if permRelogin.Code != http.StatusOK {
		t.Fatalf("non-superuser with access_admin GET /staff/relogin/ = (%d, %q), want 200 OK", permRelogin.Code, permRelogin.Header().Get("Location"))
	}

	// Superuser hitting relogin with next redirects to next; without next redirects to /staff/
	perms.Deny("staff:access_admin")
	env.SetUser(&TestUser{Username: "super", LoggedIn: true, IsAdministrator: true})
	superNextRelogin := env.Get("/staff/relogin/?_next=%2Fstaff%2Fsearch%2F")
	if superNextRelogin.Code != http.StatusSeeOther || superNextRelogin.Header().Get("Location") != "/staff/search/" {
		t.Fatalf("superuser GET /staff/relogin/?_next=... = (%d, %q)", superNextRelogin.Code, superNextRelogin.Header().Get("Location"))
	}
	superRelogin := env.Get("/staff/relogin/")
	if superRelogin.Code != http.StatusSeeOther || superRelogin.Header().Get("Location") != "/staff/" {
		t.Fatalf("superuser GET /staff/relogin/ = (%d, %q)", superRelogin.Code, superRelogin.Header().Get("Location"))
	}

	// Unauthenticated logout -> 302 to /staff/login/?_next=/staff/login/
	env.SetUser(&TestUser{LoggedIn: false})
	unauthLogout := env.Get("/staff/logout/")
	if unauthLogout.Code != http.StatusFound || unauthLogout.Header().Get("Location") != "/staff/login/?_next=%2Fstaff%2Flogin%2F" {
		t.Fatalf("unauth GET /staff/logout/ = (%d, %q)", unauthLogout.Code, unauthLogout.Header().Get("Location"))
	}

	// Authenticated GET /staff/logout/ redirects 303 to /staff/login/
	env.SetUser(&TestUser{Username: "super", LoggedIn: true, IsAdministrator: true})
	getLogout := env.Get("/staff/logout/")
	if getLogout.Code != http.StatusSeeOther || getLogout.Header().Get("Location") != "/staff/login/" {
		t.Fatalf("GET /staff/logout/ = (%d, %q)", getLogout.Code, getLogout.Header().Get("Location"))
	}
	if formAuth.LogoutCalls != 1 {
		t.Fatalf("expected LogoutCalls == 1 after GET logout, got %d", formAuth.LogoutCalls)
	}

	// Authenticated POST /staff/logout/?_next=/goodbye redirects 303 to /goodbye
	postLogout := env.PostForm("/staff/logout/?_next=%2Fgoodbye", nil)
	if postLogout.Code != http.StatusSeeOther || postLogout.Header().Get("Location") != "/goodbye" {
		t.Fatalf("POST /staff/logout/ = (%d, %q)", postLogout.Code, postLogout.Header().Get("Location"))
	}
	if formAuth.LogoutCalls != 2 {
		t.Fatalf("expected LogoutCalls == 2 after POST logout, got %d", formAuth.LogoutCalls)
	}

	// Logout returning error yields 500 Internal Server Error
	formAuth.LogoutErr = stderrors.New("logout failed")
	errLogout := env.PostForm("/staff/logout/", nil)
	if errLogout.Code != http.StatusInternalServerError {
		t.Fatalf("logout error status = %d, want 500", errLogout.Code)
	}
}

func TestAuthLoginViewAuthentication(t *testing.T) {
	viewAuth := &mockViewAuth{
		LoginStatus: http.StatusOK,
		LoginBody:   "view-auth-login-page",
	}
	env := newAuthTestEnv(t, viewAuth)

	// Unauthenticated GET & POST /staff/login/ delegate to HandleLogin
	env.SetUser(&TestUser{LoggedIn: false})
	getRec := env.Get("/staff/login/")
	if getRec.Code != http.StatusOK || getRec.Body.String() != "view-auth-login-page" {
		t.Fatalf("LoginViewAuthentication GET = (%d, %q)", getRec.Code, getRec.Body.String())
	}
	postRec := env.PostForm("/staff/login/", url.Values{"token": {"abc"}})
	if postRec.Code != http.StatusOK || postRec.Body.String() != "view-auth-login-page" {
		t.Fatalf("LoginViewAuthentication POST = (%d, %q)", postRec.Code, postRec.Body.String())
	}
	if viewAuth.HandleLoginCalls != 2 {
		t.Fatalf("expected HandleLoginCalls == 2, got %d", viewAuth.HandleLoginCalls)
	}

	// Protected route redirects unauthenticated user to /staff/login/?_next=...
	protRec := env.Get("/staff/apps/testapp/test_item/")
	if protRec.Code != http.StatusFound || protRec.Header().Get("Location") != "/staff/login/?_next=%2Fstaff%2Fapps%2Ftestapp%2Ftest_item%2F" {
		t.Fatalf("protected route with LoginViewAuthentication = (%d, %q)", protRec.Code, protRec.Header().Get("Location"))
	}

	// Authenticated admin logout calls viewAuth.Logout and redirects to /staff/login/
	env.SetUser(&TestUser{Username: "admin", LoggedIn: true, IsAdministrator: true})
	logoutRec := env.PostForm("/staff/logout/", nil)
	if logoutRec.Code != http.StatusSeeOther || logoutRec.Header().Get("Location") != "/staff/login/" {
		t.Fatalf("LoginViewAuthentication logout = (%d, %q)", logoutRec.Code, logoutRec.Header().Get("Location"))
	}
	if viewAuth.LogoutCalls != 1 {
		t.Fatalf("expected LogoutCalls == 1, got %d", viewAuth.LogoutCalls)
	}
}

type invalidAuthImpl struct{}

func (invalidAuthImpl) Logout(*http.Request) error { return nil }

func TestConfigureAuthenticationInvalidTypePanics(t *testing.T) {
	resetTestGlobals(t)
	adm := NewAdmin("staff", "/staff")
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected ConfigureAuthentication with invalid Authentication type to panic")
		}
	}()
	adm.ConfigureAuthentication(invalidAuthImpl{})
}

func TestGlobalConfigureAuthenticationInvalidTypePanics(t *testing.T) {
	resetTestGlobals(t)
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected package ConfigureAuthentication with invalid Authentication type to panic")
		}
	}()
	ConfigureAuthentication(invalidAuthImpl{})
}

func TestFormAuthenticationAdapterAndGlobalConfigureAuthentication(t *testing.T) {
	formAuth := newMockFormAuth()
	var adapter Authentication = FormAuthentication[*mockLoginForm]{
		LoginForm: func(r *http.Request) *mockLoginForm {
			return formAuth.FormLogin(r).(*mockLoginForm)
		},
		LogoutFn: formAuth.Logout,
	}

	// Simulate an auth app configuring admin.ConfigureAuthentication during Init,
	// AFTER NewAdmin("staff", "/staff", Config{Authenticate: nil}) was called.
	authInitApp := apps.NewAppConfig("mock_auth_init")
	authInitApp.Init = func(django.Settings) error {
		ConfigureAuthentication(adapter)
		return nil
	}

	env := newTestEnv(t, "staff", "/staff",
		withAdminConfig(Config{
			Dependencies: []string{"messages"},
			HomeView:     HomeView,
			SearchView:   SearchView,
		}),
		withExtraApps(authInitApp),
	)

	// Login GET renders admin login form
	env.SetUser(&TestUser{LoggedIn: false})
	getRec := env.Get("/staff/login/")
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), "admin/css/login.css") {
		t.Fatalf("GET /staff/login/ = (%d, %q)", getRec.Code, getRec.Body.String())
	}

	// Login POST invokes concrete *mockLoginForm.Login and redirects home
	postRec := env.PostForm("/staff/login/", url.Values{
		"username": {"admin"},
		"password": {"secret"},
	})
	if postRec.Code != http.StatusSeeOther || postRec.Header().Get("Location") != "/staff/" {
		t.Fatalf("POST /staff/login/ = (%d, %q)", postRec.Code, postRec.Header().Get("Location"))
	}
	if formAuth.LoginCalls != 1 {
		t.Fatalf("expected LoginCalls == 1, got %d", formAuth.LoginCalls)
	}

	// Logout invokes LogoutFn and redirects to login
	env.SetUser(&TestUser{Username: "admin", LoggedIn: true, IsAdministrator: true})
	logoutRec := env.PostForm("/staff/logout/", nil)
	if logoutRec.Code != http.StatusSeeOther || logoutRec.Header().Get("Location") != "/staff/login/" {
		t.Fatalf("POST /staff/logout/ = (%d, %q)", logoutRec.Code, logoutRec.Header().Get("Location"))
	}
	if formAuth.LogoutCalls != 1 {
		t.Fatalf("expected LogoutCalls == 1, got %d", formAuth.LogoutCalls)
	}
}

func TestViewAuthenticationAdapterAndPerAdminOverride(t *testing.T) {
	var globalLoginCalled, globalLogoutCalled bool
	authInitApp := apps.NewAppConfig("mock_view_auth_init")
	authInitApp.Init = func(django.Settings) error {
		ConfigureAuthentication(ViewAuthentication{
			LoginHandler: func(w http.ResponseWriter, r *http.Request) {
				globalLoginCalled = true
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "global-view-login")
			},
			LogoutFn: func(r *http.Request) error {
				globalLogoutCalled = true
				return nil
			},
		})
		return nil
	}

	// Test ViewAuthentication via global ConfigureAuthentication
	t.Run("Global", func(t *testing.T) {
		envGlobal := newTestEnv(t, "staff", "/staff",
			withAdminConfig(Config{
				Dependencies: []string{"messages"},
				HomeView:     HomeView,
			}),
			withExtraApps(authInitApp),
		)
		envGlobal.SetUser(&TestUser{LoggedIn: false})
		rec := envGlobal.Get("/staff/login/")
		if rec.Code != http.StatusOK || rec.Body.String() != "global-view-login" || !globalLoginCalled {
			t.Fatalf("global ViewAuthentication GET /staff/login/ = (%d, %q, called=%v)", rec.Code, rec.Body.String(), globalLoginCalled)
		}
		envGlobal.SetUser(&TestUser{Username: "admin", LoggedIn: true, IsAdministrator: true})
		logoutRec := envGlobal.PostForm("/staff/logout/", nil)
		if logoutRec.Code != http.StatusSeeOther || !globalLogoutCalled {
			t.Fatalf("global ViewAuthentication POST /staff/logout/ = (%d, called=%v)", logoutRec.Code, globalLogoutCalled)
		}
	})

	// Explicit per-admin Authenticate takes precedence over global ConfigureAuthentication
	t.Run("PerAdminOverride", func(t *testing.T) {
		var overrideLoginCalled bool
		envOverride := newTestEnv(t, "staff2", "/staff2",
			withAdminConfig(Config{
				Dependencies: []string{"messages"},
				HomeView:     HomeView,
				Authenticate: ViewAuthentication{
					LoginHandler: func(w http.ResponseWriter, r *http.Request) {
						overrideLoginCalled = true
						w.WriteHeader(http.StatusOK)
						_, _ = io.WriteString(w, "override-view-login")
					},
				},
			}),
			withExtraApps(authInitApp),
		)
		globalLoginCalled = false
		envOverride.SetUser(&TestUser{LoggedIn: false})
		recOver := envOverride.Get("/staff2/login/")
		if recOver.Code != http.StatusOK || recOver.Body.String() != "override-view-login" || !overrideLoginCalled || globalLoginCalled {
			t.Fatalf("override GET /staff2/login/ = (%d, %q, over=%v, global=%v)", recOver.Code, recOver.Body.String(), overrideLoginCalled, globalLoginCalled)
		}
	})
}

func TestAuthURLBuildersAndAuthHooks(t *testing.T) {
	t.Run("ViewAuthenticationAndHooks", func(t *testing.T) {
		var mfaVerified bool
		var checkCalls int

		hookApp := apps.NewAppConfig("mfa_hooks")
		hookApp.Init = func(settings django.Settings) error {
			HOOK_ADMIN_AUTH_ROUTE.RegisterHook(0, func(a *Admin) httputils.URLBuilders {
				return []any{
					httputils.HandlerBuilder[mux.Multiplexer](
						"2fa/verify/",
						http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							w.WriteHeader(http.StatusOK)
							_, _ = io.WriteString(w, "2fa-verify:"+a.name)
						}),
						"2fa_verify",
						http.MethodGet,
						http.MethodPost,
					),
				}
			})
			HOOK_ADMIN_AUTH_CHECK.RegisterHook(0, func(a *Admin, w http.ResponseWriter, r *http.Request) bool {
				checkCalls++
				if !mfaVerified {
					http.Redirect(w, r, a.Reverse("2fa_verify")+"?_next="+url.QueryEscape(r.URL.Path), http.StatusSeeOther)
					return false
				}
				return true
			})
			return nil
		}

		authImpl := ViewAuthentication{
			LoginHandler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "view-login")
			},
			URLBuilders: httputils.HandlerBuilder[mux.Multiplexer](
				"sso/callback/",
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusOK)
					_, _ = io.WriteString(w, "sso-callback")
				}),
				"sso_callback",
				http.MethodGet,
			),
		}

		env := newTestEnv(t, "staff", "/staff",
			withAdminConfig(Config{
				Dependencies: []string{"messages"},
				HomeView:     HomeView,
				Authenticate: authImpl,
			}),
			withExtraApps(hookApp),
		)

		// 1. Both auth.URLBuilders and HOOK_ADMIN_AUTH_ROUTE routes are reachable before authentication
		//    and do not invoke HOOK_ADMIN_AUTH_CHECK.
		env.SetUser(&TestUser{LoggedIn: false})
		if rec := env.Get("/staff/sso/callback/"); rec.Code != http.StatusOK || rec.Body.String() != "sso-callback" {
			t.Fatalf("GET /staff/sso/callback/ = (%d, %q), want (200, sso-callback)", rec.Code, rec.Body.String())
		}
		if rec := env.Get("/staff/2fa/verify/"); rec.Code != http.StatusOK || rec.Body.String() != "2fa-verify:staff" {
			t.Fatalf("GET /staff/2fa/verify/ = (%d, %q), want (200, 2fa-verify:staff)", rec.Code, rec.Body.String())
		}
		if rec := env.PostForm("/staff/2fa/verify/", nil); rec.Code != http.StatusOK || rec.Body.String() != "2fa-verify:staff" {
			t.Fatalf("POST /staff/2fa/verify/ = (%d, %q), want (200, 2fa-verify:staff)", rec.Code, rec.Body.String())
		}
		if checkCalls != 0 {
			t.Fatalf("HOOK_ADMIN_AUTH_CHECK called %d times on pre-auth routes, want 0", checkCalls)
		}

		// 2. Authenticated admin is gated by HOOK_ADMIN_AUTH_CHECK until MFA succeeds.
		env.SetUser(&TestUser{Username: "super", LoggedIn: true, IsAdministrator: true})
		rec := env.Get("/staff/")
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("GET /staff/ without MFA = %d, want 303", rec.Code)
		}
		if wantLoc := "/staff/2fa/verify/?_next=%2Fstaff%2F"; rec.Header().Get("Location") != wantLoc {
			t.Fatalf("Location = %q, want %q", rec.Header().Get("Location"), wantLoc)
		}
		if checkCalls != 1 {
			t.Fatalf("HOOK_ADMIN_AUTH_CHECK called %d times, want 1", checkCalls)
		}

		// 3. Even while authenticated, pre-auth routes (login/2fa/verify) still bypass HOOK_ADMIN_AUTH_CHECK.
		if rec := env.Get("/staff/2fa/verify/"); rec.Code != http.StatusOK || rec.Body.String() != "2fa-verify:staff" {
			t.Fatalf("authenticated GET /staff/2fa/verify/ = (%d, %q), want (200, 2fa-verify:staff)", rec.Code, rec.Body.String())
		}
		if checkCalls != 1 {
			t.Fatalf("HOOK_ADMIN_AUTH_CHECK ran on /staff/2fa/verify/ (calls=%d, want 1)", checkCalls)
		}

		// 4. Once HOOK_ADMIN_AUTH_CHECK returns true, protected admin routes succeed.
		mfaVerified = true
		if rec := env.Get("/staff/"); rec.Code != http.StatusOK {
			t.Fatalf("GET /staff/ with MFA verified = %d, want 200", rec.Code)
		}
		if checkCalls != 2 {
			t.Fatalf("HOOK_ADMIN_AUTH_CHECK called %d times, want 2", checkCalls)
		}
	})

	// 5. FormAuthentication.URLBuilders also mounts pre-auth routes.
	t.Run("FormAuthenticationURLBuilders", func(t *testing.T) {
		formAuth := FormAuthentication[LoginForm]{
			LoginForm: func(r *http.Request) LoginForm {
				return newMockFormAuth().FormLogin(r)
			},
			URLBuilders: httputils.HandlerBuilder[mux.Multiplexer](
				"webauthn/challenge/",
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusOK)
					_, _ = io.WriteString(w, "challenge-ok")
				}),
				"webauthn_challenge",
				http.MethodGet,
			),
		}
		envForm := newTestEnv(t, "staff2", "/staff2",
			withAdminConfig(Config{
				Dependencies: []string{"messages"},
				HomeView:     HomeView,
				Authenticate: formAuth,
			}),
		)
		envForm.SetUser(&TestUser{LoggedIn: false})
		if rec := envForm.Get("/staff2/webauthn/challenge/"); rec.Code != http.StatusOK || rec.Body.String() != "challenge-ok" {
			t.Fatalf("GET /staff2/webauthn/challenge/ = (%d, %q), want (200, challenge-ok)", rec.Code, rec.Body.String())
		}
	})
}
