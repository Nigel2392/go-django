//go:build test

package admin_runtime_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/auth"
	"github.com/Nigel2392/go-django/contrib/auth/users"
	"github.com/Nigel2392/go-django/contrib/documents"
	"github.com/Nigel2392/go-django/contrib/pages"
	"github.com/Nigel2392/go-django/contrib/shop/models/customers"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/models"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/Nigel2392/mux/v2/middleware/sessions"
	"github.com/PuerkitoBio/goquery"
)

// ---------------------------------------------------------------------------
// Live auth + session + admin permission test harness
// All helpers are prefixed with permLiveAuth to avoid sibling collisions.
// ---------------------------------------------------------------------------

const (
	permLiveAuthBaseURL  = "http://127.0.0.1"
	permLiveAuthPassword = "LiveAuthPass1!"
)

var (
	permLiveAuthMiddlewareOnce sync.Once
	permLiveAuthActive         atomic.Bool
	permLiveAuthUserSeq        atomic.Int64
)

// permLiveAuthInstallMiddleware mounts a one-time middleware on runtimeApp.Mux
// that stays a pure passthrough outside TestPermLiveAuth_* tests.
// While active, it delegates directly to the real auth.AddUserMiddleware(),
// bypassing runtime_test.go's autoAuthUser shim so every request loads its
// *auth.User directly from the real SCS session cookie & SQLite database.
func permLiveAuthInstallMiddleware() {
	permLiveAuthMiddlewareOnce.Do(func() {
		realAuthMW := auth.AddUserMiddleware()
		runtimeApp.Mux.Use(func(next http.Handler) http.Handler {
			wrapped := realAuthMW(next)
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !permLiveAuthActive.Load() {
					next.ServeHTTP(w, r)
					return
				}
				wrapped.ServeHTTP(w, r)
			})
		})
	})
}

type permLiveAuthTransport struct {
	handler http.Handler
}

func (tr permLiveAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	if cloned.Host == "" {
		cloned.Host = "127.0.0.1"
	}
	if cloned.RemoteAddr == "" {
		cloned.RemoteAddr = "127.0.0.1:12345"
	}
	rec := httptest.NewRecorder()
	tr.handler.ServeHTTP(rec, cloned)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

type permLiveAuthEnv struct {
	t *testing.T
}

// permLiveAuthSetup activates real session + auth.AddUserMiddleware() routing
// and installs the given permissions.Tester for the duration of test t.
//
// When compiled with `-tags="testing_auth"`, contrib/auth/auth_sessions_testing_auth.go
// fires SIGNAL_USER_LOGGED_IN / SIGNAL_USER_LOGGED_OUT without touching SCS sessions.
// The test-scoped signal bridge below populates/destroys the real SCS session only
// when auth.Login/auth.Logout hasn't already done so, making the exact same live
// HTTP cookie login/logout flows work identically with and without `testing_auth`.
func permLiveAuthSetup(t *testing.T, tester permissions.PermissionTester) *permLiveAuthEnv {
	t.Helper()
	permLiveAuthInstallMiddleware()

	prevTester := permissions.Tester
	prevActive := permLiveAuthActive.Swap(true)
	prevAutoAuth := autoAuthUser.Swap(false)
	prevEmailLogin := auth.Auth.LoginWithEmail

	permissions.Tester = tester

	ctx := context.Background()
	loginRecv, err := core.SIGNAL_USER_LOGGED_IN.Listen(ctx, func(_ context.Context, _ signals.Signal[core.UserWithRequest], uwr core.UserWithRequest) error {
		if !permLiveAuthActive.Load() || uwr.Req == nil {
			return nil
		}
		u, ok := uwr.User.(*auth.User)
		if !ok || u == nil {
			return nil
		}
		sess := sessions.Retrieve(uwr.Req)
		if sess == nil {
			return nil
		}
		// Under !testing_auth, auth_sessions.go already renewed & set SESSION_COOKIE_NAME.
		if cur, has := sess.Get(auth.SESSION_COOKIE_NAME).(uint64); !has || cur != u.ID {
			if err := sess.RenewToken(); err != nil {
				return err
			}
			sess.Set(auth.SESSION_COOKIE_NAME, u.ID)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("listen SIGNAL_USER_LOGGED_IN: %v", err)
	}

	logoutRecv, err := core.SIGNAL_USER_LOGGED_OUT.Listen(ctx, func(_ context.Context, _ signals.Signal[core.UserWithRequest], uwr core.UserWithRequest) error {
		if !permLiveAuthActive.Load() || uwr.Req == nil {
			return nil
		}
		sess := sessions.Retrieve(uwr.Req)
		if sess == nil {
			return nil
		}
		// Under !testing_auth, auth_sessions.go already destroyed the session.
		if sess.Get(auth.SESSION_COOKIE_NAME) != nil {
			return sess.Destroy()
		}
		return nil
	})
	if err != nil {
		_ = core.SIGNAL_USER_LOGGED_IN.Disconnect(ctx, loginRecv)
		t.Fatalf("listen SIGNAL_USER_LOGGED_OUT: %v", err)
	}

	t.Cleanup(func() {
		_ = core.SIGNAL_USER_LOGGED_IN.Disconnect(ctx, loginRecv)
		_ = core.SIGNAL_USER_LOGGED_OUT.Disconnect(ctx, logoutRecv)
		permissions.Tester = prevTester
		permLiveAuthActive.Store(prevActive)
		autoAuthUser.Store(prevAutoAuth)
		auth.Auth.LoginWithEmail = prevEmailLogin
	})

	return &permLiveAuthEnv{t: t}
}

type permLiveAuthResp struct {
	Code     int
	Location string
	Body     string
	Headers  http.Header
	Cookies  []*http.Cookie
}

type permLiveAuthClient struct {
	t      *testing.T
	client *http.Client
	jar    *cookiejar.Jar
}

func permLiveAuthNewClient(t *testing.T) *permLiveAuthClient {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookiejar: %v", err)
	}
	return &permLiveAuthClient{
		t:   t,
		jar: jar,
		client: &http.Client{
			Jar:       jar,
			Transport: permLiveAuthTransport{handler: runtimeApp.Mux},
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *permLiveAuthClient) do(method, path string, form url.Values) *permLiveAuthResp {
	c.t.Helper()
	var bodyReader io.Reader
	if form != nil {
		bodyReader = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, permLiveAuthBaseURL+path, bodyReader)
	if err != nil {
		c.t.Fatalf("NewRequest(%s, %s): %v", method, path, err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		c.t.Fatalf("client.Do(%s %s): %v", method, path, err)
	}
	rawBody, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		c.t.Fatalf("read response body for %s %s: %v", method, path, err)
	}
	return &permLiveAuthResp{
		Code:     resp.StatusCode,
		Location: resp.Header.Get("Location"),
		Body:     string(rawBody),
		Headers:  resp.Header.Clone(),
		Cookies:  resp.Cookies(),
	}
}

func (c *permLiveAuthClient) get(path string) *permLiveAuthResp {
	c.t.Helper()
	return c.do(http.MethodGet, path, nil)
}

func (c *permLiveAuthClient) post(path string, form url.Values) *permLiveAuthResp {
	c.t.Helper()
	if form == nil {
		form = url.Values{}
	}
	return c.do(http.MethodPost, path, form)
}

func (c *permLiveAuthClient) loginAdmin(u *auth.User, password string) *permLiveAuthResp {
	c.t.Helper()
	form := url.Values{"password": {password}}
	if auth.Auth.LoginWithEmail {
		form.Set("email", u.Email.Address)
	} else {
		form.Set("username", u.Username)
	}
	return c.post(admin.AdminSite.Reverse("login"), form)
}

func (c *permLiveAuthClient) loginAuth(u *auth.User, password string) *permLiveAuthResp {
	c.t.Helper()
	form := url.Values{"password": {password}}
	if auth.Auth.LoginWithEmail {
		form.Set("email", u.Email.Address)
	} else {
		form.Set("username", u.Username)
	}
	return c.post(django.Reverse("auth:login"), form)
}

func (c *permLiveAuthClient) mustLoginAdmin(u *auth.User, password string) {
	c.t.Helper()
	resp := c.loginAdmin(u, password)
	if resp.Code != http.StatusSeeOther && resp.Code != http.StatusFound {
		c.t.Fatalf("expected successful admin login redirect for %s, got status=%d Location=%q body=%q",
			u.Email.Address, resp.Code, resp.Location, permLiveAuthSnippet(resp.Body))
	}
	if len(c.cookies()) == 0 {
		c.t.Fatalf("expected session cookie after admin login for %s, got none", u.Email.Address)
	}
}

func (c *permLiveAuthClient) cookies() []*http.Cookie {
	u, _ := url.Parse(permLiveAuthBaseURL)
	orig := c.jar.Cookies(u)
	cloned := make([]*http.Cookie, len(orig))
	for i, ck := range orig {
		cp := *ck
		cloned[i] = &cp
	}
	return cloned
}

// permLiveAuthDoWithCookies sends a standalone request carrying explicit cookies
// (without touching any CookieJar) to verify cookie replay rejection after logout.
func permLiveAuthDoWithCookies(t *testing.T, method, path string, form url.Values, cookies []*http.Cookie) *permLiveAuthResp {
	t.Helper()
	var bodyReader io.Reader
	if form != nil {
		bodyReader = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, permLiveAuthBaseURL+path, bodyReader)
	req.Host = "127.0.0.1"
	req.RemoteAddr = "127.0.0.1:12345"
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	rr := httptest.NewRecorder()
	runtimeApp.Mux.ServeHTTP(rr, req)
	res := rr.Result()
	defer res.Body.Close()
	return &permLiveAuthResp{
		Code:     rr.Code,
		Location: rr.Header().Get("Location"),
		Body:     rr.Body.String(),
		Headers:  rr.Header().Clone(),
		Cookies:  res.Cookies(),
	}
}

func permLiveAuthSnippet(s string) string {
	if len(s) > 400 {
		return s[:400] + "..."
	}
	return s
}

func permLiveAuthParseHTML(t *testing.T, resp *permLiveAuthResp) *goquery.Document {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(resp.Body))
	if err != nil {
		t.Fatalf("parse HTML: %v\nbody=%s", err, permLiveAuthSnippet(resp.Body))
	}
	return doc
}

func permLiveAuthAssertLoginRedirect(t *testing.T, resp *permLiveAuthResp, desc string) {
	t.Helper()
	loginURL := admin.AdminSite.Reverse("login")
	isLoginRedir := (resp.Code == http.StatusFound || resp.Code == http.StatusSeeOther) &&
		strings.HasPrefix(resp.Location, loginURL)
	isAuthErr := resp.Code == http.StatusUnauthorized || resp.Code == http.StatusForbidden
	if !isLoginRedir && !isAuthErr {
		t.Errorf("%s: expected unauthenticated redirect to %q or 401/403, got status=%d Location=%q body=%q",
			desc, loginURL, resp.Code, resp.Location, permLiveAuthSnippet(resp.Body))
	}
}

func permLiveAuthFormErrors(body string) string {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(body))
	if err != nil {
		return ""
	}
	var errs []string
	doc.Find(".errorlist, .error, .errors, .form-error, .field-error, [role='alert']").Each(func(_ int, s *goquery.Selection) {
		txt := strings.TrimSpace(s.Text())
		if txt != "" {
			errs = append(errs, txt)
		}
	})
	return strings.Join(errs, " | ")
}

func permLiveAuthAssertDenied(t *testing.T, resp *permLiveAuthResp, desc string) {
	t.Helper()
	reloginURL := admin.AdminSite.Reverse("relogin")
	loginURL := admin.AdminSite.Reverse("login")
	isRedir := (resp.Code == http.StatusSeeOther || resp.Code == http.StatusFound) &&
		(strings.HasPrefix(resp.Location, reloginURL) || strings.HasPrefix(resp.Location, loginURL))
	isForbidden := resp.Code == http.StatusForbidden || resp.Code == http.StatusUnauthorized
	if !isRedir && !isForbidden {
		t.Errorf("%s: expected permission denial (303->relogin/login or 403/401), got status=%d Location=%q formErrors=%q body=%q",
			desc, resp.Code, resp.Location, permLiveAuthFormErrors(resp.Body), permLiveAuthSnippet(resp.Body))
	}
}

func permLiveAuthAssertOK(t *testing.T, resp *permLiveAuthResp, desc string) {
	t.Helper()
	if resp.Code != http.StatusOK {
		t.Errorf("%s: expected 200 OK, got status=%d Location=%q body=%q",
			desc, resp.Code, resp.Location, permLiveAuthSnippet(resp.Body))
	}
}

func permLiveAuthAssertRedirectNotAuth(t *testing.T, resp *permLiveAuthResp, desc string) {
	t.Helper()
	reloginURL := admin.AdminSite.Reverse("relogin")
	loginURL := admin.AdminSite.Reverse("login")
	if (resp.Code != http.StatusSeeOther && resp.Code != http.StatusFound) ||
		strings.HasPrefix(resp.Location, reloginURL) || strings.HasPrefix(resp.Location, loginURL) {
		t.Errorf("%s: expected successful redirect (not login/relogin), got status=%d Location=%q formErrors=%q body=%q",
			desc, resp.Code, resp.Location, permLiveAuthFormErrors(resp.Body), permLiveAuthSnippet(resp.Body))
	}
}

// permLiveAuthCreateUser creates a real auth.User row in SQLite with a username
// <= 16 chars (matching auth.User's MaxLength: 16 constraint) and cleans it up.
func permLiveAuthCreateUser(t *testing.T, tag string, rawPassword string, isActive, isAdmin bool) *auth.User {
	t.Helper()
	n := permLiveAuthUserSeq.Add(1)
	if len(tag) > 8 {
		tag = tag[:8]
	}
	uname := fmt.Sprintf("la_%s_%d", tag, n)
	email := fmt.Sprintf("%s@liveauth.example.com", uname)
	u := models.Setup(t.Context(), &auth.User{
		Email:     drivers.MustParseEmail(email),
		Username:  uname,
		FirstName: "Live",
		LastName:  "User",
		Password:  auth.NewPassword(rawPassword),
		Base: users.Base{
			IsAdministrator: isAdmin,
			IsActive:        isActive,
		},
	})
	created, err := queries.GetQuerySet(&auth.User{}).WithContext(t.Context()).ExplicitSave().Create(u)
	if err != nil {
		t.Fatalf("create live auth user %q: %v", uname, err)
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&users.UserGroup{}).Filter("UserID", created.ID).Delete()
		_, _ = queries.GetQuerySet(&users.UserPermission{}).Filter("UserID", created.ID).Delete()
		_, _ = queries.GetQuerySet(&auth.User{}).Filter("ID", created.ID).Delete()
	})
	return permLiveAuthReloadUser(t, created.ID)
}

