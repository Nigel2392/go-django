//go:build test
// +build test

package admin2

import (
	"context"
	stderrors "errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/utils/builder"
	"github.com/Nigel2392/mux/v2"
)

type unregisteredURLModel struct {
	ID int `attrs:"primary"`
}

func (m *unregisteredURLModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*unregisteredURLModel](ctx, m)
}

type nonURLApp struct {
	*Application
}

func (a *nonURLApp) CanBuildURL() bool {
	return false
}

func (a *nonURLApp) Register(opts ModelConfigOrModel) (Model, error) {
	if cfg, ok := opts.(ModelConfig); ok {
		mdl, err := cfg.Bind(a.admin, a)
		if err != nil {
			return nil, err
		}
		return a.Application.Register(mdl)
	}
	return a.Application.Register(opts)
}

func TestFindDefinition(t *testing.T) {
	env := newTestEnv(t, "staff", "/staff",
		withAdminApp(&Application{Name: "testapp", EnableIndexView: true},
			newTestCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "custom_items",
				},
				AdminListView[*TestItem]{},
				nil,
			),
			newTestListModelConfig[*TestNote](
				ModelOptions[*TestNote]{Model: &TestNote{}},
				AdminListView[*TestNote]{},
			),
		),
	)

	itemDef := env.Admin.FindDefinition(&TestItem{})
	if itemDef == nil || itemDef.GetName() != "custom_items" {
		t.Fatalf("FindDefinition(&TestItem{}) = %#v, want custom_items", itemDef)
	}

	if got := env.Admin.FindDefinition("TestItem"); got != itemDef {
		t.Fatalf("FindDefinition(\"TestItem\") = %#v, want %#v", got, itemDef)
	}

	if got := env.Admin.FindDefinition("TestItem", "testapp"); got != itemDef {
		t.Fatalf("FindDefinition(\"TestItem\", \"testapp\") = %#v, want %#v", got, itemDef)
	}

	// Overridden model name string (uses modelsByName fallback)
	if got := env.Admin.FindDefinition("custom_items"); got != itemDef {
		t.Fatalf("FindDefinition(\"custom_items\") = %#v, want %#v", got, itemDef)
	}
	if got := env.Admin.FindDefinition("custom_items", "testapp"); got != itemDef {
		t.Fatalf("FindDefinition(\"custom_items\", \"testapp\") = %#v, want %#v", got, itemDef)
	}

	// GenericContentType
	ct := contenttypes.NewContentType(&TestItem{})
	if got := env.Admin.FindDefinition(ct); got != itemDef {
		t.Fatalf("FindDefinition(GenericContentType) = %#v, want %#v", got, itemDef)
	}
	if got := env.Admin.FindDefinition(ct, "other_app"); got != itemDef {
		// Unknown appName falls through to slowFind and resolves model
		t.Fatalf("FindDefinition(GenericContentType, unknown_app) = %#v, want %#v", got, itemDef)
	}

	// Model directly
	if got := env.Admin.FindDefinition(itemDef); got != itemDef {
		t.Fatalf("FindDefinition(Model) = %#v, want %#v", got, itemDef)
	}

	// Unknowns & nils -> nil without panic
	if got := env.Admin.FindDefinition(nil); got != nil {
		t.Fatalf("FindDefinition(nil) = %#v, want nil", got)
	}
	if got := env.Admin.FindDefinition((*TestItem)(nil)); got != nil {
		t.Fatalf("FindDefinition((*TestItem)(nil)) = %#v, want nil", got)
	}
	if got := env.Admin.FindDefinition((Model)(nil)); got != nil {
		t.Fatalf("FindDefinition((Model)(nil)) = %#v, want nil", got)
	}
	if got := env.Admin.FindDefinition("does_not_exist"); got != nil {
		t.Fatalf("FindDefinition(unknown) = %#v, want nil", got)
	}
	if got := env.Admin.FindDefinition("does_not_exist", "testapp"); got != nil {
		t.Fatalf("FindDefinition(unknown, testapp) = %#v, want nil", got)
	}
	if got := env.Admin.FindDefinition(&unregisteredURLModel{}); got != nil {
		t.Fatalf("FindDefinition(unregistered) = %#v, want nil", got)
	}

	// Invalid type panics clearly
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected FindDefinition(123) to panic")
		}
	}()
	env.Admin.FindDefinition(123)
}

