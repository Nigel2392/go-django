//go:build test
// +build test

package treenode_test

import (
	"context"
	stderrors "errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components"
	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/contrib/treenode"
	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/queries/src/models"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/PuerkitoBio/goquery"
	"github.com/a-h/templ"
)

type AdminTreeSection struct {
	models.Model
	treenode.TreeNode[*AdminTreeSection]
	ID       int64  `attrs:"primary;readonly"`
	Title    string `attrs:"label=Title"`
	Category string `attrs:"label=Category;blank"`
	Order    int    `attrs:"label=Order;default=0"`
	Active   bool   `attrs:"label=Active;default=true"`
}

func (s *AdminTreeSection) String() string {
	return s.Title
}

func (s *AdminTreeSection) FieldDefs(ctx context.Context) attrs.Definitions {
	return s.Model.Define(ctx, s,
		attrs.NewField(s, "ID"),
		attrs.NewField(s, "Title"),
		attrs.NewField(s, "Category"),
		attrs.NewField(s, "Order"),
		attrs.NewField(s, "Active"),
		s.TreeNode.Fields,
	)
}

func (s *AdminTreeSection) SaveObject(ctx context.Context, cnf models.SaveConfig) error {
	return s.TreeNode.SaveObject(ctx, cnf)
}

func (s *AdminTreeSection) DeleteObject(ctx context.Context) error {
	return s.TreeNode.DeleteObject(ctx)
}

type AdminTreeSlugNode struct {
	models.Model
	treenode.TreeNode[*AdminTreeSlugNode]
	Key      string `attrs:"primary;max_length=255"`
	Title    string `attrs:"label=Title"`
	Priority int    `attrs:"label=Priority;default=0"`
}

func (n *AdminTreeSlugNode) String() string {
	return n.Title
}

func (n *AdminTreeSlugNode) FieldDefs(ctx context.Context) attrs.Definitions {
	return n.Model.Define(ctx, n,
		attrs.NewField(n, "Key"),
		attrs.NewField(n, "Title"),
		attrs.NewField(n, "Priority"),
		n.TreeNode.Fields,
	)
}

func (n *AdminTreeSlugNode) SaveObject(ctx context.Context, cnf models.SaveConfig) error {
	return n.TreeNode.SaveObject(ctx, cnf)
}

func (n *AdminTreeSlugNode) DeleteObject(ctx context.Context) error {
	return n.TreeNode.DeleteObject(ctx)
}

type AdminTreeAuthor struct {
	ID   int64 `attrs:"primary;readonly"`
	Name string
}

func (a *AdminTreeAuthor) String() string { return a.Name }

func (a *AdminTreeAuthor) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, a,
		attrs.NewField(a, "ID"),
		attrs.NewField(a, "Name"),
	)
}

type AdminTreeDoc struct {
	models.Model
	treenode.TreeNode[*AdminTreeDoc]
	ID     int64  `attrs:"primary;readonly"`
	Title  string `attrs:"label=Title"`
	Author *AdminTreeAuthor
}

func (d *AdminTreeDoc) String() string { return d.Title }

func (d *AdminTreeDoc) FieldDefs(ctx context.Context) attrs.Definitions {
	return d.Model.Define(ctx, d,
		attrs.NewField(d, "ID"),
		attrs.NewField(d, "Title"),
		attrs.NewField(d, "Author", &attrs.Config{
			Column:        "author_id",
			Null:          true,
			Blank:         true,
			RelForeignKey: attrs.Relate(&AdminTreeAuthor{}, "", nil),
		}),
		d.TreeNode.Fields,
	)
}

type AdminPlainItem struct {
	ID    int64 `attrs:"primary;readonly"`
	Title string
}

func (p *AdminPlainItem) String() string { return p.Title }
func (p *AdminPlainItem) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, p, attrs.NewField(p, "ID"), attrs.NewField(p, "Title"))
}

type testAdminUser struct {
	ID              int `attrs:"primary;readonly"`
	Username        string
	LoggedIn        bool
	IsAdministrator bool
}

