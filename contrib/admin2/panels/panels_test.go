package panels_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin2"
	"github.com/Nigel2392/go-django/contrib/admin2/panels"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/session"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	_ "github.com/Nigel2392/go-django/queries/src/fields/formfields"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	qmodels "github.com/Nigel2392/go-django/queries/src/models"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/formsets"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/PuerkitoBio/goquery"
)

// ─────────────────────────────────────────────────────────────────────────────
// Test models
// ─────────────────────────────────────────────────────────────────────────────

type PanelTestCategory struct {
	qmodels.Model `table:"admin2_panels_test_categories"`
	ID            int64
	Name          string
}

func (c *PanelTestCategory) String() string { return c.Name }

func (c *PanelTestCategory) FieldDefs(ctx context.Context) attrs.Definitions {
	return c.Model.Define(ctx, c,
		attrs.Unbound("ID", &attrs.Config{Primary: true, ReadOnly: true, Column: "id"}),
		attrs.Unbound("Name", &attrs.Config{MinLength: 2}),
	)
}

type PanelTestParent struct {
	qmodels.Model `table:"admin2_panels_test_parents"`
	ID            int64
	Title         string
	Slug          string
	Notes         string
	Category      *PanelTestCategory
}

func (p *PanelTestParent) String() string { return p.Title }

func (p *PanelTestParent) FieldDefs(ctx context.Context) attrs.Definitions {
	return p.Model.Define(ctx, p,
		attrs.Unbound("ID", &attrs.Config{Primary: true, ReadOnly: true, Column: "id"}),
		attrs.Unbound("Title", &attrs.Config{MinLength: 2}),
		attrs.Unbound("Slug", &attrs.Config{Blank: true}),
		attrs.Unbound("Notes", &attrs.Config{Blank: true}),
		attrs.Unbound("Category", &attrs.Config{
			Blank:         true,
			Null:          true,
			RelForeignKey: attrs.Relate(&PanelTestCategory{}, "", nil),
		}),
	)
}

type PanelTestChild struct {
	qmodels.Model `table:"admin2_panels_test_children"`
	ID            int64
	Parent        *PanelTestParent
	Label         string
	Quantity      int
	Secret        string
}

func (c *PanelTestChild) String() string { return c.Label }

func (c *PanelTestChild) FieldDefs(ctx context.Context) attrs.Definitions {
	return c.Model.Define(ctx, c,
		attrs.Unbound("ID", &attrs.Config{Primary: true, ReadOnly: true, Column: "id"}),
		attrs.Unbound("Parent", &attrs.Config{
			RelForeignKey: attrs.Relate(&PanelTestParent{}, "", nil),
			Blank:         true,
			Null:          true,
			Attributes: map[string]any{
				attrs.AttrReverseAliasKey: "Children",
			},
			FormField: func(opts ...func(fields.Field)) fields.Field {
				return fields.CharField(append([]func(fields.Field){fields.Hide(true)}, opts...)...)
			},
		}),
		attrs.Unbound("Label", &attrs.Config{MinLength: 2}),
		attrs.Unbound("Quantity", &attrs.Config{Blank: true}),
		attrs.Unbound("Secret", &attrs.Config{Blank: true}),
	)
}

type PanelTestFormDefinerChild struct {
	qmodels.Model `table:"admin2_panels_test_fd_children"`
	ID            int64
	Parent        *PanelTestParent
	Title         string
}

func (c *PanelTestFormDefinerChild) String() string { return c.Title }

func (c *PanelTestFormDefinerChild) FieldDefs(ctx context.Context) attrs.Definitions {
	return c.Model.Define(ctx, c,
		attrs.Unbound("ID", &attrs.Config{Primary: true, ReadOnly: true, Column: "id"}),
		attrs.Unbound("Parent", &attrs.Config{
			RelForeignKey: attrs.Relate(&PanelTestParent{}, "", nil),
			Blank:         true,
			Null:          true,
			Attributes: map[string]any{
				attrs.AttrReverseAliasKey: "FDChildren",
			},
		}),
		attrs.Unbound("Title", &attrs.Config{MinLength: 2}),
	)
}

func (c *PanelTestFormDefinerChild) AdminForm(r *http.Request, adminSite *admin2.Admin, model admin2.Model) modelforms.ModelForm[*PanelTestFormDefinerChild] {
	mf := modelforms.NewBaseModelForm(r.Context(), c)
	f := fields.CharField(
		fields.Label(trans.S("FormDefiner Custom Title")),
		fields.Required(true),
	)
	mf.AddField("Title", f)
	return mf
}

var _ admin2.FormDefiner[*PanelTestFormDefinerChild] = (*PanelTestFormDefinerChild)(nil)

type PanelTestUnregChild struct {
	qmodels.Model `table:"admin2_panels_test_unreg_children"`
	ID            int64
	Parent        *PanelTestParent
	Name          string
}

func (c *PanelTestUnregChild) String() string { return c.Name }

func (c *PanelTestUnregChild) FieldDefs(ctx context.Context) attrs.Definitions {
	return c.Model.Define(ctx, c,
		attrs.Unbound("ID", &attrs.Config{Primary: true, ReadOnly: true, Column: "id"}),
		attrs.Unbound("Parent", &attrs.Config{
			RelForeignKey: attrs.Relate(&PanelTestParent{}, "", nil),
			Blank:         true,
			Null:          true,
			Attributes: map[string]any{
				attrs.AttrReverseAliasKey: "UnregChildren",
			},
		}),
		attrs.Unbound("Name", &attrs.Config{MinLength: 2}),
	)
}

// ─────────────────────────────────────────────────────────────────────────────
// Test harness & model helpers
// ─────────────────────────────────────────────────────────────────────────────

var (
	panelsDBOnce          sync.Once
	panelsDB              drivers.Database
	origFirstRenderSignal signals.Signal[*tpl.TemplateRenderer]
)

func resetTemplateRenderer() {
	r := tpl.NewRenderer()
	tpl.Global = r
	if origFirstRenderSignal != nil {
		_, _ = r.FirstRender().Listen(context.Background(), func(ctx context.Context, _ signals.Signal[*tpl.TemplateRenderer], tr *tpl.TemplateRenderer) error {
			return origFirstRenderSignal.Send(ctx, tr)
		})
	}
}

