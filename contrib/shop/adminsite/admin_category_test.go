//go:build test
// +build test

package adminsite_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin"
	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	"github.com/Nigel2392/go-django/contrib/chooser"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/contrib/shop/adminsite"
	"github.com/Nigel2392/go-django/contrib/shop/models/categories"
	"github.com/Nigel2392/go-django/contrib/translations"
	"github.com/Nigel2392/go-django/contrib/treenode"
	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/PuerkitoBio/goquery"
	"github.com/biter777/countries"
)

type testCategoryUser struct {
	ID              int `attrs:"primary;readonly"`
	Username        string
	LoggedIn        bool
	IsAdministrator bool
}

func (u *testCategoryUser) String() string { return u.Username }
func (u *testCategoryUser) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*testCategoryUser](ctx, u)
}
func (u *testCategoryUser) IsAuthenticated() bool { return u.LoggedIn }
func (u *testCategoryUser) IsAdmin() bool         { return u.IsAdministrator }

type testCategoryAuth struct{}

func (*testCategoryAuth) HandleLogin(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "login-page")
}
func (*testCategoryAuth) Logout(*http.Request) error { return nil }

type testPermTester struct {
	DefaultAllow bool
	AllowAdmin   bool
	Allowed      map[string]bool
	ObjectCheck  func(r *http.Request, obj any, perm string) (handled bool, allow bool)
}

func newTestPermTester(defaultAllow bool) *testPermTester {
	return &testPermTester{
		DefaultAllow: defaultAllow,
		AllowAdmin:   true,
		Allowed:      make(map[string]bool),
	}
}

func (p *testPermTester) HasPermission(r *http.Request, perms ...string) bool {
	if p.AllowAdmin {
		if u := authentication.Retrieve(r); u != nil && u.IsAdmin() {
			return true
		}
	}
	for _, perm := range perms {
		if v, ok := p.Allowed[perm]; ok {
			if !v {
				return false
			}
			continue
		}
		if !p.DefaultAllow {
			return false
		}
	}
	return true
}

func (p *testPermTester) HasObjectPermission(r *http.Request, obj any, perms ...string) bool {
	if p.ObjectCheck != nil {
		for _, perm := range perms {
			if handled, allow := p.ObjectCheck(r, obj, perm); handled {
				if !allow {
					return false
				}
				continue
			}
			if !p.HasPermission(r, perm) {
				return false
			}
		}
		return true
	}
	return p.HasPermission(r, perms...)
}

var (
	initCategoryTestOnce sync.Once
	origFirstRenderSig   signals.Signal[*tpl.TemplateRenderer]
)

func resetTestGlobals(t *testing.T) {
	t.Helper()
	initCategoryTestOnce.Do(func() {
		origFirstRenderSig = tpl.Global.FirstRender()
		autherrors.RegisterHook("nonexistent-fallback")
	})

	prevPerms := permissions.Tester
	django.Global = nil
	resetTpl := func() {
		r := tpl.NewRenderer()
		tpl.Global = r
		if origFirstRenderSig != nil {
			_, _ = r.FirstRender().Listen(context.Background(), func(ctx context.Context, _ signals.Signal[*tpl.TemplateRenderer], tr *tpl.TemplateRenderer) error {
				return origFirstRenderSig.Send(ctx, tr)
			})
		}
	}
	resetTpl()
	if dbtype.IsLocked() {
		dbtype.TYPES.Unlock()
	}

	t.Cleanup(func() {
		permissions.Tester = prevPerms
		django.Global = nil
		resetTpl()
		if dbtype.IsLocked() {
			dbtype.TYPES.Unlock()
		}
	})
}

type categoryTestEnv struct {
	t     *testing.T
	App   *django.Application
	Admin *admin.Admin
	Perms *testPermTester
	user  authentication.User
}

func newCategoryTestEnv(t *testing.T, user authentication.User, perms *testPermTester) *categoryTestEnv {
	t.Helper()
	resetTestGlobals(t)

	_, db := testdb.Open()
	if perms != nil {
		permissions.Tester = perms
	}

	adminSite := admin.NewAdmin("staff", "/staff", admin.Config{
		Dependencies: []string{"messages"},
		HomeView:     admin.HomeView,
		SearchView:   admin.SearchView,
		Authenticate: &testCategoryAuth{},
	})

	shopApp := apps.NewAppConfig("shop")
	shopApp.ModelObjects = []attrs.Definer{&categories.Category{}}

	regApp := apps.NewAppConfig("_test_shop_category_reg")
	regApp.Init = func(django.Settings) error {
		return adminSite.Register(
			&admin.Application{
				Name:  "shop",
				Label: trans.S("Shop"),
			},
			adminsite.CategoryTreeAdmin,
		)
	}

	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_ALLOWED_HOSTS:       []string{"*"},
			django.APPVAR_DISABLE_NOSURF:      true,
			django.APPVAR_DEBUG:               true,
			django.APPVAR_DATABASE:            db,
			trans.APPVAR_TRANSLATIONS_ENABLED: true,
		}),
		django.Apps(
			session.NewAppConfig,
			messages.NewAppConfig,
			shopApp,
			regApp,
			adminSite,
		),
		django.Flag(django.FlagSkipCmds, django.FlagSkipChecks, django.FlagSkipDepsCheck),
	)

	if err := app.Initialize(); err != nil {
		t.Fatalf("App.Initialize failed: %v", err)
	}

	tpl.Add(tpl.Config{
		AppName: "chooser",
		FS:      os.DirFS(filepath.Join("..", "..", "chooser", "assets", "templates")),
	})

	env := &categoryTestEnv{
		t:     t,
		App:   app,
		Admin: adminSite,
		Perms: perms,
		user:  user,
	}

	app.Mux.Use(authentication.AddUserMiddleware(func(*http.Request) authentication.User {
		return env.user
	}))

	tables := quest.Table(t, &translations.Locale{}, &categories.Category{})
	tables.IfNotExists = true
	tables.Create()
	t.Cleanup(tables.Drop)

	seedTags := []trans.Tag{
		trans.DefaultLocale(),
		trans.English,
		trans.Dutch,
		trans.German,
		trans.French,
		trans.CountryBelgium,
		trans.NewTag("nl", countries.BE),
		trans.FromCountry(countries.DE),
	}
	seenLocales := make(map[string]struct{}, len(seedTags))
	seedLocales := make([]*translations.Locale, 0, len(seedTags))
	for _, tag := range seedTags {
		key := tag.String()
		if _, ok := seenLocales[key]; ok {
			continue
		}
		seenLocales[key] = struct{}{}
		seedLocales = append(seedLocales, &translations.Locale{LanguageTag: tag})
	}
	if _, err := queries.GetQuerySet(&translations.Locale{}).WithContext(t.Context()).BulkCreate(seedLocales); err != nil {
		t.Fatalf("seed locales failed: %v", err)
	}

	schema, err := migrator.GetSchemaEditor(db.Driver())
	if err != nil {
		t.Fatalf("GetSchemaEditor failed: %v", err)
	}
	table := migrator.NewModelTable(&categories.Category{})
	for _, idx := range table.Indexes() {
		if err := schema.AddIndex(t.Context(), table, idx, true); err != nil {
			t.Fatalf("AddIndex failed: %v", err)
		}
	}

	return env
}

func (e *categoryTestEnv) do(req *http.Request) *httptest.ResponseRecorder {
	e.t.Helper()
	if req.RemoteAddr == "" {
		req.RemoteAddr = "127.0.0.1:12345"
	}
	rec := httptest.NewRecorder()
	e.App.Mux.ServeHTTP(rec, req)
	return rec
}

func (e *categoryTestEnv) get(path string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(httptest.NewRequest(http.MethodGet, path, nil))
}

func (e *categoryTestEnv) postForm(path string, values url.Values) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return e.do(req)
}

func (e *categoryTestEnv) parseHTML(rec *httptest.ResponseRecorder) *goquery.Document {
	e.t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(rec.Body.String()))
	if err != nil {
		e.t.Fatalf("failed to parse HTML: %v\nBody:\n%s", err, rec.Body.String())
	}
	return doc
}

func assertNoAdminURLLeaks(t *testing.T, s string) {
	t.Helper()
	stripped := strings.ReplaceAll(s, "/static/admin/", "")
	if strings.Contains(stripped, "/admin/") {
		t.Errorf("unexpected hardcoded /admin/ URL leak in response:\n%s", s)
	}
}

func categoryQS(t *testing.T) *treenode.TreeQuerySet[*categories.Category] {
	t.Helper()
	return treenode.NewTreeQuerySet(&categories.Category{}).WithContext(t.Context())
}

func categoryExists(t *testing.T, id uint64) bool {
	t.Helper()
	cnt, err := categoryQS(t).Filter("ID", id).Count()
	if err != nil {
		t.Fatalf("Count category %d failed: %v", id, err)
	}
	return cnt > 0
}

func mustReloadCategory(t *testing.T, id uint64) *categories.Category {
	t.Helper()
	cat, err := categoryQS(t).GetNodeByID(id)
	if err != nil {
		t.Fatalf("GetNodeByID(%d) failed: %v", id, err)
	}
	return cat
}

func TestCategoryTreeAdminRegistrationAndURLs(t *testing.T) {
	// Ensure existing admin1 CategoryAdmin remains intact alongside CategoryTreeAdmin.
	if adminsite.CategoryTreeAdmin.Model == nil {
		t.Fatal("expected admin1 CategoryAdmin to remain intact")
	}

	env := newCategoryTestEnv(
		t,
		&testCategoryUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
	)

	def := env.Admin.FindDefinition(&categories.Category{})
	if def == nil {
		t.Fatal("FindDefinition(&categories.Category{}) returned nil")
	}
	if _, ok := def.(*adminsite.CategoryTreeModel); !ok {
		t.Fatalf("expected bound definition *adminsite.CategoryTreeModel, got %T", def)
	}
	if _, ok := def.(admin.EditableModel[*categories.Category]); !ok {
		t.Fatal("CategoryTreeModel must implement admin.EditableModel")
	}
	if _, ok := def.(admin.SearchableModel); ok {
		t.Fatal("CategoryTreeModel must NOT implement admin.SearchableModel")
	}
	if _, ok := def.(treenode.MoveableModel); !ok {
		t.Fatal("CategoryTreeModel must implement treenode.MoveableModel")
	}

	expectedImplemented := []struct {
		viewName string
		args     []any
		wantURL  string
	}{
		{admin.URL_INDEX, nil, "/staff/apps/shop/category/"},
		{admin.URL_ADD, nil, "/staff/apps/shop/category/add/"},
		{admin.URL_EDIT, []any{7}, "/staff/apps/shop/category/edit/7/"},
		{admin.URL_DELETE, []any{7}, "/staff/apps/shop/category/delete/7/"},
		{admin.URL_BULK_DELETE, nil, "/staff/apps/shop/category/delete/"},
		{treenode.URL_CHILDREN, []any{7}, "/staff/apps/shop/category/7/"},
		{treenode.URL_ADD_CHILD, []any{7}, "/staff/apps/shop/category/add/7/"},
		{treenode.URL_MOVE, []any{7}, "/staff/apps/shop/category/move/7/"},
		{treenode.URL_MENU, nil, "/staff/apps/shop/category/menu/"},
	}

	for _, tc := range expectedImplemented {
		if !env.Admin.CanModelURL(&categories.Category{}, tc.viewName) {
			t.Fatalf("expected CanModelURL(%q) = true", tc.viewName)
		}
		got, impl, err := env.Admin.ModelURL(&categories.Category{}, tc.viewName, tc.args...)
		if err != nil || !impl || got != tc.wantURL {
			t.Fatalf("ModelURL(%q) = (%q, %v, %v), want %q", tc.viewName, got, impl, err, tc.wantURL)
		}
		assertNoAdminURLLeaks(t, got)
	}
}