func TestModelURLCanModelURLBuildModelURLAndRouting(t *testing.T) {
	env := newTestEnv(t, "staff", "/staff",
		withTestModels(&TestItem{}, &TestNote{}, &TestIncompleteModel{}),
		withAdminApp(&Application{Name: "testapp", EnableIndexView: true},
			// 1. Full CRUD model with overridden name
			newTestCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "custom_items",
				},
				AdminListView[*TestItem]{},
				nil,
			),
			// 2. Listable-only model
			newTestListModelConfig[*TestNote](
				ModelOptions[*TestNote]{Model: &TestNote{}},
				AdminListView[*TestNote]{},
			),
			// 3. Base OptionsModel (implements no view interfaces)
			ModelOptions[*TestIncompleteModel]{Model: &TestIncompleteModel{}},
		),
		withUser(&TestUser{Username: "admin", LoggedIn: true, IsAdministrator: true}),
	)

	allViews := []string{URL_INDEX, URL_ADD, URL_EDIT, URL_DELETE, URL_BULK_DELETE}

	// Full CRUD model checks
	wantCRUD := map[string]struct {
		args []any
		url  string
	}{
		URL_INDEX:       {url: "/staff/apps/testapp/custom_items/"},
		URL_ADD:         {url: "/staff/apps/testapp/custom_items/add/"},
		URL_EDIT:        {args: []any{42}, url: "/staff/apps/testapp/custom_items/edit/42/"},
		URL_DELETE:      {args: []any{42}, url: "/staff/apps/testapp/custom_items/delete/42/"},
		URL_BULK_DELETE: {url: "/staff/apps/testapp/custom_items/delete/"},
	}

	for _, viewName := range allViews {
		if !env.Admin.CanModelURL(&TestItem{}, viewName) {
			t.Fatalf("expected CanModelURL(TestItem, %q) == true", viewName)
		}
		spec := wantCRUD[viewName]
		gotURL, impl, err := env.Admin.ModelURL(&TestItem{}, viewName, spec.args...)
		if !impl || err != nil {
			t.Fatalf("ModelURL(TestItem, %q) = (%q, %v, %v), want impl=true err=nil", viewName, gotURL, impl, err)
		}
		if gotURL != spec.url {
			t.Fatalf("ModelURL(TestItem, %q) = %q, want %q", viewName, gotURL, spec.url)
		}
		if strings.Contains(gotURL, "/admin/") {
			t.Fatalf("URL %q leaked /admin/", gotURL)
		}

		// Verify BuildModelURL writes expected route name
		sb := &builder.BaseBuilder{}
		env.Admin.BuildModelURL(sb, &TestItem{}, viewName, spec.args...)
		if sb.GetError() != nil {
			t.Fatalf("BuildModelURL(TestItem, %q) unexpected error: %v", viewName, sb.GetError())
		}
	}

	if env.Admin.CanModelURL(&TestItem{}, "nonexistent_view") {
		t.Fatal("expected CanModelURL(TestItem, nonexistent_view) == false")
	}
	if u, impl, err := env.Admin.ModelURL(&TestItem{}, "nonexistent_view"); impl || err != nil || u != "" {
		t.Fatalf("ModelURL(TestItem, nonexistent_view) = (%q, %v, %v), want (\"\", false, nil)", u, impl, err)
	}

	// List-only model: only URL_INDEX is implemented
	for _, viewName := range allViews {
		wantImpl := viewName == URL_INDEX
		if got := env.Admin.CanModelURL(&TestNote{}, viewName); got != wantImpl {
			t.Fatalf("CanModelURL(TestNote, %q) = %v, want %v", viewName, got, wantImpl)
		}
		gotURL, impl, err := env.Admin.ModelURL(&TestNote{}, viewName, 1)
		if impl != wantImpl || err != nil {
			t.Fatalf("ModelURL(TestNote, %q) = (%q, %v, %v), want impl=%v err=nil", viewName, gotURL, impl, err, wantImpl)
		}
		if wantImpl && gotURL != "/staff/apps/testapp/test_note/" {
			t.Fatalf("ModelURL(TestNote, index) = %q, want /staff/apps/testapp/test_note/", gotURL)
		}
	}

	// Base OptionsModel (zero views implemented): all false, zero panics
	for _, viewName := range allViews {
		if env.Admin.CanModelURL(&TestIncompleteModel{}, viewName) {
			t.Fatalf("expected CanModelURL(TestIncompleteModel, %q) == false", viewName)
		}
		if u, impl, err := env.Admin.ModelURL(&TestIncompleteModel{}, viewName, 1); impl || err != nil || u != "" {
			t.Fatalf("ModelURL(TestIncompleteModel, %q) = (%q, %v, %v), want (\"\", false, nil)", viewName, u, impl, err)
		}
	}

	// Unknown / nil models: zero panics
	for _, unknown := range []any{nil, "unknown_model", &unregisteredURLModel{}} {
		for _, viewName := range allViews {
			if env.Admin.CanModelURL(unknown, viewName) {
				t.Fatalf("expected CanModelURL(%v, %q) == false", unknown, viewName)
			}
			u, impl, err := env.Admin.ModelURL(unknown, viewName, 1)
			if impl || err != nil || u != "" {
				t.Fatalf("ModelURL(%v, %q) = (%q, %v, %v), want (\"\", false, nil)", unknown, viewName, u, impl, err)
			}
			sb := &builder.BaseBuilder{}
			env.Admin.BuildModelURL(sb, unknown, viewName, 1)
			if !stderrors.Is(sb.GetError(), errors.NotImplemented) {
				t.Fatalf("expected NotImplemented in BuildModelURL(%v, %q), got %v", unknown, viewName, sb.GetError())
			}
		}
	}

	// Verify actual mounted routes for CRUD stub views
	for _, tc := range []struct {
		method string
		path   string
		want   string
	}{
		{http.MethodGet, "/staff/apps/testapp/custom_items/add/", "stub:create"},
		{http.MethodPost, "/staff/apps/testapp/custom_items/add/", "stub:create"},
		{http.MethodGet, "/staff/apps/testapp/custom_items/edit/42/", "stub:edit"},
		{http.MethodPost, "/staff/apps/testapp/custom_items/edit/42/", "stub:edit"},
		{http.MethodGet, "/staff/apps/testapp/custom_items/delete/42/", "stub:delete"},
		{http.MethodPost, "/staff/apps/testapp/custom_items/delete/42/", "stub:delete"},
		{http.MethodGet, "/staff/apps/testapp/custom_items/delete/", "stub:bulk_delete"},
		{http.MethodPost, "/staff/apps/testapp/custom_items/delete/", "stub:bulk_delete"},
	} {
		rec := env.Do( newRequest(tc.method, tc.path) )
		if rec.Code != http.StatusOK || rec.Body.String() != tc.want {
			t.Fatalf("%s %s = (%d, %q), want (200, %q)", tc.method, tc.path, rec.Code, rec.Body.String(), tc.want)
		}
	}
}

