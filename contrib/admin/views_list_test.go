//go:build test
// +build test

package admin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/filters"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/PuerkitoBio/goquery"
	"github.com/a-h/templ"
)

type testBulkDeactivateAction struct {
	name      string
	permCheck func(*http.Request, Model) bool
	executed  []int
}

func (a *testBulkDeactivateAction) Order() int   { return 1 }
func (a *testBulkDeactivateAction) Name() string { return a.name }
func (a *testBulkDeactivateAction) Button() templ.Component {
	return BulkActionButton(
		trans.S("Deactivate"),
		components.ClassTypeDanger|components.ClassTypeHollow,
		a.name,
		true,
	)
}
func (a *testBulkDeactivateAction) HasPermission(r *http.Request, model Model) bool {
	if a.permCheck != nil {
		return a.permCheck(r, model)
	}
	return true
}
func (a *testBulkDeactivateAction) Execute(w http.ResponseWriter, r *http.Request, model Model, qs *queries.QuerySet[*TestItem]) (int, error) {
	rows, err := qs.All()
	if err != nil {
		return 0, err
	}
	a.executed = nil
	for _, row := range rows {
		a.executed = append(a.executed, row.Object.ID)
	}
	updated, err := qs.Select("Active").Update(&TestItem{Active: false})
	if err != nil {
		return 0, err
	}
	return int(updated), nil
}