func permLiveAuthReloadUser(t *testing.T, id uint64) *auth.User {
	t.Helper()
	row, err := auth.GetUserQuerySet().
		WithContext(t.Context()).
		Select("*").
		Preload(
			queries.NoJoins("Permissions"),
			queries.NoJoins("Groups.Permissions"),
		).
		Filter("ID", id).
		Get()
	if err != nil {
		t.Fatalf("reload user %d: %v", id, err)
	}
	return row.Object
}

func permLiveAuthSetUserFlags(t *testing.T, id uint64, isActive, isAdmin bool) {
	t.Helper()
	u := permLiveAuthReloadUser(t, id)
	u.IsActive = isActive
	u.IsAdministrator = isAdmin
	if _, err := queries.GetQuerySet(&auth.User{}).
		WithContext(t.Context()).
		ExplicitSave().
		Select("IsActive", "IsAdministrator").
		Filter("ID", id).
		Update(u); err != nil {
		t.Fatalf("update flags for user %d: %v", id, err)
	}
}

func permLiveAuthEnsurePerm(t *testing.T, name string) *users.Permission {
	t.Helper()
	row, err := queries.GetQuerySet(&users.Permission{}).Filter("Name", name).First()
	if err == nil {
		return row.Object
	}
	p := models.Setup(t.Context(), &users.Permission{Name: name, Description: "liveauth " + name})
	if _, err := queries.GetQuerySet(&users.Permission{}).ExplicitSave().Create(p); err != nil {
		t.Fatalf("create permission %q: %v", name, err)
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&users.GroupPermission{}).Filter("PermissionID", p.ID).Delete()
		_, _ = queries.GetQuerySet(&users.UserPermission{}).Filter("PermissionID", p.ID).Delete()
		_, _ = queries.GetQuerySet(&users.Permission{}).Filter("ID", p.ID).Delete()
	})
	return p
}

func permLiveAuthGrantPerms(t *testing.T, u *auth.User, permNames ...string) {
	t.Helper()
	for _, name := range permNames {
		p := permLiveAuthEnsurePerm(t, name)
		if _, err := u.Permissions.Objects().WithContext(t.Context()).AddTarget(p); err != nil {
			t.Fatalf("grant %q to %s: %v", name, u.Username, err)
		}
	}
}

func permLiveAuthCreateGroup(t *testing.T, name string, permNames ...string) *users.Group {
	t.Helper()
	g := models.Setup(t.Context(), &users.Group{Name: name, Description: "liveauth group " + name})
	if _, err := queries.GetQuerySet(&users.Group{}).ExplicitSave().Create(g); err != nil {
		t.Fatalf("create group %q: %v", name, err)
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&users.UserGroup{}).Filter("GroupID", g.ID).Delete()
		_, _ = queries.GetQuerySet(&users.GroupPermission{}).Filter("GroupID", g.ID).Delete()
		_, _ = queries.GetQuerySet(&users.Group{}).Filter("ID", g.ID).Delete()
	})
	for _, permName := range permNames {
		p := permLiveAuthEnsurePerm(t, permName)
		if _, err := g.Permissions.Objects().WithContext(t.Context()).AddTarget(p); err != nil {
			t.Fatalf("add perm %q to group %q: %v", permName, name, err)
		}
	}
	return g
}

func permLiveAuthUserEditForm(u *auth.User) url.Values {
	v := url.Values{
		"Email":           {u.Email.Address},
		"Username":        {u.Username},
		"FirstName":       {u.FirstName},
		"LastName":        {u.LastName},
		"Password":        {u.Password.Hash},
		"PasswordConfirm": {""},
	}
	if u.IsActive {
		v.Set("IsActive", "on")
	}
	if u.IsAdministrator {
		v.Set("IsAdministrator", "on")
	}
	return v
}

// permLiveAuthFuncTester is a flexible permissions.PermissionTester that inspects
// the real session-authenticated *auth.User loaded by auth.AddUserMiddleware().
type permLiveAuthFuncTester struct {
	mu          sync.Mutex
	autoAdmin   bool
	checkFn     func(r *http.Request, u *auth.User, obj any, perm string) bool
	observedIDs map[uint64]int
}

func permLiveAuthNewFuncTester(autoAdmin bool, fn func(r *http.Request, u *auth.User, obj any, perm string) bool) *permLiveAuthFuncTester {
	return &permLiveAuthFuncTester{
		autoAdmin:   autoAdmin,
		checkFn:     fn,
		observedIDs: make(map[uint64]int),
	}
}

func (ft *permLiveAuthFuncTester) HasPermission(r *http.Request, perms ...string) bool {
	return ft.HasObjectPermission(r, nil, perms...)
}

func (ft *permLiveAuthFuncTester) HasObjectPermission(r *http.Request, obj any, perms ...string) bool {
	if len(perms) == 0 {
		return true
	}
	rawUser := authentication.Retrieve(r)
	if rawUser == nil || !rawUser.IsAuthenticated() {
		return false
	}
	u, ok := rawUser.(*auth.User)
	if !ok {
		return false
	}
	ft.mu.Lock()
	ft.observedIDs[u.ID]++
	ft.mu.Unlock()

	if ft.autoAdmin && u.IsAdmin() {
		return true
	}
	if ft.checkFn == nil {
		return false
	}
	for _, p := range perms {
		if !ft.checkFn(r, u, obj, p) {
			return false
		}
	}
	return true
}

func (ft *permLiveAuthFuncTester) seenUser(id uint64) int {
	ft.mu.Lock()
	defer ft.mu.Unlock()
	return ft.observedIDs[id]
}

// ---------------------------------------------------------------------------
// 1. Inactive Users (Login Denied + Mid-Session Deactivation / Demotion / Deletion)
// ---------------------------------------------------------------------------

func TestPermLiveAuth_InactiveUsersLoginAndMidSessionDeactivation(t *testing.T) {
	permLiveAuthSetup(t, users.NewPermissionsBackend())

	inactiveRegular := permLiveAuthCreateUser(t, "inactr", permLiveAuthPassword, false, false)
	inactiveAdmin := permLiveAuthCreateUser(t, "inacta", permLiveAuthPassword, false, true)
	activeAdmin := permLiveAuthCreateUser(t, "actadm", permLiveAuthPassword, true, true)
	activeStaff := permLiveAuthCreateUser(t, "actstf", permLiveAuthPassword, true, false)
	demoteAdmin := permLiveAuthCreateUser(t, "demadm", permLiveAuthPassword, true, true)
	deleteAdmin := permLiveAuthCreateUser(t, "deladm", permLiveAuthPassword, true, true)

	permLiveAuthGrantPerms(t, activeStaff, "admin:access_admin", "admin:view_app:shop", "admin:view_list")

	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&customers.Customer{}).Filter("Email__icontains", "la_inact_").Delete()
	})

	homeURL := admin.AdminSite.Reverse("home")
	userListURL := admin.AdminSite.Reverse("auth:user")
	shopIndexURL := admin.AdminSite.Reverse("shop")
	custListURL := admin.AdminSite.Reverse("shop:customers")
	custAddURL := admin.AdminSite.Reverse("shop:customers:add")
	userCT := contenttypes.NewContentType(&auth.User{}).ShortTypeName()
	searchURL := fmt.Sprintf("%s?content_type=%s&global-search=admin",
		admin.AdminSite.Reverse("search"), url.QueryEscape(userCT))
	userChooserURL := admin.AdminSite.Reverse("auth:user:chooser:list")
	reloginURL := admin.AdminSite.Reverse("relogin")

	t.Run("InactiveNonAdminCannotLoginOrAccessAdmin", func(t *testing.T) {
		client := permLiveAuthNewClient(t)

		// Admin login must reject inactive non-admin and re-render form (200), not redirect to home.
		respAdminLogin := client.loginAdmin(inactiveRegular, permLiveAuthPassword)
		if respAdminLogin.Code != http.StatusOK {
			t.Errorf("inactive non-admin POST /admin/login/: expected 200 form error, got %d Location=%q",
				respAdminLogin.Code, respAdminLogin.Location)
		}

		// Auth login must also reject inactive non-admin (must NOT redirect/authenticate;
		// runtime_test does not register an auth/login.tmpl template, so re-rendering the
		// rejected form may return 500 rather than 200, which still proves login failed).
		respAuthLogin := client.loginAuth(inactiveRegular, permLiveAuthPassword)
		if respAuthLogin.Code == http.StatusSeeOther || respAuthLogin.Code == http.StatusFound {
			t.Errorf("inactive non-admin POST /auth/login unexpectedly redirected/logged in: status=%d Location=%q",
				respAuthLogin.Code, respAuthLogin.Location)
		}

		// Every admin endpoint must redirect to login.
		for _, ep := range []string{homeURL, userListURL, shopIndexURL, custListURL, searchURL, userChooserURL} {
			permLiveAuthAssertLoginRedirect(t, client.get(ep), "inactive non-admin GET "+ep)
		}
	})

	t.Run("InactiveAdministratorCannotLoginOrAccessAdmin", func(t *testing.T) {
		client := permLiveAuthNewClient(t)

		// Even with IsAdministrator=true, IsActive=false MUST fail login!
		respAdminLogin := client.loginAdmin(inactiveAdmin, permLiveAuthPassword)
		if respAdminLogin.Code != http.StatusOK {
			t.Errorf("inactive admin POST /admin/login/: expected 200 form error, got %d Location=%q",
				respAdminLogin.Code, respAdminLogin.Location)
		}

		respAuthLogin := client.loginAuth(inactiveAdmin, permLiveAuthPassword)
		if respAuthLogin.Code == http.StatusSeeOther || respAuthLogin.Code == http.StatusFound {
			t.Errorf("inactive admin POST /auth/login unexpectedly redirected/logged in: status=%d Location=%q",
				respAuthLogin.Code, respAuthLogin.Location)
		}

		for _, ep := range []string{homeURL, userListURL, shopIndexURL, custListURL, searchURL, userChooserURL} {
			permLiveAuthAssertLoginRedirect(t, client.get(ep), "inactive admin GET "+ep)
		}
	})

	t.Run("ActiveAdminDeactivatedMidSessionImmediatelyLockedOut", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(activeAdmin, permLiveAuthPassword)

		// Confirm live session has full access before deactivation.
		permLiveAuthAssertOK(t, client.get(homeURL), "activeAdmin GET home before deactivation")
		permLiveAuthAssertOK(t, client.get(userListURL), "activeAdmin GET auth:user before deactivation")
		permLiveAuthAssertOK(t, client.get(custListURL), "activeAdmin GET shop:customers before deactivation")

		// Deactivate user in SQLite mid-session without touching client cookies!
		permLiveAuthSetUserFlags(t, activeAdmin.ID, false, true)

		// Every admin endpoint using the SAME live cookie must now reject!
		for _, ep := range []string{homeURL, userListURL, shopIndexURL, custListURL, searchURL, userChooserURL, reloginURL} {
			permLiveAuthAssertLoginRedirect(t, client.get(ep), "mid-session deactivated admin GET "+ep)
		}

		// Mutation attempt with deactivated session must be rejected and leave DB untouched.
		respPost := client.post(custAddURL, url.Values{
			"Email":     {"la_inact_admin_forged@example.com"},
			"FirstName": {"Forged"},
			"LastName":  {"AfterDeactivate"},
		})
		permLiveAuthAssertLoginRedirect(t, respPost, "mid-session deactivated admin POST customers:add")

		if cnt, _ := queries.GetQuerySet(&customers.Customer{}).Filter("Email", "la_inact_admin_forged@example.com").Count(); cnt != 0 {
			t.Fatalf("deactivated admin created customer despite IsActive=false!")
		}
	})

	t.Run("ActiveStaffDeactivatedMidSessionImmediatelyLockedOut", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(activeStaff, permLiveAuthPassword)

		permLiveAuthAssertOK(t, client.get(homeURL), "activeStaff GET home before deactivation")
		permLiveAuthAssertOK(t, client.get(custListURL), "activeStaff GET customers before deactivation")

		// Deactivate staff user in SQLite mid-session.
		permLiveAuthSetUserFlags(t, activeStaff.ID, false, false)

		permLiveAuthAssertLoginRedirect(t, client.get(homeURL), "mid-session deactivated staff GET home")
		permLiveAuthAssertLoginRedirect(t, client.get(custListURL), "mid-session deactivated staff GET customers")
		permLiveAuthAssertLoginRedirect(t, client.get(shopIndexURL), "mid-session deactivated staff GET shop index")
	})

	t.Run("ActiveAdminDemotedMidSessionImmediatelyLosesAdminAccess", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(demoteAdmin, permLiveAuthPassword)

		permLiveAuthAssertOK(t, client.get(homeURL), "demoteAdmin GET home before demotion")
		permLiveAuthAssertOK(t, client.get(userListURL), "demoteAdmin GET auth:user before demotion")

		// Demote IsAdministrator true -> false mid-session (user stays active, zero explicit perms).
		permLiveAuthSetUserFlags(t, demoteAdmin.ID, true, false)

		permLiveAuthAssertDenied(t, client.get(homeURL), "demoted admin GET home")
		permLiveAuthAssertDenied(t, client.get(userListURL), "demoted admin GET auth:user")
		permLiveAuthAssertDenied(t, client.post(custAddURL, url.Values{
			"Email": {"la_inact_demoted@example.com"}, "FirstName": {"Dem"}, "LastName": {"Admin"},
		}), "demoted admin POST customers:add")
		if cnt, _ := queries.GetQuerySet(&customers.Customer{}).Filter("Email", "la_inact_demoted@example.com").Count(); cnt != 0 {
			t.Fatalf("demoted admin created customer!")
		}
	})

	t.Run("ActiveAdminDeletedMidSessionTreatedAsAnonymous", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(deleteAdmin, permLiveAuthPassword)
		permLiveAuthAssertOK(t, client.get(homeURL), "deleteAdmin GET home before deletion")

		// Delete user row from SQLite mid-session.
		if _, err := queries.GetQuerySet(&auth.User{}).Filter("ID", deleteAdmin.ID).Delete(); err != nil {
			t.Fatalf("delete user mid-session: %v", err)
		}

		permLiveAuthAssertLoginRedirect(t, client.get(homeURL), "deleted-mid-session admin GET home")
		permLiveAuthAssertLoginRedirect(t, client.get(userListURL), "deleted-mid-session admin GET auth:user")
	})
}