func setupPanelsDB(t *testing.T) drivers.Database {
	t.Helper()

	panelsDBOnce.Do(func() {
		origFirstRenderSignal = tpl.Global.FirstRender()

		db, err := drivers.Open(
			context.Background(),
			"sqlite3",
			"file:admin2_panels_test?mode=memory&cache=shared&_loc=auto",
		)
		if err != nil {
			panic(fmt.Errorf("failed to open sqlite3 memory db: %w", err))
		}
		panelsDB = db

		if django.Global == nil {
			django.App(
				django.Configure(map[string]any{
					django.APPVAR_DATABASE:      db,
					django.APPVAR_ALLOWED_HOSTS: []string{"*"},
				}),
			)
		} else {
			django.Global.Settings.Set(django.APPVAR_DATABASE, db)
		}

		testModels := []attrs.Definer{
			&PanelTestCategory{},
			&PanelTestParent{},
			&PanelTestChild{},
			&PanelTestFormDefinerChild{},
			&PanelTestUnregChild{},
		}
		for _, mdl := range testModels {
			attrs.RegisterModel(mdl)
		}

		contenttypes.Register(&contenttypes.ContentTypeDefinition{
			ContentObject:  &PanelTestCategory{},
			GetLabel:       trans.S("Panel Category"),
			GetPluralLabel: trans.S("Panel Categories"),
		})
		contenttypes.Register(&contenttypes.ContentTypeDefinition{
			ContentObject:  &PanelTestParent{},
			GetLabel:       trans.S("Panel Parent"),
			GetPluralLabel: trans.S("Panel Parents"),
		})
		contenttypes.Register(&contenttypes.ContentTypeDefinition{
			ContentObject:  &PanelTestChild{},
			GetLabel:       trans.S("Panel Child"),
			GetPluralLabel: trans.S("Panel Children"),
		})
		contenttypes.Register(&contenttypes.ContentTypeDefinition{
			ContentObject:  &PanelTestFormDefinerChild{},
			GetLabel:       trans.S("FD Child"),
			GetPluralLabel: trans.S("FD Children"),
		})

		if err := attrs.ResetDefinitions.Send(context.Background(), nil); err != nil {
			panic(fmt.Errorf("ResetDefinitions failed: %w", err))
		}

		schemaEditor, err := migrator.GetSchemaEditor(db.Driver())
		if err != nil {
			panic(fmt.Errorf("GetSchemaEditor failed: %w", err))
		}
		for _, mdl := range testModels {
			table := migrator.NewModelTable(mdl)
			if err := schemaEditor.CreateTable(context.Background(), table, true); err != nil {
				panic(fmt.Errorf("CreateTable %s failed: %w", table.TableName(), err))
			}
		}
	})

	return panelsDB
}

func cleanPanelsDB(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	for _, mdl := range []attrs.Definer{
		&PanelTestChild{},
		&PanelTestFormDefinerChild{},
		&PanelTestUnregChild{},
		&PanelTestParent{},
		&PanelTestCategory{},
	} {
		_, _ = queries.GetQuerySet(mdl).WithContext(ctx).Delete()
	}
}

func seedModel[T attrs.Definer](t *testing.T, m T) T {
	t.Helper()
	created, err := queries.GetQuerySet(m).WithContext(context.Background()).Create(m)
	if err != nil {
		t.Fatalf("seed %T failed: %v", m, err)
	}
	return created
}

type mockFormView[T attrs.Definer] struct {
	views.BaseView
	labelPrefix string
	panels      []admin.Panel
	calls       *[]string
	mode        string
}

func (v *mockFormView[T]) ModelForm(r *http.Request, instance T, fieldNames ...string) modelforms.ModelForm[T] {
	if v.calls != nil {
		*v.calls = append(*v.calls, v.mode)
	}
	c := context.Background()
	if r != nil {
		c = r.Context()
	}
	mf := modelforms.NewBaseModelForm(c, instance)
	defs := attrs.Define(c, instance)
	targetNames := fieldNames
	if len(targetNames) == 0 {
		for _, f := range defs.Fields() {
			targetNames = append(targetNames, f.Name())
		}
	}
	for _, name := range targetNames {
		def, ok := defs.Field(name)
		if !ok {
			continue
		}
		ff := def.FormField()
		if ff == nil {
			continue
		}
		if v.labelPrefix != "" {
			ff.SetLabel(trans.S(v.labelPrefix + " " + def.Label(c)))
		}
		mf.AddField(name, ff)
	}
	return mf
}

func (v *mockFormView[T]) GetPanels(instance T) []admin.Panel {
	return v.panels
}

type crudAdminModel[T attrs.Definer] struct {
	*admin2.OptionsModel[T]
	listViewFn   func(*admin2.Admin, admin2.Model) admin2.ListView
	createViewFn func(*admin2.Admin, admin2.Model) admin2.CreateView
	editViewFn   func(*admin2.Admin, admin2.Model) admin2.EditView
}

func (m *crudAdminModel[T]) ListColumn(ctx context.Context, field string) list.ListColumn[T] {
	return list.Column[T](trans.S(field), field)
}

func (m *crudAdminModel[T]) ListView(a *admin2.Admin, mdl admin2.Model) admin2.ListView {
	if m.listViewFn != nil {
		return m.listViewFn(a, mdl)
	}
	v := admin2.AdminListView[T]{
		BaseAdminView: admin2.BaseAdminView[admin2.ListableModel[T]]{
			Admin: a,
			Model: mdl.(admin2.ListableModel[T]),
		},
	}
	return v
}

func (m *crudAdminModel[T]) CreateView(a *admin2.Admin, mdl admin2.Model) admin2.CreateView {
	return m.createViewFn(a, mdl)
}

func (m *crudAdminModel[T]) EditView(a *admin2.Admin, mdl admin2.Model) admin2.EditView {
	return m.editViewFn(a, mdl)
}

type funcGetView struct {
	views.BaseView
	fn func(http.ResponseWriter, *http.Request)
}

func (v *funcGetView) ServeGET(w http.ResponseWriter, r *http.Request) {
	v.fn(w, r)
}

type testUser struct {
	ID              int
	Username        string
	LoggedIn        bool
	IsAdministrator bool
}

func (u *testUser) IsAuthenticated() bool { return u.LoggedIn }
func (u *testUser) IsAdmin() bool         { return u.IsAdministrator }

type noopAuth struct{}