func (u *testAdminUser) String() string { return u.Username }
func (u *testAdminUser) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*testAdminUser](ctx, u)
}
func (u *testAdminUser) IsAuthenticated() bool { return u.LoggedIn }
func (u *testAdminUser) IsAdmin() bool         { return u.IsAdministrator }

type testViewAuth struct{}

func (*testViewAuth) HandleLogin(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "login-page")
}
func (*testViewAuth) Logout(r *http.Request) error { return nil }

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
	initAdminTestOnce  sync.Once
	origFirstRenderSig signals.Signal[*tpl.TemplateRenderer]
)

func resetAdminTestGlobals(t *testing.T) {
	t.Helper()
	initAdminTestOnce.Do(func() {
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

type testTreeAdminEnv struct {
	t     *testing.T
	App   *django.Application
	Admin *admin.Admin
	Perms *testPermTester
	user  authentication.User
}

func newTestTreeAdminEnv(
	t *testing.T,
	adminName string,
	baseURL string,
	user authentication.User,
	perms *testPermTester,
	cfg treenode.TreeNodeModelOptions[*AdminTreeSection],
) *testTreeAdminEnv {
	t.Helper()
	return newTestTreeAdminEnvModels(
		t,
		adminName,
		baseURL,
		user,
		perms,
		[]attrs.Definer{&AdminTreeSection{}},
		[]admin.ModelConfigOrModel{cfg},
	)
}

func newTestTreeAdminEnvModels(
	t *testing.T,
	adminName string,
	baseURL string,
	user authentication.User,
	perms *testPermTester,
	modelObjects []attrs.Definer,
	cfgs []admin.ModelConfigOrModel,
) *testTreeAdminEnv {
	t.Helper()
	resetAdminTestGlobals(t)

	_, db := testdb.Open()
	if perms != nil {
		permissions.Tester = perms
	}

	adminSite := admin.NewAdmin(adminName, baseURL, admin.Config{
		Dependencies: []string{"messages"},
		HomeView:     admin.HomeView,
		SearchView:   admin.SearchView,
		Authenticate: &testViewAuth{},
	})

	contentApp := apps.NewAppConfig("content")
	contentApp.ModelObjects = modelObjects

	regApp := apps.NewAppConfig("_test_treenode_reg")
	regApp.Init = func(django.Settings) error {
		return adminSite.Register(&admin.Application{
			Name:  "content",
			Label: trans.S("Content"),
		}, cfgs...)
	}

	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_ALLOWED_HOSTS:  []string{"*"},
			django.APPVAR_DISABLE_NOSURF: true,
			django.APPVAR_DEBUG:          true,
			django.APPVAR_DATABASE:       db,
		}),
		django.Apps(
			session.NewAppConfig,
			messages.NewAppConfig,
			contentApp,
			regApp,
			adminSite,
		),
		django.Flag(django.FlagSkipCmds, django.FlagSkipChecks, django.FlagSkipDepsCheck),
	)

	if err := app.Initialize(); err != nil {
		t.Fatalf("App.Initialize failed: %v", err)
	}

	env := &testTreeAdminEnv{
		t:     t,
		App:   app,
		Admin: adminSite,
		Perms: perms,
		user:  user,
	}

	app.Mux.Use(authentication.AddUserMiddleware(func(*http.Request) authentication.User {
		return env.user
	}))

	tables := quest.Table(t, modelObjects...)
	tables.IfNotExists = true
	tables.Create()
	t.Cleanup(tables.Drop)

	schema, err := migrator.GetSchemaEditor(db.Driver())
	if err != nil {
		t.Fatalf("GetSchemaEditor failed: %v", err)
	}
	for _, m := range modelObjects {
		table := migrator.NewModelTable(m)
		for _, idx := range table.Indexes() {
			if err := schema.AddIndex(t.Context(), table, idx, true); err != nil {
				t.Fatalf("AddIndex failed: %v", err)
			}
		}
	}

	return env
}

func (e *testTreeAdminEnv) do(req *http.Request) *httptest.ResponseRecorder {
	e.t.Helper()
	if req.RemoteAddr == "" {
		req.RemoteAddr = "127.0.0.1:12345"
	}
	rec := httptest.NewRecorder()
	e.App.Mux.ServeHTTP(rec, req)
	return rec
}