func TestCategoryTreeAdminListChildrenAndMenu(t *testing.T) {
	env := newCategoryTestEnv(
		t,
		&testCategoryUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
	)

	qs := categoryQS(t)
	electronics := &categories.Category{Name: "Electronics", Slug: "electronics"}
	books := &categories.Category{Name: "Books", Slug: "books"}
	if err := qs.AddRoots(electronics, books); err != nil {
		t.Fatalf("AddRoots failed: %v", err)
	}
	phones := &categories.Category{Name: "Phones", Slug: "phones"}
	laptops := &categories.Category{Name: "Laptops", Slug: "laptops"}
	if err := qs.AddChildren(electronics, phones, laptops); err != nil {
		t.Fatalf("AddChildren failed: %v", err)
	}
	smartphones := &categories.Category{Name: "Smartphones", Slug: "smartphones"}
	if err := qs.AddChildren(phones, smartphones); err != nil {
		t.Fatalf("AddChildren grandchild failed: %v", err)
	}

	// 1. Root list view
	recRoot := env.get("/staff/apps/shop/category/")
	if recRoot.Code != http.StatusOK {
		t.Fatalf("GET root list -> %d: %s", recRoot.Code, recRoot.Body.String())
	}
	assertNoAdminURLLeaks(t, recRoot.Body.String())
	docRoot := env.parseHTML(recRoot)

	if h := docRoot.Find("#content__header").Text(); !strings.Contains(h, "Root Categories (2)") {
		t.Fatalf("root list header = %q, want Root Categories (2)", h)
	}
	nextRootEsc := url.QueryEscape("/staff/apps/shop/category/")
	nextRootLocEsc := url.QueryEscape("/staff/apps/shop/category/?__loc=en")
	if docRoot.Find(fmt.Sprintf(`a[href="/staff/apps/shop/category/add/?__loc=en&_next=%s"]`, nextRootEsc)).Length() == 0 {
		t.Fatal("expected Add Root Category link in root list header")
	}
	if rows := docRoot.Find("table tbody tr").Length(); rows != 2 {
		t.Fatalf("expected 2 root rows, got %d", rows)
	}
	if strings.Contains(recRoot.Body.String(), "Phones") || strings.Contains(recRoot.Body.String(), "Smartphones") {
		t.Fatal("root list should not include child or grandchild categories")
	}

	for _, wantHref := range []string{
		fmt.Sprintf("/staff/apps/shop/category/edit/%d/?__loc=en", electronics.ID),
		fmt.Sprintf("/staff/apps/shop/category/edit/%d/?_next=%s", electronics.ID, nextRootLocEsc),
		fmt.Sprintf("/staff/apps/shop/category/add/%d/?__loc=en&_next=%s", electronics.ID, nextRootLocEsc),
		fmt.Sprintf("/staff/apps/shop/category/delete/%d/?_next=%s", electronics.ID, nextRootLocEsc),
	} {
		if docRoot.Find(fmt.Sprintf(`a[href="%s"]`, wantHref)).Length() == 0 {
			t.Fatalf("expected link %q in root list HTML", wantHref)
		}
	}
	if badge := strings.TrimSpace(docRoot.Find(fmt.Sprintf(`a.button.secondary.hollow[href="/staff/apps/shop/category/%d/?__loc=en"]`, electronics.ID)).Text()); badge != "2 children" {
		t.Fatalf("expected '2 children' badge for Electronics, got %q", badge)
	}

	// 2. Children list view (depth 0 parent -> depth 1 children)
	recChildren := env.get(fmt.Sprintf("/staff/apps/shop/category/%d/", electronics.ID))
	if recChildren.Code != http.StatusOK {
		t.Fatalf("GET children list -> %d: %s", recChildren.Code, recChildren.Body.String())
	}
	assertNoAdminURLLeaks(t, recChildren.Body.String())
	docChildren := env.parseHTML(recChildren)

	if h := docChildren.Find("#content__header").Text(); !strings.Contains(h, `Category "Electronics" (2 children)`) {
		t.Fatalf("children list header = %q", h)
	}
	if !strings.Contains(recChildren.Body.String(), "Phones") || !strings.Contains(recChildren.Body.String(), "Laptops") {
		t.Fatal("expected Phones and Laptops in Electronics children list")
	}
	if strings.Contains(recChildren.Body.String(), "Books") || strings.Contains(recChildren.Body.String(), "Smartphones") {
		t.Fatal("expected only direct children of Electronics")
	}
	if docChildren.Find(fmt.Sprintf(`.page-actions a[href^="/staff/apps/shop/category/add/%d/"]`, electronics.ID)).Length() == 0 {
		t.Fatal("expected Add Child header action for Electronics")
	}
	if docChildren.Find(fmt.Sprintf(`.page-actions a[href="/staff/apps/shop/category/delete/%d/"]`, electronics.ID)).Length() == 0 {
		t.Fatal("expected Delete header action for Electronics")
	}
	if docChildren.Find(fmt.Sprintf(`.page-actions a[href="/staff/apps/shop/category/edit/%d/"]`, electronics.ID)).Length() == 0 {
		t.Fatal("expected Edit header action for Electronics")
	}

	// Nonexistent parent in children list -> 404
	if rec404 := env.get("/staff/apps/shop/category/99999/"); rec404.Code != http.StatusNotFound {
		t.Fatalf("GET children list for nonexistent node = %d, want 404", rec404.Code)
	}

	// 3. Tree menu JSON endpoint (roots, children, and get_parent)
	type menuResp struct {
		ParentItem *struct {
			ID       string `json:"id"`
			Title    string `json:"title"`
			Numchild int64  `json:"numchild"`
		} `json:"parent_item"`
		Items []struct {
			ID       string `json:"id"`
			Title    string `json:"title"`
			Numchild int64  `json:"numchild"`
		} `json:"items"`
	}

	recMenuRoot := env.get("/staff/apps/shop/category/menu/")
	if recMenuRoot.Code != http.StatusOK {
		t.Fatalf("GET menu roots -> %d: %s", recMenuRoot.Code, recMenuRoot.Body.String())
	}
	var rootMenu menuResp
	if err := json.Unmarshal(recMenuRoot.Body.Bytes(), &rootMenu); err != nil {
		t.Fatalf("unmarshal menu root JSON failed: %v", err)
	}
	if len(rootMenu.Items) != 2 || rootMenu.Items[0].Title != "Electronics" || rootMenu.Items[0].Numchild != 2 {
		t.Fatalf("unexpected root menu JSON: %+v", rootMenu)
	}

	recMenuChild := env.get(fmt.Sprintf("/staff/apps/shop/category/menu/?%s=%d", treenode.TreeNodeIDVariableName, electronics.ID))
	if recMenuChild.Code != http.StatusOK {
		t.Fatalf("GET menu children -> %d: %s", recMenuChild.Code, recMenuChild.Body.String())
	}
	var childMenu menuResp
	if err := json.Unmarshal(recMenuChild.Body.Bytes(), &childMenu); err != nil {
		t.Fatalf("unmarshal menu child JSON failed: %v", err)
	}
	if childMenu.ParentItem == nil || childMenu.ParentItem.Title != `Category "Electronics" (2 children)` || len(childMenu.Items) != 2 {
		t.Fatalf("unexpected child menu JSON: %+v", childMenu)
	}

	// 4. Sidebar TreeNodeMenuItem HTML rendering
	def := env.Admin.FindDefinition(&categories.Category{})
	reqMenu := httptest.NewRequest(http.MethodGet, "/staff/", nil)
	reqMenu = reqMenu.WithContext(authentication.ContextWithUser(reqMenu.Context(), env.user))
	menuItem := def.GetMenuItem(reqMenu)
	if menuItem == nil {
		t.Fatal("expected non-nil TreeNodeMenuItem")
	}
	var menuBuf bytes.Buffer
	if err := menuItem.Component().Render(t.Context(), &menuBuf); err != nil {
		t.Fatalf("render TreeNodeMenuItem failed: %v", err)
	}
	menuHTML := menuBuf.String()
	assertNoAdminURLLeaks(t, menuHTML)
	if !strings.Contains(menuHTML, "/staff/apps/shop/category/menu/") ||
		!strings.Contains(menuHTML, "/staff/apps/shop/category/") ||
		!strings.Contains(menuHTML, "/staff/apps/shop/category/__NODE_ID__/") {
		t.Fatalf("unexpected TreeNodeMenuItem HTML:\n%s", menuHTML)
	}
}