// ---------------------------------------------------------------------------
// 2. Active Regular User (Non-Admin) Blocked Across All Admin Endpoints
// ---------------------------------------------------------------------------

func TestPermLiveAuth_ActiveRegularUserBlockedAcrossAdmin(t *testing.T) {
	permLiveAuthSetup(t, users.NewPermissionsBackend())

	regular := permLiveAuthCreateUser(t, "regusr", permLiveAuthPassword, true, false)
	targetUser := permLiveAuthCreateUser(t, "regtgt", permLiveAuthPassword, true, false)
	seedCust := &customers.Customer{
		Email:     drivers.MustParseEmail("la_reg_seed@example.com"),
		FirstName: "Seed",
		LastName:  "Customer",
	}
	if _, err := queries.GetQuerySet(&customers.Customer{}).ExplicitSave().Create(seedCust); err != nil {
		t.Fatalf("seed customer: %v", err)
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&customers.Customer{}).Filter("Email__icontains", "la_reg_").Delete()
		_, _ = queries.GetQuerySet(&auth.User{}).Filter("Username", "la_reg_tamper").Delete()
	})

	homeURL := admin.AdminSite.Reverse("home")
	loginURL := admin.AdminSite.Reverse("login")
	reloginURL := admin.AdminSite.Reverse("relogin")
	shopIndexURL := admin.AdminSite.Reverse("shop")
	custListURL := admin.AdminSite.Reverse("shop:customers")
	custAddURL := admin.AdminSite.Reverse("shop:customers:add")
	custEditURL := admin.AdminSite.Reverse("shop:customers:edit", seedCust.ID)
	custDelURL := admin.AdminSite.Reverse("shop:customers:delete", seedCust.ID)
	userListURL := admin.AdminSite.Reverse("auth:user")
	userAddURL := admin.AdminSite.Reverse("auth:user:add")
	userEditSelfURL := admin.AdminSite.Reverse("auth:user:edit", regular.ID)
	userEditOtherURL := admin.AdminSite.Reverse("auth:user:edit", targetUser.ID)
	userDelOtherURL := admin.AdminSite.Reverse("auth:user:delete", targetUser.ID)
	userCT := contenttypes.NewContentType(&auth.User{}).ShortTypeName()
	searchURL := fmt.Sprintf("%s?content_type=%s&global-search=admin",
		admin.AdminSite.Reverse("search"), url.QueryEscape(userCT))
	userChooserURL := admin.AdminSite.Reverse("auth:user:chooser:list")
	pagesURL := admin.AdminSite.Reverse("pages")
	auditURL := admin.AdminSite.Reverse("auditlogs")

	t.Run("RegularUserLoginAndAllAdminRoutesDenied", func(t *testing.T) {
		client := permLiveAuthNewClient(t)

		// Regular active user submits valid credentials at /admin/login/:
		// Login creates a session, then /admin/home redirects to /admin/relogin/.
		respLogin := client.loginAdmin(regular, permLiveAuthPassword)
		if respLogin.Code != http.StatusSeeOther && respLogin.Code != http.StatusFound {
			t.Fatalf("regular user POST /admin/login/: expected 302/303, got %d", respLogin.Code)
		}

		// Already authenticated regular user hitting GET /admin/login/ must redirect to /admin/relogin/ (not home!).
		respLoginAgain := client.get(loginURL)
		if respLoginAgain.Code != http.StatusSeeOther || !strings.HasPrefix(respLoginAgain.Location, reloginURL) {
			t.Errorf("authenticated regular user GET /admin/login/: expected 303->relogin, got status=%d Location=%q",
				respLoginAgain.Code, respLoginAgain.Location)
		}

		// GET /admin/relogin/ renders 200 OK relogin prompt (must NOT redirect to home).
		respRelogin := client.get(reloginURL)
		permLiveAuthAssertOK(t, respRelogin, "regular user GET /admin/relogin/")

		// Every protected admin GET route must redirect to /admin/relogin/.
		for _, ep := range []string{
			homeURL, shopIndexURL, custListURL, custAddURL, custEditURL, custDelURL,
			userListURL, userAddURL, userEditSelfURL, userEditOtherURL, userDelOtherURL,
			searchURL, userChooserURL, pagesURL, auditURL,
		} {
			resp := client.get(ep)
			if resp.Code != http.StatusSeeOther || !strings.HasPrefix(resp.Location, reloginURL) {
				t.Errorf("regular user GET %s: expected 303->%q, got status=%d Location=%q",
					ep, reloginURL, resp.Code, resp.Location)
			}
		}

		// Every admin POST mutation must be rejected and leave DB untouched.
		permLiveAuthAssertDenied(t, client.post(custAddURL, url.Values{
			"Email": {"la_reg_forged@example.com"}, "FirstName": {"Bad"}, "LastName": {"Actor"},
		}), "regular POST shop:customers:add")

		permLiveAuthAssertDenied(t, client.post(custEditURL, url.Values{
			"Email": {seedCust.Email.Address}, "FirstName": {"Tampered"}, "LastName": {"Customer"},
		}), "regular POST shop:customers:edit")

		permLiveAuthAssertDenied(t, client.post(custDelURL, url.Values{}), "regular POST shop:customers:delete")

		tamperSelf := permLiveAuthUserEditForm(regular)
		tamperSelf.Set("IsAdministrator", "on")
		permLiveAuthAssertDenied(t, client.post(userEditSelfURL, tamperSelf), "regular POST self edit")

		permLiveAuthAssertDenied(t, client.post(userDelOtherURL, url.Values{}), "regular POST auth:user:delete")

		// Verify SQLite state untouched.
		reloadedReg := permLiveAuthReloadUser(t, regular.ID)
		if reloadedReg.IsAdministrator {
			t.Errorf("regular user escalated IsAdministrator=true!")
		}
		if cnt, _ := queries.GetQuerySet(&auth.User{}).Filter("ID", targetUser.ID).Count(); cnt != 1 {
			t.Errorf("regular user deleted targetUser!")
		}
		if cnt, _ := queries.GetQuerySet(&customers.Customer{}).Filter("Email", "la_reg_forged@example.com").Count(); cnt != 0 {
			t.Errorf("regular user created forged customer!")
		}
		reloadedCust, err := queries.GetQuerySet(&customers.Customer{}).Filter("ID", seedCust.ID).Get()
		if err != nil || reloadedCust.Object.FirstName != "Seed" {
			t.Errorf("regular user mutated or deleted seedCust: %+v err=%v", reloadedCust, err)
		}
	})

	t.Run("PublicRegistrationCannotEscalateIsAdministrator", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		regURL := django.Reverse("auth:register")
		resp := client.post(regURL, url.Values{
			"email":            {"la_reg_tamper@liveauth.example.com"},
			"username":         {"la_reg_tamper"},
			"password":         {permLiveAuthPassword},
			"passwordConfirm":  {permLiveAuthPassword},
			"IsAdministrator":  {"on"},
			"is_administrator": {"true"},
		})
		if resp.Code != http.StatusSeeOther && resp.Code != http.StatusFound {
			t.Fatalf("POST /auth/register: expected redirect, got %d body=%q", resp.Code, permLiveAuthSnippet(resp.Body))
		}
		row, err := auth.GetUserQuerySet().WithContext(t.Context()).Filter("Username", "la_reg_tamper").Get()
		if err != nil {
			t.Fatalf("expected newly registered user in DB: %v", err)
		}
		if row.Object.IsAdministrator {
			t.Errorf("SECURITY BUG: /auth/register allowed IsAdministrator escalation via POST tampering!")
		}

		// Logging in as newly registered user must still be denied /admin/.
		client.loginAdmin(row.Object, permLiveAuthPassword)
		permLiveAuthAssertDenied(t, client.get(homeURL), "newly registered user GET /admin/")
	})
}

// ---------------------------------------------------------------------------
// 3. Active Admin User with Zero / Selective / Full Tester Grants + Nil Tester
// ---------------------------------------------------------------------------