func TestCanModelURLFalseWhenAppCannotBuildURL(t *testing.T) {
	env := newTestEnv(t, "staff", "/staff",
		withAdminApp(&nonURLApp{Application: &Application{Name: "testapp"}},
			newTestCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}},
				AdminListView[*TestItem]{},
				nil,
			),
		),
	)

	if env.Admin.CanModelURL(&TestItem{}, URL_INDEX) {
		t.Fatal("expected CanModelURL == false when app.CanBuildURL() == false")
	}
	u, impl, err := env.Admin.ModelURL(&TestItem{}, URL_INDEX)
	if impl || err != nil || u != "" {
		t.Fatalf("ModelURL when !app.CanBuildURL = (%q, %v, %v), want (\"\", false, nil)", u, impl, err)
	}
}

func TestReverseAndReverseErr(t *testing.T) {
	env := newTestEnv(t, "staff", "/staff",
		withAdminApp(&Application{Name: "testapp", EnableIndexView: true},
			newTestCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "items"},
				AdminListView[*TestItem]{},
				nil,
			),
		),
	)

	cases := []struct {
		sub  string
		args []any
		want string
	}{
		{"", nil, "/staff/"},
		{"home", nil, "/staff/"},
		{"login", nil, "/staff/login/"},
		{"logout", nil, "/staff/logout/"},
		{"relogin", nil, "/staff/relogin/"},
		{"search", nil, "/staff/search/"},
		{"testapp", nil, "/staff/apps/testapp/"},
		{"testapp:items", nil, "/staff/apps/testapp/items/"},
		{"testapp:items:add", nil, "/staff/apps/testapp/items/add/"},
		{"testapp:items:edit", []any{99}, "/staff/apps/testapp/items/edit/99/"},
		{"testapp:items:delete", []any{99}, "/staff/apps/testapp/items/delete/99/"},
		{"testapp:items:bulk_delete", nil, "/staff/apps/testapp/items/delete/"},
	}

	for _, tc := range cases {
		got, err := env.Admin.ReverseErr(tc.sub, tc.args...)
		if err != nil {
			t.Fatalf("ReverseErr(%q, %v) failed: %v", tc.sub, tc.args, err)
		}
		if got != tc.want {
			t.Fatalf("ReverseErr(%q, %v) = %q, want %q", tc.sub, tc.args, got, tc.want)
		}
		if gotDirect := env.Admin.Reverse(tc.sub, tc.args...); gotDirect != tc.want {
			t.Fatalf("Reverse(%q, %v) = %q, want %q", tc.sub, tc.args, gotDirect, tc.want)
		}
	}

	if _, err := env.Admin.ReverseErr("does:not:exist"); !stderrors.Is(err, mux.ErrRouteNotFound) {
		t.Fatalf("ReverseErr(missing) = %v, want ErrRouteNotFound", err)
	}

	var nilAdmin *Admin
	if _, err := nilAdmin.ReverseErr("home"); !stderrors.Is(err, mux.ErrRouteNotFound) {
		t.Fatalf("nilAdmin.ReverseErr(home) = %v, want ErrRouteNotFound", err)
	}

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected Reverse(missing) to panic")
		}
	}()
	env.Admin.Reverse("does:not:exist")
}

func newRequest(method, target string) *http.Request {
	req, _ := http.NewRequest(method, target, nil)
	return req
}
