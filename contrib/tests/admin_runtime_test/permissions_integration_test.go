//go:build test

package admin_runtime_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/auth"
	"github.com/Nigel2392/go-django/contrib/auth/users"
	"github.com/Nigel2392/go-django/contrib/documents"
	"github.com/Nigel2392/go-django/contrib/editor"
	"github.com/Nigel2392/go-django/contrib/images"
	"github.com/Nigel2392/go-django/contrib/pages"
	"github.com/Nigel2392/go-django/contrib/revisions"
	"github.com/Nigel2392/go-django/contrib/shop/models/categories"
	"github.com/Nigel2392/go-django/contrib/shop/models/coupons"
	"github.com/Nigel2392/go-django/contrib/shop/models/customers"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/contrib/translations"
	"github.com/Nigel2392/go-django/contrib/treenode"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/Nigel2392/mux/v2/middleware/sessions"
	"github.com/PuerkitoBio/goquery"
	"github.com/biter777/countries"
)

// ---------------------------------------------------------------------------
// Integration permission test harness (all helpers prefixed with permInt)
// ---------------------------------------------------------------------------

type permIntReqUserKey struct{}

var (
	permIntMiddlewareOnce sync.Once
	permIntActive         atomic.Bool
	permIntSessionMode    atomic.Bool
	permIntUserSeq        atomic.Int64
)

// permIntInstallMiddleware attaches a one-time middleware onto runtimeApp.Mux
// that only activates during TestPermIntegration_* tests and stays a pure
// passthrough for the rest of the admin_runtime_test package.
func permIntInstallMiddleware() {
	permIntMiddlewareOnce.Do(func() {
		runtimeApp.Mux.Handle(mux.POST, "/_perm_int/session-login", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			idStr := r.URL.Query().Get("user_id")
			uid, err := strconv.ParseUint(idStr, 10, 64)
			if err != nil {
				http.Error(w, "invalid user_id", http.StatusBadRequest)
				return
			}
			sess := sessions.Retrieve(r)
			if sess == nil {
				http.Error(w, "missing session", http.StatusInternalServerError)
				return
			}
			_ = sess.RenewToken()
			sess.Set(auth.SESSION_COOKIE_NAME, uid)
			w.WriteHeader(http.StatusOK)
		}))
		runtimeApp.Mux.Handle(mux.POST, "/_perm_int/session-logout", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sess := sessions.Retrieve(r)
			if sess != nil {
				sess.Delete(auth.SESSION_COOKIE_NAME)
				_ = sess.Destroy()
			}
			w.WriteHeader(http.StatusOK)
		}))

		runtimeApp.Mux.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !permIntActive.Load() {
					next.ServeHTTP(w, r)
					return
				}

				if permIntSessionMode.Load() {
					user := permIntLoadSessionUser(r)
					r = r.WithContext(authentication.ContextWithUser(r.Context(), user))
					next.ServeHTTP(w, r)
					return
				}

				u, _ := r.Context().Value(permIntReqUserKey{}).(authentication.User)
				r = r.WithContext(authentication.ContextWithUser(r.Context(), func() authentication.User {
					return u
				}))
				next.ServeHTTP(w, r)
			})
		})
	})
}

func permIntLoadSessionUser(r *http.Request) authentication.User {
	sess := sessions.Retrieve(r)
	if sess == nil {
		return auth.UnAuthenticatedUser()
	}
	raw := sess.Get(auth.SESSION_COOKIE_NAME)
	if raw == nil {
		return auth.UnAuthenticatedUser()
	}
	uid, ok := raw.(uint64)
	if !ok {
		return auth.UnAuthenticatedUser()
	}
	row, err := auth.GetUserQuerySet().
		WithContext(r.Context()).
		Select("*").
		Preload(
			queries.NoJoins("Permissions"),
			queries.NoJoins("Groups.Permissions"),
		).
		Filter("ID", uid).
		Get()
	if err != nil {
		return auth.UnAuthenticatedUser()
	}
	u := row.Object
	u.IsLoggedIn = true
	return u
}

type permIntRoleUser struct {
	ID              uint64 `attrs:"primary;readonly"`
	Username        string
	Role            string
	LoggedIn        bool
	IsAdministrator bool
	Active          bool
}

func (u *permIntRoleUser) String() string { return u.Username }
func (u *permIntRoleUser) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*permIntRoleUser](ctx, u)
}
func (u *permIntRoleUser) IsAuthenticated() bool { return u.LoggedIn && u.Active }
func (u *permIntRoleUser) IsAdmin() bool         { return u.IsAdministrator && u.Active }

type permIntRoleSet struct {
	Anonymous       authentication.User
	Regular         *permIntRoleUser
	InactiveAdmin   *permIntRoleUser
	BareAdminAccess *permIntRoleUser
	Viewer          *permIntRoleUser
	Editor          *permIntRoleUser
	Deleter         *permIntRoleUser
	ShopOnlyAdmin   *permIntRoleUser
	AuthOnlyAdmin   *permIntRoleUser
	Superuser       *permIntRoleUser
}

func permIntNewRoles() *permIntRoleSet {
	return &permIntRoleSet{
		Anonymous: nil,
		Regular: &permIntRoleUser{
			ID: 1001, Username: "perm_regular", Role: "regular",
			LoggedIn: true, Active: true, IsAdministrator: false,
		},
		InactiveAdmin: &permIntRoleUser{
			ID: 1002, Username: "perm_inactive_admin", Role: "inactive_admin",
			LoggedIn: true, Active: false, IsAdministrator: true,
		},
		BareAdminAccess: &permIntRoleUser{
			ID: 1003, Username: "perm_bare_access", Role: "bare_access",
			LoggedIn: true, Active: true, IsAdministrator: false,
		},
		Viewer: &permIntRoleUser{
			ID: 1004, Username: "perm_viewer", Role: "viewer",
			LoggedIn: true, Active: true, IsAdministrator: false,
		},
		Editor: &permIntRoleUser{
			ID: 1005, Username: "perm_editor", Role: "editor",
			LoggedIn: true, Active: true, IsAdministrator: false,
		},
		Deleter: &permIntRoleUser{
			ID: 1006, Username: "perm_deleter", Role: "deleter",
			LoggedIn: true, Active: true, IsAdministrator: false,
		},
		ShopOnlyAdmin: &permIntRoleUser{
			ID: 1007, Username: "perm_shop_admin", Role: "shop_only",
			LoggedIn: true, Active: true, IsAdministrator: false,
		},
		AuthOnlyAdmin: &permIntRoleUser{
			ID: 1008, Username: "perm_auth_admin", Role: "auth_only",
			LoggedIn: true, Active: true, IsAdministrator: false,
		},
		Superuser: &permIntRoleUser{
			ID: 1009, Username: "perm_superuser", Role: "superuser",
			LoggedIn: true, Active: true, IsAdministrator: true,
		},
	}
}

// permIntPolicy describes global permissions and optional model-app scoping for a role.
type permIntPolicy struct {
	GlobalPerms map[string]bool
	// AllowedApps restricts object-scoped permissions (when obj != nil) to models
	// belonging to one of these app names. Empty means all apps are permitted.
	AllowedApps map[string]bool
	// ObjectPerms lists permission names allowed on objects in AllowedApps (or any app if empty).
	ObjectPerms map[string]bool
}

type permIntRolePermTester struct {
	Policies    map[string]*permIntPolicy
	ObjectCheck func(u authentication.User, obj any, perm string) (handled bool, allow bool)
}

func permIntModelAppName(obj any) string {
	switch obj.(type) {
	case *customers.Customer, *coupons.Coupon, *categories.Category, *products.Product, *orders.Order:
		return "shop"
	case *auth.User, *users.Group, *users.Permission:
		return "auth"
	case *documents.Document:
		return "documents"
	case *images.Image:
		return "images"
	case *pages.PageNode, *TestArticlePage:
		return "pages"
	case *pages.Site:
		return "settings"
	default:
		if obj == nil {
			return ""
		}
		if def := contenttypes.DefinitionForObject(obj); def != nil {
			return def.ContentType().AppLabel()
		}
		return ""
	}
}

func permIntNewStandardTester() *permIntRolePermTester {
	setOf := func(items ...string) map[string]bool {
		m := make(map[string]bool, len(items))
		for _, it := range items {
			m[it] = true
		}
		return m
	}

	return &permIntRolePermTester{
		Policies: map[string]*permIntPolicy{
			"regular": {},
			"bare_access": {
				GlobalPerms: setOf("admin:access_admin"),
			},
			"viewer": {
				GlobalPerms: setOf(
					"admin:access_admin",
					"admin:view_app:shop",
					"admin:view_app:auth",
					"admin:view_app:documents",
					"admin:view_app:images",
					"admin:view_app:settings",
					"pages:list",
					"auditlogs:list",
				),
				ObjectPerms: setOf(
					"admin:view_list",
					"pages:list",
					"products:list",
					"orders:list",
				),
			},
			"editor": {
				GlobalPerms: setOf(
					"admin:access_admin",
					"admin:view_app:shop",
					"admin:view_app:auth",
					"admin:view_app:documents",
					"admin:view_app:images",
					"admin:view_app:settings",
					"pages:list",
					"pages:add",
					"pages:edit",
					"auditlogs:list",
				),
				ObjectPerms: setOf(
					"admin:view_list",
					"admin:add",
					"admin:edit",
					"pages:list",
					"pages:add",
					"pages:edit",
					"products:list",
					"orders:list",
					"orders:add",
				),
			},
			"deleter": {
				GlobalPerms: setOf(
					"admin:access_admin",
					"admin:view_app:shop",
					"admin:view_app:auth",
					"admin:view_app:documents",
					"admin:view_app:images",
					"admin:view_app:settings",
					"admin:bulk_actions",
					"admin:delete",
					"pages:list",
					"pages:delete",
					"auditlogs:list",
				),
				ObjectPerms: setOf(
					"admin:view_list",
					"admin:delete",
					"pages:list",
					"pages:delete",
					"products:list",
					"orders:list",
				),
			},
			"shop_only": {
				GlobalPerms: setOf(
					"admin:access_admin",
					"admin:view_app:shop",
					"admin:bulk_actions",
				),
				AllowedApps: setOf("shop"),
				ObjectPerms: setOf(
					"admin:view_list",
					"admin:add",
					"admin:edit",
					"admin:delete",
					"admin:export",
					"products:list",
					"orders:list",
					"orders:add",
					"coupons:generate",
				),
			},
			"auth_only": {
				GlobalPerms: setOf(
					"admin:access_admin",
					"admin:view_app:auth",
					"admin:bulk_actions",
				),
				AllowedApps: setOf("auth"),
				ObjectPerms: setOf(
					"admin:view_list",
					"admin:add",
					"admin:edit",
					"admin:delete",
					"admin:export",
				),
			},
		},
	}
}

func (p *permIntRolePermTester) HasPermission(r *http.Request, perms ...string) bool {
	return p.HasObjectPermission(r, nil, perms...)
}

func (p *permIntRolePermTester) HasObjectPermission(r *http.Request, obj any, perms ...string) bool {
	if len(perms) == 0 {
		return true
	}
	u := authentication.Retrieve(r)
	if u == nil || !u.IsAuthenticated() {
		return false
	}
	if u.IsAdmin() {
		return true
	}

	roleUser, ok := u.(*permIntRoleUser)
	if !ok {
		return false
	}
	policy := p.Policies[roleUser.Role]

	for _, perm := range perms {
		if p.ObjectCheck != nil {
			if handled, allow := p.ObjectCheck(u, obj, perm); handled {
				if !allow {
					return false
				}
				continue
			}
		}
		if policy == nil {
			return false
		}
		if obj != nil {
			appName := permIntModelAppName(obj)
			if len(policy.AllowedApps) > 0 && !policy.AllowedApps[appName] {
				return false
			}
			if policy.ObjectPerms[perm] || policy.GlobalPerms[perm] {
				continue
			}
			return false
		}
		if !policy.GlobalPerms[perm] {
			return false
		}
	}
	return true
}

func permIntUseTester(t *testing.T, tester permissions.PermissionTester) {
	t.Helper()
	permIntInstallMiddleware()

	prevTester := permissions.Tester
	prevActive := permIntActive.Swap(true)
	prevSession := permIntSessionMode.Swap(false)
	prevAutoAuth := autoAuthUser.Swap(false)
	permissions.Tester = tester

	t.Cleanup(func() {
		permissions.Tester = prevTester
		permIntActive.Store(prevActive)
		permIntSessionMode.Store(prevSession)
		autoAuthUser.Store(prevAutoAuth)
	})
}

func permIntUseSessionMode(t *testing.T, tester permissions.PermissionTester) {
	t.Helper()
	permIntInstallMiddleware()

	prevTester := permissions.Tester
	prevActive := permIntActive.Swap(true)
	prevSession := permIntSessionMode.Swap(true)
	prevAutoAuth := autoAuthUser.Swap(false)
	permissions.Tester = tester

	t.Cleanup(func() {
		permissions.Tester = prevTester
		permIntActive.Store(prevActive)
		permIntSessionMode.Store(prevSession)
		autoAuthUser.Store(prevAutoAuth)
	})
}

func permIntDo(t *testing.T, u authentication.User, method, target string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if form != nil {
		req = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	req.Host = "127.0.0.1"
	req.RemoteAddr = "127.0.0.1:12345"
	if u != nil {
		req = req.WithContext(context.WithValue(req.Context(), permIntReqUserKey{}, u))
	}

	rr := httptest.NewRecorder()
	runtimeApp.Mux.ServeHTTP(rr, req)
	return rr
}

func permIntDoJSON(t *testing.T, u authentication.User, method, target, jsonBody string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(jsonBody))
	req.Header.Set("Content-Type", "application/json")
	req.Host = "127.0.0.1"
	req.RemoteAddr = "127.0.0.1:12345"
	if u != nil {
		req = req.WithContext(context.WithValue(req.Context(), permIntReqUserKey{}, u))
	}

	rr := httptest.NewRecorder()
	runtimeApp.Mux.ServeHTTP(rr, req)
	return rr
}

func permIntParseHTML(t *testing.T, rr *httptest.ResponseRecorder) *goquery.Document {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(rr.Body.String()))
	if err != nil {
		t.Fatalf("parse HTML failed: %v\nbody=%s", err, permIntSnippet(rr.Body.String()))
	}
	return doc
}

func permIntSnippet(s string) string {
	if len(s) > 400 {
		return s[:400] + "..."
	}
	return s
}