func TestCategoryTreeAdminCreateRootView(t *testing.T) {
	env := newCategoryTestEnv(
		t,
		&testCategoryUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
	)

	addURL := "/staff/apps/shop/category/add/"
	indexURL := "/staff/apps/shop/category/"

	// 1. GET form renders Name & Slug without exposing internal tree fields
	recGet := env.get(addURL)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET %s -> %d: %s", addURL, recGet.Code, recGet.Body.String())
	}
	assertNoAdminURLLeaks(t, recGet.Body.String())
	doc := env.parseHTML(recGet)
	if h := doc.Find("#content__header").Text(); !strings.Contains(h, "Add Root Category") {
		t.Fatalf("create header = %q, want Add Root Category", h)
	}
	if doc.Find(`input[name="Name"]`).Length() != 1 || doc.Find(`input[name="Slug"]`).Length() != 1 {
		t.Fatalf("expected Name and Slug form inputs; body:\n%s", recGet.Body.String())
	}
	for _, internalField := range []string{"Path", "Depth", "Numchild"} {
		if doc.Find(fmt.Sprintf(`input[name="%s"]`, internalField)).Length() != 0 {
			t.Fatalf("did not expect internal tree field %q in create form", internalField)
		}
	}
	if backHref, _ := doc.Find(`.form-buttons a.button.warning`).Attr("href"); backHref != indexURL {
		t.Fatalf("Back href = %q, want %q", backHref, indexURL)
	}

	// 2. POST invalid data fails validation and persists nothing
	recInvalid := env.postForm(addURL, url.Values{
		"Name": {""},
		"Slug": {"a"},
	})
	if recInvalid.Code != http.StatusOK {
		t.Fatalf("POST invalid root -> %d, want 200 re-render", recInvalid.Code)
	}
	assertNoAdminURLLeaks(t, recInvalid.Body.String())
	if cnt, err := categoryQS(t).Count(); err != nil || cnt != 0 {
		t.Fatalf("expected 0 categories after invalid POST, got %d (err=%v)", cnt, err)
	}

	// 3. POST valid root category creates root with valid Path, Depth == 0, Numchild == 0
	recPost1 := env.postForm(addURL, url.Values{
		"Name": {"Electronics"},
		"Slug": {"electronics"},
	})
	if recPost1.Code != http.StatusSeeOther || recPost1.Header().Get("Location") != indexURL {
		t.Fatalf("POST valid root 1 -> (%d, %q), want (303, %q)\nBody:%s", recPost1.Code, recPost1.Header().Get("Location"), indexURL, recPost1.Body.String())
	}

	// 4. POST second root category with ?_next=... creates second sibling root & redirects to next
	customNext := "/staff/after-root-create/"
	recPost2 := env.postForm(addURL+"?_next="+url.QueryEscape(customNext), url.Values{
		"Name": {"Books"},
		"Slug": {"books"},
	})
	if recPost2.Code != http.StatusSeeOther || recPost2.Header().Get("Location") != customNext {
		t.Fatalf("POST valid root 2 -> (%d, %q), want (303, %q)", recPost2.Code, recPost2.Header().Get("Location"), customNext)
	}

	roots, err := categoryQS(t).RootNodes().OrderBy("Path").AllNodes()
	if err != nil {
		t.Fatalf("RootNodes query failed: %v", err)
	}
	if len(roots) != 2 {
		t.Fatalf("expected 2 root categories, got %d", len(roots))
	}
	if roots[0].Name != "Electronics" || roots[0].Slug != "electronics" || roots[0].Path == "" || roots[0].Depth != 0 || roots[0].Numchild != 0 {
		t.Fatalf("unexpected root 0: %+v", roots[0])
	}
	if roots[1].Name != "Books" || roots[1].Slug != "books" || roots[1].Path == "" || roots[1].Path == roots[0].Path || roots[1].Depth != 0 || roots[1].Numchild != 0 {
		t.Fatalf("unexpected root 1: %+v", roots[1])
	}
}

func TestCategoryTreeAdminAddChildView(t *testing.T) {
	env := newCategoryTestEnv(
		t,
		&testCategoryUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
	)

	root := &categories.Category{Name: "Electronics", Slug: "electronics"}
	if err := categoryQS(t).AddRoot(root); err != nil {
		t.Fatalf("AddRoot failed: %v", err)
	}

	addChildURL := fmt.Sprintf("/staff/apps/shop/category/add/%d/", root.ID)
	rootChildrenURL := fmt.Sprintf("/staff/apps/shop/category/%d/", root.ID)

	// 1. GET AddChildView renders form with parent title, breadcrumbs, and default BackURL to parent children list
	recGet := env.get(addChildURL)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET %s -> %d: %s", addChildURL, recGet.Code, recGet.Body.String())
	}
	assertNoAdminURLLeaks(t, recGet.Body.String())
	doc := env.parseHTML(recGet)
	if h := doc.Find("#content__header").Text(); !strings.Contains(h, `Add Child Category to "Electronics"`) {
		t.Fatalf("add child header = %q", h)
	}
	if doc.Find(`input[name="Name"]`).Length() != 1 || doc.Find(`input[name="Slug"]`).Length() != 1 {
		t.Fatal("expected Name and Slug inputs in AddChildView")
	}
	for _, internalField := range []string{"Path", "Depth", "Numchild"} {
		if doc.Find(fmt.Sprintf(`input[name="%s"]`, internalField)).Length() != 0 {
			t.Fatalf("did not expect internal tree field %q in AddChildView form", internalField)
		}
	}
	if cancelHref, _ := doc.Find(`.form-buttons a.button.warning`).Attr("href"); cancelHref != rootChildrenURL {
		t.Fatalf("default Cancel href = %q, want %q", cancelHref, rootChildrenURL)
	}
	var crumbLinks []string
	doc.Find(".breadcrumbs a.breadcrumb").Each(func(_ int, s *goquery.Selection) {
		href, _ := s.Attr("href")
		crumbLinks = append(crumbLinks, strings.TrimSpace(s.Text())+"@"+href)
	})
	wantCrumbs := []string{
		"Root Categories@/staff/apps/shop/category/",
		fmt.Sprintf("Electronics@%s", rootChildrenURL),
	}
	if !slices.Equal(crumbLinks, wantCrumbs) {
		t.Fatalf("AddChildView breadcrumbs = %v, want %v", crumbLinks, wantCrumbs)
	}

	// 2. POST invalid child form leaves parent Numchild unchanged
	recInvalid := env.postForm(addChildURL, url.Values{
		"Name": {""},
		"Slug": {""},
	})
	if recInvalid.Code != http.StatusOK {
		t.Fatalf("POST invalid child -> %d, want 200", recInvalid.Code)
	}
	if reloaded := mustReloadCategory(t, root.ID); reloaded.Numchild != 0 {
		t.Fatalf("expected parent Numchild=0 after invalid POST, got %d", reloaded.Numchild)
	}

	// 3. POST valid child under root -> creates child with valid Path/Depth and increments parent Numchild, redirects to parent children URL
	recPost := env.postForm(addChildURL, url.Values{
		"Name": {"Phones"},
		"Slug": {"phones"},
	})
	if recPost.Code != http.StatusSeeOther || recPost.Header().Get("Location") != rootChildrenURL {
		t.Fatalf("POST valid child -> (%d, %q), want (303, %q)\nBody:%s", recPost.Code, recPost.Header().Get("Location"), rootChildrenURL, recPost.Body.String())
	}

	rootReloaded := mustReloadCategory(t, root.ID)
	if rootReloaded.Numchild != 1 {
		t.Fatalf("expected root Numchild=1 after adding first child, got %d", rootReloaded.Numchild)
	}
	children, err := categoryQS(t).ChildrenOf(rootReloaded).AllNodes()
	if err != nil || len(children) != 1 {
		t.Fatalf("expected 1 child under root, got %d (err=%v)", len(children), err)
	}
	phones := children[0]
	if phones.Name != "Phones" || phones.Slug != "phones" ||
		!strings.HasPrefix(phones.Path, rootReloaded.Path) || len(phones.Path) <= len(rootReloaded.Path) ||
		phones.Depth != rootReloaded.Depth+1 || phones.Numchild != 0 {
		t.Fatalf("unexpected child node: %+v (parent: %+v)", phones, rootReloaded)
	}

	// 4. POST nested grandchild under Phones + check deep breadcrumbs on GET
	addGrandchildURL := fmt.Sprintf("/staff/apps/shop/category/add/%d/", phones.ID)
	phonesChildrenURL := fmt.Sprintf("/staff/apps/shop/category/%d/", phones.ID)

	recGetGrand := env.get(addGrandchildURL)
	if recGetGrand.Code != http.StatusOK {
		t.Fatalf("GET grandchild add -> %d", recGetGrand.Code)
	}
	var grandCrumbs []string
	env.parseHTML(recGetGrand).Find(".breadcrumbs a.breadcrumb").Each(func(_ int, s *goquery.Selection) {
		href, _ := s.Attr("href")
		grandCrumbs = append(grandCrumbs, strings.TrimSpace(s.Text())+"@"+href)
	})
	wantGrandCrumbs := []string{
		"Root Categories@/staff/apps/shop/category/",
		fmt.Sprintf("Electronics@%s", rootChildrenURL),
		fmt.Sprintf("Phones@%s", phonesChildrenURL),
	}
	if !slices.Equal(grandCrumbs, wantGrandCrumbs) {
		t.Fatalf("grandchild AddChildView breadcrumbs = %v, want %v", grandCrumbs, wantGrandCrumbs)
	}

	recPostGrand := env.postForm(addGrandchildURL, url.Values{
		"Name": {"Smartphones"},
		"Slug": {"smartphones"},
	})
	if recPostGrand.Code != http.StatusSeeOther || recPostGrand.Header().Get("Location") != phonesChildrenURL {
		t.Fatalf("POST grandchild -> (%d, %q), want (303, %q)", recPostGrand.Code, recPostGrand.Header().Get("Location"), phonesChildrenURL)
	}

	phonesReloaded := mustReloadCategory(t, phones.ID)
	rootReloaded = mustReloadCategory(t, root.ID)
	if phonesReloaded.Numchild != 1 || rootReloaded.Numchild != 1 {
		t.Fatalf("expected phones.Numchild=1 root.Numchild=1, got phones=%d root=%d", phonesReloaded.Numchild, rootReloaded.Numchild)
	}
	grandchildren, err := categoryQS(t).ChildrenOf(phonesReloaded).AllNodes()
	if err != nil || len(grandchildren) != 1 {
		t.Fatalf("expected 1 grandchild, got %d (err=%v)", len(grandchildren), err)
	}
	smartphones := grandchildren[0]
	if smartphones.Depth != 2 || !strings.HasPrefix(smartphones.Path, phonesReloaded.Path) || len(smartphones.Path) <= len(phonesReloaded.Path) {
		t.Fatalf("unexpected grandchild node: %+v (parent: %+v)", smartphones, phonesReloaded)
	}

	// 5. POST AddChildView with ?_next=... respects next redirect
	nextURL := "/staff/apps/shop/category/"
	recPostNext := env.postForm(addChildURL+"?_next="+url.QueryEscape(nextURL), url.Values{
		"Name": {"Laptops"},
		"Slug": {"laptops"},
	})
	if recPostNext.Code != http.StatusSeeOther || recPostNext.Header().Get("Location") != nextURL {
		t.Fatalf("POST child with next -> (%d, %q), want (303, %q)", recPostNext.Code, recPostNext.Header().Get("Location"), nextURL)
	}
	if mustReloadCategory(t, root.ID).Numchild != 2 {
		t.Fatalf("expected root Numchild=2 after adding second child")
	}

	// 6. Nonexistent and invalid treenode_id -> 404 Not Found (both GET and POST)
	for _, badPath := range []string{
		"/staff/apps/shop/category/add/99999/",
		"/staff/apps/shop/category/add/not-an-id/",
	} {
		if rec := env.get(badPath); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s -> %d, want 404 (body=%s)", badPath, rec.Code, rec.Body.String())
		}
		if rec := env.postForm(badPath, url.Values{"Name": {"Ghost"}, "Slug": {"ghost"}}); rec.Code != http.StatusNotFound {
			t.Fatalf("POST %s -> %d, want 404 (body=%s)", badPath, rec.Code, rec.Body.String())
		}
	}
}

