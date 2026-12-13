//go:build test
// +build test

package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/chooser"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/expr"
	qmodels "github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/a-h/templ"
)

// ─────────────────────────────────────────────────────────────────────────────
// File-local test helpers & models (prefixed with permChooser / PermChooserPanel)
// ─────────────────────────────────────────────────────────────────────────────

func permChooserEnsureTemplates(t *testing.T) {
	t.Helper()
	tplDir := filepath.Join("..", "chooser", "assets", "templates")
	if _, err := os.Stat(tplDir); err != nil {
		t.Fatalf("chooser templates directory %q not found: %v", tplDir, err)
	}
	tpl.Add(tpl.Config{
		AppName: "chooser",
		FS:      os.DirFS(tplDir),
	})
}

func permChooserDecodeJSON(t *testing.T, rec *httptest.ResponseRecorder) chooser.ChooserResponse {
	t.Helper()
	var resp chooser.ChooserResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode chooser JSON (status=%d): %v\nbody:\n%s", rec.Code, err, rec.Body.String())
	}
	return resp
}

func permChooserNewItemChooser(withCreate bool) *chooser.ChooserDefinition[*TestItem] {
	def := &chooser.ChooserDefinition[*TestItem]{
		Model: &TestItem{},
		Title: trans.S("Choose Item"),
		ListPage: &chooser.ChooserListPage[*TestItem]{
			Fields: []string{"ID", "Name", "Category"},
			SearchFields: []searches.SearchField{
				{Name: "Name", Lookup: expr.LOOKUP_ICONTANS},
				{Name: "Category", Lookup: expr.LOOKUP_ICONTANS},
			},
		},
	}
	if withCreate {
		def.CreatePage = &chooser.ChooserFormPage[*TestItem]{
			AllowedMethods: []string{http.MethodGet, http.MethodPost},
			CreateView:     ChooserFormCreateView[*TestItem],
		}
	}
	return def
}

func permChooserIsDeniedStatus(code int) bool {
	return code == http.StatusForbidden ||
		code == http.StatusUnauthorized ||
		code == http.StatusFound ||
		code == http.StatusSeeOther ||
		code == http.StatusNotFound
}

func permChooserIsModelType[T any](obj any) bool {
	if obj == nil {
		return false
	}
	return reflect.TypeOf(obj) == reflect.TypeFor[T]()
}

func permChooserInlineMgmt(prefix string, total, initial, minNum, maxNum int) url.Values {
	return url.Values{
		prefix + "-management-TOTAL_FORMS":   {strconv.Itoa(total)},
		prefix + "-management-INITIAL_FORMS": {strconv.Itoa(initial)},
		prefix + "-management-MIN_NUM_FORMS": {strconv.Itoa(minNum)},
		prefix + "-management-MAX_NUM_FORMS": {strconv.Itoa(maxNum)},
	}
}

// permChooserParent is a parent model with readonly, JSON, excluded, and OneToMany inline child fields.
type permChooserParent struct {
	qmodels.Model `table:"perm_chooser_parents"`
	ID            int64
	Title         string
	SecretNote    string
	AuditJSON     string
	ReadOnlyTag   string
}

func (p *permChooserParent) String() string { return p.Title }

func (p *permChooserParent) FieldDefs(c context.Context) attrs.Definitions {
	return p.Model.Define(c, p,
		attrs.Unbound("ID", &attrs.Config{Primary: true, ReadOnly: true, Column: "id"}),
		attrs.Unbound("Title", &attrs.Config{Label: trans.S("Title")}),
		attrs.Unbound("SecretNote", &attrs.Config{Blank: true, Label: trans.S("Secret Note")}),
		attrs.Unbound("AuditJSON", &attrs.Config{Blank: true, Label: trans.S("Audit JSON")}),
		attrs.Unbound("ReadOnlyTag", &attrs.Config{Blank: true, ReadOnly: true, Label: trans.S("ReadOnly Tag")}),
	)
}

func (p *permChooserParent) Save() (err error) {
	if p.ID == 0 {
		_, err = queries.GetQuerySet(p).ExplicitSave().Create(p)
	} else {
		_, err = queries.GetQuerySet(p).ExplicitSave().Update(p)
	}
	return err
}

func (p *permChooserParent) Delete() error {
	_, err := queries.GetQuerySet(p).Filter("ID", p.ID).ExplicitSave().Delete()
	return err
}

// permChooserChild is a child model linked via FK to permChooserParent (reverse alias "Children").
type permChooserChild struct {
	qmodels.Model `table:"perm_chooser_children"`
	ID            int64
	Parent        *permChooserParent
	Label         string
	InternalCost  int
}

func (c *permChooserChild) String() string { return c.Label }

func (c *permChooserChild) FieldDefs(ctx context.Context) attrs.Definitions {
	return c.Model.Define(ctx, c,
		attrs.Unbound("ID", &attrs.Config{Primary: true, ReadOnly: true, Column: "id"}),
		attrs.Unbound("Parent", &attrs.Config{
			RelForeignKey: attrs.Relate(&permChooserParent{}, "", nil),
			Blank:         true,
			Null:          true,
			Attributes: map[string]any{
				attrs.AttrReverseAliasKey: "Children",
			},
			FormField: func(opts ...func(fields.Field)) fields.Field {
				return fields.CharField(append([]func(fields.Field){fields.Hide(true)}, opts...)...)
			},
		}),
		attrs.Unbound("Label", &attrs.Config{Label: trans.S("Label")}),
		attrs.Unbound("InternalCost", &attrs.Config{Blank: true, Label: trans.S("Internal Cost")}),
	)
}

func (c *permChooserChild) Save() (err error) {
	if c.ID == 0 {
		_, err = queries.GetQuerySet(c).ExplicitSave().Create(c)
	} else {
		_, err = queries.GetQuerySet(c).ExplicitSave().Update(c)
	}
	return err
}

func (c *permChooserChild) Delete() error {
	_, err := queries.GetQuerySet(c).Filter("ID", c.ID).ExplicitSave().Delete()
	return err
}

// permChooserCustomBoundListView wraps BoundChooserListPage to enforce a custom permission.
type permChooserCustomBoundListView struct {
	*chooser.BoundChooserListPage[*TestItem]
	requiredPerm string
}

func (v *permChooserCustomBoundListView) Setup(w http.ResponseWriter, req *http.Request) (http.ResponseWriter, *http.Request) {
	if !permissions.HasObjectPermission(req, v.Model, v.requiredPerm) {
		except.Fail(http.StatusForbidden, "custom chooser permission denied")
		return nil, nil
	}
	return v.BoundChooserListPage.Setup(w, req)
}

// permChooserEmbedTracker tracks embedder hook invocations for view_embedders.go tests.
type permChooserEmbedTracker struct {
	bulkActionsCalls   int
	mutationURLCalls   int
	headerActionsCalls int
	mixinsCalls        int
	initialDataCalls   int
	bulkActionExecs    int
}

var permChooserCurrentEmbedTracker *permChooserEmbedTracker

// PermChooserPanelEmbedMixin must be exported (uppercase initial) because view_embedders.go
// skips unexported embedded type names.
type PermChooserPanelEmbedMixin struct{}

func (PermChooserPanelEmbedMixin) AdminPermChooserPanelEmbedMixinBulkActions(
	r *http.Request, a *Admin, m Model, obj *PermChooserPanelEmbedModel, actions *[]BulkAction[*PermChooserPanelEmbedModel],
) {
	if permChooserCurrentEmbedTracker != nil {
		permChooserCurrentEmbedTracker.bulkActionsCalls++
	}
	*actions = append(*actions, &permChooserEmbedBulkAction{})
}

func (PermChooserPanelEmbedMixin) DjangoRequestParameters_For_PermChooserPanelEmbedMixin(
	r *http.Request, obj attrs.Definer, params httputils.RequestParameters,
) {
	if permChooserCurrentEmbedTracker != nil {
		permChooserCurrentEmbedTracker.mutationURLCalls++
	}
	params.Set("embed_mutated", "1")
}

func (PermChooserPanelEmbedMixin) AdminPermChooserPanelEmbedMixinHeaderActions(
	r *http.Request, a *Admin, m Model, obj *PermChooserPanelEmbedModel, buttons *[]templ.Component,
) {
	if permChooserCurrentEmbedTracker != nil {
		permChooserCurrentEmbedTracker.headerActionsCalls++
	}
	*buttons = append(*buttons, components.Link(components.ButtonConfig{
		Text: trans.S("EmbedHeaderAction"),
		Type: components.ClassTypeSecondary,
	}, func() string { return "#embed-header" }))
}

func (PermChooserPanelEmbedMixin) AdminPermChooserPanelEmbedMixinMixins(
	r *http.Request, a *Admin, m Model, obj *PermChooserPanelEmbedModel, mixins *[]views.View,
) {
	if permChooserCurrentEmbedTracker != nil {
		permChooserCurrentEmbedTracker.mixinsCalls++
	}
}

func (PermChooserPanelEmbedMixin) AdminAddPermChooserPanelEmbedMixinInitialData(
	r *http.Request, obj attrs.Definer, initial map[string]any,
) {
	if permChooserCurrentEmbedTracker != nil {
		permChooserCurrentEmbedTracker.initialDataCalls++
	}
	initial["Name"] = "embed-initial-name"
}

type PermChooserPanelEmbedModel struct {
	PermChooserPanelEmbedMixin
	ID   int    `attrs:"primary;readonly"`
	Name string `attrs:"label=Name"`
}

func (m *PermChooserPanelEmbedModel) String() string { return m.Name }

func (m *PermChooserPanelEmbedModel) FieldDefs(c context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*PermChooserPanelEmbedModel](c, m)
}

func (m *PermChooserPanelEmbedModel) Save() (err error) {
	if m.ID == 0 {
		_, err = queries.GetQuerySet(m).ExplicitSave().Create(m)
	} else {
		_, err = queries.GetQuerySet(m).ExplicitSave().Update(m)
	}
	return err
}

func (m *PermChooserPanelEmbedModel) Delete() error {
	_, err := queries.GetQuerySet(m).Filter("ID", m.ID).ExplicitSave().Delete()
	return err
}

type permChooserEmbedBulkAction struct{}

func (a *permChooserEmbedBulkAction) Order() int   { return 10 }
func (a *permChooserEmbedBulkAction) Name() string { return "embed_bulk_op" }
func (a *permChooserEmbedBulkAction) Button() templ.Component {
	return BulkActionButton(trans.S("Embed Bulk Op"), components.ClassTypeSecondary, a.Name(), true)
}
func (a *permChooserEmbedBulkAction) HasPermission(r *http.Request, model Model) bool {
	return permissions.HasPermission(r, "custom:embed_bulk")
}
func (a *permChooserEmbedBulkAction) Execute(w http.ResponseWriter, r *http.Request, model Model, qs *queries.QuerySet[*PermChooserPanelEmbedModel]) (int, error) {
	if permChooserCurrentEmbedTracker != nil {
		permChooserCurrentEmbedTracker.bulkActionExecs++
	}
	return 1, nil
}

