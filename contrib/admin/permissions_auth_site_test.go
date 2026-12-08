//go:build test
// +build test

package admin

import (
	"context"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/filters"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
)

// permAuthSiteAccountUser is a file-local model implementing both authentication.User
// and attrs.Definer so footer_menu "Edit Account" permission checks can be tested
// without colliding with global contenttype registrations for TestUser.
type permAuthSiteAccountUser struct {
	ID              int    `attrs:"primary;readonly"`
	Username        string `attrs:"label=Username"`
	LoggedIn        bool
	IsAdministrator bool
}

func (u *permAuthSiteAccountUser) String() string { return u.Username }

func (u *permAuthSiteAccountUser) FieldDefs(c context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*permAuthSiteAccountUser](c, u)
}

func (u *permAuthSiteAccountUser) IsAuthenticated() bool { return u.LoggedIn }
func (u *permAuthSiteAccountUser) IsAdmin() bool         { return u.IsAdministrator }

// permAuthSitePermCall records a single HasPermission or HasObjectPermission invocation.
type permAuthSitePermCall struct {
	IsObject bool
	Obj      any
	Perms    []string
	Path     string
	User     authentication.User
}

// permAuthSiteCustomTester is a strict, recording permissions.PermissionTester.
type permAuthSiteCustomTester struct {
	Calls      []permAuthSitePermCall
	CheckPerm  func(r *http.Request, perms ...string) bool
	CheckObj   func(r *http.Request, obj any, perms ...string) bool
	AllowPerms map[string]bool
}

func permAuthSiteNewCustomTester() *permAuthSiteCustomTester {
	return &permAuthSiteCustomTester{
		AllowPerms: make(map[string]bool),
	}
}

func (p *permAuthSiteCustomTester) HasPermission(r *http.Request, perms ...string) bool {
	p.Calls = append(p.Calls, permAuthSitePermCall{
		IsObject: false,
		Perms:    append([]string(nil), perms...),
		Path:     r.URL.Path,
		User:     authentication.Retrieve(r),
	})
	if p.CheckPerm != nil {
		return p.CheckPerm(r, perms...)
	}
	for _, perm := range perms {
		if !p.AllowPerms[perm] {
			return false
		}
	}
	return true
}

func (p *permAuthSiteCustomTester) HasObjectPermission(r *http.Request, obj any, perms ...string) bool {
	p.Calls = append(p.Calls, permAuthSitePermCall{
		IsObject: true,
		Obj:      obj,
		Perms:    append([]string(nil), perms...),
		Path:     r.URL.Path,
		User:     authentication.Retrieve(r),
	})
	if p.CheckObj != nil {
		return p.CheckObj(r, obj, perms...)
	}
	for _, perm := range perms {
		if !p.AllowPerms[perm] {
			return false
		}
	}
	return true
}

func (p *permAuthSiteCustomTester) ResetCalls() {
	p.Calls = nil
}

// permAuthSiteShowableComp implements components.ShowableComponent gated by a permission check.
type permAuthSiteShowableComp struct {
	perm string
	text string
}

func (c permAuthSiteShowableComp) IsShown(r *http.Request) bool {
	return permissions.HasPermission(r, c.perm)
}

func (c permAuthSiteShowableComp) Render(_ context.Context, w io.Writer) error {
	_, err := io.WriteString(w, c.text)
	return err
}

// permAuthSitePageComp implements AdminPageComponent for home/app component assertions.
type permAuthSitePageComp struct {
	order int
	html  template.HTML
}

func (c permAuthSitePageComp) Ordering() int       { return c.order }
func (c permAuthSitePageComp) HTML() template.HTML { return c.html }
func (c permAuthSitePageComp) Media() media.Media  { return nil }

// permAuthSiteFuncView is a minimal GET view used to assert custom IndexView handlers are not called when denied.
type permAuthSiteFuncView struct {
	views.BaseView
	fn func(http.ResponseWriter, *http.Request)
}

func (v *permAuthSiteFuncView) ServeGET(w http.ResponseWriter, r *http.Request) {
	if v.fn != nil {
		v.fn(w, r)
	}
}

func permAuthSiteWithUser(r *http.Request, u authentication.User) *http.Request {
	if u == nil {
		return r
	}
	return r.WithContext(authentication.ContextWithUser(r.Context(), u))
}

// permAuthSiteCRUDOpts configures a real CRUD model backed by AdminListView,
// AdminCreateView, AdminEditView, AdminDeleteView, and AdminBulkDeleteView.
type permAuthSiteCRUDOpts[T attrs.Definer] struct {
	ListPerms       []string
	CreatePerms     []string
	EditPerms       []string
	DeletePerms     []string
	BulkDeletePerms []string
	ListFields      []string
	FormFields      []string
	Filters         []filters.FilterSpec[T]
	SearchFn        func(*http.Request, *Admin, Model) *searches.SearchOptions
}

func permAuthSiteNewRealCRUDModelConfig[T attrs.Definer](
	opts ModelOptions[T],
	crudOpts permAuthSiteCRUDOpts[T],
) ModelConfig {
	listView := AdminListView[T]{
		BaseAdminView: BaseAdminView[ListableModel[T]]{
			Permissions: crudOpts.ListPerms,
		},
		FieldsView: FieldsView{Fields: crudOpts.ListFields},
		Filters:    crudOpts.Filters,
	}

	opts.BindModel = func(_ *Admin, _ App, base *OptionsModel[T]) (Model, error) {
		m := &testCRUDModel[T]{
			testListModel: &testListModel[T]{
				OptionsModel: base,
				View:         listView,
			},
			SearchFn: crudOpts.SearchFn,
		}
		m.CreateViewFn = func(a *Admin, mdl Model) CreateView {
			return AdminCreateView[T]{
				BaseAdminView: BaseAdminView[CreateableModel]{
					Admin:       a,
					Model:       mdl.(CreateableModel),
					Permissions: crudOpts.CreatePerms,
				},
				FieldsView: FieldsView{Fields: crudOpts.FormFields},
			}
		}
		m.EditViewFn = func(a *Admin, mdl Model) EditView {
			return AdminEditView[T]{
				BaseAdminView: BaseAdminView[EditableModel[T]]{
					Admin:       a,
					Model:       mdl.(EditableModel[T]),
					Permissions: crudOpts.EditPerms,
				},
				FieldsView: FieldsView{Fields: crudOpts.FormFields},
			}
		}
		m.DeleteViewFn = func(a *Admin, mdl Model) DeleteView {
			return AdminDeleteView[T]{
				BaseAdminView: BaseAdminView[DeleteableModel[T]]{
					Admin:       a,
					Model:       mdl.(DeleteableModel[T]),
					Permissions: crudOpts.DeletePerms,
				},
			}
		}
		m.BulkDeleteFn = func(a *Admin, mdl Model) BulkDeleteView {
			return AdminBulkDeleteView[T]{
				BaseAdminView: BaseAdminView[BulkDeleteableModel]{
					Admin:       a,
					Model:       mdl.(BulkDeleteableModel),
					Permissions: crudOpts.BulkDeletePerms,
				},
			}
		}
		return m, nil
	}
	return opts
}

// permAuthSiteNewNilUserEnv builds an isolated Django + Admin app where the authentication
// middleware explicitly returns nil (so authentication.Retrieve(r) == nil).
func permAuthSiteNewNilUserEnv(t *testing.T, adminName, baseURL string) (*django.Application, *Admin) {
	t.Helper()
	resetTestGlobals(t)

	_, db := testdb.Open()
	adm := NewAdmin(adminName, baseURL, Config{
		Dependencies: []string{"messages"},
		HomeView:     HomeView,
		SearchView:   SearchView,
		Authenticate: newMockFormAuth(),
	})

	modelsApp := apps.NewAppConfig("testapp")
	modelsApp.ModelObjects = []attrs.Definer{&TestItem{}, &TestNote{}}

	regApp := apps.NewAppConfig("_perm_auth_site_nil_user_reg")
	regApp.Init = func(django.Settings) error {
		return adm.Register(&Application{
			Name:            "testapp",
			Label:           trans.S("Test App"),
			EnableIndexView: true,
		}, permAuthSiteNewRealCRUDModelConfig[*TestItem](
			ModelOptions[*TestItem]{
				Model:        &TestItem{},
				NameOverride: "item",
				Label:        trans.S("Item"),
				PluralLabel:  trans.S("Items"),
			},
			permAuthSiteCRUDOpts[*TestItem]{
				ListFields: []string{"ID", "Name"},
				FormFields: []string{"Name", "Category"},
				SearchFn: func(r *http.Request, a *Admin, m Model) *searches.SearchOptions {
					return defaultTestSearchOptions(a, m, []string{"ID", "Name"}, searches.NewSearchField("Name__icontains"))
				},
			},
		))
	}

	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_ALLOWED_HOSTS:  []string{"*"},
			django.APPVAR_DISABLE_NOSURF: true,
			django.APPVAR_DEBUG:          true,
			django.APPVAR_DATABASE:       db,
		}),
		django.Apps(session.NewAppConfig, messages.NewAppConfig, modelsApp, regApp, adm),
		django.Flag(django.FlagSkipCmds, django.FlagSkipChecks, django.FlagSkipDepsCheck),
	)
	if err := app.Initialize(); err != nil {
		t.Fatalf("nil-user App.Initialize failed: %v", err)
	}

	app.Mux.Use(authentication.AddUserMiddleware(func(*http.Request) authentication.User {
		return nil
	}))

	tables := quest.Table(t, &TestItem{}, &TestNote{})
	tables.IfNotExists = true
	tables.Create()
	t.Cleanup(tables.Drop)

	return app, adm
}