func TestCategoryTreeAdminDeleteView(t *testing.T) {
	env := newCategoryTestEnv(
		t,
		&testCategoryUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
	)

	qs := categoryQS(t)
	electronics := &categories.Category{Name: "Electronics", Slug: "electronics"}
	books := &categories.Category{Name: "Books", Slug: "books"}
	if err := qs.AddRoots(electronics, books); err != nil {
		t.Fatal(err)
	}
	phones := &categories.Category{Name: "Phones", Slug: "phones"}
	laptops := &categories.Category{Name: "Laptops", Slug: "laptops"}
	if err := qs.AddChildren(electronics, phones, laptops); err != nil {
		t.Fatal(err)
	}
	smartphones := &categories.Category{Name: "Smartphones", Slug: "smartphones"}
	if err := qs.AddChildren(phones, smartphones); err != nil {
		t.Fatal(err)
	}
	ultrabooks := &categories.Category{Name: "Ultrabooks", Slug: "ultrabooks"}
	if err := qs.AddChildren(laptops, ultrabooks); err != nil {
		t.Fatal(err)
	}

	// 1. GET delete confirmation page for child with ?_next=...
	parentURL := fmt.Sprintf("/staff/apps/shop/category/%d/", electronics.ID)
	delPhonesURL := fmt.Sprintf("/staff/apps/shop/category/delete/%d/", phones.ID)
	recGet := env.get(delPhonesURL + "?_next=" + url.QueryEscape(parentURL))
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET %s -> %d: %s", delPhonesURL, recGet.Code, recGet.Body.String())
	}
	assertNoAdminURLLeaks(t, recGet.Body.String())
	doc := env.parseHTML(recGet)
	if !strings.Contains(doc.Find(".alert.danger").Text(), "Phones") {
		t.Fatalf("expected delete confirmation to mention Phones, got %q", doc.Find(".alert.danger").Text())
	}
	if !strings.Contains(doc.Find(".alert.danger").Text(), "1 child node") {
		t.Fatalf("expected descendant warning in alert, got %q", doc.Find(".alert.danger").Text())
	}
	listText := doc.Find(".model-list-display").Text()
	if !strings.Contains(listText, "Phones") || !strings.Contains(listText, "Smartphones") {
		t.Fatalf("expected target Phones and descendant Smartphones in delete list, got %q", listText)
	}
	if gotNext, _ := doc.Find(`input[type="hidden"][name="_next"]`).Attr("value"); gotNext != parentURL {
		t.Fatalf("hidden next = %q, want %q", gotNext, parentURL)
	}

	// 2. POST delete child (Phones) -> deletes Phones + grandchild Smartphones, decrements Electronics.Numchild from 2 -> 1
	recPostChild := env.postForm(delPhonesURL, url.Values{"_next": {parentURL}})
	if recPostChild.Code != http.StatusSeeOther || recPostChild.Header().Get("Location") != parentURL {
		t.Fatalf("POST delete child -> (%d, %q), want (303, %q)", recPostChild.Code, recPostChild.Header().Get("Location"), parentURL)
	}
	if categoryExists(t, phones.ID) || categoryExists(t, smartphones.ID) {
		t.Fatal("expected Phones and its descendant Smartphones to be deleted")
	}
	electronicsReloaded := mustReloadCategory(t, electronics.ID)
	if electronicsReloaded.Numchild != 1 {
		t.Fatalf("expected Electronics.Numchild=1 after deleting Phones, got %d", electronicsReloaded.Numchild)
	}
	if !categoryExists(t, laptops.ID) || !categoryExists(t, ultrabooks.ID) || !categoryExists(t, books.ID) {
		t.Fatal("expected sibling Laptops, its child Ultrabooks, and root Books to remain intact")
	}

	// 2b. POST delete sub-node (Ultrabooks) without _next (or with _next pointing to itself) redirects to parent Laptops with __loc
	delUltrabooksURL := fmt.Sprintf("/staff/apps/shop/category/delete/%d/", ultrabooks.ID)
	wantLaptopsURL := fmt.Sprintf("/staff/apps/shop/category/%d/?__loc=en", laptops.ID)
	recPostSub := env.postForm(delUltrabooksURL, url.Values{"_next": {fmt.Sprintf("/staff/apps/shop/category/%d/", ultrabooks.ID)}})
	if recPostSub.Code != http.StatusSeeOther || recPostSub.Header().Get("Location") != wantLaptopsURL {
		t.Fatalf("POST delete sub-node -> (%d, %q), want (303, %q)", recPostSub.Code, recPostSub.Header().Get("Location"), wantLaptopsURL)
	}
	if categoryExists(t, ultrabooks.ID) {
		t.Fatal("expected Ultrabooks to be deleted")
	}
	if got := mustReloadCategory(t, laptops.ID).Numchild; got != 0 {
		t.Fatalf("expected Laptops.Numchild=0, got %d", got)
	}

	// 3. POST delete parent (Electronics) -> cleans up entire remaining subtree (Electronics, Laptops) and redirects to root list with __loc
	delRootURL := fmt.Sprintf("/staff/apps/shop/category/delete/%d/", electronics.ID)
	recGetRoot := env.get(delRootURL)
	if recGetRoot.Code != http.StatusOK {
		t.Fatalf("GET %s (without next) -> %d: %s", delRootURL, recGetRoot.Code, recGetRoot.Body.String())
	}
	assertNoAdminURLLeaks(t, recGetRoot.Body.String())
	docRoot := env.parseHTML(recGetRoot)
	if !strings.Contains(docRoot.Find(".model-list-display").Text(), "Laptops") {
		t.Fatalf("expected descendant Laptops in root delete confirmation, got %q", docRoot.Find(".model-list-display").Text())
	}

	recPostRoot := env.postForm(delRootURL, url.Values{})
	if recPostRoot.Code != http.StatusSeeOther || recPostRoot.Header().Get("Location") != "/staff/apps/shop/category/?__loc=en" {
		t.Fatalf("POST delete root -> (%d, %q), want (303, /staff/apps/shop/category/?__loc=en)", recPostRoot.Code, recPostRoot.Header().Get("Location"))
	}
	for _, id := range []uint64{electronics.ID, laptops.ID, ultrabooks.ID} {
		if categoryExists(t, id) {
			t.Fatalf("expected category %d in deleted subtree to be removed", id)
		}
	}
	if !categoryExists(t, books.ID) {
		t.Fatal("expected unrelated root Books to remain")
	}

	// 4. Nonexistent ID -> 404, invalid ID -> 400
	if rec := env.get("/staff/apps/shop/category/delete/99999/"); rec.Code != http.StatusNotFound {
		t.Fatalf("GET delete nonexistent -> %d, want 404", rec.Code)
	}
	if rec := env.get("/staff/apps/shop/category/delete/not-an-id/"); rec.Code != http.StatusBadRequest {
		t.Fatalf("GET delete invalid -> %d, want 400", rec.Code)
	}
}

func TestCategoryTreeAdminBulkDeleteView(t *testing.T) {
	env := newCategoryTestEnv(
		t,
		&testCategoryUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
	)

	qs := categoryQS(t)
	electronics := &categories.Category{Name: "Electronics", Slug: "electronics"}
	books := &categories.Category{Name: "Books", Slug: "books"}
	if err := qs.AddRoots(electronics, books); err != nil {
		t.Fatal(err)
	}
	phones := &categories.Category{Name: "Phones", Slug: "phones"}
	laptops := &categories.Category{Name: "Laptops", Slug: "laptops"}
	tablets := &categories.Category{Name: "Tablets", Slug: "tablets"}
	if err := qs.AddChildren(electronics, phones, laptops, tablets); err != nil {
		t.Fatal(err)
	}
	smartphones := &categories.Category{Name: "Smartphones", Slug: "smartphones"}
	if err := qs.AddChildren(phones, smartphones); err != nil {
		t.Fatal(err)
	}
	fiction := &categories.Category{Name: "Fiction", Slug: "fiction"}
	if err := qs.AddChildren(books, fiction); err != nil {
		t.Fatal(err)
	}

	bulkBase := "/staff/apps/shop/category/delete/"

	// 1. GET bulk delete confirmation for two children (Phones, Tablets)
	bulkURL := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", bulkBase, phones.ID, tablets.ID)
	recGet := env.get(bulkURL)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET %s -> %d: %s", bulkURL, recGet.Code, recGet.Body.String())
	}
	assertNoAdminURLLeaks(t, recGet.Body.String())
	doc := env.parseHTML(recGet)
	if h := doc.Find("#content__header").Text(); !strings.Contains(h, "Delete 2 Categories") {
		t.Fatalf("bulk delete header = %q, want Delete 2 Categories", h)
	}
	bulkListText := doc.Find(".model-list-display").Text()
	for _, wantName := range []string{"Phones", "Smartphones", "Tablets"} {
		if !strings.Contains(bulkListText, wantName) {
			t.Fatalf("expected %q in bulk delete node list, got %q", wantName, bulkListText)
		}
	}
	if cancelHref, _ := doc.Find(`.form-buttons a.button.secondary`).Attr("href"); cancelHref != "/staff/apps/shop/category/?__loc=en" {
		t.Fatalf("bulk delete cancel href = %q, want /staff/apps/shop/category/?__loc=en", cancelHref)
	}

	// 2. POST bulk delete Phones & Tablets -> deletes Phones, Smartphones, Tablets; decrements Electronics.Numchild from 3 -> 1; preserves Laptops & Books
	recPost := env.postForm(bulkURL, url.Values{})
	if recPost.Code != http.StatusSeeOther || recPost.Header().Get("Location") != "/staff/apps/shop/category/?__loc=en" {
		t.Fatalf("POST bulk delete -> (%d, %q), want (303, /staff/apps/shop/category/?__loc=en)", recPost.Code, recPost.Header().Get("Location"))
	}
	for _, id := range []uint64{phones.ID, smartphones.ID, tablets.ID} {
		if categoryExists(t, id) {
			t.Fatalf("expected category %d to be bulk-deleted", id)
		}
	}
	if got := mustReloadCategory(t, electronics.ID).Numchild; got != 1 {
		t.Fatalf("expected Electronics.Numchild=1 after bulk deleting 2 of 3 children, got %d", got)
	}
	if !categoryExists(t, laptops.ID) || !categoryExists(t, books.ID) || !categoryExists(t, fiction.ID) {
		t.Fatal("expected unselected Laptops, Books, and Fiction to remain")
	}

	// 3. POST bulk delete overlapping parent + child (Books + Fiction) succeeds cleanly
	overlapURL := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", bulkBase, books.ID, fiction.ID)
	recOverlap := env.postForm(overlapURL, url.Values{})
	if recOverlap.Code != http.StatusSeeOther {
		t.Fatalf("POST overlapping bulk delete -> %d: %s", recOverlap.Code, recOverlap.Body.String())
	}
	if categoryExists(t, books.ID) || categoryExists(t, fiction.ID) {
		t.Fatal("expected overlapping Books and Fiction to both be deleted")
	}
	if !categoryExists(t, electronics.ID) || !categoryExists(t, laptops.ID) {
		t.Fatal("expected remaining Electronics and Laptops untouched")
	}

	// 4. Empty pk_list -> 400, nonexistent pk_list -> 404
	if rec := env.get(bulkBase); rec.Code != http.StatusBadRequest {
		t.Fatalf("GET empty bulk delete -> %d, want 400", rec.Code)
	}
	if rec := env.get(bulkBase + "?pk_list=99999"); rec.Code != http.StatusNotFound {
		t.Fatalf("GET nonexistent bulk delete -> %d, want 404", rec.Code)
	}
}