// ─────────────────────────────────────────────────────────────────────────────
// 1. Chooser List & Search Endpoint Permissions
// ─────────────────────────────────────────────────────────────────────────────

func TestPermChooserPanel_ChooserListAccessMatrix(t *testing.T) {
	const adminName = "admin"
	const baseURL = "/admin"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false

	itemChooser := permChooserNewItemChooser(true)

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{LoggedIn: false, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					URLBuilders:  []any{itemChooser},
				},
				AdminCreateView[*TestItem]{},
				AdminEditView[*TestItem]{},
			),
			newTestFormCRUDConfig[*TestNote](
				ModelOptions[*TestNote]{
					Model:        &TestNote{},
					NameOverride: "note",
				},
				AdminCreateView[*TestNote]{},
				AdminEditView[*TestNote]{},
			),
		),
	)
	permChooserEnsureTemplates(t)

	seedObjects(t,
		&TestItem{Name: "Alpha Secret", Category: "classified", Order: 1, Active: true},
		&TestItem{Name: "Beta Public", Category: "open", Order: 2, Active: true},
	)

	listURL := baseURL + "/apps/catalog/item/chooser/list/"
	searchURL := listURL + "?search=Alpha"

	t.Run("UnauthenticatedDenied", func(t *testing.T) {
		env.SetUser(&TestUser{LoggedIn: false, IsAdministrator: false})
		for _, target := range []string{listURL, searchURL} {
			rec := env.Get(target)
			if rec.Code != http.StatusFound {
				t.Errorf("GET %s as anonymous: got status %d, want 302 redirect to login", target, rec.Code)
			}
			if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, baseURL+"/login/") {
				t.Errorf("GET %s as anonymous: expected login redirect, got %q", target, loc)
			}
			if strings.Contains(rec.Body.String(), "Alpha Secret") {
				t.Errorf("GET %s as anonymous leaked record data in response body", target)
			}
		}
	})

	t.Run("AuthenticatedNonAdminWithoutAccessAdminDenied", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 10, Username: "regular", LoggedIn: true, IsAdministrator: false})
		perms.Allowed = map[string]bool{}
		perms.CheckFunc = nil

		for _, target := range []string{listURL, searchURL} {
			rec := env.Get(target)
			if rec.Code != http.StatusSeeOther && rec.Code != http.StatusForbidden {
				t.Errorf("GET %s as non-admin: got status %d, want 303/403", target, rec.Code)
			}
			if strings.Contains(rec.Body.String(), "Alpha Secret") {
				t.Errorf("GET %s as non-admin leaked record data", target)
			}
		}
	})

	t.Run("AdminWithoutViewPermDenied", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 11, Username: "staff_no_view", LoggedIn: true, IsAdministrator: false})
		perms.Allowed = map[string]bool{
			"admin:access_admin": true,
		}
		perms.CheckFunc = nil

		for _, target := range []string{listURL, searchURL} {
			rec := env.Get(target)
			if rec.Code != http.StatusForbidden {
				t.Errorf("GET %s without admin:view_list: got status %d, want 403", target, rec.Code)
			}
			if strings.Contains(rec.Body.String(), "Alpha Secret") {
				t.Errorf("GET %s without admin:view_list leaked record data", target)
			}
		}
	})

	t.Run("AdminWithViewPermOnWrongModelOnlyDenied", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 12, Username: "note_viewer", LoggedIn: true, IsAdministrator: false})
		perms.CheckFunc = func(r *http.Request, obj any, ps ...string) bool {
			for _, p := range ps {
				if p == "admin:access_admin" {
					return true
				}
				if p == "admin:view_list" && permChooserIsModelType[*TestNote](obj) {
					return true
				}
			}
			return false
		}

		rec := env.Get(listURL)
		if rec.Code != http.StatusForbidden {
			t.Errorf("GET %s with view_list only on TestNote: got status %d, want 403", listURL, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "Alpha Secret") {
			t.Errorf("GET %s leaked TestItem records when only TestNote view_list granted", listURL)
		}
	})

	t.Run("AdminWithViewPermOnTargetModelAllowedAndSearchFiltered", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 13, Username: "item_viewer", LoggedIn: true, IsAdministrator: false})
		perms.CheckFunc = func(r *http.Request, obj any, ps ...string) bool {
			for _, p := range ps {
				if p == "admin:access_admin" {
					return true
				}
				if p == "admin:view_list" && permChooserIsModelType[*TestItem](obj) {
					return true
				}
			}
			return false
		}

		rec := env.Get(listURL)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s with admin:view_list: got status %d, want 200: %s", listURL, rec.Code, rec.Body.String())
		}
		payload := permChooserDecodeJSON(t, rec)
		if !strings.Contains(payload.HTML, "Alpha Secret") || !strings.Contains(payload.HTML, "Beta Public") {
			t.Errorf("expected both seeded items in chooser list HTML, got:\n%s", payload.HTML)
		}

		recSearch := env.Get(searchURL)
		if recSearch.Code != http.StatusOK {
			t.Fatalf("GET %s with admin:view_list: got status %d, want 200", searchURL, recSearch.Code)
		}
		searchPayload := permChooserDecodeJSON(t, recSearch)
		if !strings.Contains(searchPayload.HTML, "Alpha Secret") {
			t.Errorf("expected matching item 'Alpha Secret' in chooser search HTML:\n%s", searchPayload.HTML)
		}
		if strings.Contains(searchPayload.HTML, "Beta Public") {
			t.Errorf("did not expect non-matching item 'Beta Public' in chooser search HTML")
		}
	})

	t.Run("SuperuserAllowed", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 1, Username: "super", LoggedIn: true, IsAdministrator: true})
		perms.CheckFunc = nil
		perms.AllowAdmin = true

		rec := env.Get(listURL)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s as superuser: got %d, want 200", listURL, rec.Code)
		}
	})
}

// ─────────────────────────────────────────────────────────────────────────────
// 2. Chooser Create GET & POST Permissions
// ─────────────────────────────────────────────────────────────────────────────

func TestPermChooserPanel_ChooserCreateGetAndPostPermissions(t *testing.T) {
	const adminName = "admin"
	const baseURL = "/admin"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false

	itemChooser := permChooserNewItemChooser(true)

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{LoggedIn: false, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					URLBuilders:  []any{itemChooser},
				},
				AdminCreateView[*TestItem]{},
				AdminEditView[*TestItem]{},
			),
			newTestFormCRUDConfig[*TestNote](
				ModelOptions[*TestNote]{
					Model:        &TestNote{},
					NameOverride: "note",
				},
				AdminCreateView[*TestNote]{},
				AdminEditView[*TestNote]{},
			),
		),
	)
	permChooserEnsureTemplates(t)

	createURL := baseURL + "/apps/catalog/item/chooser/create/"
	validForm := url.Values{
		"chooser_form-Name":     {"CreatedViaChooser"},
		"chooser_form-Category": {"tools"},
		"chooser_form-Order":    {"5"},
		"chooser_form-Active":   {"on"},
	}

	t.Run("UnauthenticatedGetAndPostDenied", func(t *testing.T) {
		env.SetUser(&TestUser{LoggedIn: false, IsAdministrator: false})
		if rec := env.Get(createURL); rec.Code != http.StatusFound {
			t.Errorf("GET %s anonymous: got %d, want 302", createURL, rec.Code)
		}
		if rec := env.PostForm(createURL, validForm); rec.Code != http.StatusFound {
			t.Errorf("POST %s anonymous: got %d, want 302", createURL, rec.Code)
		}
		if cnt, _ := queries.GetQuerySet(&TestItem{}).Count(); cnt != 0 {
			t.Fatalf("expected 0 items in DB after anonymous POST, got %d", cnt)
		}
	})

	t.Run("NonAdminWithoutAccessAdminDenied", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 20, Username: "nonadmin", LoggedIn: true, IsAdministrator: false})
		perms.Allowed = map[string]bool{}
		perms.CheckFunc = nil

		if rec := env.Get(createURL); !permChooserIsDeniedStatus(rec.Code) {
			t.Errorf("GET %s non-admin: got %d, want denied", createURL, rec.Code)
		}
		if rec := env.PostForm(createURL, validForm); !permChooserIsDeniedStatus(rec.Code) {
			t.Errorf("POST %s non-admin: got %d, want denied", createURL, rec.Code)
		}
		if cnt, _ := queries.GetQuerySet(&TestItem{}).Count(); cnt != 0 {
			t.Fatalf("expected 0 items in DB after non-admin POST, got %d", cnt)
		}
	})

	t.Run("ViewOnlyAdminCannotGetOrPostChooserCreate", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 21, Username: "viewer", LoggedIn: true, IsAdministrator: false})
		perms.CheckFunc = nil
		perms.Allowed = map[string]bool{
			"admin:access_admin": true,
			"admin:view_list":    true,
		}

		if rec := env.Get(createURL); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s with view_list only (no add): got %d, want 403", createURL, rec.Code)
		}
		if rec := env.PostForm(createURL, validForm); rec.Code != http.StatusForbidden {
			t.Errorf("POST %s with view_list only (no add): got %d, want 403", createURL, rec.Code)
		}
		if cnt, _ := queries.GetQuerySet(&TestItem{}).Count(); cnt != 0 {
			t.Fatalf("expected 0 items in DB after view-only POST, got %d", cnt)
		}
	})

	t.Run("AddPermOnWrongModelCannotCreateTarget", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 22, Username: "note_adder", LoggedIn: true, IsAdministrator: false})
		perms.CheckFunc = func(r *http.Request, obj any, ps ...string) bool {
			for _, p := range ps {
				if p == "admin:access_admin" || p == "admin:view_list" {
					return true
				}
				if p == "admin:add" && permChooserIsModelType[*TestNote](obj) {
					return true
				}
			}
			return false
		}

		if rec := env.Get(createURL); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s with add only on TestNote: got %d, want 403", createURL, rec.Code)
		}
		if rec := env.PostForm(createURL, validForm); rec.Code != http.StatusForbidden {
			t.Errorf("POST %s with add only on TestNote: got %d, want 403", createURL, rec.Code)
		}
		if cnt, _ := queries.GetQuerySet(&TestItem{}).Count(); cnt != 0 {
			t.Fatalf("expected 0 items in DB when add granted only on TestNote, got %d", cnt)
		}
	})

	t.Run("AdminWithAddPermCanGetAndPostChooserCreate", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 23, Username: "item_adder", LoggedIn: true, IsAdministrator: false})
		perms.CheckFunc = func(r *http.Request, obj any, ps ...string) bool {
			for _, p := range ps {
				if p == "admin:access_admin" {
					return true
				}
				if p == "admin:add" && permChooserIsModelType[*TestItem](obj) {
					return true
				}
			}
			return false
		}

		recGet := env.Get(createURL)
		if recGet.Code != http.StatusOK {
			t.Fatalf("GET %s with admin:add: got %d, want 200: %s", createURL, recGet.Code, recGet.Body.String())
		}
		getPayload := permChooserDecodeJSON(t, recGet)
		if !strings.Contains(getPayload.HTML, `name="chooser_form-Name"`) {
			t.Errorf("expected Name input in chooser create HTML:\n%s", getPayload.HTML)
		}

		recPost := env.PostForm(createURL, validForm)
		if recPost.Code != http.StatusOK {
			t.Fatalf("POST %s with admin:add: got %d, want 200: %s", createURL, recPost.Code, recPost.Body.String())
		}
		postPayload := permChooserDecodeJSON(t, recPost)
		if postPayload.PK == nil || postPayload.Preview != "CreatedViaChooser" {
			t.Errorf("unexpected chooser create JSON response: %+v", postPayload)
		}
		if cnt, _ := queries.GetQuerySet(&TestItem{}).Count(); cnt != 1 {
			t.Fatalf("expected 1 item persisted after authorized chooser POST, got %d", cnt)
		}
	})
}

