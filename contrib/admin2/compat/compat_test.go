//go:build test
// +build test

package compat_test

import (
	"context"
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
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/admin2"
	"github.com/Nigel2392/go-django/contrib/admin2/compat"
	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	"github.com/Nigel2392/go-django/contrib/filters"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	"github.com/Nigel2392/go-django/queries/src/expr"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/PuerkitoBio/goquery"
	"github.com/elliotchance/orderedmap/v2"
)

type compatWidget struct {
	ID       int `attrs:"primary;readonly"`
	Name     string
	Category string
	Active   bool `attrs:"blank"`
}

func (w *compatWidget) String() string { return w.Name }
func (w *compatWidget) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*compatWidget](ctx, w)
}
func (w *compatWidget) Save() error {
	var err error
	if w.ID == 0 {
		_, err = queries.GetQuerySet(w).ExplicitSave().Create(w)
	} else {
		_, err = queries.GetQuerySet(w).ExplicitSave().Update(w)
	}
	return err
}
func (w *compatWidget) Delete() error {
	_, err := queries.GetQuerySet(w).Filter("ID", w.ID).ExplicitSave().Delete()
	return err
}

type compatGadget struct {
	ID    int `attrs:"primary;readonly"`
	Title string
}

func (g *compatGadget) String() string { return g.Title }
func (g *compatGadget) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*compatGadget](ctx, g)
}

type compatNativeItem struct {
	ID    int `attrs:"primary;readonly"`
	Label string
}

func (n *compatNativeItem) String() string { return n.Label }
func (n *compatNativeItem) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*compatNativeItem](ctx, n)
}

type compatUser struct {
	ID              int `attrs:"primary;readonly"`
	Username        string
	LoggedIn        bool
	IsAdministrator bool
}

func (u *compatUser) String() string { return u.Username }
func (u *compatUser) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*compatUser](ctx, u)
}
func (u *compatUser) IsAuthenticated() bool { return u.LoggedIn }
func (u *compatUser) IsAdmin() bool         { return u.IsAdministrator }

type compatAuth struct{}

func (*compatAuth) HandleLogin(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "compat-login")
}
func (*compatAuth) Logout(*http.Request) error { return nil }

type compatPermTester struct{}

func (*compatPermTester) HasPermission(r *http.Request, _ ...string) bool {
	u := authentication.Retrieve(r)
	return u != nil && u.IsAdmin()
}
func (p *compatPermTester) HasObjectPermission(r *http.Request, _ any, perms ...string) bool {
	return p.HasPermission(r, perms...)
}

var (
	initCompatTestOnce sync.Once
	origFirstRenderSig signals.Signal[*tpl.TemplateRenderer]
)

func init() {
	contenttypes.Register(&contenttypes.ContentTypeDefinition{
		ContentObject:  &compatWidget{},
		GetObject:      func() any { return &compatWidget{} },
		GetLabel:       trans.S("Widget"),
		GetPluralLabel: trans.S("Widgets"),
	})
	contenttypes.Register(&contenttypes.ContentTypeDefinition{
		ContentObject:  &compatGadget{},
		GetObject:      func() any { return &compatGadget{} },
		GetLabel:       trans.S("Gadget"),
		GetPluralLabel: trans.S("Gadgets"),
	})
	contenttypes.Register(&contenttypes.ContentTypeDefinition{
		ContentObject:  &compatNativeItem{},
		GetObject:      func() any { return &compatNativeItem{} },
		GetLabel:       trans.S("Native Item"),
		GetPluralLabel: trans.S("Native Items"),
	})
}