func TestPermLiveAuth_ActiveAdminUserWithTesterModesAndNilTester(t *testing.T) {
	homeURL := admin.AdminSite.Reverse("home")
	reloginURL := admin.AdminSite.Reverse("relogin")
	shopIndexURL := admin.AdminSite.Reverse("shop")
	custListURL := admin.AdminSite.Reverse("shop:customers")
	custAddURL := admin.AdminSite.Reverse("shop:customers:add")
	userListURL := admin.AdminSite.Reverse("auth:user")
	userAddURL := admin.AdminSite.Reverse("auth:user:add")
	userCT := contenttypes.NewContentType(&auth.User{}).ShortTypeName()
	searchURL := fmt.Sprintf("%s?content_type=%s&global-search=admin",
		admin.AdminSite.Reverse("search"), url.QueryEscape(userCT))
	userChooserURL := admin.AdminSite.Reverse("auth:user:chooser:list")

	t.Run("NilPermissionsTester_ActiveAdminAllowed_RegularAndInactiveDenied", func(t *testing.T) {
		permLiveAuthSetup(t, nil)

		activeAdmin := permLiveAuthCreateUser(t, "niladm", permLiveAuthPassword, true, true)
		activeRegular := permLiveAuthCreateUser(t, "nilreg", permLiveAuthPassword, true, false)
		inactiveAdmin := permLiveAuthCreateUser(t, "nilina", permLiveAuthPassword, false, true)

		// Active admin with permissions.Tester == nil gets defaultLog -> IsAdmin() == true -> full access.
		adminClient := permLiveAuthNewClient(t)
		adminClient.mustLoginAdmin(activeAdmin, permLiveAuthPassword)
		permLiveAuthAssertOK(t, adminClient.get(homeURL), "nil tester activeAdmin GET home")
		permLiveAuthAssertOK(t, adminClient.get(shopIndexURL), "nil tester activeAdmin GET shop index")
		permLiveAuthAssertOK(t, adminClient.get(userListURL), "nil tester activeAdmin GET auth:user")
		permLiveAuthAssertOK(t, adminClient.get(custListURL), "nil tester activeAdmin GET shop:customers")
		permLiveAuthAssertOK(t, adminClient.get(searchURL), "nil tester activeAdmin GET search")
		permLiveAuthAssertOK(t, adminClient.get(userChooserURL), "nil tester activeAdmin GET user chooser")

		// Active regular user with permissions.Tester == nil gets DEFAULT_HAS_PERMISSION (false) -> denied!
		regClient := permLiveAuthNewClient(t)
		regClient.loginAdmin(activeRegular, permLiveAuthPassword)
		permLiveAuthAssertDenied(t, regClient.get(homeURL), "nil tester activeRegular GET home")
		permLiveAuthAssertDenied(t, regClient.get(userListURL), "nil tester activeRegular GET auth:user")
		permLiveAuthAssertDenied(t, regClient.get(custListURL), "nil tester activeRegular GET shop:customers")

		// Inactive admin with permissions.Tester == nil cannot log in or access admin!
		inactClient := permLiveAuthNewClient(t)
		respInactLogin := inactClient.loginAdmin(inactiveAdmin, permLiveAuthPassword)
		if respInactLogin.Code != http.StatusOK {
			t.Errorf("nil tester inactiveAdmin login: expected 200 error form, got %d", respInactLogin.Code)
		}
		permLiveAuthAssertLoginRedirect(t, inactClient.get(homeURL), "nil tester inactiveAdmin GET home")
	})

	t.Run("ActiveAdminWithZeroTesterGrants", func(t *testing.T) {
		// Custom Tester with autoAdmin=false and ZERO grants:
		// authenticatedMiddleware short-circuits on user.IsAdmin(), so Home is 200,
		// while every permission-gated view/app/model/chooser/search must obey Tester!
		zeroTester := permLiveAuthNewFuncTester(false, func(_ *http.Request, _ *auth.User, _ any, _ string) bool {
			return false
		})
		permLiveAuthSetup(t, zeroTester)

		activeAdmin := permLiveAuthCreateUser(t, "zeroadm", permLiveAuthPassword, true, true)
		victim := permLiveAuthCreateUser(t, "zerovic", permLiveAuthPassword, true, false)

		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(activeAdmin, permLiveAuthPassword)

		// Admin home passes authenticatedMiddleware because user.IsAdmin() is true.
		respHome := client.get(homeURL)
		permLiveAuthAssertOK(t, respHome, "zero-grant activeAdmin GET home")

		// Footer menu should NOT render "Edit Account" when Tester explicitly denies admin:edit!
		editSelfURL := admin.AdminSite.Reverse("auth:user:edit", activeAdmin.ID)
		if strings.Contains(respHome.Body, "Edit Account") || strings.Contains(respHome.Body, editSelfURL) {
			t.Errorf("SECURITY/CONSISTENCY BUG: footer menu rendered 'Edit Account' (%q) for activeAdmin even though permissions.Tester denied admin:edit (once.go short-circuits on user.IsAdmin())",
				editSelfURL)
		}

		// ReLogInHandler redirects active IsAdmin() back to home.
		respRelogin := client.get(reloginURL)
		if respRelogin.Code != http.StatusSeeOther || respRelogin.Location != homeURL {
			t.Errorf("zero-grant activeAdmin GET relogin: expected 303->%q, got %d->%q",
				homeURL, respRelogin.Code, respRelogin.Location)
		}

		// App index, model list/add/edit/delete, and chooser must all be denied by zeroTester.
		permLiveAuthAssertDenied(t, client.get(shopIndexURL), "zero-grant activeAdmin GET shop index")
		permLiveAuthAssertDenied(t, client.get(custListURL), "zero-grant activeAdmin GET shop:customers")
		permLiveAuthAssertDenied(t, client.get(custAddURL), "zero-grant activeAdmin GET shop:customers:add")
		permLiveAuthAssertDenied(t, client.get(userListURL), "zero-grant activeAdmin GET auth:user")
		permLiveAuthAssertDenied(t, client.get(userAddURL), "zero-grant activeAdmin GET auth:user:add")
		permLiveAuthAssertDenied(t, client.get(editSelfURL), "zero-grant activeAdmin GET auth:user:edit self")
		permLiveAuthAssertDenied(t, client.get(admin.AdminSite.Reverse("auth:user:delete", victim.ID)), "zero-grant activeAdmin GET auth:user:delete")
		permLiveAuthAssertDenied(t, client.get(userChooserURL), "zero-grant activeAdmin GET auth:user chooser")

		// Admin search must NOT leak victim's auth.User record when Tester grants zero permissions!
		respSearch := client.get(admin.AdminSite.Reverse("search") + "?global-search=" + url.QueryEscape(victim.Email.Address))
		if respSearch.Code == http.StatusOK && strings.Contains(respSearch.Body, victim.Email.Address) {
			t.Errorf("SECURITY BUG: /admin/search/ leaked auth.User %q to user with ZERO permissions from permissions.Tester (SearchView/SearchOptions lack view permission checks)",
				victim.Email.Address)
		}

		if zeroTester.seenUser(activeAdmin.ID) == 0 {
			t.Errorf("expected permissions.Tester to observe live *auth.User ID=%d", activeAdmin.ID)
		}
	})

	t.Run("ActiveAdminWithSelectiveTesterGrants", func(t *testing.T) {
		// Grant ONLY shop app view + view_list on *customers.Customer. Deny everything else.
		selectiveTester := permLiveAuthNewFuncTester(false, func(_ *http.Request, _ *auth.User, obj any, perm string) bool {
			if perm == "admin:view_app:shop" {
				return true
			}
			if _, isCust := obj.(*customers.Customer); isCust && perm == "admin:view_list" {
				return true
			}
			return false
		})
		permLiveAuthSetup(t, selectiveTester)

		activeAdmin := permLiveAuthCreateUser(t, "seladm", permLiveAuthPassword, true, true)
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(activeAdmin, permLiveAuthPassword)

		// Allowed by selective grants:
		permLiveAuthAssertOK(t, client.get(homeURL), "selective activeAdmin GET home")
		permLiveAuthAssertOK(t, client.get(shopIndexURL), "selective activeAdmin GET shop index")
		permLiveAuthAssertOK(t, client.get(custListURL), "selective activeAdmin GET shop:customers")

		// Denied by selective grants:
		permLiveAuthAssertDenied(t, client.get(custAddURL), "selective activeAdmin GET shop:customers:add")
		permLiveAuthAssertDenied(t, client.post(custAddURL, url.Values{
			"Email": {"la_sel_denied@example.com"}, "FirstName": {"No"}, "LastName": {"Add"},
		}), "selective activeAdmin POST shop:customers:add")
		permLiveAuthAssertDenied(t, client.get(userListURL), "selective activeAdmin GET auth:user")
		permLiveAuthAssertDenied(t, client.get(userChooserURL), "selective activeAdmin GET auth:user chooser")
	})

	t.Run("ActiveAdminWithFullTesterGrants", func(t *testing.T) {
		fullTester := permLiveAuthNewFuncTester(false, func(_ *http.Request, _ *auth.User, _ any, _ string) bool {
			return true
		})
		permLiveAuthSetup(t, fullTester)

		activeAdmin := permLiveAuthCreateUser(t, "fulladm", permLiveAuthPassword, true, true)
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(activeAdmin, permLiveAuthPassword)

		permLiveAuthAssertOK(t, client.get(homeURL), "full-grant activeAdmin GET home")
		permLiveAuthAssertOK(t, client.get(shopIndexURL), "full-grant activeAdmin GET shop index")
		permLiveAuthAssertOK(t, client.get(custListURL), "full-grant activeAdmin GET shop:customers")
		permLiveAuthAssertOK(t, client.get(userListURL), "full-grant activeAdmin GET auth:user")
		permLiveAuthAssertOK(t, client.get(userAddURL), "full-grant activeAdmin GET auth:user:add")
		permLiveAuthAssertOK(t, client.get(searchURL), "full-grant activeAdmin GET search")
		permLiveAuthAssertOK(t, client.get(userChooserURL), "full-grant activeAdmin GET auth:user chooser")
	})
}

// ---------------------------------------------------------------------------
// 4. Real Logout Invalidation, Cookie Replay Attack & Session Token Rotation
// ---------------------------------------------------------------------------

func TestPermLiveAuth_RealLogoutInvalidatesSessionAndBlocksCookieReplay(t *testing.T) {
	permLiveAuthSetup(t, users.NewPermissionsBackend())

	adminUser := permLiveAuthCreateUser(t, "logadm", permLiveAuthPassword, true, true)
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&customers.Customer{}).Filter("Email__icontains", "la_replay_").Delete()
	})

	homeURL := admin.AdminSite.Reverse("home")
	userListURL := admin.AdminSite.Reverse("auth:user")
	custAddURL := admin.AdminSite.Reverse("shop:customers:add")
	adminLogoutURL := admin.AdminSite.Reverse("logout")
	authLogoutURL := django.Reverse("auth:logout")

	t.Run("AdminPOSTLogoutInvalidatesSessionAndBlocksOldCookieReplay", func(t *testing.T) {
		client := permLiveAuthNewClient(t)

		// Pre-login GET /admin/login/ to test session token rotation on login.
		permLiveAuthAssertOK(t, client.get(admin.AdminSite.Reverse("login")), "GET /admin/login/")
		preLoginCookies := client.cookies()

		// Real login via POST /admin/login/.
		client.mustLoginAdmin(adminUser, permLiveAuthPassword)
		liveCookies := client.cookies()
		if len(liveCookies) == 0 {
			t.Fatalf("expected session cookie after login")
		}
		if len(preLoginCookies) > 0 && preLoginCookies[0].Value == liveCookies[0].Value {
			t.Errorf("expected session token rotation on login (RenewToken), got identical token %q", liveCookies[0].Value)
		}

		// Confirm captured raw cookie works BEFORE logout.
		permLiveAuthAssertOK(t, permLiveAuthDoWithCookies(t, http.MethodGet, homeURL, nil, liveCookies), "captured cookie GET home before logout")
		permLiveAuthAssertOK(t, permLiveAuthDoWithCookies(t, http.MethodGet, userListURL, nil, liveCookies), "captured cookie GET auth:user before logout")

		// Real logout via POST /admin/logout/.
		respLogout := client.post(adminLogoutURL, nil)
		if respLogout.Code != http.StatusSeeOther || respLogout.Location != admin.AdminSite.Reverse("login") {
			t.Errorf("POST %s: expected 303->%q, got %d->%q",
				adminLogoutURL, admin.AdminSite.Reverse("login"), respLogout.Code, respLogout.Location)
		}

		// Jar client is now unauthenticated.
		permLiveAuthAssertLoginRedirect(t, client.get(homeURL), "jar client GET home after POST logout")
		permLiveAuthAssertLoginRedirect(t, client.get(userListURL), "jar client GET auth:user after POST logout")

		// REPLAY ATTACK: replay captured pre-logout cookie directly to protected endpoints!
		permLiveAuthAssertLoginRedirect(t,
			permLiveAuthDoWithCookies(t, http.MethodGet, homeURL, nil, liveCookies),
			"replayed cookie GET home after POST logout")
		permLiveAuthAssertLoginRedirect(t,
			permLiveAuthDoWithCookies(t, http.MethodGet, userListURL, nil, liveCookies),
			"replayed cookie GET auth:user after POST logout")
		permLiveAuthAssertLoginRedirect(t,
			permLiveAuthDoWithCookies(t, http.MethodPost, custAddURL, url.Values{
				"Email": {"la_replay_post@example.com"}, "FirstName": {"Replay"}, "LastName": {"Attack"},
			}, liveCookies),
			"replayed cookie POST customers:add after POST logout")

		if cnt, _ := queries.GetQuerySet(&customers.Customer{}).Filter("Email", "la_replay_post@example.com").Count(); cnt != 0 {
			t.Fatalf("SECURITY BUG: replayed post-logout cookie created a customer!")
		}
	})

	t.Run("AdminGETLogoutInvalidatesSessionAndBlocksCookieReplay", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(adminUser, permLiveAuthPassword)
		liveCookies := client.cookies()
		permLiveAuthAssertOK(t, permLiveAuthDoWithCookies(t, http.MethodGet, homeURL, nil, liveCookies), "before GET logout")

		respLogout := client.get(adminLogoutURL)
		if respLogout.Code != http.StatusSeeOther {
			t.Errorf("GET %s: expected 303 redirect, got %d", adminLogoutURL, respLogout.Code)
		}

		permLiveAuthAssertLoginRedirect(t,
			permLiveAuthDoWithCookies(t, http.MethodGet, homeURL, nil, liveCookies),
			"replayed cookie GET home after GET logout")
		permLiveAuthAssertLoginRedirect(t,
			permLiveAuthDoWithCookies(t, http.MethodGet, userListURL, nil, liveCookies),
			"replayed cookie GET auth:user after GET logout")
	})

	t.Run("AuthPOSTLogoutAlsoInvalidatesAdminSessionAndBlocksReplay", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(adminUser, permLiveAuthPassword)
		liveCookies := client.cookies()
		permLiveAuthAssertOK(t, permLiveAuthDoWithCookies(t, http.MethodGet, homeURL, nil, liveCookies), "before /auth/logout")

		respLogout := client.post(authLogoutURL, nil)
		if respLogout.Code != http.StatusSeeOther {
			t.Errorf("POST %s: expected 303 redirect, got %d", authLogoutURL, respLogout.Code)
		}

		permLiveAuthAssertLoginRedirect(t,
			permLiveAuthDoWithCookies(t, http.MethodGet, homeURL, nil, liveCookies),
			"replayed cookie GET home after /auth/logout")
		permLiveAuthAssertLoginRedirect(t,
			permLiveAuthDoWithCookies(t, http.MethodGet, userListURL, nil, liveCookies),
			"replayed cookie GET auth:user after /auth/logout")
	})

	t.Run("UsernameLoginModeWorksAndHonorsLogout", func(t *testing.T) {
		orig := auth.Auth.LoginWithEmail
		auth.Auth.LoginWithEmail = false
		t.Cleanup(func() { auth.Auth.LoginWithEmail = orig })

		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(adminUser, permLiveAuthPassword)
		liveCookies := client.cookies()
		permLiveAuthAssertOK(t, client.get(homeURL), "username login GET home")

		client.post(adminLogoutURL, nil)
		permLiveAuthAssertLoginRedirect(t,
			permLiveAuthDoWithCookies(t, http.MethodGet, homeURL, nil, liveCookies),
			"replayed cookie after username-mode logout")
	})
}