func (e *testTreeAdminEnv) get(path string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(httptest.NewRequest(http.MethodGet, path, nil))
}

func (e *testTreeAdminEnv) post(path string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(httptest.NewRequest(http.MethodPost, path, nil))
}

func (e *testTreeAdminEnv) postForm(path string, values url.Values) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return e.do(req)
}

func (e *testTreeAdminEnv) parseHTML(rec *httptest.ResponseRecorder) *goquery.Document {
	e.t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(rec.Body.String()))
	if err != nil {
		e.t.Fatalf("failed to parse HTML: %v\nBody:\n%s", err, rec.Body.String())
	}
	return doc
}

func seedAdminTreeSample(t *testing.T) (rootA, rootB, rootC, childA1, childA2, grandA1a *AdminTreeSection) {
	t.Helper()
	ctx := t.Context()
	qs := treenode.NewTreeQuerySet(&AdminTreeSection{}).WithContext(ctx)

	rootA = &AdminTreeSection{Title: "Alpha Root", Category: "docs", Order: 2, Active: true}
	rootB = &AdminTreeSection{Title: "Beta Root", Category: "news", Order: 1, Active: true}
	rootC = &AdminTreeSection{Title: "Gamma Root", Category: "docs", Order: 3, Active: false}
	if err := qs.AddRoots(rootA, rootB, rootC); err != nil {
		t.Fatalf("AddRoots failed: %v", err)
	}

	childA1 = &AdminTreeSection{Title: "Alpha Child One", Category: "guide", Order: 2, Active: true}
	childA2 = &AdminTreeSection{Title: "Alpha Child Two", Category: "api", Order: 1, Active: true}
	if err := qs.AddChildren(rootA, childA1, childA2); err != nil {
		t.Fatalf("AddChildren failed: %v", err)
	}

	grandA1a = &AdminTreeSection{Title: "Alpha Grandchild", Category: "deep", Order: 1, Active: true}
	if err := qs.AddChildren(childA1, grandA1a); err != nil {
		t.Fatalf("AddChildren grandchild failed: %v", err)
	}

	return rootA, rootB, rootC, childA1, childA2, grandA1a
}

// testFullTreeModel wraps *treenode.TreeNodeModel[T] implementing all optional
// admin and treenode view interfaces (Create/AddChild/Edit/Move/Delete/BulkDelete).
type testFullTreeModel[T treenode.Model] struct {
	*treenode.TreeNodeModel[T]
	lastHit string
}

func (m *testFullTreeModel[T]) serveTag(tag string) admin.AdminView {
	return &testMarkerView{
		onServe: func(w http.ResponseWriter, r *http.Request) {
			id := mux.Vars(r).Get(treenode.TreeNodeIDVariableName)
			if id == "" {
				id = mux.Vars(r).Get("model_id")
			}
			m.lastHit = fmt.Sprintf("%s:%s:%s", r.Method, tag, id)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, m.lastHit)
		},
	}
}

func (m *testFullTreeModel[T]) CreateView(*admin.Admin, admin.Model) admin.CreateView {
	return m.serveTag("add")
}
func (m *testFullTreeModel[T]) EditView(*admin.Admin, admin.Model) admin.EditView {
	return m.serveTag("edit")
}
func (m *testFullTreeModel[T]) DeleteView(*admin.Admin, admin.Model) admin.DeleteView {
	return m.serveTag("delete")
}
func (m *testFullTreeModel[T]) BulkDeleteView(*admin.Admin, admin.Model) admin.BulkDeleteView {
	return m.serveTag("bulk_delete")
}
func (m *testFullTreeModel[T]) AddChildView(*admin.Admin, admin.Model) admin.CreateView {
	return m.serveTag("add_child")
}
func (m *testFullTreeModel[T]) MoveView(*admin.Admin, admin.Model) admin.AdminView {
	return m.serveTag("move")
}

type testMarkerView struct {
	onServe func(w http.ResponseWriter, r *http.Request)
}

