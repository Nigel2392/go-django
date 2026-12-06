//go:build test
// +build test

package admin

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
	"github.com/a-h/templ"
)

type v1StaticView struct {
	body string
}

func (v1StaticView) ServeXXX(http.ResponseWriter, *http.Request) {}
func (v v1StaticView) ServeHTTP(w http.ResponseWriter, _ *http.Request, _ ctx.Context) {
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, v.body)
}

type v1TestURLBuilder struct{}

func (v1TestURLBuilder) BuildRouting(rt mux.Multiplexer, _ any) error {
	rt.Get("builder-ping/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "builder-pong")
	}), "builder_ping")
	return nil
}

type v1TestBulkAction[T attrs.Definer] struct {
	called   bool
	gotModel Model
}

func (a *v1TestBulkAction[T]) Order() int   { return 10 }
func (a *v1TestBulkAction[T]) Name() string { return "mark_active" }
func (a *v1TestBulkAction[T]) Button() templ.Component {
	return BulkActionButton(trans.S("Mark Active"), components.ClassTypeSecondary, "mark_active", true)
}
func (a *v1TestBulkAction[T]) HasPermission(_ *http.Request, _ Model) bool { return true }
func (a *v1TestBulkAction[T]) Execute(_ http.ResponseWriter, _ *http.Request, model Model, qs *queries.QuerySet[T]) (int, error) {
	a.called = true
	a.gotModel = model
	rows, err := qs.All()
	if err != nil {
		return 0, err
	}
	return len(rows), nil
}