// ---------------------------------------------------------------------------
// 5. Admin auth.User Model CRUD, Read-Only List Links & Bulk-Delete Guards
// ---------------------------------------------------------------------------

func TestPermLiveAuth_UserModelCRUDPermissionsAndBulkDelete(t *testing.T) {
	bareStaff := permLiveAuthCreateUser(t, "crbare", permLiveAuthPassword, true, false)
	viewerStaff := permLiveAuthCreateUser(t, "crview", permLiveAuthPassword, true, false)
	deleterNoBulk := permLiveAuthCreateUser(t, "crdelnb", permLiveAuthPassword, true, false)
	partialDeleter := permLiveAuthCreateUser(t, "crpdel", permLiveAuthPassword, true, false)

	victimA := permLiveAuthCreateUser(t, "crvica", permLiveAuthPassword, true, false)
	victimB := permLiveAuthCreateUser(t, "crvicb", permLiveAuthPassword, true, false)

	tester := permLiveAuthNewFuncTester(true, func(_ *http.Request, u *auth.User, obj any, perm string) bool {
		switch u.ID {
		case bareStaff.ID:
			return perm == "admin:access_admin"
		case viewerStaff.ID:
			if perm == "admin:access_admin" || perm == "admin:view_app:auth" {
				return true
			}
			if _, ok := obj.(*auth.User); ok && perm == "admin:view_list" {
				return true
			}
			return false
		case deleterNoBulk.ID:
			// Explicitly has admin:delete and admin:view_list on auth.User,
			// but explicitly LACKS admin:bulk_actions!
			if perm == "admin:access_admin" || perm == "admin:view_app:auth" {
				return true
			}
			if _, ok := obj.(*auth.User); ok && (perm == "admin:view_list" || perm == "admin:delete") {
				return true
			}
			return false
		case partialDeleter.ID:
			// Allowed to delete victimA ONLY; explicitly DENIED on victimB!
			if perm == "admin:access_admin" || perm == "admin:view_app:auth" || perm == "admin:bulk_actions" {
				return true
			}
			if target, ok := obj.(*auth.User); ok {
				if perm == "admin:view_list" {
					return true
				}
				if perm == "admin:delete" {
					return target.ID == victimA.ID
				}
			}
			return false
		default:
			return false
		}
	})
	permLiveAuthSetup(t, tester)

	userListURL := admin.AdminSite.Reverse("auth:user")
	userAddURL := admin.AdminSite.Reverse("auth:user:add")
	userEditVictimA := admin.AdminSite.Reverse("auth:user:edit", victimA.ID)
	userDelVictimA := admin.AdminSite.Reverse("auth:user:delete", victimA.ID)
	userBulkDelURL := admin.AdminSite.Reverse("auth:user:bulk_delete")
	groupListURL := admin.AdminSite.Reverse("auth:groups")
	permListURL := admin.AdminSite.Reverse("auth:permissions")
	userChooserURL := admin.AdminSite.Reverse("auth:user:chooser:list")

	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&auth.User{}).Filter("Username__startswith", "la_crforged").Delete()
	})

	t.Run("BareStaffDeniedAllAuthUserCRUDAndChoosers", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(bareStaff, permLiveAuthPassword)

		permLiveAuthAssertOK(t, client.get(admin.AdminSite.Reverse("home")), "bareStaff GET home")
		permLiveAuthAssertDenied(t, client.get(userListURL), "bareStaff GET auth:user")
		permLiveAuthAssertDenied(t, client.get(userAddURL), "bareStaff GET auth:user:add")
		permLiveAuthAssertDenied(t, client.post(userAddURL, url.Values{
			"Email": {"la_crforged1@example.com"}, "Username": {"la_crforged1"},
			"FirstName": {"F"}, "LastName": {"1"}, "Password": {permLiveAuthPassword}, "IsActive": {"on"},
		}), "bareStaff POST auth:user:add")
		permLiveAuthAssertDenied(t, client.get(userEditVictimA), "bareStaff GET auth:user:edit")
		permLiveAuthAssertDenied(t, client.post(userEditVictimA, permLiveAuthUserEditForm(victimA)), "bareStaff POST auth:user:edit")
		permLiveAuthAssertDenied(t, client.get(userDelVictimA), "bareStaff GET auth:user:delete")
		permLiveAuthAssertDenied(t, client.post(userDelVictimA, url.Values{}), "bareStaff POST auth:user:delete")
		permLiveAuthAssertDenied(t, client.post(fmt.Sprintf("%s?pk_list=%d", userBulkDelURL, victimA.ID), url.Values{}), "bareStaff POST auth:user:bulk_delete")
		permLiveAuthAssertDenied(t, client.get(groupListURL), "bareStaff GET auth:groups")
		permLiveAuthAssertDenied(t, client.get(permListURL), "bareStaff GET auth:permissions")
		permLiveAuthAssertDenied(t, client.get(userChooserURL), "bareStaff GET auth:user chooser")

		if cnt, _ := queries.GetQuerySet(&auth.User{}).Filter("Username", "la_crforged1").Count(); cnt != 0 {
			t.Fatalf("bareStaff created a user!")
		}
		if cnt, _ := queries.GetQuerySet(&auth.User{}).Filter("ID", victimA.ID).Count(); cnt != 1 {
			t.Fatalf("bareStaff deleted victimA!")
		}
	})

	t.Run("ReadOnlyUserViewerCanListButCannotMutateOrSeeEditLinks", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(viewerStaff, permLiveAuthPassword)

		respList := client.get(userListURL)
		permLiveAuthAssertOK(t, respList, "viewerStaff GET auth:user")
		if !strings.Contains(respList.Body, victimA.Email.Address) {
			t.Fatalf("expected victimA email in auth:user list")
		}

		// Read-only viewer MUST NOT see Add button or Edit links for auth:user!
		if strings.Contains(respList.Body, userAddURL) {
			t.Errorf("auth:user list rendered Add URL %q for read-only viewer", userAddURL)
		}
		if strings.Contains(respList.Body, userEditVictimA) {
			t.Errorf("SECURITY BUG: auth:user list rendered Email__Edit link %q for read-only viewer lacking admin:edit", userEditVictimA)
		}

		// All write/delete endpoints must be denied.
		permLiveAuthAssertDenied(t, client.get(userAddURL), "viewerStaff GET auth:user:add")
		permLiveAuthAssertDenied(t, client.post(userAddURL, url.Values{
			"Email": {"la_crforged2@example.com"}, "Username": {"la_crforged2"},
			"FirstName": {"F"}, "LastName": {"2"}, "Password": {permLiveAuthPassword}, "IsActive": {"on"},
		}), "viewerStaff POST auth:user:add")
		permLiveAuthAssertDenied(t, client.get(userEditVictimA), "viewerStaff GET auth:user:edit")
		permLiveAuthAssertDenied(t, client.post(userEditVictimA, permLiveAuthUserEditForm(victimA)), "viewerStaff POST auth:user:edit")
		permLiveAuthAssertDenied(t, client.post(userDelVictimA, url.Values{}), "viewerStaff POST auth:user:delete")
		permLiveAuthAssertDenied(t, client.post(fmt.Sprintf("%s?pk_list=%d", userBulkDelURL, victimA.ID), url.Values{}), "viewerStaff POST auth:user:bulk_delete")

		// Bulk action POST on list view must not delete or redirect to bulk_delete.
		respBulkAct := client.post(userListURL, url.Values{
			"list_action":      {"delete"},
			"list__row_select": {strconv.FormatUint(victimA.ID, 10)},
		})
		if strings.HasPrefix(respBulkAct.Location, userBulkDelURL) {
			t.Errorf("viewerStaff bulk delete list_action redirected to bulk_delete: %q", respBulkAct.Location)
		}

		if cnt, _ := queries.GetQuerySet(&auth.User{}).Filter("Username", "la_crforged2").Count(); cnt != 0 {
			t.Fatalf("viewerStaff created a user!")
		}
		if cnt, _ := queries.GetQuerySet(&auth.User{}).Filter("ID", victimA.ID).Count(); cnt != 1 {
			t.Fatalf("viewerStaff deleted victimA!")
		}
	})

	t.Run("MixedObjectPermissionBulkDeleteDeniesEntireBatch", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(partialDeleter, permLiveAuthPassword)

		// Batch includes victimA (allowed) + victimB (denied) -> MUST deny the entire batch!
		mixedURL := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", userBulkDelURL, victimA.ID, victimB.ID)
		permLiveAuthAssertDenied(t, client.get(mixedURL), "partialDeleter GET mixed bulk_delete")
		permLiveAuthAssertDenied(t, client.post(mixedURL, url.Values{}), "partialDeleter POST mixed bulk_delete")

		if cnt, _ := queries.GetQuerySet(&auth.User{}).Filter("ID__in", victimA.ID, victimB.ID).Count(); cnt != 2 {
			t.Fatalf("mixed bulk_delete deleted one or more users despite victimB being forbidden (remaining=%d)", cnt)
		}
	})

	t.Run("DirectBulkDeleteEndpointRequiresBulkActionsPermission", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(deleterNoBulk, permLiveAuthPassword)

		// List bulk action POST should NOT allow list_action=delete without admin:bulk_actions.
		respListPost := client.post(userListURL, url.Values{
			"list_action":      {"delete"},
			"list__row_select": {strconv.FormatUint(victimA.ID, 10)},
		})
		if strings.HasPrefix(respListPost.Location, userBulkDelURL) {
			t.Errorf("deleterNoBulk triggered list_action=delete despite lacking admin:bulk_actions")
		}

		// Directly hitting the bulk_delete URL with multiple PKs without admin:bulk_actions
		// MUST be denied; otherwise admin:bulk_actions can be bypassed directly!
		bulkTarget := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", userBulkDelURL, victimA.ID, victimB.ID)
		respDirect := client.post(bulkTarget, url.Values{})
		permLiveAuthAssertDenied(t, respDirect,
			"SECURITY BUG: user lacking admin:bulk_actions bypassed restriction by POSTing directly to auth:user:bulk_delete")

		if cnt, _ := queries.GetQuerySet(&auth.User{}).Filter("ID__in", victimA.ID, victimB.ID).Count(); cnt != 2 {
			t.Errorf("SECURITY BUG: direct POST to bulk_delete deleted users despite missing admin:bulk_actions (remaining=%d)", cnt)
		}
	})
}