func permIntAssertUnauthDenied(t *testing.T, rr *httptest.ResponseRecorder, desc string) {
	t.Helper()
	loginURL := admin.AdminSite.Reverse("login")
	loc := rr.Header().Get("Location")
	isLoginRedirect := (rr.Code == http.StatusFound || rr.Code == http.StatusSeeOther) && strings.HasPrefix(loc, loginURL)
	isAuthError := rr.Code == http.StatusUnauthorized || rr.Code == http.StatusForbidden
	if !isLoginRedirect && !isAuthError {
		t.Errorf("%s: expected unauthenticated redirect to %q or 401/403, got status=%d Location=%q body=%q",
			desc, loginURL, rr.Code, loc, permIntSnippet(rr.Body.String()))
	}
}

func permIntAssertDenied(t *testing.T, rr *httptest.ResponseRecorder, desc string) {
	t.Helper()
	reloginURL := admin.AdminSite.Reverse("relogin")
	loginURL := admin.AdminSite.Reverse("login")
	loc := rr.Header().Get("Location")
	isReloginRedirect := (rr.Code == http.StatusSeeOther || rr.Code == http.StatusFound) &&
		(strings.HasPrefix(loc, reloginURL) || strings.HasPrefix(loc, loginURL))
	isForbidden := rr.Code == http.StatusForbidden || rr.Code == http.StatusUnauthorized
	if !isReloginRedirect && !isForbidden {
		t.Errorf("%s: expected permission denial (303->relogin or 403/401), got status=%d Location=%q body=%q",
			desc, rr.Code, loc, permIntSnippet(rr.Body.String()))
	}
}

func permIntAssertAllowed200(t *testing.T, rr *httptest.ResponseRecorder, desc string) {
	t.Helper()
	if rr.Code != http.StatusOK {
		t.Errorf("%s: expected 200 OK, got status=%d Location=%q body=%q",
			desc, rr.Code, rr.Header().Get("Location"), permIntSnippet(rr.Body.String()))
	}
}

func permIntAssertMutationSucceeded(t *testing.T, rr *httptest.ResponseRecorder, desc string) {
	t.Helper()
	reloginURL := admin.AdminSite.Reverse("relogin")
	loginURL := admin.AdminSite.Reverse("login")
	loc := rr.Header().Get("Location")
	if (rr.Code != http.StatusSeeOther && rr.Code != http.StatusFound) ||
		strings.HasPrefix(loc, reloginURL) || strings.HasPrefix(loc, loginURL) {
		t.Errorf("%s: expected successful mutation redirect (not login/relogin), got status=%d Location=%q body=%q",
			desc, rr.Code, loc, permIntSnippet(rr.Body.String()))
	}
}

func permIntCreateDBUser(t *testing.T, prefix string, isActive, isAdmin bool) *auth.User {
	t.Helper()
	n := permIntUserSeq.Add(1)
	u := &auth.User{
		Email:           drivers.MustParseEmail(fmt.Sprintf("%s_%d@example.com", prefix, n)),
		Username:        fmt.Sprintf("%s_%d", prefix, n),
		FirstName:       "Test",
		LastName:        prefix,
		Password:        auth.NewPassword("StrongPass123!"),
		IsAdministrator: isAdmin,
		IsActive:        isActive,
		IsLoggedIn:      true,
	}
	if _, err := queries.GetQuerySet(&auth.User{}).ExplicitSave().Create(u); err != nil {
		t.Fatalf("create DB user %s: %v", u.Username, err)
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&users.UserGroup{}).Filter("UserID", u.ID).Delete()
		_, _ = queries.GetQuerySet(&users.UserPermission{}).Filter("UserID", u.ID).Delete()
		_, _ = queries.GetQuerySet(&auth.User{}).Filter("ID", u.ID).Delete()
	})
	return u
}

func permIntEnsureDBPerm(t *testing.T, name string) *users.Permission {
	t.Helper()
	row, err := queries.GetQuerySet(&users.Permission{}).Filter("Name", name).First()
	if err == nil {
		return row.Object
	}
	p := models.Setup(t.Context(), &users.Permission{Name: name, Description: "permInt " + name})
	if _, err := queries.GetQuerySet(&users.Permission{}).ExplicitSave().Create(p); err != nil {
		t.Fatalf("create DB permission %q: %v", name, err)
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&users.GroupPermission{}).Filter("PermissionID", p.ID).Delete()
		_, _ = queries.GetQuerySet(&users.UserPermission{}).Filter("PermissionID", p.ID).Delete()
		_, _ = queries.GetQuerySet(&users.Permission{}).Filter("ID", p.ID).Delete()
	})
	return p
}

type permIntHandlerTransport struct {
	handler http.Handler
}

func (tr permIntHandlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	cloned := req.Clone(req.Context())
	if cloned.Host == "" {
		cloned.Host = "127.0.0.1"
	}
	if cloned.RemoteAddr == "" {
		cloned.RemoteAddr = "127.0.0.1:12345"
	}
	tr.handler.ServeHTTP(rec, cloned)
	return rec.Result(), nil
}

// ---------------------------------------------------------------------------
// 1. Full role matrix across mounted AdminSite apps and Home page leakage
// ---------------------------------------------------------------------------

func TestPermIntegration_FullRoleMatrixAcrossApps(t *testing.T) {
	tester := permIntNewStandardTester()
	permIntUseTester(t, tester)
	roles := permIntNewRoles()

	// Seed a page so we can detect unauthorized data leaks on Admin Home.
	rootPage := &TestArticlePage{
		Page: &pages.PageNode{
			Title:   "PermInt Confidential Root Page",
			Slug:    "perm-int-confidential-root",
			UrlPath: "/perm-int-confidential-root",
		},
		Summary: "Secret root page summary",
	}
	rootPage.Page.PageObject = rootPage
	if err := pages.NewPageQuerySet().AddRoot(rootPage.Reference()); err != nil {
		t.Fatalf("seed root page: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pages.NewPageQuerySet().Delete(rootPage.Reference())
	})

	homeURL := admin.AdminSite.Reverse("home")
	shopIndexURL := admin.AdminSite.Reverse("shop")
	custListURL := admin.AdminSite.Reverse("shop:customers")
	couponListURL := admin.AdminSite.Reverse("shop:coupons")
	catListURL, ok, err := admin.AdminSite.ModelURL(&categories.Category{}, admin.URL_INDEX)
	if err != nil || !ok {
		t.Fatalf("ModelURL(Category, URL_INDEX): ok=%v err=%v", ok, err)
	}
	prodListURL := admin.AdminSite.Reverse("shop:products")
	orderListURL := admin.AdminSite.Reverse("shop:orders")
	userListURL := admin.AdminSite.Reverse("auth:user")
	groupListURL := admin.AdminSite.Reverse("auth:groups")
	permListURL := admin.AdminSite.Reverse("auth:permissions")
	docListURL := admin.AdminSite.Reverse("documents:document")
	imgListURL := admin.AdminSite.Reverse("images:image")
	siteListURL := admin.AdminSite.Reverse("settings:site")
	auditListURL := admin.AdminSite.Reverse("auditlogs")
	pagesListURL := admin.AdminSite.Reverse("pages")

	allEndpoints := []struct {
		name string
		url  string
	}{
		{"home", homeURL},
		{"shop:index", shopIndexURL},
		{"shop:customers", custListURL},
		{"shop:coupons", couponListURL},
		{"shop:category", catListURL},
		{"shop:products", prodListURL},
		{"shop:orders", orderListURL},
		{"auth:user", userListURL},
		{"auth:groups", groupListURL},
		{"auth:permissions", permListURL},
		{"documents:document", docListURL},
		{"images:image", imgListURL},
		{"settings:site", siteListURL},
		{"auditlogs", auditListURL},
		{"pages", pagesListURL},
	}

	t.Run("AnonymousBlockedEverywhere", func(t *testing.T) {
		for _, ep := range allEndpoints {
			rr := permIntDo(t, roles.Anonymous, http.MethodGet, ep.url, nil)
			permIntAssertUnauthDenied(t, rr, "anonymous GET "+ep.name)
		}
	})

	t.Run("RegularNonAdminBlockedEverywhere", func(t *testing.T) {
		for _, ep := range allEndpoints {
			rr := permIntDo(t, roles.Regular, http.MethodGet, ep.url, nil)
			permIntAssertDenied(t, rr, "regular GET "+ep.name)
		}
	})

	t.Run("InactiveAdminBlockedEverywhere", func(t *testing.T) {
		for _, ep := range allEndpoints {
			rr := permIntDo(t, roles.InactiveAdmin, http.MethodGet, ep.url, nil)
			permIntAssertUnauthDenied(t, rr, "inactiveAdmin GET "+ep.name)
		}
	})

	t.Run("BareAdminAccessOnlyHomeAllowed", func(t *testing.T) {
		rrHome := permIntDo(t, roles.BareAdminAccess, http.MethodGet, homeURL, nil)
		permIntAssertAllowed200(t, rrHome, "bareAdminAccess GET home")

		// Sidebar should hide every app/model the user cannot view.
		homeDoc := permIntParseHTML(t, rrHome)
		sidebar := homeDoc.Find("#sidebar")
		for _, forbiddenHref := range []string{
			custListURL, couponListURL, catListURL, userListURL, groupListURL,
			docListURL, imgListURL, auditListURL, pagesListURL,
		} {
			if sidebar.Find(fmt.Sprintf(`a[href="%s"]`, forbiddenHref)).Length() != 0 {
				t.Errorf("bareAdminAccess sidebar leaked restricted link %q", forbiddenHref)
			}
		}

		// Every app index and model list endpoint must be denied.
		for _, ep := range allEndpoints[1:] {
			rr := permIntDo(t, roles.BareAdminAccess, http.MethodGet, ep.url, nil)
			permIntAssertDenied(t, rr, "bareAdminAccess GET "+ep.name)
		}
	})

	t.Run("HomePageDoesNotLeakPagesComponentOrDisplayPanelsWithoutPermissions", func(t *testing.T) {
		rrHome := permIntDo(t, roles.BareAdminAccess, http.MethodGet, homeURL, nil)
		permIntAssertAllowed200(t, rrHome, "bareAdminAccess GET home")
		body := rrHome.Body.String()
		doc := permIntParseHTML(t, rrHome)

		// User has ZERO pages:list permission; Admin Home must NOT render PagesAdminHomeComponent
		// leaking recent page titles or display panels linking to restricted models.
		if strings.Contains(body, "PermInt Confidential Root Page") {
			t.Errorf("SECURITY BUG: Admin Home leaked page title %q via PagesAdminHomeComponent to user lacking pages:list",
				"PermInt Confidential Root Page")
		}
		if doc.Find(fmt.Sprintf(`a[href="%s"]`, prodListURL)).Length() > 0 {
			t.Errorf("SECURITY BUG: Admin Home display panel leaked Products link %q to user lacking products:list / shop perms", prodListURL)
		}
		if doc.Find(fmt.Sprintf(`a[href="%s"]`, pagesListURL)).Length() > 0 {
			t.Errorf("SECURITY BUG: Admin Home display panel leaked Pages link %q to user lacking pages:list", pagesListURL)
		}
	})

	t.Run("ViewerCanReadAllLists", func(t *testing.T) {
		for _, ep := range allEndpoints {
			rr := permIntDo(t, roles.Viewer, http.MethodGet, ep.url, nil)
			permIntAssertAllowed200(t, rr, "viewer GET "+ep.name)
		}
	})

	t.Run("SuperuserCanReadAllLists", func(t *testing.T) {
		for _, ep := range allEndpoints {
			rr := permIntDo(t, roles.Superuser, http.MethodGet, ep.url, nil)
			permIntAssertAllowed200(t, rr, "superuser GET "+ep.name)
		}
	})
}

// ---------------------------------------------------------------------------
// 2. End-to-end HTTP CRUD, Bulk Delete, DisallowDelete & Object-Level Perms
// ---------------------------------------------------------------------------