func permAuthSiteDoReq(h http.Handler, method, target string, form url.Values) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, target, body)
	req.RemoteAddr = "127.0.0.1:12345"
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func permAuthSiteIsUnsafeRedirect(loc string) bool {
	if loc == "" {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(loc))
	if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "data:") {
		return true
	}
	if strings.HasPrefix(loc, "//") || strings.HasPrefix(loc, `/\`) || strings.HasPrefix(loc, `\/`) {
		return true
	}
	parsed, err := url.Parse(loc)
	if err != nil {
		return true
	}
	return parsed.Scheme != "" || parsed.Host != ""
}

func permAuthSiteNewStandardCRUDEnv(t *testing.T, perms permissions.PermissionTester, user authentication.User) *testEnv {
	t.Helper()
	env := newTestEnv(t, "staff", "/staff",
		withUser(user),
		withAdminApp(&Application{
			Name:            "testapp",
			Label:           trans.S("Test App"),
			Description:     trans.S("Test Application"),
			EnableIndexView: true,
		},
			permAuthSiteNewRealCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				permAuthSiteCRUDOpts[*TestItem]{
					ListFields: []string{"ID", "Name", "Category"},
					FormFields: []string{"Name", "Category", "Order", "Active"},
					SearchFn: func(r *http.Request, a *Admin, m Model) *searches.SearchOptions {
						opts := defaultTestSearchOptions(a, m, []string{"ID", "Name"}, searches.NewSearchField("Name__icontains"))
						opts.Order = 1
						return opts
					},
				},
			),
			permAuthSiteNewRealCRUDModelConfig[*TestNote](
				ModelOptions[*TestNote]{
					Model:        &TestNote{},
					NameOverride: "note",
					Label:        trans.S("Note"),
					PluralLabel:  trans.S("Notes"),
				},
				permAuthSiteCRUDOpts[*TestNote]{
					ListFields: []string{"ID", "Title", "Body"},
					FormFields: []string{"Title", "Body"},
					SearchFn: func(r *http.Request, a *Admin, m Model) *searches.SearchOptions {
						opts := defaultTestSearchOptions(a, m, []string{"ID", "Title"}, searches.NewSearchField("Title__icontains"))
						opts.Order = 2
						return opts
					},
				},
			),
		),
	)
	permissions.Tester = perms
	return env
}

// =============================================================================
// 1. Unauthenticated requests across all admin endpoints (anonymous & unauthenticated IsAdmin=true)
// =============================================================================

func TestPermAuthSite_UnauthenticatedAllEndpoints(t *testing.T) {
	perms := newMockPermissionTester(true) // even if permission tester defaults to allow, unauth MUST be blocked
	env := permAuthSiteNewStandardCRUDEnv(t, perms, &TestUser{Username: "anon", LoggedIn: false, IsAdministrator: false})

	item := &TestItem{Name: "Protected Item", Category: "Secret", Order: 1, Active: true}
	seedObjects(t, item)

	type endpoint struct {
		name     string
		method   string
		path     string
		form     url.Values
		wantNext string
	}

	endpoints := []endpoint{
		{"home_get", http.MethodGet, "/staff/", nil, "/staff/"},
		{"app_index_get", http.MethodGet, "/staff/apps/testapp/", nil, "/staff/apps/testapp/"},
		{"model_list_get", http.MethodGet, "/staff/apps/testapp/item/", nil, "/staff/apps/testapp/item/"},
		{"model_add_get", http.MethodGet, "/staff/apps/testapp/item/add/", nil, "/staff/apps/testapp/item/add/"},
		{"model_add_post", http.MethodPost, "/staff/apps/testapp/item/add/", url.Values{"Name": {"Injected"}, "Category": {"X"}}, "/staff/apps/testapp/item/add/"},
		{"model_edit_get", http.MethodGet, fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item.ID), nil, fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item.ID)},
		{"model_edit_post", http.MethodPost, fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item.ID), url.Values{"Name": {"Hacked"}, "Category": {"X"}}, fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item.ID)},
		{"model_delete_get", http.MethodGet, fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item.ID), nil, fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item.ID)},
		{"model_delete_post", http.MethodPost, fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item.ID), url.Values{}, fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item.ID)},
		{"model_bulk_delete_get", http.MethodGet, fmt.Sprintf("/staff/apps/testapp/item/delete/?pk_list=%d", item.ID), nil, "/staff/apps/testapp/item/delete/"},
		{"model_bulk_delete_post", http.MethodPost, fmt.Sprintf("/staff/apps/testapp/item/delete/?pk_list=%d", item.ID), url.Values{}, "/staff/apps/testapp/item/delete/"},
		{"global_search_get", http.MethodGet, "/staff/search/?global-search=Protected", nil, "/staff/search/"},
		{"relogin_get", http.MethodGet, "/staff/relogin/?_next=%2Fstaff%2F", nil, "/staff/"},
		{"logout_get", http.MethodGet, "/staff/logout/", nil, "/staff/login/"},
		{"logout_post", http.MethodPost, "/staff/logout/", url.Values{}, "/staff/login/"},
	}

	users := []struct {
		label string
		user  authentication.User
	}{
		{"anonymous_user", &TestUser{Username: "anon", LoggedIn: false, IsAdministrator: false}},
		{"unauthenticated_is_admin_true", &TestUser{Username: "forged_admin", LoggedIn: false, IsAdministrator: true}},
	}

	for _, uCase := range users {
		t.Run(uCase.label, func(t *testing.T) {
			env.SetUser(uCase.user)
			for _, ep := range endpoints {
				t.Run(ep.name, func(t *testing.T) {
					rec := permAuthSiteDoReq(env.App.Mux, ep.method, ep.path, ep.form)
					if rec.Code != http.StatusFound {
						t.Fatalf("%s %s status = %d, want 302 Found (Location=%q, body=%q)",
							ep.method, ep.path, rec.Code, rec.Header().Get("Location"), rec.Body.String())
					}
					loc := rec.Header().Get("Location")
					wantLoc := "/staff/login/?_next=" + url.QueryEscape(ep.wantNext)
					if loc != wantLoc {
						t.Fatalf("%s %s Location = %q, want %q", ep.method, ep.path, loc, wantLoc)
					}
					if strings.Contains(loc, "/admin/") {
						t.Fatalf("redirect Location %q leaked default /admin/ prefix", loc)
					}
				})
			}
		})
	}

	// Verify none of the unauthenticated POST requests created, modified, or deleted rows in SQLite.
	count, err := queries.GetQuerySet(&TestItem{}).Count()
	if err != nil {
		t.Fatalf("Count TestItem failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("unauthenticated POST mutated DB: expected 1 TestItem, got %d", count)
	}
	reloaded, err := queries.GetQuerySet(&TestItem{}).Filter("ID", item.ID).First()
	if err != nil {
		t.Fatalf("reload TestItem failed: %v", err)
	}
	if reloaded.Object.Name != "Protected Item" {
		t.Fatalf("unauthenticated POST edited TestItem: Name = %q, want %q", reloaded.Object.Name, "Protected Item")
	}
}

func TestPermAuthSite_NilUserInContext(t *testing.T) {
	app, _ := permAuthSiteNewNilUserEnv(t, "staff", "/staff")
	nilItem := &TestItem{Name: "NilUser Protected", Category: "Secret"}
	seedObjects(t, nilItem)

	nilEndpoints := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/staff/"},
		{http.MethodGet, "/staff/apps/testapp/"},
		{http.MethodGet, "/staff/apps/testapp/item/"},
		{http.MethodGet, "/staff/apps/testapp/item/add/"},
		{http.MethodPost, "/staff/apps/testapp/item/add/"},
		{http.MethodGet, fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", nilItem.ID)},
		{http.MethodGet, fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", nilItem.ID)},
		{http.MethodGet, "/staff/search/?global-search=NilUser"},
		{http.MethodGet, "/staff/relogin/"},
		{http.MethodGet, "/staff/logout/"},
		{http.MethodPost, "/staff/logout/"},
	}

	for _, ep := range nilEndpoints {
		rec := permAuthSiteDoReq(app.Mux, ep.method, ep.path, nil)
		if rec.Code != http.StatusFound {
			t.Errorf("nil user %s %s status = %d, want 302 Found (Location=%q)",
				ep.method, ep.path, rec.Code, rec.Header().Get("Location"))
		}
		loc := rec.Header().Get("Location")
		if !strings.HasPrefix(loc, "/staff/login/") {
			t.Errorf("nil user %s %s Location = %q, want prefix /staff/login/", ep.method, ep.path, loc)
		}
	}

	// GET /staff/login/ with nil user must render login page 200 OK without panicking.
	loginRec := permAuthSiteDoReq(app.Mux, http.MethodGet, "/staff/login/", nil)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("nil user GET /staff/login/ status = %d, want 200 OK", loginRec.Code)
	}
}

// =============================================================================
// 2. Open-redirect resistance on _next parameter (login GET/POST, relogin, logout)
// =============================================================================

func TestPermAuthSite_OpenRedirectResistance(t *testing.T) {
	perms := newMockPermissionTester(true)
	env := permAuthSiteNewStandardCRUDEnv(t, perms, &TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true})

	// Safe relative _next paths must still work.
	t.Run("safe_relative_next_allowed", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true})
		rec := env.Get("/staff/login/?_next=" + url.QueryEscape("/staff/apps/testapp/"))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/staff/apps/testapp/" {
			t.Fatalf("safe _next on login GET = (%d, %q), want (303, /staff/apps/testapp/)", rec.Code, rec.Header().Get("Location"))
		}
	})

	maliciousPayloads := []string{
		"https://evil.example/phish",
		"http://evil.example/steal",
		"//evil.example/phish",
		`/\evil.example/phish`,
		"javascript:alert(1)",
	}

	for _, payload := range maliciousPayloads {
		encoded := url.QueryEscape(payload)

		t.Run("authenticated_admin_login_get/"+payload, func(t *testing.T) {
			env.SetUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true})
			rec := env.Get("/staff/login/?_next=" + encoded)
			loc := rec.Header().Get("Location")
			if permAuthSiteIsUnsafeRedirect(loc) {
				t.Errorf("open redirect on GET /staff/login/?_next=%s: redirected to unsafe Location %q (status %d)",
					payload, loc, rec.Code)
			}
		})

		t.Run("login_form_post_success/"+payload, func(t *testing.T) {
			env.FormAuth.CurrentUser = nil
			env.SetUser(&TestUser{LoggedIn: false})
			rec := env.PostForm("/staff/login/?_next="+encoded, url.Values{
				"username": {"admin"},
				"password": {"secret"},
			})
			loc := rec.Header().Get("Location")
			if permAuthSiteIsUnsafeRedirect(loc) {
				t.Errorf("open redirect on POST /staff/login/?_next=%s: redirected to unsafe Location %q (status %d)",
					payload, loc, rec.Code)
			}
		})

		t.Run("superuser_relogin_get/"+payload, func(t *testing.T) {
			env.SetUser(&TestUser{ID: 1, Username: "super", LoggedIn: true, IsAdministrator: true})
			rec := env.Get("/staff/relogin/?_next=" + encoded)
			loc := rec.Header().Get("Location")
			if permAuthSiteIsUnsafeRedirect(loc) {
				t.Errorf("open redirect on GET /staff/relogin/?_next=%s: redirected to unsafe Location %q (status %d)",
					payload, loc, rec.Code)
			}
		})

		t.Run("logout_get/"+payload, func(t *testing.T) {
			env.SetUser(&TestUser{ID: 1, Username: "super", LoggedIn: true, IsAdministrator: true})
			rec := env.Get("/staff/logout/?_next=" + encoded)
			loc := rec.Header().Get("Location")
			if permAuthSiteIsUnsafeRedirect(loc) {
				t.Errorf("open redirect on GET /staff/logout/?_next=%s: redirected to unsafe Location %q (status %d)",
					payload, loc, rec.Code)
			}
		})

		t.Run("logout_post/"+payload, func(t *testing.T) {
			env.SetUser(&TestUser{ID: 1, Username: "super", LoggedIn: true, IsAdministrator: true})
			rec := env.PostForm("/staff/logout/?_next="+encoded, url.Values{})
			loc := rec.Header().Get("Location")
			if permAuthSiteIsUnsafeRedirect(loc) {
				t.Errorf("open redirect on POST /staff/logout/?_next=%s: redirected to unsafe Location %q (status %d)",
					payload, loc, rec.Code)
			}
		})
	}
}

// =============================================================================
// 3. Authenticated non-admin vs staff-zero-perms vs selective perms vs admin-zero-perms vs superuser
// =============================================================================

func TestPermAuthSite_RoleHierarchyAndSelectivePermissions(t *testing.T) {
	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	env := permAuthSiteNewStandardCRUDEnv(t, perms, &TestUser{ID: 10, Username: "regular", LoggedIn: true, IsAdministrator: false})

	item1 := &TestItem{Name: "Item One", Category: "Alpha", Order: 1, Active: true}
	item2 := &TestItem{Name: "Item Two", Category: "Beta", Order: 2, Active: true}
	note1 := &TestNote{Title: "Note One", Body: "Body One"}
	seedObjects(t, item1, item2, note1)

	assertRelogin := func(t *testing.T, rec *httptest.ResponseRecorder, label string) {
		t.Helper()
		if rec.Code != http.StatusSeeOther {
			t.Errorf("%s: status = %d, want 303 SeeOther (Location=%q)", label, rec.Code, rec.Header().Get("Location"))
			return
		}
		if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/staff/relogin/") {
			t.Errorf("%s: Location = %q, want prefix /staff/relogin/", label, loc)
		}
	}

	// A. Authenticated non-admin with zero permissions -> blocked from EVERY admin view.
	t.Run("authenticated_non_admin_zero_perms", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 10, Username: "regular", LoggedIn: true, IsAdministrator: false})
		assertRelogin(t, env.Get("/staff/"), "home")
		assertRelogin(t, env.Get("/staff/apps/testapp/"), "app_index")
		assertRelogin(t, env.Get("/staff/apps/testapp/item/"), "item_list")
		assertRelogin(t, env.Get("/staff/apps/testapp/item/add/"), "item_add_get")
		assertRelogin(t, env.PostForm("/staff/apps/testapp/item/add/", url.Values{"Name": {"Blocked"}}), "item_add_post")
		assertRelogin(t, env.Get(fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item1.ID)), "item_edit_get")
		assertRelogin(t, env.PostForm(fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item1.ID), url.Values{"Name": {"Blocked"}}), "item_edit_post")
		assertRelogin(t, env.Get(fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item1.ID)), "item_delete_get")
		assertRelogin(t, env.PostForm(fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item1.ID), url.Values{}), "item_delete_post")
		assertRelogin(t, env.Get(fmt.Sprintf("/staff/apps/testapp/item/delete/?pk_list=%d", item1.ID)), "item_bulk_delete_get")
		assertRelogin(t, env.Get("/staff/search/?global-search=Item"), "search")
		assertRelogin(t, env.Get("/staff/login/"), "login_redirects_to_relogin")

		reloginRec := env.Get("/staff/relogin/")
		if reloginRec.Code != http.StatusOK {
			t.Fatalf("non-admin GET /staff/relogin/ status = %d, want 200 OK", reloginRec.Code)
		}
	})

	// B. Cross-admin-site permission isolation: "admin:access_admin" must NOT grant access to "staff".
	t.Run("cross_site_permission_isolation", func(t *testing.T) {
		perms.Allowed = map[string]bool{
			"admin:access_admin":     true,
			"admin:view_app:testapp": true,
			"admin:view_list":        true,
			"other:access_admin":     true,
		}
		env.SetUser(&TestUser{ID: 11, Username: "other_staff", LoggedIn: true, IsAdministrator: false})
		assertRelogin(t, env.Get("/staff/"), "other-site access_admin denied on staff home")
		assertRelogin(t, env.Get("/staff/apps/testapp/"), "other-site view_app denied on staff")
		assertRelogin(t, env.Get("/staff/apps/testapp/item/"), "other-site view_list denied on staff")
	})

	// C. Authenticated staff user with ONLY staff:access_admin (zero app/model permissions).
	t.Run("staff_with_only_access_admin", func(t *testing.T) {
		perms.Allowed = map[string]bool{
			"staff:access_admin": true,
		}
		env.SetUser(&TestUser{ID: 12, Username: "staff_minimal", LoggedIn: true, IsAdministrator: false})

		if rec := env.Get("/staff/"); rec.Code != http.StatusOK {
			t.Fatalf("staff with access_admin GET /staff/ status = %d, want 200 OK", rec.Code)
		}
		assertRelogin(t, env.Get("/staff/apps/testapp/"), "app_index")
		assertRelogin(t, env.Get("/staff/apps/testapp/item/"), "item_list")
		assertRelogin(t, env.Get("/staff/apps/testapp/item/add/"), "item_add_get")
		assertRelogin(t, env.PostForm("/staff/apps/testapp/item/add/", url.Values{"Name": {"Nope"}, "Category": {"X"}, "Order": {"9"}}), "item_add_post")
		assertRelogin(t, env.Get(fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item1.ID)), "item_edit_get")
		assertRelogin(t, env.PostForm(fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item1.ID), url.Values{"Name": {"Mutated"}, "Category": {"X"}, "Order": {"9"}}), "item_edit_post")
		assertRelogin(t, env.Get(fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item1.ID)), "item_delete_get")
		assertRelogin(t, env.PostForm(fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item1.ID), url.Values{}), "item_delete_post")
		assertRelogin(t, env.Get(fmt.Sprintf("/staff/apps/testapp/item/delete/?pk_list=%d", item1.ID)), "item_bulk_delete_get")
		assertRelogin(t, env.PostForm(fmt.Sprintf("/staff/apps/testapp/item/delete/?pk_list=%d", item1.ID), url.Values{}), "item_bulk_delete_post")

		// Confirm DB was NOT modified by any denied POST.
		c, _ := queries.GetQuerySet(&TestItem{}).Count()
		if c != 2 {
			t.Fatalf("denied staff POST mutated item count: got %d, want 2", c)
		}
		r1, _ := queries.GetQuerySet(&TestItem{}).Filter("ID", item1.ID).First()
		if r1.Object.Name != "Item One" {
			t.Fatalf("denied staff POST edited item1: Name = %q, want %q", r1.Object.Name, "Item One")
		}
	})

	// D. Selective model & object-level permissions (can view_list TestItem & edit ONLY item1;
	// cannot view TestNote, cannot add, cannot edit item2, cannot delete item1).
	t.Run("selective_model_and_object_permissions", func(t *testing.T) {
		selective := permAuthSiteNewCustomTester()
		selective.CheckPerm = func(r *http.Request, requested ...string) bool {
			for _, p := range requested {
				if p != "staff:access_admin" && p != "staff:view_app:testapp" {
					return false
				}
			}
			return true
		}
		selective.CheckObj = func(r *http.Request, obj any, requested ...string) bool {
			for _, p := range requested {
				switch p {
				case "staff:view_list":
					if _, ok := obj.(*TestItem); !ok {
						return false
					}
				case "staff:edit":
					ti, ok := obj.(*TestItem)
					if !ok || ti.ID != item1.ID {
						return false
					}
				default:
					return false
				}
			}
			return true
		}
		permissions.Tester = selective
		env.SetUser(&TestUser{ID: 13, Username: "selective", LoggedIn: true, IsAdministrator: false})

		if rec := env.Get("/staff/apps/testapp/"); rec.Code != http.StatusOK {
			t.Fatalf("selective app index status = %d, want 200 OK", rec.Code)
		}
		if rec := env.Get("/staff/apps/testapp/item/"); rec.Code != http.StatusOK {
			t.Fatalf("selective TestItem list status = %d, want 200 OK", rec.Code)
		}
		assertRelogin(t, env.Get("/staff/apps/testapp/note/"), "selective TestNote list denied")
		assertRelogin(t, env.Get("/staff/apps/testapp/item/add/"), "selective TestItem add denied")
		if rec := env.Get(fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item1.ID)); rec.Code != http.StatusOK {
			t.Fatalf("selective edit item1 status = %d, want 200 OK", rec.Code)
		}
		assertRelogin(t, env.Get(fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item2.ID)), "selective edit item2 denied")
		assertRelogin(t, env.Get(fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item1.ID)), "selective delete item1 denied")

		// ListView UI must omit Add button and only link item1 (not item2) to edit URL.
		listRec := env.Get("/staff/apps/testapp/item/")
		doc := env.ParseHTML(listRec)
		if doc.Find(`a[href="/staff/apps/testapp/item/add/"]`).Length() != 0 {
			t.Errorf("Add link rendered in ListView despite missing staff:add permission")
		}
		if doc.Find(fmt.Sprintf(`a[href="/staff/apps/testapp/item/edit/%d/"]`, item1.ID)).Length() == 0 {
			t.Errorf("expected edit link for permitted item1 in ListView")
		}
		if doc.Find(fmt.Sprintf(`a[href="/staff/apps/testapp/item/edit/%d/"]`, item2.ID)).Length() != 0 {
			t.Errorf("edit link rendered for forbidden item2 in ListView")
		}
	})

	// E. Admin user (IsAdmin() == true) with strict permission tester denying all permissions.
	t.Run("is_admin_true_with_strict_deny_all_tester", func(t *testing.T) {
		denyAll := newMockPermissionTester(false)
		denyAll.AllowAdmin = false
		permissions.Tester = denyAll
		env.SetUser(&TestUser{ID: 14, Username: "restricted_admin", LoggedIn: true, IsAdministrator: true})

		// authenticatedMiddleware short-circuits IsAdmin() == true, so HomeView succeeds.
		if rec := env.Get("/staff/"); rec.Code != http.StatusOK {
			t.Fatalf("IsAdmin user GET /staff/ status = %d, want 200 OK", rec.Code)
		}
		// Model/app views consult permissions.Tester directly; when Tester denies, access is denied.
		assertRelogin(t, env.Get("/staff/apps/testapp/"), "IsAdmin with deny-all tester denied app index")
		assertRelogin(t, env.Get("/staff/apps/testapp/item/"), "IsAdmin with deny-all tester denied item list")
		assertRelogin(t, env.Get("/staff/apps/testapp/item/add/"), "IsAdmin with deny-all tester denied item add")
		assertRelogin(t, env.Get(fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item1.ID)), "IsAdmin with deny-all tester denied item edit")
		assertRelogin(t, env.Get(fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item1.ID)), "IsAdmin with deny-all tester denied item delete")
	})

	// F. Superuser (IsAdmin() == true) with permissions.Tester == nil (default superuser fallback)
	// and with AllowAdmin == true -> full access across all endpoints.
	t.Run("superuser_all_permissions_and_nil_tester_fallback", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			tester permissions.PermissionTester
		}{
			{"nil_tester_fallback", nil},
			{"allow_admin_tester", newMockPermissionTester(false)}, // AllowAdmin defaults to true
		} {
			t.Run(tc.name, func(t *testing.T) {
				permissions.Tester = tc.tester
				env.SetUser(&TestUser{ID: 1, Username: "super", LoggedIn: true, IsAdministrator: true})
				for _, path := range []string{
					"/staff/",
					"/staff/apps/testapp/",
					"/staff/apps/testapp/item/",
					"/staff/apps/testapp/note/",
					"/staff/apps/testapp/item/add/",
					fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item1.ID),
					fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item1.ID),
					fmt.Sprintf("/staff/apps/testapp/item/delete/?pk_list=%d", item1.ID),
					"/staff/search/?global-search=Item",
				} {
					rec := env.Get(path)
					if rec.Code != http.StatusOK {
						t.Errorf("superuser (%s) GET %s status = %d, want 200 OK", tc.name, path, rec.Code)
					}
				}
			})
		}
	})
}

// =============================================================================
// 4. Permission gates (HasPermission, HasObjectPermission, nil/anon/custom checkers, custom view Permissions)
// =============================================================================

func TestPermAuthSite_PermissionGatesNilTester(t *testing.T) {
	resetTestGlobals(t)
	permissions.Tester = nil

	makeReq := func(u authentication.User) *http.Request {
		return permAuthSiteWithUser(httptest.NewRequest(http.MethodGet, "/staff/", nil), u)
	}

	t.Run("nil_user_and_empty_perms", func(t *testing.T) {
		nilReq := makeReq(nil)
		if permissions.HasPermission(nilReq, "staff:access_admin") {
			t.Errorf("HasPermission(nil user) = true, want false")
		}
		if permissions.HasObjectPermission(nilReq, &TestItem{}, "staff:view_list") {
			t.Errorf("HasObjectPermission(nil user) = true, want false")
		}
		if !permissions.HasPermission(nilReq) || !permissions.HasObjectPermission(nilReq, &TestItem{}) {
			t.Errorf("empty perms slice should return true")
		}
	})

	t.Run("anonymous_and_authenticated_users", func(t *testing.T) {
		anonReq := makeReq(&TestUser{Username: "anon", LoggedIn: false, IsAdministrator: false})
		if permissions.HasPermission(anonReq, "staff:access_admin") {
			t.Errorf("HasPermission(anonymous) = true, want false")
		}
		if permissions.HasObjectPermission(anonReq, &TestItem{}, "staff:view_list") {
			t.Errorf("HasObjectPermission(anonymous) = true, want false")
		}

		nonAdminReq := makeReq(&TestUser{Username: "staff", LoggedIn: true, IsAdministrator: false})
		if permissions.HasPermission(nonAdminReq, "staff:access_admin") {
			t.Errorf("HasPermission(authenticated non-admin) = true, want false")
		}

		adminReq := makeReq(&TestUser{Username: "super", LoggedIn: true, IsAdministrator: true})
		if !permissions.HasPermission(adminReq, "staff:access_admin") {
			t.Errorf("HasPermission(authenticated admin) = false, want true")
		}
		if !permissions.HasObjectPermission(adminReq, &TestItem{}, "staff:view_list") {
			t.Errorf("HasObjectPermission(authenticated admin) = false, want true")
		}
	})

	t.Run("unauthenticated_user_with_is_admin_true_must_be_denied", func(t *testing.T) {
		// Security check: defaultLog in src/permissions/permissions.go checks user.IsAdmin()
		// without verifying user.IsAuthenticated().
		unauthAdminReq := makeReq(&TestUser{Username: "unauth_admin", LoggedIn: false, IsAdministrator: true})
		if permissions.HasPermission(unauthAdminReq, "staff:access_admin") {
			t.Errorf("HasPermission(unauthenticated user with IsAdmin=true) = true, want false (missing IsAuthenticated check)")
		}
		if permissions.HasObjectPermission(unauthAdminReq, &TestItem{}, "staff:edit") {
			t.Errorf("HasObjectPermission(unauthenticated user with IsAdmin=true) = true, want false (missing IsAuthenticated check)")
		}
	})
}

func TestPermAuthSite_CustomTesterExactCalls(t *testing.T) {
	tester := permAuthSiteNewCustomTester()
	tester.AllowPerms = map[string]bool{
		"staff:access_admin":     true,
		"staff:view_app:testapp": true,
		"staff:view_list":        true,
		"staff:add":              true,
		"staff:edit":             true,
		"staff:delete":           true,
	}
	env := permAuthSiteNewStandardCRUDEnv(t, tester, &TestUser{ID: 1, Username: "auditor", LoggedIn: true, IsAdministrator: false})
	item := &TestItem{Name: "Audit Target", Category: "Cat"}
	seedObjects(t, item)

	hasCall := func(isObj bool, perm string, wantObjType reflect.Type) bool {
		for _, c := range tester.Calls {
			if c.IsObject != isObj {
				continue
			}
			for _, p := range c.Perms {
				if p == perm {
					if wantObjType == nil {
						return true
					}
					if c.Obj != nil && reflect.TypeOf(c.Obj) == wantObjType {
						return true
					}
				}
			}
		}
		return false
	}

	tester.ResetCalls()
	if rec := env.Get("/staff/apps/testapp/"); rec.Code != http.StatusOK {
		t.Fatalf("app index status = %d", rec.Code)
	}
	if !hasCall(false, "staff:access_admin", nil) || !hasCall(false, "staff:view_app:testapp", nil) {
		t.Errorf("expected staff:access_admin and staff:view_app:testapp checks; got %+v", tester.Calls)
	}

	tester.ResetCalls()
	if rec := env.Get("/staff/apps/testapp/item/"); rec.Code != http.StatusOK {
		t.Fatalf("list status = %d", rec.Code)
	}
	if !hasCall(true, "staff:view_list", reflect.TypeOf(&TestItem{})) {
		t.Errorf("expected HasObjectPermission(*TestItem, staff:view_list); got %+v", tester.Calls)
	}

	tester.ResetCalls()
	if rec := env.Get("/staff/apps/testapp/item/add/"); rec.Code != http.StatusOK {
		t.Fatalf("add status = %d", rec.Code)
	}
	if !hasCall(true, "staff:add", reflect.TypeOf(&TestItem{})) {
		t.Errorf("expected HasObjectPermission(*TestItem, staff:add); got %+v", tester.Calls)
	}

	tester.ResetCalls()
	if rec := env.Get(fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item.ID)); rec.Code != http.StatusOK {
		t.Fatalf("edit status = %d", rec.Code)
	}
	if !hasCall(true, "staff:edit", reflect.TypeOf(&TestItem{})) {
		t.Errorf("expected HasObjectPermission(*TestItem, staff:edit); got %+v", tester.Calls)
	}

	tester.ResetCalls()
	if rec := env.Get(fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item.ID)); rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d", rec.Code)
	}
	if !hasCall(true, "staff:delete", reflect.TypeOf(&TestItem{})) {
		t.Errorf("expected HasObjectPermission(*TestItem, staff:delete); got %+v", tester.Calls)
	}
}

func TestPermAuthSite_CustomViewPermissionsOverrides(t *testing.T) {
	tester := permAuthSiteNewCustomTester()
	env := newTestEnv(t, "staff", "/staff",
		withUser(&TestUser{ID: 5, Username: "custom_perm_user", LoggedIn: true, IsAdministrator: false}),
		withAdminApp(&Application{
			Name:            "testapp",
			Label:           trans.S("Test App"),
			EnableIndexView: false,
			Routing: func(rt mux.Multiplexer, app App) {
				rt.Get("custom-index/", views.Serve(AdminAppIndexView{
					Admin:       app.(*Application).admin,
					App:         app,
					Permissions: []string{"custom:app_index_perm"},
				}), "custom_index")
			},
		},
			permAuthSiteNewRealCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				permAuthSiteCRUDOpts[*TestItem]{
					ListPerms:       []string{"custom:item_list"},
					CreatePerms:     []string{"custom:item_create"},
					EditPerms:       []string{"custom:item_edit"},
					DeletePerms:     []string{"custom:item_delete"},
					BulkDeletePerms: []string{"custom:item_bulk_delete"},
					ListFields:      []string{"ID", "Name"},
					FormFields:      []string{"Name", "Category"},
				},
			),
		),
	)
	permissions.Tester = tester
	item := &TestItem{Name: "CustomPerm Item", Category: "Cat"}
	seedObjects(t, item)

	// Grant ONLY default admin perms (NOT the custom perms). Every view configured with
	// custom Permissions MUST deny access!
	tester.AllowPerms = map[string]bool{
		"staff:access_admin":     true,
		"staff:view_app:testapp": true,
		"staff:view_list":        true,
		"staff:add":              true,
		"staff:edit":             true,
		"staff:delete":           true,
	}

	t.Run("create_view_enforces_custom_permissions", func(t *testing.T) {
		if rec := env.Get("/staff/apps/testapp/item/add/"); rec.Code != http.StatusSeeOther {
			t.Errorf("AdminCreateView with custom Permissions allowed default staff:add (status %d)", rec.Code)
		}
		tester.AllowPerms["custom:item_create"] = true
		if rec := env.Get("/staff/apps/testapp/item/add/"); rec.Code != http.StatusOK {
			t.Errorf("AdminCreateView denied even with custom:item_create (status %d)", rec.Code)
		}
	})

	t.Run("edit_view_enforces_custom_permissions", func(t *testing.T) {
		if rec := env.Get(fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item.ID)); rec.Code != http.StatusSeeOther {
			t.Errorf("AdminEditView with custom Permissions allowed default staff:edit (status %d)", rec.Code)
		}
		tester.AllowPerms["custom:item_edit"] = true
		if rec := env.Get(fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item.ID)); rec.Code != http.StatusOK {
			t.Errorf("AdminEditView denied even with custom:item_edit (status %d)", rec.Code)
		}
	})

	t.Run("delete_view_enforces_custom_permissions", func(t *testing.T) {
		if rec := env.Get(fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item.ID)); rec.Code != http.StatusSeeOther {
			t.Errorf("AdminDeleteView with custom Permissions allowed default staff:delete (status %d)", rec.Code)
		}
		tester.AllowPerms["custom:item_delete"] = true
		if rec := env.Get(fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item.ID)); rec.Code != http.StatusOK {
			t.Errorf("AdminDeleteView denied even with custom:item_delete (status %d)", rec.Code)
		}
	})

	t.Run("bulk_delete_view_enforces_custom_permissions", func(t *testing.T) {
		if rec := env.Get(fmt.Sprintf("/staff/apps/testapp/item/delete/?pk_list=%d", item.ID)); rec.Code != http.StatusSeeOther {
			t.Errorf("AdminBulkDeleteView with custom Permissions allowed default staff:delete (status %d)", rec.Code)
		}
		tester.AllowPerms["custom:item_bulk_delete"] = true
		if rec := env.Get(fmt.Sprintf("/staff/apps/testapp/item/delete/?pk_list=%d", item.ID)); rec.Code != http.StatusOK {
			t.Errorf("AdminBulkDeleteView denied even with custom:item_bulk_delete (status %d)", rec.Code)
		}
	})

	t.Run("list_view_enforces_custom_permissions", func(t *testing.T) {
		// AdminListView embeds BaseAdminView.Permissions; without custom:item_list it must deny.
		if rec := env.Get("/staff/apps/testapp/item/"); rec.Code != http.StatusSeeOther {
			t.Errorf("AdminListView ignored custom BaseAdminView.Permissions: allowed access without custom:item_list (status %d)", rec.Code)
		}
	})

	t.Run("app_index_view_enforces_custom_permissions", func(t *testing.T) {
		// AdminAppIndexView has Permissions field; without custom:app_index_perm it must deny.
		if rec := env.Get("/staff/apps/testapp/custom-index/"); rec.Code != http.StatusSeeOther {
			t.Errorf("AdminAppIndexView ignored custom Permissions field: allowed access without custom:app_index_perm (status %d)", rec.Code)
		}
	})
}

// =============================================================================
// 5. Home view & App index view: apps/models without view permission hidden in UI AND direct access denied
// =============================================================================

func TestPermAuthSite_HomeSidebarAndVisibility(t *testing.T) {
	tester := permAuthSiteNewCustomTester()
	var customAppHandleCalled bool

	soloApp := &Application{
		Name:            "solo_app",
		Label:           trans.S("Solo Secret App"),
		EnableIndexView: true,
		FullAdminMenu:   false, // single item (EnableIndexView) triggers len(Items)==1 unwrap
	}

	hookOnlyApp := &Application{
		Name:            "hook_app",
		Label:           trans.S("Hook Secret App"),
		EnableIndexView: false,
		FullAdminMenu:   false,
	}

	v1SoloApp := &AppOptions{
		Name:                "v1_solo_app",
		RegisterToAdminMenu: true,
		EnableIndexView:     true,
		FullAdminMenu:       false,
		AppLabel:            trans.S("V1 Solo Secret"),
		MenuLabel:           trans.S("V1 Solo Secret"),
		IndexView: func(adminSite *Admin, app App) views.View {
			return &permAuthSiteFuncView{
				BaseView: views.BaseView{AllowedMethods: []string{http.MethodGet}},
				fn: func(w http.ResponseWriter, r *http.Request) {
					customAppHandleCalled = true
					_, _ = io.WriteString(w, "v1-secret-body")
				},
			}
		},
	}

	env := newTestEnv(t, "staff", "/staff",
		withUser(&TestUser{ID: 20, Username: "scoped_staff", LoggedIn: true, IsAdministrator: false}),
		withOnlyAppModels("alpha_app", &TestItem{}),
		withDjangoAppModels("beta_app", &TestNote{}),
		withExtraApps(
			apps.NewAppConfig("solo_app"),
			apps.NewAppConfig("hook_app"),
			apps.NewAppConfig("v1_solo_app"),
		),
		withAdminApp(&Application{
			Name:            "alpha_app",
			Label:           trans.S("Alpha App"),
			EnableIndexView: true,
			FullAdminMenu:   true,
		},
			permAuthSiteNewRealCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Alpha Item"),
					PluralLabel:  trans.S("Alpha Items"),
				},
				permAuthSiteCRUDOpts[*TestItem]{ListFields: []string{"ID", "Name"}},
			),
		),
		withAdminApp(&Application{
			Name:            "beta_app",
			Label:           trans.S("Beta Secret App"),
			EnableIndexView: true,
			FullAdminMenu:   true,
		},
			permAuthSiteNewRealCRUDModelConfig[*TestNote](
				ModelOptions[*TestNote]{
					Model:        &TestNote{},
					NameOverride: "note",
					Label:        trans.S("Beta Note"),
					PluralLabel:  trans.S("Beta Notes"),
				},
				permAuthSiteCRUDOpts[*TestNote]{ListFields: []string{"ID", "Title"}},
			),
		),
		withAdminApp(soloApp),
		withAdminApp(hookOnlyApp),
		withAdminApp(v1SoloApp),
	)
	permissions.Tester = tester

	HOOK_TPL_APP_MENU.RegisterVariableHook([]string{"hook_app"}, 0, func(a *Admin, r *http.Request, app App) []menu.MenuItem {
		return []menu.MenuItem{
			&menu.Item{
				ItemName: "hook_secret_link",
				Label:    "Hook Secret Link",
				Link:     func() string { return "/staff/apps/hook_app/secret/" },
			},
		}
	})

	HOOK_HOME_COMPONENTS.RegisterHook(0, func(r *http.Request, a *Admin) AdminPageComponent {
		if !permissions.HasObjectPermission(r, &TestItem{}, "staff:view_list") {
			return nil
		}
		return permAuthSitePageComp{order: 1, html: `<div class="perm-widget">Allowed Items Widget</div>`}
	})
	HOOK_HOME_COMPONENTS.RegisterHook(0, func(r *http.Request, a *Admin) AdminPageComponent {
		if !permissions.HasObjectPermission(r, &TestNote{}, "staff:view_list") {
			return nil
		}
		return permAuthSitePageComp{order: 2, html: `<div class="perm-widget">Forbidden Notes Widget</div>`}
	})

	// Grant access_admin + view_app:alpha_app + view_list on TestItem ONLY.
	// Explicitly deny beta_app, solo_app, hook_app, v1_solo_app, and TestNote.
	tester.CheckPerm = func(r *http.Request, perms ...string) bool {
		for _, p := range perms {
			if p != "staff:access_admin" && p != "staff:view_app:alpha_app" {
				return false
			}
		}
		return true
	}
	tester.CheckObj = func(r *http.Request, obj any, perms ...string) bool {
		if _, ok := obj.(*TestItem); ok {
			for _, p := range perms {
				if p == "staff:view_list" {
					return true
				}
			}
		}
		return false
	}

	homeRec := env.Get("/staff/")
	if homeRec.Code != http.StatusOK {
		t.Fatalf("GET /staff/ status = %d, want 200 OK", homeRec.Code)
	}
	homeBody := homeRec.Body.String()
	homeDoc := env.ParseHTML(homeRec)
	sidebarHTML, _ := homeDoc.Find("#sidebar-content").Html()

	t.Run("permitted_app_and_model_visible_in_home_sidebar", func(t *testing.T) {
		if !strings.Contains(sidebarHTML, "Alpha App") || !strings.Contains(sidebarHTML, "/staff/apps/alpha_app/item/") {
			t.Errorf("expected permitted Alpha App & Alpha Item in sidebar; got:\n%s", sidebarHTML)
		}
		if !strings.Contains(homeBody, "Allowed Items Widget") {
			t.Errorf("expected Allowed Items Widget on home page")
		}
	})

	t.Run("forbidden_multi_item_app_and_widget_hidden", func(t *testing.T) {
		if strings.Contains(sidebarHTML, "Beta Secret App") || strings.Contains(sidebarHTML, "/staff/apps/beta_app/") {
			t.Errorf("forbidden Beta Secret App leaked into sidebar:\n%s", sidebarHTML)
		}
		if strings.Contains(homeBody, "Forbidden Notes Widget") {
			t.Errorf("forbidden home component rendered on home page")
		}
	})

	t.Run("forbidden_model_hidden_inside_permitted_app", func(t *testing.T) {
		origCheckPerm := tester.CheckPerm
		tester.CheckPerm = func(r *http.Request, perms ...string) bool {
			for _, p := range perms {
				if p != "staff:access_admin" && p != "staff:view_app:alpha_app" && p != "staff:view_app:beta_app" {
					return false
				}
			}
			return true
		}
		defer func() { tester.CheckPerm = origCheckPerm }()

		rec := env.Get("/staff/")
		doc := env.ParseHTML(rec)
		sb, _ := doc.Find("#sidebar-content").Html()
		if strings.Contains(sb, "/staff/apps/beta_app/note/") {
			t.Errorf("model link /staff/apps/beta_app/note/ rendered in sidebar despite missing view_list permission")
		}
		// Direct access to model list MUST still be denied even though view_app:beta_app is granted.
		directNote := env.Get("/staff/apps/beta_app/note/")
		if directNote.Code != http.StatusSeeOther {
			t.Errorf("direct GET /staff/apps/beta_app/note/ status = %d, want 303 SeeOther", directNote.Code)
		}
	})

	t.Run("forbidden_single_item_app_unwrap_must_not_leak_in_sidebar", func(t *testing.T) {
		// Application.GetMenuItem unwraps len(Items)==1 when !FullAdminMenu, discarding SubmenuItem.Hidden.
		if strings.Contains(sidebarHTML, "Solo Secret App") || strings.Contains(sidebarHTML, "/staff/apps/solo_app/") {
			t.Errorf("forbidden solo_app leaked into sidebar via single-item menu unwrap despite missing staff:view_app:solo_app:\n%s", sidebarHTML)
		}
	})

	t.Run("forbidden_v1_single_item_app_unwrap_must_not_leak_in_sidebar", func(t *testing.T) {
		// AppDefinition.GetMenuItem has the same single-item unwrap discarding Hidden.
		if strings.Contains(sidebarHTML, "V1 Solo Secret") || strings.Contains(sidebarHTML, "/staff/apps/v1_solo_app/") {
			t.Errorf("forbidden v1_solo_app leaked into sidebar via single-item menu unwrap despite missing staff:view_app:v1_solo_app:\n%s", sidebarHTML)
		}
	})

	t.Run("forbidden_hook_only_app_unwrap_must_not_leak_in_sidebar", func(t *testing.T) {
		if strings.Contains(sidebarHTML, "Hook Secret Link") || strings.Contains(sidebarHTML, "/staff/apps/hook_app/secret/") {
			t.Errorf("forbidden hook_app leaked HOOK_TPL_APP_MENU item into sidebar despite missing staff:view_app:hook_app:\n%s", sidebarHTML)
		}
	})

	t.Run("direct_access_to_forbidden_apps_and_custom_handle_denied", func(t *testing.T) {
		for _, p := range []string{"/staff/apps/beta_app/", "/staff/apps/solo_app/", "/staff/apps/v1_solo_app/"} {
			rec := env.Get(p)
			if rec.Code != http.StatusSeeOther {
				t.Errorf("direct GET %s status = %d, want 303 SeeOther", p, rec.Code)
			}
		}
		if customAppHandleCalled {
			t.Errorf("v1_solo_app custom IndexView handler was invoked despite missing view_app permission")
		}
	})
}

func TestPermAuthSite_AppIndexContextModelsFiltering(t *testing.T) {
	idxTester := permAuthSiteNewCustomTester()
	idxTester.CheckPerm = func(r *http.Request, perms ...string) bool {
		for _, p := range perms {
			if p != "staff:access_admin" && p != "staff:view_app:testapp" {
				return false
			}
		}
		return true
	}
	idxTester.CheckObj = func(r *http.Request, obj any, perms ...string) bool {
		_, isItem := obj.(*TestItem)
		return isItem
	}
	idxEnv := permAuthSiteNewStandardCRUDEnv(t, idxTester, &TestUser{ID: 21, Username: "app_viewer", LoggedIn: true, IsAdministrator: false})

	appNode, ok := idxEnv.Admin.apps.Get("testapp")
	if !ok {
		t.Fatal("testapp not found in admin")
	}
	req := permAuthSiteWithUser(
		httptest.NewRequest(http.MethodGet, "/staff/apps/testapp/", nil),
		&TestUser{ID: 21, Username: "app_viewer", LoggedIn: true, IsAdministrator: false},
	)
	bound, err := (AdminAppIndexView{Admin: idxEnv.Admin, App: appNode.app}).Bind(httptest.NewRecorder(), req)
	if err != nil {
		t.Fatalf("AdminAppIndexView.Bind failed: %v", err)
	}
	appCtx, err := bound.(*adminAppIndexView).GetContext(req)
	if err != nil {
		t.Fatalf("adminAppIndexView.GetContext failed: %v", err)
	}
	modelsVal, _ := appCtx.Get("models").([]string)
	for _, name := range modelsVal {
		if name == "Note" || name == "TestNote" {
			t.Errorf("AdminAppIndexView context 'models' leaked forbidden model %q to user lacking staff:view_list on TestNote (models=%v)", name, modelsVal)
		}
	}
}

// =============================================================================
// 6. Global search view permissions (filtering by view_list, direct content_type queries, edit links, unknown ctype)
// =============================================================================

func TestPermAuthSite_GlobalSearchModelPermissions(t *testing.T) {
	tester := permAuthSiteNewCustomTester()
	env := permAuthSiteNewStandardCRUDEnv(t, tester, &TestUser{ID: 30, Username: "searcher", LoggedIn: true, IsAdministrator: false})

	item := &TestItem{Name: "Alpha Secret Item", Category: "Visible"}
	note := &TestNote{Title: "Alpha Secret Note", Body: "Classified"}
	seedObjects(t, item, note)

	itemCType := contenttypes.DefinitionForObject(&TestItem{}).ContentType().ShortTypeName()
	noteCType := contenttypes.DefinitionForObject(&TestNote{}).ContentType().ShortTypeName()

	// A. User has access_admin + view_list ONLY on TestItem (NOT TestNote).
	t.Run("search_filtered_to_permitted_models_only", func(t *testing.T) {
		tester.CheckPerm = func(r *http.Request, perms ...string) bool {
			for _, p := range perms {
				if p != "staff:access_admin" {
					return false
				}
			}
			return true
		}
		tester.CheckObj = func(r *http.Request, obj any, perms ...string) bool {
			if _, ok := obj.(*TestItem); ok {
				for _, p := range perms {
					if p == "staff:view_list" {
						return true
					}
				}
			}
			return false
		}

		// Admin.SearchableModels must exclude TestNote.
		req := permAuthSiteWithUser(
			httptest.NewRequest(http.MethodGet, "/staff/search/", nil),
			&TestUser{ID: 30, Username: "searcher", LoggedIn: true, IsAdministrator: false},
		)
		searchable := env.Admin.SearchableModels(req)
		for _, opts := range searchable {
			if _, isNote := opts.Model.(*TestNote); isNote {
				t.Errorf("Admin.SearchableModels exposed forbidden *TestNote to user without staff:view_list")
			}
		}

		// Search page choices must omit TestNote.
		rec := env.Get("/staff/search/?global-search=Alpha")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /staff/search/ status = %d, want 200 OK", rec.Code)
		}
		doc := env.ParseHTML(rec)
		choicesHTML, _ := doc.Find(".searchable-models__choices").Html()
		if strings.Contains(choicesHTML, noteCType) || strings.Contains(choicesHTML, "Notes") {
			t.Errorf("SearchView exposed forbidden TestNote in model choice tabs:\n%s", choicesHTML)
		}

		// Direct search query against forbidden content_type=TestNote MUST be denied / empty.
		directRec := env.Get(fmt.Sprintf("/staff/search/?global-search=Alpha&content_type=%s", url.QueryEscape(noteCType)))
		if directRec.Code == http.StatusOK && strings.Contains(directRec.Body.String(), "Alpha Secret Note") {
			t.Errorf("direct global search ?content_type=%s leaked forbidden TestNote row 'Alpha Secret Note' (status 200)", noteCType)
		}
	})

	// B. User has access_admin and ZERO view_list permissions on any model.
	t.Run("zero_viewable_models_hides_search_and_denies_results", func(t *testing.T) {
		tester.CheckPerm = func(r *http.Request, perms ...string) bool {
			for _, p := range perms {
				if p != "staff:access_admin" {
					return false
				}
			}
			return true
		}
		tester.CheckObj = func(r *http.Request, obj any, perms ...string) bool {
			return false
		}

		req := permAuthSiteWithUser(
			httptest.NewRequest(http.MethodGet, "/staff/", nil),
			&TestUser{ID: 30, Username: "searcher", LoggedIn: true, IsAdministrator: false},
		)
		searchMenu := &SearchMenuItem{Request: req, Site: env.Admin, Placeholder: "Search..."}
		if searchMenu.IsShown() {
			t.Errorf("SearchMenuItem.IsShown() = true when user has view_list on zero models, want false")
		}

		rec := env.Get("/staff/search/?global-search=Alpha")
		if rec.Code == http.StatusOK && (strings.Contains(rec.Body.String(), "Alpha Secret Item") || strings.Contains(rec.Body.String(), "Alpha Secret Note")) {
			t.Errorf("GET /staff/search/ leaked records to user with zero model view_list permissions")
		}
	})

	// C. Object-level edit granted ONLY on TestItem while global HasPermission("staff:edit") is false.
	t.Run("object_level_edit_permission_in_search_view", func(t *testing.T) {
		tester.CheckPerm = func(r *http.Request, perms ...string) bool {
			for _, p := range perms {
				if p != "staff:access_admin" {
					return false
				}
			}
			return true
		}
		tester.CheckObj = func(r *http.Request, obj any, perms ...string) bool {
			for _, p := range perms {
				if p == "staff:view_list" {
					return true
				}
				if p == "staff:edit" {
					_, isItem := obj.(*TestItem)
					return isItem
				}
			}
			return false
		}

		recItem := env.Get(fmt.Sprintf("/staff/search/?global-search=Alpha&content_type=%s", url.QueryEscape(itemCType)))
		if recItem.Code != http.StatusOK {
			t.Fatalf("search TestItem status = %d", recItem.Code)
		}
		docItem := env.ParseHTML(recItem)
		if docItem.Find(`#list_root a[href^="/staff/apps/testapp/item/edit/"]`).Length() == 0 {
			t.Errorf("SearchView omitted edit links for TestItem despite object-level staff:edit permission (HasEditPermission checks global HasPermission instead of HasObjectPermission)")
		}
	})
}