func setupCompatEnv(t *testing.T, appCfg *compat.Application, configs ...admin2.ModelConfigOrModel) (*django.Application, *admin2.Admin) {
	t.Helper()

	initCompatTestOnce.Do(func() {
		origFirstRenderSig = tpl.Global.FirstRender()
		autherrors.RegisterHook("nonexistent-fallback")
	})

	prevPerms := permissions.Tester
	permissions.Tester = &compatPermTester{}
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

	_, db := testdb.Open()

	adminSite := admin2.NewAdmin("staff", "/staff", admin2.Config{
		Dependencies: []string{"messages"},
		HomeView:     admin2.HomeView,
		SearchView:   admin2.SearchView,
		Authenticate: &compatAuth{},
	})

	targetDjangoApp := apps.NewAppConfig(appCfg.GetName())
	targetDjangoApp.ModelObjects = []attrs.Definer{&compatWidget{}, &compatGadget{}, &compatNativeItem{}}

	regApp := apps.NewAppConfig("_test_compat_reg")
	regApp.Init = func(django.Settings) error {
		return adminSite.Register(appCfg, configs...)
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
			targetDjangoApp,
			regApp,
			adminSite,
		),
		django.Flag(django.FlagSkipCmds, django.FlagSkipChecks, django.FlagSkipDepsCheck),
	)

	if err := app.Initialize(); err != nil {
		t.Fatalf("App.Initialize failed: %v", err)
	}

	user := &compatUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}
	app.Mux.Use(authentication.AddUserMiddleware(func(*http.Request) authentication.User {
		return user
	}))

	tables := quest.Table(t, &compatWidget{}, &compatGadget{}, &compatNativeItem{})
	tables.IfNotExists = true
	tables.Create()
	t.Cleanup(tables.Drop)

	return app, adminSite
}

func doReq(app *django.Application, method, target string, form url.Values) *httptest.ResponseRecorder {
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
	app.Mux.ServeHTTP(rec, req)
	return rec
}

type nativeListModel struct {
	*admin2.OptionsModel[*compatNativeItem]
}

func (m *nativeListModel) ListColumn(_ context.Context, field string) list.ListColumn[*compatNativeItem] {
	return list.Column[*compatNativeItem](trans.S(field), field)
}

func (m *nativeListModel) ListView(adminSite *admin2.Admin, model admin2.Model) admin2.ListView {
	return admin2.AdminListView[*compatNativeItem]{
		BaseAdminView: admin2.BaseAdminView[admin2.ListableModel[*compatNativeItem]]{
			Admin: adminSite,
			Model: model.(admin2.ListableModel[*compatNativeItem]),
		},
		FieldsView: admin2.FieldsView{Fields: []string{"Label"}},
	}
}