func TestPermIntegration_EndToEndCRUDAndBulkDeleteFlows(t *testing.T) {
	tester := permIntNewStandardTester()
	permIntUseTester(t, tester)
	roles := permIntNewRoles()

	// Seed customers & groups for CRUD and bulk-delete verification.
	custA := &customers.Customer{
		Email:     drivers.MustParseEmail("permint_custa@example.com"),
		FirstName: "Alice",
		LastName:  "Initial",
	}
	custB := &customers.Customer{
		Email:     drivers.MustParseEmail("permint_custb@example.com"),
		FirstName: "Bob",
		LastName:  "Initial",
	}
	for _, c := range []*customers.Customer{custA, custB} {
		if _, err := queries.GetQuerySet(&customers.Customer{}).ExplicitSave().Create(c); err != nil {
			t.Fatalf("seed customer %s: %v", c.FirstName, err)
		}
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&customers.Customer{}).Filter("Email__icontains", "permint_").Delete()
	})

	grpA := &users.Group{Name: "PermIntGroupA", Description: "Initial Desc A"}
	grpB := &users.Group{Name: "PermIntGroupB", Description: "Initial Desc B"}
	for _, g := range []*users.Group{grpA, grpB} {
		if _, err := queries.GetQuerySet(&users.Group{}).ExplicitSave().Create(g); err != nil {
			t.Fatalf("seed group %s: %v", g.Name, err)
		}
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&users.Group{}).Filter("Name__icontains", "PermInt").Delete()
	})

	custAddURL := admin.AdminSite.Reverse("shop:customers:add")
	custEditAURL := admin.AdminSite.Reverse("shop:customers:edit", custA.ID)
	custDelAURL := admin.AdminSite.Reverse("shop:customers:delete", custA.ID)
	custBulkDelURL, ok, err := admin.AdminSite.ModelURL(&customers.Customer{}, admin.URL_BULK_DELETE)
	if err != nil || !ok {
		t.Fatalf("ModelURL(Customer, URL_BULK_DELETE): ok=%v err=%v", ok, err)
	}
	custBulkQuery := fmt.Sprintf("%s?pk_list=%s&pk_list=%s", custBulkDelURL, custA.ID.String(), custB.ID.String())

	countPermIntCustomers := func() int64 {
		cnt, err := queries.GetQuerySet(&customers.Customer{}).Filter("Email__icontains", "permint_").Count()
		if err != nil {
			t.Fatalf("count customers: %v", err)
		}
		return cnt
	}

	t.Run("DeniedRolesCannotMutateCustomersInSQLite", func(t *testing.T) {
		deniedCreate := []struct {
			name   string
			user   authentication.User
			unauth bool
		}{
			{"anonymous", roles.Anonymous, true},
			{"regular", roles.Regular, false},
			{"bareAdminAccess", roles.BareAdminAccess, false},
			{"viewer", roles.Viewer, false},
			{"deleter", roles.Deleter, false},
			{"authOnlyAdmin", roles.AuthOnlyAdmin, false},
		}

		for _, tc := range deniedCreate {
			rrGet := permIntDo(t, tc.user, http.MethodGet, custAddURL, nil)
			rrPost := permIntDo(t, tc.user, http.MethodPost, custAddURL, url.Values{
				"Email":     {"permint_forged_" + tc.name + "@example.com"},
				"FirstName": {"Forged"},
				"LastName":  {tc.name},
			})
			if tc.unauth {
				permIntAssertUnauthDenied(t, rrGet, tc.name+" GET customer add")
				permIntAssertUnauthDenied(t, rrPost, tc.name+" POST customer add")
			} else {
				permIntAssertDenied(t, rrGet, tc.name+" GET customer add")
				permIntAssertDenied(t, rrPost, tc.name+" POST customer add")
			}
		}

		// Denied edit roles
		for _, tc := range deniedCreate {
			rrGet := permIntDo(t, tc.user, http.MethodGet, custEditAURL, nil)
			rrPost := permIntDo(t, tc.user, http.MethodPost, custEditAURL, url.Values{
				"Email":     {"permint_custa@example.com"},
				"FirstName": {"Tampered"},
				"LastName":  {tc.name},
			})
			if tc.unauth {
				permIntAssertUnauthDenied(t, rrGet, tc.name+" GET customer edit")
				permIntAssertUnauthDenied(t, rrPost, tc.name+" POST customer edit")
			} else {
				permIntAssertDenied(t, rrGet, tc.name+" GET customer edit")
				permIntAssertDenied(t, rrPost, tc.name+" POST customer edit")
			}
		}

		// Denied delete & bulk-delete roles (includes editor!)
		deniedDelete := []struct {
			name   string
			user   authentication.User
			unauth bool
		}{
			{"anonymous", roles.Anonymous, true},
			{"regular", roles.Regular, false},
			{"bareAdminAccess", roles.BareAdminAccess, false},
			{"viewer", roles.Viewer, false},
			{"editor", roles.Editor, false},
			{"authOnlyAdmin", roles.AuthOnlyAdmin, false},
		}
		for _, tc := range deniedDelete {
			rrDelGet := permIntDo(t, tc.user, http.MethodGet, custDelAURL, nil)
			rrDelPost := permIntDo(t, tc.user, http.MethodPost, custDelAURL, url.Values{})
			rrBulkGet := permIntDo(t, tc.user, http.MethodGet, custBulkQuery, nil)
			rrBulkPost := permIntDo(t, tc.user, http.MethodPost, custBulkQuery, url.Values{})
			if tc.unauth {
				permIntAssertUnauthDenied(t, rrDelGet, tc.name+" GET customer delete")
				permIntAssertUnauthDenied(t, rrDelPost, tc.name+" POST customer delete")
				permIntAssertUnauthDenied(t, rrBulkGet, tc.name+" GET customer bulk delete")
				permIntAssertUnauthDenied(t, rrBulkPost, tc.name+" POST customer bulk delete")
			} else {
				permIntAssertDenied(t, rrDelGet, tc.name+" GET customer delete")
				permIntAssertDenied(t, rrDelPost, tc.name+" POST customer delete")
				permIntAssertDenied(t, rrBulkGet, tc.name+" GET customer bulk delete")
				permIntAssertDenied(t, rrBulkPost, tc.name+" POST customer bulk delete")
			}
		}

		// Verify ZERO unintended mutations in SQLite DB.
		if got := countPermIntCustomers(); got != 2 {
			t.Fatalf("expected exactly 2 seeded customers untouched after denied mutations, got %d", got)
		}
		reloadedA, err := queries.GetQuerySet(&customers.Customer{}).Filter("ID", custA.ID).Get()
		if err != nil {
			t.Fatalf("reload custA: %v", err)
		}
		if reloadedA.Object.FirstName != "Alice" || reloadedA.Object.LastName != "Initial" {
			t.Fatalf("custA was mutated by denied requests: %+v", reloadedA.Object)
		}
	})

	t.Run("EditorCanCreateAndEditButNotDelete", func(t *testing.T) {
		rrAdd := permIntDo(t, roles.Editor, http.MethodPost, custAddURL, url.Values{
			"Email":     {"permint_editor_created@example.com"},
			"FirstName": {"Ed"},
			"LastName":  {"Created"},
		})
		permIntAssertMutationSucceeded(t, rrAdd, "editor POST customer add")

		createdRow, err := queries.GetQuerySet(&customers.Customer{}).
			Filter("Email", "permint_editor_created@example.com").Get()
		if err != nil {
			t.Fatalf("expected editor-created customer in DB: %v", err)
		}

		rrEdit := permIntDo(t, roles.Editor, http.MethodPost,
			admin.AdminSite.Reverse("shop:customers:edit", createdRow.Object.ID),
			url.Values{
				"Email":     {"permint_editor_created@example.com"},
				"FirstName": {"EdUpdated"},
				"LastName":  {"Created"},
			},
		)
		permIntAssertMutationSucceeded(t, rrEdit, "editor POST customer edit")

		reloaded, err := queries.GetQuerySet(&customers.Customer{}).Filter("ID", createdRow.Object.ID).Get()
		if err != nil || reloaded.Object.FirstName != "EdUpdated" {
			t.Fatalf("expected customer updated to EdUpdated, got %+v (err=%v)", reloaded, err)
		}

		// Editor still cannot delete the customer it created.
		rrDel := permIntDo(t, roles.Editor, http.MethodPost,
			admin.AdminSite.Reverse("shop:customers:delete", createdRow.Object.ID),
			url.Values{},
		)
		permIntAssertDenied(t, rrDel, "editor POST customer delete")
		cnt, _ := queries.GetQuerySet(&customers.Customer{}).Filter("ID", createdRow.Object.ID).Count()
		if cnt != 1 {
			t.Fatalf("expected customer to survive denied delete by editor")
		}
	})

	t.Run("MixedBatchBulkDeleteEnforcesObjectLevelPermissions", func(t *testing.T) {
		// Permit delete on custA, DENY delete on custB for deleter.
		prevObjCheck := tester.ObjectCheck
		tester.ObjectCheck = func(u authentication.User, obj any, perm string) (bool, bool) {
			if perm == "admin:delete" {
				if c, ok := obj.(*customers.Customer); ok && c.ID == custB.ID {
					return true, false
				}
			}
			return false, false
		}
		t.Cleanup(func() { tester.ObjectCheck = prevObjCheck })

		rrGet := permIntDo(t, roles.Deleter, http.MethodGet, custBulkQuery, nil)
		permIntAssertDenied(t, rrGet, "deleter GET mixed bulk delete with denied custB")

		rrPost := permIntDo(t, roles.Deleter, http.MethodPost, custBulkQuery, url.Values{})
		permIntAssertDenied(t, rrPost, "deleter POST mixed bulk delete with denied custB")

		// Neither custB nor custA should be deleted when the batch is rejected.
		cntB, _ := queries.GetQuerySet(&customers.Customer{}).Filter("ID", custB.ID).Count()
		if cntB != 1 {
			t.Fatalf("SECURITY BUG: forbidden custB was deleted in mixed bulk delete batch!")
		}
	})

	t.Run("DeleterCanDeletePermittedCustomerAndBulkActionOnUsers", func(t *testing.T) {
		rrDel := permIntDo(t, roles.Deleter, http.MethodPost, custDelAURL, url.Values{})
		permIntAssertMutationSucceeded(t, rrDel, "deleter POST customer delete")
		cntA, _ := queries.GetQuerySet(&customers.Customer{}).Filter("ID", custA.ID).Count()
		if cntA != 0 {
			t.Fatalf("expected custA to be deleted by deleter")
		}

		// List POST bulk action (list_action=delete) on auth:user:
		// Viewer lacks admin:bulk_actions & admin:delete -> must not redirect to bulk delete or delete user.
		victim := permIntCreateDBUser(t, "permint_bulk_victim", true, false)
		userListURL := admin.AdminSite.Reverse("auth:user")
		rrViewerBulk := permIntDo(t, roles.Viewer, http.MethodPost, userListURL, url.Values{
			"list_action":      {"delete"},
			"list__row_select": {strconv.FormatUint(victim.ID, 10)},
		})
		if rrViewerBulk.Code == http.StatusSeeOther && strings.Contains(rrViewerBulk.Header().Get("Location"), "/delete") {
			t.Errorf("viewer without bulk_actions/delete should not be redirected to bulk delete: Location=%q",
				rrViewerBulk.Header().Get("Location"))
		}
		cntVictim, _ := queries.GetQuerySet(&auth.User{}).Filter("ID", victim.ID).Count()
		if cntVictim != 1 {
			t.Fatalf("victim user was deleted by viewer bulk action POST")
		}
	})

	t.Run("DisallowDeleteOnCouponsBlocksEvenSuperuser", func(t *testing.T) {
		// CouponsAdmin sets DisallowDelete: true -> delete & bulk_delete URLs must not exist or execute.
		if admin.AdminSite.CanModelURL(&coupons.Coupon{}, admin.URL_DELETE) {
			t.Errorf("expected CanModelURL(Coupon, URL_DELETE) == false when DisallowDelete is true")
		}
		if admin.AdminSite.CanModelURL(&coupons.Coupon{}, admin.URL_BULK_DELETE) {
			t.Errorf("expected CanModelURL(Coupon, URL_BULK_DELETE) == false when DisallowDelete is true")
		}

		coupon := &coupons.Coupon{
			Code:             "PERMINT-NODEL",
			Title:            "Protected Coupon",
			ShortDescription: "Cannot be deleted",
			UsageLimit:       10,
			ValidFrom:        time.Now().Add(-time.Hour),
			ValidUntil:       time.Now().Add(24 * time.Hour),
			CreatedBy:        testAdminUsr,
		}
		if _, err := queries.GetQuerySet(&coupons.Coupon{}).ExplicitSave().Create(coupon); err != nil {
			t.Fatalf("seed coupon: %v", err)
		}
		t.Cleanup(func() {
			_, _ = queries.GetQuerySet(&coupons.Coupon{}).Filter("ID", coupon.ID).Delete()
		})

		delPath := fmt.Sprintf("/admin/apps/shop/coupons/delete/%d/", coupon.ID)
		rr := permIntDo(t, roles.Superuser, http.MethodPost, delPath, url.Values{})
		if rr.Code != http.StatusNotFound && rr.Code != http.StatusMethodNotAllowed && rr.Code != http.StatusForbidden {
			t.Errorf("POST %s on DisallowDelete model returned %d (expected 404/405/403)", delPath, rr.Code)
		}
		cnt, _ := queries.GetQuerySet(&coupons.Coupon{}).Filter("ID", coupon.ID).Count()
		if cnt != 1 {
			t.Fatalf("coupon with DisallowDelete=true was deleted!")
		}
	})

	t.Run("ExistenceOracleCheckOnEditAndDeleteWithoutPermission", func(t *testing.T) {
		// An unauthorized user (bareAdminAccess) probing a non-existent group ID should be denied
		// permission BEFORE database lookup reveals 404 vs 303 relogin.
		nonexistentEdit := admin.AdminSite.Reverse("auth:groups:edit", 9999999)
		nonexistentDel := admin.AdminSite.Reverse("auth:groups:delete", 9999999)

		rrEdit := permIntDo(t, roles.BareAdminAccess, http.MethodGet, nonexistentEdit, nil)
		permIntAssertDenied(t, rrEdit, "bareAdminAccess GET nonexistent group edit (must deny before 404 oracle)")

		rrDel := permIntDo(t, roles.BareAdminAccess, http.MethodGet, nonexistentDel, nil)
		permIntAssertDenied(t, rrDel, "bareAdminAccess GET nonexistent group delete (must deny before 404 oracle)")
	})
}

// ---------------------------------------------------------------------------
// 3. Global Search permission enforcement across apps
// ---------------------------------------------------------------------------

func TestPermIntegration_GlobalSearchPermissionEnforcement(t *testing.T) {
	tester := permIntNewStandardTester()
	permIntUseTester(t, tester)
	roles := permIntNewRoles()

	secretCust := &customers.Customer{
		Email:     drivers.MustParseEmail("permint_search_secret@example.com"),
		FirstName: "SearchSecretCust",
		LastName:  "Sentinel",
	}
	if _, err := queries.GetQuerySet(&customers.Customer{}).ExplicitSave().Create(secretCust); err != nil {
		t.Fatalf("seed customer for search: %v", err)
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&customers.Customer{}).Filter("ID", secretCust.ID).Delete()
	})

	secretUser := permIntCreateDBUser(t, "permint_search_usr", true, false)

	searchURL := admin.AdminSite.Reverse("search")
	custCT := contenttypes.NewContentType(&customers.Customer{}).ShortTypeName()
	userCT := contenttypes.NewContentType(&auth.User{}).ShortTypeName()

	t.Run("AnonymousAndRegularDenied", func(t *testing.T) {
		permIntAssertUnauthDenied(t, permIntDo(t, roles.Anonymous, http.MethodGet, searchURL, nil), "anonymous GET search")
		permIntAssertDenied(t, permIntDo(t, roles.Regular, http.MethodGet, searchURL, nil), "regular GET search")
	})

	t.Run("BareAdminAccessMustNotSearchUnauthorizedModels", func(t *testing.T) {
		// User has ONLY admin:access_admin and ZERO view_list permissions on any model.
		rrCust := permIntDo(t, roles.BareAdminAccess, http.MethodGet,
			fmt.Sprintf("%s?content_type=%s&global-search=SearchSecretCust", searchURL, url.QueryEscape(custCT)), nil)
		if rrCust.Code == http.StatusOK && strings.Contains(rrCust.Body.String(), "SearchSecretCust") {
			t.Errorf("SECURITY BUG: global search leaked Customer record 'SearchSecretCust' to user with ZERO model permissions (status=%d)", rrCust.Code)
		}

		rrUser := permIntDo(t, roles.BareAdminAccess, http.MethodGet,
			fmt.Sprintf("%s?content_type=%s&global-search=%s", searchURL, url.QueryEscape(userCT), url.QueryEscape(secretUser.Username)), nil)
		if rrUser.Code == http.StatusOK && strings.Contains(rrUser.Body.String(), secretUser.Username) {
			t.Errorf("SECURITY BUG: global search leaked auth.User record %q to user with ZERO model permissions (status=%d)", secretUser.Username, rrUser.Code)
		}
	})

	t.Run("ShopOnlyAdminCannotSearchAuthUsersViaContentTypeParam", func(t *testing.T) {
		// ShopOnlyAdmin CAN search customers...
		rrCust := permIntDo(t, roles.ShopOnlyAdmin, http.MethodGet,
			fmt.Sprintf("%s?content_type=%s&global-search=SearchSecretCust", searchURL, url.QueryEscape(custCT)), nil)
		permIntAssertAllowed200(t, rrCust, "shopOnlyAdmin search customers")
		if !strings.Contains(rrCust.Body.String(), "SearchSecretCust") {
			t.Errorf("expected shopOnlyAdmin search to find SearchSecretCust")
		}

		// ...but MUST NOT be able to pivot to auth.User by tampering with ?content_type=
		rrUser := permIntDo(t, roles.ShopOnlyAdmin, http.MethodGet,
			fmt.Sprintf("%s?content_type=%s&global-search=%s", searchURL, url.QueryEscape(userCT), url.QueryEscape(secretUser.Username)), nil)
		if rrUser.Code == http.StatusOK && strings.Contains(rrUser.Body.String(), secretUser.Username) {
			t.Errorf("SECURITY BUG: cross-app search bypass — shopOnlyAdmin queried auth.User via ?content_type=%s and saw %q",
				userCT, secretUser.Username)
		}
	})

	t.Run("ViewerSearchDoesNotRenderEditLinks", func(t *testing.T) {
		rr := permIntDo(t, roles.Viewer, http.MethodGet,
			fmt.Sprintf("%s?content_type=%s&global-search=SearchSecretCust", searchURL, url.QueryEscape(custCT)), nil)
		permIntAssertAllowed200(t, rr, "viewer search customers")
		editURL := admin.AdminSite.Reverse("shop:customers:edit", secretCust.ID)
		if strings.Contains(rr.Body.String(), editURL) {
			t.Errorf("viewer without edit permission should not receive edit link %q in search results", editURL)
		}
	})

	t.Run("SuperuserCanSearchAllModels", func(t *testing.T) {
		rr := permIntDo(t, roles.Superuser, http.MethodGet,
			fmt.Sprintf("%s?content_type=%s&global-search=%s", searchURL, url.QueryEscape(userCT), url.QueryEscape(secretUser.Username)), nil)
		permIntAssertAllowed200(t, rr, "superuser search auth.User")
		if !strings.Contains(rr.Body.String(), secretUser.Username) {
			t.Errorf("expected superuser search to contain %q", secretUser.Username)
		}
	})
}