func (noopAuth) HandleLogin(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

func (noopAuth) Logout(r *http.Request) error { return nil }

type allowAllPerms struct{}

func (allowAllPerms) HasPermission(*http.Request, ...string) bool            { return true }
func (allowAllPerms) HasObjectPermission(*http.Request, any, ...string) bool { return true }

type panelTestEnv struct {
	DB    drivers.Database
	App   *django.Application
	Admin *admin2.Admin
}

func newPanelTestEnv(t *testing.T, adminName, baseURL string, modelRegs ...admin2.ModelConfigOrModel) *panelTestEnv {
	t.Helper()

	db := setupPanelsDB(t)
	prevPerms := permissions.Tester
	django.Global = nil
	if dbtype.IsLocked() {
		dbtype.TYPES.Unlock()
	}
	resetTemplateRenderer()
	t.Cleanup(func() {
		django.Global = nil
		permissions.Tester = prevPerms
		resetTemplateRenderer()
		if dbtype.IsLocked() {
			dbtype.TYPES.Unlock()
		}
	})

	permissions.Tester = allowAllPerms{}

	adminSite := admin2.NewAdmin(adminName, baseURL, admin2.Config{
		Dependencies: []string{"messages"},
		HomeView:     admin2.HomeView,
		Authenticate: noopAuth{},
	})

	modelsApp := apps.NewAppConfig("panelstestapp")
	modelsApp.ModelObjects = []attrs.Definer{
		&PanelTestCategory{},
		&PanelTestParent{},
		&PanelTestChild{},
		&PanelTestFormDefinerChild{},
		&PanelTestUnregChild{},
	}

	regApp := apps.NewAppConfig("_panelstest_admin_registrar")
	regApp.Init = func(s django.Settings) error {
		if len(modelRegs) == 0 {
			return nil
		}
		adminApp := &admin2.Application{
			Name:  "panelstestapp",
			Label: trans.S("Panels Test App"),
		}
		return adminSite.Register(adminApp, modelRegs...)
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
			modelsApp,
			regApp,
			adminSite,
		),
		django.Flag(django.FlagSkipCmds, django.FlagSkipChecks, django.FlagSkipDepsCheck),
	)
	if err := app.Initialize(); err != nil {
		t.Fatalf("App.Initialize failed: %v", err)
	}

	cleanPanelsDB(t)

	app.Mux.Use(authentication.AddUserMiddleware(func(r *http.Request) authentication.User {
		return &testUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}
	}))

	return &panelTestEnv{
		DB:    db,
		App:   app,
		Admin: adminSite,
	}
}

func (e *panelTestEnv) Do(req *http.Request) *httptest.ResponseRecorder {
	if req.RemoteAddr == "" {
		req.RemoteAddr = "127.0.0.1:12345"
	}
	rec := httptest.NewRecorder()
	e.App.Mux.ServeHTTP(rec, req)
	return rec
}

func (e *panelTestEnv) Get(target string) *httptest.ResponseRecorder {
	return e.Do(httptest.NewRequest(http.MethodGet, target, nil))
}

func (e *panelTestEnv) PostForm(target string, data url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return e.Do(req)
}

func parseDoc(t *testing.T, html string) *goquery.Document {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		t.Fatalf("parse HTML failed: %v\nHTML:\n%s", err, html)
	}
	return doc
}

func inlineMgmtValues(prefix string, total, initial, minNum, maxNum int) url.Values {
	return url.Values{
		prefix + "-management-TOTAL_FORMS":   {strconv.Itoa(total)},
		prefix + "-management-INITIAL_FORMS": {strconv.Itoa(initial)},
		prefix + "-management-MIN_NUM_FORMS": {strconv.Itoa(minNum)},
		prefix + "-management-MAX_NUM_FORMS": {strconv.Itoa(maxNum)},
	}
}

// ─────────────────────────────────────────────────────────────────────────────
// Tests: Re-exported panel types, constants, and constructors
// ─────────────────────────────────────────────────────────────────────────────

func TestReExportedPanelsWorkWithAdminForm(t *testing.T) {
	newPanelTestEnv(t, "testadmin", "/testadmin")

	if panels.ALERT_INFO != admin.ALERT_INFO ||
		panels.ALERT_SUCCESS != admin.ALERT_SUCCESS ||
		panels.ALERT_WARNING != admin.ALERT_WARNING ||
		panels.ALERT_ERROR != admin.ALERT_ERROR ||
		panels.PANEL_ID_PREFIX != admin.PANEL_ID_PREFIX {
		t.Fatalf("re-exported constants do not match admin1 constants")
	}

	// Verify re-exported panels are 100% type-identical with []admin.Panel
	// and can be passed directly into admin.NewAdminForm.
	var pList []admin.Panel = []panels.Panel{
		panels.TitlePanel(panels.FieldPanel("Title")).WithOutputFields("Slug"),
		panels.LabeledRowPanel("Meta", "Help text",
			panels.FieldPanel("Slug"),
			panels.HiddenFieldPanel("Notes"),
		),
		panels.LabeledPanelGroup("Extra", nil,
			panels.PanelClass("custom-cls", &panels.AlertPanel{
				Type:  panels.ALERT_INFO,
				Label: "Notice",
				HTML:  "Hello admin2",
			}),
		),
		panels.TabbedPanel(
			panels.PanelTab("Details", panels.RowPanel(panels.FieldPanel("Category"))),
		),
	}

	tree := panels.NewPanelTree(pList...)
	if tree == nil || tree.Nodes.Len() != len(pList) {
		t.Fatalf("expected panel tree with %d nodes, got %+v", len(pList), tree)
	}

	if id := panels.BuildPanelID("k", nil, "foo"); id != panels.PANEL_ID_PREFIX+"-foo" {
		t.Fatalf("unexpected BuildPanelID output: %q", id)
	}

	req := httptest.NewRequest(http.MethodGet, "/testadmin/add", nil)
	parent := &PanelTestParent{Title: "Hello", Slug: "hello", Notes: "secret"}
	baseForm := modelforms.NewBaseModelForm(req.Context(), parent)
	af := admin.NewAdminForm(req, baseForm, pList...)
	af.Load()

	// HiddenFieldPanel should have hidden Notes via FormSetupPanel.
	if notesFld, ok := af.Field("Notes"); !ok || !notesFld.Widget().IsHidden() {
		t.Fatalf("expected Notes field to be present and hidden via HiddenFieldPanel")
	}

	html := string(af.BoundForm().AsP())
	doc := parseDoc(t, html)
	if doc.Find(`input[name="Title"]`).Length() != 1 {
		t.Errorf("expected Title input in rendered HTML")
	}
	if doc.Find(`input[name="Slug"]`).Length() != 1 {
		t.Errorf("expected Slug input in rendered HTML")
	}
	if !strings.Contains(html, "Hello admin2") {
		t.Errorf("expected AlertPanel content in rendered HTML")
	}
	if doc.Find(`.tabpanel`).Length() != 1 {
		t.Errorf("expected TabbedPanel in rendered HTML")
	}

	pCtx := panels.NewPanelContext(req, pList[0], nil)
	if pCtx == nil || pCtx.Panel != pList[0] {
		t.Fatalf("unexpected NewPanelContext result")
	}

	comp, err := panels.PanelComparison(req.Context(), []panels.Panel{panels.FieldPanel("Title")}, &PanelTestParent{Title: "Old"}, &PanelTestParent{Title: "New"})
	if err != nil || comp == nil {
		t.Fatalf("expected non-nil PanelComparison, got comp=%v err=%v", comp, err)
	}
}

// ─────────────────────────────────────────────────────────────────────────────
// Tests: ModelFormPanel form resolution (Createable, Editable, Admin, Context,
// FormDefiner, Unregistered fallback, default GetPanels)
// ─────────────────────────────────────────────────────────────────────────────