// ---------------------------------------------------------------------------
// 6. Self-Edit ("Edit Account") Privilege Escalation & POST Tampering
// ---------------------------------------------------------------------------

func TestPermLiveAuth_SelfEditPrivilegeEscalationAndPostTampering(t *testing.T) {
	t.Run("SelfEditStaffCannotEditOthersOrEscalateOwnPrivileges", func(t *testing.T) {
		selfStaff := permLiveAuthCreateUser(t, "selfstf", permLiveAuthPassword, true, false)
		otherUser := permLiveAuthCreateUser(t, "selfoth", permLiveAuthPassword, true, false)
		otherAdmin := permLiveAuthCreateUser(t, "selfadm", permLiveAuthPassword, true, true)
		secretPerm := permLiveAuthEnsurePerm(t, "liveauth:super_secret_perm")
		adminGroup := permLiveAuthCreateGroup(t, "LiveAuthEscalationGroup", "liveauth:super_secret_perm")

		// Policy: selfStaff can ONLY access admin and edit THEIR OWN auth.User record
		// (the exact object-scoped pattern used by the footer "Edit Account" menu link).
		tester := permLiveAuthNewFuncTester(true, func(_ *http.Request, u *auth.User, obj any, perm string) bool {
			if u.ID != selfStaff.ID {
				return false
			}
			if perm == "admin:access_admin" || perm == "admin:view_app:auth" {
				return true
			}
			if target, ok := obj.(*auth.User); ok && perm == "admin:edit" {
				return target.ID == selfStaff.ID
			}
			return false
		})
		permLiveAuthSetup(t, tester)

		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(selfStaff, permLiveAuthPassword)

		// 1. Footer menu shows "Edit Account" pointing to self.
		editSelfURL := admin.AdminSite.Reverse("auth:user:edit", selfStaff.ID)
		respHome := client.get(admin.AdminSite.Reverse("home"))
		permLiveAuthAssertOK(t, respHome, "selfStaff GET home")
		if !strings.Contains(respHome.Body, "Edit Account") || !strings.Contains(respHome.Body, editSelfURL) {
			t.Errorf("expected footer 'Edit Account' link %q for selfStaff", editSelfURL)
		}

		// 2. selfStaff MUST be denied editing other users or administrators.
		editOtherURL := admin.AdminSite.Reverse("auth:user:edit", otherUser.ID)
		editAdminURL := admin.AdminSite.Reverse("auth:user:edit", otherAdmin.ID)
		permLiveAuthAssertDenied(t, client.get(editOtherURL), "selfStaff GET edit otherUser")
		permLiveAuthAssertDenied(t, client.post(editOtherURL, permLiveAuthUserEditForm(otherUser)), "selfStaff POST edit otherUser")
		permLiveAuthAssertDenied(t, client.get(editAdminURL), "selfStaff GET edit otherAdmin")
		permLiveAuthAssertDenied(t, client.post(editAdminURL, permLiveAuthUserEditForm(otherAdmin)), "selfStaff POST edit otherAdmin")

		// 3. selfStaff CAN legitimately update own FirstName.
		permLiveAuthAssertOK(t, client.get(editSelfURL), "selfStaff GET edit self")
		benignForm := permLiveAuthUserEditForm(selfStaff)
		benignForm.Set("FirstName", "UpdatedSelf")
		respBenign := client.post(editSelfURL, benignForm)
		permLiveAuthAssertRedirectNotAuth(t, respBenign, "selfStaff benign FirstName edit")
		reloaded := permLiveAuthReloadUser(t, selfStaff.ID)
		if reloaded.FirstName != "UpdatedSelf" {
			t.Fatalf("expected benign self-edit to persist FirstName='UpdatedSelf', got %q", reloaded.FirstName)
		}

		// 4. PRIVILEGE ESCALATION ATTACK via POST tampering on self-edit:
		// Non-admin staff submits IsAdministrator=on + privileged Permission & Group IDs!
		escalateForm := permLiveAuthUserEditForm(reloaded)
		escalateForm.Set("IsAdministrator", "on")
		escalateForm.Add("Permissions", strconv.FormatUint(secretPerm.ID, 10))
		escalateForm.Add("Groups", strconv.FormatUint(adminGroup.ID, 10))
		_ = client.post(editSelfURL, escalateForm)

		afterAttack := permLiveAuthReloadUser(t, selfStaff.ID)
		if afterAttack.IsAdministrator {
			t.Errorf("SECURITY BUG (CRITICAL): non-admin staff user escalated own IsAdministrator=true via self-edit POST tampering on %s", editSelfURL)
		}
		if afterAttack.HasObjectPermission(t.Context(), nil, secretPerm.Name) {
			t.Errorf("SECURITY BUG (CRITICAL): non-admin staff user granted themselves permission %q / group %q via self-edit POST tampering on %s",
				secretPerm.Name, adminGroup.Name, editSelfURL)
		}
	})

	t.Run("NonAdminUserCreatorCannotMintAdministratorAccount", func(t *testing.T) {
		creatorStaff := permLiveAuthCreateUser(t, "crstf", permLiveAuthPassword, true, false)
		t.Cleanup(func() {
			_, _ = queries.GetQuerySet(&auth.User{}).Filter("Username", "la_minted_su").Delete()
		})

		// Policy: non-admin staff has admin:add on auth.User (e.g. onboarding clerk),
		// but is NOT an administrator.
		tester := permLiveAuthNewFuncTester(true, func(_ *http.Request, u *auth.User, obj any, perm string) bool {
			if u.ID != creatorStaff.ID {
				return false
			}
			if perm == "admin:access_admin" || perm == "admin:view_app:auth" {
				return true
			}
			if _, ok := obj.(*auth.User); ok && (perm == "admin:view_list" || perm == "admin:add") {
				return true
			}
			return false
		})
		permLiveAuthSetup(t, tester)

		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(creatorStaff, permLiveAuthPassword)

		// Attempt to create a brand-new user with IsAdministrator=on!
		_ = client.post(admin.AdminSite.Reverse("auth:user:add"), url.Values{
			"Email":           {"la_minted_su@liveauth.example.com"},
			"Username":        {"la_minted_su"},
			"FirstName":       {"Minted"},
			"LastName":        {"Superuser"},
			"Password":        {permLiveAuthPassword},
			"IsAdministrator": {"on"},
			"IsActive":        {"on"},
		})

		row, err := auth.GetUserQuerySet().WithContext(t.Context()).Filter("Username", "la_minted_su").Get()
		if err == nil && row.Object.IsAdministrator {
			t.Errorf("SECURITY BUG (CRITICAL): non-administrator staff with admin:add minted a new IsAdministrator=true account (%s) via auth:user:add POST tampering",
				row.Object.Username)
		}
	})

	t.Run("RealPermissionsBackend_ShopStaffCannotEscalateViaAuthUserEdit", func(t *testing.T) {
		// Tests the REAL contrib/auth users.PermissionsBackend end-to-end:
		// A shop staff user is granted admin:access_admin + admin:view_app:shop + admin:edit
		// (intended to edit shop records) with NO auth app permissions.
		permLiveAuthSetup(t, users.NewPermissionsBackend())

		shopStaff := permLiveAuthCreateUser(t, "shpesc", permLiveAuthPassword, true, false)
		targetSuper := permLiveAuthCreateUser(t, "shpsup", permLiveAuthPassword, true, true)
		permLiveAuthGrantPerms(t, shopStaff, "admin:access_admin", "admin:view_app:shop", "admin:edit")

		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(shopStaff, permLiveAuthPassword)

		// Attempt 1: escalate own account to IsAdministrator=true!
		editSelfURL := admin.AdminSite.Reverse("auth:user:edit", shopStaff.ID)
		formSelf := permLiveAuthUserEditForm(shopStaff)
		formSelf.Set("IsAdministrator", "on")
		respSelf := client.post(editSelfURL, formSelf)
		permLiveAuthAssertDenied(t, respSelf, "shopStaff POST self auth:user:edit with real PermissionsBackend")

		if permLiveAuthReloadUser(t, shopStaff.ID).IsAdministrator {
			t.Errorf("SECURITY BUG (CRITICAL): with real users.PermissionsBackend, shopStaff with generic admin:edit escalated own account to IsAdministrator=true via %s", editSelfURL)
		}

		// Attempt 2: hijack superuser's password!
		editSuperURL := admin.AdminSite.Reverse("auth:user:edit", targetSuper.ID)
		formSuper := permLiveAuthUserEditForm(targetSuper)
		formSuper.Set("Password", "HijackedPass9!")
		formSuper.Set("PasswordConfirm", "HijackedPass9!")
		respSuper := client.post(editSuperURL, formSuper)
		permLiveAuthAssertDenied(t, respSuper, "shopStaff POST superuser password hijack with real PermissionsBackend")

		reloadedSuper := permLiveAuthReloadUser(t, targetSuper.ID)
		if err := auth.CheckPassword(reloadedSuper, "HijackedPass9!"); err == nil {
			t.Errorf("SECURITY BUG (CRITICAL): with real users.PermissionsBackend, shopStaff hijacked superuser %s password via %s",
				targetSuper.Username, editSuperURL)
		}
	})
}

// ---------------------------------------------------------------------------
// 7. Password Change & Administrator Account Protection Tests
// ---------------------------------------------------------------------------