// ---------------------------------------------------------------------------
// 4. Treenode Admin Integration (shop:category) — all roles & object-level perms
// ---------------------------------------------------------------------------

func TestPermIntegration_TreeNodeCategoriesFullPermissions(t *testing.T) {
	tester := permIntNewStandardTester()
	// Add granular treenode-specific roles: view-only, add-only, change-only, delete-only.
	tester.Policies["tree_view_only"] = &permIntPolicy{
		GlobalPerms: map[string]bool{"admin:access_admin": true},
		AllowedApps: map[string]bool{"shop": true},
		ObjectPerms: map[string]bool{"admin:view_list": true},
	}
	tester.Policies["tree_add_only"] = &permIntPolicy{
		GlobalPerms: map[string]bool{"admin:access_admin": true},
		AllowedApps: map[string]bool{"shop": true},
		ObjectPerms: map[string]bool{"admin:add": true},
	}
	tester.Policies["tree_change_only"] = &permIntPolicy{
		GlobalPerms: map[string]bool{"admin:access_admin": true},
		AllowedApps: map[string]bool{"shop": true},
		ObjectPerms: map[string]bool{"admin:edit": true},
	}
	tester.Policies["tree_delete_only"] = &permIntPolicy{
		GlobalPerms: map[string]bool{"admin:access_admin": true},
		AllowedApps: map[string]bool{"shop": true},
		ObjectPerms: map[string]bool{"admin:delete": true},
	}

	permIntUseTester(t, tester)
	roles := permIntNewRoles()

	viewOnly := &permIntRoleUser{ID: 2001, Username: "tree_view", Role: "tree_view_only", LoggedIn: true, Active: true}
	addOnly := &permIntRoleUser{ID: 2002, Username: "tree_add", Role: "tree_add_only", LoggedIn: true, Active: true}
	changeOnly := &permIntRoleUser{ID: 2003, Username: "tree_change", Role: "tree_change_only", LoggedIn: true, Active: true}
	deleteOnly := &permIntRoleUser{ID: 2004, Username: "tree_delete", Role: "tree_delete_only", LoggedIn: true, Active: true}

	catQS := func() *treenode.TreeQuerySet[*categories.Category] {
		return treenode.NewTreeQuerySet(&categories.Category{}).WithContext(t.Context())
	}

	// Clean any pre-existing categories and seed fresh hierarchy.
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&categories.Category{}).Filter("Slug__startswith", "permint-cat-").Delete()
	})

	pubRoot := &categories.Category{Name: "PermInt Public Root", Slug: "permint-cat-pub-root"}
	secRoot := &categories.Category{Name: "PermInt Secret Root", Slug: "permint-cat-sec-root"}
	if err := catQS().AddRoots(pubRoot, secRoot); err != nil {
		t.Fatalf("seed category roots: %v", err)
	}
	pubChild := &categories.Category{Name: "PermInt Public Child", Slug: "permint-cat-pub-child"}
	secChild := &categories.Category{Name: "PermInt Secret Child", Slug: "permint-cat-sec-child"}
	if err := catQS().AddChildren(pubRoot, pubChild, secChild); err != nil {
		t.Fatalf("seed pubRoot children: %v", err)
	}
	secRootChild := &categories.Category{Name: "PermInt Under Secret Root", Slug: "permint-cat-under-sec"}
	if err := catQS().AddChildren(secRoot, secRootChild); err != nil {
		t.Fatalf("seed secRoot child: %v", err)
	}

	mustURL := func(view string, args ...any) string {
		u, ok, err := admin.AdminSite.ModelURL(&categories.Category{}, view, args...)
		if err != nil || !ok {
			t.Fatalf("ModelURL(Category, %q, %v): ok=%v err=%v", view, args, ok, err)
		}
		return u
	}

	rootListURL := mustURL(admin.URL_INDEX)
	childrenURL := mustURL(treenode.URL_CHILDREN, pubRoot.ID)
	addRootURL := mustURL(admin.URL_ADD)
	addChildURL := mustURL(treenode.URL_ADD_CHILD, pubRoot.ID)
	delChildURL := mustURL(admin.URL_DELETE, pubChild.ID)
	bulkDelBase := mustURL(admin.URL_BULK_DELETE)
	bulkDelURL := fmt.Sprintf("%s?pk_list=%d", bulkDelBase, pubChild.ID)
	menuURL := mustURL(treenode.URL_MENU)

	countSeeded := func() int64 {
		cnt, err := catQS().Filter("Slug__startswith", "permint-cat-").Count()
		if err != nil {
			t.Fatalf("count categories: %v", err)
		}
		return cnt
	}

	t.Run("UnauthenticatedAndNonAdminDeniedOnAllTreeEndpoints", func(t *testing.T) {
		endpoints := []struct {
			method string
			url    string
			form   url.Values
		}{
			{http.MethodGet, rootListURL, nil},
			{http.MethodGet, childrenURL, nil},
			{http.MethodGet, addRootURL, nil},
			{http.MethodPost, addRootURL, url.Values{"Name": {"Blocked"}, "Slug": {"permint-cat-blocked-1"}}},
			{http.MethodGet, addChildURL, nil},
			{http.MethodPost, addChildURL, url.Values{"Name": {"BlockedChild"}, "Slug": {"permint-cat-blocked-2"}}},
			{http.MethodGet, delChildURL, nil},
			{http.MethodPost, delChildURL, url.Values{}},
			{http.MethodGet, bulkDelURL, nil},
			{http.MethodPost, bulkDelURL, url.Values{}},
			{http.MethodGet, menuURL, nil},
			{http.MethodGet, fmt.Sprintf("%s?%s=%d", menuURL, treenode.TreeNodeIDVariableName, pubRoot.ID), nil},
		}

		for _, ep := range endpoints {
			permIntAssertUnauthDenied(t, permIntDo(t, roles.Anonymous, ep.method, ep.url, ep.form), "anon "+ep.method+" "+ep.url)
			permIntAssertDenied(t, permIntDo(t, roles.Regular, ep.method, ep.url, ep.form), "regular "+ep.method+" "+ep.url)
			permIntAssertDenied(t, permIntDo(t, roles.BareAdminAccess, ep.method, ep.url, ep.form), "bareAccess "+ep.method+" "+ep.url)
		}

		if got := countSeeded(); got != 5 {
			t.Fatalf("expected 5 categories untouched after denied requests, got %d", got)
		}
	})

	t.Run("ViewOnlyRoleCanReadAndMenuButCannotMutate", func(t *testing.T) {
		rrRoot := permIntDo(t, viewOnly, http.MethodGet, rootListURL, nil)
		permIntAssertAllowed200(t, rrRoot, "viewOnly GET root list")
		doc := permIntParseHTML(t, rrRoot)
		// Add Root, Add Child, Delete links must be hidden for view-only user.
		if doc.Find(fmt.Sprintf(`a[href^="%s"]`, addRootURL)).Length() != 0 {
			t.Errorf("viewOnly root list should hide Add Root button")
		}
		if doc.Find(`a[href*="/delete/"]`).Length() != 0 {
			t.Errorf("viewOnly root list should hide Delete row actions")
		}

		permIntAssertAllowed200(t, permIntDo(t, viewOnly, http.MethodGet, childrenURL, nil), "viewOnly GET children list")
		permIntAssertAllowed200(t, permIntDo(t, viewOnly, http.MethodGet, menuURL, nil), "viewOnly GET menu JSON")
		permIntAssertAllowed200(t, permIntDo(t, viewOnly, http.MethodGet,
			fmt.Sprintf("%s?%s=%d", menuURL, treenode.TreeNodeIDVariableName, pubRoot.ID), nil), "viewOnly GET child menu JSON")

		// Mutations must all be denied and leave DB untouched.
		permIntAssertDenied(t, permIntDo(t, viewOnly, http.MethodGet, addRootURL, nil), "viewOnly GET add root")
		permIntAssertDenied(t, permIntDo(t, viewOnly, http.MethodPost, addRootURL, url.Values{"Name": {"No"}, "Slug": {"permint-cat-v1"}}), "viewOnly POST add root")
		permIntAssertDenied(t, permIntDo(t, viewOnly, http.MethodGet, addChildURL, nil), "viewOnly GET add child")
		permIntAssertDenied(t, permIntDo(t, viewOnly, http.MethodPost, addChildURL, url.Values{"Name": {"No"}, "Slug": {"permint-cat-v2"}}), "viewOnly POST add child")
		permIntAssertDenied(t, permIntDo(t, viewOnly, http.MethodGet, delChildURL, nil), "viewOnly GET delete")
		permIntAssertDenied(t, permIntDo(t, viewOnly, http.MethodPost, delChildURL, url.Values{}), "viewOnly POST delete")
		permIntAssertDenied(t, permIntDo(t, viewOnly, http.MethodPost, bulkDelURL, url.Values{}), "viewOnly POST bulk delete")

		if got := countSeeded(); got != 5 {
			t.Fatalf("expected 5 categories untouched after viewOnly mutations, got %d", got)
		}
	})

	t.Run("AddOnlyChangeOnlyAndDeleteOnlyGranularRoles", func(t *testing.T) {
		// Add-only: denied list/children/menu/delete; allowed add root & add child.
		permIntAssertDenied(t, permIntDo(t, addOnly, http.MethodGet, rootListURL, nil), "addOnly GET root list")
		permIntAssertDenied(t, permIntDo(t, addOnly, http.MethodGet, childrenURL, nil), "addOnly GET children list")
		permIntAssertDenied(t, permIntDo(t, addOnly, http.MethodGet, menuURL, nil), "addOnly GET menu")
		permIntAssertDenied(t, permIntDo(t, addOnly, http.MethodPost, delChildURL, url.Values{}), "addOnly POST delete")
		permIntAssertAllowed200(t, permIntDo(t, addOnly, http.MethodGet, addRootURL, nil), "addOnly GET add root")
		rrAddRoot := permIntDo(t, addOnly, http.MethodPost, addRootURL, url.Values{
			"Name": {"PermInt Added By AddOnly"},
			"Slug": {"permint-cat-addonly-root"},
		})
		permIntAssertMutationSucceeded(t, rrAddRoot, "addOnly POST add root")

		rrAddChild := permIntDo(t, addOnly, http.MethodPost, addChildURL, url.Values{
			"Name": {"PermInt Child By AddOnly"},
			"Slug": {"permint-cat-addonly-child"},
		})
		permIntAssertMutationSucceeded(t, rrAddChild, "addOnly POST add child")

		// Change-only: cannot list, menu, add, or delete Category (which has no EditView).
		permIntAssertDenied(t, permIntDo(t, changeOnly, http.MethodGet, rootListURL, nil), "changeOnly GET root list")
		permIntAssertDenied(t, permIntDo(t, changeOnly, http.MethodGet, childrenURL, nil), "changeOnly GET children list")
		permIntAssertDenied(t, permIntDo(t, changeOnly, http.MethodGet, menuURL, nil), "changeOnly GET menu")
		permIntAssertDenied(t, permIntDo(t, changeOnly, http.MethodPost, addRootURL, url.Values{"Name": {"No"}, "Slug": {"permint-cat-chg"}}), "changeOnly POST add root")
		permIntAssertDenied(t, permIntDo(t, changeOnly, http.MethodPost, delChildURL, url.Values{}), "changeOnly POST delete")

		// Delete-only: cannot list/children/menu/add; CAN delete the temp node created above.
		permIntAssertDenied(t, permIntDo(t, deleteOnly, http.MethodGet, rootListURL, nil), "deleteOnly GET root list")
		permIntAssertDenied(t, permIntDo(t, deleteOnly, http.MethodGet, menuURL, nil), "deleteOnly GET menu")
		permIntAssertDenied(t, permIntDo(t, deleteOnly, http.MethodPost, addRootURL, url.Values{"Name": {"No"}, "Slug": {"permint-cat-del"}}), "deleteOnly POST add root")

		addedRow, err := catQS().Filter("Slug", "permint-cat-addonly-child").Get()
		if err != nil {
			t.Fatalf("fetch addOnly child: %v", err)
		}
		rrDel := permIntDo(t, deleteOnly, http.MethodPost, mustURL(admin.URL_DELETE, addedRow.Object.ID), url.Values{})
		permIntAssertMutationSucceeded(t, rrDel, "deleteOnly POST delete")
		if cnt, _ := catQS().Filter("ID", addedRow.Object.ID).Count(); cnt != 0 {
			t.Fatalf("expected addOnly child to be deleted by deleteOnly user")
		}
	})

	t.Run("TreeNodeObjectLevelPermissionsAndMenuJSONFiltering", func(t *testing.T) {
		prevObjCheck := tester.ObjectCheck
		tester.ObjectCheck = func(u authentication.User, obj any, perm string) (bool, bool) {
			cat, ok := obj.(*categories.Category)
			if !ok {
				return false, false
			}
			// Deny view_list on secRoot and secChild; deny add on secRoot; deny delete on secChild.
			if perm == "admin:view_list" && (cat.ID == secRoot.ID || cat.ID == secChild.ID) {
				return true, false
			}
			if perm == "admin:add" && cat.ID == secRoot.ID {
				return true, false
			}
			if perm == "admin:delete" && cat.ID == secChild.ID {
				return true, false
			}
			return false, false
		}
		t.Cleanup(func() { tester.ObjectCheck = prevObjCheck })

		// 1. Children list view for secRoot denied; pubRoot allowed.
		permIntAssertDenied(t, permIntDo(t, viewOnly, http.MethodGet, mustURL(treenode.URL_CHILDREN, secRoot.ID), nil),
			"viewOnly GET children of denied secRoot")
		permIntAssertAllowed200(t, permIntDo(t, viewOnly, http.MethodGet, childrenURL, nil),
			"viewOnly GET children of allowed pubRoot")

		// 2. Menu JSON for denied target node & denied parent via get_parent=true -> 403.
		rrSecMenu := permIntDo(t, viewOnly, http.MethodGet,
			fmt.Sprintf("%s?%s=%d", menuURL, treenode.TreeNodeIDVariableName, secRoot.ID), nil)
		if rrSecMenu.Code != http.StatusForbidden {
			t.Errorf("GET menu for denied secRoot: expected 403, got %d", rrSecMenu.Code)
		}
		rrParentMenu := permIntDo(t, viewOnly, http.MethodGet,
			fmt.Sprintf("%s?%s=%d&get_parent=true", menuURL, treenode.TreeNodeIDVariableName, secRootChild.ID), nil)
		if rrParentMenu.Code != http.StatusForbidden {
			t.Errorf("GET menu get_parent=true resolving denied secRoot: expected 403, got %d", rrParentMenu.Code)
		}

		// 3. Menu JSON root listing and child listing MUST NOT leak object-denied nodes!
		type menuResp struct {
			Items []struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			} `json:"items"`
		}
		rrRootMenu := permIntDo(t, viewOnly, http.MethodGet, menuURL, nil)
		permIntAssertAllowed200(t, rrRootMenu, "viewOnly GET root menu JSON")
		var rootPayload menuResp
		if err := json.Unmarshal(rrRootMenu.Body.Bytes(), &rootPayload); err != nil {
			t.Fatalf("unmarshal root menu JSON: %v", err)
		}
		for _, it := range rootPayload.Items {
			if it.ID == strconv.FormatUint(secRoot.ID, 10) {
				t.Errorf("SECURITY BUG: treenode /menu/ root JSON leaked object-denied node %q (id=%s)", it.Title, it.ID)
			}
		}

		rrPubChildMenu := permIntDo(t, viewOnly, http.MethodGet,
			fmt.Sprintf("%s?%s=%d", menuURL, treenode.TreeNodeIDVariableName, pubRoot.ID), nil)
		permIntAssertAllowed200(t, rrPubChildMenu, "viewOnly GET pubRoot children menu JSON")
		var childPayload menuResp
		if err := json.Unmarshal(rrPubChildMenu.Body.Bytes(), &childPayload); err != nil {
			t.Fatalf("unmarshal child menu JSON: %v", err)
		}
		for _, it := range childPayload.Items {
			if it.ID == strconv.FormatUint(secChild.ID, 10) {
				t.Errorf("SECURITY BUG: treenode /menu/?treenode_id=%d JSON leaked object-denied child %q (id=%s)",
					pubRoot.ID, it.Title, it.ID)
			}
		}

		// 4. AddChild under object-denied secRoot -> denied, secRoot.Numchild unchanged.
		rrAddUnderSec := permIntDo(t, roles.ShopOnlyAdmin, http.MethodPost, mustURL(treenode.URL_ADD_CHILD, secRoot.ID), url.Values{
			"Name": {"ShouldNotBeAdded"},
			"Slug": {"permint-cat-obj-denied-add"},
		})
		permIntAssertDenied(t, rrAddUnderSec, "shopOnlyAdmin POST add child under object-denied secRoot")
		if cnt, _ := catQS().Filter("Slug", "permint-cat-obj-denied-add").Count(); cnt != 0 {
			t.Fatalf("child was created under object-denied secRoot")
		}

		// 5. Mixed bulk delete [pubChild, secChild] -> secChild must NOT be deleted.
		mixedBulkURL := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", bulkDelBase, pubChild.ID, secChild.ID)
		rrMixedBulk := permIntDo(t, roles.ShopOnlyAdmin, http.MethodPost, mixedBulkURL, url.Values{})
		permIntAssertDenied(t, rrMixedBulk, "shopOnlyAdmin POST mixed treenode bulk delete with denied secChild")
		if cnt, _ := catQS().Filter("ID", secChild.ID).Count(); cnt != 1 {
			t.Fatalf("SECURITY BUG: object-denied secChild was deleted in mixed bulk delete")
		}
	})

	t.Run("TreeNodeExistenceOracleOnNonexistentParentWithoutPermission", func(t *testing.T) {
		// Unauthorized user probing nonexistent node ID on children list & add-child should get
		// permission denial, not a 404 existence oracle.
		rrChildren := permIntDo(t, roles.BareAdminAccess, http.MethodGet, mustURL(treenode.URL_CHILDREN, 999999), nil)
		permIntAssertDenied(t, rrChildren, "bareAdminAccess GET nonexistent treenode children list (existence oracle check)")

		rrAddChild := permIntDo(t, roles.BareAdminAccess, http.MethodGet, mustURL(treenode.URL_ADD_CHILD, 999999), nil)
		permIntAssertDenied(t, rrAddChild, "bareAdminAccess GET nonexistent treenode add-child (existence oracle check)")
	})
}

