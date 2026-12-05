//go:build test
// +build test

package admin2

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Nigel2392/go-django/contrib/admin2/panels"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"github.com/Nigel2392/go-django/src/views"
)

// TestPanelModel implements GetAddPanels and GetEditPanels for panel auto-discovery tests.
type TestPanelModel struct {
	ID      int    `attrs:"primary;readonly"`
	Title   string `attrs:"label=Title"`
	Summary string `attrs:"label=Summary"`
	Body    string `attrs:"label=Body"`
}

func (m *TestPanelModel) String() string { return m.Title }

func (m *TestPanelModel) FieldDefs(c context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*TestPanelModel](c, m)
}

func (m *TestPanelModel) Save() (err error) {
	if m.ID == 0 {
		_, err = queries.GetQuerySet(m).ExplicitSave().Create(m)
	} else {
		_, err = queries.GetQuerySet(m).ExplicitSave().Update(m)
	}
	return err
}

func (m *TestPanelModel) GetAddPanels() []panels.Panel {
	return []panels.Panel{
		panels.FieldPanel("Title"),
		panels.FieldPanel("Summary"),
	}
}

func (m *TestPanelModel) GetEditPanels() []panels.Panel {
	return []panels.Panel{
		panels.FieldPanel("Title"),
		panels.FieldPanel("Body"),
	}
}

// TestFormDefinerModel implements FormDefiner[*TestFormDefinerModel].
type TestFormDefinerModel struct {
	ID   int    `attrs:"primary;readonly"`
	Code string `attrs:"label=Code"`
	Memo string `attrs:"label=Memo"`

	adminFormCalls int
}

func (m *TestFormDefinerModel) String() string { return m.Code }

func (m *TestFormDefinerModel) FieldDefs(c context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*TestFormDefinerModel](c, m)
}

func (m *TestFormDefinerModel) Save() (err error) {
	if m.ID == 0 {
		_, err = queries.GetQuerySet(m).ExplicitSave().Create(m)
	} else {
		_, err = queries.GetQuerySet(m).ExplicitSave().Update(m)
	}
	return err
}

func (m *TestFormDefinerModel) AdminForm(r *http.Request, adminSite *Admin, model Model) modelforms.ModelForm[*TestFormDefinerModel] {
	m.adminFormCalls++
	reqCtx := context.Background()
	if r != nil {
		reqCtx = r.Context()
	}
	f := modelforms.NewBaseModelForm(reqCtx, m)
	f.AddField("Code", fields.CharField(
		fields.Label(trans.S("Custom Definer Code")),
		fields.Required(true),
	))
	f.AddField("Memo", fields.CharField(
		fields.Label(trans.S("Definer Memo")),
		fields.Required(false),
	))
	return f
}

var _ FormDefiner[*TestFormDefinerModel] = (*TestFormDefinerModel)(nil)

// newTestFormCRUDConfig wires AdminCreateView & AdminEditView onto testCRUDModel[T].
func newTestFormCRUDConfig[T attrs.Definer](
	opts ModelOptions[T],
	createView AdminCreateView[T],
	editView AdminEditView[T],
) ModelConfig {
	opts.BindModel = func(_ *Admin, _ App, base *OptionsModel[T]) (Model, error) {
		return &testCRUDModel[T]{
			testListModel: &testListModel[T]{
				OptionsModel: base,
				View:         AdminListView[T]{},
			},
			CreateViewFn: func(a *Admin, mdl Model) CreateView {
				v := createView
				v.Admin = a
				v.Model = mdl.(CreateableModel)
				return v
			},
			EditViewFn: func(a *Admin, mdl Model) EditView {
				v := editView
				v.Admin = a
				v.Model = mdl.(EditableModel[T])
				return v
			},
		}, nil
	}
	return opts
}

// testCreateEditOnlyModel implements ONLY CreateableModel[T] and EditableModel[T] (NOT ListableModel / DeleteableModel).
type testCreateEditOnlyModel[T attrs.Definer] struct {
	*OptionsModel[T]
	createView AdminCreateView[T]
	editView   AdminEditView[T]
}

func (m *testCreateEditOnlyModel[T]) CreateView(a *Admin, mdl Model) CreateView {
	v := m.createView
	v.Admin = a
	v.Model = mdl.(CreateableModel)
	return v
}

func (m *testCreateEditOnlyModel[T]) EditView(a *Admin, mdl Model) EditView {
	v := m.editView
	v.Admin = a
	v.Model = mdl.(EditableModel[T])
	return v
}

func newTestCreateEditOnlyConfig[T attrs.Definer](
	opts ModelOptions[T],
	createView AdminCreateView[T],
	editView AdminEditView[T],
) ModelConfig {
	opts.BindModel = func(_ *Admin, _ App, base *OptionsModel[T]) (Model, error) {
		return &testCreateEditOnlyModel[T]{
			OptionsModel: base,
			createView:   createView,
			editView:     editView,
		}, nil
	}
	return opts
}