func TestAdminListViewRenderingColumnsFormatPaginationOrdering(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	customCol := list.RenameColumn(
		list.Column[*TestItem](trans.S("Tag"), func(_ *http.Request, _ attrs.Definitions, row *TestItem) any {
			return fmt.Sprintf("TAG:%s", row.Category)
		}),
		"Category",
	)

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			newTestCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminListView[*TestItem]{
					FieldsView: FieldsView{
						Fields: []string{"Name", "Category", "Order"},
						Labels: map[string]func(context.Context) string{
							"Name":  trans.S("Item Name"),
							"Order": trans.S("Sort Order"),
						},
					},
					Format: map[string]func(v any) any{
						"Name": func(v any) any {
							return strings.ToUpper(fmt.Sprint(v))
						},
					},
					Columns: map[string]list.ListColumn[*TestItem]{
						"Category": customCol,
					},
					Ordering: []string{"Order"},
					PerPage:  2,
				},
				nil,
			),
			newTestListModelConfig[*TestNote](
				ModelOptions[*TestNote]{
					Model:        &TestNote{},
					NameOverride: "note",
					Label:        trans.S("Note"),
					PluralLabel:  trans.S("Notes"),
				},
				AdminListView[*TestNote]{
					FieldsView: FieldsView{
						Exclude: []string{"Body"},
						Labels: map[string]func(context.Context) string{
							"Title": trans.S("Note Heading"),
						},
					},
				},
			),
		),
	)

	seedObjects(t,
		&TestItem{Name: "charlie", Category: "books", Order: 3, Active: true},
		&TestItem{Name: "alpha", Category: "games", Order: 1, Active: true},
		&TestItem{Name: "bravo", Category: "music", Order: 2, Active: true},
		&TestNote{Title: "First Note", Body: "Hidden body column text"},
	)

	// Page 1 (PerPage = 2, default Ordering = Order -> alpha(1), bravo(2))
	itemIndexURL := baseURL + "/apps/catalog/item/"
	rec := env.Get(itemIndexURL)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for AdminListView, got %d: %s", rec.Code, rec.Body.String())
	}

	body := rec.Body.String()
	assertNoAdminURLLeaks(t, body)

	doc := env.ParseHTML(rec)
	headers := collectTexts(doc.Find("table thead th"))
	headerJoined := strings.Join(headers, "|")
	if !strings.Contains(headerJoined, "Item Name") || !strings.Contains(headerJoined, "Tag") || !strings.Contains(headerJoined, "Sort Order") {
		t.Errorf("expected custom headers (Item Name, Tag, Sort Order), got %v", headers)
	}
	if strings.Contains(headerJoined, "Active") {
		t.Errorf("did not expect excluded field Active in headers %v", headers)
	}

	rows := doc.Find("table tbody tr")
	if rows.Length() != 2 {
		t.Fatalf("expected 2 rows on page 1, got %d", rows.Length())
	}
	row1Text := rows.Eq(0).Text()
	row2Text := rows.Eq(1).Text()
	if !strings.Contains(row1Text, "ALPHA") || !strings.Contains(row1Text, "TAG:games") {
		t.Errorf("expected formatted row 1 (ALPHA / TAG:games), got %q", row1Text)
	}
	if !strings.Contains(row2Text, "BRAVO") || !strings.Contains(row2Text, "TAG:music") {
		t.Errorf("expected formatted row 2 (BRAVO / TAG:music), got %q", row2Text)
	}

	// Page 2 (?page=2 -> charlie(3))
	recP2 := env.Get(itemIndexURL + "?page=2")
	if recP2.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for page 2, got %d", recP2.Code)
	}
	docP2 := env.ParseHTML(recP2)
	rowsP2 := docP2.Find("table tbody tr")
	if rowsP2.Length() != 1 {
		t.Fatalf("expected 1 row on page 2, got %d", rowsP2.Length())
	}
	if !strings.Contains(rowsP2.Eq(0).Text(), "CHARLIE") {
		t.Errorf("expected CHARLIE on page 2, got %q", rowsP2.Eq(0).Text())
	}

	// Sort descending (?sort=-Order -> charlie(3), bravo(2))
	recSort := env.Get(itemIndexURL + "?sort=-Order")
	if recSort.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for ?sort=-Order, got %d", recSort.Code)
	}
	docSort := env.ParseHTML(recSort)
	rowsSort := docSort.Find("table tbody tr")
	if rowsSort.Length() != 2 {
		t.Fatalf("expected 2 sorted rows, got %d", rowsSort.Length())
	}
	if !strings.Contains(rowsSort.Eq(0).Text(), "CHARLIE") || !strings.Contains(rowsSort.Eq(1).Text(), "BRAVO") {
		t.Errorf("expected CHARLIE then BRAVO for ?sort=-Order, got %q, %q", rowsSort.Eq(0).Text(), rowsSort.Eq(1).Text())
	}

	// FieldsViewDefaults with Exclude on TestNote (Exclude: ["Body"])
	noteIndexURL := baseURL + "/apps/catalog/note/"
	recNote := env.Get(noteIndexURL)
	if recNote.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for TestNote list view, got %d: %s", recNote.Code, recNote.Body.String())
	}
	docNote := env.ParseHTML(recNote)
	noteHeaders := strings.Join(collectTexts(docNote.Find("table thead th")), "|")
	if !strings.Contains(noteHeaders, "Note Heading") || !strings.Contains(noteHeaders, "ID") {
		t.Errorf("expected Note Heading and ID headers, got %q", noteHeaders)
	}
	if strings.Contains(noteHeaders, "Body") {
		t.Errorf("did not expect excluded Body header, got %q", noteHeaders)
	}
	if strings.Contains(docNote.Find("table tbody").Text(), "Hidden body column text") {
		t.Error("did not expect excluded Body field value in table body")
	}
}