// ---------------------------------------------------------------------------
// 5. Hierarchical Pages Tree (Move, Edit, Publish/Unpublish, Revisions, Menu, Choosers)
// ---------------------------------------------------------------------------

func TestPermIntegration_PagesTreeAndMovePermissions(t *testing.T) {
	tester := permIntNewStandardTester()
	tester.Policies["pages_view_only"] = &permIntPolicy{
		GlobalPerms: map[string]bool{"admin:access_admin": true, "pages:list": true},
		ObjectPerms: map[string]bool{"pages:list": true},
	}
	tester.Policies["pages_add_only"] = &permIntPolicy{
		GlobalPerms: map[string]bool{"admin:access_admin": true, "pages:add": true},
		ObjectPerms: map[string]bool{"pages:add": true},
	}
	tester.Policies["pages_edit_only"] = &permIntPolicy{
		GlobalPerms: map[string]bool{"admin:access_admin": true, "pages:edit": true},
		ObjectPerms: map[string]bool{"pages:edit": true},
	}
	tester.Policies["pages_move_only"] = &permIntPolicy{
		GlobalPerms: map[string]bool{"admin:access_admin": true, "pages:move": true},
		ObjectPerms: map[string]bool{"pages:move": true},
	}
	tester.Policies["pages_delete_only"] = &permIntPolicy{
		GlobalPerms: map[string]bool{"admin:access_admin": true, "pages:delete": true},
		ObjectPerms: map[string]bool{"pages:delete": true},
	}
	tester.Policies["pages_publish_only"] = &permIntPolicy{
		GlobalPerms: map[string]bool{"admin:access_admin": true, "pages:publish": true},
		ObjectPerms: map[string]bool{"pages:publish": true},
	}
	tester.Policies["pages_unpublish_only"] = &permIntPolicy{
		GlobalPerms: map[string]bool{"admin:access_admin": true, "pages:unpublish": true},
		ObjectPerms: map[string]bool{"pages:unpublish": true},
	}
	tester.Policies["pages_view_revs_only"] = &permIntPolicy{
		GlobalPerms: map[string]bool{"admin:access_admin": true, "pages:list": true, "pages:view_revisions": true},
		ObjectPerms: map[string]bool{"pages:list": true, "pages:view_revisions": true},
	}

	permIntUseTester(t, tester)
	roles := permIntNewRoles()

	pView := &permIntRoleUser{ID: 3001, Username: "p_view", Role: "pages_view_only", LoggedIn: true, Active: true}
	pAdd := &permIntRoleUser{ID: 3002, Username: "p_add", Role: "pages_add_only", LoggedIn: true, Active: true}
	pEdit := &permIntRoleUser{ID: 3003, Username: "p_edit", Role: "pages_edit_only", LoggedIn: true, Active: true}
	pMove := &permIntRoleUser{ID: 3004, Username: "p_move", Role: "pages_move_only", LoggedIn: true, Active: true}
	pDel := &permIntRoleUser{ID: 3005, Username: "p_del", Role: "pages_delete_only", LoggedIn: true, Active: true}
	pPub := &permIntRoleUser{ID: 3006, Username: "p_pub", Role: "pages_publish_only", LoggedIn: true, Active: true}
	pUnpub := &permIntRoleUser{ID: 3007, Username: "p_unpub", Role: "pages_unpublish_only", LoggedIn: true, Active: true}
	pViewRevs := &permIntRoleUser{ID: 3008, Username: "p_viewrevs", Role: "pages_view_revs_only", LoggedIn: true, Active: true}

	// Seed two root pages and one child page under rootA.
	ct := contenttypes.NewContentType(&TestArticlePage{})
	rootA := &TestArticlePage{
		Page: &pages.PageNode{Title: "PermInt Page Root A", Slug: "permint-root-a", UrlPath: "/permint-root-a"},
	}
	rootA.Page.PageObject = rootA
	rootB := &TestArticlePage{
		Page: &pages.PageNode{Title: "PermInt Page Root B", Slug: "permint-root-b", UrlPath: "/permint-root-b"},
	}
	rootB.Page.PageObject = rootB
	if err := pages.NewPageQuerySet().AddRoots(rootA.Reference(), rootB.Reference()); err != nil {
		t.Fatalf("seed page roots: %v", err)
	}
	childA := &TestArticlePage{
		Page: &pages.PageNode{Title: "PermInt Child A", Slug: "permint-child-a", UrlPath: "/permint-root-a/permint-child-a"},
	}
	childA.Page.PageObject = childA
	if err := pages.NewPageQuerySet().AddChildren(rootA.Reference(), childA.Reference()); err != nil {
		t.Fatalf("seed child page: %v", err)
	}
	// Seed a revision for childA so revisions endpoints have data.
	if _, err := revisions.CreateRevision(t.Context(), childA, testAdminUsr); err != nil {
		t.Fatalf("seed page revision: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pages.NewPageQuerySet().Delete(childA.Reference())
		_, _ = pages.NewPageQuerySet().Delete(rootA.Reference())
		_, _ = pages.NewPageQuerySet().Delete(rootB.Reference())
	})

	rootListURL := admin.AdminSite.Reverse("pages")
	childListURL := admin.AdminSite.Reverse("pages:list", rootA.ID())
	rootAddURL := admin.AdminSite.Reverse("pages:root_add", ct.AppLabel(), ct.Model())
	childAddURL := admin.AdminSite.Reverse("pages:add", rootA.ID(), ct.AppLabel(), ct.Model())
	editURL := admin.AdminSite.Reverse("pages:edit", childA.ID())
	moveURL := admin.AdminSite.Reverse("pages:move", childA.ID())
	deleteURL := admin.AdminSite.Reverse("pages:delete", childA.ID())
	publishURL := admin.AdminSite.Reverse("pages:publish", childA.ID())
	unpublishURL := admin.AdminSite.Reverse("pages:unpublish", childA.ID())
	revsURL := admin.AdminSite.Reverse("pages:revisions", childA.ID())
	pageMenuURL := admin.AdminSite.Reverse("pages:api:menu")

	t.Run("MovePagePermissionEnforcementAndDestinationParentCheck", func(t *testing.T) {
		origPath := childA.Reference().Path

		// Unauthenticated, regular, view-only, edit-only, delete-only cannot move childA.
		permIntAssertUnauthDenied(t, permIntDo(t, roles.Anonymous, http.MethodGet, moveURL, nil), "anon GET move page")
		permIntAssertDenied(t, permIntDo(t, roles.Regular, http.MethodPost, moveURL, url.Values{"new-parent": {strconv.FormatInt(rootB.ID(), 10)}}), "regular POST move page")
		permIntAssertDenied(t, permIntDo(t, pView, http.MethodPost, moveURL, url.Values{"new-parent": {strconv.FormatInt(rootB.ID(), 10)}}), "viewOnly POST move page")
		permIntAssertDenied(t, permIntDo(t, pEdit, http.MethodPost, moveURL, url.Values{"new-parent": {strconv.FormatInt(rootB.ID(), 10)}}), "editOnly POST move page")
		permIntAssertDenied(t, permIntDo(t, pDel, http.MethodPost, moveURL, url.Values{"new-parent": {strconv.FormatInt(rootB.ID(), 10)}}), "deleteOnly POST move page")

		reloaded, err := pages.NewPageQuerySet().GetNodeByID(childA.ID())
		if err != nil {
			t.Fatalf("reload childA: %v", err)
		}
		if reloaded.Path != origPath {
			t.Fatalf("childA path changed after denied moves: got %q want %q", reloaded.Path, origPath)
		}

		// Object-level denial on destination parent rootB: user has pages:move on childA
		// but is DENIED pages:move / pages:add on destination rootB!
		prevObjCheck := tester.ObjectCheck
		tester.ObjectCheck = func(u authentication.User, obj any, perm string) (bool, bool) {
			if pn, ok := obj.(*pages.PageNode); ok && pn.ID() == rootB.ID() {
				return true, false
			}
			return false, false
		}
		t.Cleanup(func() { tester.ObjectCheck = prevObjCheck })

		rrMoveToForbiddenDest := permIntDo(t, pMove, http.MethodPost, moveURL, url.Values{
			"new-parent": {strconv.FormatInt(rootB.ID(), 10)},
		})
		reloadedAfter, err := pages.NewPageQuerySet().GetNodeByID(childA.ID())
		if err != nil {
			t.Fatalf("reload childA after dest-denied move: %v", err)
		}
		if strings.HasPrefix(reloadedAfter.Path, rootB.Reference().Path) {
			t.Errorf("SECURITY BUG: movePageHandler moved childA into object-denied destination parent rootB (status=%d, newPath=%q)",
				rrMoveToForbiddenDest.Code, reloadedAfter.Path)
			// Restore childA back under rootA for subsequent subtests.
			_ = pages.NewPageQuerySet().MoveNode(reloadedAfter, rootA.Reference())
		}
	})

	t.Run("GranularPageRolesEnforcedAcrossCRUD", func(t *testing.T) {
		// View-only can list root/children & menu, cannot add/edit/delete.
		permIntAssertAllowed200(t, permIntDo(t, pView, http.MethodGet, rootListURL, nil), "pView GET pages root")
		permIntAssertAllowed200(t, permIntDo(t, pView, http.MethodGet, childListURL, nil), "pView GET pages children")
		permIntAssertAllowed200(t, permIntDo(t, pView, http.MethodGet, pageMenuURL, nil), "pView GET pages menu")
		permIntAssertDenied(t, permIntDo(t, pView, http.MethodPost, rootAddURL, url.Values{"Title": {"No"}, "Slug": {"no"}}), "pView POST root add")
		permIntAssertDenied(t, permIntDo(t, pView, http.MethodPost, childAddURL, url.Values{"Title": {"No"}, "Slug": {"no"}}), "pView POST child add")
		permIntAssertDenied(t, permIntDo(t, pView, http.MethodPost, editURL, url.Values{"Title": {"No"}, "Slug": {"no"}}), "pView POST edit")
		permIntAssertDenied(t, permIntDo(t, pView, http.MethodPost, deleteURL, url.Values{}), "pView POST delete")

		// Add-only cannot list/edit/delete/menu.
		permIntAssertDenied(t, permIntDo(t, pAdd, http.MethodGet, rootListURL, nil), "pAdd GET pages root")
		permIntAssertDenied(t, permIntDo(t, pAdd, http.MethodGet, pageMenuURL, nil), "pAdd GET pages menu")
		permIntAssertDenied(t, permIntDo(t, pAdd, http.MethodPost, editURL, url.Values{"Title": {"No"}}), "pAdd POST edit")
		permIntAssertDenied(t, permIntDo(t, pAdd, http.MethodPost, deleteURL, url.Values{}), "pAdd POST delete")

		// Edit-only cannot list/add/delete/menu.
		permIntAssertDenied(t, permIntDo(t, pEdit, http.MethodGet, rootListURL, nil), "pEdit GET pages root")
		permIntAssertDenied(t, permIntDo(t, pEdit, http.MethodGet, pageMenuURL, nil), "pEdit GET pages menu")
		permIntAssertDenied(t, permIntDo(t, pEdit, http.MethodPost, childAddURL, url.Values{"Title": {"No"}}), "pEdit POST child add")
		permIntAssertDenied(t, permIntDo(t, pEdit, http.MethodPost, deleteURL, url.Values{}), "pEdit POST delete")
		permIntAssertAllowed200(t, permIntDo(t, pEdit, http.MethodGet, editURL, nil), "pEdit GET edit")

		// Delete-only cannot list/add/edit/menu.
		permIntAssertDenied(t, permIntDo(t, pDel, http.MethodGet, rootListURL, nil), "pDel GET pages root")
		permIntAssertDenied(t, permIntDo(t, pDel, http.MethodGet, pageMenuURL, nil), "pDel GET pages menu")
		permIntAssertDenied(t, permIntDo(t, pDel, http.MethodPost, editURL, url.Values{"Title": {"No"}}), "pDel POST edit")
		permIntAssertAllowed200(t, permIntDo(t, pDel, http.MethodGet, deleteURL, nil), "pDel GET delete")
	})

	t.Run("UnpublishChecksUnpublishPermissionNotPublishPermission", func(t *testing.T) {
		// First publish childA using pPub.
		rrPub := permIntDo(t, pPub, http.MethodPost, publishURL, url.Values{"publish-node": {"publish-node"}})
		permIntAssertMutationSucceeded(t, rrPub, "pPub POST publish")

		// Now pPub (who does NOT have pages:unpublish) tries to unpublish childA -> MUST be denied!
		rrPubTriesUnpub := permIntDo(t, pPub, http.MethodPost, unpublishURL, url.Values{})
		permIntAssertDenied(t, rrPubTriesUnpub, "SECURITY BUG: publish-only user (no pages:unpublish) POST unpublish must be denied")

		// Ensure childA is published before testing unpublish-only user.
		node, _ := pages.NewPageQuerySet().GetNodeByID(childA.ID())
		if !node.IsPublished() {
			_ = pages.NewPageQuerySet().PublishNode(node)
		}

		// User with pages:unpublish (without pages:publish) SHOULD be allowed to view/POST unpublish!
		rrUnpubGet := permIntDo(t, pUnpub, http.MethodGet, unpublishURL, nil)
		permIntAssertAllowed200(t, rrUnpubGet, "SECURITY BUG: unpublish-only user (has pages:unpublish) GET unpublish should succeed")
	})

	t.Run("RevisionsPermissionConsistency", func(t *testing.T) {
		// Pages list actions check "pages:view_revisions", whereas listRevisionHandler checks "pages:list_revisions".
		// A user granted pages:view_revisions (shown the "View Revisions" link in list) expects access to pages:revisions.
		rrRevs := permIntDo(t, pViewRevs, http.MethodGet, revsURL, nil)
		permIntAssertAllowed200(t, rrRevs, "user with pages:view_revisions GET pages:revisions")
	})

	t.Run("PagesMenuJSONObjectLevelPermission", func(t *testing.T) {
		prevObjCheck := tester.ObjectCheck
		tester.ObjectCheck = func(u authentication.User, obj any, perm string) (bool, bool) {
			if perm == "pages:list" {
				if pn, ok := obj.(*pages.PageNode); ok && pn.ID() == rootB.ID() {
					return true, false
				}
			}
			return false, false
		}
		t.Cleanup(func() { tester.ObjectCheck = prevObjCheck })

		// Direct request to /admin/pages/api/menu?page_id=<denied rootB> must be 403!
		rrMenuDenied := permIntDo(t, pView, http.MethodGet, fmt.Sprintf("%s?page_id=%d", pageMenuURL, rootB.ID()), nil)
		if rrMenuDenied.Code != http.StatusForbidden {
			t.Errorf("SECURITY BUG: pages /api/menu?page_id=%d ignored object-level pages:list denial (got status=%d body=%q)",
				rootB.ID(), rrMenuDenied.Code, permIntSnippet(rrMenuDenied.Body.String()))
		}
	})

	t.Run("PagesChoosersDenyUnauthorizedUsers", func(t *testing.T) {
		for _, route := range []string{
			"pages:api:choosers:all:chooser:list",
			"pages:api:choosers:root:chooser:list",
		} {
			u := admin.AdminSite.Reverse(route)
			permIntAssertUnauthDenied(t, permIntDo(t, roles.Anonymous, http.MethodGet, u, nil), "anon GET "+route)
			permIntAssertDenied(t, permIntDo(t, roles.BareAdminAccess, http.MethodGet, u, nil), "bareAdminAccess GET "+route)
		}
	})

	t.Run("PagePreviewEndpointsRequirePagePermissions", func(t *testing.T) {
		latestPrevURL := admin.AdminSite.Reverse("pages:revisions:latest_revision_preview", childA.ID())
		permIntAssertUnauthDenied(t, permIntDo(t, roles.Anonymous, http.MethodGet, latestPrevURL, nil), "anon GET latest_revision_preview")
		permIntAssertDenied(t, permIntDo(t, roles.BareAdminAccess, http.MethodGet, latestPrevURL, nil),
			"SECURITY BUG: bareAdminAccess (no pages:* perms) GET pages:revisions:latest_revision_preview must be denied")
	})
}