func TestAdminCreateViewGetPostSuccessAndHooks(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	var hookCalls int
	var hookAdmin *Admin
	var hookModel Model
	var hookInstance *TestItem

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
		withHookSetup(func() {
			HOOK_MODEL_ADD.RegisterHook(0, func(a *Admin, r *http.Request, m Model, inst attrs.Definer) {
				hookCalls++
				hookAdmin = a
				hookModel = m
				hookInstance, _ = inst.(*TestItem)
			})
		}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminCreateView[*TestItem]{},
				AdminEditView[*TestItem]{},
			),
			// Create/edit only (no ListableModel -> redirect falls back to home)
			newTestCreateEditOnlyConfig[*TestNote](
				ModelOptions[*TestNote]{
					Model:        &TestNote{},
					NameOverride: "note",
					Label:        trans.S("Note"),
					PluralLabel:  trans.S("Notes"),
				},
				AdminCreateView[*TestNote]{},
				AdminEditView[*TestNote]{},
			),
		),
	)

	addURL := baseURL + "/apps/catalog/item/add/"
	indexURL := baseURL + "/apps/catalog/item/"

	// 1. GET renders add form with expected inputs, Back link, title, and no /admin/ leaks.
	rec := env.Get(addURL)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200: %s", addURL, rec.Code, rec.Body.String())
	}
	assertNoAdminURLLeaks(t, rec.Body.String())

	doc := env.ParseHTML(rec)
	if title := strings.TrimSpace(doc.Find("title").Text()); !strings.Contains(title, "Add Item") {
		t.Errorf("expected title containing 'Add Item', got %q", title)
	}
	for _, fieldName := range []string{"Name", "Category", "Order", "Active"} {
		if doc.Find(fmt.Sprintf(`form.admin-form [name="%s"]`, fieldName)).Length() == 0 {
			t.Errorf("expected input for field %q in add form", fieldName)
		}
	}
	if doc.Find(`form.admin-form input[name="ID"][readonly]`).Length() == 0 {
		t.Error("expected readonly primary key ID input in add form")
	}
	backLink := doc.Find(`div.form-buttons a.button.warning`)
	if href, _ := backLink.Attr("href"); href != indexURL {
		t.Errorf("expected Back link %q, got %q", indexURL, href)
	}
	if txt := strings.TrimSpace(backLink.Text()); txt != "Back" {
		t.Errorf("expected Back text, got %q", txt)
	}

	// 2. GET with ?next=... sets BackURL / Cancel link.
	recNext := env.Get(addURL + "?next=/staff/custom-return/")
	if recNext.Code != http.StatusOK {
		t.Fatalf("GET with next = %d, want 200", recNext.Code)
	}
	docNext := env.ParseHTML(recNext)
	cancelLink := docNext.Find(`div.form-buttons a.button.warning`)
	if href, _ := cancelLink.Attr("href"); href != "/staff/custom-return/" {
		t.Errorf("expected Cancel link /staff/custom-return/, got %q", href)
	}
	if txt := strings.TrimSpace(cancelLink.Text()); txt != "Cancel" {
		t.Errorf("expected Cancel text, got %q", txt)
	}

	// 3. POST valid data creates record, fires HOOK_MODEL_ADD, redirects to indexURL.
	recPost := env.PostForm(addURL, url.Values{
		"Name":     {"Widget"},
		"Category": {"hardware"},
		"Order":    {"42"},
		"Active":   {"on"},
	})
	if recPost.Code != http.StatusSeeOther {
		t.Fatalf("POST %s = %d, want 303: %s", addURL, recPost.Code, recPost.Body.String())
	}
	if loc := recPost.Header().Get("Location"); loc != indexURL {
		t.Errorf("expected redirect Location %q, got %q", indexURL, loc)
	}

	rows, err := queries.GetQuerySet(&TestItem{}).All()
	if err != nil {
		t.Fatalf("query TestItem failed: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 TestItem in DB, got %d", len(rows))
	}
	created := rows[0].Object
	if created.Name != "Widget" || created.Category != "hardware" || created.Order != 42 || !created.Active {
		t.Errorf("unexpected created item: %+v", created)
	}
	if hookCalls != 1 || hookAdmin != env.Admin || hookModel == nil || hookModel.GetName() != "item" || hookInstance == nil || hookInstance.ID != created.ID {
		t.Errorf("HOOK_MODEL_ADD mismatch: calls=%d adminMatch=%v model=%v inst=%+v", hookCalls, hookAdmin == env.Admin, hookModel, hookInstance)
	}

	// 4. POST with ?next=... redirects to next URL.
	recPostNext := env.PostForm(addURL+"?next=/staff/after-create/", url.Values{
		"Name":     {"Second"},
		"Category": {"books"},
		"Order":    {"2"},
		"Active":   {"on"},
	})
	if recPostNext.Code != http.StatusSeeOther {
		t.Fatalf("POST with next = %d, want 303: %s", recPostNext.Code, recPostNext.Body.String())
	}
	if loc := recPostNext.Header().Get("Location"); loc != "/staff/after-create/" {
		t.Errorf("expected redirect to /staff/after-create/, got %q", loc)
	}

	// 5. Non-listable model (TestNote) renders cleanly and redirects to home (/staff/) after POST.
	noteAddURL := baseURL + "/apps/catalog/note/add/"
	recNoteGet := env.Get(noteAddURL)
	if recNoteGet.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200: %s", noteAddURL, recNoteGet.Code, recNoteGet.Body.String())
	}
	recNotePost := env.PostForm(noteAddURL, url.Values{
		"Title": {"Hello"},
		"Body":  {"World"},
	})
	if recNotePost.Code != http.StatusSeeOther {
		t.Fatalf("POST %s = %d, want 303: %s", noteAddURL, recNotePost.Code, recNotePost.Body.String())
	}
	if loc := recNotePost.Header().Get("Location"); loc != baseURL+"/" {
		t.Errorf("expected non-listable redirect to home %q, got %q", baseURL+"/", loc)
	}
}