func TestCompatApplicationV1CRUDAndCoexistence(t *testing.T) {
	var bulkActivated int
	var customRouteHit bool

	v1Widget := admin.ModelOptions{
		Name:                "widgets",
		Model:               &compatWidget{},
		MenuOrder:           10,
		MenuLabel:           trans.S("V1 Widgets"),
		RegisterToAdminMenu: true,
		Labels: map[string]func(context.Context) string{
			"Category": trans.S("Segment"),
		},
		ListView: admin.ListViewOptions{
			ViewOptions: admin.ViewOptions{
				Fields: []string{"Name", "Category", "Active"},
			},
			Ordering: []string{"-ID"},
			Format: map[string]func(any) any{
				"Name": func(v any) any {
					return strings.ToUpper(fmt.Sprint(v))
				},
			},
			Filters: []filters.FilterSpec[attrs.Definer]{
				&filters.BaseFilterSpec[*queries.QuerySet[attrs.Definer]]{
					SpecName: "Category",
					FormField: fields.CharField(
						fields.Label(trans.S("Category")),
						fields.Required(false),
					),
					Apply: func(_ *http.Request, value any, qs *queries.QuerySet[attrs.Definer]) (*queries.QuerySet[attrs.Definer], error) {
						s := fmt.Sprint(value)
						if value == nil || s == "" {
							return qs, nil
						}
						return qs.Filter("Category", s), nil
					},
				},
			},
			BulkActions: []admin.BulkAction{
				admin.BulkActionDelete,
				&admin.BaseBulkAction{
					ID:       "activate",
					Ordering: 1,
					Btn:      admin.BulkActionButton(trans.S("Activate"), components.ClassTypeSecondary, "activate", true),
					Func: func(_ http.ResponseWriter, _ *http.Request, _ *admin.ModelDefinition, qs *queries.QuerySet[attrs.Definer]) (int, error) {
						rows, err := qs.All()
						if err != nil {
							return 0, err
						}
						n := 0
						for obj := range rows.Objects() {
							w := obj.(*compatWidget)
							w.Active = true
							if err := w.Save(); err != nil {
								return 0, err
							}
							n++
						}
						bulkActivated += n
						return n, nil
					},
				},
			},
			Search: &searches.SearchOptions{
				Fields: []searches.SearchField{
					{Name: "Name", Lookup: expr.LOOKUP_ICONTANS},
				},
			},
		},
		AddView: admin.FormViewOptions{
			Panels: []admin.Panel{
				admin.FieldPanel("Name"),
				admin.FieldPanel("Category"),
			},
			Defaults: func(_ *http.Request, _ attrs.Definer, _ admin.FormViewOptions, initial map[string]any) {
				initial["Category"] = "default-seg"
			},
		},
		EditView: admin.FormViewOptions{
			Panels: []admin.Panel{
				admin.FieldPanel("Name"),
				admin.FieldPanel("Category"),
				admin.FieldPanel("Active"),
			},
		},
		Routing: func(rt mux.Multiplexer, _ *admin.AdminApplication, _ *admin.AppDefinition, _ *admin.ModelDefinition) {
			rt.Get("ping/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				customRouteHit = true
				_, _ = io.WriteString(w, "pong")
			}), "ping")
		},
	}

	v2Native := admin2.ModelOptions[*compatNativeItem]{
		Model:        &compatNativeItem{},
		NameOverride: "native_items",
		Label:        trans.S("Native Item"),
		PluralLabel:  trans.S("Native Items"),
		BindModel: func(_ *admin2.Admin, _ admin2.App, base *admin2.OptionsModel[*compatNativeItem]) (admin2.Model, error) {
			return &nativeListModel{OptionsModel: base}, nil
		},
	}

	appCfg := compat.Wrap(admin2.Application{
		Name:          "inventory",
		Label:         trans.S("Inventory"),
		FullAdminMenu: true,
	})

	djApp, adminSite := setupCompatEnv(t, appCfg, v1Widget, v2Native)

	// 1. Custom Routing on v1 ModelOptions works under /staff/
	recPing := doReq(djApp, http.MethodGet, "/staff/apps/inventory/widgets/ping/", nil)
	if recPing.Code != http.StatusOK || !customRouteHit || recPing.Body.String() != "pong" {
		t.Fatalf("custom v1 route failed: code=%d hit=%v body=%q", recPing.Code, customRouteHit, recPing.Body.String())
	}

	// 2. Add view renders Defaults + Panels and saves on POST
	addURL := "/staff/apps/inventory/widgets/add/"
	recAddGet := doReq(djApp, http.MethodGet, addURL, nil)
	if recAddGet.Code != http.StatusOK {
		t.Fatalf("GET %s -> %d", addURL, recAddGet.Code)
	}
	if !strings.Contains(recAddGet.Body.String(), "default-seg") {
		t.Fatalf("expected AddView Defaults value default-seg in form")
	}

	recAddPost := doReq(djApp, http.MethodPost, addURL, url.Values{
		"Name":     {"Sprocket"},
		"Category": {"hardware"},
	})
	if recAddPost.Code != http.StatusSeeOther || recAddPost.Header().Get("Location") != "/staff/apps/inventory/widgets/" {
		t.Fatalf("POST add -> (%d, %q)", recAddPost.Code, recAddPost.Header().Get("Location"))
	}

	// Seed a second item for filtering & bulk delete tests
	second := &compatWidget{Name: "bolt", Category: "fasteners"}
	if err := second.Save(); err != nil {
		t.Fatalf("seed second failed: %v", err)
	}

	// 3. List view renders formatted columns, label override, filter, and sidebar menu
	listURL := "/staff/apps/inventory/widgets/"
	recList := doReq(djApp, http.MethodGet, listURL, nil)
	if recList.Code != http.StatusOK {
		t.Fatalf("GET %s -> %d", listURL, recList.Code)
	}
	listBody := recList.Body.String()
	if strings.Contains(listBody, "/admin/") {
		t.Fatalf("unexpected /admin/ leak in compat list response")
	}
	if !strings.Contains(listBody, "SPROCKET") || !strings.Contains(listBody, "BOLT") {
		t.Fatalf("expected Format uppercase values SPROCKET and BOLT in list body:\n%s", listBody)
	}
	if !strings.Contains(listBody, "Segment") {
		t.Fatalf("expected overridden label Segment in list body")
	}
	if !strings.Contains(listBody, "V1 Widgets") || !strings.Contains(listBody, "Native Item") {
		t.Fatalf("expected both v1 and v2 menu items in sidebar")
	}

	// Filter check
	recFilter := doReq(djApp, http.MethodGet, listURL+"?filters-Category=hardware", nil)
	if !strings.Contains(recFilter.Body.String(), "SPROCKET") || strings.Contains(recFilter.Body.String(), "BOLT") {
		t.Fatalf("expected Category filter to show only SPROCKET, got:\n%s", recFilter.Body.String())
	}

	// 4. Edit view
	editURL := fmt.Sprintf("/staff/apps/inventory/widgets/edit/%d/", second.ID)
	recEditPost := doReq(djApp, http.MethodPost, editURL, url.Values{
		"Name":     {"Hex Bolt"},
		"Category": {"fasteners"},
	})
	if recEditPost.Code != http.StatusSeeOther {
		t.Fatalf("POST edit -> %d: %s", recEditPost.Code, recEditPost.Body.String())
	}

	// 5. Custom BulkAction
	recBulkAct := doReq(djApp, http.MethodPost, listURL, url.Values{
		"list_action":      {"activate"},
		"list__row_select": {fmt.Sprint(second.ID)},
	})
	if recBulkAct.Code != http.StatusSeeOther || bulkActivated != 1 {
		t.Fatalf("custom BulkAction -> code=%d activated=%d", recBulkAct.Code, bulkActivated)
	}

	// 6. Adapted BulkActionDelete redirects to /staff/... without /admin/ leak
	recBulkDelRedirect := doReq(djApp, http.MethodPost, listURL, url.Values{
		"list_action":      {"delete"},
		"list__row_select": {fmt.Sprint(second.ID)},
	})
	if recBulkDelRedirect.Code != http.StatusSeeOther {
		t.Fatalf("BulkActionDelete -> %d", recBulkDelRedirect.Code)
	}
	loc := recBulkDelRedirect.Header().Get("Location")
	if !strings.HasPrefix(loc, "/staff/apps/inventory/widgets/delete/?") || strings.Contains(loc, "/admin/") {
		t.Fatalf("unexpected BulkActionDelete redirect Location %q", loc)
	}

	// 7. Single Delete view
	recDelPost := doReq(djApp, http.MethodPost, fmt.Sprintf("/staff/apps/inventory/widgets/delete/%d/", second.ID), url.Values{})
	if recDelPost.Code != http.StatusSeeOther {
		t.Fatalf("POST delete -> %d", recDelPost.Code)
	}

	// 8. Global Search works on v1 model with /staff edit links
	recSearch := doReq(djApp, http.MethodGet, "/staff/search/?global-search=sprocket", nil)
	if recSearch.Code != http.StatusOK {
		t.Fatalf("GET search -> %d", recSearch.Code)
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(recSearch.Body.String()))
	if err != nil {
		t.Fatalf("parse search HTML failed: %v", err)
	}
	if doc.Find(`a[href*="/staff/apps/inventory/widgets/edit/1/"]`).Length() == 0 {
		t.Fatalf("expected search result edit link for /staff/apps/inventory/widgets/edit/1/\nBody:\n%s", recSearch.Body.String())
	}

	// Verify native admin2 model in same app works too
	recNative := doReq(djApp, http.MethodGet, "/staff/apps/inventory/native_items/", nil)
	if recNative.Code != http.StatusOK {
		t.Fatalf("GET native v2 sibling list -> %d", recNative.Code)
	}

	_ = adminSite
}