func TestPermAuthSite_GlobalSearchAllowEditBypass(t *testing.T) {
	denyEditEnv := newTestEnv(t, "staff", "/staff",
		withUser(&TestUser{ID: 31, Username: "no_edit_model", LoggedIn: true, IsAdministrator: false}),
		withPermissions(newMockPermissionTester(true)),
		withAdminApp(&Application{Name: "testapp", Label: trans.S("Test App")},
			permAuthSiteNewRealCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
				permAuthSiteCRUDOpts[*TestItem]{
					SearchFn: func(r *http.Request, a *Admin, m Model) *searches.SearchOptions {
						opts := defaultTestSearchOptions(a, m, []string{"ID", "Name"}, searches.NewSearchField("Name__icontains"))
						opts.AllowEdit = func(*http.Request) bool { return false }
						return opts
					},
				},
			),
		),
	)
	seedObjects(t, &TestItem{Name: "Alpha Locked Item", Category: "Locked"})

	recLocked := denyEditEnv.Get("/staff/search/?global-search=Alpha")
	if recLocked.Code != http.StatusOK {
		t.Fatalf("search locked item status = %d", recLocked.Code)
	}
	docLocked := denyEditEnv.ParseHTML(recLocked)
	if docLocked.Find(`#list_root a[href^="/staff/apps/testapp/item/edit/"]`).Length() != 0 {
		t.Errorf("SearchView rendered edit link even though SearchOptions.AllowEdit returned false (bypassed by `|| GetEditLink != nil` in searches/views.go)")
	}
}