func TestAdminCreateViewPermissions(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.Grant(adminName + ":access_admin")

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 2, Username: "editor", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
				AdminCreateView[*TestItem]{},
				AdminEditView[*TestItem]{},
			),
			newTestFormCRUDConfig[*TestNote](
				ModelOptions[*TestNote]{Model: &TestNote{}, NameOverride: "note"},
				AdminCreateView[*TestNote]{
					BaseAdminView: BaseAdminView[CreateableModel]{
						Permissions: []string{"custom:create_note"},
					},
				},
				AdminEditView[*TestNote]{},
			),
		),
	)

	itemAddURL := baseURL + "/apps/catalog/item/add/"
	noteAddURL := baseURL + "/apps/catalog/note/add/"

	// Denied without staff:add -> redirects to relogin; POST does NOT persist.
	recGet := env.Get(itemAddURL)
	if recGet.Code != http.StatusFound && recGet.Code != http.StatusSeeOther {
		t.Fatalf("expected redirect on denied GET, got %d", recGet.Code)
	}
	if loc := recGet.Header().Get("Location"); !strings.HasPrefix(loc, baseURL+"/relogin/") {
		t.Errorf("expected redirect to %s/relogin/, got %q", baseURL, loc)
	}

	recPost := env.PostForm(itemAddURL, url.Values{"Name": {"Blocked"}, "Order": {"1"}})
	if recPost.Code != http.StatusFound && recPost.Code != http.StatusSeeOther {
		t.Fatalf("expected redirect on denied POST, got %d", recPost.Code)
	}
	if cnt, _ := queries.GetQuerySet(&TestItem{}).Count(); cnt != 0 {
		t.Fatalf("expected 0 items persisted on denied POST, got %d", cnt)
	}

	// Grant staff:add -> item create allowed, note create still denied (needs custom:create_note).
	perms.Grant(adminName + ":add")
	if rec := env.Get(itemAddURL); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 after granting staff:add, got %d", rec.Code)
	}
	if rec := env.PostForm(itemAddURL, url.Values{"Name": {"Allowed"}, "Category": {"general"}, "Order": {"3"}, "Active": {"on"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 on permitted POST, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := env.Get(noteAddURL); rec.Code != http.StatusFound && rec.Code != http.StatusSeeOther {
		t.Fatalf("expected custom permission denial on note add, got %d", rec.Code)
	}

	// Grant custom:create_note -> note create allowed.
	perms.Grant("custom:create_note")
	if rec := env.Get(noteAddURL); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 after granting custom:create_note, got %d", rec.Code)
	}
}

func TestAdminCreateViewFieldsExcludeLabelsWidgetsPanelsAndDefaults(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}, &TestPanelModel{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			// 1. Fields + Labels + Widgets + Defaults
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item_fields"},
				AdminCreateView[*TestItem]{
					FieldsView: FieldsView{
						Fields: []string{"Name", "Category", "Order"},
						Labels: map[string]func(context.Context) string{
							"Name": trans.S("Product Title"),
						},
					},
					Widgets: map[string]widgets.Widget{
						"Category": widgets.NewTextarea(nil),
					},
					Defaults: func(r *http.Request, instance *TestItem, initial map[string]any) {
						initial["Category"] = "starter-cat"
						initial["Order"] = 7
					},
				},
				AdminEditView[*TestItem]{},
			),
			// 2. Exclude
			newTestFormCRUDConfig[*TestNote](
				ModelOptions[*TestNote]{Model: &TestNote{}, NameOverride: "note_exclude"},
				AdminCreateView[*TestNote]{
					FieldsView: FieldsView{
						Exclude: []string{"Body"},
					},
				},
				AdminEditView[*TestNote]{},
			),
			// 3. Explicit Panels
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item_panels"},
				AdminCreateView[*TestItem]{
					Panels: []panels.Panel{
						panels.RowPanel(
							panels.FieldPanel("Name"),
							panels.FieldPanel("Category"),
						),
					},
				},
				AdminEditView[*TestItem]{},
			),
			// 4. Model GetAddPanels auto-discovery
			newTestFormCRUDConfig[*TestPanelModel](
				ModelOptions[*TestPanelModel]{Model: &TestPanelModel{}, NameOverride: "panel_model"},
				AdminCreateView[*TestPanelModel]{},
				AdminEditView[*TestPanelModel]{},
			),
		),
	)

	// Check 1: Fields + Labels + Widgets + Defaults
	rec1 := env.Get(baseURL + "/apps/catalog/item_fields/add/")
	if rec1.Code != http.StatusOK {
		t.Fatalf("GET item_fields/add/ = %d: %s", rec1.Code, rec1.Body.String())
	}
	doc1 := env.ParseHTML(rec1)
	if doc1.Find(`form.admin-form [name="Active"]`).Length() != 0 {
		t.Error("did not expect excluded field Active when Fields=[Name,Category,Order]")
	}
	if !strings.Contains(doc1.Find("form.admin-form").Text(), "Product Title") {
		t.Error("expected custom label 'Product Title'")
	}
	catArea := doc1.Find(`form.admin-form textarea[name="Category"]`)
	if catArea.Length() == 0 {
		t.Error("expected custom textarea widget for Category")
	}
	if strings.TrimSpace(catArea.Text()) != "starter-cat" {
		t.Errorf("expected default Category 'starter-cat', got %q", catArea.Text())
	}
	if orderVal, _ := doc1.Find(`form.admin-form input[name="Order"]`).Attr("value"); orderVal != "7" {
		t.Errorf("expected default Order '7', got %q", orderVal)
	}

	// Check 2: Exclude
	rec2 := env.Get(baseURL + "/apps/catalog/note_exclude/add/")
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET note_exclude/add/ = %d: %s", rec2.Code, rec2.Body.String())
	}
	doc2 := env.ParseHTML(rec2)
	if doc2.Find(`form.admin-form [name="Title"]`).Length() == 0 {
		t.Error("expected Title input in note_exclude form")
	}
	if doc2.Find(`form.admin-form [name="Body"]`).Length() != 0 {
		t.Error("did not expect excluded Body input in note_exclude form")
	}

	// Check 3: Explicit Panels
	rec3 := env.Get(baseURL + "/apps/catalog/item_panels/add/")
	if rec3.Code != http.StatusOK {
		t.Fatalf("GET item_panels/add/ = %d: %s", rec3.Code, rec3.Body.String())
	}
	doc3 := env.ParseHTML(rec3)
	if doc3.Find(`form.admin-form [name="Name"]`).Length() == 0 || doc3.Find(`form.admin-form [name="Category"]`).Length() == 0 {
		t.Error("expected Name and Category from explicit Panels")
	}
	if doc3.Find(`form.admin-form [name="Order"]`).Length() != 0 || doc3.Find(`form.admin-form [name="Active"]`).Length() != 0 {
		t.Error("did not expect Order or Active outside explicit Panels")
	}

	// Check 4: Model GetAddPanels()
	rec4 := env.Get(baseURL + "/apps/catalog/panel_model/add/")
	if rec4.Code != http.StatusOK {
		t.Fatalf("GET panel_model/add/ = %d: %s", rec4.Code, rec4.Body.String())
	}
	doc4 := env.ParseHTML(rec4)
	if doc4.Find(`form.admin-form [name="Title"]`).Length() == 0 || doc4.Find(`form.admin-form [name="Summary"]`).Length() == 0 {
		t.Error("expected Title and Summary from GetAddPanels()")
	}
	if doc4.Find(`form.admin-form [name="Body"]`).Length() != 0 {
		t.Error("did not expect Body (not in GetAddPanels())")
	}
}