func (v *testMarkerView) Methods() []string                               { return []string{http.MethodGet, http.MethodPost} }
func (v *testMarkerView) ServeXXX(w http.ResponseWriter, r *http.Request) {}
func (v *testMarkerView) TakeControl(w http.ResponseWriter, r *http.Request, _ views.View) {
	v.onServe(w, r)
}

type testTreeDeactivateAction struct {
	executed []int64
}

func (a *testTreeDeactivateAction) Order() int   { return 1 }
func (a *testTreeDeactivateAction) Name() string { return "deactivate" }
func (a *testTreeDeactivateAction) Button() templ.Component {
	return admin.BulkActionButton(
		trans.S("Deactivate"),
		components.ClassTypeDanger|components.ClassTypeHollow,
		"deactivate",
		true,
	)
}
func (a *testTreeDeactivateAction) HasPermission(_ *http.Request, _ admin.Model) bool {
	return true
}
func (a *testTreeDeactivateAction) Execute(_ http.ResponseWriter, _ *http.Request, _ admin.Model, qs *queries.QuerySet[*AdminTreeSection]) (int, error) {
	rows, err := qs.All()
	if err != nil {
		return 0, err
	}
	a.executed = nil
	for _, r := range rows {
		a.executed = append(a.executed, r.Object.ID)
	}
	updated, err := qs.Select("Active").ExplicitSave().Update(&AdminTreeSection{Active: false})
	return int(updated), err
}

func TestTreeNodeModelBindingAndURLs(t *testing.T) {
	t.Run("ListOnlyModel", func(t *testing.T) {
		var boundModel *treenode.TreeNodeModel[*AdminTreeSection]
		env := newTestTreeAdminEnv(
			t,
			"staff",
			"/staff",
			&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
			newTestPermTester(true),
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin.ModelOptions[*AdminTreeSection]{
					// Intentionally omit NameOverride & Model instance (auto-instantiated by admin.ModelOptions)
					Label:       trans.S("Section"),
					PluralLabel: trans.S("Sections"),
				},
				BindModel: func(_ *admin.Admin, _ admin.App, base *treenode.TreeNodeModel[*AdminTreeSection]) (admin.Model, error) {
					boundModel = base
					return nil, nil // nil wrapper keeps base
				},
			},
		)

		if boundModel == nil {
			t.Fatal("expected BindModel callback to receive *TreeNodeModel")
		}
		if boundModel.Admin() != env.Admin {
			t.Fatal("TreeNodeModel.Admin() mismatch")
		}
		if def := env.Admin.FindDefinition(&AdminTreeSection{}); def == nil {
			t.Fatal("FindDefinition(&AdminTreeSection{}) returned nil")
		}

		for _, viewName := range []string{admin.URL_INDEX, treenode.URL_CHILDREN, treenode.URL_MENU} {
			if !env.Admin.CanModelURL(&AdminTreeSection{}, viewName) {
				t.Fatalf("expected CanModelURL(%q) = true", viewName)
			}
		}
		for _, viewName := range []string{
			admin.URL_ADD, admin.URL_EDIT, admin.URL_DELETE, admin.URL_BULK_DELETE,
			treenode.URL_ADD_CHILD, treenode.URL_MOVE,
		} {
			if env.Admin.CanModelURL(&AdminTreeSection{}, viewName) {
				t.Fatalf("expected CanModelURL(%q) = false on list-only model", viewName)
			}
			if _, impl, err := env.Admin.ModelURL(&AdminTreeSection{}, viewName, 42); impl || err != nil {
				t.Fatalf("expected unimplemented URL for %q, got impl=%v err=%v", viewName, impl, err)
			}
		}

		idxURL, impl, err := env.Admin.ModelURL(&AdminTreeSection{}, admin.URL_INDEX)
		if err != nil || !impl || idxURL != "/staff/apps/content/admin_tree_section/" {
			t.Fatalf("unexpected index URL: url=%q impl=%v err=%v", idxURL, impl, err)
		}
		menuURL, impl, err := env.Admin.ModelURL(&AdminTreeSection{}, treenode.URL_MENU)
		if err != nil || !impl || menuURL != "/staff/apps/content/admin_tree_section/menu/" {
			t.Fatalf("unexpected menu URL: url=%q impl=%v err=%v", menuURL, impl, err)
		}
		childURL, impl, err := env.Admin.ModelURL(&AdminTreeSection{}, treenode.URL_CHILDREN, 42)
		if err != nil || !impl || childURL != "/staff/apps/content/admin_tree_section/42/" {
			t.Fatalf("unexpected children URL: url=%q impl=%v err=%v", childURL, impl, err)
		}
	})

	t.Run("FullFeaturedModel", func(t *testing.T) {
		var wrapper *testFullTreeModel[*AdminTreeSection]
		env := newTestTreeAdminEnv(
			t,
			"staff",
			"/staff",
			&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
			newTestPermTester(true),
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
					Label:        trans.S("Section"),
					PluralLabel:  trans.S("Sections"),
				},
				BindModel: func(_ *admin.Admin, _ admin.App, base *treenode.TreeNodeModel[*AdminTreeSection]) (admin.Model, error) {
					wrapper = &testFullTreeModel[*AdminTreeSection]{TreeNodeModel: base}
					return wrapper, nil
				},
			},
		)

		expectedURLs := []struct {
			viewName string
			args     []any
			want     string
		}{
			{admin.URL_INDEX, nil, "/staff/apps/content/section/"},
			{treenode.URL_MENU, nil, "/staff/apps/content/section/menu/"},
			{admin.URL_ADD, nil, "/staff/apps/content/section/add/"},
			{admin.URL_BULK_DELETE, nil, "/staff/apps/content/section/delete/"},
			{treenode.URL_CHILDREN, []any{7}, "/staff/apps/content/section/7/"},
			{treenode.URL_ADD_CHILD, []any{7}, "/staff/apps/content/section/add/7/"},
			{admin.URL_EDIT, []any{7}, "/staff/apps/content/section/edit/7/"},
			{treenode.URL_MOVE, []any{7}, "/staff/apps/content/section/move/7/"},
			{admin.URL_DELETE, []any{7}, "/staff/apps/content/section/delete/7/"},
		}

		for _, tc := range expectedURLs {
			if !env.Admin.CanModelURL(&AdminTreeSection{}, tc.viewName) {
				t.Fatalf("expected CanModelURL(%q) = true", tc.viewName)
			}
			got, impl, err := env.Admin.ModelURL(&AdminTreeSection{}, tc.viewName, tc.args...)
			if err != nil || !impl || got != tc.want {
				t.Fatalf("ModelURL(%q) = (%q, %v, %v), want %q", tc.viewName, got, impl, err, tc.want)
			}
		}
	})
}