func TestPermAuthSite_GlobalSearchUnknownAndNonSearchableContentType(t *testing.T) {
	noSearchEnv := newTestEnv(t, "staff", "/staff",
		withUser(&TestUser{ID: 1, Username: "super", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withAdminApp(&Application{Name: "testapp", Label: trans.S("Test App")},
			permAuthSiteNewRealCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
				permAuthSiteCRUDOpts[*TestItem]{
					SearchFn: func(r *http.Request, a *Admin, m Model) *searches.SearchOptions {
						return defaultTestSearchOptions(a, m, []string{"ID", "Name"}, searches.NewSearchField("Name__icontains"))
					},
				},
			),
			// TestNote intentionally has nil SearchFn (not searchable).
			newTestListModelConfig[*TestNote](
				ModelOptions[*TestNote]{Model: &TestNote{}, NameOverride: "note"},
				AdminListView[*TestNote]{},
			),
		),
	)
	noteCType := contenttypes.DefinitionForObject(&TestNote{}).ContentType().ShortTypeName()

	for _, tc := range []struct {
		name  string
		ctype string
	}{
		{"unknown_ctype", "nonexistent.GhostModel"},
		{"non_searchable_registered_model", noteCType},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := noSearchEnv.Get("/staff/search/?global-search=Alpha&content_type=" + url.QueryEscape(tc.ctype))
			if rec.Code == http.StatusInternalServerError {
				t.Errorf("GET /staff/search/?content_type=%s panicked / returned 500 Internal Server Error", tc.ctype)
			}
		})
	}
}