func TestAdminListViewFiltersAndSidePanel(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	catFilter := &filters.BaseFilterSpec[*queries.QuerySet[*TestItem]]{
		SpecName: "category",
		FormField: fields.CharField(
			fields.Label(trans.S("Category")),
			fields.Required(false),
		),
		Apply: func(req *http.Request, value any, qs *queries.QuerySet[*TestItem]) (*queries.QuerySet[*TestItem], error) {
			s, _ := value.(string)
			if s == "" {
				return qs, nil
			}
			return qs.Filter("Category", s), nil
		},
	}

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			newTestListModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminListView[*TestItem]{
					FieldsView: FieldsView{Fields: []string{"ID", "Name", "Category"}},
					Filters:    []filters.FilterSpec[*TestItem]{catFilter},
				},
			),
		),
	)

	seedObjects(t,
		&TestItem{Name: "Go Book", Category: "books", Order: 1},
		&TestItem{Name: "Chess Set", Category: "games", Order: 2},
	)

	listURL := baseURL + "/apps/catalog/item/"
	rec := env.Get(listURL)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
	}

	assertNoAdminURLLeaks(t, rec.Body.String())
	doc := env.ParseHTML(rec)

	// Side panel filter form rendered
	filterForm := doc.Find("form.filter-form")
	if filterForm.Length() == 0 {
		t.Fatalf("expected filter_panel.tmpl to render form.filter-form; HTML:\n%s", rec.Body.String())
	}
	if action, _ := filterForm.Attr("action"); action != listURL {
		t.Errorf("expected filter form action %q, got %q", listURL, action)
	}
	if filterForm.Find(`input[name="filters-category"]`).Length() == 0 {
		t.Errorf("expected filters-category input inside filter form; form HTML:\n%s", mustHTML(filterForm))
	}

	// Both rows before filtering
	if doc.Find("table tbody tr").Length() != 2 {
		t.Fatalf("expected 2 rows before filtering, got %d", doc.Find("table tbody tr").Length())
	}

	// Apply filter via query param ?filters-category=books
	recFiltered := env.Get(listURL + "?filters-category=books")
	if recFiltered.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for filtered list, got %d", recFiltered.Code)
	}
	docFiltered := env.ParseHTML(recFiltered)
	filteredRows := docFiltered.Find("table tbody tr")
	if filteredRows.Length() != 1 {
		t.Fatalf("expected 1 row after filtering by category=books, got %d", filteredRows.Length())
	}
	if !strings.Contains(filteredRows.Eq(0).Text(), "Go Book") {
		t.Errorf("expected 'Go Book', got %q", filteredRows.Eq(0).Text())
	}
	if docFiltered.Find(`form.filter-form a[href*="page="]`).Length() == 0 {
		t.Error("expected Clear all link when query string is present")
	}
}