func TestAdminCreateViewValidationFormDefinerGetFormFormInitSaveInstanceAndCallbacks(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	var (
		addHookCount     int
		formInitCalled   bool
		getFormCalled    bool
		saveErr          error
		saveCalled       int
		changeCtxCalled  bool
		onSuccessHandled bool
	)

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}, &TestFormDefinerModel{}),
		withHookSetup(func() {
			HOOK_MODEL_ADD.RegisterHook(0, func(_ *Admin, _ *http.Request, _ Model, _ attrs.Definer) {
				addHookCount++
			})
		}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			// 1. FormInit + SaveInstance + ChangeContext + OnSuccess
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
				AdminCreateView[*TestItem]{
					FormInit: func(instance *TestItem, form modelforms.ModelForm[*TestItem]) {
						formInitCalled = true
						form.SetValidators(func(_ forms.Form, cleaned map[string]any) []error {
							if s, _ := cleaned["Name"].(string); s == "forbidden" {
								return []error{stderrors.New("name is forbidden")}
							}
							return nil
						})
					},
					SaveInstance: func(c context.Context, instance *TestItem) error {
						saveCalled++
						if saveErr != nil {
							return saveErr
						}
						return instance.Save()
					},
					ChangeContext: func(r *http.Request, instance *TestItem, context ctx.Context) (ctx.Context, error) {
						changeCtxCalled = true
						return context, nil
					},
					OnSuccess: func(w http.ResponseWriter, r *http.Request, instance *TestItem, form *panels.PanelForm[modelforms.ModelForm[*TestItem], *TestItem]) bool {
						if !onSuccessHandled {
							return false
						}
						w.WriteHeader(http.StatusCreated)
						_, _ = fmt.Fprintf(w, "created:%d:%s", instance.ID, instance.Name)
						return true
					},
				},
				AdminEditView[*TestItem]{},
			),
			// 2. GetForm override
			newTestFormCRUDConfig[*TestNote](
				ModelOptions[*TestNote]{Model: &TestNote{}, NameOverride: "note"},
				AdminCreateView[*TestNote]{
					GetForm: func(r *http.Request, instance *TestNote, fieldNames []string) modelforms.ModelForm[*TestNote] {
						getFormCalled = true
						f := modelforms.NewBaseModelForm(r.Context(), instance)
						f.AddField("Title", fields.CharField(
							fields.Label(trans.S("GetForm Custom Title")),
							fields.Required(true),
						))
						f.SetFields("Title")
						return f
					},
				},
				AdminEditView[*TestNote]{},
			),
			// 3. FormDefiner model
			newTestFormCRUDConfig[*TestFormDefinerModel](
				ModelOptions[*TestFormDefinerModel]{Model: &TestFormDefinerModel{}, NameOverride: "definer"},
				AdminCreateView[*TestFormDefinerModel]{},
				AdminEditView[*TestFormDefinerModel]{},
			),
		),
	)

	itemAddURL := baseURL + "/apps/catalog/item/add/"

	// Validation failure (FormInit custom validator) -> 200 with error list, no save, no hook.
	recInvalid := env.PostForm(itemAddURL, url.Values{
		"Name":     {"forbidden"},
		"Category": {"tools"},
		"Order":    {"1"},
		"Active":   {"on"},
	})
	if recInvalid.Code != http.StatusOK {
		t.Fatalf("expected 200 on validation failure, got %d", recInvalid.Code)
	}
	if !formInitCalled || !changeCtxCalled {
		t.Fatalf("expected FormInit (%v) and ChangeContext (%v) to run", formInitCalled, changeCtxCalled)
	}
	if !strings.Contains(recInvalid.Body.String(), "name is forbidden") {
		t.Errorf("expected validation error message in HTML:\n%s", recInvalid.Body.String())
	}
	if saveCalled != 0 || addHookCount != 0 {
		t.Errorf("expected 0 saves (%d) and 0 hooks (%d) on invalid form", saveCalled, addHookCount)
	}

	// Field-level required validation failure -> 200 with error-unpack message, no save.
	recEmpty := env.PostForm(itemAddURL, url.Values{
		"Name":     {""},
		"Category": {"tools"},
		"Order":    {"1"},
		"Active":   {"on"},
	})
	if recEmpty.Code != http.StatusOK || !strings.Contains(recEmpty.Body.String(), "error-list") {
		t.Fatalf("expected 200 with error-list on empty required field, got %d", recEmpty.Code)
	}
	if saveCalled != 0 || addHookCount != 0 {
		t.Errorf("expected 0 saves (%d) and 0 hooks (%d) on empty required field", saveCalled, addHookCount)
	}

	// SaveInstance error -> 200 with form error, hook NOT fired.
	saveErr = stderrors.New("simulated persistence failure")
	recSaveErr := env.PostForm(itemAddURL, url.Values{
		"Name":     {"ValidName"},
		"Category": {"tools"},
		"Order":    {"5"},
		"Active":   {"on"},
	})
	if recSaveErr.Code != http.StatusOK {
		t.Fatalf("expected 200 when SaveInstance fails, got %d", recSaveErr.Code)
	}
	if !strings.Contains(recSaveErr.Body.String(), "simulated persistence failure") {
		t.Errorf("expected SaveInstance error in HTML:\n%s", recSaveErr.Body.String())
	}
	if saveCalled != 1 || addHookCount != 0 {
		t.Errorf("expected 1 save attempt (%d) and 0 hooks (%d)", saveCalled, addHookCount)
	}

	// SaveInstance succeeds + OnSuccess takes over response.
	saveErr = nil
	onSuccessHandled = true
	recOK := env.PostForm(itemAddURL, url.Values{
		"Name":     {"CustomHandled"},
		"Category": {"tools"},
		"Order":    {"8"},
		"Active":   {"on"},
	})
	if recOK.Code != http.StatusCreated {
		t.Fatalf("expected 201 from OnSuccess, got %d: %s", recOK.Code, recOK.Body.String())
	}
	if !strings.Contains(recOK.Body.String(), "CustomHandled") {
		t.Errorf("unexpected OnSuccess body: %q", recOK.Body.String())
	}
	if addHookCount != 1 {
		t.Errorf("expected HOOK_MODEL_ADD count=1, got %d", addHookCount)
	}

	// GetForm override
	recNote := env.Get(baseURL + "/apps/catalog/note/add/")
	if recNote.Code != http.StatusOK {
		t.Fatalf("GET note/add/ = %d: %s", recNote.Code, recNote.Body.String())
	}
	if !getFormCalled {
		t.Error("expected GetForm callback to be called")
	}
	if !strings.Contains(recNote.Body.String(), "GetForm Custom Title") {
		t.Error("expected GetForm custom field label in rendered HTML")
	}

	// FormDefiner model
	defAddURL := baseURL + "/apps/catalog/definer/add/"
	recDefGet := env.Get(defAddURL)
	if recDefGet.Code != http.StatusOK {
		t.Fatalf("GET definer/add/ = %d: %s", recDefGet.Code, recDefGet.Body.String())
	}
	if !strings.Contains(recDefGet.Body.String(), "Custom Definer Code") {
		t.Error("expected FormDefiner.AdminForm custom label in rendered HTML")
	}
	recDefPost := env.PostForm(defAddURL, url.Values{
		"Code": {"ABC-123"},
		"Memo": {"from definer"},
	})
	if recDefPost.Code != http.StatusSeeOther {
		t.Fatalf("POST definer/add/ = %d, want 303: %s", recDefPost.Code, recDefPost.Body.String())
	}
	defRows, err := queries.GetQuerySet(&TestFormDefinerModel{}).All()
	if err != nil || len(defRows) != 1 || defRows[0].Object.Code != "ABC-123" || defRows[0].Object.Memo != "from definer" {
		t.Fatalf("unexpected FormDefiner DB rows: %v (err=%v)", defRows, err)
	}
}