type treeRouteBuilderFunc func(mux.Multiplexer)

func (fn treeRouteBuilderFunc) BuildRouting(rt mux.Multiplexer) {
	fn(rt)
}

func TestTreeNodeRoutingPrecedenceAndCustomRoutes(t *testing.T) {
	var wrapper *testFullTreeModel[*AdminTreeSlugNode]
	var customRoutingCalled bool

	env := newTestTreeAdminEnvModels(
		t,
		"staff",
		"/staff",
		&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
		[]attrs.Definer{&AdminTreeSlugNode{}},
		[]admin.ModelConfigOrModel{
			treenode.TreeNodeModelOptions[*AdminTreeSlugNode]{
				ModelOptions: admin.ModelOptions[*AdminTreeSlugNode]{
					Model:        &AdminTreeSlugNode{},
					NameOverride: "slugnode",
					Label:        trans.S("Slug Node"),
					PluralLabel:  trans.S("Slug Nodes"),
					URLBuilders: treeRouteBuilderFunc(func(rt mux.Multiplexer) {
						customRoutingCalled = true
						rt.Get("custom-tree-info/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							_, _ = io.WriteString(w, "custom-tree-ok")
						}), "custom_info")
					}),
				},
				BindModel: func(_ *admin.Admin, _ admin.App, base *treenode.TreeNodeModel[*AdminTreeSlugNode]) (admin.Model, error) {
					wrapper = &testFullTreeModel[*AdminTreeSlugNode]{TreeNodeModel: base}
					return wrapper, nil
				},
			},
		},
	)

	if !customRoutingCalled {
		t.Fatal("expected custom Routing hook to be invoked")
	}

	qs := treenode.NewTreeQuerySet(&AdminTreeSlugNode{}).WithContext(t.Context())
	docs := &AdminTreeSlugNode{Key: "docs", Title: "Documentation", Priority: 1}
	child := &AdminTreeSlugNode{Key: "guides", Title: "User Guides", Priority: 2}
	if err := qs.AddRoot(docs); err != nil {
		t.Fatal(err)
	}
	if err := qs.AddChildren(docs, child); err != nil {
		t.Fatal(err)
	}

	// Verify none of the static subroutes are swallowed by <<treenode_id>>/
	checks := []struct {
		method string
		path   string
		want   string
	}{
		{http.MethodGet, "/staff/apps/content/slugnode/menu/", `"items"`},
		{http.MethodGet, "/staff/apps/content/slugnode/add/", "GET:add:"},
		{http.MethodPost, "/staff/apps/content/slugnode/add/", "POST:add:"},
		{http.MethodGet, "/staff/apps/content/slugnode/add/docs/", "GET:add_child:docs"},
		{http.MethodPost, "/staff/apps/content/slugnode/add/docs/", "POST:add_child:docs"},
		{http.MethodGet, "/staff/apps/content/slugnode/edit/guides/", "GET:edit:guides"},
		{http.MethodPost, "/staff/apps/content/slugnode/edit/guides/", "POST:edit:guides"},
		{http.MethodGet, "/staff/apps/content/slugnode/move/guides/", "GET:move:guides"},
		{http.MethodPost, "/staff/apps/content/slugnode/move/guides/", "POST:move:guides"},
		{http.MethodGet, "/staff/apps/content/slugnode/delete/", "GET:bulk_delete:"},
		{http.MethodPost, "/staff/apps/content/slugnode/delete/", "POST:bulk_delete:"},
		{http.MethodGet, "/staff/apps/content/slugnode/delete/guides/", "GET:delete:guides"},
		{http.MethodPost, "/staff/apps/content/slugnode/delete/guides/", "POST:delete:guides"},
		{http.MethodGet, "/staff/apps/content/slugnode/custom-tree-info/", "custom-tree-ok"},
		{http.MethodGet, "/staff/apps/content/slugnode/docs/", "User Guides"},
	}

	for _, tc := range checks {
		var rec *httptest.ResponseRecorder
		if tc.method == http.MethodPost {
			rec = env.post(tc.path)
		} else {
			rec = env.get(tc.path)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s -> status %d, want 200 (body=%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s %s -> body %q does not contain %q", tc.method, tc.path, rec.Body.String(), tc.want)
		}
	}
	_ = wrapper
}