func TestModelFormPanelResolvesAdmin2CreateAndEditViews(t *testing.T) {
	var calls []string
	childCreateView := &mockFormView[*PanelTestChild]{
		BaseView:    views.BaseView{AllowedMethods: []string{http.MethodGet, http.MethodPost}},
		labelPrefix: "CREATE",
		panels: []admin.Panel{
			panels.FieldPanel("Label"),
			panels.FieldPanel("Quantity"),
		},
		calls: &calls,
		mode:  "create",
	}
	childEditView := &mockFormView[*PanelTestChild]{
		BaseView:    views.BaseView{AllowedMethods: []string{http.MethodGet, http.MethodPost}},
		labelPrefix: "EDIT",
		panels: []admin.Panel{
			panels.FieldPanel("Label"),
			panels.FieldPanel("Quantity"),
		},
		calls: &calls,
		mode:  "edit",
	}

	childCfg := admin2.ModelOptions[*PanelTestChild]{
		Model: &PanelTestChild{},
		BindModel: func(a *admin2.Admin, app admin2.App, base *admin2.OptionsModel[*PanelTestChild]) (admin2.Model, error) {
			return &crudAdminModel[*PanelTestChild]{
				OptionsModel: base,
				createViewFn: func(*admin2.Admin, admin2.Model) admin2.CreateView { return childCreateView },
				editViewFn:   func(*admin2.Admin, admin2.Model) admin2.EditView { return childEditView },
			}, nil
		},
	}

	t.Run("ExplicitAdminFieldAndDefaultPanels", func(t *testing.T) {
		calls = nil
		env := newPanelTestEnv(t, "custom_admin", "/custom-admin", childCfg)

		parent := seedModel(t, &PanelTestParent{Title: "Parent One"})
		seedModel(t, &PanelTestChild{Parent: parent, Label: "Existing Item", Quantity: 3})

		// Panels left nil intentionally -> should resolve default panels from child's ModelFormView.GetPanels!
		mp := panels.ModelPanel("Children", &PanelTestChild{}, func(p *panels.ModelFormPanel[*PanelTestChild, modelforms.ModelForm[*PanelTestChild]]) {
			p.Admin = env.Admin
			p.MinNum = 2
			p.MaxNum = 5
		})

		req := httptest.NewRequest(http.MethodGet, "/custom-admin/panelstestapp/paneltestparent/1/edit", nil)
		af := admin.NewAdminForm(req, modelforms.NewBaseModelForm(req.Context(), parent),
			panels.FieldPanel("Title"),
			mp,
		)
		af.Load()

		doc := parseDoc(t, string(af.BoundForm().AsP()))
		if !slices.Contains(calls, "edit") || !slices.Contains(calls, "create") {
			t.Fatalf("expected both edit and create ModelFormView calls, got %v", calls)
		}
		if doc.Find(`input[name="Children-0-Label"]`).Length() != 1 {
			t.Errorf("expected existing child Label input")
		}
		if doc.Find(`input[name="Children-1-Label"]`).Length() != 1 {
			t.Errorf("expected new child Label input")
		}
		// Secret was omitted from child's GetPanels(), so it must NOT be rendered.
		if doc.Find(`input[name="Children-0-Secret"]`).Length() != 0 {
			t.Errorf("expected omitted Secret field not to be rendered when default GetPanels is used")
		}
		text := doc.Text()
		if !strings.Contains(text, "EDIT Label") {
			t.Errorf("expected EditView custom label 'EDIT Label' in rendered HTML, got:\n%s", text)
		}
		if !strings.Contains(text, "CREATE Label") {
			t.Errorf("expected CreateView custom label 'CREATE Label' in rendered HTML, got:\n%s", text)
		}
	})

	t.Run("AdminFromContextResolution", func(t *testing.T) {
		calls = nil
		var renderedHTML string
		var parent *PanelTestParent
		captureView := &funcGetView{
			BaseView: views.BaseView{AllowedMethods: []string{http.MethodGet}},
			fn: func(w http.ResponseWriter, r *http.Request) {
				if admin2.AdminFromContext(r.Context()) == nil {
					t.Errorf("expected AdminFromContext to be populated by admin2 route")
				}
				mp := &panels.ModelFormPanel[*PanelTestChild, modelforms.ModelForm[*PanelTestChild]]{
					TargetType: &PanelTestChild{},
					FieldName:  "Children",
					MinNum:     2,
					MaxNum:     5,
					Panels: []panels.Panel{
						panels.FieldPanel("Label"),
					},
				}
				af := admin.NewAdminForm(r, modelforms.NewBaseModelForm(r.Context(), parent),
					panels.FieldPanel("Title"),
					mp,
				)
				af.Load()
				renderedHTML = string(af.BoundForm().AsP())
				w.WriteHeader(http.StatusOK)
			},
		}

		parentCfg := admin2.ModelOptions[*PanelTestParent]{
			Model: &PanelTestParent{},
			BindModel: func(a *admin2.Admin, app admin2.App, base *admin2.OptionsModel[*PanelTestParent]) (admin2.Model, error) {
				return &crudAdminModel[*PanelTestParent]{
					OptionsModel: base,
					createViewFn: func(*admin2.Admin, admin2.Model) admin2.CreateView { return captureView },
					editViewFn:   func(*admin2.Admin, admin2.Model) admin2.EditView { return captureView },
				}, nil
			},
		}
		env := newPanelTestEnv(t, "ctx_admin", "/ctx-admin", childCfg, parentCfg)
		parent = seedModel(t, &PanelTestParent{Title: "Ctx Parent"})
		seedModel(t, &PanelTestChild{Parent: parent, Label: "Ctx Child", Quantity: 1})

		addURL, impl, err := env.Admin.ModelURL(&PanelTestParent{}, admin2.URL_ADD)
		if !impl || err != nil {
			t.Fatalf("ModelURL add failed: impl=%v err=%v", impl, err)
		}
		rec := env.Get(addURL)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		if !slices.Contains(calls, "edit") || !slices.Contains(calls, "create") {
			t.Fatalf("expected AdminFromContext to resolve both edit and create views, got %v", calls)
		}
		if !strings.Contains(renderedHTML, "EDIT Label") || !strings.Contains(renderedHTML, "CREATE Label") {
			t.Errorf("expected custom Edit/Create labels from AdminFromContext resolution")
		}
	})

	t.Run("FormDefinerAndUnregisteredFallbacks", func(t *testing.T) {
		envFB := newPanelTestEnv(t, "fb_admin", "/fb-admin")
		p := seedModel(t, &PanelTestParent{Title: "Fallback Parent"})

		req := httptest.NewRequest(http.MethodGet, "/fb-admin/add", nil)

		// 1. FormDefiner fallback when target is not registered in admin2.
		fdPanel := &panels.ModelFormPanel[*PanelTestFormDefinerChild, modelforms.ModelForm[*PanelTestFormDefinerChild]]{
			Admin:      envFB.Admin,
			TargetType: &PanelTestFormDefinerChild{},
			FieldName:  "FDChildren",
			MinNum:     1,
			MaxNum:     3,
			Panels:     []panels.Panel{panels.FieldPanel("Title")},
		}
		afFD := admin.NewAdminForm(req, modelforms.NewBaseModelForm(req.Context(), p),
			panels.FieldPanel("Title"),
			fdPanel,
		)
		afFD.Load()
		htmlFD := string(afFD.BoundForm().AsP())
		if !strings.Contains(htmlFD, "FormDefiner Custom Title") {
			t.Errorf("expected FormDefiner fallback label in HTML, got:\n%s", htmlFD)
		}

		// 2. Unregistered model with no FormDefiner and no Panels -> falls back to BaseModelForm
		// and renders fields cleanly even without contenttypes registration.
		unregPanel := &panels.ModelFormPanel[*PanelTestUnregChild, modelforms.ModelForm[*PanelTestUnregChild]]{
			Admin:      envFB.Admin,
			TargetType: &PanelTestUnregChild{},
			FieldName:  "UnregChildren",
			MinNum:     1,
			MaxNum:     3,
		}
		afUnreg := admin.NewAdminForm(req, modelforms.NewBaseModelForm(req.Context(), p),
			panels.FieldPanel("Title"),
			unregPanel,
		)
		afUnreg.Load()
		htmlUnreg := string(afUnreg.BoundForm().AsP())
		docUnreg := parseDoc(t, htmlUnreg)
		if docUnreg.Find(`input[name="UnregChildren-0-Name"]`).Length() != 1 {
			t.Errorf("expected unregistered fallback Name input in rendered HTML:\n%s", htmlUnreg)
		}
	})
}