func TestCompatDisallowFlagsAndMenuVisibility(t *testing.T) {
	disallowed := &admin.ModelOptions{
		Name:                "gadgets",
		Model:               &compatGadget{},
		DisallowCreate:      true,
		DisallowEdit:        true,
		DisallowDelete:      true,
		RegisterToAdminMenu: false,
		ListView: admin.ListViewOptions{
			ViewOptions: admin.ViewOptions{Fields: []string{"Title"}},
		},
	}

	appCfg := &compat.Application{
		Application: admin2.Application{
			Name:  "inventory",
			Label: trans.S("Inventory"),
		},
	}

	djApp, adminSite := setupCompatEnv(t, appCfg, disallowed)

	if adminSite.CanModelURL(&compatGadget{}, admin2.URL_ADD) {
		t.Fatal("expected CanModelURL(add) to be false when DisallowCreate=true")
	}
	if adminSite.CanModelURL(&compatGadget{}, admin2.URL_EDIT) {
		t.Fatal("expected CanModelURL(edit) to be false when DisallowEdit=true")
	}
	if adminSite.CanModelURL(&compatGadget{}, admin2.URL_DELETE) {
		t.Fatal("expected CanModelURL(delete) to be false when DisallowDelete=true")
	}
	if adminSite.CanModelURL(&compatGadget{}, admin2.URL_BULK_DELETE) {
		t.Fatal("expected CanModelURL(bulk_delete) to be false when DisallowDelete=true")
	}
	if !adminSite.CanModelURL(&compatGadget{}, admin2.URL_INDEX) {
		t.Fatal("expected CanModelURL(index) to be true when DisallowList=false")
	}

	if recAdd := doReq(djApp, http.MethodGet, "/staff/apps/inventory/gadgets/add/", nil); recAdd.Code != http.StatusNotFound {
		t.Fatalf("GET disallowed add -> %d, want 404", recAdd.Code)
	}
	if recEdit := doReq(djApp, http.MethodGet, "/staff/apps/inventory/gadgets/edit/1/", nil); recEdit.Code != http.StatusNotFound {
		t.Fatalf("GET disallowed edit -> %d, want 404", recEdit.Code)
	}
	if recDel := doReq(djApp, http.MethodGet, "/staff/apps/inventory/gadgets/delete/1/", nil); recDel.Code != http.StatusNotFound {
		t.Fatalf("GET disallowed delete -> %d, want 404", recDel.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/staff/", nil)
	def := adminSite.FindDefinition(&compatGadget{})
	if def.GetMenuItem(req) != nil {
		t.Fatal("expected GetMenuItem to return nil when RegisterToAdminMenu=false")
	}
}

func TestCompatFromAppDefinition(t *testing.T) {
	v1Site := &admin.AdminApplication{
		Ordering: []string{},
		Apps:     orderedmap.NewOrderedMap[string, *admin.AppDefinition](),
	}
	v1App := v1Site.RegisterApp("inventory", admin.AppOptions{
		AppLabel:            trans.S("Legacy Inventory"),
		MenuLabel:           trans.S("Legacy Menu"),
		RegisterToAdminMenu: true,
		EnableIndexView:     true,
		MediaFn: func() media.Media {
			m := media.NewMedia()
			m.AddCSS(media.CSS(`<link rel="stylesheet" href="/static/compat_test.css">`))
			return m
		},
	})
	modelDef := v1App.Register(admin.ModelOptions{
		Name:                "widgets",
		Model:               &compatWidget{},
		RegisterToAdminMenu: true,
		ListView: admin.ListViewOptions{
			ViewOptions: admin.ViewOptions{Fields: []string{"Name"}},
		},
	})
	if modelDef == nil {
		t.Fatal("expected non-nil v1 ModelDefinition")
	}

	appCfg := compat.FromAppDefinition(v1App, v1Site)
	djApp, _ := setupCompatEnv(t, appCfg, compat.AppModels(v1App)...)

	recHome := doReq(djApp, http.MethodGet, "/staff/", nil)
	if recHome.Code != http.StatusOK {
		t.Fatalf("GET /staff/ -> %d", recHome.Code)
	}
	if !strings.Contains(recHome.Body.String(), "Legacy Menu") {
		t.Fatalf("expected Legacy Menu from v1App in sidebar")
	}
	if !strings.Contains(recHome.Body.String(), "/static/compat_test.css") {
		t.Fatalf("expected v1App MediaFn stylesheet in head")
	}

	recIdx := doReq(djApp, http.MethodGet, "/staff/apps/inventory/", nil)
	if recIdx.Code != http.StatusOK || !strings.Contains(recIdx.Body.String(), "Legacy Inventory") {
		t.Fatalf("GET app index -> %d\n%s", recIdx.Code, recIdx.Body.String())
	}
}