// ─────────────────────────────────────────────────────────────────────────────
// 3. Chooser UI Hides Create Action Without Add Permission
// ─────────────────────────────────────────────────────────────────────────────

func TestPermChooserPanel_ChooserCreateButtonHiddenWithoutAddPerm(t *testing.T) {
	const adminName = "admin"
	const baseURL = "/admin"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.Grant("admin:access_admin", "admin:view_list")
	// Explicitly NO admin:add permission.

	itemChooser := permChooserNewItemChooser(true)

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 30, Username: "readonly_viewer", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					URLBuilders:  []any{itemChooser},
				},
				AdminCreateView[*TestItem]{},
				AdminEditView[*TestItem]{},
			),
		),
	)
	permChooserEnsureTemplates(t)

	rec := env.Get(baseURL + "/apps/catalog/item/chooser/list/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET chooser/list/ = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	payload := permChooserDecodeJSON(t, rec)
	if strings.Contains(payload.HTML, "chooser/create/") || strings.Contains(payload.HTML, "godjango-chooser-list-create") {
		t.Errorf("chooser list modal rendered Create button/URL for user WITHOUT admin:add permission:\n%s", payload.HTML)
	}
}

// ─────────────────────────────────────────────────────────────────────────────
// 4. Chooser DisallowCreate & Non-Creatable Model Enforcement
// ─────────────────────────────────────────────────────────────────────────────

func TestPermChooserPanel_ChooserDisallowCreateAndNonCreatableModel(t *testing.T) {
	t.Run("NilCreatePageReturns403", func(t *testing.T) {
		itemChooser := permChooserNewItemChooser(false) // CreatePage == nil
		env := newTestEnv(t, "admin", "/admin",
			withUser(&TestUser{ID: 1, Username: "super", LoggedIn: true, IsAdministrator: true}),
			withPermissions(newMockPermissionTester(true)),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				newTestFormCRUDConfig[*TestItem](
					ModelOptions[*TestItem]{
						Model:        &TestItem{},
						NameOverride: "item",
						URLBuilders:  []any{itemChooser},
					},
					AdminCreateView[*TestItem]{},
					AdminEditView[*TestItem]{},
				),
			),
		)
		permChooserEnsureTemplates(t)

		createURL := "/admin/apps/catalog/item/chooser/create/"
		if rec := env.Get(createURL); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s with CreatePage=nil: got %d, want 403", createURL, rec.Code)
		}
		if rec := env.PostForm(createURL, url.Values{"Name": {"Blocked"}, "Order": {"1"}}); rec.Code != http.StatusForbidden {
			t.Errorf("POST %s with CreatePage=nil: got %d, want 403", createURL, rec.Code)
		}
		if cnt, _ := queries.GetQuerySet(&TestItem{}).Count(); cnt != 0 {
			t.Fatalf("expected 0 rows created when CreatePage=nil, got %d", cnt)
		}
	})

	t.Run("LegacyModelDisallowCreateRespectedByChooserCreate", func(t *testing.T) {
		itemChooser := permChooserNewItemChooser(true)
		app := &AppDefinition{
			Name:    "catalog",
			Options: AppOptions{Name: "catalog", AppLabel: trans.S("Catalog")},
		}
		env := newTestEnv(t, "admin", "/admin",
			withUser(&TestUser{ID: 1, Username: "super", LoggedIn: true, IsAdministrator: true}),
			withPermissions(newMockPermissionTester(true)),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(app,
				LegacyModelOptions[*TestItem]{
					Name:           "item",
					Model:          &TestItem{},
					DisallowCreate: true,
					URLBuilders:    []any{itemChooser},
				},
			),
		)
		permChooserEnsureTemplates(t)

		// Standard /add/ must not exist because DisallowCreate is true.
		if recAdd := env.Get("/admin/apps/catalog/item/add/"); recAdd.Code == http.StatusOK {
			t.Fatalf("expected /add/ to be unavailable when DisallowCreate=true, got 200")
		}

		// Chooser create MUST ALSO respect DisallowCreate=true and refuse GET & POST!
		createURL := "/admin/apps/catalog/item/chooser/create/"
		if rec := env.Get(createURL); !permChooserIsDeniedStatus(rec.Code) {
			t.Errorf("GET %s bypassed LegacyModelOptions.DisallowCreate=true: got %d, want 403/404", createURL, rec.Code)
		}
		recPost := env.PostForm(createURL, url.Values{
			"Name":     {"BypassedDisallowCreate"},
			"Category": {"hack"},
			"Order":    {"1"},
		})
		if !permChooserIsDeniedStatus(recPost.Code) {
			t.Errorf("POST %s bypassed LegacyModelOptions.DisallowCreate=true: got %d, want 403/404", createURL, recPost.Code)
		}
		if cnt, _ := queries.GetQuerySet(&TestItem{}).Count(); cnt != 0 {
			t.Errorf("POST %s persisted %d row(s) despite DisallowCreate=true", createURL, cnt)
		}
	})

	t.Run("NonCreatableModelRespectedByChooserCreate", func(t *testing.T) {
		itemChooser := permChooserNewItemChooser(true)
		env := newTestEnv(t, "admin", "/admin",
			withUser(&TestUser{ID: 1, Username: "super", LoggedIn: true, IsAdministrator: true}),
			withPermissions(newMockPermissionTester(true)),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				// List-only model: does NOT implement CreateableModel.
				newTestListModelConfig[*TestItem](
					ModelOptions[*TestItem]{
						Model:        &TestItem{},
						NameOverride: "item",
						URLBuilders:  []any{itemChooser},
					},
					AdminListView[*TestItem]{},
				),
			),
		)
		permChooserEnsureTemplates(t)

		createURL := "/admin/apps/catalog/item/chooser/create/"
		recPost := env.PostForm(createURL, url.Values{
			"Name":     {"BypassedNonCreatable"},
			"Category": {"hack"},
			"Order":    {"1"},
		})
		if !permChooserIsDeniedStatus(recPost.Code) {
			t.Errorf("POST %s allowed creating a non-CreateableModel: got %d, want 403/404", createURL, recPost.Code)
		}
		if cnt, _ := queries.GetQuerySet(&TestItem{}).Count(); cnt != 0 {
			t.Errorf("POST %s persisted %d row(s) for a model that does not implement CreateableModel", createURL, cnt)
		}
	})
}

// ─────────────────────────────────────────────────────────────────────────────
// 5. Chooser Permissions on Custom-Named Admin Site (e.g. "staff" vs "admin")
// ─────────────────────────────────────────────────────────────────────────────

func TestPermChooserPanel_ChooserCustomAdminNamePermissions(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false

	itemChooser := permChooserNewItemChooser(true)

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 40, Username: "staff_user", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					URLBuilders:  []any{itemChooser},
				},
				AdminCreateView[*TestItem]{},
				AdminEditView[*TestItem]{},
			),
		),
	)
	permChooserEnsureTemplates(t)

	seedObjects(t, &TestItem{Name: "Staff Visible Item", Category: "ops", Order: 1, Active: true})

	listURL := baseURL + "/apps/catalog/item/chooser/list/"
	createURL := baseURL + "/apps/catalog/item/chooser/create/"

	t.Run("StaffScopedPermsShouldAllowStaffChooser", func(t *testing.T) {
		perms.Allowed = map[string]bool{
			"staff:access_admin": true,
			"staff:view_list":    true,
			"staff:add":          true,
		}

		// Standard list & add views work with staff:* permissions.
		if rec := env.Get(baseURL + "/apps/catalog/item/"); rec.Code != http.StatusOK {
			t.Fatalf("sanity check: staff list view = %d, want 200", rec.Code)
		}
		if rec := env.Get(baseURL + "/apps/catalog/item/add/"); rec.Code != http.StatusOK {
			t.Fatalf("sanity check: staff add view = %d, want 200", rec.Code)
		}

		// Chooser endpoints mounted under "staff" admin MUST check staff:view_list & staff:add,
		// not hardcoded "admin:view_list" & "admin:add".
		if rec := env.Get(listURL); rec.Code != http.StatusOK {
			t.Errorf("GET %s with staff:view_list: got %d, want 200 (chooser hardcodes admin:view_list)", listURL, rec.Code)
		}
		if rec := env.Get(createURL); rec.Code != http.StatusOK {
			t.Errorf("GET %s with staff:add: got %d, want 200 (chooser hardcodes admin:add)", createURL, rec.Code)
		}
		recPost := env.PostForm(createURL, url.Values{
			"Name":     {"StaffChooserCreated"},
			"Category": {"ops"},
			"Order":    {"2"},
		})
		if recPost.Code != http.StatusOK {
			t.Errorf("POST %s with staff:add: got %d, want 200 (chooser hardcodes admin:add)", createURL, recPost.Code)
		}
	})

	t.Run("ForeignAdminPermsMustNotGrantAccessToStaffChooser", func(t *testing.T) {
		// User has staff:access_admin ONLY on "staff", plus permissions from another admin ("admin").
		// They MUST NOT be able to view or create via "staff"'s chooser!
		perms.Allowed = map[string]bool{
			"staff:access_admin": true,
			"admin:view_list":    true,
			"admin:add":          true,
		}

		recList := env.Get(listURL)
		if !permChooserIsDeniedStatus(recList.Code) {
			t.Errorf("GET %s succeeded (%d) using foreign admin:view_list instead of staff:view_list", listURL, recList.Code)
		}
		if strings.Contains(recList.Body.String(), "Staff Visible Item") {
			t.Errorf("GET %s leaked item via foreign admin:view_list permission", listURL)
		}

		beforeCnt, _ := queries.GetQuerySet(&TestItem{}).Count()
		recCreate := env.PostForm(createURL, url.Values{
			"Name":     {"CrossAdminEscalation"},
			"Category": {"pwn"},
			"Order":    {"99"},
		})
		if !permChooserIsDeniedStatus(recCreate.Code) {
			t.Errorf("POST %s succeeded (%d) using foreign admin:add instead of staff:add", createURL, recCreate.Code)
		}
		afterCnt, _ := queries.GetQuerySet(&TestItem{}).Count()
		if afterCnt != beforeCnt {
			t.Errorf("POST %s created record (%d -> %d) via foreign admin:add permission", createURL, beforeCnt, afterCnt)
		}
	})
}