// =============================================================================
// 7. Sidepanels, navigation menu items & template helper functions respecting permissions
// =============================================================================

func TestPermAuthSite_SidePanelsAndHeaderComponents(t *testing.T) {
	t.Run("sidepanel_filters_respect_permissions", func(t *testing.T) {
		resetTestGlobals(t)
		tester := permAuthSiteNewCustomTester()
		permissions.Tester = tester

		req := permAuthSiteWithUser(
			httptest.NewRequest(http.MethodGet, "/staff/apps/testapp/item/", nil),
			&TestUser{ID: 40, Username: "panel_user", LoggedIn: true, IsAdministrator: false},
		)

		panel := SidePanelFilters(req, nil, nil, func(p *menu.BaseSidePanel, r *http.Request) bool {
			return !permissions.HasPermission(r, "staff:use_filters")
		})
		panels := &menu.SidePanels{Panels: []menu.SidePanel{panel}}

		// Without staff:use_filters -> hidden.
		if panel.IsShown() {
			t.Fatalf("SidePanelFilters.IsShown() = true without staff:use_filters, want false")
		}
		if panels.HasPanels() {
			t.Fatalf("SidePanels.HasPanels() = true when all panels are hidden, want false")
		}

		// Grant staff:use_filters -> visible.
		tester.AllowPerms["staff:use_filters"] = true
		if !panel.IsShown() {
			t.Fatalf("SidePanelFilters.IsShown() = false with staff:use_filters, want true")
		}
		if !panels.HasPanels() {
			t.Fatalf("SidePanels.HasPanels() = false with visible panel, want true")
		}
	})

	t.Run("page_header_components_permission_gating", func(t *testing.T) {
		resetTestGlobals(t)
		tester := permAuthSiteNewCustomTester()
		tester.AllowPerms["staff:action_allowed"] = true
		permissions.Tester = tester

		req := permAuthSiteWithUser(
			httptest.NewRequest(http.MethodGet, "/staff/", nil),
			&TestUser{ID: 41, Username: "hdr_user", LoggedIn: true, IsAdministrator: false},
		)

		adm := NewAdmin("staff", "/staff")
		c := adm.NewContext(req, nil)
		c.SetPage(PageOptions{})
		c.Page.HeaderActions = append(c.Page.HeaderActions,
			permAuthSiteShowableComp{perm: "staff:action_allowed", text: "ALLOWED_ACTION"},
			permAuthSiteShowableComp{perm: "staff:action_denied", text: "DENIED_ACTION"},
		)
		comps := c.Page.GetHeaderComponents()
		if len(comps) != 1 {
			t.Fatalf("GetHeaderComponents() returned %d components, want 1", len(comps))
		}
		var sb strings.Builder
		if err := comps[0].Render(t.Context(), &sb); err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		if sb.String() != "ALLOWED_ACTION" {
			t.Fatalf("rendered header component = %q, want ALLOWED_ACTION", sb.String())
		}
	})
}