func TestPermLiveAuth_PasswordChangeAndAdminAccountProtection(t *testing.T) {
	viewerStaff := permLiveAuthCreateUser(t, "pwview", permLiveAuthPassword, true, false)
	helpdeskStaff := permLiveAuthCreateUser(t, "pwhlp", permLiveAuthPassword, true, false)
	superuser := permLiveAuthCreateUser(t, "pwsu", permLiveAuthPassword, true, true)
	targetAdmin := permLiveAuthCreateUser(t, "pwtadm", permLiveAuthPassword, true, true)
	targetRegular := permLiveAuthCreateUser(t, "pwtreg", permLiveAuthPassword, true, false)

	tester := permLiveAuthNewFuncTester(true, func(_ *http.Request, u *auth.User, obj any, perm string) bool {
		switch u.ID {
		case viewerStaff.ID:
			if perm == "admin:access_admin" || perm == "admin:view_app:auth" {
				return true
			}
			_, isUser := obj.(*auth.User)
			return isUser && perm == "admin:view_list"
		case helpdeskStaff.ID:
			// Non-administrator staff with admin:edit on auth.User (e.g. helpdesk).
			if perm == "admin:access_admin" || perm == "admin:view_app:auth" {
				return true
			}
			_, isUser := obj.(*auth.User)
			return isUser && (perm == "admin:view_list" || perm == "admin:edit")
		default:
			return false
		}
	})
	permLiveAuthSetup(t, tester)

	t.Run("UnauthorizedUserCannotChangeAnyPassword", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(viewerStaff, permLiveAuthPassword)

		for _, target := range []*auth.User{targetRegular, targetAdmin} {
			editURL := admin.AdminSite.Reverse("auth:user:edit", target.ID)
			form := permLiveAuthUserEditForm(target)
			form.Set("Password", "Unauthorized9!")
			form.Set("PasswordConfirm", "Unauthorized9!")
			permLiveAuthAssertDenied(t, client.post(editURL, form), "viewerStaff POST password change on "+target.Username)

			reloaded := permLiveAuthReloadUser(t, target.ID)
			if err := auth.CheckPassword(reloaded, permLiveAuthPassword); err != nil {
				t.Errorf("target %s original password broken after denied edit: %v", target.Username, err)
			}
			if err := auth.CheckPassword(reloaded, "Unauthorized9!"); err == nil {
				t.Errorf("viewerStaff changed password of %s despite lacking admin:edit!", target.Username)
			}
		}
	})

	t.Run("NonAdminHelpdeskCannotResetAdministratorPasswordOrDeactivateAdmin", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(helpdeskStaff, permLiveAuthPassword)

		// Helpdesk (IsAdministrator=false) tries to reset targetAdmin's password and deactivate them!
		editAdminURL := admin.AdminSite.Reverse("auth:user:edit", targetAdmin.ID)
		form := permLiveAuthUserEditForm(targetAdmin)
		form.Set("Password", "TakeoverAdmin9!")
		form.Set("PasswordConfirm", "TakeoverAdmin9!")
		form.Del("IsActive") // Attempt to deactivate the administrator!
		_ = client.post(editAdminURL, form)

		reloadedAdmin := permLiveAuthReloadUser(t, targetAdmin.ID)
		if err := auth.CheckPassword(reloadedAdmin, "TakeoverAdmin9!"); err == nil {
			t.Errorf("SECURITY BUG (CRITICAL): non-administrator staff (%s) reset administrator (%s) password via %s",
				helpdeskStaff.Username, targetAdmin.Username, editAdminURL)
		}
		if !reloadedAdmin.IsActive {
			t.Errorf("SECURITY BUG (CRITICAL): non-administrator staff (%s) deactivated administrator (%s) via %s",
				helpdeskStaff.Username, targetAdmin.Username, editAdminURL)
		}
	})

	t.Run("AuthorizedPasswordChangeRequiresMatchingConfirmationAndUpdatesLogin", func(t *testing.T) {
		suClient := permLiveAuthNewClient(t)
		suClient.mustLoginAdmin(superuser, permLiveAuthPassword)

		editRegURL := admin.AdminSite.Reverse("auth:user:edit", targetRegular.ID)

		// 1. Missing PasswordConfirm must fail validation (200 re-render) and keep old password.
		formMissingConfirm := permLiveAuthUserEditForm(targetRegular)
		formMissingConfirm.Set("Password", "NewValidPass2!")
		respMissing := suClient.post(editRegURL, formMissingConfirm)
		if respMissing.Code != http.StatusOK {
			t.Errorf("password change without confirmation: expected 200 form error, got %d Location=%q",
				respMissing.Code, respMissing.Location)
		}
		if err := auth.CheckPassword(permLiveAuthReloadUser(t, targetRegular.ID), permLiveAuthPassword); err != nil {
			t.Errorf("original password changed despite missing confirmation: %v", err)
		}

		// 2. Mismatched PasswordConfirm must fail validation and keep old password.
		formMismatch := permLiveAuthUserEditForm(targetRegular)
		formMismatch.Set("Password", "NewValidPass2!")
		formMismatch.Set("PasswordConfirm", "DifferentPass2!")
		respMismatch := suClient.post(editRegURL, formMismatch)
		if respMismatch.Code != http.StatusOK {
			t.Errorf("password change with mismatch: expected 200 form error, got %d Location=%q",
				respMismatch.Code, respMismatch.Location)
		}
		if err := auth.CheckPassword(permLiveAuthReloadUser(t, targetRegular.ID), permLiveAuthPassword); err != nil {
			t.Errorf("original password changed despite mismatched confirmation: %v", err)
		}

		// 3. Matching valid Password + PasswordConfirm succeeds; old password rejected, new password works for live login!
		formValid := permLiveAuthUserEditForm(targetRegular)
		formValid.Set("Password", "NewValidPass2!")
		formValid.Set("PasswordConfirm", "NewValidPass2!")
		respOK := suClient.post(editRegURL, formValid)
		permLiveAuthAssertRedirectNotAuth(t, respOK, "superuser valid password change")

		reloaded := permLiveAuthReloadUser(t, targetRegular.ID)
		if err := auth.CheckPassword(reloaded, "NewValidPass2!"); err != nil {
			t.Fatalf("new password failed CheckPassword: %v", err)
		}

		// Old password must fail live login; new password must succeed live login.
		regClient := permLiveAuthNewClient(t)
		if rOld := regClient.loginAdmin(reloaded, permLiveAuthPassword); rOld.Code != http.StatusOK {
			t.Errorf("old password unexpectedly succeeded live login: status=%d Location=%q", rOld.Code, rOld.Location)
		}
		if rNew := regClient.loginAdmin(reloaded, "NewValidPass2!"); rNew.Code != http.StatusSeeOther && rNew.Code != http.StatusFound {
			t.Errorf("new password failed live login: status=%d body=%q", rNew.Code, permLiveAuthSnippet(rNew.Body))
		}
	})
}

// ---------------------------------------------------------------------------
// 8. Deleting Own Account & Deleting Another Administrator Protection Tests
// ---------------------------------------------------------------------------

func TestPermLiveAuth_DeleteOwnAccountAndDeleteAdministratorProtection(t *testing.T) {
	noDelStaff := permLiveAuthCreateUser(t, "ndstf", permLiveAuthPassword, true, false)
	modDeleter := permLiveAuthCreateUser(t, "mddel", permLiveAuthPassword, true, false)
	adminOne := permLiveAuthCreateUser(t, "admone", permLiveAuthPassword, true, true)
	adminTwo := permLiveAuthCreateUser(t, "admtwo", permLiveAuthPassword, true, true)

	tester := permLiveAuthNewFuncTester(true, func(_ *http.Request, u *auth.User, obj any, perm string) bool {
		switch u.ID {
		case noDelStaff.ID:
			// Has view + edit, NO delete.
			if perm == "admin:access_admin" || perm == "admin:view_app:auth" {
				return true
			}
			_, isUser := obj.(*auth.User)
			return isUser && (perm == "admin:view_list" || perm == "admin:edit")
		case modDeleter.ID:
			// Non-administrator user moderator with admin:delete + admin:bulk_actions on auth.User.
			if perm == "admin:access_admin" || perm == "admin:view_app:auth" || perm == "admin:bulk_actions" {
				return true
			}
			_, isUser := obj.(*auth.User)
			return isUser && (perm == "admin:view_list" || perm == "admin:delete")
		default:
			return false
		}
	})
	permLiveAuthSetup(t, tester)

	bulkDelURL := admin.AdminSite.Reverse("auth:user:bulk_delete")

	t.Run("WithoutDeletePermissionCannotDeleteSelfOrAdministrator", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(noDelStaff, permLiveAuthPassword)

		// Delete own account -> denied
		delSelfURL := admin.AdminSite.Reverse("auth:user:delete", noDelStaff.ID)
		permLiveAuthAssertDenied(t, client.get(delSelfURL), "noDelStaff GET delete self")
		permLiveAuthAssertDenied(t, client.post(delSelfURL, url.Values{}), "noDelStaff POST delete self")

		// Delete administrator -> denied (both single and bulk)
		delAdminURL := admin.AdminSite.Reverse("auth:user:delete", adminTwo.ID)
		permLiveAuthAssertDenied(t, client.get(delAdminURL), "noDelStaff GET delete adminTwo")
		permLiveAuthAssertDenied(t, client.post(delAdminURL, url.Values{}), "noDelStaff POST delete adminTwo")
		permLiveAuthAssertDenied(t, client.post(fmt.Sprintf("%s?pk_list=%d", bulkDelURL, adminTwo.ID), url.Values{}),
			"noDelStaff POST bulk_delete adminTwo")

		if cnt, _ := queries.GetQuerySet(&auth.User{}).Filter("ID__in", noDelStaff.ID, adminTwo.ID).Count(); cnt != 2 {
			t.Fatalf("noDelStaff deleted self or adminTwo despite lacking admin:delete!")
		}
	})

	t.Run("NonAdminModeratorCannotDeleteAdministrator", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(modDeleter, permLiveAuthPassword)

		delAdminURL := admin.AdminSite.Reverse("auth:user:delete", adminTwo.ID)
		_ = client.post(delAdminURL, url.Values{})

		if cnt, _ := queries.GetQuerySet(&auth.User{}).Filter("ID", adminTwo.ID).Count(); cnt == 0 {
			t.Errorf("SECURITY BUG: non-administrator staff (%s) with admin:delete deleted an administrator account (%s) via %s",
				modDeleter.Username, adminTwo.Username, delAdminURL)
		}
	})

	t.Run("AdminCannotSelfDeleteOwnActiveAccount", func(t *testing.T) {
		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(adminOne, permLiveAuthPassword)

		delSelfURL := admin.AdminSite.Reverse("auth:user:delete", adminOne.ID)
		_ = client.post(delSelfURL, url.Values{})

		if cnt, _ := queries.GetQuerySet(&auth.User{}).Filter("ID", adminOne.ID).Count(); cnt == 0 {
			t.Errorf("SECURITY BUG: active administrator (%s) was able to delete their own currently logged-in account via %s",
				adminOne.Username, delSelfURL)
		}
	})
}

// ---------------------------------------------------------------------------
// 9. Live auth + Multi-App Propagation (CRUD, Bulk Actions, Search, Choosers)
// ---------------------------------------------------------------------------