func TestAdminListViewPermissionsTitleLinkAndAddButton(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.Grant(adminName + ":access_admin")

	user := &TestUser{ID: 10, Username: "staffuser", LoggedIn: true, IsAdministrator: false}

	bulkAction := &testBulkDeactivateAction{name: "deactivate"}

	env := newTestEnv(t, adminName, baseURL,
		withUser(user),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			// CRUDModel implements CreateableModel + EditableModel
			newTestCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminListView[*TestItem]{
					FieldsView:  FieldsView{Fields: []string{"Name", "Active"}},
					BulkActions: []BulkAction[*TestItem]{bulkAction},
				},
				nil,
			),
			// Listable-only model (does NOT implement CreateableModel or EditableModel)
			newTestListModelConfig[*TestNote](
				ModelOptions[*TestNote]{
					Model:        &TestNote{},
					NameOverride: "note",
					Label:        trans.S("Note"),
					PluralLabel:  trans.S("Notes"),
				},
				AdminListView[*TestNote]{
					FieldsView: FieldsView{Fields: []string{"Title"}},
				},
			),
		),
	)

	seedObjects(t,
		&TestItem{Name: "Widget", Category: "tools", Order: 1, Active: true},
		&TestNote{Title: "Readonly Note", Body: "Content"},
	)

	itemIndexURL := baseURL + "/apps/catalog/item/"
	itemAddURL := baseURL + "/apps/catalog/item/add/"
	itemEditPrefix := baseURL + "/apps/catalog/item/edit/"
	noteIndexURL := baseURL + "/apps/catalog/note/"

	// 1. Without <name>:view_list -> redirects to <baseUrl>/relogin/?_next=...
	recNoView := env.Get(itemIndexURL)
	if recNoView.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 without view_list perm, got %d", recNoView.Code)
	}
	if loc := recNoView.Header().Get("Location"); !strings.HasPrefix(loc, baseURL+"/relogin/?_next=") {
		t.Errorf("expected redirect to %s/relogin/?_next=..., got %q", baseURL, loc)
	}

	// 2. Grant ONLY <name>:view_list -> Add, Edit links, Export, Bulk actions all omitted
	perms.Grant(adminName + ":view_list")
	recViewOnly := env.Get(itemIndexURL)
	if recViewOnly.Code != http.StatusOK {
		t.Fatalf("expected 200 OK with view_list perm, got %d: %s", recViewOnly.Code, recViewOnly.Body.String())
	}
	docViewOnly := env.ParseHTML(recViewOnly)
	if docViewOnly.Find(fmt.Sprintf(`a[href="%s"]`, itemAddURL)).Length() != 0 {
		t.Error("expected Add button to be omitted without add permission")
	}
	if docViewOnly.Find(fmt.Sprintf(`table tbody a[href^="%s"]`, itemEditPrefix)).Length() != 0 {
		t.Error("expected title edit link to be omitted without edit permission")
	}
	if docViewOnly.Find(`a.navigation__action[href*="_export=1"]`).Length() != 0 {
		t.Error("expected Export action to be omitted without export permission")
	}
	if docViewOnly.Find(`input[name="list__row_select"]`).Length() != 0 {
		t.Error("expected bulk select checkboxes to be omitted without bulk_actions permission")
	}
	if docViewOnly.Find(`button[name="list_action"][value="deactivate"]`).Length() != 0 {
		t.Error("expected bulk action button to be omitted without bulk_actions permission")
	}

	// 3. Grant add, edit, export, bulk_actions -> all appear with dynamic URLs
	perms.Grant(
		adminName+":add",
		adminName+":edit",
		adminName+":export",
		adminName+":bulk_actions",
	)
	recAll := env.Get(itemIndexURL)
	if recAll.Code != http.StatusOK {
		t.Fatalf("expected 200 OK with all perms, got %d: %s", recAll.Code, recAll.Body.String())
	}
	assertNoAdminURLLeaks(t, recAll.Body.String())
	docAll := env.ParseHTML(recAll)

	if docAll.Find(fmt.Sprintf(`a[href="%s"]`, itemAddURL)).Length() == 0 {
		t.Errorf("expected Add link %q when CreateableModel + add perm", itemAddURL)
	}
	if docAll.Find(fmt.Sprintf(`table tbody a[href^="%s"]`, itemEditPrefix)).Length() == 0 {
		t.Errorf("expected title edit link starting with %q when EditableModel + edit perm", itemEditPrefix)
	}
	exportHref, exists := docAll.Find(`a.navigation__action`).Attr("href")
	if !exists || !strings.HasPrefix(exportHref, itemIndexURL+"?") || !strings.Contains(exportHref, "_export=1") {
		t.Errorf("expected export link %q?_export=1, got %q (exists=%v)", itemIndexURL, exportHref, exists)
	}
	if docAll.Find(`input[name="list__row_select"]`).Length() == 0 {
		t.Error("expected bulk select checkboxes when bulk_actions perm is granted")
	}
	if docAll.Find(`button[name="list_action"][value="deactivate"]`).Length() == 0 {
		t.Error("expected bulk action button when bulk_actions perm is granted")
	}

	// 4. Listable-only model (TestNote): even with add + edit perms, Add button and edit link are omitted with no panic
	recNote := env.Get(noteIndexURL)
	if recNote.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for ListableModel-only model, got %d: %s", recNote.Code, recNote.Body.String())
	}
	assertNoAdminURLLeaks(t, recNote.Body.String())
	docNote := env.ParseHTML(recNote)
	if docNote.Find(fmt.Sprintf(`a[href="%sadd/"]`, noteIndexURL)).Length() != 0 {
		t.Error("expected no Add button when model does not implement CreateableModel")
	}
	if docNote.Find(fmt.Sprintf(`table tbody a[href^="%sedit/"]`, noteIndexURL)).Length() != 0 {
		t.Error("expected no title edit link when model does not implement EditableModel")
	}
	if !strings.Contains(docNote.Find("table tbody").Text(), "Readonly Note") {
		t.Error("expected title text 'Readonly Note' to still render when model is ListableModel-only")
	}
}