func TestPermAuthSite_TemplateHelpersMenuAndFooterMenu(t *testing.T) {
	tester := permAuthSiteNewCustomTester()
	env := newTestEnv(t, "portal", "/portal",
		withUser(&permAuthSiteAccountUser{ID: 7, Username: "alice", LoggedIn: true, IsAdministrator: false}),
		withDjangoAppModels("accounts", &permAuthSiteAccountUser{}),
		withAdminApp(&Application{
			Name:            "accounts",
			Label:           trans.S("Accounts"),
			EnableIndexView: true,
			FullAdminMenu:   true,
		},
			permAuthSiteNewRealCRUDModelConfig[*permAuthSiteAccountUser](
				ModelOptions[*permAuthSiteAccountUser]{
					Model:        &permAuthSiteAccountUser{},
					NameOverride: "account_user",
					Label:        trans.S("Account User"),
					PluralLabel:  trans.S("Account Users"),
				},
				permAuthSiteCRUDOpts[*permAuthSiteAccountUser]{
					ListFields: []string{"ID", "Username"},
					FormFields: []string{"Username"},
				},
			),
		),
		withAdminApp(&Application{
			Name:            "testapp",
			Label:           trans.S("Test App"),
			EnableIndexView: true,
			FullAdminMenu:   true,
		},
			permAuthSiteNewRealCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				permAuthSiteCRUDOpts[*TestItem]{ListFields: []string{"ID", "Name"}},
			),
			permAuthSiteNewRealCRUDModelConfig[*TestNote](
				ModelOptions[*TestNote]{
					Model:        &TestNote{},
					NameOverride: "excluded_note",
					Label:        trans.S("Excluded Note"),
					Menu:         ModelMenuOptions{Exclude: true},
				},
				permAuthSiteCRUDOpts[*TestNote]{ListFields: []string{"ID", "Title"}},
			),
		),
	)
	permissions.Tester = tester

	funcs := env.Admin.Templates().Funcs
	adminPermFn := funcs["admin_perm"].(func(string) string)
	menuFn := funcs["menu"].(func(*http.Request) template.HTML)
	footerMenuFn := funcs["footer_menu"].(func(*http.Request) template.HTML)

	t.Run("admin_perm_and_authenticated_menu_filtering", func(t *testing.T) {
		if got := adminPermFn("view_list"); got != "portal:view_list" {
			t.Fatalf("admin_perm(view_list) = %q, want portal:view_list", got)
		}

		tester.CheckPerm = func(r *http.Request, perms ...string) bool {
			for _, p := range perms {
				if p != "portal:access_admin" && p != "portal:view_app:testapp" {
					return false
				}
			}
			return true
		}
		tester.CheckObj = func(r *http.Request, obj any, perms ...string) bool {
			_, isItem := obj.(*TestItem)
			if !isItem {
				return false
			}
			for _, p := range perms {
				if p != "portal:view_list" {
					return false
				}
			}
			return true
		}

		alice := &permAuthSiteAccountUser{ID: 7, Username: "alice", LoggedIn: true, IsAdministrator: false}
		req := permAuthSiteWithUser(httptest.NewRequest(http.MethodGet, "/portal/", nil), alice)

		menuHTML := string(menuFn(req))
		if !strings.Contains(menuHTML, "/portal/apps/testapp/item/") {
			t.Errorf("menu helper missing permitted /portal/apps/testapp/item/:\n%s", menuHTML)
		}
		if strings.Contains(menuHTML, "excluded_note") || strings.Contains(menuHTML, "Excluded Note") {
			t.Errorf("menu helper rendered excluded model:\n%s", menuHTML)
		}
		if strings.Contains(menuHTML, "/portal/apps/accounts/") {
			t.Errorf("menu helper leaked forbidden accounts app:\n%s", menuHTML)
		}

		// Footer menu WITHOUT portal:edit must hide "Edit Account" but show Logout.
		footerDenied := string(footerMenuFn(req))
		if strings.Contains(footerDenied, "Edit Account") || strings.Contains(footerDenied, "/portal/apps/accounts/account_user/edit/7/") {
			t.Errorf("footer_menu showed Edit Account despite missing portal:edit permission:\n%s", footerDenied)
		}
		if !strings.Contains(footerDenied, "/portal/logout/") {
			t.Errorf("footer_menu missing /portal/logout/ link:\n%s", footerDenied)
		}

		// Grant portal:edit on alice -> footer_menu shows "Edit Account".
		tester.CheckObj = func(r *http.Request, obj any, perms ...string) bool {
			u, ok := obj.(*permAuthSiteAccountUser)
			if !ok || u.ID != 7 {
				return false
			}
			for _, p := range perms {
				if p != "portal:edit" {
					return false
				}
			}
			return true
		}
		footerAllowed := string(footerMenuFn(req))
		if !strings.Contains(footerAllowed, "Edit Account") || !strings.Contains(footerAllowed, "/portal/apps/accounts/account_user/edit/7/") {
			t.Errorf("footer_menu missing Edit Account link when portal:edit is granted:\n%s", footerAllowed)
		}
	})

	t.Run("footer_menu_hides_edit_account_for_unauthenticated_user", func(t *testing.T) {
		// Unauthenticated user (LoggedIn == false) must NEVER get "Edit Account" in footer_menu,
		// even if permissions.Tester allows everything or IsAdmin is true.
		permissions.Tester = newMockPermissionTester(true)
		unauthReq := permAuthSiteWithUser(
			httptest.NewRequest(http.MethodGet, "/portal/", nil),
			&permAuthSiteAccountUser{ID: 7, Username: "anon", LoggedIn: false, IsAdministrator: true},
		)
		footerUnauth := string(footerMenuFn(unauthReq))
		if strings.Contains(footerUnauth, "Edit Account") {
			t.Errorf("footer_menu showed Edit Account for unauthenticated user (LoggedIn=false):\n%s", footerUnauth)
		}
	})
}