func TestCategoryTreeAdminPermissionsAndNoAdminLeaks(t *testing.T) {
	perms := newTestPermTester(false)
	perms.AllowAdmin = false
	perms.Allowed["staff:access_admin"] = true

	user := &testCategoryUser{ID: 10, Username: "restricted", LoggedIn: true, IsAdministrator: false}
	env := newCategoryTestEnv(t, user, perms)

	root := &categories.Category{Name: "Electronics", Slug: "electronics"}
	if err := categoryQS(t).AddRoot(root); err != nil {
		t.Fatal(err)
	}
	child := &categories.Category{Name: "Phones", Slug: "phones"}
	if err := root.AddChild(t.Context(), child); err != nil {
		t.Fatal(err)
	}

	// 1. Without staff:view_list, staff:add, staff:delete -> all HTML views redirect to /staff/relogin/ and menu returns 403
	reloginChecks := []struct {
		method string
		path   string
		form   url.Values
	}{
		{http.MethodGet, "/staff/apps/shop/category/", nil},
		{http.MethodGet, fmt.Sprintf("/staff/apps/shop/category/%d/", root.ID), nil},
		{http.MethodGet, "/staff/apps/shop/category/add/", nil},
		{http.MethodPost, "/staff/apps/shop/category/add/", url.Values{"Name": {"Blocked"}, "Slug": {"blocked"}}},
		{http.MethodGet, fmt.Sprintf("/staff/apps/shop/category/add/%d/", root.ID), nil},
		{http.MethodPost, fmt.Sprintf("/staff/apps/shop/category/add/%d/", root.ID), url.Values{"Name": {"Blocked Child"}, "Slug": {"blocked-child"}}},
		{http.MethodGet, fmt.Sprintf("/staff/apps/shop/category/delete/%d/", child.ID), nil},
		{http.MethodPost, fmt.Sprintf("/staff/apps/shop/category/delete/%d/", child.ID), url.Values{}},
		{http.MethodGet, fmt.Sprintf("/staff/apps/shop/category/delete/?pk_list=%d", child.ID), nil},
		{http.MethodPost, fmt.Sprintf("/staff/apps/shop/category/delete/?pk_list=%d", child.ID), url.Values{}},
	}

	for _, tc := range reloginChecks {
		var rec *httptest.ResponseRecorder
		if tc.method == http.MethodPost {
			rec = env.postForm(tc.path, tc.form)
		} else {
			rec = env.get(tc.path)
		}
		loc := rec.Header().Get("Location")
		assertNoAdminURLLeaks(t, loc)
		assertNoAdminURLLeaks(t, rec.Body.String())
		if rec.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/staff/relogin/?_next=") {
			t.Fatalf("%s %s without perm -> (%d, %q), want (303, /staff/relogin/?_next=...)", tc.method, tc.path, rec.Code, loc)
		}
	}

	// Menu endpoint requires staff:view_list -> 403 Forbidden
	recMenu := env.get("/staff/apps/shop/category/menu/")
	if recMenu.Code != http.StatusForbidden {
		t.Fatalf("GET menu without staff:view_list -> %d, want 403", recMenu.Code)
	}

	// Verify DB completely untouched
	if cnt, err := categoryQS(t).Count(); err != nil || cnt != 2 {
		t.Fatalf("expected 2 categories untouched after denied requests, got %d (err=%v)", cnt, err)
	}
	if mustReloadCategory(t, root.ID).Numchild != 1 {
		t.Fatal("expected root Numchild unchanged after denied requests")
	}

	// 2. Per-object permission denial on parent in AddChildView redirects to relogin
	perms.Allowed["staff:add"] = true
	perms.ObjectCheck = func(_ *http.Request, obj any, perm string) (bool, bool) {
		if perm == "staff:add" {
			if cat, ok := obj.(*categories.Category); ok && cat.ID == root.ID {
				return true, false
			}
		}
		return false, false
	}
	addChildPath := fmt.Sprintf("/staff/apps/shop/category/add/%d/", root.ID)
	recObjDenied := env.postForm(addChildPath, url.Values{"Name": {"Blocked"}, "Slug": {"blocked"}})
	loc := recObjDenied.Header().Get("Location")
	assertNoAdminURLLeaks(t, loc)
	if recObjDenied.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/staff/relogin/?_next=") {
		t.Fatalf("POST AddChildView with per-object denial -> (%d, %q), want 303 to /staff/relogin/", recObjDenied.Code, loc)
	}
	if mustReloadCategory(t, root.ID).Numchild != 1 {
		t.Fatal("expected root Numchild unchanged after per-object denied AddChildView")
	}
}

func TestCategoryTreeLocaleInvariants(t *testing.T) {
	env := newCategoryTestEnv(t, &testCategoryUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}, newTestPermTester(true))
	qs := categoryQS(t)

	nlRoot := &categories.Category{
		Name: "Elektronica",
		Slug: "elektronica",
		TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
			Locale: &translations.Locale{LanguageTag: (trans.NewTag("nl", countries.BE))},
		},
	}
	deRoot := &categories.Category{
		Name: "Elektronik",
		Slug: "elektronik",
		TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
			Locale: &translations.Locale{LanguageTag: (trans.FromCountry(countries.DE))},
		},
	}
	if err := qs.AddRoots(nlRoot, deRoot); err != nil {
		t.Fatalf("AddRoots failed: %v", err)
	}

	// 1. Adding child without explicit Locale inherits parent's locale (nl)
	nlChild := &categories.Category{Name: "Telefoons", Slug: "telefoons"}
	if err := nlRoot.AddChild(t.Context(), nlChild); err != nil {
		t.Fatalf("AddChild under nlRoot failed: %v", err)
	}
	reloadedChild := mustReloadCategory(t, nlChild.ID)
	if reloadedChild.Locale == nil || reloadedChild.Locale.LanguageTag.String() != "nl-BE" {
		t.Fatalf("inherited child locale = %v, want nl-BE", reloadedChild.Locale)
	}

	// 2. Adding child with mismatched locale (DE) under nlRoot is rejected
	deChildUnderNL := &categories.Category{
		Name: "Handys",
		Slug: "handys",
		TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
			Locale: &translations.Locale{LanguageTag: (trans.FromCountry(countries.DE))},
		},
	}
	if err := nlRoot.AddChild(t.Context(), deChildUnderNL); err == nil {
		t.Fatal("expected error adding German child under Dutch parent")
	}

	// 3. Moving a German child under a Dutch parent is rejected
	deChild := &categories.Category{Name: "Telefone", Slug: "telefone"}
	if err := deRoot.AddChild(t.Context(), deChild); err != nil {
		t.Fatalf("AddChild under deRoot failed: %v", err)
	}
	if err := qs.MoveNode(deChild, nlRoot); err == nil {
		t.Fatal("expected error moving German node under Dutch parent")
	}

	// 4. Children list view ignores ?__loc=de and does not render locale switcher
	recChildren := env.get(fmt.Sprintf("/staff/apps/shop/category/%d/?__loc=de", nlRoot.ID))
	if recChildren.Code != http.StatusOK {
		t.Fatalf("GET nlRoot children -> %d: %s", recChildren.Code, recChildren.Body.String())
	}
	body := recChildren.Body.String()
	if !strings.Contains(body, "Telefoons") {
		t.Fatal("expected Dutch child 'Telefoons' to remain visible even with ?__loc=de")
	}
	docChildren := env.parseHTML(recChildren)
	if docChildren.Find(`.translatable-mixin--locale-selector[data-locale="nl-BE"]`).Length() == 0 {
		t.Fatal("expected read-only locale display badge for nl-BE on children list view")
	}
	if docChildren.Find(`a.translatable-mixin--locale-selector--locale`).Length() != 0 {
		t.Fatal("did not expect interactive locale switcher links on children list view")
	}

	// 5. Admin POST AddChild without query param inherits Dutch parent locale
	recAdd := env.postForm(fmt.Sprintf("/staff/apps/shop/category/add/%d/", nlRoot.ID), url.Values{
		"Name": {"LaptopsNL"},
		"Slug": {"laptops-nl"},
	})
	if recAdd.Code != http.StatusSeeOther {
		t.Fatalf("POST AddChild under nlRoot -> %d: %s", recAdd.Code, recAdd.Body.String())
	}
	nlLaptops, err := qs.Filter("Slug", "laptops-nl").Get()
	if err != nil {
		t.Fatalf("failed to fetch laptops-nl: %v", err)
	}
	if nlLaptops.Object.Locale == nil || nlLaptops.Object.Locale.LanguageTag.String() != "nl-BE" {
		t.Fatalf("admin AddChild locale = %v, want nl-BE", nlLaptops.Object.Locale)
	}

	// 6. Menu JSON filters roots by ?__loc= while children stay scoped to parent
	type menuResp struct {
		ParentItem *struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"parent_item"`
		Items []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"items"`
	}

	env.App.Settings.Set(trans.APPVAR_TRANSLATIONS_LOCALES, []trans.Tag{trans.NewTag("nl", countries.BE), trans.FromCountry(countries.DE)})

	recNLMenu := env.get("/staff/apps/shop/category/menu/?__loc=nl-BE")
	if recNLMenu.Code != http.StatusOK {
		t.Fatalf("GET nl-BE menu -> %d: %s", recNLMenu.Code, recNLMenu.Body.String())
	}
	var nlMenu menuResp
	if err := json.Unmarshal(recNLMenu.Body.Bytes(), &nlMenu); err != nil {
		t.Fatalf("unmarshal nl-BE menu: %v", err)
	}
	if len(nlMenu.Items) != 1 || nlMenu.Items[0].Title != "Elektronica" {
		t.Fatalf("nl-BE root menu items = %+v, want [Elektronica]", nlMenu.Items)
	}

	recDEMenu := env.get("/staff/apps/shop/category/menu/?__loc=DE")
	if recDEMenu.Code != http.StatusOK {
		t.Fatalf("GET DE menu -> %d: %s", recDEMenu.Code, recDEMenu.Body.String())
	}
	var deMenu menuResp
	if err := json.Unmarshal(recDEMenu.Body.Bytes(), &deMenu); err != nil {
		t.Fatalf("unmarshal de menu: %v", err)
	}
	if len(deMenu.Items) != 1 || deMenu.Items[0].Title != "Elektronik" {
		t.Fatalf("de root menu items = %+v, want [Elektronik]", deMenu.Items)
	}

	// Drilling into nlRoot ignores ?__loc=de and returns nlRoot's children
	recNLChildrenMenu := env.get(fmt.Sprintf("/staff/apps/shop/category/menu/?treenode_id=%d&__loc=de", nlRoot.ID))
	if recNLChildrenMenu.Code != http.StatusOK {
		t.Fatalf("GET nlRoot children menu -> %d: %s", recNLChildrenMenu.Code, recNLChildrenMenu.Body.String())
	}
	var nlChildrenMenu menuResp
	if err := json.Unmarshal(recNLChildrenMenu.Body.Bytes(), &nlChildrenMenu); err != nil {
		t.Fatalf("unmarshal nlRoot children menu: %v", err)
	}
	if len(nlChildrenMenu.Items) != 2 {
		t.Fatalf("nlRoot children menu items = %+v, want 2 Dutch children", nlChildrenMenu.Items)
	}

	// 7. Sidebar menu renders telepath-packed treemenu-filters with MenuLocaleFilter when multiple locales are configured
	recHome := env.get("/staff/")
	if recHome.Code != http.StatusOK {
		t.Fatalf("GET /staff/ -> %d", recHome.Code)
	}
	docHome := env.parseHTML(recHome)
	filterForm := docHome.Find(`form[data-controller="treemenu-filters"]`)
	if filterForm.Length() != 1 {
		t.Fatalf("expected 1 treemenu-filters form, got %d", filterForm.Length())
	}
	packed, _ := filterForm.Attr("data-treemenu-filters-filters-value")
	if !strings.Contains(packed, "django.translations.MenuLocaleFilter") || !strings.Contains(packed, "__loc") {
		t.Fatalf("unexpected telepath packed menu filters: %s", packed)
	}
}