func TestAdminEditViewGetPostSuccessDeleteLinkAndHooks(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	var (
		editHookCalls int
		editHookModel Model
		editHookInst  *TestItem
	)

	perms := newMockPermissionTester(true)
	perms.AllowAdmin = false

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "editor", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
		withHookSetup(func() {
			HOOK_MODEL_EDIT.RegisterHook(0, func(a *Admin, r *http.Request, m Model, inst attrs.Definer) {
				editHookCalls++
				editHookModel = m
				editHookInst, _ = inst.(*TestItem)
			})
		}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminCreateView[*TestItem]{},
				AdminEditView[*TestItem]{},
			),
			newTestCreateEditOnlyConfig[*TestNote](
				ModelOptions[*TestNote]{
					Model:        &TestNote{},
					NameOverride: "note",
					Label:        trans.S("Note"),
					PluralLabel:  trans.S("Notes"),
				},
				AdminCreateView[*TestNote]{},
				AdminEditView[*TestNote]{},
			),
		),
	)

	item := &TestItem{Name: "Original", Category: "books", Order: 3, Active: true}
	note := &TestNote{Title: "Old Title", Body: "Old Body"}
	seedObjects(t, item, note)

	editURL := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", baseURL, item.ID)
	indexURL := baseURL + "/apps/catalog/item/"
	deleteURL := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", baseURL, item.ID)

	// 1. GET renders pre-populated form + Back link + Delete link, no /admin/ leaks.
	rec := env.Get(editURL)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200: %s", editURL, rec.Code, rec.Body.String())
	}
	assertNoAdminURLLeaks(t, rec.Body.String())

	doc := env.ParseHTML(rec)
	if title := strings.TrimSpace(doc.Find("title").Text()); !strings.Contains(title, "Edit Item") {
		t.Errorf("expected title containing 'Edit Item', got %q", title)
	}
	if v, _ := doc.Find(`form.admin-form input[name="Name"]`).Attr("value"); v != "Original" {
		t.Errorf("expected Name='Original', got %q", v)
	}
	if v, _ := doc.Find(`form.admin-form input[name="Category"]`).Attr("value"); v != "books" {
		t.Errorf("expected Category='books', got %q", v)
	}
	if v, _ := doc.Find(`form.admin-form input[name="Order"]`).Attr("value"); v != "3" {
		t.Errorf("expected Order='3', got %q", v)
	}
	if _, checked := doc.Find(`form.admin-form input[name="Active"]`).Attr("checked"); !checked {
		t.Error("expected Active checkbox to be checked")
	}
	if href, _ := doc.Find(`div.form-buttons a.button.warning`).Attr("href"); href != indexURL {
		t.Errorf("expected Back link %q, got %q", indexURL, href)
	}
	if href, _ := doc.Find(`div.form-buttons a.button.danger`).Attr("href"); href != deleteURL {
		t.Errorf("expected Delete link %q, got %q", deleteURL, href)
	}

	// 2. Delete button hidden when staff:delete permission is denied.
	perms.Deny(adminName + ":delete")
	recNoDel := env.Get(editURL)
	if recNoDel.Code != http.StatusOK {
		t.Fatalf("GET without delete perm = %d", recNoDel.Code)
	}
	if env.ParseHTML(recNoDel).Find(`div.form-buttons a.button.danger`).Length() != 0 {
		t.Error("expected Delete link to be hidden when staff:delete permission denied")
	}
	perms.Grant(adminName + ":delete")

	// 3. GET with ?next=... renders Cancel link.
	recNext := env.Get(editURL + "?next=/staff/custom-cancel/")
	if href, _ := env.ParseHTML(recNext).Find(`div.form-buttons a.button.warning`).Attr("href"); href != "/staff/custom-cancel/" {
		t.Errorf("expected Cancel link /staff/custom-cancel/, got %q", href)
	}

	// 4. POST updates record in SQLite, fires HOOK_MODEL_EDIT, redirects to indexURL.
	recPost := env.PostForm(editURL, url.Values{
		"Name":     {"Updated"},
		"Category": {"music"},
		"Order":    {"9"},
		"Active":   {"on"},
	})
	if recPost.Code != http.StatusSeeOther {
		t.Fatalf("POST %s = %d, want 303: %s", editURL, recPost.Code, recPost.Body.String())
	}
	if loc := recPost.Header().Get("Location"); loc != indexURL {
		t.Errorf("expected redirect Location %q, got %q", indexURL, loc)
	}

	reloaded, err := queries.GetQuerySet(&TestItem{}).Filter("ID", item.ID).Get()
	if err != nil {
		t.Fatalf("reload item failed: %v", err)
	}
	if reloaded.Object.Name != "Updated" || reloaded.Object.Category != "music" || reloaded.Object.Order != 9 || !reloaded.Object.Active {
		t.Errorf("unexpected updated item: %+v", reloaded.Object)
	}
	if editHookCalls != 1 || editHookModel == nil || editHookModel.GetName() != "item" || editHookInst == nil || editHookInst.Name != "Updated" {
		t.Errorf("HOOK_MODEL_EDIT mismatch: calls=%d model=%v inst=%+v", editHookCalls, editHookModel, editHookInst)
	}

	// 5. POST with next param redirects to next.
	recPostNext := env.PostForm(editURL+"?next=/staff/after-edit/", url.Values{
		"Name":     {"UpdatedAgain"},
		"Category": {"music"},
		"Order":    {"10"},
		"Active":   {"on"},
	})
	if recPostNext.Code != http.StatusSeeOther || recPostNext.Header().Get("Location") != "/staff/after-edit/" {
		t.Fatalf("expected 303 to /staff/after-edit/, got %d (%q)", recPostNext.Code, recPostNext.Header().Get("Location"))
	}

	// 6. Non-listable edit-only model redirects to home (/staff/).
	noteEditURL := fmt.Sprintf("%s/apps/catalog/note/edit/%d/", baseURL, note.ID)
	recNotePost := env.PostForm(noteEditURL, url.Values{
		"Title": {"New Title"},
		"Body":  {"New Body"},
	})
	if recNotePost.Code != http.StatusSeeOther || recNotePost.Header().Get("Location") != baseURL+"/" {
		t.Fatalf("expected 303 to home %q, got %d (%q)", baseURL+"/", recNotePost.Code, recNotePost.Header().Get("Location"))
	}
}

func TestAdminEditViewObjectLevelPermissions(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	var allowedID int
	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.CheckFunc = func(r *http.Request, obj any, checkPerms ...string) bool {
		for _, p := range checkPerms {
			if p == adminName+":access_admin" {
				return true
			}
			if p == adminName+":edit" || p == "custom:edit_note" {
				if item, ok := obj.(*TestItem); ok {
					return item.ID == allowedID
				}
				if _, ok := obj.(*TestNote); ok {
					return p == "custom:edit_note"
				}
			}
		}
		return false
	}

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 5, Username: "scoped", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
				AdminCreateView[*TestItem]{},
				AdminEditView[*TestItem]{},
			),
			newTestFormCRUDConfig[*TestNote](
				ModelOptions[*TestNote]{Model: &TestNote{}, NameOverride: "note"},
				AdminCreateView[*TestNote]{},
				AdminEditView[*TestNote]{
					BaseAdminView: BaseAdminView[EditableModel[*TestNote]]{
						Permissions: []string{"custom:edit_note"},
					},
				},
			),
		),
	)

	itemAllowed := &TestItem{Name: "CanEdit", Category: "ok", Order: 1}
	itemForbidden := &TestItem{Name: "NoEdit", Category: "locked", Order: 2}
	note := &TestNote{Title: "CustomPermNote", Body: "body"}
	seedObjects(t, itemAllowed, itemForbidden, note)
	allowedID = itemAllowed.ID

	// Allowed object -> GET 200, POST 303
	allowedURL := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", baseURL, itemAllowed.ID)
	if rec := env.Get(allowedURL); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for allowed item, got %d", rec.Code)
	}
	if rec := env.PostForm(allowedURL, url.Values{"Name": {"EditedOK"}, "Category": {"ok"}, "Order": {"1"}, "Active": {"on"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 for allowed item POST, got %d", rec.Code)
	}

	// Forbidden object -> GET & POST redirect to relogin; DB row untouched.
	forbiddenURL := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", baseURL, itemForbidden.ID)
	recForbGet := env.Get(forbiddenURL)
	if recForbGet.Code != http.StatusFound && recForbGet.Code != http.StatusSeeOther {
		t.Fatalf("expected redirect for forbidden item GET, got %d", recForbGet.Code)
	}
	if loc := recForbGet.Header().Get("Location"); !strings.HasPrefix(loc, baseURL+"/relogin/") {
		t.Errorf("expected relogin redirect, got %q", loc)
	}

	recForbPost := env.PostForm(forbiddenURL, url.Values{"Name": {"Hacked"}, "Category": {"locked"}, "Order": {"2"}})
	if recForbPost.Code != http.StatusFound && recForbPost.Code != http.StatusSeeOther {
		t.Fatalf("expected redirect for forbidden item POST, got %d", recForbPost.Code)
	}
	reloaded, err := queries.GetQuerySet(&TestItem{}).Filter("ID", itemForbidden.ID).Get()
	if err != nil {
		t.Fatalf("reload forbidden item failed: %v", err)
	}
	if reloaded.Object.Name != "NoEdit" {
		t.Errorf("forbidden item was mutated: got Name=%q, want 'NoEdit'", reloaded.Object.Name)
	}

	// Custom Permissions slice on AdminEditView
	noteURL := fmt.Sprintf("%s/apps/catalog/note/edit/%d/", baseURL, note.ID)
	if rec := env.Get(noteURL); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for note with custom:edit_note perm, got %d", rec.Code)
	}
}