// ---------------------------------------------------------------------------
// 6. Translatable Model Admin Integration (locale switching without perm bypass)
// ---------------------------------------------------------------------------

func TestPermIntegration_TranslatableModelLocaleSwitchingPermissions(t *testing.T) {
	// Configure multiple locales on runtimeApp so locale switcher & locale filtering activate.
	prevLocales, hadLocales := runtimeApp.Settings.Get(trans.APPVAR_TRANSLATIONS_LOCALES)
	nlBE := trans.NewTag("nl", countries.BE)
	deDE := trans.FromCountry(countries.DE)
	runtimeApp.Settings.Set(trans.APPVAR_TRANSLATIONS_LOCALES, []trans.Tag{nlBE, deDE})
	t.Cleanup(func() {
		if hadLocales {
			runtimeApp.Settings.Set(trans.APPVAR_TRANSLATIONS_LOCALES, prevLocales)
		} else {
			runtimeApp.Settings.Set(trans.APPVAR_TRANSLATIONS_LOCALES, nil)
		}
	})

	tester := permIntNewStandardTester()
	tester.Policies["locale_viewer"] = &permIntPolicy{
		GlobalPerms: map[string]bool{"admin:access_admin": true},
		AllowedApps: map[string]bool{"shop": true},
		ObjectPerms: map[string]bool{"admin:view_list": true},
	}
	tester.Policies["nl_only_manager"] = &permIntPolicy{
		GlobalPerms: map[string]bool{"admin:access_admin": true},
		AllowedApps: map[string]bool{"shop": true},
		ObjectPerms: map[string]bool{
			"admin:view_list": true,
			"admin:add":       true,
			"admin:delete":    true,
		},
	}
	permIntUseTester(t, tester)
	roles := permIntNewRoles()

	localeViewer := &permIntRoleUser{ID: 4001, Username: "loc_viewer", Role: "locale_viewer", LoggedIn: true, Active: true}
	nlOnlyMgr := &permIntRoleUser{ID: 4002, Username: "nl_mgr", Role: "nl_only_manager", LoggedIn: true, Active: true}

	catQS := func() *treenode.TreeQuerySet[*categories.Category] {
		return treenode.NewTreeQuerySet(&categories.Category{}).WithContext(t.Context())
	}

	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&categories.Category{}).Filter("Slug__startswith", "permint-loc-").Delete()
	})

	nlRoot := &categories.Category{
		Name: "PermInt Elektronica NL",
		Slug: "permint-loc-nl-root",
		TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
			Locale: &translations.Locale{LanguageTag: translations.LanguageTag(nlBE)},
		},
	}
	deRoot := &categories.Category{
		Name: "PermInt Elektronik DE",
		Slug: "permint-loc-de-root",
		TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
			Locale: &translations.Locale{LanguageTag: translations.LanguageTag(deDE)},
		},
	}
	if err := catQS().AddRoots(nlRoot, deRoot); err != nil {
		t.Fatalf("seed translatable roots: %v", err)
	}
	nlChild := &categories.Category{Name: "PermInt Telefoons NL", Slug: "permint-loc-nl-child"}
	if err := nlRoot.AddChild(t.Context(), nlChild); err != nil {
		t.Fatalf("seed nl child: %v", err)
	}
	deChild := &categories.Category{Name: "PermInt Handys DE", Slug: "permint-loc-de-child"}
	if err := deRoot.AddChild(t.Context(), deChild); err != nil {
		t.Fatalf("seed de child: %v", err)
	}

	mustURL := func(view string, args ...any) string {
		u, ok, err := admin.AdminSite.ModelURL(&categories.Category{}, view, args...)
		if err != nil || !ok {
			t.Fatalf("ModelURL(Category, %q, %v): ok=%v err=%v", view, args, ok, err)
		}
		return u
	}

	rootListURL := mustURL(admin.URL_INDEX)
	addRootURL := mustURL(admin.URL_ADD)
	menuURL := mustURL(treenode.URL_MENU)

	t.Run("LocaleQueryParamNeverBypassesPermissions", func(t *testing.T) {
		for _, locParam := range []string{"nl-BE", "DE", "en-US"} {
			qs := "?translatable_mixin_locale=" + url.QueryEscape(locParam)

			// Unauthenticated, regular, bareAdminAccess still denied across every locale.
			permIntAssertUnauthDenied(t, permIntDo(t, roles.Anonymous, http.MethodGet, rootListURL+qs, nil), "anon list "+locParam)
			permIntAssertDenied(t, permIntDo(t, roles.Regular, http.MethodGet, rootListURL+qs, nil), "regular list "+locParam)
			permIntAssertDenied(t, permIntDo(t, roles.BareAdminAccess, http.MethodGet, rootListURL+qs, nil), "bare list "+locParam)
			permIntAssertDenied(t, permIntDo(t, roles.BareAdminAccess, http.MethodGet, menuURL+qs, nil), "bare menu "+locParam)

			// View-only cannot POST create or delete by switching locale query param.
			permIntAssertDenied(t, permIntDo(t, localeViewer, http.MethodPost, addRootURL+qs, url.Values{
				"Name": {"Bypass " + locParam},
				"Slug": {"permint-loc-bypass-" + strings.ToLower(locParam)},
			}), "localeViewer POST add root "+locParam)

			permIntAssertDenied(t, permIntDo(t, localeViewer, http.MethodPost, mustURL(treenode.URL_ADD_CHILD, deRoot.ID)+qs, url.Values{
				"Name": {"Bypass Child"},
				"Slug": {"permint-loc-bypass-child-" + strings.ToLower(locParam)},
			}), "localeViewer POST add child "+locParam)

			permIntAssertDenied(t, permIntDo(t, localeViewer, http.MethodPost, mustURL(admin.URL_DELETE, deChild.ID)+qs, url.Values{}),
				"localeViewer POST delete "+locParam)
		}

		// Verify DB untouched.
		cnt, err := catQS().Filter("Slug__startswith", "permint-loc-").Count()
		if err != nil || cnt != 4 {
			t.Fatalf("expected 4 seeded translatable categories untouched, got %d (err=%v)", cnt, err)
		}
	})

	t.Run("PerLocaleObjectLevelPermissionEnforcedAcrossLocales", func(t *testing.T) {
		// Policy: nlOnlyMgr is allowed on nl-BE categories ONLY, denied on DE categories.
		prevObjCheck := tester.ObjectCheck
		tester.ObjectCheck = func(u authentication.User, obj any, perm string) (bool, bool) {
			ru, ok := u.(*permIntRoleUser)
			if !ok || ru.Role != "nl_only_manager" {
				return false, false
			}
			cat, ok := obj.(*categories.Category)
			if !ok || cat.Locale == nil {
				return false, false
			}
			if cat.Locale.LanguageTag.String() == deDE.String() {
				return true, false
			}
			return false, false
		}
		t.Cleanup(func() { tester.ObjectCheck = prevObjCheck })

		// Allowed on nl-BE children list, add-child, and menu.
		permIntAssertAllowed200(t, permIntDo(t, nlOnlyMgr, http.MethodGet, mustURL(treenode.URL_CHILDREN, nlRoot.ID), nil),
			"nlOnlyMgr GET nlRoot children")
		permIntAssertAllowed200(t, permIntDo(t, nlOnlyMgr, http.MethodGet,
			fmt.Sprintf("%s?%s=%d&translatable_mixin_locale=nl-BE", menuURL, treenode.TreeNodeIDVariableName, nlRoot.ID), nil),
			"nlOnlyMgr GET nlRoot menu")

		// Denied on DE children list, add-child, delete, and direct DE menu node!
		permIntAssertDenied(t, permIntDo(t, nlOnlyMgr, http.MethodGet, mustURL(treenode.URL_CHILDREN, deRoot.ID)+"?translatable_mixin_locale=DE", nil),
			"nlOnlyMgr GET deRoot children")
		permIntAssertDenied(t, permIntDo(t, nlOnlyMgr, http.MethodPost, mustURL(treenode.URL_ADD_CHILD, deRoot.ID)+"?translatable_mixin_locale=DE", url.Values{
			"Name": {"Blocked DE Child"},
			"Slug": {"permint-loc-blocked-de"},
		}), "nlOnlyMgr POST add child under deRoot")
		permIntAssertDenied(t, permIntDo(t, nlOnlyMgr, http.MethodPost, mustURL(admin.URL_DELETE, deChild.ID)+"?translatable_mixin_locale=DE", url.Values{}),
			"nlOnlyMgr POST delete deChild")

		rrDEDirectMenu := permIntDo(t, nlOnlyMgr, http.MethodGet,
			fmt.Sprintf("%s?%s=%d&translatable_mixin_locale=DE", menuURL, treenode.TreeNodeIDVariableName, deRoot.ID), nil)
		if rrDEDirectMenu.Code != http.StatusForbidden {
			t.Errorf("nlOnlyMgr GET direct DE menu node: expected 403, got %d", rrDEDirectMenu.Code)
		}

		// Switching menu to ?translatable_mixin_locale=DE MUST NOT leak DE roots denied by object-level permission!
		rrDERootMenu := permIntDo(t, nlOnlyMgr, http.MethodGet, menuURL+"?translatable_mixin_locale=DE", nil)
		if rrDERootMenu.Code == http.StatusOK && strings.Contains(rrDERootMenu.Body.String(), "PermInt Elektronik DE") {
			t.Errorf("SECURITY BUG: /menu/?translatable_mixin_locale=DE leaked object-denied DE root category 'PermInt Elektronik DE' to nlOnlyMgr")
		}

		// Verify DE objects remain completely intact in SQLite.
		if cnt, _ := catQS().Filter("ID", deChild.ID).Count(); cnt != 1 {
			t.Fatalf("deChild was deleted despite per-locale denial")
		}
		if cnt, _ := catQS().Filter("Slug", "permint-loc-blocked-de").Count(); cnt != 0 {
			t.Fatalf("child was created under denied DE root")
		}
	})
}