func TestPermLiveAuth_LivePropagationAcrossAdminAppsSearchAndChoosers(t *testing.T) {
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&customers.Customer{}).Filter("Email__icontains", "la_multi_").Delete()
		_, _ = queries.GetQuerySet(&documents.Document{}).Filter("Title__startswith", "LiveAuthDoc").Delete()
	})

	// Seed a document and customers for multi-app tests.
	seedDoc := &documents.Document{Title: "LiveAuthDoc Secret Spec", Path: "documents/la-secret.pdf"}
	if _, err := queries.GetQuerySet(&documents.Document{}).ExplicitSave().Create(seedDoc); err != nil {
		t.Fatalf("seed doc: %v", err)
	}
	seedCust1 := &customers.Customer{
		Email:     drivers.MustParseEmail("la_multi_c1@example.com"),
		FirstName: "MultiOne",
		LastName:  "Customer",
	}
	seedCust2 := &customers.Customer{
		Email:     drivers.MustParseEmail("la_multi_c2@example.com"),
		FirstName: "MultiTwo",
		LastName:  "Customer",
	}
	for _, c := range []*customers.Customer{seedCust1, seedCust2} {
		if _, err := queries.GetQuerySet(&customers.Customer{}).ExplicitSave().Create(c); err != nil {
			t.Fatalf("seed customer %s: %v", c.Email.Address, err)
		}
	}

	// Seed a page so pages chooser has a real record.
	seedPage := &TestArticlePage{
		Page: &pages.PageNode{
			Title:   "LiveAuth Confidential Page",
			Slug:    "liveauth-confidential-page",
			UrlPath: "/liveauth-confidential-page",
		},
		Summary: "LiveAuth summary",
	}
	seedPage.Page.PageObject = seedPage
	if err := pages.NewPageQuerySet().AddRoot(seedPage.Reference()); err != nil {
		t.Fatalf("seed page: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pages.NewPageQuerySet().Delete(seedPage.Reference())
	})

	homeURL := admin.AdminSite.Reverse("home")
	shopIndexURL := admin.AdminSite.Reverse("shop")
	custListURL := admin.AdminSite.Reverse("shop:customers")
	custAddURL := admin.AdminSite.Reverse("shop:customers:add")
	custBulkDelURL := admin.AdminSite.Reverse("shop:customers:bulk_delete")
	docListURL := admin.AdminSite.Reverse("documents:document")
	docDelURL := admin.AdminSite.Reverse("documents:document:delete", seedDoc.ID)
	imgListURL := admin.AdminSite.Reverse("images:image")
	userListURL := admin.AdminSite.Reverse("auth:user")
	auditURL := admin.AdminSite.Reverse("auditlogs")
	userChooserURL := admin.AdminSite.Reverse("auth:user:chooser:list")
	pagesChooserURL := admin.AdminSite.Reverse("pages:api:choosers:all:chooser:list")
	searchURL := admin.AdminSite.Reverse("search")

	t.Run("RealPermissionsBackend_DirectAndGroupPermissionsPropagateLiveAndReflectDBChanges", func(t *testing.T) {
		permLiveAuthSetup(t, users.NewPermissionsBackend())

		staff := permLiveAuthCreateUser(t, "grpstf", permLiveAuthPassword, true, false)
		grp := permLiveAuthCreateGroup(t, "LiveAuthShopReaders", "admin:access_admin", "admin:view_app:shop")
		if _, err := staff.Groups.Objects().WithContext(t.Context()).AddTarget(grp); err != nil {
			t.Fatalf("assign group: %v", err)
		}

		client := permLiveAuthNewClient(t)
		client.mustLoginAdmin(staff, permLiveAuthPassword)

		// 1. Group permissions immediately grant Home + Shop index, while view_list is still denied.
		permLiveAuthAssertOK(t, client.get(homeURL), "group staff GET home")
		permLiveAuthAssertOK(t, client.get(shopIndexURL), "group staff GET shop index")
		permLiveAuthAssertDenied(t, client.get(custListURL), "group staff GET shop:customers before grant")
		permLiveAuthAssertDenied(t, client.get(userChooserURL), "group staff GET user chooser before grant")

		// 2. Grant direct UserPermission admin:view_list mid-session -> immediately allowed on SAME cookie!
		pViewList := permLiveAuthEnsurePerm(t, "admin:view_list")
		if _, err := staff.Permissions.Objects().WithContext(t.Context()).AddTarget(pViewList); err != nil {
			t.Fatalf("grant direct admin:view_list: %v", err)
		}
		permLiveAuthAssertOK(t, client.get(custListURL), "staff GET shop:customers after live direct grant")

		// User chooser returns JSON containing other users while excluding staff itself!
		respChooser := client.get(userChooserURL)
		permLiveAuthAssertOK(t, respChooser, "staff GET auth:user chooser after live grant")
		var chooserPayload struct {
			HTML string `json:"html"`
		}
		if err := json.Unmarshal([]byte(respChooser.Body), &chooserPayload); err != nil {
			t.Fatalf("unmarshal user chooser JSON: %v (body=%q)", err, permLiveAuthSnippet(respChooser.Body))
		}
		if strings.Contains(chooserPayload.HTML, staff.Email.Address) {
			t.Errorf("auth:user chooser included the current logged-in user %q (expected self excluded)", staff.Email.Address)
		}

		// 3. Revoke direct admin:view_list mid-session -> immediately denied on SAME cookie!
		if _, err := queries.GetQuerySet(&users.UserPermission{}).
			Filter("UserID", staff.ID).
			Filter("PermissionID", pViewList.ID).
			Delete(); err != nil {
			t.Fatalf("revoke direct admin:view_list: %v", err)
		}
		permLiveAuthAssertDenied(t, client.get(custListURL), "staff GET shop:customers after live direct revoke")
		permLiveAuthAssertDenied(t, client.get(userChooserURL), "staff GET user chooser after live direct revoke")

		// 4. Remove staff from group mid-session -> immediately denied even Admin Home on SAME cookie!
		if _, err := queries.GetQuerySet(&users.UserGroup{}).
			Filter("UserID", staff.ID).
			Filter("GroupID", grp.ID).
			Delete(); err != nil {
			t.Fatalf("remove user from group: %v", err)
		}
		permLiveAuthAssertDenied(t, client.get(homeURL), "staff GET home after live group removal")
		permLiveAuthAssertDenied(t, client.get(shopIndexURL), "staff GET shop index after live group removal")
	})

	t.Run("MultiAppScopedPropagation_CRUD_BulkActions_Choosers_And_Search", func(t *testing.T) {
		shopMgr := permLiveAuthCreateUser(t, "shpmgr", permLiveAuthPassword, true, false)
		docMgr := permLiveAuthCreateUser(t, "docmgr", permLiveAuthPassword, true, false)
		bareAccess := permLiveAuthCreateUser(t, "bareas", permLiveAuthPassword, true, false)
		authChooserOnly := permLiveAuthCreateUser(t, "authch", permLiveAuthPassword, true, false)
		secretUser := permLiveAuthCreateUser(t, "secusr", permLiveAuthPassword, true, false)

		bulkDoc1 := &documents.Document{Title: "LA Bulk Doc 1", Path: "documents/la-bulk-1.pdf"}
		bulkDoc2 := &documents.Document{Title: "LA Bulk Doc 2", Path: "documents/la-bulk-2.pdf"}
		for _, d := range []*documents.Document{bulkDoc1, bulkDoc2} {
			if _, err := queries.GetQuerySet(&documents.Document{}).ExplicitSave().Create(d); err != nil {
				t.Fatalf("seed bulk doc: %v", err)
			}
			dID := d.ID
			t.Cleanup(func() {
				_, _ = queries.GetQuerySet(&documents.Document{}).Filter("ID", dID).Delete()
			})
		}

		tester := permLiveAuthNewFuncTester(true, func(_ *http.Request, u *auth.User, obj any, perm string) bool {
			switch u.ID {
			case bareAccess.ID:
				return perm == "admin:access_admin"
			case authChooserOnly.ID:
				if perm == "admin:access_admin" || perm == "admin:view_app:auth" {
					return true
				}
				_, isUser := obj.(*auth.User)
				return isUser && perm == "admin:view_list"
			case shopMgr.ID:
				if perm == "admin:access_admin" || perm == "admin:view_app:shop" || perm == "admin:bulk_actions" {
					return true
				}
				if _, isCust := obj.(*customers.Customer); isCust {
					return perm == "admin:view_list" || perm == "admin:add" || perm == "admin:edit" || perm == "admin:delete"
				}
				return false
			case docMgr.ID:
				if perm == "admin:access_admin" || perm == "admin:view_app:documents" || perm == "admin:bulk_actions" {
					return true
				}
				if perm == "admin:delete" && obj == nil {
					// Needed by BulkActionDelete.PermissionsFn which calls HasPermission(r, "admin:delete")
					return true
				}
				if _, isDoc := obj.(*documents.Document); isDoc {
					return perm == "admin:view_list" || perm == "admin:add" || perm == "admin:edit" || perm == "admin:delete"
				}
				return false
			default:
				return false
			}
		})
		permLiveAuthSetup(t, tester)

		// A. shopMgr: full CRUD + bulk_delete confirm on shop:customers; denied on auth, documents, images, auditlogs, choosers!
		shopClient := permLiveAuthNewClient(t)
		shopClient.mustLoginAdmin(shopMgr, permLiveAuthPassword)

		permLiveAuthAssertOK(t, shopClient.get(homeURL), "shopMgr GET home")
		permLiveAuthAssertOK(t, shopClient.get(shopIndexURL), "shopMgr GET shop index")
		permLiveAuthAssertOK(t, shopClient.get(custListURL), "shopMgr GET shop:customers")

		// Create a customer via live POST
		respAdd := shopClient.post(custAddURL, url.Values{
			"Email":     {"la_multi_created@example.com"},
			"FirstName": {"Created"},
			"LastName":  {"ByShopMgr"},
		})
		permLiveAuthAssertRedirectNotAuth(t, respAdd, "shopMgr POST shop:customers:add")
		createdRow, err := queries.GetQuerySet(&customers.Customer{}).Filter("Email", "la_multi_created@example.com").Get()
		if err != nil {
			t.Fatalf("expected shopMgr-created customer in SQLite: %v", err)
		}

		// Bulk delete both createdRow and seedCust2 via shop:customers:bulk_delete
		custBulkConfirmURL := fmt.Sprintf("%s?pk_list=%s&pk_list=%s",
			custBulkDelURL, url.QueryEscape(createdRow.Object.ID.String()), url.QueryEscape(seedCust2.ID.String()))
		permLiveAuthAssertOK(t, shopClient.get(custBulkConfirmURL), "shopMgr GET shop:customers:bulk_delete confirm")
		respConfirm := shopClient.post(custBulkConfirmURL, url.Values{})
		permLiveAuthAssertRedirectNotAuth(t, respConfirm, "shopMgr POST shop:customers:bulk_delete confirm")

		if cnt, _ := queries.GetQuerySet(&customers.Customer{}).Filter("ID__in", createdRow.Object.ID, seedCust2.ID).Count(); cnt != 0 {
			t.Fatalf("expected bulk-deleted customers to be removed from SQLite, remaining=%d", cnt)
		}

		// shopMgr MUST be denied across auth, documents, images, auditlogs, and choosers!
		permLiveAuthAssertDenied(t, shopClient.get(userListURL), "shopMgr GET auth:user")
		permLiveAuthAssertDenied(t, shopClient.get(docListURL), "shopMgr GET documents:document")
		permLiveAuthAssertDenied(t, shopClient.post(docDelURL, url.Values{}), "shopMgr POST documents:document:delete")
		permLiveAuthAssertDenied(t, shopClient.get(imgListURL), "shopMgr GET images:image")
		permLiveAuthAssertDenied(t, shopClient.get(auditURL), "shopMgr GET auditlogs")
		permLiveAuthAssertDenied(t, shopClient.get(userChooserURL), "shopMgr GET auth:user chooser")
		permLiveAuthAssertDenied(t, shopClient.get(pagesChooserURL), "shopMgr GET pages chooser")

		if cnt, _ := queries.GetQuerySet(&documents.Document{}).Filter("ID", seedDoc.ID).Count(); cnt != 1 {
			t.Fatalf("shopMgr deleted seedDoc despite lacking documents permission!")
		}

		// A2. docMgr: full list-view BulkActionDelete workflow on documents:document (POST list_action=delete -> 303 -> confirm POST),
		// while strictly denied on shop, auth, images, auditlogs, and choosers!
		docClient := permLiveAuthNewClient(t)
		docClient.mustLoginAdmin(docMgr, permLiveAuthPassword)
		docBulkDelURL := admin.AdminSite.Reverse("documents:document:bulk_delete")

		permLiveAuthAssertOK(t, docClient.get(docListURL), "docMgr GET documents:document")
		respDocBulkAct := docClient.post(docListURL, url.Values{
			"list_action":      {"delete"},
			"list__row_select": {strconv.FormatUint(uint64(bulkDoc1.ID), 10), strconv.FormatUint(uint64(bulkDoc2.ID), 10)},
		})
		if respDocBulkAct.Code != http.StatusSeeOther || !strings.HasPrefix(respDocBulkAct.Location, docBulkDelURL) {
			t.Fatalf("docMgr list bulk delete action: expected 303->%q, got %d->%q",
				docBulkDelURL, respDocBulkAct.Code, respDocBulkAct.Location)
		}
		permLiveAuthAssertOK(t, docClient.get(respDocBulkAct.Location), "docMgr GET documents bulk_delete confirm")
		respDocBulkConfirm := docClient.post(respDocBulkAct.Location, url.Values{})
		permLiveAuthAssertRedirectNotAuth(t, respDocBulkConfirm, "docMgr POST documents bulk_delete confirm")

		if cnt, _ := queries.GetQuerySet(&documents.Document{}).Filter("ID__in", bulkDoc1.ID, bulkDoc2.ID).Count(); cnt != 0 {
			t.Fatalf("expected docMgr bulk-deleted documents to be removed from SQLite, remaining=%d", cnt)
		}
		permLiveAuthAssertDenied(t, docClient.get(custListURL), "docMgr GET shop:customers")
		permLiveAuthAssertDenied(t, docClient.get(userListURL), "docMgr GET auth:user")
		permLiveAuthAssertDenied(t, docClient.get(imgListURL), "docMgr GET images:image")
		permLiveAuthAssertDenied(t, docClient.get(auditURL), "docMgr GET auditlogs")
		permLiveAuthAssertDenied(t, docClient.get(userChooserURL), "docMgr GET auth:user chooser")

		// B. authChooserOnly: allowed on auth:user chooser, denied on pages chooser & shop:customers!
		authChClient := permLiveAuthNewClient(t)
		authChClient.mustLoginAdmin(authChooserOnly, permLiveAuthPassword)
		permLiveAuthAssertOK(t, authChClient.get(userChooserURL), "authChooserOnly GET auth:user chooser")
		permLiveAuthAssertDenied(t, authChClient.get(pagesChooserURL), "authChooserOnly GET pages chooser")
		permLiveAuthAssertDenied(t, authChClient.get(custListURL), "authChooserOnly GET shop:customers")

		// C. bareAccess: ONLY admin:access_admin. Global search MUST NOT leak auth.User records!
		bareClient := permLiveAuthNewClient(t)
		bareClient.mustLoginAdmin(bareAccess, permLiveAuthPassword)

		permLiveAuthAssertDenied(t, bareClient.get(userChooserURL), "bareAccess GET auth:user chooser")
		permLiveAuthAssertDenied(t, bareClient.get(pagesChooserURL), "bareAccess GET pages chooser")

		userCT := contenttypes.NewContentType(&auth.User{}).ShortTypeName()
		respSearchDirect := bareClient.get(fmt.Sprintf("%s?content_type=%s&global-search=%s",
			searchURL, url.QueryEscape(userCT), url.QueryEscape(secretUser.Email.Address)))
		if respSearchDirect.Code == http.StatusOK && strings.Contains(respSearchDirect.Body, secretUser.Email.Address) {
			t.Errorf("SECURITY BUG: /admin/search/?content_type=%s leaked auth.User email %q to bareAccess user lacking admin:view_list on auth.User",
				userCT, secretUser.Email.Address)
		}

		// Also verify search for read-only auth viewer does NOT render edit links to auth:user:edit!
		respSearchViewer := authChClient.get(fmt.Sprintf("%s?content_type=%s&global-search=%s",
			searchURL, url.QueryEscape(userCT), url.QueryEscape(secretUser.Email.Address)))
		if respSearchViewer.Code == http.StatusOK {
			doc := permLiveAuthParseHTML(t, respSearchViewer)
			secretEditPrefix := admin.AdminSite.Reverse("auth:user:edit", secretUser.ID)
			doc.Find("a[href]").Each(func(_ int, s *goquery.Selection) {
				if href, ok := s.Attr("href"); ok && strings.HasPrefix(href, secretEditPrefix) {
					t.Errorf("search view rendered edit link %q for read-only viewer lacking admin:edit", href)
				}
			})
		}
	})
}