// ─────────────────────────────────────────────────────────────────────────────
// Tests: ModelFormPanel save/update/delete persistence against SQLite
// ─────────────────────────────────────────────────────────────────────────────

func TestModelFormPanelOneToManyAndManyToOneCRUD(t *testing.T) {
	childCfg := admin2.ModelOptions[*PanelTestChild]{
		Model: &PanelTestChild{},
		BindModel: func(a *admin2.Admin, app admin2.App, base *admin2.OptionsModel[*PanelTestChild]) (admin2.Model, error) {
			return &crudAdminModel[*PanelTestChild]{
				OptionsModel: base,
				createViewFn: func(a *admin2.Admin, mdl admin2.Model) admin2.CreateView {
					return admin2.AdminCreateView[*PanelTestChild]{
						BaseAdminView: admin2.BaseAdminView[admin2.CreateableModel]{
							Admin: a,
							Model: mdl.(admin2.CreateableModel),
						},
					}
				},
				editViewFn: func(a *admin2.Admin, mdl admin2.Model) admin2.EditView {
					return admin2.AdminEditView[*PanelTestChild]{
						BaseAdminView: admin2.BaseAdminView[admin2.EditableModel[*PanelTestChild]]{
							Admin: a,
							Model: mdl.(admin2.EditableModel[*PanelTestChild]),
						},
					}
				},
			}, nil
		},
	}

	env := newPanelTestEnv(t, "crud_admin", "/crud-admin", childCfg)

	parentPanels := func() []panels.Panel {
		return []panels.Panel{
			panels.FieldPanel("Title"),
			panels.FieldPanel("Slug"),
			&panels.ModelFormPanel[*PanelTestCategory, modelforms.ModelForm[*PanelTestCategory]]{
				Admin:      env.Admin,
				TargetType: &PanelTestCategory{},
				FieldName:  "Category",
				MinNum:     1,
				MaxNum:     1,
				Panels: []panels.Panel{
					panels.FieldPanel("Name"),
				},
			},
			&panels.ModelFormPanel[*PanelTestChild, modelforms.ModelForm[*PanelTestChild]]{
				Admin:      env.Admin,
				TargetType: &PanelTestChild{},
				FieldName:  "Children",
				MinNum:     0,
				MaxNum:     5,
				Panels: []panels.Panel{
					panels.FieldPanel("Label"),
					panels.FieldPanel("Quantity"),
				},
			},
		}
	}

	// 1. Create parent + pre-save ManyToOne Category + post-save OneToMany Children.
	postData := url.Values{
		"Title":           {"Order Alpha"},
		"Slug":            {"order-alpha"},
		"Category-0-Name": {"Hardware"},
		"Category-0-" + formsets.ORDERING_FIELD_NAME: {"0"},
		"Category-0-" + formsets.DELETION_FIELD_NAME: {"false"},
		"Children-0-Label":                           {"Widget A"},
		"Children-0-Quantity":                        {"2"},
		"Children-0-" + formsets.ORDERING_FIELD_NAME: {"0"},
		"Children-0-" + formsets.DELETION_FIELD_NAME: {"false"},
		"Children-1-Label":                           {"Widget B"},
		"Children-1-Quantity":                        {"5"},
		"Children-1-" + formsets.ORDERING_FIELD_NAME: {"1"},
		"Children-1-" + formsets.DELETION_FIELD_NAME: {"false"},
	}
	for k, v := range inlineMgmtValues("Category", 1, 0, 1, 1) {
		postData[k] = v
	}
	for k, v := range inlineMgmtValues("Children", 2, 0, 0, 5) {
		postData[k] = v
	}

	req := httptest.NewRequest(http.MethodPost, "/crud-admin/add", strings.NewReader(postData.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := req.ParseForm(); err != nil {
		t.Fatalf("ParseForm: %v", err)
	}

	parent := &PanelTestParent{}
	af := admin.NewAdminForm(req, modelforms.NewBaseModelForm(req.Context(), parent), parentPanels()...)
	af.Load()
	af.WithData(req.PostForm, nil, req)

	if !forms.IsValid(req.Context(), af) {
		t.Fatalf("expected valid form on create, errors=%v bound=%v", af.ErrorList(), af.BoundErrors())
	}
	if _, err := af.Save(); err != nil {
		t.Fatalf("af.Save() failed: %v", err)
	}

	if parent.ID == 0 {
		t.Fatalf("expected saved parent ID > 0")
	}
	if parent.Category == nil || parent.Category.ID == 0 || parent.Category.Name != "Hardware" {
		t.Fatalf("expected pre-saved ManyToOne Category 'Hardware', got %+v", parent.Category)
	}

	children, err := queries.GetQuerySet(&PanelTestChild{}).Filter("Parent", parent.ID).OrderBy("ID").All()
	if err != nil {
		t.Fatalf("query children: %v", err)
	}
	if len(children) != 2 {
		t.Fatalf("expected 2 saved children, got %d", len(children))
	}
	if children[0].Object.Label != "Widget A" || children[0].Object.Quantity != 2 {
		t.Errorf("unexpected child[0]: %+v", children[0].Object)
	}
	if children[1].Object.Label != "Widget B" || children[1].Object.Quantity != 5 {
		t.Errorf("unexpected child[1]: %+v", children[1].Object)
	}

	// 2. Edit parent: update child 0, delete child 1, add child 2.
	editData := url.Values{
		"Title":           {"Order Alpha Updated"},
		"Slug":            {"order-alpha"},
		"Category-0-Name": {"Hardware Pro"},
		"Category-0-" + formsets.ORDERING_FIELD_NAME: {"0"},
		"Category-0-" + formsets.DELETION_FIELD_NAME: {"false"},
		"Children-0-Label":                           {"Widget A+"},
		"Children-0-Quantity":                        {"10"},
		"Children-0-" + formsets.ORDERING_FIELD_NAME: {"0"},
		"Children-0-" + formsets.DELETION_FIELD_NAME: {"false"},
		"Children-1-Label":                           {"Widget B"},
		"Children-1-Quantity":                        {"5"},
		"Children-1-" + formsets.ORDERING_FIELD_NAME: {"1"},
		"Children-1-" + formsets.DELETION_FIELD_NAME: {"true"},
		"Children-2-Label":                           {"Widget C"},
		"Children-2-Quantity":                        {"7"},
		"Children-2-" + formsets.ORDERING_FIELD_NAME: {"2"},
		"Children-2-" + formsets.DELETION_FIELD_NAME: {"false"},
	}
	for k, v := range inlineMgmtValues("Category", 1, 1, 1, 1) {
		editData[k] = v
	}
	for k, v := range inlineMgmtValues("Children", 3, 2, 0, 5) {
		editData[k] = v
	}

	editReq := httptest.NewRequest(http.MethodPost, "/crud-admin/edit", strings.NewReader(editData.Encode()))
	editReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := editReq.ParseForm(); err != nil {
		t.Fatalf("ParseForm: %v", err)
	}

	reloadedRow, err := queries.GetQuerySet(&PanelTestParent{}).Filter("ID", parent.ID).Get()
	if err != nil {
		t.Fatalf("reload parent: %v", err)
	}
	editAF := admin.NewAdminForm(editReq, modelforms.NewBaseModelForm(editReq.Context(), reloadedRow.Object), parentPanels()...)
	editAF.Load()
	editAF.WithData(editReq.PostForm, nil, editReq)

	if !forms.IsValid(editReq.Context(), editAF) {
		t.Fatalf("expected valid form on edit, errors=%v bound=%v", editAF.ErrorList(), editAF.BoundErrors())
	}
	if _, err := editAF.Save(); err != nil {
		t.Fatalf("editAF.Save() failed: %v", err)
	}

	updatedChildren, err := queries.GetQuerySet(&PanelTestChild{}).Filter("Parent", parent.ID).OrderBy("ID").All()
	if err != nil {
		t.Fatalf("query updated children: %v", err)
	}
	if len(updatedChildren) != 2 {
		t.Fatalf("expected 2 children after update+delete+add, got %d", len(updatedChildren))
	}
	if updatedChildren[0].Object.Label != "Widget A+" || updatedChildren[0].Object.Quantity != 10 {
		t.Errorf("expected updated child[0] 'Widget A+' qty=10, got %+v", updatedChildren[0].Object)
	}
	if updatedChildren[1].Object.Label != "Widget C" || updatedChildren[1].Object.Quantity != 7 {
		t.Errorf("expected added child[1] 'Widget C' qty=7, got %+v", updatedChildren[1].Object)
	}

	catRow, err := queries.GetQuerySet(&PanelTestCategory{}).Filter("ID", parent.Category.ID).Get()
	if err != nil {
		t.Fatalf("query category: %v", err)
	}
	if catRow.Object.Name != "Hardware Pro" {
		t.Errorf("expected updated Category name 'Hardware Pro', got %q", catRow.Object.Name)
	}
}

// ─────────────────────────────────────────────────────────────────────────────
// End-to-End Tests: panels.* + panels.ModelFormPanel through admin2
// AdminCreateView[T] and AdminEditView[T] over HTTP against SQLite
// ─────────────────────────────────────────────────────────────────────────────

func TestEndToEndAdminCreateAndEditViewsWithPanels(t *testing.T) {
	childCfg := admin2.ModelOptions[*PanelTestChild]{
		Model: &PanelTestChild{},
		BindModel: func(a *admin2.Admin, app admin2.App, base *admin2.OptionsModel[*PanelTestChild]) (admin2.Model, error) {
			return &crudAdminModel[*PanelTestChild]{
				OptionsModel: base,
				createViewFn: func(a *admin2.Admin, mdl admin2.Model) admin2.CreateView {
					return admin2.AdminCreateView[*PanelTestChild]{
						BaseAdminView: admin2.BaseAdminView[admin2.CreateableModel]{
							Admin: a,
							Model: mdl.(admin2.CreateableModel),
						},
						FieldsView: admin2.FieldsView{
							Labels: map[string]func(context.Context) string{
								"Label": trans.S("New Child Label"),
							},
						},
						Panels: []admin.Panel{
							panels.FieldPanel("Label"),
							panels.FieldPanel("Quantity"),
						},
					}
				},
				editViewFn: func(a *admin2.Admin, mdl admin2.Model) admin2.EditView {
					return admin2.AdminEditView[*PanelTestChild]{
						BaseAdminView: admin2.BaseAdminView[admin2.EditableModel[*PanelTestChild]]{
							Admin: a,
							Model: mdl.(admin2.EditableModel[*PanelTestChild]),
						},
						FieldsView: admin2.FieldsView{
							Labels: map[string]func(context.Context) string{
								"Label": trans.S("Existing Child Label"),
							},
						},
						Panels: []admin.Panel{
							panels.FieldPanel("Label"),
							panels.FieldPanel("Quantity"),
						},
					}
				},
			}, nil
		},
	}

	buildParentPanels := func(minChildren, extraChildren int) []panels.Panel {
		// Notice ModelFormPanel.Admin is nil (resolved via AdminFromContext)
		// and ModelFormPanel.Panels is nil (resolved via child view's GetPanels).
		return []panels.Panel{
			panels.TitlePanel(panels.FieldPanel("Title")).WithOutputFields("Slug"),
			panels.LabeledRowPanel("Metadata", "Slug and notes",
				panels.FieldPanel("Slug"),
				panels.FieldPanel("Notes"),
			),
			&panels.AlertPanel{
				Type:  panels.ALERT_INFO,
				Label: "Inline Help",
				HTML:  "Add child rows below",
			},
			&panels.ModelFormPanel[*PanelTestChild, modelforms.ModelForm[*PanelTestChild]]{
				TargetType: &PanelTestChild{},
				FieldName:  "Children",
				MinNum:     minChildren,
				MaxNum:     5,
				Extra:      extraChildren,
			},
		}
	}

	parentCfg := admin2.ModelOptions[*PanelTestParent]{
		Model: &PanelTestParent{},
		BindModel: func(a *admin2.Admin, app admin2.App, base *admin2.OptionsModel[*PanelTestParent]) (admin2.Model, error) {
			return &crudAdminModel[*PanelTestParent]{
				OptionsModel: base,
				createViewFn: func(a *admin2.Admin, mdl admin2.Model) admin2.CreateView {
					return admin2.AdminCreateView[*PanelTestParent]{
						BaseAdminView: admin2.BaseAdminView[admin2.CreateableModel]{
							Admin: a,
							Model: mdl.(admin2.CreateableModel),
						},
						Panels: buildParentPanels(1, 0),
					}
				},
				editViewFn: func(a *admin2.Admin, mdl admin2.Model) admin2.EditView {
					return admin2.AdminEditView[*PanelTestParent]{
						BaseAdminView: admin2.BaseAdminView[admin2.EditableModel[*PanelTestParent]]{
							Admin: a,
							Model: mdl.(admin2.EditableModel[*PanelTestParent]),
						},
						Panels: buildParentPanels(0, 1),
					}
				},
			}, nil
		},
	}

	env := newPanelTestEnv(t, "e2e_admin", "/e2e-admin", childCfg, parentCfg)

	addURL, impl, err := env.Admin.ModelURL(&PanelTestParent{}, admin2.URL_ADD)
	if !impl || err != nil {
		t.Fatalf("ModelURL add failed: impl=%v err=%v", impl, err)
	}
	listURL, impl, err := env.Admin.ModelURL(&PanelTestParent{}, admin2.URL_INDEX)
	if !impl || err != nil {
		t.Fatalf("ModelURL index failed: impl=%v err=%v", impl, err)
	}

	// 1. GET create view: verify re-exported panels + BoundModelFormPanel + child CreateView custom label.
	getAdd := env.Get(addURL)
	if getAdd.Code != http.StatusOK {
		t.Fatalf("GET %s expected 200, got %d:\n%s", addURL, getAdd.Code, getAdd.Body.String())
	}
	addDoc := parseDoc(t, getAdd.Body.String())
	if addDoc.Find(`.panel-title input[name="Title"]`).Length() != 1 {
		t.Errorf("expected TitlePanel input in create view HTML")
	}
	if !strings.Contains(getAdd.Body.String(), "Add child rows below") {
		t.Errorf("expected AlertPanel HTML in create view")
	}
	if addDoc.Find(`.modelform-panel[data-controller~="inline-panel"]`).Length() != 1 {
		t.Errorf("expected BoundModelFormPanel container in create view HTML")
	}
	if addDoc.Find(`input[name="Children-0-Label"]`).Length() != 1 {
		t.Errorf("expected inline child Label input in create view HTML")
	}
	if addDoc.Find(`input[name="Children-0-Secret"]`).Length() != 0 {
		t.Errorf("expected omitted Secret field not to render from child view default GetPanels")
	}
	if !strings.Contains(addDoc.Text(), "New Child Label") {
		t.Errorf("expected child AdminCreateView custom label 'New Child Label' in create view HTML")
	}

	// 2. POST create view with invalid inline child (Label too short) -> stays 200, shows error, nothing saved.
	invalidPost := url.Values{
		"Title":               {"Should Rollback"},
		"Slug":                {"should-rollback"},
		"Notes":               {"n/a"},
		"Children-0-Label":    {"X"}, // MinLength: 2
		"Children-0-Quantity": {"1"},
		"Children-0-" + formsets.ORDERING_FIELD_NAME: {"0"},
		"Children-0-" + formsets.DELETION_FIELD_NAME: {"false"},
	}
	for k, v := range inlineMgmtValues("Children", 1, 0, 1, 5) {
		invalidPost[k] = v
	}
	recInvalid := env.PostForm(addURL, invalidPost)
	if recInvalid.Code != http.StatusOK {
		t.Fatalf("expected 200 on invalid inline POST, got %d", recInvalid.Code)
	}
	invDoc := parseDoc(t, recInvalid.Body.String())
	if invDoc.Find(`.panel__errors`).Length() == 0 {
		t.Errorf("expected inline validation errors rendered in HTML")
	}
	countParents, _ := queries.GetQuerySet(&PanelTestParent{}).Count()
	if countParents != 0 {
		t.Fatalf("expected 0 parents saved after invalid inline form submission, got %d", countParents)
	}

	// 3. POST create view with valid parent + 2 inline children -> 303 redirect to list view + DB persisted.
	validCreate := url.Values{
		"Title":               {"Invoice 100"},
		"Slug":                {"invoice-100"},
		"Notes":               {"Created via admin2"},
		"Children-0-Label":    {"Line One"},
		"Children-0-Quantity": {"3"},
		"Children-0-" + formsets.ORDERING_FIELD_NAME: {"0"},
		"Children-0-" + formsets.DELETION_FIELD_NAME: {"false"},
		"Children-1-Label":                           {"Line Two"},
		"Children-1-Quantity":                        {"4"},
		"Children-1-" + formsets.ORDERING_FIELD_NAME: {"1"},
		"Children-1-" + formsets.DELETION_FIELD_NAME: {"false"},
	}
	for k, v := range inlineMgmtValues("Children", 2, 0, 1, 5) {
		validCreate[k] = v
	}
	recCreate := env.PostForm(addURL, validCreate)
	if recCreate.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 on valid create POST, got %d:\n%s", recCreate.Code, recCreate.Body.String())
	}
	if loc := recCreate.Header().Get("Location"); loc != listURL {
		t.Errorf("expected redirect to %q, got %q", listURL, loc)
	}

	parentRows, err := queries.GetQuerySet(&PanelTestParent{}).All()
	if err != nil || len(parentRows) != 1 {
		t.Fatalf("expected 1 saved parent, got len=%d err=%v", len(parentRows), err)
	}
	savedParent := parentRows[0].Object
	if savedParent.Title != "Invoice 100" || savedParent.Slug != "invoice-100" {
		t.Errorf("unexpected saved parent: %+v", savedParent)
	}

	savedChildren, err := queries.GetQuerySet(&PanelTestChild{}).Filter("Parent", savedParent.ID).OrderBy("ID").All()
	if err != nil || len(savedChildren) != 2 {
		t.Fatalf("expected 2 saved children, got len=%d err=%v", len(savedChildren), err)
	}
	if savedChildren[0].Object.Label != "Line One" || savedChildren[1].Object.Label != "Line Two" {
		t.Errorf("unexpected saved children: %+v, %+v", savedChildren[0].Object, savedChildren[1].Object)
	}

	// 4. GET edit view: existing children use EditView custom label, extra row uses CreateView custom label!
	editURL, impl, err := env.Admin.ModelURL(&PanelTestParent{}, admin2.URL_EDIT, savedParent.ID)
	if !impl || err != nil {
		t.Fatalf("ModelURL edit failed: impl=%v err=%v", impl, err)
	}
	getEdit := env.Get(editURL)
	if getEdit.Code != http.StatusOK {
		t.Fatalf("GET %s expected 200, got %d:\n%s", editURL, getEdit.Code, getEdit.Body.String())
	}
	editDoc := parseDoc(t, getEdit.Body.String())
	if editDoc.Find(`input[name="Children-0-Label"]`).Length() != 1 ||
		editDoc.Find(`input[name="Children-1-Label"]`).Length() != 1 {
		t.Errorf("expected 2 existing inline child inputs on edit GET")
	}
	tplHTML, err := editDoc.Find(`template.modelform-panel__empty-form`).Html()
	if err != nil || !strings.Contains(tplHTML, `name="Children-__INDEX__-Label"`) {
		t.Errorf("expected empty-form template with Children-__INDEX__-Label, got err=%v html=%q", err, tplHTML)
	}
	editText := editDoc.Text()
	if !strings.Contains(editText, "Existing Child Label") {
		t.Errorf("expected child AdminEditView custom label 'Existing Child Label' on edit GET")
	}
	if !strings.Contains(tplHTML, "New Child Label") {
		t.Errorf("expected child AdminCreateView custom label 'New Child Label' in empty-form template on edit GET")
	}

	// 5. POST edit view: rename parent, update child 0, delete child 1, add child 2.
	validEdit := url.Values{
		"Title":               {"Invoice 100 Revised"},
		"Slug":                {"invoice-100-rev"},
		"Notes":               {"Updated via admin2"},
		"Children-0-Label":    {"Line One Updated"},
		"Children-0-Quantity": {"9"},
		"Children-0-" + formsets.ORDERING_FIELD_NAME: {"0"},
		"Children-0-" + formsets.DELETION_FIELD_NAME: {"false"},
		"Children-1-Label":                           {"Line Two"},
		"Children-1-Quantity":                        {"4"},
		"Children-1-" + formsets.ORDERING_FIELD_NAME: {"1"},
		"Children-1-" + formsets.DELETION_FIELD_NAME: {"true"},
		"Children-2-Label":                           {"Line Three New"},
		"Children-2-Quantity":                        {"12"},
		"Children-2-" + formsets.ORDERING_FIELD_NAME: {"2"},
		"Children-2-" + formsets.DELETION_FIELD_NAME: {"false"},
	}
	for k, v := range inlineMgmtValues("Children", 3, 2, 0, 5) {
		validEdit[k] = v
	}
	recEdit := env.PostForm(editURL, validEdit)
	if recEdit.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 on valid edit POST, got %d:\n%s", recEdit.Code, recEdit.Body.String())
	}

	reloadedParent, err := queries.GetQuerySet(&PanelTestParent{}).Filter("ID", savedParent.ID).Get()
	if err != nil {
		t.Fatalf("reload parent: %v", err)
	}
	if reloadedParent.Object.Title != "Invoice 100 Revised" || reloadedParent.Object.Slug != "invoice-100-rev" {
		t.Errorf("unexpected updated parent: %+v", reloadedParent.Object)
	}

	finalChildren, err := queries.GetQuerySet(&PanelTestChild{}).Filter("Parent", savedParent.ID).OrderBy("ID").All()
	if err != nil {
		t.Fatalf("query final children: %v", err)
	}
	if len(finalChildren) != 2 {
		t.Fatalf("expected 2 final children after update+delete+add, got %d", len(finalChildren))
	}
	if finalChildren[0].Object.Label != "Line One Updated" || finalChildren[0].Object.Quantity != 9 {
		t.Errorf("unexpected final child[0]: %+v", finalChildren[0].Object)
	}
	if finalChildren[1].Object.Label != "Line Three New" || finalChildren[1].Object.Quantity != 12 {
		t.Errorf("unexpected final child[1]: %+v", finalChildren[1].Object)
	}
}