// ---------------------------------------------------------------------------
// 7. Cross-App Privilege Escalation & App Index Leakage
// ---------------------------------------------------------------------------

func TestPermIntegration_CrossAppPrivilegeEscalation(t *testing.T) {
	tester := permIntNewStandardTester()
	tester.Policies["shop_app_index_only"] = &permIntPolicy{
		GlobalPerms: map[string]bool{
			"admin:access_admin":  true,
			"admin:view_app:shop": true,
		},
	}
	permIntUseTester(t, tester)
	roles := permIntNewRoles()
	shopAppIndexOnly := &permIntRoleUser{ID: 5001, Username: "shop_idx_only", Role: "shop_app_index_only", LoggedIn: true, Active: true}

	targetGrp := &users.Group{Name: "PermIntCrossAppGroup", Description: "Protected"}
	if _, err := queries.GetQuerySet(&users.Group{}).ExplicitSave().Create(targetGrp); err != nil {
		t.Fatalf("seed targetGrp: %v", err)
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&users.Group{}).Filter("Name__startswith", "PermIntCrossApp").Delete()
	})

	targetCust := &customers.Customer{
		Email:     drivers.MustParseEmail("permint_crossapp_cust@example.com"),
		FirstName: "CrossApp",
		LastName:  "Customer",
	}
	if _, err := queries.GetQuerySet(&customers.Customer{}).ExplicitSave().Create(targetCust); err != nil {
		t.Fatalf("seed targetCust: %v", err)
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&customers.Customer{}).Filter("Email__icontains", "permint_crossapp").Delete()
	})

	targetDoc := &documents.Document{Title: "PermInt CrossApp Doc", Path: "documents/permint-crossapp.pdf"}
	if _, err := queries.GetQuerySet(&documents.Document{}).ExplicitSave().Create(targetDoc); err != nil {
		t.Fatalf("seed targetDoc: %v", err)
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&documents.Document{}).Filter("ID", targetDoc.ID).Delete()
	})

	t.Run("ShopOnlyAdminCannotEscalateToAuthOrOtherApps", func(t *testing.T) {
		// Verify shopOnlyAdmin HAS full access to shop first.
		permIntAssertAllowed200(t, permIntDo(t, roles.ShopOnlyAdmin, http.MethodGet, admin.AdminSite.Reverse("shop"), nil), "shopOnly GET shop index")
		permIntAssertAllowed200(t, permIntDo(t, roles.ShopOnlyAdmin, http.MethodGet, admin.AdminSite.Reverse("shop:customers"), nil), "shopOnly GET shop customers")

		// Attempt read/write/delete on Auth, Documents, Images, AuditLogs, Pages.
		permIntAssertDenied(t, permIntDo(t, roles.ShopOnlyAdmin, http.MethodGet, admin.AdminSite.Reverse("auth:user"), nil), "shopOnly GET auth:user")
		permIntAssertDenied(t, permIntDo(t, roles.ShopOnlyAdmin, http.MethodGet, admin.AdminSite.Reverse("auth:user:edit", testAdminUsr.ID), nil), "shopOnly GET auth:user:edit")
		permIntAssertDenied(t, permIntDo(t, roles.ShopOnlyAdmin, http.MethodPost, admin.AdminSite.Reverse("auth:groups:add"), url.Values{
			"Name": {"PermIntCrossAppEscalated"}, "Description": {"Bad"},
		}), "shopOnly POST auth:groups:add")
		permIntAssertDenied(t, permIntDo(t, roles.ShopOnlyAdmin, http.MethodPost, admin.AdminSite.Reverse("auth:groups:edit", targetGrp.ID), url.Values{
			"Name": {"Hijacked"}, "Description": {"Bad"},
		}), "shopOnly POST auth:groups:edit")
		permIntAssertDenied(t, permIntDo(t, roles.ShopOnlyAdmin, http.MethodPost, admin.AdminSite.Reverse("auth:groups:delete", targetGrp.ID), url.Values{}),
			"shopOnly POST auth:groups:delete")
		permIntAssertDenied(t, permIntDo(t, roles.ShopOnlyAdmin, http.MethodGet, admin.AdminSite.Reverse("documents:document"), nil), "shopOnly GET documents")
		permIntAssertDenied(t, permIntDo(t, roles.ShopOnlyAdmin, http.MethodPost, admin.AdminSite.Reverse("documents:document:delete", targetDoc.ID), url.Values{}), "shopOnly POST documents delete")
		permIntAssertDenied(t, permIntDo(t, roles.ShopOnlyAdmin, http.MethodGet, admin.AdminSite.Reverse("images:image"), nil), "shopOnly GET images")
		permIntAssertDenied(t, permIntDo(t, roles.ShopOnlyAdmin, http.MethodGet, admin.AdminSite.Reverse("auditlogs"), nil), "shopOnly GET auditlogs")
		permIntAssertDenied(t, permIntDo(t, roles.ShopOnlyAdmin, http.MethodGet, admin.AdminSite.Reverse("pages"), nil), "shopOnly GET pages")

		// Verify DB completely untouched across Auth & Documents.
		if cnt, _ := queries.GetQuerySet(&users.Group{}).Filter("Name", "PermIntCrossAppEscalated").Count(); cnt != 0 {
			t.Fatalf("shopOnlyAdmin created an auth.Group!")
		}
		reloadedGrp, err := queries.GetQuerySet(&users.Group{}).Filter("ID", targetGrp.ID).Get()
		if err != nil || reloadedGrp.Object.Name != "PermIntCrossAppGroup" {
			t.Fatalf("targetGrp mutated or deleted by shopOnlyAdmin: %+v err=%v", reloadedGrp, err)
		}
		if cnt, _ := queries.GetQuerySet(&documents.Document{}).Filter("ID", targetDoc.ID).Count(); cnt != 1 {
			t.Fatalf("targetDoc deleted by shopOnlyAdmin")
		}
	})

	t.Run("AuthOnlyAdminCannotEscalateToShop", func(t *testing.T) {
		permIntAssertAllowed200(t, permIntDo(t, roles.AuthOnlyAdmin, http.MethodGet, admin.AdminSite.Reverse("auth:groups"), nil), "authOnly GET auth:groups")

		catMenuURL, _, _ := admin.AdminSite.ModelURL(&categories.Category{}, treenode.URL_MENU)
		catAddURL, _, _ := admin.AdminSite.ModelURL(&categories.Category{}, admin.URL_ADD)

		permIntAssertDenied(t, permIntDo(t, roles.AuthOnlyAdmin, http.MethodGet, admin.AdminSite.Reverse("shop"), nil), "authOnly GET shop index")
		permIntAssertDenied(t, permIntDo(t, roles.AuthOnlyAdmin, http.MethodGet, admin.AdminSite.Reverse("shop:customers"), nil), "authOnly GET shop:customers")
		permIntAssertDenied(t, permIntDo(t, roles.AuthOnlyAdmin, http.MethodPost, admin.AdminSite.Reverse("shop:customers:add"), url.Values{
			"Email": {"permint_crossapp_bad@example.com"}, "FirstName": {"Bad"}, "LastName": {"Actor"},
		}), "authOnly POST shop:customers:add")
		permIntAssertDenied(t, permIntDo(t, roles.AuthOnlyAdmin, http.MethodPost, admin.AdminSite.Reverse("shop:customers:delete", targetCust.ID), url.Values{}),
			"authOnly POST shop:customers:delete")
		permIntAssertDenied(t, permIntDo(t, roles.AuthOnlyAdmin, http.MethodPost, catAddURL, url.Values{"Name": {"Bad"}, "Slug": {"permint-bad"}}),
			"authOnly POST shop:category:add")
		permIntAssertDenied(t, permIntDo(t, roles.AuthOnlyAdmin, http.MethodGet, catMenuURL, nil), "authOnly GET shop:category:menu")
		permIntAssertDenied(t, permIntDo(t, roles.AuthOnlyAdmin, http.MethodGet, admin.AdminSite.Reverse("shop:products"), nil), "authOnly GET shop:products")
		permIntAssertDenied(t, permIntDo(t, roles.AuthOnlyAdmin, http.MethodGet, admin.AdminSite.Reverse("shop:orders"), nil), "authOnly GET shop:orders")
		permIntAssertDenied(t, permIntDoJSON(t, roles.AuthOnlyAdmin, http.MethodPost, admin.AdminSite.Reverse("shop:api:generate_coupon"), `{"code_format_parts":[]}`),
			"authOnly POST shop:api:generate_coupon")

		// Verify shop tables untouched.
		if cnt, _ := queries.GetQuerySet(&customers.Customer{}).Filter("ID", targetCust.ID).Count(); cnt != 1 {
			t.Fatalf("targetCust deleted by authOnlyAdmin")
		}
		if cnt, _ := queries.GetQuerySet(&customers.Customer{}).Filter("Email", "permint_crossapp_bad@example.com").Count(); cnt != 0 {
			t.Fatalf("customer created by authOnlyAdmin")
		}
	})

	t.Run("AppIndexDoesNotLeakUnauthorizedModels", func(t *testing.T) {
		// shopAppIndexOnly has admin:view_app:shop ONLY, ZERO view_list permissions on shop models.
		rr := permIntDo(t, shopAppIndexOnly, http.MethodGet, admin.AdminSite.Reverse("shop"), nil)
		permIntAssertAllowed200(t, rr, "shopAppIndexOnly GET shop index")
		body := rr.Body.String()
		for _, forbiddenModelLabel := range []string{"Customer", "Coupon", "Product", "Order", "Category"} {
			if strings.Contains(body, forbiddenModelLabel) {
				t.Errorf("SECURITY BUG: shop app index leaked model name %q to user lacking admin:view_list on that model", forbiddenModelLabel)
			}
		}
	})
}

// ---------------------------------------------------------------------------
// 8. Real Session Switching & Real users.PermissionsBackend (SQLite auth DB)
// ---------------------------------------------------------------------------