func TestTreeNodeMultipleModelsAndMultipleAdminSites(t *testing.T) {
	resetAdminTestGlobals(t)
	_, db := testdb.Open()
	perms := newTestPermTester(true)
	permissions.Tester = perms
	user := &testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}

	staffAdmin := admin.NewAdmin("staff", "/staff", admin.Config{
		Dependencies: []string{"messages"},
		HomeView:     admin.HomeView,
		Authenticate: &testViewAuth{},
	})
	portalAdmin := admin.NewAdmin("portal", "/portal", admin.Config{
		Dependencies: []string{"messages"},
		HomeView:     admin.HomeView,
		Authenticate: &testViewAuth{},
	})
	plainAdmin := admin.NewAdmin("plain", "/plain", admin.Config{
		Dependencies: []string{"messages"},
		HomeView:     admin.HomeView,
		Authenticate: &testViewAuth{},
	})

	contentApp := apps.NewAppConfig("content")
	contentApp.ModelObjects = []attrs.Definer{&AdminTreeSection{}, &AdminTreeSlugNode{}, &AdminPlainItem{}}
	portalApp := apps.NewAppConfig("portalcontent")
	miscApp := apps.NewAppConfig("misc")

	regApp := apps.NewAppConfig("_test_multi_admin_reg")
	regApp.Init = func(django.Settings) error {
		if err := staffAdmin.Register(&admin.Application{Name: "content", Label: trans.S("Content")},
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
					Label:        trans.S("Section"),
					PluralLabel:  trans.S("Sections"),
				},
			},
			treenode.TreeNodeModelOptions[*AdminTreeSlugNode]{
				ModelOptions: admin.ModelOptions[*AdminTreeSlugNode]{
					Model:        &AdminTreeSlugNode{},
					NameOverride: "slugnode",
					Label:        trans.S("Slug Node"),
					PluralLabel:  trans.S("Slug Nodes"),
				},
			},
		); err != nil {
			return err
		}
		if err := portalAdmin.Register(&admin.Application{Name: "portalcontent", Label: trans.S("Portal")},
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
					Label:        trans.S("Section"),
					PluralLabel:  trans.S("Sections"),
				},
			},
		); err != nil {
			return err
		}
		return plainAdmin.Register(&admin.Application{Name: "misc", Label: trans.S("Misc")},
			admin.ModelOptions[*AdminPlainItem]{
				Model:        &AdminPlainItem{},
				NameOverride: "plainitem",
			},
		)
	}

	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_ALLOWED_HOSTS:  []string{"*"},
			django.APPVAR_DISABLE_NOSURF: true,
			django.APPVAR_DEBUG:          true,
			django.APPVAR_DATABASE:       db,
		}),
		django.Apps(session.NewAppConfig, messages.NewAppConfig, contentApp, portalApp, miscApp, regApp, staffAdmin, portalAdmin, plainAdmin),
		django.Flag(django.FlagSkipCmds, django.FlagSkipChecks, django.FlagSkipDepsCheck),
	)
	if err := app.Initialize(); err != nil {
		t.Fatalf("App.Initialize failed: %v", err)
	}
	app.Mux.Use(authentication.AddUserMiddleware(func(*http.Request) authentication.User { return user }))

	tables := quest.Table(t, &AdminTreeSection{}, &AdminTreeSlugNode{}, &AdminPlainItem{})
	tables.IfNotExists = true
	tables.Create()
	t.Cleanup(tables.Drop)

	env := &testTreeAdminEnv{t: t, App: app, Admin: staffAdmin, Perms: perms, user: user}

	// Verify static FS serves treenode/js/menu.js and treenode/css/menu.css
	for _, assetPath := range []string{"treenode/js/menu.js", "treenode/css/menu.css"} {
		f, err := static.Open(assetPath)
		if err != nil {
			t.Fatalf("static.Open(%q) failed: %v", assetPath, err)
		}
		data, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil || len(data) == 0 {
			t.Fatalf("expected non-empty static asset %q, err=%v", assetPath, err)
		}
	}

	// Staff admin has both treenode menu items and treenode static media
	staffHome := env.get("/staff/")
	if staffHome.Code != http.StatusOK {
		t.Fatalf("GET /staff/ -> %d", staffHome.Code)
	}
	staffBody := staffHome.Body.String()
	if !strings.Contains(staffBody, "/staff/apps/content/section/menu/") ||
		!strings.Contains(staffBody, "/staff/apps/content/slugnode/menu/") {
		t.Fatalf("expected both treenode menu URLs in /staff/, got:\n%s", staffBody)
	}
	if !strings.Contains(staffBody, "/static/treenode/js/menu.js") || !strings.Contains(staffBody, "/static/treenode/css/menu.css") {
		t.Fatal("expected treenode media in /staff/")
	}
	if strings.Contains(staffBody, `"/admin/`) || strings.Contains(staffBody, "/portal/") {
		t.Fatal("unexpected cross-admin URL leak in /staff/")
	}

	// Portal admin has its own /portal URLs and treenode static media
	portalHome := env.get("/portal/")
	if portalHome.Code != http.StatusOK {
		t.Fatalf("GET /portal/ -> %d", portalHome.Code)
	}
	portalBody := portalHome.Body.String()
	if !strings.Contains(portalBody, "/portal/apps/portalcontent/section/menu/") {
		t.Fatalf("expected portal treenode menu URL, got:\n%s", portalBody)
	}
	if !strings.Contains(portalBody, "/static/treenode/js/menu.js") || strings.Contains(portalBody, "/staff/") || strings.Contains(portalBody, `"/admin/`) {
		t.Fatal("unexpected media or cross-admin URL leak in /portal/")
	}

	// Plain admin has NO treenode models -> must NOT include treenode media or treemenu controller
	plainHome := env.get("/plain/")
	if plainHome.Code != http.StatusOK {
		t.Fatalf("GET /plain/ -> %d", plainHome.Code)
	}
	plainBody := plainHome.Body.String()
	if strings.Contains(plainBody, "treenode/js/menu.js") || strings.Contains(plainBody, `data-controller="treemenu"`) {
		t.Fatalf("did not expect treenode assets or menu in plain admin without treenode models")
	}
}