// ─────────────────────────────────────────────────────────────────────────────
// 6. Custom CreateView Permission Override Bypass via Chooser Create
// ─────────────────────────────────────────────────────────────────────────────

func TestPermChooserPanel_ChooserCustomCreateViewPermissionOverride(t *testing.T) {
	const adminName = "admin"
	const baseURL = "/admin"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.Grant("admin:access_admin", "admin:view_list", "admin:add")
	// Deliberately NOT granting "custom:create_item".

	itemChooser := permChooserNewItemChooser(true)

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 50, Username: "limited_adder", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					URLBuilders:  []any{itemChooser},
				},
				AdminCreateView[*TestItem]{
					BaseAdminView: BaseAdminView[CreateableModel]{
						Permissions: []string{"custom:create_item"},
					},
				},
				AdminEditView[*TestItem]{},
			),
		),
	)
	permChooserEnsureTemplates(t)

	// Sanity check: direct admin /add/ enforces custom:create_item.
	if recAdd := env.Get(baseURL + "/apps/catalog/item/add/"); !permChooserIsDeniedStatus(recAdd.Code) {
		t.Fatalf("sanity check: /add/ should deny without custom:create_item, got %d", recAdd.Code)
	}

	// Chooser create MUST also enforce AdminCreateView.Permissions ("custom:create_item")!
	createURL := baseURL + "/apps/catalog/item/chooser/create/"
	recGet := env.Get(createURL)
	if !permChooserIsDeniedStatus(recGet.Code) {
		t.Errorf("GET %s bypassed AdminCreateView custom permission 'custom:create_item': got %d", createURL, recGet.Code)
	}
	recPost := env.PostForm(createURL, url.Values{
		"Name":     {"BypassedCustomPerm"},
		"Category": {"x"},
		"Order":    {"1"},
	})
	if !permChooserIsDeniedStatus(recPost.Code) {
		t.Errorf("POST %s bypassed AdminCreateView custom permission 'custom:create_item': got %d", createURL, recPost.Code)
	}
	if cnt, _ := queries.GetQuerySet(&TestItem{}).Count(); cnt != 0 {
		t.Errorf("POST %s persisted %d row(s) despite lacking custom:create_item", createURL, cnt)
	}
}

// ─────────────────────────────────────────────────────────────────────────────
// 7. Chooser Object-Level Row Permissions & Custom BoundView Override
// ─────────────────────────────────────────────────────────────────────────────

func TestPermChooserPanel_ChooserObjectLevelRowPermissions(t *testing.T) {
	const adminName = "admin"
	const baseURL = "/admin"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.CheckFunc = func(r *http.Request, obj any, ps ...string) bool {
		for _, p := range ps {
			if p == "admin:access_admin" {
				return true
			}
			if p == "admin:view_list" {
				if item, ok := obj.(*TestItem); ok {
					// Prototype/model check (ID==0) is allowed; per-instance check denies "restricted".
					if item.ID == 0 || item.Category != "restricted" {
						return true
					}
					return false
				}
			}
		}
		return false
	}

	itemChooser := permChooserNewItemChooser(false)

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 60, Username: "scoped_viewer", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					URLBuilders:  []any{itemChooser},
				},
				AdminCreateView[*TestItem]{},
				AdminEditView[*TestItem]{},
			),
		),
	)
	permChooserEnsureTemplates(t)

	seedObjects(t,
		&TestItem{Name: "Public Catalog Item", Category: "public", Order: 1, Active: true},
		&TestItem{Name: "TopSecret Restricted Item", Category: "restricted", Order: 2, Active: true},
	)

	rec := env.Get(baseURL + "/apps/catalog/item/chooser/list/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET chooser/list/ = %d, want 200", rec.Code)
	}
	payload := permChooserDecodeJSON(t, rec)
	if !strings.Contains(payload.HTML, "Public Catalog Item") {
		t.Errorf("expected allowed item 'Public Catalog Item' in chooser list")
	}
	if strings.Contains(payload.HTML, "TopSecret Restricted Item") {
		t.Errorf("chooser list leaked row denied by HasObjectPermission ('TopSecret Restricted Item')")
	}

	recSearch := env.Get(baseURL + "/apps/catalog/item/chooser/list/?search=TopSecret")
	if recSearch.Code == http.StatusOK {
		searchPayload := permChooserDecodeJSON(t, recSearch)
		if strings.Contains(searchPayload.HTML, "TopSecret Restricted Item") {
			t.Errorf("chooser search leaked row denied by HasObjectPermission ('TopSecret Restricted Item')")
		}
	}
}

func TestPermChooserPanel_ChooserCustomBoundViewPermissionOverride(t *testing.T) {
	const adminName = "admin"
	const baseURL = "/admin"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.Grant("admin:access_admin", "admin:view_list")

	customChooser := &chooser.ChooserDefinition[*TestItem]{
		Model: &TestItem{},
		Title: trans.S("Custom Guarded Chooser"),
		ListPage: &chooser.ChooserListPage[*TestItem]{
			Fields: []string{"ID", "Name"},
			BoundView: func(w http.ResponseWriter, req *http.Request, v *chooser.ChooserListPage[*TestItem], d *chooser.ChooserDefinition[*TestItem]) (views.View, error) {
				return &permChooserCustomBoundListView{
					BoundChooserListPage: &chooser.BoundChooserListPage[*TestItem]{
						View:           v,
						ResponseWriter: w,
						Request:        req,
						Model:          &TestItem{},
					},
					requiredPerm: "custom:choose_item",
				}, nil
			},
		},
	}

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 61, Username: "chooser_user", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					URLBuilders:  []any{customChooser},
				},
				AdminCreateView[*TestItem]{},
				AdminEditView[*TestItem]{},
			),
		),
	)
	permChooserEnsureTemplates(t)
	seedObjects(t, &TestItem{Name: "Guarded Record", Category: "g", Order: 1})

	listURL := baseURL + "/apps/catalog/item/chooser/list/"
	if rec := env.Get(listURL); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without custom:choose_item, got %d", rec.Code)
	}

	perms.Grant("custom:choose_item")
	recOK := env.Get(listURL)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 with custom:choose_item, got %d: %s", recOK.Code, recOK.Body.String())
	}
	payload := permChooserDecodeJSON(t, recOK)
	if !strings.Contains(payload.HTML, "Guarded Record") {
		t.Errorf("expected 'Guarded Record' in custom chooser output")
	}
}

// ─────────────────────────────────────────────────────────────────────────────
// 8. Admin Search Endpoints & Sidebar SearchMenuItem Permissions
// ─────────────────────────────────────────────────────────────────────────────

func TestPermChooserPanel_SearchAuthAndModelViewPermissions(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{LoggedIn: false, IsAdministrator: false}),
		withPermissions(perms),
		withAdminApp(&Application{Name: "testapp", Label: trans.S("Test App")},
			newTestCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminListView[*TestItem]{},
				func(r *http.Request, a *Admin, m Model) *searches.SearchOptions {
					opts := defaultTestSearchOptions(a, m, []string{"ID", "Name"}, searches.NewSearchField("Name__icontains"))
					opts.Order = 1
					return opts
				},
			),
			newTestCRUDModelConfig[*TestNote](
				ModelOptions[*TestNote]{
					Model:        &TestNote{},
					NameOverride: "note",
					Label:        trans.S("Note"),
					PluralLabel:  trans.S("Notes"),
				},
				AdminListView[*TestNote]{},
				func(r *http.Request, a *Admin, m Model) *searches.SearchOptions {
					opts := defaultTestSearchOptions(a, m, []string{"ID", "Title"}, searches.NewSearchField("Title__icontains"))
					opts.Order = 2
					return opts
				},
			),
		),
	)

	seedObjects(t,
		&TestItem{Name: "Secret Item Alpha", Category: "cat", Order: 1, Active: true},
		&TestNote{Title: "Secret Note Beta", Body: "confidential"},
	)

	noteCType := contenttypes.DefinitionForObject(&TestNote{}).ContentType().ShortTypeName()
	globalSearchURL := baseURL + "/search/?global-search=Secret"
	noteSearchURL := fmt.Sprintf("%s/search/?global-search=Secret&content_type=%s", baseURL, url.QueryEscape(noteCType))

	t.Run("UnauthenticatedDenied", func(t *testing.T) {
		env.SetUser(&TestUser{LoggedIn: false, IsAdministrator: false})
		rec := env.Get(globalSearchURL)
		if rec.Code != http.StatusFound {
			t.Errorf("GET %s anonymous: got %d, want 302", globalSearchURL, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "Secret Item Alpha") {
			t.Errorf("anonymous search leaked item data")
		}
	})

	t.Run("NonAdminWithoutAccessAdminDenied", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 70, Username: "regular", LoggedIn: true, IsAdministrator: false})
		perms.Allowed = map[string]bool{}
		perms.CheckFunc = nil

		rec := env.Get(globalSearchURL)
		if !permChooserIsDeniedStatus(rec.Code) {
			t.Errorf("GET %s non-admin: got %d, want denied", globalSearchURL, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "Secret Item Alpha") {
			t.Errorf("non-admin search leaked item data")
		}
	})

	t.Run("AdminWithZeroViewListPermsCannotSearchOrSeeSearchMenu", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 71, Username: "access_only", LoggedIn: true, IsAdministrator: false})
		perms.CheckFunc = nil
		perms.Allowed = map[string]bool{
			"staff:access_admin": true,
		}

		// SearchMenuItem must not report shown when the user cannot view any searchable model.
		req := httptest.NewRequest(http.MethodGet, baseURL+"/", nil)
		searchMenu := &SearchMenuItem{Request: req, Site: env.Admin, Placeholder: "Search..."}
		if searchMenu.IsShown() {
			t.Errorf("SearchMenuItem.IsShown() = true for user with ZERO view_list permissions on any model")
		}

		recGlobal := env.Get(globalSearchURL)
		if recGlobal.Code == http.StatusOK && strings.Contains(recGlobal.Body.String(), "Secret Item Alpha") {
			t.Errorf("global search leaked 'Secret Item Alpha' to user WITHOUT staff:view_list permission")
		}

		recNote := env.Get(noteSearchURL)
		if recNote.Code == http.StatusOK && strings.Contains(recNote.Body.String(), "Secret Note Beta") {
			t.Errorf("targeted model search leaked 'Secret Note Beta' to user WITHOUT staff:view_list permission")
		}
	})

	t.Run("AdminWithViewListOnItemOnlyCannotSearchRestrictedNoteModel", func(t *testing.T) {
		env.SetUser(&TestUser{ID: 72, Username: "item_only_viewer", LoggedIn: true, IsAdministrator: false})
		perms.CheckFunc = func(r *http.Request, obj any, ps ...string) bool {
			for _, p := range ps {
				if p == "staff:access_admin" {
					return true
				}
				if p == "staff:view_list" && permChooserIsModelType[*TestItem](obj) {
					return true
				}
			}
			return false
		}

		// Global search should show TestItem, and MUST NOT list TestNote in searchable model tabs.
		recGlobal := env.Get(globalSearchURL)
		if recGlobal.Code != http.StatusOK {
			t.Fatalf("GET %s with view_list on TestItem: got %d, want 200", globalSearchURL, recGlobal.Code)
		}
		doc := env.ParseHTML(recGlobal)
		if !strings.Contains(doc.Find("#list_root").Text(), "Secret Item Alpha") {
			t.Errorf("expected allowed 'Secret Item Alpha' in search results")
		}
		if strings.Contains(doc.Find(".searchable-models__choices").Text(), "Notes") {
			t.Errorf("searchable model tabs exposed restricted model 'Notes' to user lacking staff:view_list on TestNote")
		}

		// Direct ?content_type=TestNote search MUST NOT return TestNote rows!
		recNote := env.Get(noteSearchURL)
		if recNote.Code == http.StatusOK && strings.Contains(recNote.Body.String(), "Secret Note Beta") {
			t.Errorf("direct ?content_type=%s search leaked 'Secret Note Beta' despite user lacking staff:view_list on TestNote", noteCType)
		}
	})
}