func TestAdminListViewBulkActionsAndExport(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	bulkAction := &testBulkDeactivateAction{name: "deactivate"}

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			newTestCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminListView[*TestItem]{
					FieldsView:  FieldsView{Fields: []string{"ID", "Name", "Active"}},
					BulkActions: []BulkAction[*TestItem]{bulkAction},
					Ordering:    []string{"ID"},
				},
				nil,
			),
		),
	)

	item1 := &TestItem{Name: "Item One", Category: "a", Order: 1, Active: true}
	item2 := &TestItem{Name: "Item Two", Category: "b", Order: 2, Active: true}
	item3 := &TestItem{Name: "Item Three", Category: "c", Order: 3, Active: true}
	seedObjects(t, item1, item2, item3)

	indexURL := baseURL + "/apps/catalog/item/"

	// 1. Verify form action on list page equals dynamic model index URL
	rec := env.Get(indexURL)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
	}
	doc := env.ParseHTML(rec)
	formAction, exists := doc.Find(`form[data-controller="bulk-actions"]`).Attr("action")
	if !exists || formAction != indexURL {
		t.Errorf("expected bulk-actions form action %q, got %q (exists=%v)", indexURL, formAction, exists)
	}

	// 2. POST bulk action for selected PKs (item1, item3) -> 303 redirect to indexURL
	form := url.Values{
		"list_action":      {"deactivate"},
		"list__row_select": {fmt.Sprint(item1.ID), fmt.Sprint(item3.ID)},
	}
	recPost := env.PostForm(indexURL, form)
	if recPost.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 See Other after bulk action POST, got %d: %s", recPost.Code, recPost.Body.String())
	}
	if loc := recPost.Header().Get("Location"); loc != indexURL {
		t.Errorf("expected redirect Location %q, got %q", indexURL, loc)
	}

	// Verify DB state: item1 and item3 deactivated, item2 still active
	assertItemActive(t, item1.ID, false)
	assertItemActive(t, item2.ID, true)
	assertItemActive(t, item3.ID, false)

	// 3. Invalid list_action -> 400 Bad Request
	recBad := env.PostForm(indexURL, url.Values{
		"list_action":      {"nonexistent_action"},
		"list__row_select": {fmt.Sprint(item2.ID)},
	})
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for invalid list_action, got %d: %s", recBad.Code, recBad.Body.String())
	}

	// 4. Export via ?_export=1 -> text/plain attachment with headers & rows
	exportHref, _ := doc.Find(`a.navigation__action`).Attr("href")
	if !strings.HasPrefix(exportHref, indexURL+"?") || !strings.Contains(exportHref, "_export=1") {
		t.Fatalf("unexpected export href %q", exportHref)
	}
	recExport := env.Get(exportHref)
	if recExport.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from export, got %d: %s", recExport.Code, recExport.Body.String())
	}
	if ct := recExport.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("expected Content-Type text/plain, got %q", ct)
	}
	if cd := recExport.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, ".txt") {
		t.Errorf("expected attachment Content-Disposition, got %q", cd)
	}
	exportBody := recExport.Body.String()
	for _, expected := range []string{"Name", "Category", "Item One", "Item Two", "Item Three"} {
		if !strings.Contains(exportBody, expected) {
			t.Errorf("expected %q in export output:\n%s", expected, exportBody)
		}
	}
}

func assertItemActive(t *testing.T, id int, want bool) {
	t.Helper()
	row, err := queries.GetQuerySet(&TestItem{}).Filter("ID", id).Get()
	if err != nil {
		t.Fatalf("failed to load TestItem %d: %v", id, err)
	}
	if row.Object.Active != want {
		t.Errorf("TestItem %d Active = %v, want %v", id, row.Object.Active, want)
	}
}

func collectTexts(sel *goquery.Selection) []string {
	out := make([]string, 0, sel.Length())
	sel.Each(func(_ int, s *goquery.Selection) {
		out = append(out, strings.TrimSpace(s.Text()))
	})
	return out
}