func TestTreeNodeBindModelErrorsAndViewOverrides(t *testing.T) {
	t.Run("BindModelError", func(t *testing.T) {
		resetAdminTestGlobals(t)
		_, db := testdb.Open()
		adminSite := admin.NewAdmin("staff", "/staff", admin.Config{Dependencies: []string{"messages"}, Authenticate: &testViewAuth{}})
		contentApp := apps.NewAppConfig("content")
		contentApp.ModelObjects = []attrs.Definer{&AdminTreeSection{}}
		regApp := apps.NewAppConfig("_test_bind_err")
		wantErr := stderrors.New("custom bind failure")
		regApp.Init = func(django.Settings) error {
			return adminSite.Register(&admin.Application{Name: "content"},
				treenode.TreeNodeModelOptions[*AdminTreeSection]{
					ModelOptions: admin.ModelOptions[*AdminTreeSection]{Model: &AdminTreeSection{}},
					BindModel: func(*admin.Admin, admin.App, *treenode.TreeNodeModel[*AdminTreeSection]) (admin.Model, error) {
						return nil, wantErr
					},
				},
			)
		}
		app := django.App(
			django.Configure(map[string]any{django.APPVAR_DATABASE: db}),
			django.Apps(session.NewAppConfig, messages.NewAppConfig, contentApp, regApp, adminSite),
			django.Flag(django.FlagSkipCmds, django.FlagSkipChecks, django.FlagSkipDepsCheck),
		)
		if err := app.Initialize(); err == nil || !stderrors.Is(err, wantErr) {
			t.Fatalf("expected error wrapping %v, got %v", wantErr, err)
		}
	})

	t.Run("ListViewAndChildrenListViewOverrides", func(t *testing.T) {
		var sawRoot, sawChild bool
		env := newTestTreeAdminEnv(
			t,
			"staff",
			"/staff",
			&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
			newTestPermTester(true),
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
				},
				ListViewFn: func(*admin.Admin, *treenode.TreeNodeModel[*AdminTreeSection]) admin.ListView {
					return &testMarkerView{onServe: func(w http.ResponseWriter, r *http.Request) {
						sawRoot = true
						_, _ = io.WriteString(w, "custom-root-list-view")
					}}
				},
				ChildrenListViewFn: func(*admin.Admin, *treenode.TreeNodeModel[*AdminTreeSection]) admin.ListView {
					return &testMarkerView{onServe: func(w http.ResponseWriter, r *http.Request) {
						sawChild = true
						_, _ = io.WriteString(w, "custom-children-list-view:"+mux.Vars(r).Get(treenode.TreeNodeIDVariableName))
					}}
				},
			},
		)

		r1 := env.get("/staff/apps/content/section/")
		if r1.Code != http.StatusOK || !sawRoot || r1.Body.String() != "custom-root-list-view" {
			t.Fatalf("unexpected custom root list response: code=%d body=%q", r1.Code, r1.Body.String())
		}
		r2 := env.get("/staff/apps/content/section/123/")
		if r2.Code != http.StatusOK || !sawChild || r2.Body.String() != "custom-children-list-view:123" {
			t.Fatalf("unexpected custom children list response: code=%d body=%q", r2.Code, r2.Body.String())
		}
	})
}