func TestPermChooserPanel_SearchEditLinkModelScopedPermissionsAndDisallowEdit(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	t.Run("ModelScopedEditPermissionDeniedOnNoteMustOmitEditLink", func(t *testing.T) {
		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		perms.CheckFunc = func(r *http.Request, obj any, ps ...string) bool {
			for _, p := range ps {
				if p == "staff:access_admin" || p == "staff:view_list" {
					return true
				}
				if p == "staff:edit" {
					// Global HasPermission (obj == nil) is allowed, TestItem edit is allowed,
					// but TestNote object-level edit is DENIED!
					if obj == nil || permChooserIsModelType[*TestItem](obj) {
						return true
					}
					return false
				}
			}
			return false
		}

		app := &AppDefinition{Name: "testapp", Options: AppOptions{Name: "testapp", AppLabel: trans.S("Test App")}}
		env := newTestEnv(t, adminName, baseURL,
			withUser(&TestUser{ID: 75, Username: "item_editor_only", LoggedIn: true, IsAdministrator: false}),
			withPermissions(perms),
			withAdminApp(app,
				LegacyModelOptions[*TestItem]{
					Name:  "item",
					Model: &TestItem{},
					ListView: ListViewOptions[*TestItem]{
						ViewOptions: ViewOptions{Fields: []string{"ID", "Name"}},
						Search: &searches.SearchOptions{
							Order:  1,
							Fields: []searches.SearchField{{Name: "Name", Lookup: expr.LOOKUP_ICONTANS}},
						},
					},
				},
				LegacyModelOptions[*TestNote]{
					Name:  "note",
					Model: &TestNote{},
					ListView: ListViewOptions[*TestNote]{
						ViewOptions: ViewOptions{Fields: []string{"ID", "Title"}},
						Search: &searches.SearchOptions{
							Order:  2,
							Fields: []searches.SearchField{{Name: "Title", Lookup: expr.LOOKUP_ICONTANS}},
						},
					},
				},
			),
		)

		seedObjects(t,
			&TestItem{Name: "Editable Item", Category: "a", Order: 1},
			&TestNote{Title: "ReadOnly Note", Body: "b"},
		)

		// TestItem search SHOULD have an edit link.
		recItem := env.Get(baseURL + "/search/?global-search=Editable")
		if recItem.Code != http.StatusOK {
			t.Fatalf("GET item search = %d, want 200", recItem.Code)
		}
		docItem := env.ParseHTML(recItem)
		if docItem.Find(fmt.Sprintf(`#list_root a[href^="%s/apps/testapp/item/edit/"]`, baseURL)).Length() == 0 {
			t.Errorf("expected edit link for TestItem where user has staff:edit")
		}

		// TestNote search MUST NOT have an edit link because HasObjectPermission(req, *TestNote, "staff:edit") is false!
		noteCType := contenttypes.DefinitionForObject(&TestNote{}).ContentType().ShortTypeName()
		recNote := env.Get(fmt.Sprintf("%s/search/?global-search=ReadOnly&content_type=%s", baseURL, url.QueryEscape(noteCType)))
		if recNote.Code != http.StatusOK {
			t.Fatalf("GET note search = %d, want 200", recNote.Code)
		}
		docNote := env.ParseHTML(recNote)
		if docNote.Find(fmt.Sprintf(`#list_root a[href^="%s/apps/testapp/note/edit/"]`, baseURL)).Length() != 0 {
			t.Errorf("SearchView rendered edit links for TestNote even though HasObjectPermission denied staff:edit on TestNote (searches/views.go uses || instead of && with GetEditLink != nil)")
		}
	})

	t.Run("DisallowEditModelMustNotRenderEditLinksInSearch", func(t *testing.T) {
		app := &AppDefinition{Name: "testapp", Options: AppOptions{Name: "testapp", AppLabel: trans.S("Test App")}}
		env := newTestEnv(t, adminName, baseURL,
			withUser(&TestUser{ID: 1, Username: "super", LoggedIn: true, IsAdministrator: true}),
			withPermissions(newMockPermissionTester(true)),
			withAdminApp(app,
				LegacyModelOptions[*TestNote]{
					Name:         "note",
					Model:        &TestNote{},
					DisallowEdit: true,
					ListView: ListViewOptions[*TestNote]{
						ViewOptions: ViewOptions{Fields: []string{"ID", "Title"}},
						Search: &searches.SearchOptions{
							Order:  1,
							Fields: []searches.SearchField{{Name: "Title", Lookup: expr.LOOKUP_ICONTANS}},
						},
					},
				},
			),
		)

		seedObjects(t, &TestNote{Title: "Immutable Note", Body: "locked"})

		rec := env.Get(baseURL + "/search/?global-search=Immutable")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET search for DisallowEdit model = %d, want 200", rec.Code)
		}
		doc := env.ParseHTML(rec)
		// With DisallowEdit=true, AllowEdit returns false; there must be NO <a> link wrapped around the title column!
		if links := doc.Find(`#list_root tbody a`); links.Length() != 0 {
			href, _ := links.First().Attr("href")
			t.Errorf("SearchView rendered anchor link (href=%q) on DisallowEdit=true model", href)
		}
	})
}

func TestPermChooserPanel_SearchViewHooksHasPermissionAndHasSearchPermission(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	allowGlobal := true
	allowNoteSearch := true
	noteSearchable := true

	customSearchView := func(a *Admin) *searches.SearchView {
		sv := SearchView(a)
		sv.HasPermission = func(r *http.Request, v *searches.BoundSearchView) bool {
			return allowGlobal
		}
		sv.HasSearchPermission = func(r *http.Request, v *searches.BoundSearchView, opts *searches.SearchOptions) bool {
			if permChooserIsModelType[*TestNote](opts.Model) {
				return allowNoteSearch
			}
			return true
		}
		return sv
	}

	env := newTestEnv(t, adminName, baseURL,
		withAdminConfig(Config{
			Dependencies: []string{"messages"},
			HomeView:     HomeView,
			SearchView:   customSearchView,
			Authenticate: newMockFormAuth(),
		}),
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withAdminApp(&Application{Name: "testapp", Label: trans.S("Test App")},
			newTestCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
				AdminListView[*TestItem]{},
				func(r *http.Request, a *Admin, m Model) *searches.SearchOptions {
					opts := defaultTestSearchOptions(a, m, []string{"ID", "Name"}, searches.NewSearchField("Name__icontains"))
					opts.Order = 1
					return opts
				},
			),
			newTestCRUDModelConfig[*TestNote](
				ModelOptions[*TestNote]{Model: &TestNote{}, NameOverride: "note"},
				AdminListView[*TestNote]{},
				func(r *http.Request, a *Admin, m Model) *searches.SearchOptions {
					opts := defaultTestSearchOptions(a, m, []string{"ID", "Title"}, searches.NewSearchField("Title__icontains"))
					opts.Order = 2
					opts.Searchable = func(req *http.Request) bool { return noteSearchable }
					return opts
				},
			),
		),
	)

	seedObjects(t,
		&TestItem{Name: "HookItem", Category: "c", Order: 1},
		&TestNote{Title: "HookNote", Body: "b"},
	)

	noteCType := contenttypes.DefinitionForObject(&TestNote{}).ContentType().ShortTypeName()
	itemSearchURL := baseURL + "/search/?global-search=Hook"
	noteSearchURL := fmt.Sprintf("%s/search/?global-search=Hook&content_type=%s", baseURL, url.QueryEscape(noteCType))

	// 1. HasPermission == false -> denied, no leak.
	allowGlobal = false
	recDeniedGlobal := env.Get(itemSearchURL)
	if !permChooserIsDeniedStatus(recDeniedGlobal.Code) || strings.Contains(recDeniedGlobal.Body.String(), "HookItem") {
		t.Errorf("expected HasPermission=false to block search, got status=%d", recDeniedGlobal.Code)
	}
	allowGlobal = true

	// 2. HasSearchPermission == false for TestNote only -> TestItem allowed, TestNote denied.
	allowNoteSearch = false
	if rec := env.Get(itemSearchURL); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "HookItem") {
		t.Errorf("expected TestItem search allowed, got status=%d", rec.Code)
	}
	recDeniedNote := env.Get(noteSearchURL)
	if !permChooserIsDeniedStatus(recDeniedNote.Code) || strings.Contains(recDeniedNote.Body.String(), "HookNote") {
		t.Errorf("expected HasSearchPermission=false on TestNote to block search, got status=%d", recDeniedNote.Code)
	}
	allowNoteSearch = true

	// 3. SearchOptions.Searchable == false for TestNote -> omitted from SearchableModels and redirects on direct access.
	noteSearchable = false
	recUnsearchable := env.Get(noteSearchURL)
	if recUnsearchable.Code != http.StatusFound || strings.Contains(recUnsearchable.Body.String(), "HookNote") {
		t.Errorf("expected Searchable=false to redirect to FailURL without leaking data, got status=%d", recUnsearchable.Code)
	}
	if models := env.Admin.SearchableModels(httptest.NewRequest(http.MethodGet, baseURL+"/", nil)); len(models) != 1 {
		t.Errorf("expected 1 searchable model when noteSearchable=false, got %d", len(models))
	}
}

// ─────────────────────────────────────────────────────────────────────────────
// 9. ModelFormPanel Inline Child Model Permission Checks
// ─────────────────────────────────────────────────────────────────────────────