func TestAdminEditViewMissingNonexistentIDAndCustomGetInstance(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	var customGetErr error
	var customInstance *TestNote

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
				AdminCreateView[*TestItem]{},
				AdminEditView[*TestItem]{},
			),
			newTestFormCRUDConfig[*TestNote](
				ModelOptions[*TestNote]{Model: &TestNote{}, NameOverride: "note"},
				AdminCreateView[*TestNote]{},
				AdminEditView[*TestNote]{
					GetInstance: func(r *http.Request, adminSite *Admin, model EditableModel[*TestNote], id string) (*TestNote, error) {
						if customGetErr != nil {
							return nil, customGetErr
						}
						return customInstance, nil
					},
				},
			),
		),
	)

	// 1. Nonexistent model_id -> 404 Not Found.
	rec404 := env.Get(baseURL + "/apps/catalog/item/edit/999999/")
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for nonexistent model_id, got %d: %s", rec404.Code, rec404.Body.String())
	}

	// 1b. Invalid non-numeric model_id -> 400 Bad Request.
	rec400Invalid := env.Get(baseURL + "/apps/catalog/item/edit/not-an-id/")
	if rec400Invalid.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid model_id 'not-an-id', got %d: %s", rec400Invalid.Code, rec400Invalid.Body.String())
	}

	// 2. Missing model_id (direct invocation without route var) -> clean 400 Bad Request via HandleError.
	itemDef := env.Admin.FindDefinition(&TestItem{}).(EditableModel[*TestItem])
	directEditView := AdminEditView[*TestItem]{
		BaseAdminView: BaseAdminView[EditableModel[*TestItem]]{
			Admin: env.Admin,
			Model: itemDef,
		},
	}
	reqNoID := httptest.NewRequest(http.MethodGet, baseURL+"/apps/catalog/item/edit/", nil)
	recNoID := httptest.NewRecorder()
	var panicked any
	func() {
		defer func() {
			panicked = recover()
		}()
		views.Serve(directEditView).ServeHTTP(recNoID, reqNoID)
	}()
	if panicked == nil {
		t.Fatal("expected except.Fail(400) panic when model_id is missing")
	}
	errPanicked, ok := panicked.(error)
	serverErr := except.GetServerError(errPanicked)
	if !ok || serverErr == nil || serverErr.StatusCode() != http.StatusBadRequest {
		t.Fatalf("expected ServerError 400 on missing model_id, got %T (%v)", panicked, panicked)
	}

	// 3. Custom GetInstance returning an instance -> renders custom instance.
	customInstance = &TestNote{ID: 77, Title: "Injected Note", Body: "Injected Body"}
	recCustom := env.Get(baseURL + "/apps/catalog/note/edit/77/")
	if recCustom.Code != http.StatusOK {
		t.Fatalf("GET custom GetInstance = %d: %s", recCustom.Code, recCustom.Body.String())
	}
	if v, _ := env.ParseHTML(recCustom).Find(`form.admin-form input[name="Title"]`).Attr("value"); v != "Injected Note" {
		t.Errorf("expected injected Title 'Injected Note', got %q", v)
	}

	// 4. Custom GetInstance returning nil -> 404 Not Found.
	customInstance = nil
	recNil := env.Get(baseURL + "/apps/catalog/note/edit/77/")
	if recNil.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when GetInstance returns nil, got %d", recNil.Code)
	}

	// 5. Custom GetInstance returning except.RaiseForbidden -> 403 Forbidden (passthrough).
	customGetErr = except.RaiseForbidden("custom forbidden")
	rec403 := env.Get(baseURL + "/apps/catalog/note/edit/77/")
	if rec403.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when GetInstance returns RaiseForbidden, got %d: %s", rec403.Code, rec403.Body.String())
	}

	// 6. Custom GetInstance returning arbitrary error -> 500 Internal Server Error.
	customGetErr = stderrors.New("db offline")
	recErr := env.Get(baseURL + "/apps/catalog/note/edit/77/")
	if recErr.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when GetInstance returns error, got %d", recErr.Code)
	}

	// 7. Missing Admin/Model guards return clean 500 ServerError (not nil-deref panic),
	// and Admin==nil falls back to AdminFromContext.
	for name, vw := range map[string]views.BindableView{
		"create_missing_admin_model": AdminCreateView[*TestItem]{},
		"edit_missing_admin_model":   AdminEditView[*TestItem]{},
	} {
		req := httptest.NewRequest(http.MethodGet, baseURL+"/apps/catalog/item/", nil)
		_, bindErr := vw.Bind(httptest.NewRecorder(), req)
		sErr := except.GetServerError(bindErr)
		if sErr == nil || sErr.StatusCode() != http.StatusInternalServerError {
			t.Fatalf("%s: expected 500 ServerError, got %v", name, bindErr)
		}
	}

	// Admin==nil falls back to AdminFromContext on both Bind and ModelForm.
	itemCreateDef := env.Admin.FindDefinition(&TestItem{}).(CreateableModel)
	ctxReq := httptest.NewRequest(http.MethodGet, baseURL+"/apps/catalog/item/add/", nil)
	ctxReq = ctxReq.WithContext(contextWith(ctxReq.Context(), contextKeyAdmin, env.Admin))
	createFromCtx := AdminCreateView[*TestItem]{
		BaseAdminView: BaseAdminView[CreateableModel]{Model: itemCreateDef},
	}
	if _, err := createFromCtx.Bind(httptest.NewRecorder(), ctxReq); err != nil {
		t.Fatalf("expected CreateView.Bind with AdminFromContext to succeed, got %v", err)
	}
	mf := createFromCtx.ModelForm(ctxReq, &TestItem{})
	if AdminFromContext(mf.Context()) != env.Admin {
		t.Error("expected ModelForm with Admin==nil to resolve AdminFromContext")
	}
}