func TestPermIntegration_SessionUserSwitchingAndRealAuthBackend(t *testing.T) {
	permIntUseSessionMode(t, users.NewPermissionsBackend())
	ctx := t.Context()

	// Seed real SQLite auth users, group, and permissions.
	su := permIntCreateDBUser(t, "permint_sess_su", true, true)
	viewer := permIntCreateDBUser(t, "permint_sess_viewer", true, false)
	regular := permIntCreateDBUser(t, "permint_sess_regular", true, false)
	inactiveAdmin := permIntCreateDBUser(t, "permint_sess_inact", false, true)

	pAccess := permIntEnsureDBPerm(t, "admin:access_admin")
	pViewShop := permIntEnsureDBPerm(t, "admin:view_app:shop")
	pViewList := permIntEnsureDBPerm(t, "admin:view_list")
	pPagesList := permIntEnsureDBPerm(t, "pages:list")

	viewerGrp := &users.Group{Name: "PermIntSessionViewers", Description: "Session test viewers"}
	if _, err := queries.GetQuerySet(&users.Group{}).ExplicitSave().Create(viewerGrp); err != nil {
		t.Fatalf("create viewer group: %v", err)
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&users.UserGroup{}).Filter("GroupID", viewerGrp.ID).Delete()
		_, _ = queries.GetQuerySet(&users.GroupPermission{}).Filter("GroupID", viewerGrp.ID).Delete()
		_, _ = queries.GetQuerySet(&users.Group{}).Filter("ID", viewerGrp.ID).Delete()
		_, _ = queries.GetQuerySet(&customers.Customer{}).Filter("Email__icontains", "permint_sess_").Delete()
	})

	for _, p := range []*users.Permission{pAccess, pViewShop, pViewList, pPagesList} {
		if _, err := viewerGrp.Permissions.Objects().WithContext(ctx).AddTarget(p); err != nil {
			t.Fatalf("add perm %s to viewerGrp: %v", p.Name, err)
		}
	}
	if _, err := viewer.Groups.Objects().WithContext(ctx).AddTarget(viewerGrp); err != nil {
		t.Fatalf("add viewer to viewerGrp: %v", err)
	}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar:       jar,
		Transport: permIntHandlerTransport{handler: runtimeApp.Mux},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	baseURL := "http://127.0.0.1"

	loginAs := func(uid uint64) {
		resp, err := client.Post(fmt.Sprintf("%s/_perm_int/session-login?user_id=%d", baseURL, uid), "", nil)
		if err != nil {
			t.Fatalf("session-login(%d): %v", uid, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("session-login(%d) status=%d", uid, resp.StatusCode)
		}
	}
	logout := func() {
		resp, err := client.Post(baseURL+"/_perm_int/session-logout", "", nil)
		if err != nil {
			t.Fatalf("session-logout: %v", err)
		}
		_ = resp.Body.Close()
	}

	custListURL := admin.AdminSite.Reverse("shop:customers")
	custAddURL := admin.AdminSite.Reverse("shop:customers:add")
	shopIndexURL := admin.AdminSite.Reverse("shop")

	// 1. Before login -> redirected to admin login.
	resp, err := client.Get(baseURL + custListURL)
	if err != nil {
		t.Fatalf("unauth GET: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected redirect before login, got %d", resp.StatusCode)
	}

	// 2. Login as superuser -> can list AND create customer in SQLite.
	loginAs(su.ID)
	resp, err = client.Get(baseURL + custListURL)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("superuser GET customers: status=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()

	resp, err = client.PostForm(baseURL+custAddURL, url.Values{
		"Email":     {"permint_sess_su_cust@example.com"},
		"FirstName": {"SessSU"},
		"LastName":  {"Created"},
	})
	if err != nil {
		t.Fatalf("superuser POST customer: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther && resp.StatusCode != http.StatusFound {
		t.Fatalf("superuser POST customer: expected 302/303, got %d", resp.StatusCode)
	}

	// 3. Switch session on the SAME cookie jar to viewer (group-based permissions).
	// Verify superuser privileges do NOT persist!
	loginAs(viewer.ID)
	resp, err = client.Get(baseURL + shopIndexURL)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("viewer GET shop index via group perms: status=%d err=%v", resp.StatusCode, err)
	}
	_ = resp.Body.Close()

	resp, err = client.Get(baseURL + custListURL)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("viewer GET customers via group perms: status=%d err=%v", resp.StatusCode, err)
	}
	_ = resp.Body.Close()

	resp, err = client.PostForm(baseURL+custAddURL, url.Values{
		"Email":     {"permint_sess_viewer_forged@example.com"},
		"FirstName": {"Viewer"},
		"LastName":  {"Forged"},
	})
	if err != nil {
		t.Fatalf("viewer POST customer: %v", err)
	}
	loc := resp.Header.Get("Location")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, admin.AdminSite.Reverse("relogin")) {
		t.Fatalf("viewer POST customer after session switch: expected 303->relogin, got status=%d Location=%q", resp.StatusCode, loc)
	}
	if cnt, _ := queries.GetQuerySet(&customers.Customer{}).Filter("Email", "permint_sess_viewer_forged@example.com").Count(); cnt != 0 {
		t.Fatalf("viewer created customer after session switch from superuser!")
	}

	// 4. Revoke admin:view_list from viewerGrp in SQLite -> immediately denied on next request!
	if _, err := queries.GetQuerySet(&users.GroupPermission{}).
		Filter("GroupID", viewerGrp.ID).
		Filter("PermissionID", pViewList.ID).
		Delete(); err != nil {
		t.Fatalf("revoke pViewList: %v", err)
	}
	resp, err = client.Get(baseURL + custListURL)
	if err != nil {
		t.Fatalf("viewer GET after revoke: %v", err)
	}
	loc = resp.Header.Get("Location")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, admin.AdminSite.Reverse("relogin")) {
		t.Errorf("expected immediate denial after revoking group perm, got status=%d Location=%q", resp.StatusCode, loc)
	}

	// 5. Switch to regular user -> denied even Admin Home.
	loginAs(regular.ID)
	resp, err = client.Get(baseURL + admin.AdminSite.Reverse("home"))
	if err != nil {
		t.Fatalf("regular GET home: %v", err)
	}
	loc = resp.Header.Get("Location")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, admin.AdminSite.Reverse("relogin")) {
		t.Errorf("regular user GET home: expected 303->relogin, got status=%d Location=%q", resp.StatusCode, loc)
	}

	// 6. Switch to inactive admin (IsAdministrator=true, IsActive=false) -> blocked!
	loginAs(inactiveAdmin.ID)
	resp, err = client.Get(baseURL + admin.AdminSite.Reverse("home"))
	if err != nil {
		t.Fatalf("inactiveAdmin GET home: %v", err)
	}
	loc = resp.Header.Get("Location")
	_ = resp.Body.Close()
	if (resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusSeeOther) ||
		!strings.HasPrefix(loc, admin.AdminSite.Reverse("login")) {
		t.Errorf("inactiveAdmin GET home: expected redirect to login, got status=%d Location=%q", resp.StatusCode, loc)
	}

	// 7. Logout -> subsequent request treated as unauthenticated.
	loginAs(su.ID)
	logout()
	resp, err = client.Get(baseURL + custListURL)
	if err != nil {
		t.Fatalf("post-logout GET: %v", err)
	}
	loc = resp.Header.Get("Location")
	_ = resp.Body.Close()
	if (resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusSeeOther) ||
		!strings.HasPrefix(loc, admin.AdminSite.Reverse("login")) {
		t.Errorf("post-logout GET customers: expected redirect to login, got status=%d Location=%q", resp.StatusCode, loc)
	}
}

// ---------------------------------------------------------------------------
// 9. Real users.PermissionsBackend Cross-App Model Isolation Check
// ---------------------------------------------------------------------------

func TestPermIntegration_RealAuthBackendCrossAppIsolation(t *testing.T) {
	// Tests the REAL production permission stack (contrib/auth users.PermissionsBackend +
	// contrib/admin generic permission strings).
	// A user granted ONLY shop app access ("admin:access_admin", "admin:view_app:shop",
	// "admin:view_list", "admin:edit") without "admin:view_app:auth" attempts to access
	// and edit auth:user (escalating to IsAdministrator=true!).
	permIntUseSessionMode(t, users.NewPermissionsBackend())
	ctx := t.Context()

	shopStaff := permIntCreateDBUser(t, "permint_real_shopstaff", true, false)
	for _, permName := range []string{"admin:access_admin", "admin:view_app:shop", "admin:view_list", "admin:edit"} {
		p := permIntEnsureDBPerm(t, permName)
		if _, err := shopStaff.Permissions.Objects().WithContext(ctx).AddTarget(p); err != nil {
			t.Fatalf("assign %s: %v", permName, err)
		}
	}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar:       jar,
		Transport: permIntHandlerTransport{handler: runtimeApp.Mux},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	baseURL := "http://127.0.0.1"
	resp, err := client.Post(fmt.Sprintf("%s/_perm_int/session-login?user_id=%d", baseURL, shopStaff.ID), "", nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("login shopStaff: resp=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()

	// Accessing auth:user list without admin:view_app:auth MUST be denied in a secure multi-app admin!
	respUserList, err := client.Get(baseURL + admin.AdminSite.Reverse("auth:user"))
	if err != nil {
		t.Fatalf("GET auth:user: %v", err)
	}
	_ = respUserList.Body.Close()
	if respUserList.StatusCode == http.StatusOK {
		t.Errorf("SECURITY BUG (CRITICAL): with real users.PermissionsBackend, granting generic 'admin:view_list' + 'admin:view_app:shop' allows reading 'auth:user' list without 'admin:view_app:auth' because users.Base.checkDatabasePermissions ignores obj and admin views do not scope permissions per app/model")
	}

	// Accessing auth:user:edit on self without auth permissions MUST be denied (otherwise user can set IsAdministrator=true)!
	respSelfEdit, err := client.Get(baseURL + admin.AdminSite.Reverse("auth:user:edit", shopStaff.ID))
	if err != nil {
		t.Fatalf("GET auth:user:edit: %v", err)
	}
	_ = respSelfEdit.Body.Close()
	if respSelfEdit.StatusCode == http.StatusOK {
		t.Errorf("SECURITY BUG (CRITICAL): with real users.PermissionsBackend, granting generic 'admin:edit' for shop allows opening 'auth:user:edit' on own account (full privilege escalation to IsAdministrator=true)")
	}
}

// ---------------------------------------------------------------------------
// 10. Custom Shop Views & UI Link Enforcement (Products, Orders, Coupon API)
// ---------------------------------------------------------------------------

func TestPermIntegration_CustomShopEndpointsAndUILinkPermissions(t *testing.T) {
	tester := permIntNewStandardTester()
	permIntUseTester(t, tester)
	roles := permIntNewRoles()

	// Seed a category + product with the active default locale so ViewProductList (which SelectRelated("Category")) renders the row.
	defaultLoc := trans.DefaultLocale()
	prodCat := &categories.Category{
		Name: "PermInt Product Cat",
		Slug: "permint-prod-cat",
		TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
			Locale: &translations.Locale{LanguageTag: translations.LanguageTag(defaultLoc)},
		},
	}
	if err := treenode.NewTreeQuerySet(&categories.Category{}).WithContext(t.Context()).AddRoots(prodCat); err != nil {
		t.Fatalf("seed product category: %v", err)
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&categories.Category{}).Filter("ID", prodCat.ID).Delete()
	})

	prod := &products.Product{
		Title:    "PermInt Widget",
		Slug:     "permint-widget",
		Category: prodCat,
		Image:    &mediafiles.SimpleStoredObject{Filepath: "products/permint-widget.png"},
		Editor:   &editor.EditorJSBlockData{},
		TranslatableMixin: translations.TranslatableMixin[*products.Product]{
			Locale: &translations.Locale{LanguageTag: translations.LanguageTag(defaultLoc)},
		},
	}
	prod.Instance = prod
	if _, err := queries.GetQuerySet(&products.Product{}).ExplicitSave().Create(prod); err != nil {
		t.Fatalf("seed product: %v", err)
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&products.Product{}).Filter("ID", prod.ID).Delete()
	})

	t.Run("GenerateCouponAPIRequiresCouponsGeneratePerm", func(t *testing.T) {
		genURL := admin.AdminSite.Reverse("shop:api:generate_coupon")
		// generators.CodePartType is uint: CPT_RANDOM=0, CPT_STATIC=1; MIN_CODE_LENGTH=6.
		payload := `{"code_format_parts":[{"type":1,"value":"PERMINT"},{"type":0,"length":6}]}`

		permIntAssertUnauthDenied(t, permIntDoJSON(t, roles.Anonymous, http.MethodPost, genURL, payload), "anon POST generate_coupon")
		permIntAssertDenied(t, permIntDoJSON(t, roles.Regular, http.MethodPost, genURL, payload), "regular POST generate_coupon")
		permIntAssertDenied(t, permIntDoJSON(t, roles.Viewer, http.MethodPost, genURL, payload), "viewer POST generate_coupon")
		permIntAssertDenied(t, permIntDoJSON(t, roles.Editor, http.MethodPost, genURL, payload), "editor POST generate_coupon")

		checkGenerated := func(label string, rr *httptest.ResponseRecorder) {
			permIntAssertAllowed200(t, rr, label)
			var parsed struct {
				StatusCode int `json:"status_code"`
				Data       struct {
					CouponCode string `json:"coupon_code"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &parsed); err != nil {
				t.Fatalf("%s: unmarshal response JSON: %v (body=%q)", label, err, rr.Body.String())
			}
			if !strings.HasPrefix(parsed.Data.CouponCode, "PERMINT") || len(parsed.Data.CouponCode) != len("PERMINT")+6 {
				t.Fatalf("%s: unexpected generated coupon code %q (body=%q)", label, parsed.Data.CouponCode, rr.Body.String())
			}
		}

		checkGenerated("shopOnlyAdmin POST generate_coupon", permIntDoJSON(t, roles.ShopOnlyAdmin, http.MethodPost, genURL, payload))
		checkGenerated("superuser POST generate_coupon", permIntDoJSON(t, roles.Superuser, http.MethodPost, genURL, payload))
	})

	t.Run("ShopOrdersAddRequiresOrdersAddPerm", func(t *testing.T) {
		orderAddURL := admin.AdminSite.Reverse("shop:orders:add")
		permIntAssertUnauthDenied(t, permIntDo(t, roles.Anonymous, http.MethodGet, orderAddURL, nil), "anon GET orders:add")
		permIntAssertDenied(t, permIntDo(t, roles.Viewer, http.MethodGet, orderAddURL, nil), "viewer GET orders:add")
		permIntAssertDenied(t, permIntDo(t, roles.Deleter, http.MethodGet, orderAddURL, nil), "deleter GET orders:add")
		permIntAssertDenied(t, permIntDo(t, roles.AuthOnlyAdmin, http.MethodGet, orderAddURL, nil), "authOnlyAdmin GET orders:add")
		permIntAssertAllowed200(t, permIntDo(t, roles.ShopOnlyAdmin, http.MethodGet, orderAddURL, nil), "shopOnlyAdmin GET orders:add")
	})

	t.Run("ProductListHidesEditAndAddLinksForReadOnlyViewer", func(t *testing.T) {
		rr := permIntDo(t, roles.Viewer, http.MethodGet, admin.AdminSite.Reverse("shop:products"), nil)
		permIntAssertAllowed200(t, rr, "viewer GET shop:products")
		body := rr.Body.String()
		if !strings.Contains(body, "PermInt Widget") {
			t.Fatalf("expected seeded product %q to appear in shop:products list for viewer", "PermInt Widget")
		}
		editURL := admin.AdminSite.Reverse("shop:products:edit", prod.ID)
		if strings.Contains(body, editURL) {
			t.Errorf("SECURITY BUG: shop generic ListViewConfig rendered edit link %q for read-only viewer lacking edit permission", editURL)
		}
		addURL := admin.AdminSite.Reverse("shop:products:add")
		if strings.Contains(body, addURL) {
			t.Errorf("SECURITY BUG: shop ViewProductList rendered Add header action %q for read-only viewer lacking products:add", addURL)
		}
	})

	t.Run("AuthUserListHidesEditLinksForReadOnlyViewer", func(t *testing.T) {
		rr := permIntDo(t, roles.Viewer, http.MethodGet, admin.AdminSite.Reverse("auth:user"), nil)
		permIntAssertAllowed200(t, rr, "viewer GET auth:user")
		editURL := admin.AdminSite.Reverse("auth:user:edit", testAdminUsr.ID)
		if strings.Contains(rr.Body.String(), editURL) {
			t.Errorf("SECURITY BUG: auth:user list rendered edit link %q via Email__Edit LinkColumn for read-only viewer lacking admin:edit", editURL)
		}
	})
}