func TestPermChooserPanel_ModelFormPanelChildModelPermissions(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false

	childPanel := ModelPanel("Children", &permChooserChild{}, func(p *ModelFormPanel[*permChooserChild, modelforms.ModelForm[*permChooserChild]]) {
		p.MinNum = 0
		p.MaxNum = 10
		p.Panels = []panels.Panel{
			panels.FieldPanel("Label"),
		}
	})

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 80, Username: "parent_editor", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("relapp", &permChooserParent{}, &permChooserChild{}),
		withAdminApp(&Application{Name: "relapp", Label: trans.S("Relations")},
			newTestFormCRUDConfig[*permChooserParent](
				ModelOptions[*permChooserParent]{Model: &permChooserParent{}, NameOverride: "parent"},
				AdminCreateView[*permChooserParent]{
					Panels: []panels.Panel{panels.FieldPanel("Title"), childPanel},
				},
				AdminEditView[*permChooserParent]{
					Panels: []panels.Panel{panels.FieldPanel("Title"), childPanel},
				},
			),
			newTestFormCRUDConfig[*permChooserChild](
				ModelOptions[*permChooserChild]{Model: &permChooserChild{}, NameOverride: "child"},
				AdminCreateView[*permChooserChild]{},
				AdminEditView[*permChooserChild]{},
			),
		),
	)

	parent := &permChooserParent{Title: "Parent One", SecretNote: "s", AuditJSON: `{"ok":true}`, ReadOnlyTag: "ro"}
	seedObjects(t, parent)
	child := &permChooserChild{Parent: parent, Label: "Confidential Child", InternalCost: 100}
	seedObjects(t, child)

	editURL := fmt.Sprintf("%s/apps/relapp/parent/edit/%d/", baseURL, parent.ID)

	t.Run("NoChildViewPermMustNotExposeChildRecordsOnParentEdit", func(t *testing.T) {
		perms.CheckFunc = func(r *http.Request, obj any, ps ...string) bool {
			for _, p := range ps {
				if p == "staff:access_admin" {
					return true
				}
				if permChooserIsModelType[*permChooserParent](obj) {
					return true
				}
			}
			// ZERO permissions on permChooserChild!
			return false
		}

		rec := env.Get(editURL)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s with parent edit perm = %d, want 200: %s", editURL, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "Confidential Child") {
			t.Errorf("ModelFormPanel rendered inline child record 'Confidential Child' to user with ZERO permissions on permChooserChild")
		}
	})

	t.Run("NoChildAddPermMustBlockInlineChildCreation", func(t *testing.T) {
		perms.CheckFunc = func(r *http.Request, obj any, ps ...string) bool {
			for _, p := range ps {
				if p == "staff:access_admin" {
					return true
				}
				if permChooserIsModelType[*permChooserParent](obj) {
					return true
				}
				if permChooserIsModelType[*permChooserChild](obj) && p == "staff:view_list" {
					return true
				}
			}
			// NO staff:add on permChooserChild!
			return false
		}

		form := permChooserInlineMgmt("Children", 2, 1, 0, 10)
		form.Set("Title", "Parent One")
		form.Set("Children-0-Label", "Confidential Child")
		form.Set("Children-0-Parent", strconv.FormatInt(parent.ID, 10))
		form.Set("Children-0-__ORDER__", "0")
		form.Set("Children-1-Label", "Sneaky Added Child")
		form.Set("Children-1-Parent", strconv.FormatInt(parent.ID, 10))
		form.Set("Children-1-__ORDER__", "1")

		_ = env.PostForm(editURL, form)

		cnt, err := queries.GetQuerySet(&permChooserChild{}).Count()
		if err != nil {
			t.Fatalf("count children failed: %v", err)
		}
		if cnt != 1 {
			t.Errorf("ModelFormPanel allowed creating inline child without staff:add on permChooserChild (count=%d, want 1)", cnt)
		}
		// Clean up any leaked child so later subtests stay isolated.
		_, _ = queries.GetQuerySet(&permChooserChild{}).Filter("Label", "Sneaky Added Child").Delete()
	})

	t.Run("NoChildEditPermMustBlockInlineChildModification", func(t *testing.T) {
		perms.CheckFunc = func(r *http.Request, obj any, ps ...string) bool {
			for _, p := range ps {
				if p == "staff:access_admin" {
					return true
				}
				if permChooserIsModelType[*permChooserParent](obj) {
					return true
				}
				if permChooserIsModelType[*permChooserChild](obj) && p == "staff:view_list" {
					return true
				}
			}
			// NO staff:edit on permChooserChild!
			return false
		}

		form := permChooserInlineMgmt("Children", 1, 1, 0, 10)
		form.Set("Title", "Parent One Updated")
		form.Set("Children-0-Label", "Tampered Child Label")
		form.Set("Children-0-Parent", strconv.FormatInt(parent.ID, 10))
		form.Set("Children-0-__ORDER__", "0")

		_ = env.PostForm(editURL, form)

		row, err := queries.GetQuerySet(&permChooserChild{}).Filter("ID", child.ID).Get()
		if err != nil {
			t.Fatalf("reload child failed: %v", err)
		}
		if row.Object.Label != "Confidential Child" {
			t.Errorf("ModelFormPanel allowed modifying inline child without staff:edit on permChooserChild: Label=%q, want %q", row.Object.Label, "Confidential Child")
			// Restore for next subtest.
			row.Object.Label = "Confidential Child"
			_ = row.Object.Save()
		}
	})

	t.Run("NoChildDeletePermMustBlockInlineChildDeletion", func(t *testing.T) {
		perms.CheckFunc = func(r *http.Request, obj any, ps ...string) bool {
			for _, p := range ps {
				if p == "staff:access_admin" {
					return true
				}
				if permChooserIsModelType[*permChooserParent](obj) {
					return true
				}
				if permChooserIsModelType[*permChooserChild](obj) && (p == "staff:view_list" || p == "staff:edit") {
					return true
				}
			}
			// NO staff:delete on permChooserChild!
			return false
		}

		form := permChooserInlineMgmt("Children", 1, 1, 0, 10)
		form.Set("Title", "Parent One Updated")
		form.Set("Children-0-Label", "Confidential Child")
		form.Set("Children-0-Parent", strconv.FormatInt(parent.ID, 10))
		form.Set("Children-0-__ORDER__", "0")
		form.Set("Children-0-__DELETE__", "on")

		_ = env.PostForm(editURL, form)

		cnt, err := queries.GetQuerySet(&permChooserChild{}).Filter("ID", child.ID).Count()
		if err != nil {
			t.Fatalf("count child failed: %v", err)
		}
		if cnt != 1 {
			t.Errorf("ModelFormPanel allowed deleting inline child without staff:delete on permChooserChild (remaining=%d, want 1)", cnt)
		}
	})
}

// ─────────────────────────────────────────────────────────────────────────────
// 10. ModelFormPanel DisallowAdd / DisallowRemove / Cross-Parent IDOR / Omitted Fields
// ─────────────────────────────────────────────────────────────────────────────

func TestPermChooserPanel_ModelFormPanelDisallowAddRemoveAndCrossParentIDOR(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	lockedPanel := ModelPanel("Children", &permChooserChild{}, func(p *ModelFormPanel[*permChooserChild, modelforms.ModelForm[*permChooserChild]]) {
		p.MinNum = 0
		p.MaxNum = 5
		p.DisallowAdd = true
		p.DisallowRemove = true
		p.Panels = []panels.Panel{
			panels.FieldPanel("Label"), // InternalCost intentionally omitted!
		}
	})

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "super", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("relapp", &permChooserParent{}, &permChooserChild{}),
		withAdminApp(&Application{Name: "relapp", Label: trans.S("Relations")},
			newTestFormCRUDConfig[*permChooserParent](
				ModelOptions[*permChooserParent]{Model: &permChooserParent{}, NameOverride: "parent"},
				AdminCreateView[*permChooserParent]{},
				AdminEditView[*permChooserParent]{
					Panels: []panels.Panel{panels.FieldPanel("Title"), lockedPanel},
				},
			),
			newTestFormCRUDConfig[*permChooserChild](
				ModelOptions[*permChooserChild]{Model: &permChooserChild{}, NameOverride: "child"},
				AdminCreateView[*permChooserChild]{},
				AdminEditView[*permChooserChild]{},
			),
		),
	)

	parentA := &permChooserParent{Title: "Parent A"}
	parentB := &permChooserParent{Title: "Parent B"}
	seedObjects(t, parentA, parentB)
	childA := &permChooserChild{Parent: parentA, Label: "Child A1", InternalCost: 500}
	seedObjects(t, childA)

	editURLA := fmt.Sprintf("%s/apps/relapp/parent/edit/%d/", baseURL, parentA.ID)

	t.Run("DisallowAddBlocksPostInjectedExtraForm", func(t *testing.T) {
		form := permChooserInlineMgmt("Children", 2, 1, 0, 5)
		form.Set("Title", "Parent A")
		form.Set("Children-0-Label", "Child A1")
		form.Set("Children-0-Parent", strconv.FormatInt(parentA.ID, 10))
		form.Set("Children-0-__ORDER__", "0")
		form.Set("Children-1-Label", "Injected Beyond DisallowAdd")
		form.Set("Children-1-Parent", strconv.FormatInt(parentA.ID, 10))
		form.Set("Children-1-__ORDER__", "1")

		rec := env.PostForm(editURLA, form)
		if rec.Code == http.StatusSeeOther {
			t.Errorf("expected validation failure (200) on DisallowAdd tampering, got redirect 303")
		}
		cnt, _ := queries.GetQuerySet(&permChooserChild{}).Count()
		if cnt != 1 {
			t.Errorf("DisallowAdd=true bypassed via forged TOTAL_FORMS: child count=%d, want 1", cnt)
		}
	})

	t.Run("DisallowRemoveBlocksPostDeleteFlag", func(t *testing.T) {
		form := permChooserInlineMgmt("Children", 1, 1, 0, 5)
		form.Set("Title", "Parent A")
		form.Set("Children-0-Label", "Child A1")
		form.Set("Children-0-Parent", strconv.FormatInt(parentA.ID, 10))
		form.Set("Children-0-__ORDER__", "0")
		form.Set("Children-0-__DELETE__", "on")
		form.Set("Children-0-__DELETED__", "true")

		_ = env.PostForm(editURLA, form)

		cnt, _ := queries.GetQuerySet(&permChooserChild{}).Filter("ID", childA.ID).Count()
		if cnt != 1 {
			t.Errorf("DisallowRemove=true bypassed via POST __DELETE__/__DELETED__: remaining=%d, want 1", cnt)
		}
	})

	t.Run("OmittedChildFieldTamperingIgnored", func(t *testing.T) {
		form := permChooserInlineMgmt("Children", 1, 1, 0, 5)
		form.Set("Title", "Parent A")
		form.Set("Children-0-Label", "Child A1 Renamed")
		form.Set("Children-0-InternalCost", "99999")
		form.Set("Children-0-Parent", strconv.FormatInt(parentA.ID, 10))
		form.Set("Children-0-__ORDER__", "0")

		rec := env.PostForm(editURLA, form)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("expected valid edit redirect 303, got %d: %s", rec.Code, rec.Body.String())
		}

		row, err := queries.GetQuerySet(&permChooserChild{}).Filter("ID", childA.ID).Get()
		if err != nil {
			t.Fatalf("reload child failed: %v", err)
		}
		if row.Object.Label != "Child A1 Renamed" {
			t.Errorf("expected allowed field Label to update, got %q", row.Object.Label)
		}
		if row.Object.InternalCost != 500 {
			t.Errorf("omitted inline child field InternalCost was overwritten via POST tampering: got %d, want 500", row.Object.InternalCost)
		}
	})

	t.Run("CrossParentFKTamperingIDORBlocked", func(t *testing.T) {
		form := permChooserInlineMgmt("Children", 1, 1, 0, 5)
		form.Set("Title", "Parent A")
		form.Set("Children-0-Label", "Child A1 Hijacked")
		// Attacker tampers with hidden reverse FK field to move childA under parentB!
		form.Set("Children-0-Parent", strconv.FormatInt(parentB.ID, 10))
		form.Set("Children-0-__ORDER__", "0")

		_ = env.PostForm(editURLA, form)

		row, err := queries.GetQuerySet(&permChooserChild{}).SelectRelated("Parent").Filter("ID", childA.ID).Get()
		if err != nil {
			t.Fatalf("reload child failed: %v", err)
		}
		if row.Object.Parent == nil || row.Object.Parent.ID != parentA.ID {
			var gotID int64
			if row.Object.Parent != nil {
				gotID = row.Object.Parent.ID
			}
			t.Errorf("cross-parent FK tampering reparented childA from Parent %d to Parent %d", parentA.ID, gotID)
		}
	})
}