func TestAdminEditViewGetEditPanelsValidationAndModelFormView(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	var editHookCalls int

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestPanelModel{}, &TestItem{}),
		withHookSetup(func() {
			HOOK_MODEL_EDIT.RegisterHook(0, func(_ *Admin, _ *http.Request, _ Model, _ attrs.Definer) {
				editHookCalls++
			})
		}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			newTestFormCRUDConfig[*TestPanelModel](
				ModelOptions[*TestPanelModel]{Model: &TestPanelModel{}, NameOverride: "panel_model"},
				AdminCreateView[*TestPanelModel]{},
				AdminEditView[*TestPanelModel]{
					FormInit: func(instance *TestPanelModel, form modelforms.ModelForm[*TestPanelModel]) {
						form.SetValidators(func(_ forms.Form, cleaned map[string]any) []error {
							if s, _ := cleaned["Title"].(string); s == "bad-title" {
								return []error{stderrors.New("title is not allowed")}
							}
							return nil
						})
					},
				},
			),
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
				AdminCreateView[*TestItem]{
					FieldsView: FieldsView{
						Labels: map[string]func(context.Context) string{
							"Name": trans.S("Create Item Label"),
						},
					},
					Panels: []panels.Panel{panels.FieldPanel("Name")},
				},
				AdminEditView[*TestItem]{
					FieldsView: FieldsView{
						Labels: map[string]func(context.Context) string{
							"Name": trans.S("Edit Item Label"),
						},
					},
					Panels: []panels.Panel{panels.FieldPanel("Name"), panels.FieldPanel("Category")},
				},
			),
		),
	)

	pm := &TestPanelModel{Title: "Hello", Summary: "Short", Body: "Full text"}
	seedObjects(t, pm)

	// 1. Edit view uses GetEditPanels() -> Title & Body present, Summary absent.
	pmEditURL := fmt.Sprintf("%s/apps/catalog/panel_model/edit/%d/", baseURL, pm.ID)
	rec := env.Get(pmEditURL)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", pmEditURL, rec.Code, rec.Body.String())
	}
	doc := env.ParseHTML(rec)
	if doc.Find(`form.admin-form [name="Title"]`).Length() == 0 || doc.Find(`form.admin-form [name="Body"]`).Length() == 0 {
		t.Error("expected Title and Body from GetEditPanels()")
	}
	if doc.Find(`form.admin-form [name="Summary"]`).Length() != 0 {
		t.Error("did not expect Summary (not in GetEditPanels())")
	}

	// 2. Validation error on edit POST re-renders form, leaves DB unchanged, does NOT fire HOOK_MODEL_EDIT.
	recInvalid := env.PostForm(pmEditURL, url.Values{"Title": {"bad-title"}, "Body": {"Changed"}})
	if recInvalid.Code != http.StatusOK {
		t.Fatalf("expected 200 on invalid edit POST, got %d", recInvalid.Code)
	}
	if !strings.Contains(recInvalid.Body.String(), "title is not allowed") {
		t.Errorf("expected validation error in HTML:\n%s", recInvalid.Body.String())
	}
	if editHookCalls != 0 {
		t.Errorf("expected 0 HOOK_MODEL_EDIT calls on invalid edit POST, got %d", editHookCalls)
	}
	reloadedPM, err := queries.GetQuerySet(&TestPanelModel{}).Filter("ID", pm.ID).Get()
	if err != nil || reloadedPM.Object.Title != "Hello" || reloadedPM.Object.Body != "Full text" {
		t.Fatalf("DB unexpectedly changed after invalid edit POST: %+v (err=%v)", reloadedPM, err)
	}

	// 3. ModelFormView[T] contract check (used by contrib/admin2/panels.ModelFormPanel).
	itemDef := env.Admin.FindDefinition(&TestItem{})
	createView := itemDef.(CreateableModel).CreateView(env.Admin, itemDef)
	editView := itemDef.(EditableModel[*TestItem]).EditView(env.Admin, itemDef)

	createFV, ok := createView.(ModelFormView[*TestItem])
	if !ok {
		t.Fatalf("CreateView %T does not implement ModelFormView[*TestItem]", createView)
	}
	editFV, ok := editView.(ModelFormView[*TestItem])
	if !ok {
		t.Fatalf("EditView %T does not implement ModelFormView[*TestItem]", editView)
	}

	// Works even with nil *http.Request and custom field override!
	cf := createFV.ModelForm(nil, &TestItem{}, "Name")
	cf.Load()
	if AdminFromContext(cf.Context()) != env.Admin {
		t.Error("expected AdminFromContext to be populated on form context from ModelFormView.ModelForm")
	}
	if fld, ok := cf.Field("Name"); !ok || fld.Label(context.Background()) != "Create Item Label" {
		t.Errorf("expected Name field with 'Create Item Label', got ok=%v fld=%v", ok, fld)
	}
	if _, ok := cf.Field("Category"); ok {
		t.Error("did not expect Category field when override fields=['Name']")
	}
	if panels := createFV.GetPanels(&TestItem{}); len(panels) != 1 {
		t.Errorf("expected 1 create panel, got %d", len(panels))
	}

	ef := editFV.ModelForm(nil, &TestItem{Name: "Existing", Category: "c"}, "Name", "Category")
	ef.Load()
	if fld, ok := ef.Field("Name"); !ok || fld.Label(context.Background()) != "Edit Item Label" {
		t.Errorf("expected Name field with 'Edit Item Label', got ok=%v fld=%v", ok, fld)
	}
	if panels := editFV.GetPanels(&TestItem{}); len(panels) != 2 {
		t.Errorf("expected 2 edit panels, got %d", len(panels))
	}

	// GetAddPanels / GetEditPanels via ModelFormView.GetPanels
	pmDef := env.Admin.FindDefinition(&TestPanelModel{})
	pmCreateFV := pmDef.(CreateableModel).CreateView(env.Admin, pmDef).(ModelFormView[*TestPanelModel])
	pmEditFV := pmDef.(EditableModel[*TestPanelModel]).EditView(env.Admin, pmDef).(ModelFormView[*TestPanelModel])
	if got := pmCreateFV.GetPanels(&TestPanelModel{}); len(got) != 2 {
		t.Errorf("expected 2 panels from GetAddPanels, got %d", len(got))
	}
	if got := pmEditFV.GetPanels(&TestPanelModel{}); len(got) != 2 {
		t.Errorf("expected 2 panels from GetEditPanels, got %d", len(got))
	}
}