func registerCategoryChooserTemplates(t *testing.T) {
	t.Helper()
	chooserTplDir := filepath.Join("..", "..", "chooser", "assets", "templates")
	tpl.Add(tpl.Config{
		AppName: "chooser",
		FS:      os.DirFS(chooserTplDir),
	})
	treenodeTplDir := filepath.Join("..", "..", "treenode", "assets", "templates")
	tpl.Add(tpl.Config{
		AppName: "treenode",
		FS:      os.DirFS(treenodeTplDir),
	})
}

func TestCategoryTreeLocaleSpecificCreation(t *testing.T) {
	nlBE := trans.NewTag("nl", countries.BE)
	deDE := trans.FromCountry(countries.DE)

	env := newCategoryTestEnv(
		t,
		&testCategoryUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
	)
	env.App.Settings.Set(trans.APPVAR_TRANSLATIONS_LOCALES, []trans.Tag{nlBE, deDE})
	env.App.Settings.Set(trans.APPVAR_TRANSLATIONS_DEFAULT_LOCALE, nlBE)

	registerCategoryChooserTemplates(t)

	qs := categoryQS(t)

	// 1. Root list view with ?__loc=DE renders locale switcher and propagates __loc=DE to Add Root link.
	recListDE := env.get("/staff/apps/shop/category/?__loc=DE")
	if recListDE.Code != http.StatusOK {
		t.Fatalf("GET root list DE -> %d: %s", recListDE.Code, recListDE.Body.String())
	}
	assertNoAdminURLLeaks(t, recListDE.Body.String())
	if !strings.Contains(recListDE.Body.String(), "translatable-mixin--locale-selector") {
		t.Fatal("expected locale selector on root category list")
	}
	docListDE := env.parseHTML(recListDE)
	addRootLinkDE, exists := docListDE.Find(`a[href^="/staff/apps/shop/category/add/"]`).Attr("href")
	if !exists {
		t.Fatalf("expected Add Root Category link on DE list; body:\n%s", recListDE.Body.String())
	}
	addRootParsed, err := url.Parse(addRootLinkDE)
	if err != nil {
		t.Fatalf("parse Add Root href %q: %v", addRootLinkDE, err)
	}
	if gotLoc := addRootParsed.Query().Get(translations.LOCALE_PARAM); gotLoc != "DE" {
		t.Fatalf("Add Root href %q missing __loc=DE (got %q)", addRootLinkDE, gotLoc)
	}

	// 2. GET + POST Add Root with ?__loc=DE persists a German root category with non-zero TranslationKey.
	recGetAddDE := env.get("/staff/apps/shop/category/add/?__loc=DE")
	if recGetAddDE.Code != http.StatusOK {
		t.Fatalf("GET add root DE -> %d: %s", recGetAddDE.Code, recGetAddDE.Body.String())
	}
	recPostDE := env.postForm("/staff/apps/shop/category/add/?__loc=DE", url.Values{
		"Name": {"Elektronik"},
		"Slug": {"elektronik"},
	})
	if recPostDE.Code != http.StatusSeeOther {
		t.Fatalf("POST add root DE -> %d: %s", recPostDE.Code, recPostDE.Body.String())
	}
	deRootRow, err := qs.Filter("Slug", "elektronik").Get()
	if err != nil {
		t.Fatalf("query German root category: %v", err)
	}
	deRoot := deRootRow.Object
	if deRoot.Locale == nil || deRoot.Locale.LanguageTag != deDE {
		t.Fatalf("German root Locale = %v, want %v", deRoot.Locale, deDE)
	}
	if attrs.IsZero(deRoot.TranslationKey) {
		t.Fatal("expected non-zero TranslationKey on German root category")
	}

	// 3. POST Add Root with ?__loc=nl-BE persists a Dutch root category with distinct TranslationKey.
	recPostNL := env.postForm("/staff/apps/shop/category/add/?__loc=nl-BE", url.Values{
		"Name": {"Elektronica"},
		"Slug": {"elektronica"},
	})
	if recPostNL.Code != http.StatusSeeOther {
		t.Fatalf("POST add root nl-BE -> %d: %s", recPostNL.Code, recPostNL.Body.String())
	}
	nlRootRow, err := qs.Filter("Slug", "elektronica").Get()
	if err != nil {
		t.Fatalf("query Dutch root category: %v", err)
	}
	nlRoot := nlRootRow.Object
	if nlRoot.Locale == nil || nlRoot.Locale.LanguageTag != nlBE {
		t.Fatalf("Dutch root Locale = %v, want %v", nlRoot.Locale, nlBE)
	}
	if attrs.IsZero(nlRoot.TranslationKey) || nlRoot.TranslationKey == deRoot.TranslationKey {
		t.Fatalf("Dutch root TranslationKey = %q (deRoot = %q), want distinct non-zero ULID", nlRoot.TranslationKey, deRoot.TranslationKey)
	}

	// 4. POST Add Root without ?__loc= falls back to configured default locale (nl-BE).
	recPostDefault := env.postForm("/staff/apps/shop/category/add/", url.Values{
		"Name": {"Boeken"},
		"Slug": {"boeken"},
	})
	if recPostDefault.Code != http.StatusSeeOther {
		t.Fatalf("POST add root default -> %d: %s", recPostDefault.Code, recPostDefault.Body.String())
	}
	defaultRootRow, err := qs.Filter("Slug", "boeken").Get()
	if err != nil {
		t.Fatalf("query default root category: %v", err)
	}
	if defaultRootRow.Object.Locale == nil || defaultRootRow.Object.Locale.LanguageTag != nlBE {
		t.Fatalf("default root Locale = %v, want %v", defaultRootRow.Object.Locale, nlBE)
	}

	// 5. Root list filters strictly by ?__loc= after creation.
	recFilteredDE := env.get("/staff/apps/shop/category/?__loc=DE")
	if recFilteredDE.Code != http.StatusOK {
		t.Fatalf("GET filtered DE list -> %d", recFilteredDE.Code)
	}
	if !strings.Contains(recFilteredDE.Body.String(), "Elektronik") ||
		strings.Contains(recFilteredDE.Body.String(), "Elektronica") ||
		strings.Contains(recFilteredDE.Body.String(), "Boeken") {
		t.Fatalf("DE root list should contain only Elektronik; body:\n%s", recFilteredDE.Body.String())
	}

	recFilteredNL := env.get("/staff/apps/shop/category/?__loc=nl-BE")
	if recFilteredNL.Code != http.StatusOK {
		t.Fatalf("GET filtered nl-BE list -> %d", recFilteredNL.Code)
	}
	if !strings.Contains(recFilteredNL.Body.String(), "Elektronica") ||
		!strings.Contains(recFilteredNL.Body.String(), "Boeken") ||
		strings.Contains(recFilteredNL.Body.String(), "Elektronik") {
		t.Fatalf("nl-BE root list should contain Elektronica & Boeken only; body:\n%s", recFilteredNL.Body.String())
	}

	// 6. Children list of German root propagates __loc=DE onto the Add Child action link.
	recDEChildren := env.get(fmt.Sprintf("/staff/apps/shop/category/%d/", deRoot.ID))
	if recDEChildren.Code != http.StatusOK {
		t.Fatalf("GET German children list -> %d: %s", recDEChildren.Code, recDEChildren.Body.String())
	}
	docDEChildren := env.parseHTML(recDEChildren)
	addChildHref, ok := docDEChildren.Find(fmt.Sprintf(`.page-actions a[href^="/staff/apps/shop/category/add/%d/"]`, deRoot.ID)).Attr("href")
	if !ok {
		t.Fatalf("expected Add Child header action for German root %d", deRoot.ID)
	}
	addChildParsed, err := url.Parse(addChildHref)
	if err != nil {
		t.Fatalf("parse Add Child href %q: %v", addChildHref, err)
	}
	if gotLoc := addChildParsed.Query().Get(translations.LOCALE_PARAM); gotLoc != deDE.String() {
		t.Fatalf("Add Child href %q __loc = %q, want %q", addChildHref, gotLoc, deDE.String())
	}

	// 7. POST Add Child under German root with matching ?__loc=DE persists a German child.
	recChildDE := env.postForm(fmt.Sprintf("/staff/apps/shop/category/add/%d/?__loc=DE", deRoot.ID), url.Values{
		"Name": {"Handys"},
		"Slug": {"handys"},
	})
	if recChildDE.Code != http.StatusSeeOther {
		t.Fatalf("POST German child -> %d: %s", recChildDE.Code, recChildDE.Body.String())
	}
	deChildRow, err := qs.Filter("Slug", "handys").Get()
	if err != nil {
		t.Fatalf("query German child category: %v", err)
	}
	if deChildRow.Object.Locale == nil || deChildRow.Object.Locale.LanguageTag != deDE {
		t.Fatalf("German child Locale = %v, want %v", deChildRow.Object.Locale, deDE)
	}
	if deChildRow.Object.Depth != 1 || attrs.IsZero(deChildRow.Object.TranslationKey) {
		t.Fatalf("unexpected German child tree/translation fields: %+v", deChildRow.Object)
	}

	// 8. POST Add Child under Dutch root with mismatched ?__loc=DE is rejected without persisting.
	recMismatch := env.postForm(fmt.Sprintf("/staff/apps/shop/category/add/%d/?__loc=DE", nlRoot.ID), url.Values{
		"Name": {"Falsch"},
		"Slug": {"falsch"},
	})
	if recMismatch.Code != http.StatusOK {
		t.Fatalf("POST mismatched child -> %d, want 200 form error re-render", recMismatch.Code)
	}
	if cnt, err := qs.Filter("Slug", "falsch").Count(); err != nil || cnt != 0 {
		t.Fatalf("mismatched child should not be persisted (count=%d, err=%v)", cnt, err)
	}
	if reloadedNL := mustReloadCategory(t, nlRoot.ID); reloadedNL.Numchild != 0 {
		t.Fatalf("nlRoot.Numchild = %d after rejected child POST, want 0", reloadedNL.Numchild)
	}

	// 9. Category chooser create & list honor ?__loc=DE.
	recChooserCreate := env.postForm("/staff/apps/shop/category/chooser/create/?__loc=DE", url.Values{
		"chooser_form-Name": {"Audio DE"},
		"chooser_form-Slug": {"audio-de"},
	})
	if recChooserCreate.Code != http.StatusOK {
		t.Fatalf("POST chooser create DE -> %d: %s", recChooserCreate.Code, recChooserCreate.Body.String())
	}
	var chooserCreateResp chooser.ChooserResponse
	if err := json.Unmarshal(recChooserCreate.Body.Bytes(), &chooserCreateResp); err != nil {
		t.Fatalf("decode chooser create JSON: %v (body=%s)", err, recChooserCreate.Body.String())
	}
	if chooserCreateResp.PK == nil {
		t.Fatalf("expected chooser create response PK, got %+v", chooserCreateResp)
	}
	chooserCatRow, err := qs.Filter("Slug", "audio-de").Get()
	if err != nil {
		t.Fatalf("query chooser-created German category: %v", err)
	}
	if chooserCatRow.Object.Locale == nil || chooserCatRow.Object.Locale.LanguageTag != deDE {
		t.Fatalf("chooser-created category Locale = %v, want %v", chooserCatRow.Object.Locale, deDE)
	}
	if attrs.IsZero(chooserCatRow.Object.TranslationKey) {
		t.Fatal("expected non-zero TranslationKey on chooser-created category")
	}

	recChooserListDE := env.get("/staff/apps/shop/category/chooser/list/?__loc=DE")
	if recChooserListDE.Code != http.StatusOK {
		t.Fatalf("GET chooser list DE -> %d: %s", recChooserListDE.Code, recChooserListDE.Body.String())
	}
	var chooserListResp chooser.ChooserResponse
	if err := json.Unmarshal(recChooserListDE.Body.Bytes(), &chooserListResp); err != nil {
		t.Fatalf("decode chooser list JSON: %v", err)
	}
	if !strings.Contains(chooserListResp.HTML, "Elektronik") || !strings.Contains(chooserListResp.HTML, "Audio DE") {
		t.Fatalf("expected German categories in DE chooser list:\n%s", chooserListResp.HTML)
	}
	if strings.Contains(chooserListResp.HTML, "Elektronica") || strings.Contains(chooserListResp.HTML, "Boeken") {
		t.Fatalf("DE chooser list leaked Dutch categories:\n%s", chooserListResp.HTML)
	}
}