func TestV1Definitions_AppAndTypedCRUD(t *testing.T) {
	bulkAct := &v1TestBulkAction[*TestItem]{}
	var customRouteHit bool

	app := &AppDefinition{
		Name: "catalog",
		Options: AppOptions{
			RegisterToAdminMenu: true,
			FullAdminMenu:       true,
			EnableIndexView:     true,
			AppLabel:            trans.S("Catalog App"),
			AppDescription:      trans.S("Catalog Description"),
			MenuLabel:           trans.S("Catalog Menu"),
			MenuOrder:           42,
			MenuIcon:            func() string { return "<svg>cat</svg>" },
			MediaFn: func() media.Media {
				m := media.NewMedia()
				m.AddCSS(media.CSS("catalog/custom.css"))
				return m
			},
		},
		Routing: func(rt mux.Multiplexer) {
			rt.Get("app-ping/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				customRouteHit = true
				_, _ = io.WriteString(w, "app-pong")
			}), "app_ping")
		},
	}

	itemOpts := LegacyModelOptions[*TestItem]{
		Name:                "item",
		Model:               &TestItem{},
		RegisterToAdminMenu: true,
		MenuOrder:           5,
		MenuLabel:           trans.S("All Items"),
		Labels: map[string]func(context.Context) string{
			"Category": trans.S("Item Category"),
		},
		ListView: ListViewOptions[*TestItem]{
			ViewOptions: ViewOptions{
				Fields: []string{"Name", "Category", "Order"},
			},
			Format: map[string]func(v any) any{
				"Category": func(v any) any {
					return strings.ToUpper(fmt.Sprint(v))
				},
			},
			BulkActions: []BulkAction[*TestItem]{bulkAct},
			Search: &searches.SearchOptions{
				Fields: []searches.SearchField{
					{Name: "Name", Lookup: expr.LOOKUP_ICONTANS},
				},
			},
		},
		AddView: FormViewOptions[*TestItem]{
			ViewOptions: ViewOptions{Fields: []string{"Name", "Category", "Order", "Active"}},
		},
		EditView: FormViewOptions[*TestItem]{
			ViewOptions: ViewOptions{Fields: []string{"Name", "Category", "Order", "Active"}},
		},
		Routing: func(rt mux.Multiplexer, adminSite *Admin, appDef App, model *ModelDefinition[*TestItem]) {
			rt.Get("model-ping/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, "%s:%s:%s", adminSite.Name(), appDef.GetName(), model.GetName())
			}), "model_ping")
		},
		URLBuilders: []any{v1TestURLBuilder{}},
	}

	env := newTestEnv(t, "staff", "/staff",
		withUser(&TestUser{ID: 1, Username: "boss", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(app, itemOpts),
	)

	// Verify AppDefinition metadata & menu item on non-/admin site ("staff").
	if got := app.GetLabel(context.Background()); got != "Catalog App" {
		t.Fatalf("GetLabel = %q, want Catalog App", got)
	}
	if got := app.GetDescription(context.Background()); got != "Catalog Description" {
		t.Fatalf("GetDescription = %q, want Catalog Description", got)
	}
	reqMenu := httptest.NewRequest(http.MethodGet, "/staff/", nil)
	sub, ok := app.GetMenuItem(reqMenu).(*menu.SubmenuItem)
	if !ok {
		t.Fatalf("expected *menu.SubmenuItem, got %T", app.GetMenuItem(reqMenu))
	}
	if sub.Label != "Catalog Menu" || sub.Ordering != 42 || len(sub.Menu.Items) != 2 {
		t.Fatalf("unexpected submenu: label=%q order=%d items=%d", sub.Label, sub.Ordering, len(sub.Menu.Items))
	}
	if idxLink := sub.Menu.Items[0].(*menu.Item).Link(); idxLink != "/staff/apps/catalog/" {
		t.Fatalf("app index menu link = %q, want /staff/apps/catalog/", idxLink)
	}
	if modelLink := sub.Menu.Items[1].(*menu.Item).Link(); modelLink != "/staff/apps/catalog/item/" {
		t.Fatalf("model menu link = %q, want /staff/apps/catalog/item/", modelLink)
	}

	// Verify app-level and model-level custom routing + URLBuilders.
	if rec := env.Get("/staff/apps/catalog/app-ping/"); rec.Code != http.StatusOK || !customRouteHit {
		t.Fatalf("app custom route failed: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec := env.Get("/staff/apps/catalog/item/model-ping/"); rec.Code != http.StatusOK || rec.Body.String() != "staff:catalog:item" {
		t.Fatalf("model custom route failed: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec := env.Get("/staff/apps/catalog/item/builder-ping/"); rec.Code != http.StatusOK || rec.Body.String() != "builder-pong" {
		t.Fatalf("URLBuilders route failed: code=%d body=%q", rec.Code, rec.Body.String())
	}

	// Verify Add view (GET + POST).
	if rec := env.Get("/staff/apps/catalog/item/add/"); rec.Code != http.StatusOK {
		t.Fatalf("GET add failed: %d %s", rec.Code, rec.Body.String())
	}
	addRec := env.PostForm("/staff/apps/catalog/item/add/", url.Values{
		"Name":     {"Widget"},
		"Category": {"tools"},
		"Order":    {"7"},
		"Active":   {"on"},
	})
	if addRec.Code != http.StatusSeeOther && addRec.Code != http.StatusFound {
		t.Fatalf("POST add expected redirect, got %d: %s", addRec.Code, addRec.Body.String())
	}

	created, err := queries.GetQuerySet(&TestItem{}).Filter("Name", "Widget").First()
	if err != nil || created == nil {
		t.Fatalf("expected created item in DB, err=%v", err)
	}

	// Verify List view renders formatted column and custom label.
	listRec := env.Get("/staff/apps/catalog/item/")
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET list failed: %d %s", listRec.Code, listRec.Body.String())
	}
	if !strings.Contains(listRec.Body.String(), "TOOLS") || !strings.Contains(listRec.Body.String(), "Item Category") {
		t.Fatalf("expected formatted category 'TOOLS' and label 'Item Category' in list body")
	}

	// Verify BulkAction executes via admin BulkActionsMixin.
	bulkRec := env.PostForm("/staff/apps/catalog/item/", url.Values{
		"list_action":      {"mark_active"},
		"list__row_select": {fmt.Sprint(created.Object.ID)},
	})
	if bulkRec.Code != http.StatusSeeOther || !bulkAct.called {
		t.Fatalf("bulk action failed: code=%d called=%v", bulkRec.Code, bulkAct.called)
	}

	// Verify SearchOptions edit link uses /staff/ (no /admin/ leak).
	def := env.Admin.FindDefinition(&TestItem{})
	searchable, ok := def.(SearchableModel)
	if !ok {
		t.Fatalf("expected SearchableModel, got %T", def)
	}
	sOpts := searchable.SearchOptions(reqMenu)
	if sOpts == nil {
		t.Fatal("expected non-nil SearchOptions")
	}
	editLink := sOpts.GetEditLink(reqMenu, created.Object.ID)
	wantEditLink := fmt.Sprintf("/staff/apps/catalog/item/edit/%d/", created.Object.ID)
	if editLink != wantEditLink {
		t.Fatalf("SearchOptions.GetEditLink = %q, want %q", editLink, wantEditLink)
	}

	// Verify Edit view (GET + POST).
	editURL := fmt.Sprintf("/staff/apps/catalog/item/edit/%d/", created.Object.ID)
	if rec := env.Get(editURL); rec.Code != http.StatusOK {
		t.Fatalf("GET edit failed: %d %s", rec.Code, rec.Body.String())
	}
	editRec := env.PostForm(editURL, url.Values{
		"Name":     {"Widget Updated"},
		"Category": {"hardware"},
		"Order":    {"9"},
		"Active":   {"on"},
	})
	if editRec.Code != http.StatusSeeOther && editRec.Code != http.StatusFound {
		t.Fatalf("POST edit expected redirect, got %d: %s", editRec.Code, editRec.Body.String())
	}

	// Verify Delete view (GET + POST).
	deleteURL := fmt.Sprintf("/staff/apps/catalog/item/delete/%d/", created.Object.ID)
	if rec := env.Get(deleteURL); rec.Code != http.StatusOK {
		t.Fatalf("GET delete failed: %d %s", rec.Code, rec.Body.String())
	}
	delRec := env.PostForm(deleteURL, url.Values{})
	if delRec.Code != http.StatusSeeOther {
		t.Fatalf("POST delete expected 303, got %d: %s", delRec.Code, delRec.Body.String())
	}
	cnt, err := queries.GetQuerySet(&TestItem{}).Count()
	if err != nil || cnt != 0 {
		t.Fatalf("expected 0 items after delete, got %d (err=%v)", cnt, err)
	}
}

func TestV1Definitions_DisallowFlagsAndGetHandler(t *testing.T) {
	app := &AppOptions{
		Name:                "catalog",
		RegisterToAdminMenu: true,
		EnableIndexView:     true,
		IndexView: func(adminSite *Admin, appDef App) views.View {
			return v1StaticView{body: fmt.Sprintf("custom-app:%s:%s", adminSite.Name(), appDef.GetName())}
		},
	}

	// Untyped attrs.Definer registration (matching admin.ModelOptions alias) with Disallow* flags.
	readonlyOpts := LegacyModelOptions[attrs.Definer]{
		Name:           "item",
		Model:          &TestItem{},
		DisallowCreate: true,
		DisallowEdit:   true,
		DisallowDelete: true,
		ListView: ListViewOptions[attrs.Definer]{
			GetHandler: func(adminSite *Admin, appDef App, model *ModelDefinition[attrs.Definer], v *AdminListView[attrs.Definer]) views.View {
				return v1StaticView{body: fmt.Sprintf("custom-list:%s:%s:%s", adminSite.Name(), appDef.GetName(), model.GetName())}
			},
		},
	}

	// Note with DisallowList=true must not mount index URL or return a menu item.
	noListOpts := LegacyModelOptions[attrs.Definer]{
		Name:                "note",
		Model:               &TestNote{},
		RegisterToAdminMenu: true,
		DisallowList:        true,
	}

	env := newTestEnv(t, "staff", "/staff",
		withUser(&TestUser{ID: 1, Username: "boss", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
		withAdminApp(app, readonlyOpts, noListOpts),
	)

	// AppOptions.def().ModelsByName populated for attrs.Definer models.
	if _, ok := app.def().ModelsByName["item"]; !ok {
		t.Fatal("expected item in AppDefinition.ModelsByName")
	}

	// Custom App IndexView override works.
	if rec := env.Get("/staff/apps/catalog/"); rec.Code != http.StatusOK || rec.Body.String() != "custom-app:staff:catalog" {
		t.Fatalf("custom app IndexView failed: code=%d body=%q", rec.Code, rec.Body.String())
	}

	// Custom ListView GetHandler override works.
	if rec := env.Get("/staff/apps/catalog/item/"); rec.Code != http.StatusOK || rec.Body.String() != "custom-list:staff:catalog:item" {
		t.Fatalf("custom ListView GetHandler failed: code=%d body=%q", rec.Code, rec.Body.String())
	}

	// DisallowCreate/Edit/Delete prevent URL building and route mounting.
	for _, viewName := range []string{URL_ADD, URL_EDIT, URL_DELETE, URL_BULK_DELETE} {
		if env.Admin.CanModelURL(&TestItem{}, viewName) {
			t.Errorf("expected CanModelURL(%q) == false for readonly item", viewName)
		}
	}
	if !env.Admin.CanModelURL(&TestItem{}, URL_INDEX) {
		t.Error("expected CanModelURL(URL_INDEX) == true for readonly item")
	}
	if rec := env.Get("/staff/apps/catalog/item/add/"); rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 for disallowed add route, got %d", rec.Code)
	}

	// DisallowList prevents URL_INDEX and menu item.
	if env.Admin.CanModelURL(&TestNote{}, URL_INDEX) {
		t.Error("expected CanModelURL(URL_INDEX) == false when DisallowList=true")
	}
	noteDef := env.Admin.FindDefinition(&TestNote{})
	req := httptest.NewRequest(http.MethodGet, "/staff/", nil)
	if item := noteDef.GetMenuItem(req); item != nil {
		t.Errorf("expected nil menu item when DisallowList=true, got %#v", item)
	}
}

func TestV1Definitions_CustomFormAndDeleteGetHandlers(t *testing.T) {
	item := &TestItem{Name: "Alpha", Category: "cat", Order: 1}
	app := &AppOptions{Name: "catalog"}

	opts := LegacyModelOptions[attrs.Definer]{
		Name:  "item",
		Model: &TestItem{},
		AddView: FormViewOptions[attrs.Definer]{
			GetHandler: func(adminSite *Admin, appDef App, model *ModelDefinition[attrs.Definer], inst attrs.Definer) views.View {
				return v1StaticView{body: fmt.Sprintf("custom-add:%s:%s:%T", adminSite.Name(), appDef.GetName(), inst)}
			},
		},
		EditView: FormViewOptions[attrs.Definer]{
			GetHandler: func(adminSite *Admin, appDef App, model *ModelDefinition[attrs.Definer], inst attrs.Definer) views.View {
				return v1StaticView{body: fmt.Sprintf("custom-edit:%s:%s:%s", adminSite.Name(), model.GetName(), inst.(*TestItem).Name)}
			},
		},
		DeleteView: DeleteViewOptions[attrs.Definer]{
			GetHandler: func(adminSite *Admin, appDef App, model *ModelDefinition[attrs.Definer], insts []attrs.Definer) views.View {
				return v1StaticView{body: fmt.Sprintf("custom-delete:%s:%s:%d", adminSite.Name(), model.GetName(), len(insts))}
			},
		},
	}

	env := newTestEnv(t, "staff", "/staff",
		withUser(&TestUser{ID: 1, Username: "boss", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(app, opts),
	)

	if err := queries.SaveObject(item); err != nil {
		t.Fatalf("SaveObject failed: %v", err)
	}

	if rec := env.Get("/staff/apps/catalog/item/add/"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "custom-add:staff:catalog:") {
		t.Fatalf("custom AddView GetHandler failed: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec := env.Get(fmt.Sprintf("/staff/apps/catalog/item/edit/%d/", item.ID)); rec.Code != http.StatusOK || rec.Body.String() != "custom-edit:staff:item:Alpha" {
		t.Fatalf("custom EditView GetHandler failed: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec := env.Get(fmt.Sprintf("/staff/apps/catalog/item/delete/%d/", item.ID)); rec.Code != http.StatusOK || rec.Body.String() != "custom-delete:staff:item:1" {
		t.Fatalf("custom DeleteView GetHandler failed: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec := env.Get(fmt.Sprintf("/staff/apps/catalog/item/delete/?pk_list=%d", item.ID)); rec.Code != http.StatusOK || rec.Body.String() != "custom-delete:staff:item:1" {
		t.Fatalf("custom BulkDeleteView GetHandler failed: code=%d body=%q", rec.Code, rec.Body.String())
	}
}