// =============================================================================
// 8. Edge cases: wrong HTTP methods, trailing slashes, unknown app/model names & existence oracles (info leaks)
// =============================================================================

func TestPermAuthSite_EdgeCasesMethodsTrailingSlashesAndInfoLeaks(t *testing.T) {
	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	env := permAuthSiteNewStandardCRUDEnv(t, perms, &TestUser{Username: "anon", LoggedIn: false, IsAdministrator: false})

	item := &TestItem{Name: "Oracle Item", Category: "Secret"}
	seedObjects(t, item)

	// A. Wrong HTTP methods when unauthenticated or non-admin without access_admin
	// MUST be rejected by auth (302 login / 303 relogin / 401 / 403), NOT 405 Method Not Allowed or 404
	// which would allow route/method enumeration.
	t.Run("wrong_methods_unauthenticated_no_route_enumeration", func(t *testing.T) {
		env.SetUser(&TestUser{Username: "anon", LoggedIn: false, IsAdministrator: false})
		cases := []struct {
			method string
			path   string
		}{
			{http.MethodPost, "/staff/"},
			{http.MethodDelete, "/staff/"},
			{http.MethodPut, "/staff/search/"},
			{http.MethodPost, "/staff/search/"},
			{http.MethodDelete, "/staff/apps/testapp/"},
			{http.MethodPut, "/staff/apps/testapp/item/add/"},
			{http.MethodDelete, fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item.ID)},
			{http.MethodPatch, fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item.ID)},
		}
		for _, tc := range cases {
			t.Run(tc.method+"_"+tc.path, func(t *testing.T) {
				rec := permAuthSiteDoReq(env.App.Mux, tc.method, tc.path, nil)
				if rec.Code != http.StatusFound && rec.Code != http.StatusUnauthorized {
					t.Errorf("unauthenticated %s %s returned %d (Location=%q), want 302/401 instead of leaking route/method info",
						tc.method, tc.path, rec.Code, rec.Header().Get("Location"))
				}
			})
		}
	})

	t.Run("wrong_methods_non_admin_without_access_admin", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 50, Username: "nonadmin", LoggedIn: true, IsAdministrator: false})
		perms.Allowed = map[string]bool{}
		cases := []struct {
			method string
			path   string
		}{
			{http.MethodPost, "/staff/"},
			{http.MethodDelete, "/staff/"},
			{http.MethodPost, "/staff/search/"},
			{http.MethodPut, "/staff/apps/testapp/item/add/"},
			{http.MethodDelete, fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item.ID)},
		}
		for _, tc := range cases {
			t.Run(tc.method+"_"+tc.path, func(t *testing.T) {
				rec := permAuthSiteDoReq(env.App.Mux, tc.method, tc.path, nil)
				if rec.Code != http.StatusSeeOther && rec.Code != http.StatusForbidden {
					t.Errorf("non-admin %s %s returned %d (Location=%q), want 303/403 instead of leaking route/method info",
						tc.method, tc.path, rec.Code, rec.Header().Get("Location"))
				}
			})
		}
	})

	t.Run("wrong_methods_authenticated_superuser_rejected_not_200", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 1, Username: "super", LoggedIn: true, IsAdministrator: true})
		perms.AllowAdmin = true
		defer func() { perms.AllowAdmin = false }()

		cases := []struct {
			method string
			path   string
		}{
			{http.MethodPost, "/staff/"},
			{http.MethodPost, "/staff/search/"},
			{http.MethodPost, "/staff/apps/testapp/"},
			{http.MethodDelete, "/staff/apps/testapp/item/add/"},
		}
		for _, tc := range cases {
			t.Run(tc.method+"_"+tc.path, func(t *testing.T) {
				rec := permAuthSiteDoReq(env.App.Mux, tc.method, tc.path, nil)
				if rec.Code == http.StatusOK {
					t.Errorf("wrong method %s %s unexpectedly returned 200 OK (AdminAppIndexView does not implement MethodsView on outer BindableView)", tc.method, tc.path)
				}
			})
		}
	})

	// B. Missing trailing slashes must NEVER bypass authentication or permission checks.
	t.Run("missing_trailing_slashes_never_bypass_auth", func(t *testing.T) {
		paths := []string{
			"/staff",
			"/staff/search",
			"/staff/apps/testapp",
			"/staff/apps/testapp/item",
			"/staff/apps/testapp/item/add",
			fmt.Sprintf("/staff/apps/testapp/item/edit/%d", item.ID),
			fmt.Sprintf("/staff/apps/testapp/item/delete/%d", item.ID),
		}

		// Unauthenticated
		env.SetUser(&TestUser{Username: "anon", LoggedIn: false, IsAdministrator: false})
		for _, p := range paths {
			rec := env.Get(p)
			if rec.Code == http.StatusOK {
				t.Errorf("unauthenticated GET %s without trailing slash bypassed auth (200 OK)", p)
			}
		}

		// Authenticated non-admin without access_admin
		env.SetUser(&TestUser{ID: 51, Username: "no_access", LoggedIn: true, IsAdministrator: false})
		perms.Allowed = map[string]bool{}
		for _, p := range paths {
			rec := env.Get(p)
			if rec.Code == http.StatusOK {
				t.Errorf("non-admin GET %s without trailing slash bypassed permission check (200 OK)", p)
			}
		}
	})

	// C. Unknown app/model names combined with missing permissions MUST NOT leak app/model existence.
	t.Run("unknown_app_and_model_no_enumeration_leak", func(t *testing.T) {
		unknownPaths := []string{
			"/staff/apps/nonexistent_app/",
			"/staff/apps/testapp/nonexistent_model/",
			"/staff/apps/nonexistent_app/nonexistent_model/",
			"/staff/apps/nonexistent_app/nonexistent_model/add/",
		}

		// Unauthenticated: existing forbidden paths return 302 -> login; unknown paths should NOT return 404.
		env.SetUser(&TestUser{Username: "anon", LoggedIn: false, IsAdministrator: false})
		for _, p := range unknownPaths {
			t.Run("unauth:"+p, func(t *testing.T) {
				rec := env.Get(p)
				if rec.Code != http.StatusFound {
					t.Errorf("unauthenticated GET %s returned %d instead of 302 login redirect (allows app/model enumeration vs 302 on valid routes)",
						p, rec.Code)
				}
			})
		}

		// Authenticated non-admin without access_admin: should get 303 relogin, NOT 404.
		env.SetUser(&TestUser{ID: 52, Username: "nonadmin", LoggedIn: true, IsAdministrator: false})
		perms.Allowed = map[string]bool{}
		for _, p := range unknownPaths {
			t.Run("nonadmin:"+p, func(t *testing.T) {
				rec := env.Get(p)
				if rec.Code != http.StatusSeeOther {
					t.Errorf("non-admin GET %s returned %d instead of 303 relogin redirect (allows app/model enumeration)",
						p, rec.Code)
				}
			})
		}
	})

	// D. Record existence oracle (IDOR info leak) on EditView, DeleteView, BulkDeleteView:
	// A staff user with ONLY staff:access_admin (NO edit/delete permission) MUST receive
	// the same permission-denied response for existing and non-existent primary keys.
	t.Run("edit_delete_bulk_delete_no_pk_existence_oracle_without_permission", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 53, Username: "staff_no_crud", LoggedIn: true, IsAdministrator: false})
		perms.Allowed = map[string]bool{
			"staff:access_admin": true,
		}

		oraclePairs := []struct {
			name        string
			method      string
			existingURL string
			missingURL  string
		}{
			{
				name:        "edit_get",
				method:      http.MethodGet,
				existingURL: fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item.ID),
				missingURL:  "/staff/apps/testapp/item/edit/999999/",
			},
			{
				name:        "edit_post",
				method:      http.MethodPost,
				existingURL: fmt.Sprintf("/staff/apps/testapp/item/edit/%d/", item.ID),
				missingURL:  "/staff/apps/testapp/item/edit/999999/",
			},
			{
				name:        "delete_get",
				method:      http.MethodGet,
				existingURL: fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item.ID),
				missingURL:  "/staff/apps/testapp/item/delete/999999/",
			},
			{
				name:        "delete_post",
				method:      http.MethodPost,
				existingURL: fmt.Sprintf("/staff/apps/testapp/item/delete/%d/", item.ID),
				missingURL:  "/staff/apps/testapp/item/delete/999999/",
			},
			{
				name:        "bulk_delete_get",
				method:      http.MethodGet,
				existingURL: fmt.Sprintf("/staff/apps/testapp/item/delete/?pk_list=%d", item.ID),
				missingURL:  "/staff/apps/testapp/item/delete/?pk_list=999999",
			},
			{
				name:        "bulk_delete_post",
				method:      http.MethodPost,
				existingURL: fmt.Sprintf("/staff/apps/testapp/item/delete/?pk_list=%d", item.ID),
				missingURL:  "/staff/apps/testapp/item/delete/?pk_list=999999",
			},
		}

		for _, tc := range oraclePairs {
			t.Run(tc.name, func(t *testing.T) {
				recExist := permAuthSiteDoReq(env.App.Mux, tc.method, tc.existingURL, nil)
				recMissing := permAuthSiteDoReq(env.App.Mux, tc.method, tc.missingURL, nil)

				if recExist.Code != http.StatusSeeOther {
					t.Errorf("existing PK %s %s status = %d, want 303 SeeOther", tc.method, tc.existingURL, recExist.Code)
				}
				if recMissing.Code != recExist.Code {
					t.Errorf("existence oracle on %s: existing PK returned %d (%q) while missing PK returned %d (%q); permission check must happen before DB existence lookup",
						tc.name, recExist.Code, recExist.Header().Get("Location"), recMissing.Code, recMissing.Header().Get("Location"))
				}
			})
		}
	})
}