func TestCategoryTreeAdminEditView(t *testing.T) {
	env := newCategoryTestEnv(
		t,
		&testCategoryUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
	)

	qs := categoryQS(t)
	electronics := &categories.Category{Name: "Electronics", Slug: "electronics"}
	if err := qs.AddRoot(electronics); err != nil {
		t.Fatalf("AddRoot failed: %v", err)
	}
	phones := &categories.Category{Name: "Phones", Slug: "phones"}
	if err := qs.AddChildren(electronics, phones); err != nil {
		t.Fatalf("AddChildren phones failed: %v", err)
	}
	smartphones := &categories.Category{Name: "Smartphones", Slug: "smartphones"}
	if err := qs.AddChildren(phones, smartphones); err != nil {
		t.Fatalf("AddChildren smartphones failed: %v", err)
	}

	// 1. GET edit view for a child category renders Name, Slug, readonly URLPath, breadcrumbs, BackURL, and Delete link.
	editPhonesURL := fmt.Sprintf("/staff/apps/shop/category/edit/%d/", phones.ID)
	recGet := env.get(editPhonesURL)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET %s -> %d: %s", editPhonesURL, recGet.Code, recGet.Body.String())
	}
	assertNoAdminURLLeaks(t, recGet.Body.String())
	doc := env.parseHTML(recGet)
	if h := doc.Find("#content__header").Text(); !strings.Contains(h, `Edit Category "Phones"`) {
		t.Fatalf("edit header = %q, want Edit Category \"Phones\"", h)
	}
	if val, _ := doc.Find(`input[name="Name"]`).Attr("value"); val != "Phones" {
		t.Fatalf("Name input value = %q, want Phones", val)
	}
	if val, _ := doc.Find(`input[name="Slug"]`).Attr("value"); val != "phones" {
		t.Fatalf("Slug input value = %q, want phones", val)
	}
	urlPathInput := doc.Find(`input[name="URLPath"]`)
	if urlPathInput.Length() == 0 {
		t.Fatal("expected readonly URLPath input on edit form")
	}
	if val, _ := urlPathInput.Attr("value"); val != "/electronics/phones" {
		t.Fatalf("URLPath input value = %q, want /electronics/phones", val)
	}
	if _, hasReadOnly := urlPathInput.Attr("readonly"); !hasReadOnly {
		t.Fatal("expected URLPath input to have readonly attribute")
	}
	wantParentBack := fmt.Sprintf("/staff/apps/shop/category/%d/?__loc=en", electronics.ID)
	if doc.Find(fmt.Sprintf(`a[href="%s"]`, wantParentBack)).Length() == 0 {
		t.Fatalf("expected BackURL/breadcrumb link %q on edit page", wantParentBack)
	}
	if doc.Find(fmt.Sprintf(`a[href="/staff/apps/shop/category/delete/%d/"]`, phones.ID)).Length() == 0 {
		t.Fatal("expected Delete link on edit page")
	}

	// 2. POST edit child Name + Slug (attempting to tamper with URLPath) updates URLPath and cascades to descendants.
	origPath, origDepth, origNumchild := phones.Path, phones.Depth, phones.Numchild
	recPost := env.postForm(editPhonesURL, url.Values{
		"Name":    {"Mobile Phones"},
		"Slug":    {"mobile-phones"},
		"URLPath": {"/tampered/path"},
	})
	if recPost.Code != http.StatusSeeOther || recPost.Header().Get("Location") != wantParentBack {
		t.Fatalf("POST %s -> (%d, %q), want (303, %q)", editPhonesURL, recPost.Code, recPost.Header().Get("Location"), wantParentBack)
	}

	reloadedPhones := mustReloadCategory(t, phones.ID)
	if reloadedPhones.Name != "Mobile Phones" || reloadedPhones.Slug != "mobile-phones" {
		t.Fatalf("updated phones = %+v", reloadedPhones)
	}
	if reloadedPhones.URLPath != "/electronics/mobile-phones" {
		t.Fatalf("reloadedPhones.URLPath = %q, want /electronics/mobile-phones", reloadedPhones.URLPath)
	}
	if reloadedPhones.Path != origPath || reloadedPhones.Depth != origDepth || reloadedPhones.Numchild != origNumchild {
		t.Fatalf("tree metadata mutated during edit: got (%q, %d, %d), want (%q, %d, %d)",
			reloadedPhones.Path, reloadedPhones.Depth, reloadedPhones.Numchild, origPath, origDepth, origNumchild)
	}
	reloadedSmart := mustReloadCategory(t, smartphones.ID)
	if reloadedSmart.URLPath != "/electronics/mobile-phones/smartphones" {
		t.Fatalf("descendant URLPath did not cascade: got %q, want /electronics/mobile-phones/smartphones", reloadedSmart.URLPath)
	}

	// 3. POST edit root without _next redirects to root list with __loc and cascades to entire subtree.
	editRootURL := fmt.Sprintf("/staff/apps/shop/category/edit/%d/", electronics.ID)
	recPostRoot := env.postForm(editRootURL, url.Values{
		"Name": {"Tech"},
		"Slug": {"tech"},
	})
	if recPostRoot.Code != http.StatusSeeOther || recPostRoot.Header().Get("Location") != "/staff/apps/shop/category/?__loc=en" {
		t.Fatalf("POST root edit -> (%d, %q), want (303, /staff/apps/shop/category/?__loc=en)", recPostRoot.Code, recPostRoot.Header().Get("Location"))
	}
	if got := mustReloadCategory(t, smartphones.ID).URLPath; got != "/tech/mobile-phones/smartphones" {
		t.Fatalf("grandchild URLPath after root slug edit = %q, want /tech/mobile-phones/smartphones", got)
	}

	// 4. POST edit with _next honors _next.
	customNext := fmt.Sprintf("/staff/apps/shop/category/%d/?__loc=en", phones.ID)
	recNext := env.postForm(editPhonesURL, url.Values{
		"Name":  {"Handsets"},
		"Slug":  {"handsets"},
		"_next": {customNext},
	})
	if recNext.Code != http.StatusSeeOther || recNext.Header().Get("Location") != customNext {
		t.Fatalf("POST edit with _next -> (%d, %q), want (303, %q)", recNext.Code, recNext.Header().Get("Location"), customNext)
	}

	// 5. Validation error on blank Name re-renders 200 without saving.
	recInvalid := env.postForm(editPhonesURL, url.Values{
		"Name": {""},
		"Slug": {"handsets"},
	})
	if recInvalid.Code != http.StatusOK {
		t.Fatalf("POST invalid edit -> %d, want 200", recInvalid.Code)
	}
	if got := mustReloadCategory(t, phones.ID).Name; got != "Handsets" {
		t.Fatalf("invalid POST mutated Name to %q", got)
	}

	// 6. Nonexistent / invalid ID -> 404 / 400.
	if rec := env.get("/staff/apps/shop/category/edit/99999/"); rec.Code != http.StatusNotFound {
		t.Fatalf("GET nonexistent edit -> %d, want 404", rec.Code)
	}
	if rec := env.get("/staff/apps/shop/category/edit/not-an-id/"); rec.Code != http.StatusBadRequest {
		t.Fatalf("GET invalid edit -> %d, want 400", rec.Code)
	}
}