func TestModelFormPanelNestedInTabbedPanelAndCustomSave(t *testing.T) {
	env := newPanelTestEnv(t, "tab_admin", "/tab-admin")

	var customSaveLabels []string
	tabPanels := []panels.Panel{
		panels.TabbedPanel(
			panels.PanelTab("General",
				panels.FieldPanel("Title"),
				panels.FieldPanel("Slug"),
			),
			panels.PanelTab("Items",
				panels.PanelGroup(
					&panels.ModelFormPanel[*PanelTestChild, modelforms.ModelForm[*PanelTestChild]]{
						Admin:      env.Admin,
						TargetType: &PanelTestChild{},
						FieldName:  "Children",
						MinNum:     1,
						MaxNum:     3,
						Panels: []panels.Panel{
							panels.FieldPanel("Label"),
							panels.FieldPanel("Quantity"),
						},
						SaveInstance: func(ctx context.Context, form modelforms.ModelForm[*PanelTestChild], instance *PanelTestChild) error {
							customSaveLabels = append(customSaveLabels, instance.Label)
							_, err := queries.GetQuerySet(instance).WithContext(ctx).Create(instance)
							return err
						},
					},
				),
			),
		),
	}

	postData := url.Values{
		"Title":               {"Tabbed Parent"},
		"Slug":                {"tabbed-parent"},
		"Children-0-Label":    {"Nested Item"},
		"Children-0-Quantity": {"8"},
		"Children-0-" + formsets.ORDERING_FIELD_NAME: {"0"},
		"Children-0-" + formsets.DELETION_FIELD_NAME: {"false"},
	}
	for k, v := range inlineMgmtValues("Children", 1, 0, 1, 3) {
		postData[k] = v
	}

	req := httptest.NewRequest(http.MethodPost, "/tab-admin/add", strings.NewReader(postData.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := req.ParseForm(); err != nil {
		t.Fatalf("ParseForm: %v", err)
	}

	parent := &PanelTestParent{}
	af := admin.NewAdminForm(req, modelforms.NewBaseModelForm(req.Context(), parent), tabPanels...)
	af.Load()
	if af.FormSet() == nil {
		t.Fatalf("expected non-nil FormSet() when panels.ModelFormPanel is nested inside TabbedPanel + PanelGroup")
	}
	af.WithData(req.PostForm, nil, req)

	if !forms.IsValid(req.Context(), af) {
		t.Fatalf("expected valid form, errors=%v bound=%v", af.ErrorList(), af.BoundErrors())
	}
	if _, err := af.Save(); err != nil {
		t.Fatalf("af.Save() failed: %v", err)
	}

	if !slices.Equal(customSaveLabels, []string{"Nested Item"}) {
		t.Fatalf("expected custom SaveInstance callback for ['Nested Item'], got %v", customSaveLabels)
	}

	children, err := queries.GetQuerySet(&PanelTestChild{}).Filter("Parent", parent.ID).All()
	if err != nil || len(children) != 1 || children[0].Object.Label != "Nested Item" || children[0].Object.Quantity != 8 {
		t.Fatalf("expected 1 saved nested child, got len=%d err=%v", len(children), err)
	}
}