// ─────────────────────────────────────────────────────────────────────────────
// 11. Create/Edit Form POST Tampering: Excluded, Omitted, ReadOnly, JSONDetailPanel
// ─────────────────────────────────────────────────────────────────────────────

func TestPermChooserPanel_FormPostTamperingExcludedAndReadOnlyFields(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "super", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("tamperapp", &TestItem{}, &permChooserParent{}),
		withAdminApp(&Application{Name: "tamperapp", Label: trans.S("Tamper App")},
			// 1. FieldsView.Exclude on Create & Edit
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item_exclude"},
				AdminCreateView[*TestItem]{
					FieldsView: FieldsView{Exclude: []string{"Category", "Active"}},
				},
				AdminEditView[*TestItem]{
					FieldsView: FieldsView{Exclude: []string{"Category", "Active"}},
				},
			),
			// 2. FieldsView.Fields allowlist + FormInit SetReadOnly on Edit
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item_readonly"},
				AdminCreateView[*TestItem]{
					FieldsView: FieldsView{Fields: []string{"Name"}},
				},
				AdminEditView[*TestItem]{
					FieldsView: FieldsView{Fields: []string{"Name", "Category"}},
					FormInit: func(instance *TestItem, form modelforms.ModelForm[*TestItem]) {
						if fld, ok := form.Field("Category"); ok {
							fld.SetReadOnly(true)
						}
					},
				},
			),
			// 3. Explicit Panels omitting SecretNote + attrs:"readonly" ReadOnlyTag + JSONDetailPanel on AuditJSON
			newTestFormCRUDConfig[*permChooserParent](
				ModelOptions[*permChooserParent]{Model: &permChooserParent{}, NameOverride: "parent_panels"},
				AdminCreateView[*permChooserParent]{
					Panels: []panels.Panel{
						panels.FieldPanel("Title"),
						panels.FieldPanel("ReadOnlyTag"),
					},
				},
				AdminEditView[*permChooserParent]{
					Panels: []panels.Panel{
						panels.FieldPanel("Title"),
						panels.FieldPanel("ReadOnlyTag"),
						panels.JSONDetailPanel{FieldName: "AuditJSON"},
					},
				},
			),
		),
	)

	t.Run("ExcludedFieldsTamperingOnCreateAndEdit", func(t *testing.T) {
		recCreate := env.PostForm(baseURL+"/apps/tamperapp/item_exclude/add/", url.Values{
			"Name":     {"CleanItem"},
			"Order":    {"10"},
			"Category": {"TAMPERED_CAT"},
			"Active":   {"on"},
		})
		if recCreate.Code != http.StatusSeeOther {
			t.Fatalf("POST item_exclude/add/ = %d, want 303: %s", recCreate.Code, recCreate.Body.String())
		}
		row, err := queries.GetQuerySet(&TestItem{}).Filter("Name", "CleanItem").Get()
		if err != nil {
			t.Fatalf("fetch created item failed: %v", err)
		}
		if row.Object.Category != "" || row.Object.Active {
			t.Errorf("excluded fields mutated on create: Category=%q Active=%v", row.Object.Category, row.Object.Active)
		}

		// Set protected values in DB directly, then attempt POST overwrite on Edit.
		row.Object.Category = "protected-cat"
		row.Object.Active = true
		if err := row.Object.Save(); err != nil {
			t.Fatalf("save item failed: %v", err)
		}

		editURL := fmt.Sprintf("%s/apps/tamperapp/item_exclude/edit/%d/", baseURL, row.Object.ID)
		recEdit := env.PostForm(editURL, url.Values{
			"Name":     {"CleanItemV2"},
			"Order":    {"11"},
			"Category": {"HACKED_CAT"},
			"Active":   {""},
		})
		if recEdit.Code != http.StatusSeeOther {
			t.Fatalf("POST item_exclude/edit/ = %d, want 303: %s", recEdit.Code, recEdit.Body.String())
		}
		reloaded, _ := queries.GetQuerySet(&TestItem{}).Filter("ID", row.Object.ID).Get()
		if reloaded.Object.Category != "protected-cat" || !reloaded.Object.Active {
			t.Errorf("excluded fields mutated on edit: Category=%q Active=%v, want 'protected-cat'/true", reloaded.Object.Category, reloaded.Object.Active)
		}
	})

	t.Run("FieldsAllowlistAndFormInitReadOnlyTampering", func(t *testing.T) {
		// Create with Fields=["Name"] only: Order & Category must not be set.
		recCreate := env.PostForm(baseURL+"/apps/tamperapp/item_readonly/add/", url.Values{
			"Name":     {"AllowlistItem"},
			"Category": {"INJECTED"},
			"Order":    {"999"},
		})
		if recCreate.Code != http.StatusSeeOther {
			t.Fatalf("POST item_readonly/add/ = %d, want 303: %s", recCreate.Code, recCreate.Body.String())
		}
		row, err := queries.GetQuerySet(&TestItem{}).Filter("Name", "AllowlistItem").Get()
		if err != nil {
			t.Fatalf("fetch item failed: %v", err)
		}
		if row.Object.Category != "" || row.Object.Order != 0 {
			t.Errorf("non-allowlisted fields set on create: Category=%q Order=%d", row.Object.Category, row.Object.Order)
		}

		row.Object.Category = "locked-by-forminit"
		row.Object.Order = 42
		_ = row.Object.Save()

		// Edit where FormInit marked Category ReadOnly and Order is outside Fields.
		editURL := fmt.Sprintf("%s/apps/tamperapp/item_readonly/edit/%d/", baseURL, row.Object.ID)
		recEdit := env.PostForm(editURL, url.Values{
			"Name":     {"AllowlistItemV2"},
			"Category": {"HACKED_READONLY"},
			"Order":    {"777"},
		})
		if recEdit.Code != http.StatusSeeOther {
			t.Fatalf("POST item_readonly/edit/ = %d, want 303: %s", recEdit.Code, recEdit.Body.String())
		}
		reloaded, _ := queries.GetQuerySet(&TestItem{}).Filter("ID", row.Object.ID).Get()
		if reloaded.Object.Category != "locked-by-forminit" {
			t.Errorf("FormInit SetReadOnly(true) field 'Category' was overwritten via POST: got %q, want 'locked-by-forminit'", reloaded.Object.Category)
		}
		if reloaded.Object.Order != 42 {
			t.Errorf("non-allowlisted field 'Order' was overwritten via POST: got %d, want 42", reloaded.Object.Order)
		}
	})

	t.Run("PanelOmittedFieldAndAttrsReadOnlyTampering", func(t *testing.T) {
		p := &permChooserParent{
			Title:       "Original Title",
			SecretNote:  "DO_NOT_TOUCH",
			AuditJSON:   `{"approved":false,"reviewer":"system"}`,
			ReadOnlyTag: "IMMUTABLE_TAG",
		}
		seedObjects(t, p)

		editURL := fmt.Sprintf("%s/apps/tamperapp/parent_panels/edit/%d/", baseURL, p.ID)
		recEdit := env.PostForm(editURL, url.Values{
			"ID":          {"99999"},
			"Title":       {"Updated Title"},
			"SecretNote":  {"PWNED_SECRET"},
			"ReadOnlyTag": {"PWNED_TAG"},
			"AuditJSON":   {`{"approved":false,"reviewer":"system"}`},
		})
		if recEdit.Code != http.StatusSeeOther {
			t.Fatalf("POST parent_panels/edit/ = %d, want 303: %s", recEdit.Code, recEdit.Body.String())
		}

		reloaded, err := queries.GetQuerySet(&permChooserParent{}).Filter("ID", p.ID).Get()
		if err != nil {
			t.Fatalf("reload parent failed (ID may have been tampered): %v", err)
		}
		if reloaded.Object.Title != "Updated Title" {
			t.Errorf("expected Title to update, got %q", reloaded.Object.Title)
		}
		if reloaded.Object.SecretNote != "DO_NOT_TOUCH" {
			t.Errorf("panel-omitted field SecretNote was overwritten via POST: got %q", reloaded.Object.SecretNote)
		}
		if reloaded.Object.ReadOnlyTag != "IMMUTABLE_TAG" {
			t.Errorf("attrs ReadOnly field ReadOnlyTag was overwritten via POST: got %q", reloaded.Object.ReadOnlyTag)
		}
	})

	t.Run("JSONDetailPanelReadOnlyFieldPostTampering", func(t *testing.T) {
		origJSON := `{"approved":false,"reviewer":"system"}`
		p := &permChooserParent{
			Title:       "Audit Record",
			SecretNote:  "secret",
			AuditJSON:   origJSON,
			ReadOnlyTag: "tag",
		}
		seedObjects(t, p)

		editURL := fmt.Sprintf("%s/apps/tamperapp/parent_panels/edit/%d/", baseURL, p.ID)
		// Sanity check GET renders JSONDetailPanel cleanly.
		if recGet := env.Get(editURL); recGet.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200: %s", editURL, recGet.Code, recGet.Body.String())
		}

		// Attacker POSTs tampered raw AuditJSON payload to a form where AuditJSON is rendered
		// solely via read-only panels.JSONDetailPanel.
		tamperedJSON := `{"approved":true,"reviewer":"attacker"}`
		recPost := env.PostForm(editURL, url.Values{
			"Title":     {"Audit Record V2"},
			"AuditJSON": {tamperedJSON},
		})
		if recPost.Code != http.StatusSeeOther {
			t.Fatalf("POST %s = %d, want 303: %s", editURL, recPost.Code, recPost.Body.String())
		}

		reloaded, err := queries.GetQuerySet(&permChooserParent{}).Filter("ID", p.ID).Get()
		if err != nil {
			t.Fatalf("reload parent failed: %v", err)
		}
		if reloaded.Object.AuditJSON != origJSON {
			t.Errorf("read-only JSONDetailPanel field AuditJSON was overwritten via POST tampering: got %q, want %q", reloaded.Object.AuditJSON, origJSON)
		}
	})
}