func TestAdminCreateEditTemplateOverrideNewInstanceAndEditOptions(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	customFS := fstest.MapFS{
		"admin2/custom_create.tmpl": &fstest.MapFile{
			Data: []byte(`{{ template "base" . }}{{ define "content" }}<div id="custom-create">{{ .Get "extra_marker" }}|{{ (.Get "instance").Name }}</div>{{ end }}`),
		},
		"admin2/custom_edit.tmpl": &fstest.MapFile{
			Data: []byte(`{{ template "base" . }}{{ define "content" }}<div id="custom-edit">{{ .Get "extra_marker" }}|{{ (.Get "instance").Title }}</div>{{ end }}`),
		},
	}

	var editSaveCalled int
	var editOnSuccessCalled bool

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withAdminConfig(Config{
			Dependencies: []string{"messages"},
			HomeView:     HomeView,
			SearchView:   SearchView,
			Authenticate: newMockFormAuth(),
			Templates: &tpl.Config{
				FS: customFS,
				Matches: func(p string) bool {
					return p == "admin2/custom_create.tmpl" || p == "admin2/custom_edit.tmpl"
				},
			},
		}),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}, &TestFormDefinerModel{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			newTestFormCRUDConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
				AdminCreateView[*TestItem]{
					TemplateName: "admin2/custom_create.tmpl",
					NewInstance: func(r *http.Request, adminSite *Admin, model CreateableModel) *TestItem {
						return &TestItem{Name: "PreSeeded"}
					},
					ChangeContext: func(r *http.Request, instance *TestItem, c ctx.Context) (ctx.Context, error) {
						c.Set("extra_marker", "CREATE_OK")
						return c, nil
					},
				},
				AdminEditView[*TestItem]{
					FieldsView: FieldsView{
						Exclude: []string{"Active"},
						Labels: map[string]func(context.Context) string{
							"Name": trans.S("Edit Item Name"),
						},
					},
					Widgets: map[string]widgets.Widget{
						"Category": widgets.NewTextarea(nil),
					},
					Defaults: func(r *http.Request, instance *TestItem, initial map[string]any) {
						initial["Category"] = "override-default"
					},
					SaveInstance: func(c context.Context, instance *TestItem) error {
						editSaveCalled++
						return instance.Save()
					},
					OnSuccess: func(w http.ResponseWriter, r *http.Request, instance *TestItem, form *panels.PanelForm[modelforms.ModelForm[*TestItem], *TestItem]) bool {
						editOnSuccessCalled = true
						w.WriteHeader(http.StatusAccepted)
						_, _ = fmt.Fprintf(w, "edited:%s", instance.Name)
						return true
					},
				},
			),
			newTestFormCRUDConfig[*TestNote](
				ModelOptions[*TestNote]{Model: &TestNote{}, NameOverride: "note"},
				AdminCreateView[*TestNote]{},
				AdminEditView[*TestNote]{
					TemplateName: "admin2/custom_edit.tmpl",
					ChangeContext: func(r *http.Request, instance *TestNote, c ctx.Context) (ctx.Context, error) {
						c.Set("extra_marker", "EDIT_OK")
						return c, nil
					},
				},
			),
			newTestFormCRUDConfig[*TestFormDefinerModel](
				ModelOptions[*TestFormDefinerModel]{Model: &TestFormDefinerModel{}, NameOverride: "definer"},
				AdminCreateView[*TestFormDefinerModel]{},
				AdminEditView[*TestFormDefinerModel]{},
			),
		),
	)

	item := &TestItem{Name: "Initial", Category: "orig", Order: 4, Active: true}
	note := &TestNote{Title: "CustomTplNote", Body: "body"}
	def := &TestFormDefinerModel{Code: "C1", Memo: "M1"}
	seedObjects(t, item, note, def)

	// 1. Custom create TemplateName + NewInstance + ChangeContext
	recCreate := env.Get(baseURL + "/apps/catalog/item/add/")
	if recCreate.Code != http.StatusOK {
		t.Fatalf("GET custom create tpl = %d: %s", recCreate.Code, recCreate.Body.String())
	}
	if got := strings.TrimSpace(env.ParseHTML(recCreate).Find("#custom-create").Text()); got != "CREATE_OK|PreSeeded" {
		t.Errorf("expected 'CREATE_OK|PreSeeded', got %q", got)
	}

	// 2. Custom edit TemplateName + ChangeContext
	recNoteEdit := env.Get(fmt.Sprintf("%s/apps/catalog/note/edit/%d/", baseURL, note.ID))
	if recNoteEdit.Code != http.StatusOK {
		t.Fatalf("GET custom edit tpl = %d: %s", recNoteEdit.Code, recNoteEdit.Body.String())
	}
	if got := strings.TrimSpace(env.ParseHTML(recNoteEdit).Find("#custom-edit").Text()); got != "EDIT_OK|CustomTplNote" {
		t.Errorf("expected 'EDIT_OK|CustomTplNote', got %q", got)
	}

	// 3. Edit Exclude + Labels + Widgets + Defaults + SaveInstance + OnSuccess
	itemEditURL := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", baseURL, item.ID)
	recItemEdit := env.Get(itemEditURL)
	if recItemEdit.Code != http.StatusOK {
		t.Fatalf("GET item edit = %d: %s", recItemEdit.Code, recItemEdit.Body.String())
	}
	docEdit := env.ParseHTML(recItemEdit)
	if docEdit.Find(`form.admin-form [name="Active"]`).Length() != 0 {
		t.Error("expected Active excluded from edit form")
	}
	if !strings.Contains(docEdit.Find("form.admin-form").Text(), "Edit Item Name") {
		t.Error("expected custom edit label 'Edit Item Name'")
	}
	if catVal := strings.TrimSpace(docEdit.Find(`form.admin-form textarea[name="Category"]`).Text()); catVal != "override-default" {
		t.Errorf("expected textarea Category='override-default', got %q", catVal)
	}

	recItemPost := env.PostForm(itemEditURL, url.Values{
		"Name":     {"SavedViaHook"},
		"Category": {"newcat"},
		"Order":    {"12"},
	})
	if recItemPost.Code != http.StatusAccepted || recItemPost.Body.String() != "edited:SavedViaHook" {
		t.Fatalf("expected 202 'edited:SavedViaHook', got %d %q", recItemPost.Code, recItemPost.Body.String())
	}
	if editSaveCalled != 1 || !editOnSuccessCalled {
		t.Errorf("expected SaveInstance=1 (%d) and OnSuccess=true (%v)", editSaveCalled, editOnSuccessCalled)
	}

	// 4. FormDefiner on AdminEditView
	defEditURL := fmt.Sprintf("%s/apps/catalog/definer/edit/%d/", baseURL, def.ID)
	recDefEdit := env.Get(defEditURL)
	if recDefEdit.Code != http.StatusOK || !strings.Contains(recDefEdit.Body.String(), "Custom Definer Code") {
		t.Fatalf("expected FormDefiner on edit view, got %d", recDefEdit.Code)
	}
	recDefPost := env.PostForm(defEditURL, url.Values{"Code": {"C2"}, "Memo": {"M2"}})
	if recDefPost.Code != http.StatusSeeOther {
		t.Fatalf("POST definer edit = %d, want 303: %s", recDefPost.Code, recDefPost.Body.String())
	}
	reloadedDef, err := queries.GetQuerySet(&TestFormDefinerModel{}).Filter("ID", def.ID).Get()
	if err != nil || reloadedDef.Object.Code != "C2" || reloadedDef.Object.Memo != "M2" {
		t.Fatalf("FormDefiner edit did not persist: %+v (err=%v)", reloadedDef, err)
	}
}