func TestCategoryTreeAdminEditViewUnauthorized(t *testing.T) {
	deniedPerms := newTestPermTester(false)
	deniedPerms.AllowAdmin = false
	deniedEnv := newCategoryTestEnv(
		t,
		&testCategoryUser{ID: 2, Username: "viewer", LoggedIn: true, IsAdministrator: false},
		deniedPerms,
	)

	qs := categoryQS(t)
	root := &categories.Category{Name: "Games", Slug: "games"}
	if err := qs.AddRoot(root); err != nil {
		t.Fatalf("AddRoot failed: %v", err)
	}

	if rec := deniedEnv.get(fmt.Sprintf("/staff/apps/shop/category/edit/%d/", root.ID)); rec.Code != http.StatusSeeOther {
		t.Fatalf("unauthorized GET edit -> %d, want 303 login redirect", rec.Code)
	}
	if rec := deniedEnv.get("/staff/apps/shop/category/edit/99999/"); rec.Code != http.StatusSeeOther {
		t.Fatalf("unauthorized GET nonexistent edit -> %d, want 303 login redirect", rec.Code)
	}
}

func TestCategoryTreeAdminMoveView(t *testing.T) {
	env := newCategoryTestEnv(
		t,
		&testCategoryUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
	)

	qs := categoryQS(t)
	electronics := &categories.Category{Name: "Electronics", Slug: "electronics"}
	books := &categories.Category{Name: "Books", Slug: "books"}
	if err := qs.AddRoots(electronics, books); err != nil {
		t.Fatalf("AddRoots failed: %v", err)
	}
	phones := &categories.Category{Name: "Phones", Slug: "phones"}
	if err := qs.AddChildren(electronics, phones); err != nil {
		t.Fatalf("AddChildren phones failed: %v", err)
	}
	smartphones := &categories.Category{Name: "Smartphones", Slug: "smartphones"}
	if err := qs.AddChildren(phones, smartphones); err != nil {
		t.Fatalf("AddChildren smartphones failed: %v", err)
	}

	// 1. Root node cannot be moved -> 400.
	if recRoot := env.get(fmt.Sprintf("/staff/apps/shop/category/move/%d/", electronics.ID)); recRoot.Code != http.StatusBadRequest {
		t.Fatalf("GET move root -> %d, want 400", recRoot.Code)
	}

	// 2. GET move form for child (Phones) renders chooser field, breadcrumbs, and BackURL.
	movePhonesURL := fmt.Sprintf("/staff/apps/shop/category/move/%d/", phones.ID)
	recGet := env.get(movePhonesURL)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET %s -> %d: %s", movePhonesURL, recGet.Code, recGet.Body.String())
	}
	assertNoAdminURLLeaks(t, recGet.Body.String())
	doc := env.parseHTML(recGet)
	if h := doc.Find("#content__header").Text(); !strings.Contains(h, `Move Category "Phones`) {
		t.Fatalf("move header = %q", h)
	}
	if doc.Find(`input[name="new-parent"]`).Length() == 0 {
		t.Fatal("expected new-parent chooser input on move form")
	}

	// 3. POST moving Phones under itself, its direct child (Smartphones), or deep grandchild (Flagships) re-renders 200 with form error.
	flagships := &categories.Category{Name: "Flagships", Slug: "flagships"}
	if err := qs.AddChildren(smartphones, flagships); err != nil {
		t.Fatalf("AddChildren flagships failed: %v", err)
	}
	for _, target := range []struct {
		name string
		id   uint64
	}{
		{"self", phones.ID},
		{"direct child", smartphones.ID},
		{"grandchild", flagships.ID},
	} {
		recReject := env.postForm(movePhonesURL, url.Values{
			"new-parent": {fmt.Sprint(target.id)},
		})
		if recReject.Code != http.StatusOK {
			t.Fatalf("POST move under %s -> %d, want 200 form error", target.name, recReject.Code)
		}
		if got := mustReloadCategory(t, phones.ID).URLPath; got != "/electronics/phones" {
			t.Fatalf("Phones moved despite %s rejection: URLPath=%q", target.name, got)
		}
		if got := mustReloadCategory(t, flagships.ID).URLPath; got != "/electronics/phones/smartphones/flagships" {
			t.Fatalf("Flagships URLPath mutated after %s rejection: %q", target.name, got)
		}
	}

	// 4. POST moving 3-level subtree (Phones -> Smartphones -> Flagships) under Books/TechBooks shifts Depth and cascades URLPath across all levels.
	techBooks := &categories.Category{Name: "Tech Books", Slug: "tech-books"}
	if err := qs.AddChildren(books, techBooks); err != nil {
		t.Fatalf("AddChildren techBooks failed: %v", err)
	}
	wantTechBooksURL := fmt.Sprintf("/staff/apps/shop/category/%d/?__loc=en", techBooks.ID)
	recMove := env.postForm(movePhonesURL, url.Values{
		"new-parent": {fmt.Sprint(techBooks.ID)},
	})
	if recMove.Code != http.StatusSeeOther || recMove.Header().Get("Location") != wantTechBooksURL {
		t.Fatalf("POST move Phones -> TechBooks = (%d, %q), want (303, %q)", recMove.Code, recMove.Header().Get("Location"), wantTechBooksURL)
	}
	if got := mustReloadCategory(t, electronics.ID).Numchild; got != 0 {
		t.Fatalf("Electronics.Numchild = %d, want 0", got)
	}
	if got := mustReloadCategory(t, techBooks.ID).Numchild; got != 1 {
		t.Fatalf("TechBooks.Numchild = %d, want 1", got)
	}
	if got := mustReloadCategory(t, phones.ID); got.URLPath != "/books/tech-books/phones" || got.Depth != 2 {
		t.Fatalf("Phones = (URLPath=%q, Depth=%d), want (/books/tech-books/phones, 2)", got.URLPath, got.Depth)
	}
	if got := mustReloadCategory(t, smartphones.ID); got.URLPath != "/books/tech-books/phones/smartphones" || got.Depth != 3 {
		t.Fatalf("Smartphones = (URLPath=%q, Depth=%d), want (/books/tech-books/phones/smartphones, 3)", got.URLPath, got.Depth)
	}
	if got := mustReloadCategory(t, flagships.ID); got.URLPath != "/books/tech-books/phones/smartphones/flagships" || got.Depth != 4 {
		t.Fatalf("Flagships = (URLPath=%q, Depth=%d), want (/books/tech-books/phones/smartphones/flagships, 4)", got.URLPath, got.Depth)
	}

	// 5. Cross-locale move is rejected automatically by TranslatableMixinBeforeMoveNode (re-renders 200).
	deRoot := &categories.Category{
		Name: "Elektronik",
		Slug: "elektronik",
		TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
			Locale: &translations.Locale{LanguageTag: trans.German},
		},
	}
	if err := qs.AddRoot(deRoot); err != nil {
		t.Fatalf("AddRoot deRoot failed: %v", err)
	}
	recCross := env.postForm(movePhonesURL, url.Values{
		"new-parent": {fmt.Sprint(deRoot.ID)},
	})
	if recCross.Code != http.StatusOK {
		t.Fatalf("POST cross-locale move -> %d, want 200 form error", recCross.Code)
	}
	if got := mustReloadCategory(t, phones.ID).URLPath; got != "/books/tech-books/phones" {
		t.Fatalf("Phones moved across locales: URLPath=%q", got)
	}

	// 6. Nonexistent -> 404, invalid ID -> 400.
	if rec := env.get("/staff/apps/shop/category/move/99999/"); rec.Code != http.StatusNotFound {
		t.Fatalf("GET nonexistent move -> %d, want 404", rec.Code)
	}
	if rec := env.get("/staff/apps/shop/category/move/not-an-id/"); rec.Code != http.StatusBadRequest {
		t.Fatalf("GET invalid move -> %d, want 400", rec.Code)
	}
}

func TestCategoryTreeAdminMoveAndDeletePermissions(t *testing.T) {
	perms := newTestPermTester(false)
	perms.AllowAdmin = false
	perms.Allowed["staff:access_admin"] = true
	perms.Allowed["staff:view_list"] = true

	user := &testCategoryUser{ID: 11, Username: "restricted", LoggedIn: true, IsAdministrator: false}
	env := newCategoryTestEnv(t, user, perms)

	qs := categoryQS(t)
	electronics := &categories.Category{Name: "Electronics", Slug: "electronics"}
	books := &categories.Category{Name: "Books", Slug: "books"}
	if err := qs.AddRoots(electronics, books); err != nil {
		t.Fatal(err)
	}
	phones := &categories.Category{Name: "Phones", Slug: "phones"}
	if err := qs.AddChildren(electronics, phones); err != nil {
		t.Fatal(err)
	}
	smartphones := &categories.Category{Name: "Smartphones", Slug: "smartphones"}
	if err := qs.AddChildren(phones, smartphones); err != nil {
		t.Fatal(err)
	}

	movePhonesURL := fmt.Sprintf("/staff/apps/shop/category/move/%d/", phones.ID)
	delPhonesURL := fmt.Sprintf("/staff/apps/shop/category/delete/%d/", phones.ID)

	// 1. Denied model-level move -> GET/POST existing and nonexistent redirect to login without probing.
	for _, targetURL := range []string{movePhonesURL, "/staff/apps/shop/category/move/99999/"} {
		if rec := env.get(targetURL); rec.Code != http.StatusSeeOther {
			t.Fatalf("unauthorized GET %s -> %d, want 303", targetURL, rec.Code)
		}
		if rec := env.postForm(targetURL, url.Values{"new-parent": {fmt.Sprint(books.ID)}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("unauthorized POST %s -> %d, want 303", targetURL, rec.Code)
		}
	}

	// 2. Model-level move allowed, destination Books denied -> POST redirects 303, category not moved.
	perms.Allowed["staff:move"] = true
	perms.ObjectCheck = func(_ *http.Request, obj any, perm string) (bool, bool) {
		if perm == "staff:move" {
			if c, ok := obj.(*categories.Category); ok && c != nil && c.ID == books.ID {
				return true, false
			}
		}
		return false, false
	}
	if rec := env.postForm(movePhonesURL, url.Values{"new-parent": {fmt.Sprint(books.ID)}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("destination-denied POST move -> %d, want 303", rec.Code)
	}
	if got := mustReloadCategory(t, phones.ID).URLPath; got != "/electronics/phones" {
		t.Fatalf("Phones moved into denied destination: URLPath=%q", got)
	}

	// 3. Delete allowed on Phones, denied on descendant Smartphones -> GET & POST redirect 303, nothing deleted.
	perms.Allowed["staff:delete"] = true
	perms.ObjectCheck = func(_ *http.Request, obj any, perm string) (bool, bool) {
		if perm == "staff:delete" {
			if c, ok := obj.(*categories.Category); ok && c != nil && c.ID == smartphones.ID {
				return true, false
			}
		}
		return false, false
	}
	if rec := env.get(delPhonesURL); rec.Code != http.StatusSeeOther {
		t.Fatalf("descendant-denied GET delete -> %d, want 303", rec.Code)
	}
	if rec := env.postForm(delPhonesURL, url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("descendant-denied POST delete -> %d, want 303", rec.Code)
	}
	if !categoryExists(t, phones.ID) || !categoryExists(t, smartphones.ID) {
		t.Fatal("protected descendant did not prevent category subtree deletion")
	}
}