// ─────────────────────────────────────────────────────────────────────────────
// 12. View Embedders (view_embedders.go) Permission Enforcement
// ─────────────────────────────────────────────────────────────────────────────

func TestPermChooserPanel_ViewEmbedderHooksRespectPermissions(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	tracker := &permChooserEmbedTracker{}
	permChooserCurrentEmbedTracker = tracker
	t.Cleanup(func() { permChooserCurrentEmbedTracker = nil })

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 90, Username: "embed_user", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("embedapp", &PermChooserPanelEmbedModel{}),
		withAdminApp(&Application{Name: "embedapp", Label: trans.S("Embed App")},
			newTestFormCRUDConfig[*PermChooserPanelEmbedModel](
				ModelOptions[*PermChooserPanelEmbedModel]{
					Model:        &PermChooserPanelEmbedModel{},
					NameOverride: "emb",
				},
				AdminCreateView[*PermChooserPanelEmbedModel]{},
				AdminEditView[*PermChooserPanelEmbedModel]{},
			),
		),
	)

	item := &PermChooserPanelEmbedModel{Name: "Embedded One"}
	seedObjects(t, item)

	listURL := baseURL + "/apps/embedapp/emb/"
	addURL := baseURL + "/apps/embedapp/emb/add/"

	t.Run("NoViewListBlocksAllListEmbedders", func(t *testing.T) {
		*tracker = permChooserEmbedTracker{}
		perms.Allowed = map[string]bool{"staff:access_admin": true}

		rec := env.Get(listURL)
		if !permChooserIsDeniedStatus(rec.Code) {
			t.Fatalf("expected denied status without staff:view_list, got %d", rec.Code)
		}
		if tracker.bulkActionsCalls != 0 || tracker.mutationURLCalls != 0 || tracker.headerActionsCalls != 0 || tracker.mixinsCalls != 0 {
			t.Errorf("list embedders executed despite missing staff:view_list: %+v", *tracker)
		}
	})

	t.Run("ViewListOnlySkipsMutationURLAndBlocksEmbedBulkAction", func(t *testing.T) {
		*tracker = permChooserEmbedTracker{}
		perms.Allowed = map[string]bool{
			"staff:access_admin": true,
			"staff:view_list":    true,
		}

		rec := env.Get(listURL)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s with view_list = %d, want 200: %s", listURL, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "embed_mutated=1") {
			t.Errorf("mutated Add URL rendered without staff:add permission")
		}
		if tracker.headerActionsCalls == 0 || tracker.mixinsCalls == 0 || tracker.bulkActionsCalls == 0 {
			t.Errorf("expected list embedders to run when view_list granted: %+v", *tracker)
		}
		if strings.Contains(rec.Body.String(), "Embed Bulk Op") {
			t.Errorf("embedder bulk action button rendered without staff:bulk_actions or custom:embed_bulk permission")
		}

		// POST attempting to execute the embedder-added bulk action without permissions MUST be blocked.
		_ = env.PostForm(listURL, url.Values{
			"list_action":      {"embed_bulk_op"},
			"list__row_select": {strconv.Itoa(item.ID)},
		})
		if tracker.bulkActionExecs != 0 {
			t.Errorf("embedder bulk action executed without permissions (execs=%d)", tracker.bulkActionExecs)
		}

		// Even with staff:bulk_actions, lacking custom:embed_bulk MUST still block execution.
		perms.Grant("staff:bulk_actions")
		_ = env.PostForm(listURL, url.Values{
			"list_action":      {"embed_bulk_op"},
			"list__row_select": {strconv.Itoa(item.ID)},
		})
		if tracker.bulkActionExecs != 0 {
			t.Errorf("embedder bulk action executed without custom:embed_bulk permission (execs=%d)", tracker.bulkActionExecs)
		}

		// Positive control: once custom:embed_bulk is also granted, button renders and POST executes the action.
		perms.Grant("custom:embed_bulk")
		recWithBulk := env.Get(listURL)
		if recWithBulk.Code != http.StatusOK {
			t.Fatalf("GET %s with bulk perms = %d, want 200: %s", listURL, recWithBulk.Code, recWithBulk.Body.String())
		}
		if !strings.Contains(recWithBulk.Body.String(), "Embed Bulk Op") {
			t.Errorf("expected embedder bulk action button when staff:bulk_actions and custom:embed_bulk are granted")
		}
		recExec := env.PostForm(listURL, url.Values{
			"list_action":      {"embed_bulk_op"},
			"list__row_select": {strconv.Itoa(item.ID)},
		})
		if recExec.Code != http.StatusSeeOther && recExec.Code != http.StatusFound && recExec.Code != http.StatusOK {
			t.Fatalf("POST %s with full bulk perms = %d, want 200/302/303: %s", listURL, recExec.Code, recExec.Body.String())
		}
		if tracker.bulkActionExecs != 1 {
			t.Errorf("expected embedder bulk action to execute once with staff:bulk_actions and custom:embed_bulk, got %d", tracker.bulkActionExecs)
		}
	})

	t.Run("ViewListAndAddRunsMutationURLEmbedder", func(t *testing.T) {
		*tracker = permChooserEmbedTracker{}
		perms.Allowed = map[string]bool{
			"staff:access_admin": true,
			"staff:view_list":    true,
			"staff:add":          true,
		}

		rec := env.Get(listURL)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", listURL, rec.Code)
		}
		if tracker.mutationURLCalls != 1 {
			t.Errorf("expected MutationURL embedder to run once with staff:add, got %d", tracker.mutationURLCalls)
		}
		if !strings.Contains(rec.Body.String(), "embed_mutated=1") {
			t.Errorf("expected mutated Add URL query param in list page HTML")
		}
	})

	t.Run("CreateViewInitialDataEmbedderGatedByAddPerm", func(t *testing.T) {
		*tracker = permChooserEmbedTracker{}
		perms.Allowed = map[string]bool{
			"staff:access_admin": true,
			"staff:view_list":    true,
		}

		recDenied := env.Get(addURL)
		if !permChooserIsDeniedStatus(recDenied.Code) {
			t.Fatalf("GET %s without staff:add = %d, want denied", addURL, recDenied.Code)
		}
		if tracker.initialDataCalls != 0 {
			t.Errorf("InitialData embedder ran despite missing staff:add (calls=%d)", tracker.initialDataCalls)
		}

		perms.Grant("staff:add")
		recAllowed := env.Get(addURL)
		if recAllowed.Code != http.StatusOK {
			t.Fatalf("GET %s with staff:add = %d, want 200: %s", addURL, recAllowed.Code, recAllowed.Body.String())
		}
		if tracker.initialDataCalls != 1 {
			t.Errorf("expected InitialData embedder to run once with staff:add, got %d", tracker.initialDataCalls)
		}
		if !strings.Contains(recAllowed.Body.String(), "embed-initial-name") {
			t.Errorf("expected InitialData embedder value in add form HTML")
		}
	})
}

// ─────────────────────────────────────────────────────────────────────────────
// 13. Compare Package & PanelComparison Field Scoping
// ─────────────────────────────────────────────────────────────────────────────

func TestPermChooserPanel_CompareAndPanelComparisonFieldScope(t *testing.T) {
	ctxBg := context.Background()

	oldParent := &permChooserParent{
		ID:          1,
		Title:       "Old Title",
		SecretNote:  "TOP_SECRET_OLD_VALUE",
		AuditJSON:   `{"secret":"old"}`,
		ReadOnlyTag: "ro-v1",
	}
	newParent := &permChooserParent{
		ID:          1,
		Title:       "New Title",
		SecretNote:  "TOP_SECRET_NEW_VALUE",
		AuditJSON:   `{"secret":"new"}`,
		ReadOnlyTag: "ro-v2",
	}

	// Only expose Title + read-only JSONDetailPanel + ModelFormPanel; omit SecretNote & ReadOnlyTag.
	panelSlice := []panels.Panel{
		panels.FieldPanel("Title"),
		panels.JSONDetailPanel{FieldName: "AuditJSON"},
		ModelPanel[*permChooserChild, modelforms.ModelForm[*permChooserChild]]("Children", &permChooserChild{}),
	}

	comp, err := panels.PanelComparison(ctxBg, panelSlice, oldParent, newParent)
	if err != nil {
		t.Fatalf("PanelComparison failed: %v", err)
	}
	if comp == nil {
		t.Fatal("expected non-nil Comparison for Title change")
	}

	changed, err := comp.HasChanged()
	if err != nil {
		t.Fatalf("HasChanged failed: %v", err)
	}
	if !changed {
		t.Error("expected HasChanged=true when Title changed")
	}

	diffHTML, err := comp.HTMLDiff()
	if err != nil {
		t.Fatalf("HTMLDiff failed: %v", err)
	}
	diffStr := string(diffHTML)
	if !strings.Contains(diffStr, "Old Title") || !strings.Contains(diffStr, "New Title") {
		t.Errorf("expected Title diff in HTMLDiff, got: %s", diffStr)
	}
	if strings.Contains(diffStr, "TOP_SECRET_OLD_VALUE") || strings.Contains(diffStr, "TOP_SECRET_NEW_VALUE") {
		t.Errorf("omitted SecretNote leaked into PanelComparison HTMLDiff: %s", diffStr)
	}
	if strings.Contains(diffStr, "ro-v1") || strings.Contains(diffStr, "ro-v2") {
		t.Errorf("omitted ReadOnlyTag leaked into PanelComparison HTMLDiff: %s", diffStr)
	}
	if strings.Contains(diffStr, `"secret":"old"`) || strings.Contains(diffStr, `"secret":"new"`) {
		t.Errorf("JSONDetailPanel (read-only) leaked into PanelComparison HTMLDiff: %s", diffStr)
	}

	// Explicitly verify JSONDetailPanel and ModelFormPanel return nil comparisons.
	if c, err := (panels.JSONDetailPanel{FieldName: "AuditJSON"}).Comparison(ctxBg, oldParent, newParent); err != nil || c != nil {
		t.Errorf("expected JSONDetailPanel.Comparison = (nil, nil), got (%v, %v)", c, err)
	}
	if c, err := ModelPanel[*permChooserChild, modelforms.ModelForm[*permChooserChild]]("Children", &permChooserChild{}).Comparison(ctxBg, oldParent, newParent); err != nil || c != nil {
		t.Errorf("expected ModelFormPanel.Comparison = (nil, nil), got (%v, %v)", c, err)
	}
}
