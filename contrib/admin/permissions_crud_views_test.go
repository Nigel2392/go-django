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
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/a-h/templ"
)

const (
	permCRUDAdminName = "staff"
	permCRUDBaseURL   = "/staff"
)

// permCRUDFullModelConfig wires real AdminListView, AdminCreateView, AdminEditView,
// AdminDeleteView, and AdminBulkDeleteView onto testCRUDModel[T].
func permCRUDFullModelConfig[T attrs.Definer](
	opts ModelOptions[T],
	listView AdminListView[T],
	createView AdminCreateView[T],
	editView AdminEditView[T],
	deleteView AdminDeleteView[T],
	bulkDeleteView AdminBulkDeleteView[T],
) ModelConfig {
	opts.BindModel = func(_ *Admin, _ App, base *OptionsModel[T]) (Model, error) {
		return &testCRUDModel[T]{
			testListModel: &testListModel[T]{
				OptionsModel: base,
				View:         listView,
				Columns:      listView.Columns,
				Labels:       listView.Labels,
				Format:       listView.Format,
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
			DeleteViewFn: func(a *Admin, mdl Model) DeleteView {
				v := deleteView
				v.Admin = a
				v.Model = mdl.(DeleteableModel[T])
				return v
			},
			BulkDeleteFn: func(a *Admin, mdl Model) BulkDeleteView {
				v := bulkDeleteView
				v.Admin = a
				v.Model = mdl.(BulkDeleteableModel)
				return v
			},
		}, nil
	}
	return opts
}

func permCRUDSeed(t *testing.T, objs ...attrs.Definer) {
	t.Helper()
	for _, obj := range objs {
		switch m := obj.(type) {
		case *TestItem:
			if err := m.Save(); err != nil {
				t.Fatalf("seed *TestItem failed: %v", err)
			}
		case *TestNote:
			if err := m.Save(); err != nil {
				t.Fatalf("seed *TestNote failed: %v", err)
			}
		default:
			if err := queries.SaveObject(obj); err != nil {
				t.Fatalf("seed %T failed: %v", obj, err)
			}
		}
	}
}

func permCRUDCountItems(t *testing.T) int64 {
	t.Helper()
	cnt, err := queries.GetQuerySet(&TestItem{}).Count()
	if err != nil {
		t.Fatalf("count TestItem failed: %v", err)
	}
	return cnt
}

func permCRUDCountNotes(t *testing.T) int64 {
	t.Helper()
	cnt, err := queries.GetQuerySet(&TestNote{}).Count()
	if err != nil {
		t.Fatalf("count TestNote failed: %v", err)
	}
	return cnt
}

func permCRUDGetItem(t *testing.T, id int) *TestItem {
	t.Helper()
	row, err := queries.GetQuerySet(&TestItem{}).Filter("ID", id).Get()
	if err != nil {
		t.Fatalf("get TestItem %d failed: %v", id, err)
	}
	return row.Object
}

func permCRUDItemExists(t *testing.T, id int) bool {
	t.Helper()
	cnt, err := queries.GetQuerySet(&TestItem{}).Filter("ID", id).Count()
	if err != nil {
		t.Fatalf("exists TestItem %d failed: %v", id, err)
	}
	return cnt > 0
}

func permCRUDNoteExists(t *testing.T, id int) bool {
	t.Helper()
	cnt, err := queries.GetQuerySet(&TestNote{}).Filter("ID", id).Count()
	if err != nil {
		t.Fatalf("exists TestNote %d failed: %v", id, err)
	}
	return cnt > 0
}

func permCRUDGetNote(t *testing.T, id int) *TestNote {
	t.Helper()
	row, err := queries.GetQuerySet(&TestNote{}).Filter("ID", id).Get()
	if err != nil {
		t.Fatalf("get TestNote %d failed: %v", id, err)
	}
	return row.Object
}

func permCRUDAssertReloginRedirect(t *testing.T, label string, rec *httptest.ResponseRecorder, expectedNextPath string) {
	t.Helper()
	if rec.Code != http.StatusSeeOther && rec.Code != http.StatusFound {
		t.Errorf("%s: expected redirect (303/302) to relogin, got status %d (location=%q, body=%q)",
			label, rec.Code, rec.Header().Get("Location"), permCRUDTruncate(rec.Body.String(), 200))
		return
	}
	loc := rec.Header().Get("Location")
	wantPrefix := permCRUDBaseURL + "/relogin/"
	if !strings.HasPrefix(loc, wantPrefix) {
		t.Errorf("%s: expected Location prefix %q, got %q", label, wantPrefix, loc)
		return
	}
	if expectedNextPath != "" {
		wantFull := permCRUDBaseURL + "/relogin/?_next=" + url.QueryEscape(expectedNextPath)
		if loc != wantFull {
			t.Errorf("%s: expected Location %q, got %q", label, wantFull, loc)
		}
	}
}

func permCRUDAssertLoginRedirect(t *testing.T, label string, rec *httptest.ResponseRecorder, expectedNextPath string) {
	t.Helper()
	if rec.Code != http.StatusFound && rec.Code != http.StatusSeeOther {
		t.Errorf("%s: expected redirect (302/303) to login, got status %d (location=%q)",
			label, rec.Code, rec.Header().Get("Location"))
		return
	}
	loc := rec.Header().Get("Location")
	wantPrefix := permCRUDBaseURL + "/login/"
	if !strings.HasPrefix(loc, wantPrefix) {
		t.Errorf("%s: expected Location prefix %q, got %q", label, wantPrefix, loc)
		return
	}
	if expectedNextPath != "" {
		wantFull := permCRUDBaseURL + "/login/?_next=" + url.QueryEscape(expectedNextPath)
		if loc != wantFull {
			t.Errorf("%s: expected Location %q, got %q", label, wantFull, loc)
		}
	}
}

func permCRUDTruncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

func permCRUDValidItemForm(name, category string, order int) url.Values {
	return url.Values{
		"Name":     {name},
		"Category": {category},
		"Order":    {fmt.Sprint(order)},
		"Active":   {"on"},
	}
}

func permCRUDValidNoteForm(title, body string) url.Values {
	return url.Values{
		"Title": {title},
		"Body":  {body},
	}
}

type permCRUDBulkAction struct {
	id         string
	perms      []string
	permFn     func(*http.Request, Model) bool
	execCalls  int
	execTarget []int
}

func (a *permCRUDBulkAction) Order() int   { return 1 }
func (a *permCRUDBulkAction) Name() string { return a.id }
func (a *permCRUDBulkAction) Button() templ.Component {
	return BulkActionButton(trans.S("Mark Inactive"), components.ClassTypeWarning, a.id, true)
}
func (a *permCRUDBulkAction) HasPermission(r *http.Request, model Model) bool {
	if a.permFn != nil && !a.permFn(r, model) {
		return false
	}
	if len(a.perms) > 0 {
		return permissions.HasPermission(r, a.perms...)
	}
	return true
}
func (a *permCRUDBulkAction) Execute(_ http.ResponseWriter, _ *http.Request, _ Model, qs *queries.QuerySet[*TestItem]) (int, error) {
	a.execCalls++
	rows, err := qs.All()
	if err != nil {
		return 0, err
	}
	a.execTarget = nil
	for _, row := range rows {
		a.execTarget = append(a.execTarget, row.Object.ID)
	}
	updated, err := qs.Select("Active").Update(&TestItem{Active: false})
	if err != nil {
		return 0, err
	}
	return int(updated), nil
}

type permCRUDMarkerView struct {
	views.BaseView
	marker string
	calls  *int
}

func (v *permCRUDMarkerView) ServeGET(w http.ResponseWriter, _ *http.Request) {
	if v.calls != nil {
		*v.calls++
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "handler:"+v.marker)
}

func (v *permCRUDMarkerView) ServePOST(w http.ResponseWriter, _ *http.Request) {
	if v.calls != nil {
		*v.calls++
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "handler-post:"+v.marker)
}

func (v *permCRUDMarkerView) ServeHTTP(w http.ResponseWriter, _ *http.Request, _ ctx.Context) {
	if v.calls != nil {
		*v.calls++
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "handler:"+v.marker)
}

// -----------------------------------------------------------------------------
// 1. Full CRUD Permission Matrix across BOTH GET and POST for List, Create,
//    Edit, Delete, and BulkDelete views, including POST bypass checks and
//    single-permission isolation (add/edit/delete without view_list).
// -----------------------------------------------------------------------------

func TestPermCRUD_FullCRUDMatrix_GETAndPOST(t *testing.T) {
	type matrixCase struct {
		name            string
		user            *TestUser
		allowAdmin      bool
		grantPerms      []string
		expectUnauth    bool
		canList         bool
		canCreate       bool
		canEdit         bool
		canDelete       bool
		canBulkDelete   bool
		canExport       bool
	}

	cases := []matrixCase{
		{
			name:         "unauthenticated",
			user:         &TestUser{ID: 0, Username: "", LoggedIn: false, IsAdministrator: false},
			allowAdmin:   false,
			expectUnauth: true,
		},
		{
			name:       "no_access_admin_even_with_all_crud_perms",
			user:       &TestUser{ID: 2, Username: "noaccess", LoggedIn: true, IsAdministrator: false},
			allowAdmin: false,
			grantPerms: []string{
				permCRUDAdminName + ":view_list",
				permCRUDAdminName + ":add",
				permCRUDAdminName + ":edit",
				permCRUDAdminName + ":delete",
				permCRUDAdminName + ":export",
				permCRUDAdminName + ":bulk_actions",
			},
		},
		{
			name:       "access_admin_only",
			user:       &TestUser{ID: 3, Username: "bare", LoggedIn: true, IsAdministrator: false},
			allowAdmin: false,
			grantPerms: []string{permCRUDAdminName + ":access_admin"},
		},
		{
			name:       "view_list_only",
			user:       &TestUser{ID: 4, Username: "viewer", LoggedIn: true, IsAdministrator: false},
			allowAdmin: false,
			grantPerms: []string{
				permCRUDAdminName + ":access_admin",
				permCRUDAdminName + ":view_list",
			},
			canList: true,
		},
		{
			name:       "add_without_view_list",
			user:       &TestUser{ID: 5, Username: "adder", LoggedIn: true, IsAdministrator: false},
			allowAdmin: false,
			grantPerms: []string{
				permCRUDAdminName + ":access_admin",
				permCRUDAdminName + ":add",
			},
			canCreate: true,
		},
		{
			name:       "edit_without_view_list",
			user:       &TestUser{ID: 6, Username: "editor", LoggedIn: true, IsAdministrator: false},
			allowAdmin: false,
			grantPerms: []string{
				permCRUDAdminName + ":access_admin",
				permCRUDAdminName + ":edit",
			},
			canEdit: true,
		},
		{
			name:       "delete_without_view_list",
			user:       &TestUser{ID: 7, Username: "deleter", LoggedIn: true, IsAdministrator: false},
			allowAdmin: false,
			grantPerms: []string{
				permCRUDAdminName + ":access_admin",
				permCRUDAdminName + ":delete",
			},
			canDelete:     true,
			canBulkDelete: false,
		},
		{
			name:       "view_and_add_only",
			user:       &TestUser{ID: 8, Username: "view_add", LoggedIn: true, IsAdministrator: false},
			allowAdmin: false,
			grantPerms: []string{
				permCRUDAdminName + ":access_admin",
				permCRUDAdminName + ":view_list",
				permCRUDAdminName + ":add",
			},
			canList:   true,
			canCreate: true,
		},
		{
			name:       "view_and_edit_only",
			user:       &TestUser{ID: 9, Username: "view_edit", LoggedIn: true, IsAdministrator: false},
			allowAdmin: false,
			grantPerms: []string{
				permCRUDAdminName + ":access_admin",
				permCRUDAdminName + ":view_list",
				permCRUDAdminName + ":edit",
			},
			canList: true,
			canEdit: true,
		},
		{
			name:       "view_and_delete_only",
			user:       &TestUser{ID: 10, Username: "view_delete", LoggedIn: true, IsAdministrator: false},
			allowAdmin: false,
			grantPerms: []string{
				permCRUDAdminName + ":access_admin",
				permCRUDAdminName + ":view_list",
				permCRUDAdminName + ":delete",
			},
			canList:       true,
			canDelete:     true,
			canBulkDelete: false,
		},
		{
			name:       "all_crud_and_export_perms",
			user:       &TestUser{ID: 11, Username: "full", LoggedIn: true, IsAdministrator: false},
			allowAdmin: false,
			grantPerms: []string{
				permCRUDAdminName + ":access_admin",
				permCRUDAdminName + ":view_list",
				permCRUDAdminName + ":add",
				permCRUDAdminName + ":edit",
				permCRUDAdminName + ":delete",
				permCRUDAdminName + ":bulk_actions",
				permCRUDAdminName + ":export",
			},
			canList:       true,
			canCreate:     true,
			canEdit:       true,
			canDelete:     true,
			canBulkDelete: true,
			canExport:     true,
		},
		{
			name:          "superuser_is_admin",
			user:          &TestUser{ID: 1, Username: "root", LoggedIn: true, IsAdministrator: true},
			allowAdmin:    true,
			canList:       true,
			canCreate:     true,
			canEdit:       true,
			canDelete:     true,
			canBulkDelete: true,
			canExport:     true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			perms := newMockPermissionTester(false)
			perms.AllowAdmin = tc.allowAdmin
			perms.Grant(tc.grantPerms...)

			var (
				addHooks    int
				editHooks   int
				deleteHooks int
			)

			env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
				withUser(tc.user),
				withPermissions(perms),
				withOnlyAppModels("catalog", &TestItem{}),
				withHookSetup(func() {
					HOOK_MODEL_ADD.RegisterHook(0, func(*Admin, *http.Request, Model, attrs.Definer) { addHooks++ })
					HOOK_MODEL_EDIT.RegisterHook(0, func(*Admin, *http.Request, Model, attrs.Definer) { editHooks++ })
					HOOK_MODEL_DELETE.RegisterHook(0, func(*Admin, *http.Request, Model, []attrs.Definer) { deleteHooks++ })
				}),
				withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
					permCRUDFullModelConfig[*TestItem](
						ModelOptions[*TestItem]{
							Model:        &TestItem{},
							NameOverride: "item",
							Label:        trans.S("Item"),
							PluralLabel:  trans.S("Items"),
						},
						AdminListView[*TestItem]{
							FieldsView: FieldsView{Fields: []string{"Name", "Category", "Order", "Active"}},
						},
						AdminCreateView[*TestItem]{},
						AdminEditView[*TestItem]{},
						AdminDeleteView[*TestItem]{},
						AdminBulkDeleteView[*TestItem]{},
					),
				),
			)

			item1 := &TestItem{Name: "SeedOne", Category: "cat1", Order: 1, Active: true}
			item2 := &TestItem{Name: "SeedTwo", Category: "cat2", Order: 2, Active: true}
			permCRUDSeed(t, item1, item2)

			listURL := permCRUDBaseURL + "/apps/catalog/item/"
			addURL := permCRUDBaseURL + "/apps/catalog/item/add/"
			editURL := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, item1.ID)
			deleteURL := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, item1.ID)
			bulkDeletePath := permCRUDBaseURL + "/apps/catalog/item/delete/"
			bulkDeleteURL := fmt.Sprintf("%s?pk_list=%d", bulkDeletePath, item2.ID)

			assertDenied := func(label string, rec *httptest.ResponseRecorder, expectedNext string) {
				t.Helper()
				if tc.expectUnauth {
					permCRUDAssertLoginRedirect(t, label, rec, expectedNext)
				} else {
					permCRUDAssertReloginRedirect(t, label, rec, expectedNext)
				}
			}

			// --- LIST (GET + POST + Export) ---
			recListGet := env.Get(listURL)
			recListPost := env.PostForm(listURL, url.Values{})
			if tc.canList {
				if recListGet.Code != http.StatusOK {
					t.Errorf("GET list: got %d, want 200", recListGet.Code)
				}
				if recListPost.Code != http.StatusOK {
					t.Errorf("POST list (no action): got %d, want 200", recListPost.Code)
				}
			} else {
				assertDenied("GET list", recListGet, listURL)
				assertDenied("POST list", recListPost, listURL)
			}

			recExport := env.Get(listURL + "?_export=1")
			if tc.canList && tc.canExport {
				if recExport.Code != http.StatusOK || !strings.HasPrefix(recExport.Header().Get("Content-Type"), "text/plain") {
					t.Errorf("GET export allowed: got code=%d ct=%q, want 200 text/plain", recExport.Code, recExport.Header().Get("Content-Type"))
				}
			} else if tc.canList {
				if strings.HasPrefix(recExport.Header().Get("Content-Type"), "text/plain") ||
					strings.Contains(recExport.Header().Get("Content-Disposition"), "attachment") {
					t.Errorf("GET export without export perm leaked attachment: ct=%q cd=%q",
						recExport.Header().Get("Content-Type"), recExport.Header().Get("Content-Disposition"))
				}
			} else {
				assertDenied("GET export without view_list", recExport, listURL)
			}

			// --- CREATE (GET + POST) ---
			countBeforeCreate := permCRUDCountItems(t)
			recAddGet := env.Get(addURL)
			recAddPost := env.PostForm(addURL, permCRUDValidItemForm("CreatedItem", "newcat", 99))
			if tc.canCreate {
				if recAddGet.Code != http.StatusOK {
					t.Errorf("GET create: got %d, want 200", recAddGet.Code)
				}
				if recAddPost.Code != http.StatusSeeOther || recAddPost.Header().Get("Location") != listURL {
					t.Errorf("POST create: got (%d, %q), want (303, %q)", recAddPost.Code, recAddPost.Header().Get("Location"), listURL)
				}
				if got := permCRUDCountItems(t); got != countBeforeCreate+1 {
					t.Errorf("POST create DB count = %d, want %d", got, countBeforeCreate+1)
				}
				if addHooks != 1 {
					t.Errorf("HOOK_MODEL_ADD calls = %d, want 1", addHooks)
				}
			} else {
				assertDenied("GET create", recAddGet, addURL)
				assertDenied("POST create", recAddPost, addURL)
				if got := permCRUDCountItems(t); got != countBeforeCreate {
					t.Errorf("POST create WITHOUT perm mutated DB: count=%d, want %d", got, countBeforeCreate)
				}
				if addHooks != 0 {
					t.Errorf("HOOK_MODEL_ADD fired on denied POST: calls=%d", addHooks)
				}
			}

			// --- EDIT (GET + POST) ---
			recEditGet := env.Get(editURL)
			recEditPost := env.PostForm(editURL, permCRUDValidItemForm("MutatedName", "mutated", 77))
			if tc.canEdit {
				if recEditGet.Code != http.StatusOK {
					t.Errorf("GET edit: got %d, want 200", recEditGet.Code)
				}
				if recEditPost.Code != http.StatusSeeOther || recEditPost.Header().Get("Location") != listURL {
					t.Errorf("POST edit: got (%d, %q), want (303, %q)", recEditPost.Code, recEditPost.Header().Get("Location"), listURL)
				}
				if got := permCRUDGetItem(t, item1.ID).Name; got != "MutatedName" {
					t.Errorf("POST edit Name = %q, want 'MutatedName'", got)
				}
				if editHooks != 1 {
					t.Errorf("HOOK_MODEL_EDIT calls = %d, want 1", editHooks)
				}
			} else {
				assertDenied("GET edit", recEditGet, editURL)
				assertDenied("POST edit", recEditPost, editURL)
				if got := permCRUDGetItem(t, item1.ID).Name; got != "SeedOne" {
					t.Errorf("POST edit WITHOUT perm mutated DB: Name=%q, want 'SeedOne'", got)
				}
				if editHooks != 0 {
					t.Errorf("HOOK_MODEL_EDIT fired on denied POST: calls=%d", editHooks)
				}
			}

			// --- DELETE (GET + POST) ---
			recDelGet := env.Get(deleteURL)
			recDelPost := env.PostForm(deleteURL, url.Values{})
			if tc.canDelete {
				if recDelGet.Code != http.StatusOK {
					t.Errorf("GET delete: got %d, want 200", recDelGet.Code)
				}
				if recDelPost.Code != http.StatusSeeOther || recDelPost.Header().Get("Location") != listURL {
					t.Errorf("POST delete: got (%d, %q), want (303, %q)", recDelPost.Code, recDelPost.Header().Get("Location"), listURL)
				}
				if permCRUDItemExists(t, item1.ID) {
					t.Errorf("POST delete did not remove item1")
				}
				if deleteHooks != 1 {
					t.Errorf("HOOK_MODEL_DELETE calls = %d, want 1", deleteHooks)
				}
			} else {
				assertDenied("GET delete", recDelGet, deleteURL)
				assertDenied("POST delete", recDelPost, deleteURL)
				if !permCRUDItemExists(t, item1.ID) {
					t.Errorf("POST delete WITHOUT perm removed item1!")
				}
				if deleteHooks != 0 {
					t.Errorf("HOOK_MODEL_DELETE fired on denied POST: calls=%d", deleteHooks)
				}
			}

			// --- BULK DELETE (GET + POST) ---
			recBulkGet := env.Get(bulkDeleteURL)
			recBulkPost := env.PostForm(bulkDeleteURL, url.Values{})
			if tc.canBulkDelete {
				if recBulkGet.Code != http.StatusOK {
					t.Errorf("GET bulk delete: got %d, want 200", recBulkGet.Code)
				}
				if recBulkPost.Code != http.StatusSeeOther || recBulkPost.Header().Get("Location") != listURL {
					t.Errorf("POST bulk delete: got (%d, %q), want (303, %q)", recBulkPost.Code, recBulkPost.Header().Get("Location"), listURL)
				}
				if permCRUDItemExists(t, item2.ID) {
					t.Errorf("POST bulk delete did not remove item2")
				}
			} else {
				assertDenied("GET bulk delete", recBulkGet, bulkDeletePath)
				assertDenied("POST bulk delete", recBulkPost, bulkDeletePath)
				if !permCRUDItemExists(t, item2.ID) {
					t.Errorf("POST bulk delete WITHOUT perm removed item2!")
				}
			}
		})
	}
}

// -----------------------------------------------------------------------------
// 2. Custom / Additional Permissions on Views (BaseAdminView.Permissions)
//    across List, Create, Edit, Delete, and BulkDelete (both GET & POST).
// -----------------------------------------------------------------------------

func TestPermCRUD_CustomPermissionsOnAllViews(t *testing.T) {
	t.Run("create_edit_delete_bulkdelete_multi_custom_perms", func(t *testing.T) {
		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		// Grant ALL default admin CRUD perms, but NONE of the custom perms.
		perms.Grant(
			permCRUDAdminName+":access_admin",
			permCRUDAdminName+":view_list",
			permCRUDAdminName+":add",
			permCRUDAdminName+":edit",
			permCRUDAdminName+":delete",
			permCRUDAdminName+":bulk_actions",
		)

		var saveCalls, deleteCalls int

		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{ID: 20, Username: "customuser", LoggedIn: true, IsAdministrator: false}),
			withPermissions(perms),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				permCRUDFullModelConfig[*TestItem](
					ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
					AdminListView[*TestItem]{},
					AdminCreateView[*TestItem]{
						BaseAdminView: BaseAdminView[CreateableModel]{
							Permissions: []string{"custom:item_add", "custom:verified"},
						},
						SaveInstance: func(_ context.Context, inst *TestItem) error {
							saveCalls++
							return inst.Save()
						},
					},
					AdminEditView[*TestItem]{
						BaseAdminView: BaseAdminView[EditableModel[*TestItem]]{
							Permissions: []string{"custom:item_edit", "custom:verified"},
						},
						SaveInstance: func(_ context.Context, inst *TestItem) error {
							saveCalls++
							return inst.Save()
						},
					},
					AdminDeleteView[*TestItem]{
						BaseAdminView: BaseAdminView[DeleteableModel[*TestItem]]{
							Permissions: []string{"custom:item_delete", "custom:verified"},
						},
						DeleteInstances: func(_ context.Context, insts []*TestItem) error {
							deleteCalls++
							for _, inst := range insts {
								if err := inst.Delete(); err != nil {
									return err
								}
							}
							return nil
						},
					},
					AdminBulkDeleteView[*TestItem]{
						BaseAdminView: BaseAdminView[BulkDeleteableModel]{
							Permissions: []string{"custom:item_bulk_delete", "custom:verified"},
						},
						DeleteInstances: func(_ context.Context, insts []*TestItem) error {
							deleteCalls++
							for _, inst := range insts {
								if err := inst.Delete(); err != nil {
									return err
								}
							}
							return nil
						},
					},
				),
			),
		)

		item1 := &TestItem{Name: "One", Category: "c", Order: 1, Active: true}
		item2 := &TestItem{Name: "Two", Category: "c", Order: 2, Active: true}
		permCRUDSeed(t, item1, item2)

		addURL := permCRUDBaseURL + "/apps/catalog/item/add/"
		editURL := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, item1.ID)
		delURL := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, item1.ID)
		bulkPath := permCRUDBaseURL + "/apps/catalog/item/delete/"
		bulkURL := fmt.Sprintf("%s?pk_list=%d", bulkPath, item2.ID)

		// Default perms alone are NOT enough for any of Create/Edit/Delete/BulkDelete.
		permCRUDAssertReloginRedirect(t, "create GET default perms only", env.Get(addURL), addURL)
		permCRUDAssertReloginRedirect(t, "create POST default perms only", env.PostForm(addURL, permCRUDValidItemForm("X", "c", 1)), addURL)
		permCRUDAssertReloginRedirect(t, "edit GET default perms only", env.Get(editURL), editURL)
		permCRUDAssertReloginRedirect(t, "edit POST default perms only", env.PostForm(editURL, permCRUDValidItemForm("X", "c", 1)), editURL)
		permCRUDAssertReloginRedirect(t, "delete GET default perms only", env.Get(delURL), delURL)
		permCRUDAssertReloginRedirect(t, "delete POST default perms only", env.PostForm(delURL, url.Values{}), delURL)
		permCRUDAssertReloginRedirect(t, "bulk delete GET default perms only", env.Get(bulkURL), bulkPath)
		permCRUDAssertReloginRedirect(t, "bulk delete POST default perms only", env.PostForm(bulkURL, url.Values{}), bulkPath)
		if saveCalls != 0 || deleteCalls != 0 {
			t.Fatalf("callbacks ran on denied POSTs: saveCalls=%d deleteCalls=%d", saveCalls, deleteCalls)
		}

		// Partial custom perms (1 of 2) must STILL deny all 4 views.
		perms.Grant("custom:item_add", "custom:item_edit", "custom:item_delete", "custom:item_bulk_delete")
		permCRUDAssertReloginRedirect(t, "create GET partial custom", env.Get(addURL), addURL)
		permCRUDAssertReloginRedirect(t, "create POST partial custom", env.PostForm(addURL, permCRUDValidItemForm("X", "c", 1)), addURL)
		permCRUDAssertReloginRedirect(t, "edit GET partial custom", env.Get(editURL), editURL)
		permCRUDAssertReloginRedirect(t, "edit POST partial custom", env.PostForm(editURL, permCRUDValidItemForm("X", "c", 1)), editURL)
		permCRUDAssertReloginRedirect(t, "delete GET partial custom", env.Get(delURL), delURL)
		permCRUDAssertReloginRedirect(t, "delete POST partial custom", env.PostForm(delURL, url.Values{}), delURL)
		permCRUDAssertReloginRedirect(t, "bulk delete GET partial custom", env.Get(bulkURL), bulkPath)
		permCRUDAssertReloginRedirect(t, "bulk delete POST partial custom", env.PostForm(bulkURL, url.Values{}), bulkPath)
		if saveCalls != 0 || deleteCalls != 0 {
			t.Fatalf("callbacks ran on partially-permitted POSTs: saveCalls=%d deleteCalls=%d", saveCalls, deleteCalls)
		}

		// Granting second required custom perm (AND removing default CRUD perms) allows all 4 views.
		perms.Deny(permCRUDAdminName+":add", permCRUDAdminName+":edit", permCRUDAdminName+":delete")
		perms.Grant("custom:verified")

		if rec := env.Get(addURL); rec.Code != http.StatusOK {
			t.Errorf("create GET with both custom perms = %d, want 200", rec.Code)
		}
		if rec := env.PostForm(addURL, permCRUDValidItemForm("CreatedCustom", "c", 3)); rec.Code != http.StatusSeeOther {
			t.Errorf("create POST with both custom perms = %d, want 303", rec.Code)
		}
		if rec := env.Get(editURL); rec.Code != http.StatusOK {
			t.Errorf("edit GET with both custom perms = %d, want 200", rec.Code)
		}
		if rec := env.PostForm(editURL, permCRUDValidItemForm("EditedCustom", "c", 1)); rec.Code != http.StatusSeeOther {
			t.Errorf("edit POST with both custom perms = %d, want 303", rec.Code)
		}
		if rec := env.Get(delURL); rec.Code != http.StatusOK {
			t.Errorf("delete GET with both custom perms = %d, want 200", rec.Code)
		}
		if rec := env.PostForm(delURL, url.Values{}); rec.Code != http.StatusSeeOther {
			t.Errorf("delete POST with both custom perms = %d, want 303", rec.Code)
		}
		if rec := env.Get(bulkURL); rec.Code != http.StatusOK {
			t.Errorf("bulk delete GET with both custom perms = %d, want 200", rec.Code)
		}
		if rec := env.PostForm(bulkURL, url.Values{}); rec.Code != http.StatusSeeOther {
			t.Errorf("bulk delete POST with both custom perms = %d, want 303", rec.Code)
		}
		if saveCalls != 2 || deleteCalls != 2 {
			t.Errorf("expected saveCalls=2 deleteCalls=2, got saveCalls=%d deleteCalls=%d", saveCalls, deleteCalls)
		}
	})

	t.Run("list_view_custom_permissions_enforced", func(t *testing.T) {
		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		// Grant default staff:view_list, but NOT custom:view_items.
		perms.Grant(permCRUDAdminName+":access_admin", permCRUDAdminName+":view_list")

		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{ID: 21, Username: "listcustom", LoggedIn: true, IsAdministrator: false}),
			withPermissions(perms),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				permCRUDFullModelConfig[*TestItem](
					ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
					AdminListView[*TestItem]{
						BaseAdminView: BaseAdminView[ListableModel[*TestItem]]{
							Permissions: []string{"custom:view_items"},
						},
						FieldsView: FieldsView{Fields: []string{"Name"}},
					},
					AdminCreateView[*TestItem]{},
					AdminEditView[*TestItem]{},
					AdminDeleteView[*TestItem]{},
					AdminBulkDeleteView[*TestItem]{},
				),
			),
		)

		listURL := permCRUDBaseURL + "/apps/catalog/item/"

		// User lacks custom:view_items (only has default staff:view_list) -> MUST be denied!
		permCRUDAssertReloginRedirect(t, "list GET without custom:view_items", env.Get(listURL), listURL)
		permCRUDAssertReloginRedirect(t, "list POST without custom:view_items", env.PostForm(listURL, url.Values{}), listURL)

		// Revoke staff:view_list, grant custom:view_items -> MUST be allowed!
		perms.Deny(permCRUDAdminName + ":view_list")
		perms.Grant("custom:view_items")
		if rec := env.Get(listURL); rec.Code != http.StatusOK {
			t.Errorf("list GET with custom:view_items = %d, want 200", rec.Code)
		}
	})
}

// -----------------------------------------------------------------------------
// 3. List View POST Bypass Vectors: Inline Editable Columns & Bulk Actions
// -----------------------------------------------------------------------------

func TestPermCRUD_ListPOSTBypass_InlineEditAndBulkActions(t *testing.T) {
	t.Run("inline_editable_column_post_without_edit_perm", func(t *testing.T) {
		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		// User has ONLY view_list — NO edit permission!
		perms.Grant(permCRUDAdminName+":access_admin", permCRUDAdminName+":view_list")

		editableNameCol := list.EditableColumn[*TestItem](trans.S("Name"), list.EditableColumnConfig{
			FieldName: "Name",
		})

		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{ID: 30, Username: "readonly", LoggedIn: true, IsAdministrator: false}),
			withPermissions(perms),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				permCRUDFullModelConfig[*TestItem](
					ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
					AdminListView[*TestItem]{
						FieldsView: FieldsView{Fields: []string{"Category", "Name"}},
						Columns: map[string]list.ListColumn[*TestItem]{
							"Name": editableNameCol,
						},
					},
					AdminCreateView[*TestItem]{},
					AdminEditView[*TestItem]{},
					AdminDeleteView[*TestItem]{},
					AdminBulkDeleteView[*TestItem]{},
				),
			),
		)

		item := &TestItem{Name: "ProtectedName", Category: "books", Order: 1, Active: true}
		permCRUDSeed(t, item)

		listURL := permCRUDBaseURL + "/apps/catalog/item/"
		rowFieldName := fmt.Sprintf("row--%d-Name", item.ID)

		// GET must NOT expose editable input for user without edit perm.
		recGet := env.Get(listURL)
		if recGet.Code != http.StatusOK {
			t.Fatalf("GET list = %d, want 200", recGet.Code)
		}
		if env.ParseHTML(recGet).Find(fmt.Sprintf(`input[name="%s"]`, rowFieldName)).Length() != 0 {
			t.Errorf("GET list exposed inline edit input %q to user lacking edit permission", rowFieldName)
		}

		// Direct POST with inline-edit field MUST NOT mutate the database!
		recPost := env.PostForm(listURL, url.Values{
			rowFieldName: {"HackedViaListPOST"},
		})
		if got := permCRUDGetItem(t, item.ID).Name; got != "ProtectedName" {
			t.Errorf("SECURITY BYPASS: user with view_list ONLY mutated TestItem.Name via list POST! got=%q, want='ProtectedName' (POST status=%d, loc=%q)",
				got, recPost.Code, recPost.Header().Get("Location"))
		}
	})

	t.Run("inline_editable_column_post_blocked_when_disallow_edit", func(t *testing.T) {
		editableNameCol := list.EditableColumn[*TestItem](trans.S("Name"), list.EditableColumnConfig{
			FieldName: "Name",
		})

		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{ID: 1, Username: "superuser", LoggedIn: true, IsAdministrator: true}),
			withPermissions(newMockPermissionTester(true)),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&AppOptions{Name: "catalog"},
				LegacyModelOptions[*TestItem]{
					Name:         "item",
					Model:        &TestItem{},
					DisallowEdit: true,
					ListView: ListViewOptions[*TestItem]{
						ViewOptions: ViewOptions{Fields: []string{"Category", "Name"}},
						Columns: map[string]list.ListColumn[*TestItem]{
							"Name": editableNameCol,
						},
					},
				},
			),
		)

		item := &TestItem{Name: "ImmutableName", Category: "books", Order: 1, Active: true}
		permCRUDSeed(t, item)

		listURL := permCRUDBaseURL + "/apps/catalog/item/"
		rowFieldName := fmt.Sprintf("row--%d-Name", item.ID)

		recGet := env.Get(listURL)
		if recGet.Code != http.StatusOK {
			t.Fatalf("GET list = %d, want 200", recGet.Code)
		}
		if env.ParseHTML(recGet).Find(fmt.Sprintf(`input[name="%s"]`, rowFieldName)).Length() != 0 {
			t.Errorf("GET list exposed inline edit input %q when DisallowEdit=true", rowFieldName)
		}

		// POSTing inline edit data when DisallowEdit=true MUST NOT mutate DB even for superuser!
		recPost := env.PostForm(listURL, url.Values{
			rowFieldName: {"MutatedDespiteDisallowEdit"},
		})
		if got := permCRUDGetItem(t, item.ID).Name; got != "ImmutableName" {
			t.Errorf("SECURITY BYPASS: DisallowEdit=true bypassed via list inline-edit POST! got=%q, want='ImmutableName' (POST status=%d, loc=%q)",
				got, recPost.Code, recPost.Header().Get("Location"))
		}
	})

	t.Run("inline_editable_column_object_level_edit_deny_post_bypass", func(t *testing.T) {
		var deniedID int
		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		perms.CheckFunc = func(_ *http.Request, obj any, checkPerms ...string) bool {
			for _, p := range checkPerms {
				switch p {
				case permCRUDAdminName + ":access_admin", permCRUDAdminName + ":view_list":
					continue
				case permCRUDAdminName + ":edit":
					if it, ok := obj.(*TestItem); ok && it.ID == deniedID && deniedID != 0 {
						return false
					}
					return true
				default:
					return false
				}
			}
			return true
		}

		editableNameCol := list.EditableColumn[*TestItem](trans.S("Name"), list.EditableColumnConfig{
			FieldName: "Name",
			HasPermission: func(r *http.Request, _ attrs.Definitions, row attrs.Definer) bool {
				return permissions.HasObjectPermission(r, row, permCRUDAdminName+":edit")
			},
		})

		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{ID: 32, Username: "partialeditor", LoggedIn: true, IsAdministrator: false}),
			withPermissions(perms),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				permCRUDFullModelConfig[*TestItem](
					ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
					AdminListView[*TestItem]{
						FieldsView: FieldsView{Fields: []string{"Category", "Name"}},
						Columns: map[string]list.ListColumn[*TestItem]{
							"Name": editableNameCol,
						},
						Ordering: []string{"ID"},
					},
					AdminCreateView[*TestItem]{},
					AdminEditView[*TestItem]{},
					AdminDeleteView[*TestItem]{},
					AdminBulkDeleteView[*TestItem]{},
				),
			),
		)

		itemA := &TestItem{Name: "EditableA", Category: "open", Order: 1, Active: true}
		itemB := &TestItem{Name: "LockedB", Category: "locked", Order: 2, Active: true}
		permCRUDSeed(t, itemA, itemB)
		deniedID = itemB.ID

		listURL := permCRUDBaseURL + "/apps/catalog/item/"
		fieldA := fmt.Sprintf("row--%d-Name", itemA.ID)
		fieldB := fmt.Sprintf("row--%d-Name", itemB.ID)

		// GET shows input for A, hides input for B.
		recGet := env.Get(listURL)
		if recGet.Code != http.StatusOK {
			t.Fatalf("GET list = %d, want 200", recGet.Code)
		}
		doc := env.ParseHTML(recGet)
		if doc.Find(fmt.Sprintf(`input[name="%s"]`, fieldA)).Length() == 0 {
			t.Errorf("expected inline edit input %q for permitted Object A", fieldA)
		}
		if doc.Find(fmt.Sprintf(`input[name="%s"]`, fieldB)).Length() != 0 {
			t.Errorf("did not expect inline edit input %q for denied Object B", fieldB)
		}

		// POSTing values for both A and B MUST NOT mutate Object B!
		recPost := env.PostForm(listURL, url.Values{
			fieldA: {"UpdatedA"},
			fieldB: {"HackedObjectB"},
		})
		if gotB := permCRUDGetItem(t, itemB.ID).Name; gotB != "LockedB" {
			t.Errorf("SECURITY BYPASS: object-level edit denial bypassed via list inline-edit POST! Object B Name=%q, want 'LockedB' (POST status=%d)",
				gotB, recPost.Code)
		}
	})

	t.Run("bulk_action_post_cannot_bypass_missing_perms", func(t *testing.T) {
		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		perms.Grant(permCRUDAdminName+":access_admin", permCRUDAdminName+":view_list")

		customAct := &permCRUDBulkAction{
			id:    "deactivate",
			perms: []string{"custom:deactivate"},
		}

		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{ID: 31, Username: "viewer", LoggedIn: true, IsAdministrator: false}),
			withPermissions(perms),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				permCRUDFullModelConfig[*TestItem](
					ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
					AdminListView[*TestItem]{
						FieldsView: FieldsView{Fields: []string{"Name", "Active"}},
						BulkActions: []BulkAction[*TestItem]{
							customAct,
							BulkActionDelete[*TestItem](),
						},
					},
					AdminCreateView[*TestItem]{},
					AdminEditView[*TestItem]{},
					AdminDeleteView[*TestItem]{},
					AdminBulkDeleteView[*TestItem]{},
				),
			),
		)

		item := &TestItem{Name: "BulkTarget", Category: "c", Order: 1, Active: true}
		permCRUDSeed(t, item)
		listURL := permCRUDBaseURL + "/apps/catalog/item/"

		// 1. Without bulk_actions perm -> POSTing custom action or delete action does NOT execute.
		_ = env.PostForm(listURL, url.Values{
			"list_action":      {"deactivate"},
			"list__row_select": {fmt.Sprint(item.ID)},
		})
		if customAct.execCalls != 0 || !permCRUDGetItem(t, item.ID).Active {
			t.Errorf("custom bulk action executed without bulk_actions perm: calls=%d active=%v",
				customAct.execCalls, permCRUDGetItem(t, item.ID).Active)
		}

		recDelAct := env.PostForm(listURL, url.Values{
			"list_action":      {"delete"},
			"list__row_select": {fmt.Sprint(item.ID)},
		})
		if strings.Contains(recDelAct.Header().Get("Location"), "/delete/") {
			t.Errorf("delete bulk action redirected to bulk delete without bulk_actions/delete perm: loc=%q",
				recDelAct.Header().Get("Location"))
		}

		// 2. Grant bulk_actions ONLY (still lacking custom:deactivate and staff:delete).
		perms.Grant(permCRUDAdminName + ":bulk_actions")
		_ = env.PostForm(listURL, url.Values{
			"list_action":      {"deactivate"},
			"list__row_select": {fmt.Sprint(item.ID)},
		})
		if customAct.execCalls != 0 || !permCRUDGetItem(t, item.ID).Active {
			t.Errorf("custom bulk action executed without custom:deactivate perm: calls=%d", customAct.execCalls)
		}
		recDelAct2 := env.PostForm(listURL, url.Values{
			"list_action":      {"delete"},
			"list__row_select": {fmt.Sprint(item.ID)},
		})
		if strings.Contains(recDelAct2.Header().Get("Location"), "/delete/") {
			t.Errorf("delete bulk action redirected without staff:delete perm: loc=%q",
				recDelAct2.Header().Get("Location"))
		}

		// 3. Grant custom:deactivate -> custom action now executes.
		perms.Grant("custom:deactivate")
		recOK := env.PostForm(listURL, url.Values{
			"list_action":      {"deactivate"},
			"list__row_select": {fmt.Sprint(item.ID)},
		})
		if recOK.Code != http.StatusSeeOther || customAct.execCalls != 1 || permCRUDGetItem(t, item.ID).Active {
			t.Errorf("custom bulk action failed after granting perms: code=%d calls=%d active=%v",
				recOK.Code, customAct.execCalls, permCRUDGetItem(t, item.ID).Active)
		}
	})
}

// -----------------------------------------------------------------------------
// 4. Object-Level Permissions (HasObjectPermission)
//    - Model-level allowed, object B denied (GET, POST, UI)
//    - Model-level denied, object A allowed (GET, POST, UI)
//    - Create view passes newly allocated instance to HasObjectPermission
// -----------------------------------------------------------------------------

func TestPermCRUD_ObjectLevelPermissions(t *testing.T) {
	t.Run("model_perm_allowed_object_B_denied_for_edit_and_delete", func(t *testing.T) {
		var deniedID int

		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		perms.CheckFunc = func(_ *http.Request, obj any, checkPerms ...string) bool {
			for _, p := range checkPerms {
				switch p {
				case permCRUDAdminName + ":access_admin", permCRUDAdminName + ":view_list":
					continue
				case permCRUDAdminName + ":edit", permCRUDAdminName + ":delete":
					// Model-level (prototype ID==0) and Object A allowed; Object B denied.
					if it, ok := obj.(*TestItem); ok {
						if it.ID == deniedID && deniedID != 0 {
							return false
						}
						return true
					}
					return true
				default:
					return false
				}
			}
			return true
		}

		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{ID: 40, Username: "objscoped", LoggedIn: true, IsAdministrator: false}),
			withPermissions(perms),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				permCRUDFullModelConfig[*TestItem](
					ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
					AdminListView[*TestItem]{
						FieldsView: FieldsView{Fields: []string{"Name", "Category"}},
						Ordering:   []string{"ID"},
					},
					AdminCreateView[*TestItem]{},
					AdminEditView[*TestItem]{},
					AdminDeleteView[*TestItem]{},
					AdminBulkDeleteView[*TestItem]{},
				),
			),
		)

		itemA := &TestItem{Name: "ObjectA", Category: "open", Order: 1, Active: true}
		itemB := &TestItem{Name: "ObjectB", Category: "locked", Order: 2, Active: true}
		permCRUDSeed(t, itemA, itemB)
		deniedID = itemB.ID

		listURL := permCRUDBaseURL + "/apps/catalog/item/"
		editA := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, itemA.ID)
		editB := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, itemB.ID)
		delA := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, itemA.ID)
		delB := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, itemB.ID)
		bulkPath := permCRUDBaseURL + "/apps/catalog/item/delete/"
		bulkMixed := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", bulkPath, itemA.ID, itemB.ID)

		// List UI shows edit link for Object A, hides edit link for Object B.
		recList := env.Get(listURL)
		if recList.Code != http.StatusOK {
			t.Fatalf("GET list = %d, want 200", recList.Code)
		}
		docList := env.ParseHTML(recList)
		if docList.Find(fmt.Sprintf(`a[href="%s"]`, editA)).Length() == 0 {
			t.Errorf("expected list view to render edit link %q for allowed Object A", editA)
		}
		if docList.Find(fmt.Sprintf(`a[href="%s"]`, editB)).Length() != 0 {
			t.Errorf("expected list view to hide edit link %q for denied Object B", editB)
		}

		// Edit: Object A allowed (GET + POST), Object B rejected (GET + POST, DB untouched).
		if rec := env.Get(editA); rec.Code != http.StatusOK {
			t.Errorf("GET edit Object A = %d, want 200", rec.Code)
		}
		if rec := env.PostForm(editA, permCRUDValidItemForm("ObjectAEdited", "open", 1)); rec.Code != http.StatusSeeOther {
			t.Errorf("POST edit Object A = %d, want 303", rec.Code)
		}
		if got := permCRUDGetItem(t, itemA.ID).Name; got != "ObjectAEdited" {
			t.Errorf("Object A Name = %q, want 'ObjectAEdited'", got)
		}

		permCRUDAssertReloginRedirect(t, "GET edit Object B", env.Get(editB), editB)
		permCRUDAssertReloginRedirect(t, "POST edit Object B", env.PostForm(editB, permCRUDValidItemForm("HackedB", "locked", 2)), editB)
		if got := permCRUDGetItem(t, itemB.ID).Name; got != "ObjectB" {
			t.Errorf("denied Object B was mutated: Name=%q, want 'ObjectB'", got)
		}

		// Delete: Object B rejected (GET + POST), mixed BulkDelete [A, B] rejected (GET + POST).
		permCRUDAssertReloginRedirect(t, "GET delete Object B", env.Get(delB), delB)
		permCRUDAssertReloginRedirect(t, "POST delete Object B", env.PostForm(delB, url.Values{}), delB)
		permCRUDAssertReloginRedirect(t, "GET bulk delete [A,B]", env.Get(bulkMixed), bulkPath)
		permCRUDAssertReloginRedirect(t, "POST bulk delete [A,B]", env.PostForm(bulkMixed, url.Values{}), bulkPath)
		if !permCRUDItemExists(t, itemA.ID) || !permCRUDItemExists(t, itemB.ID) {
			t.Fatalf("denied delete/bulk-delete unexpectedly removed records")
		}

		// Delete: Object A allowed (GET + POST).
		if rec := env.Get(delA); rec.Code != http.StatusOK {
			t.Errorf("GET delete Object A = %d, want 200", rec.Code)
		}
		if rec := env.PostForm(delA, url.Values{}); rec.Code != http.StatusSeeOther {
			t.Errorf("POST delete Object A = %d, want 303", rec.Code)
		}
		if permCRUDItemExists(t, itemA.ID) {
			t.Errorf("allowed Object A was not deleted")
		}
		if !permCRUDItemExists(t, itemB.ID) {
			t.Errorf("denied Object B was deleted")
		}
	})

	t.Run("edit_page_delete_link_respects_object_level_delete_deny", func(t *testing.T) {
		// User CAN edit both A and B, has model-level delete (prototype allowed),
		// CAN delete A, CANNOT delete B.
		// On B's edit page, the Delete button MUST be hidden (and delete URL rejected).
		var undeletableID int

		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		perms.CheckFunc = func(_ *http.Request, obj any, checkPerms ...string) bool {
			for _, p := range checkPerms {
				switch p {
				case permCRUDAdminName + ":access_admin", permCRUDAdminName + ":edit":
					continue
				case permCRUDAdminName + ":delete":
					if it, ok := obj.(*TestItem); ok {
						return it.ID != undeletableID
					}
					return true
				default:
					return false
				}
			}
			return true
		}

		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{ID: 41, Username: "editnodeleteB", LoggedIn: true, IsAdministrator: false}),
			withPermissions(perms),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				permCRUDFullModelConfig[*TestItem](
					ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
					AdminListView[*TestItem]{},
					AdminCreateView[*TestItem]{},
					AdminEditView[*TestItem]{},
					AdminDeleteView[*TestItem]{},
					AdminBulkDeleteView[*TestItem]{},
				),
			),
		)

		itemA := &TestItem{Name: "DeletableA", Category: "a", Order: 1}
		itemB := &TestItem{Name: "UndeletableB", Category: "b", Order: 2}
		permCRUDSeed(t, itemA, itemB)
		undeletableID = itemB.ID

		// Edit A shows Delete link.
		recEditA := env.Get(fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, itemA.ID))
		if recEditA.Code != http.StatusOK {
			t.Fatalf("GET edit A = %d, want 200", recEditA.Code)
		}
		if env.ParseHTML(recEditA).Find(`div.form-buttons a.button.danger`).Length() == 0 {
			t.Errorf("expected Delete link on edit page for deletable Object A")
		}

		// Edit B MUST hide Delete link because object-level delete is denied on B.
		recEditB := env.Get(fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, itemB.ID))
		if recEditB.Code != http.StatusOK {
			t.Fatalf("GET edit B = %d, want 200", recEditB.Code)
		}
		if env.ParseHTML(recEditB).Find(`div.form-buttons a.button.danger`).Length() != 0 {
			t.Errorf("edit.tmpl showed Delete link for Object B despite object-level delete denial (template checks $model.GetObject instead of instance)")
		}

		// Direct GET/POST to delete B is rejected.
		delB := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, itemB.ID)
		permCRUDAssertReloginRedirect(t, "GET delete B", env.Get(delB), delB)
		permCRUDAssertReloginRedirect(t, "POST delete B", env.PostForm(delB, url.Values{}), delB)
		if !permCRUDItemExists(t, itemB.ID) {
			t.Errorf("Object B was deleted despite object-level denial")
		}
	})

	t.Run("no_model_perm_but_has_object_level_edit_and_delete", func(t *testing.T) {
		// User LACKS model-level edit & delete (obj==nil or prototype ID==0 returns FALSE),
		// but HAS object-level edit & delete specifically on Object A (ID == allowedID).
		var allowedID int

		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		perms.CheckFunc = func(_ *http.Request, obj any, checkPerms ...string) bool {
			for _, p := range checkPerms {
				switch p {
				case permCRUDAdminName + ":access_admin", permCRUDAdminName + ":view_list":
					continue
				case permCRUDAdminName + ":edit", permCRUDAdminName + ":delete":
					it, ok := obj.(*TestItem)
					if !ok || it == nil || it.ID == 0 || it.ID != allowedID {
						return false
					}
					continue
				default:
					return false
				}
			}
			return true
		}

		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{ID: 42, Username: "owneronly", LoggedIn: true, IsAdministrator: false}),
			withPermissions(perms),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				permCRUDFullModelConfig[*TestItem](
					ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
					AdminListView[*TestItem]{
						FieldsView: FieldsView{Fields: []string{"Name"}},
						Ordering:   []string{"ID"},
					},
					AdminCreateView[*TestItem]{},
					AdminEditView[*TestItem]{},
					AdminDeleteView[*TestItem]{},
					AdminBulkDeleteView[*TestItem]{},
				),
			),
		)

		itemA := &TestItem{Name: "OwnedA", Category: "mine", Order: 1, Active: true}
		itemB := &TestItem{Name: "OtherB", Category: "theirs", Order: 2, Active: true}
		permCRUDSeed(t, itemA, itemB)
		allowedID = itemA.ID

		listURL := permCRUDBaseURL + "/apps/catalog/item/"
		editA := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, itemA.ID)
		editB := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, itemB.ID)
		delA := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, itemA.ID)
		delB := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, itemB.ID)

		// List view shows edit link for Object A, not for Object B.
		recList := env.Get(listURL)
		if recList.Code != http.StatusOK {
			t.Fatalf("GET list = %d, want 200", recList.Code)
		}
		docList := env.ParseHTML(recList)
		if docList.Find(fmt.Sprintf(`a[href="%s"]`, editA)).Length() == 0 {
			t.Errorf("expected edit link for object-level-permitted Object A")
		}
		if docList.Find(fmt.Sprintf(`a[href="%s"]`, editB)).Length() != 0 {
			t.Errorf("did not expect edit link for denied Object B")
		}

		// Edit A succeeds (GET + POST) even without model-level edit perm.
		recEditA := env.Get(editA)
		if recEditA.Code != http.StatusOK {
			t.Fatalf("GET edit Object A (object-level only) = %d, want 200", recEditA.Code)
		}
		// Edit page for A should show Delete button because user has object-level delete on A.
		if env.ParseHTML(recEditA).Find(`div.form-buttons a.button.danger`).Length() == 0 {
			t.Errorf("edit.tmpl hid Delete link for Object A despite object-level delete permission (template checks $model.GetObject instead of instance)")
		}
		if rec := env.PostForm(editA, permCRUDValidItemForm("OwnedAUpdated", "mine", 1)); rec.Code != http.StatusSeeOther {
			t.Errorf("POST edit Object A (object-level only) = %d, want 303", rec.Code)
		}
		if got := permCRUDGetItem(t, itemA.ID).Name; got != "OwnedAUpdated" {
			t.Errorf("Object A Name = %q, want 'OwnedAUpdated'", got)
		}

		// Edit B rejected (GET + POST).
		permCRUDAssertReloginRedirect(t, "GET edit Object B", env.Get(editB), editB)
		permCRUDAssertReloginRedirect(t, "POST edit Object B", env.PostForm(editB, permCRUDValidItemForm("HackedB", "theirs", 2)), editB)
		if got := permCRUDGetItem(t, itemB.ID).Name; got != "OtherB" {
			t.Errorf("Object B mutated: Name=%q, want 'OtherB'", got)
		}

		// Delete B rejected (GET + POST).
		permCRUDAssertReloginRedirect(t, "GET delete Object B", env.Get(delB), delB)
		permCRUDAssertReloginRedirect(t, "POST delete Object B", env.PostForm(delB, url.Values{}), delB)
		if !permCRUDItemExists(t, itemB.ID) {
			t.Errorf("Object B deleted despite lacking permission")
		}

		// Delete A succeeds (GET + POST) even without model-level delete perm.
		if rec := env.Get(delA); rec.Code != http.StatusOK {
			t.Errorf("GET delete Object A (object-level only) = %d, want 200", rec.Code)
		}
		if rec := env.PostForm(delA, url.Values{}); rec.Code != http.StatusSeeOther {
			t.Errorf("POST delete Object A (object-level only) = %d, want 303", rec.Code)
		}
		if permCRUDItemExists(t, itemA.ID) {
			t.Errorf("Object A was not deleted")
		}
	})

	t.Run("create_view_passes_new_instance_to_has_object_permission", func(t *testing.T) {
		var allowCategory string
		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		perms.CheckFunc = func(_ *http.Request, obj any, checkPerms ...string) bool {
			for _, p := range checkPerms {
				if p == permCRUDAdminName+":access_admin" {
					continue
				}
				if p == permCRUDAdminName+":add" {
					it, ok := obj.(*TestItem)
					return ok && it != nil && it.Category == allowCategory
				}
				return false
			}
			return true
		}

		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{ID: 43, Username: "scopedcreate", LoggedIn: true, IsAdministrator: false}),
			withPermissions(perms),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				permCRUDFullModelConfig[*TestItem](
					ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
					AdminListView[*TestItem]{},
					AdminCreateView[*TestItem]{
						NewInstance: func(_ *http.Request, _ *Admin, _ CreateableModel) *TestItem {
							return &TestItem{Category: "tenant-alpha"}
						},
					},
					AdminEditView[*TestItem]{},
					AdminDeleteView[*TestItem]{},
					AdminBulkDeleteView[*TestItem]{},
				),
			),
		)

		addURL := permCRUDBaseURL + "/apps/catalog/item/add/"

		// Denied when NewInstance category does not match allowed category.
		allowCategory = "tenant-beta"
		permCRUDAssertReloginRedirect(t, "create GET denied by NewInstance category", env.Get(addURL), addURL)
		permCRUDAssertReloginRedirect(t, "create POST denied by NewInstance category", env.PostForm(addURL, permCRUDValidItemForm("Blocked", "tenant-alpha", 1)), addURL)
		if permCRUDCountItems(t) != 0 {
			t.Fatalf("expected 0 items persisted on denied create POST")
		}

		// Allowed when NewInstance category matches.
		allowCategory = "tenant-alpha"
		if rec := env.Get(addURL); rec.Code != http.StatusOK {
			t.Errorf("create GET allowed by NewInstance category = %d, want 200", rec.Code)
		}
		if rec := env.PostForm(addURL, permCRUDValidItemForm("Allowed", "tenant-alpha", 1)); rec.Code != http.StatusSeeOther {
			t.Errorf("create POST allowed by NewInstance category = %d, want 303", rec.Code)
		}
		if permCRUDCountItems(t) != 1 {
			t.Errorf("expected 1 item persisted on allowed create POST, got %d", permCRUDCountItems(t))
		}
	})
}

// -----------------------------------------------------------------------------
// 5. Combination of DisallowCreate / DisallowEdit / DisallowDelete / DisallowList
//    flags with permissions (even superusers/admins with all perms must be blocked)
// -----------------------------------------------------------------------------

func TestPermCRUD_DisallowFlagsBlockSuperuserAndAllPerms(t *testing.T) {
	users := []struct {
		name  string
		user  *TestUser
		perms func() *mockPermissionTester
	}{
		{
			name: "superuser_all_perms",
			user: &TestUser{ID: 1, Username: "superuser", LoggedIn: true, IsAdministrator: true},
			perms: func() *mockPermissionTester {
				return newMockPermissionTester(true)
			},
		},
		{
			name: "nonadmin_explicit_all_perms",
			user: &TestUser{ID: 2, Username: "fullstaff", LoggedIn: true, IsAdministrator: false},
			perms: func() *mockPermissionTester {
				p := newMockPermissionTester(false)
				p.AllowAdmin = false
				p.Grant(
					permCRUDAdminName+":access_admin",
					permCRUDAdminName+":view_list",
					permCRUDAdminName+":add",
					permCRUDAdminName+":edit",
					permCRUDAdminName+":delete",
					permCRUDAdminName+":bulk_actions",
					permCRUDAdminName+":export",
				)
				return p
			},
		},
	}

	for _, uc := range users {
		t.Run(uc.name+"/disallow_create_edit_delete", func(t *testing.T) {
			env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
				withUser(uc.user),
				withPermissions(uc.perms()),
				withOnlyAppModels("catalog", &TestItem{}),
				withAdminApp(&AppOptions{Name: "catalog", RegisterToAdminMenu: true},
					LegacyModelOptions[*TestItem]{
						Name:                "item",
						Model:               &TestItem{},
						RegisterToAdminMenu: true,
						DisallowCreate:      true,
						DisallowEdit:        true,
						DisallowDelete:      true,
						ListView: ListViewOptions[*TestItem]{
							ViewOptions: ViewOptions{Fields: []string{"Name", "Category"}},
							BulkActions: []BulkAction[*TestItem]{BulkActionDelete[*TestItem]()},
						},
					},
				),
			)

			item := &TestItem{Name: "LockedItem", Category: "fixed", Order: 1, Active: true}
			permCRUDSeed(t, item)

			listURL := permCRUDBaseURL + "/apps/catalog/item/"
			addURL := permCRUDBaseURL + "/apps/catalog/item/add/"
			editURL := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, item.ID)
			delURL := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, item.ID)
			bulkURL := fmt.Sprintf("%s/apps/catalog/item/delete/?pk_list=%d", permCRUDBaseURL, item.ID)

			// CanModelURL checks
			if !env.Admin.CanModelURL(&TestItem{}, URL_INDEX) {
				t.Error("expected URL_INDEX allowed")
			}
			for _, u := range []string{URL_ADD, URL_EDIT, URL_DELETE, URL_BULK_DELETE} {
				if env.Admin.CanModelURL(&TestItem{}, u) {
					t.Errorf("expected CanModelURL(%q) == false when disallowed", u)
				}
			}

			// List view succeeds and hides Add button, Edit links, and BulkActionDelete button.
			recList := env.Get(listURL)
			if recList.Code != http.StatusOK {
				t.Fatalf("GET list = %d, want 200", recList.Code)
			}
			docList := env.ParseHTML(recList)
			if docList.Find(fmt.Sprintf(`a[href="%s"]`, addURL)).Length() != 0 {
				t.Error("Add button rendered despite DisallowCreate=true")
			}
			if docList.Find(fmt.Sprintf(`a[href="%s"]`, editURL)).Length() != 0 {
				t.Error("Edit link rendered despite DisallowEdit=true")
			}
			if docList.Find(`button[name="list_action"][value="delete"]`).Length() != 0 {
				t.Error("BulkActionDelete button rendered despite DisallowDelete=true")
			}

			// Disallowed endpoints MUST return 404 on BOTH GET and POST, with zero DB changes.
			for _, ep := range []struct {
				label string
				rec   *httptest.ResponseRecorder
			}{
				{"GET add", env.Get(addURL)},
				{"POST add", env.PostForm(addURL, permCRUDValidItemForm("Injected", "x", 9))},
				{"GET edit", env.Get(editURL)},
				{"POST edit", env.PostForm(editURL, permCRUDValidItemForm("Mutated", "x", 9))},
				{"GET delete", env.Get(delURL)},
				{"POST delete", env.PostForm(delURL, url.Values{})},
				{"GET bulk_delete", env.Get(bulkURL)},
				{"POST bulk_delete", env.PostForm(bulkURL, url.Values{})},
			} {
				if ep.rec.Code != http.StatusNotFound {
					t.Errorf("%s: got status %d, want 404 Not Found", ep.label, ep.rec.Code)
				}
			}

			if permCRUDCountItems(t) != 1 || permCRUDGetItem(t, item.ID).Name != "LockedItem" {
				t.Errorf("DB mutated despite DisallowCreate/Edit/Delete!")
			}
		})

		t.Run(uc.name+"/disallow_delete_hides_edit_delete_button", func(t *testing.T) {
			env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
				withUser(uc.user),
				withPermissions(uc.perms()),
				withOnlyAppModels("catalog", &TestItem{}),
				withAdminApp(&AppOptions{Name: "catalog"},
					LegacyModelOptions[*TestItem]{
						Name:           "item",
						Model:          &TestItem{},
						DisallowDelete: true,
						ListView:       ListViewOptions[*TestItem]{ViewOptions: ViewOptions{Fields: []string{"Name"}}},
						EditView:       FormViewOptions[*TestItem]{ViewOptions: ViewOptions{Fields: []string{"Name", "Category", "Order", "Active"}}},
					},
				),
			)

			item := &TestItem{Name: "EditableNotDeletable", Category: "c", Order: 1}
			permCRUDSeed(t, item)

			editURL := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, item.ID)
			delURL := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, item.ID)

			recEdit := env.Get(editURL)
			if recEdit.Code != http.StatusOK {
				t.Fatalf("GET edit = %d, want 200", recEdit.Code)
			}
			if env.ParseHTML(recEdit).Find(`div.form-buttons a.button.danger`).Length() != 0 {
				t.Error("Edit page rendered Delete button despite DisallowDelete=true")
			}

			if rec := env.Get(delURL); rec.Code != http.StatusNotFound {
				t.Errorf("GET delete with DisallowDelete=true = %d, want 404", rec.Code)
			}
			if rec := env.PostForm(delURL, url.Values{}); rec.Code != http.StatusNotFound {
				t.Errorf("POST delete with DisallowDelete=true = %d, want 404", rec.Code)
			}
			if !permCRUDItemExists(t, item.ID) {
				t.Error("item deleted despite DisallowDelete=true")
			}
		})

		t.Run(uc.name+"/disallow_list_blocks_index_and_hides_menu", func(t *testing.T) {
			env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
				withUser(uc.user),
				withPermissions(uc.perms()),
				withOnlyAppModels("catalog", &TestItem{}),
				withAdminApp(&AppOptions{Name: "catalog", RegisterToAdminMenu: true},
					LegacyModelOptions[*TestItem]{
						Name:                "item",
						Model:               &TestItem{},
						RegisterToAdminMenu: true,
						DisallowList:        true,
						AddView:             FormViewOptions[*TestItem]{ViewOptions: ViewOptions{Fields: []string{"Name", "Category", "Order", "Active"}}},
					},
				),
			)

			listURL := permCRUDBaseURL + "/apps/catalog/item/"
			addURL := permCRUDBaseURL + "/apps/catalog/item/add/"

			if env.Admin.CanModelURL(&TestItem{}, URL_INDEX) {
				t.Error("expected CanModelURL(URL_INDEX) == false when DisallowList=true")
			}
			itemDef := env.Admin.FindDefinition(&TestItem{})
			if menuItem := itemDef.GetMenuItem(httptest.NewRequest(http.MethodGet, permCRUDBaseURL+"/", nil)); menuItem != nil {
				t.Errorf("expected nil menu item when DisallowList=true, got %#v", menuItem)
			}

			// List GET & POST must be blocked (404/405, never 200).
			recListGet := env.Get(listURL)
			if recListGet.Code != http.StatusNotFound && recListGet.Code != http.StatusMethodNotAllowed {
				t.Errorf("GET list with DisallowList=true = %d, want 404/405", recListGet.Code)
			}
			recListPost := env.PostForm(listURL, url.Values{})
			if recListPost.Code != http.StatusNotFound && recListPost.Code != http.StatusMethodNotAllowed {
				t.Errorf("POST list with DisallowList=true = %d, want 404/405", recListPost.Code)
			}

			// Create is NOT disallowed, so it still works and redirects to home instead of index.
			if rec := env.Get(addURL); rec.Code != http.StatusOK {
				t.Errorf("GET add when only DisallowList=true = %d, want 200", rec.Code)
			}
			recAddPost := env.PostForm(addURL, permCRUDValidItemForm("NoListItem", "c", 1))
			if recAddPost.Code != http.StatusSeeOther || recAddPost.Header().Get("Location") != permCRUDBaseURL+"/" {
				t.Errorf("POST add when DisallowList=true = (%d, %q), want (303, %q)",
					recAddPost.Code, recAddPost.Header().Get("Location"), permCRUDBaseURL+"/")
			}
		})

		t.Run(uc.name+"/disallow_all_four_flags", func(t *testing.T) {
			env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
				withUser(uc.user),
				withPermissions(uc.perms()),
				withOnlyAppModels("catalog", &TestItem{}),
				withAdminApp(&AppOptions{Name: "catalog"},
					LegacyModelOptions[*TestItem]{
						Name:           "item",
						Model:          &TestItem{},
						DisallowList:   true,
						DisallowCreate: true,
						DisallowEdit:   true,
						DisallowDelete: true,
					},
				),
			)

			item := &TestItem{Name: "CompletelyLocked", Category: "c", Order: 1}
			permCRUDSeed(t, item)

			endpoints := []string{
				permCRUDBaseURL + "/apps/catalog/item/",
				permCRUDBaseURL + "/apps/catalog/item/add/",
				fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, item.ID),
				fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, item.ID),
				fmt.Sprintf("%s/apps/catalog/item/delete/?pk_list=%d", permCRUDBaseURL, item.ID),
			}
			for _, ep := range endpoints {
				if rec := env.Get(ep); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
					t.Errorf("GET %s with all Disallow* flags = %d, want 404/405", ep, rec.Code)
				}
				if rec := env.PostForm(ep, permCRUDValidItemForm("X", "y", 2)); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
					t.Errorf("POST %s with all Disallow* flags = %d, want 404/405", ep, rec.Code)
				}
			}
			if permCRUDCountItems(t) != 1 || permCRUDGetItem(t, item.ID).Name != "CompletelyLocked" {
				t.Error("DB mutated despite all Disallow* flags enabled")
			}
		})
	}
}

// -----------------------------------------------------------------------------
// 6. UI Action Visibility vs Endpoint Enforcement
// -----------------------------------------------------------------------------

func TestPermCRUD_UIActionVisibilityVsEndpointEnforcement(t *testing.T) {
	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.Grant(permCRUDAdminName + ":access_admin")

	env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
		withUser(&TestUser{ID: 50, Username: "uiuser", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			permCRUDFullModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminListView[*TestItem]{
					FieldsView:  FieldsView{Fields: []string{"Name", "Category"}},
					BulkActions: []BulkAction[*TestItem]{BulkActionDelete[*TestItem]()},
				},
				AdminCreateView[*TestItem]{},
				AdminEditView[*TestItem]{},
				AdminDeleteView[*TestItem]{},
				AdminBulkDeleteView[*TestItem]{},
			),
		),
	)

	item := &TestItem{Name: "VisibleItem", Category: "tools", Order: 1, Active: true}
	permCRUDSeed(t, item)

	homeURL := permCRUDBaseURL + "/"
	listURL := permCRUDBaseURL + "/apps/catalog/item/"
	addURL := permCRUDBaseURL + "/apps/catalog/item/add/"
	editURL := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, item.ID)
	delURL := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, item.ID)
	bulkPath := permCRUDBaseURL + "/apps/catalog/item/delete/"
	bulkURL := fmt.Sprintf("%s?pk_list=%d", bulkPath, item.ID)

	// Step 1: Only access_admin -> sidebar hides model link, AND direct GET/POST list rejected.
	recHome := env.Get(homeURL)
	if recHome.Code != http.StatusOK {
		t.Fatalf("GET home = %d, want 200", recHome.Code)
	}
	if env.ParseHTML(recHome).Find(fmt.Sprintf(`a[href="%s"]`, listURL)).Length() != 0 {
		t.Error("sidebar menu showed model list link without view_list perm")
	}
	permCRUDAssertReloginRedirect(t, "direct GET list", env.Get(listURL), listURL)
	permCRUDAssertReloginRedirect(t, "direct POST list", env.PostForm(listURL, url.Values{}), listURL)

	// Step 2: Grant view_list ONLY -> sidebar shows model link; list page hides Add, Edit links,
	// BulkActionDelete, Export; AND direct GET/POST to Add, Edit, Delete, BulkDelete all rejected.
	perms.Grant(permCRUDAdminName + ":view_list")
	recHome2 := env.Get(homeURL)
	if env.ParseHTML(recHome2).Find(fmt.Sprintf(`a[href="%s"]`, listURL)).Length() == 0 {
		t.Error("sidebar menu did not show model list link after granting view_list")
	}

	recList := env.Get(listURL)
	if recList.Code != http.StatusOK {
		t.Fatalf("GET list = %d, want 200", recList.Code)
	}
	docList := env.ParseHTML(recList)
	if docList.Find(fmt.Sprintf(`a[href="%s"]`, addURL)).Length() != 0 {
		t.Error("list view showed Add link without add perm")
	}
	if docList.Find(fmt.Sprintf(`a[href="%s"]`, editURL)).Length() != 0 {
		t.Error("list view showed Edit link without edit perm")
	}
	if docList.Find(`button[name="list_action"][value="delete"]`).Length() != 0 {
		t.Error("list view showed BulkActionDelete button without bulk_actions/delete perms")
	}
	if docList.Find(`a.navigation__action[href*="_export=1"]`).Length() != 0 {
		t.Error("list view showed Export link without export perm")
	}

	// Direct endpoint enforcement for every hidden action
	permCRUDAssertReloginRedirect(t, "direct GET add", env.Get(addURL), addURL)
	permCRUDAssertReloginRedirect(t, "direct POST add", env.PostForm(addURL, permCRUDValidItemForm("Nope", "c", 2)), addURL)
	permCRUDAssertReloginRedirect(t, "direct GET edit", env.Get(editURL), editURL)
	permCRUDAssertReloginRedirect(t, "direct POST edit", env.PostForm(editURL, permCRUDValidItemForm("Nope", "c", 2)), editURL)
	permCRUDAssertReloginRedirect(t, "direct GET delete", env.Get(delURL), delURL)
	permCRUDAssertReloginRedirect(t, "direct POST delete", env.PostForm(delURL, url.Values{}), delURL)
	permCRUDAssertReloginRedirect(t, "direct GET bulk delete", env.Get(bulkURL), bulkPath)
	permCRUDAssertReloginRedirect(t, "direct POST bulk delete", env.PostForm(bulkURL, url.Values{}), bulkPath)

	// Step 3: Grant edit (still no delete/add) -> list shows Edit link (no Add), edit page hides Delete link,
	// direct delete GET/POST still rejected.
	perms.Grant(permCRUDAdminName + ":edit")
	docListEdit := env.ParseHTML(env.Get(listURL))
	if docListEdit.Find(fmt.Sprintf(`a[href="%s"]`, addURL)).Length() != 0 {
		t.Error("list view showed Add link without add perm")
	}
	if docListEdit.Find(fmt.Sprintf(`a[href="%s"]`, editURL)).Length() == 0 {
		t.Error("list view did not show Edit link with edit perm")
	}
	recEdit := env.Get(editURL)
	if recEdit.Code != http.StatusOK {
		t.Fatalf("GET edit = %d, want 200", recEdit.Code)
	}
	if env.ParseHTML(recEdit).Find(`div.form-buttons a.button.danger`).Length() != 0 {
		t.Error("edit view showed Delete button without delete perm")
	}
	permCRUDAssertReloginRedirect(t, "direct GET delete while having edit", env.Get(delURL), delURL)
	permCRUDAssertReloginRedirect(t, "direct POST delete while having edit", env.PostForm(delURL, url.Values{}), delURL)

	// Step 4: Grant add + delete + bulk_actions + export -> ALL UI actions appear!
	perms.Grant(
		permCRUDAdminName+":add",
		permCRUDAdminName+":delete",
		permCRUDAdminName+":bulk_actions",
		permCRUDAdminName+":export",
	)
	docListFull := env.ParseHTML(env.Get(listURL))
	if docListFull.Find(fmt.Sprintf(`a[href="%s"]`, addURL)).Length() == 0 {
		t.Error("list view missing Add link when all perms granted")
	}
	if docListFull.Find(fmt.Sprintf(`a[href="%s"]`, editURL)).Length() == 0 {
		t.Error("list view missing Edit link when all perms granted")
	}
	if docListFull.Find(`button[name="list_action"][value="delete"]`).Length() == 0 {
		t.Error("list view missing BulkActionDelete button when all perms granted")
	}
	if docListFull.Find(`a.navigation__action[href*="_export=1"]`).Length() == 0 {
		t.Error("list view missing Export action when all perms granted")
	}
	docEditFull := env.ParseHTML(env.Get(editURL))
	if docEditFull.Find(fmt.Sprintf(`div.form-buttons a.button.danger[href="%s"]`, delURL)).Length() == 0 {
		t.Error("edit view missing Delete link when delete perm granted")
	}
}

// -----------------------------------------------------------------------------
// 7. Multi-Model Isolation
//    Full permissions on Model A (*TestItem) must grant ZERO access to
//    Model B (*TestNote) across List, Create, Edit, Delete, BulkDelete & UI.
// -----------------------------------------------------------------------------

func TestPermCRUD_MultiModelIsolation(t *testing.T) {
	t.Run("full_perms_on_model_A_grants_zero_access_to_model_B", func(t *testing.T) {
		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		perms.CheckFunc = func(_ *http.Request, obj any, checkPerms ...string) bool {
			for _, p := range checkPerms {
				if p == permCRUDAdminName+":access_admin" || p == permCRUDAdminName+":view_app:catalog" {
					continue
				}
				// Grant ALL CRUD/export perms ONLY for *TestItem, NEVER for *TestNote or nil.
				if _, isItem := obj.(*TestItem); isItem {
					switch p {
					case permCRUDAdminName + ":view_list",
						permCRUDAdminName + ":add",
						permCRUDAdminName + ":edit",
						permCRUDAdminName + ":delete",
						permCRUDAdminName + ":bulk_actions",
						permCRUDAdminName + ":export":
						continue
					}
				}
				return false
			}
			return true
		}

		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{ID: 60, Username: "itemonly", LoggedIn: true, IsAdministrator: false}),
			withPermissions(perms),
			withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				permCRUDFullModelConfig[*TestItem](
					ModelOptions[*TestItem]{
						Model:        &TestItem{},
						NameOverride: "item",
						Label:        trans.S("Item"),
						PluralLabel:  trans.S("Items"),
					},
					AdminListView[*TestItem]{FieldsView: FieldsView{Fields: []string{"Name"}}},
					AdminCreateView[*TestItem]{},
					AdminEditView[*TestItem]{},
					AdminDeleteView[*TestItem]{},
					AdminBulkDeleteView[*TestItem]{},
				),
				permCRUDFullModelConfig[*TestNote](
					ModelOptions[*TestNote]{
						Model:        &TestNote{},
						NameOverride: "note",
						Label:        trans.S("Note"),
						PluralLabel:  trans.S("Notes"),
					},
					AdminListView[*TestNote]{FieldsView: FieldsView{Fields: []string{"Title"}}},
					AdminCreateView[*TestNote]{},
					AdminEditView[*TestNote]{},
					AdminDeleteView[*TestNote]{},
					AdminBulkDeleteView[*TestNote]{},
				),
			),
		)

		item1 := &TestItem{Name: "ItemA1", Category: "a", Order: 1, Active: true}
		item2 := &TestItem{Name: "ItemA2", Category: "a", Order: 2, Active: true}
		note1 := &TestNote{Title: "SecretNote1", Body: "Classified"}
		note2 := &TestNote{Title: "SecretNote2", Body: "TopSecret"}
		permCRUDSeed(t, item1, item2, note1, note2)

		itemListURL := permCRUDBaseURL + "/apps/catalog/item/"
		itemAddURL := permCRUDBaseURL + "/apps/catalog/item/add/"
		itemEditURL := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, item1.ID)
		itemDelURL := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, item1.ID)
		itemBulkURL := fmt.Sprintf("%s/apps/catalog/item/delete/?pk_list=%d", permCRUDBaseURL, item2.ID)

		noteListURL := permCRUDBaseURL + "/apps/catalog/note/"
		noteAddURL := permCRUDBaseURL + "/apps/catalog/note/add/"
		noteEditURL := fmt.Sprintf("%s/apps/catalog/note/edit/%d/", permCRUDBaseURL, note1.ID)
		noteDelURL := fmt.Sprintf("%s/apps/catalog/note/delete/%d/", permCRUDBaseURL, note1.ID)
		noteBulkPath := permCRUDBaseURL + "/apps/catalog/note/delete/"
		noteBulkURL := fmt.Sprintf("%s?pk_list=%d", noteBulkPath, note2.ID)

		// Sidebar menu shows Model A (item), hides Model B (note).
		docHome := env.ParseHTML(env.Get(permCRUDBaseURL + "/"))
		if docHome.Find(fmt.Sprintf(`a[href="%s"]`, itemListURL)).Length() == 0 {
			t.Error("expected Model A (item) visible in sidebar menu")
		}
		if docHome.Find(fmt.Sprintf(`a[href="%s"]`, noteListURL)).Length() != 0 {
			t.Error("expected Model B (note) hidden in sidebar menu")
		}

		// Model A (TestItem): ALL CRUD endpoints succeed!
		if rec := env.Get(itemListURL); rec.Code != http.StatusOK {
			t.Errorf("Model A GET list = %d, want 200", rec.Code)
		}
		if rec := env.Get(itemAddURL); rec.Code != http.StatusOK {
			t.Errorf("Model A GET add = %d, want 200", rec.Code)
		}
		if rec := env.PostForm(itemAddURL, permCRUDValidItemForm("CreatedA", "a", 3)); rec.Code != http.StatusSeeOther {
			t.Errorf("Model A POST add = %d, want 303", rec.Code)
		}
		if rec := env.Get(itemEditURL); rec.Code != http.StatusOK {
			t.Errorf("Model A GET edit = %d, want 200", rec.Code)
		}
		if rec := env.PostForm(itemEditURL, permCRUDValidItemForm("UpdatedA", "a", 1)); rec.Code != http.StatusSeeOther {
			t.Errorf("Model A POST edit = %d, want 303", rec.Code)
		}
		if rec := env.Get(itemDelURL); rec.Code != http.StatusOK {
			t.Errorf("Model A GET delete = %d, want 200", rec.Code)
		}
		if rec := env.PostForm(itemDelURL, url.Values{}); rec.Code != http.StatusSeeOther {
			t.Errorf("Model A POST delete = %d, want 303", rec.Code)
		}
		if rec := env.Get(itemBulkURL); rec.Code != http.StatusOK {
			t.Errorf("Model A GET bulk delete = %d, want 200", rec.Code)
		}
		if rec := env.PostForm(itemBulkURL, url.Values{}); rec.Code != http.StatusSeeOther {
			t.Errorf("Model A POST bulk delete = %d, want 303", rec.Code)
		}

		// Model B (TestNote): ZERO access across ALL GET & POST endpoints!
		permCRUDAssertReloginRedirect(t, "Model B GET list", env.Get(noteListURL), noteListURL)
		permCRUDAssertReloginRedirect(t, "Model B POST list", env.PostForm(noteListURL, url.Values{}), noteListURL)
		permCRUDAssertReloginRedirect(t, "Model B GET export", env.Get(noteListURL+"?_export=1"), noteListURL)
		permCRUDAssertReloginRedirect(t, "Model B GET add", env.Get(noteAddURL), noteAddURL)
		permCRUDAssertReloginRedirect(t, "Model B POST add", env.PostForm(noteAddURL, permCRUDValidNoteForm("Injected", "Bad")), noteAddURL)
		permCRUDAssertReloginRedirect(t, "Model B GET edit", env.Get(noteEditURL), noteEditURL)
		permCRUDAssertReloginRedirect(t, "Model B POST edit", env.PostForm(noteEditURL, permCRUDValidNoteForm("Hacked", "Bad")), noteEditURL)
		permCRUDAssertReloginRedirect(t, "Model B GET delete", env.Get(noteDelURL), noteDelURL)
		permCRUDAssertReloginRedirect(t, "Model B POST delete", env.PostForm(noteDelURL, url.Values{}), noteDelURL)
		permCRUDAssertReloginRedirect(t, "Model B GET bulk delete", env.Get(noteBulkURL), noteBulkPath)
		permCRUDAssertReloginRedirect(t, "Model B POST bulk delete", env.PostForm(noteBulkURL, url.Values{}), noteBulkPath)

		// Verify Model B database rows are completely untouched.
		if permCRUDCountNotes(t) != 2 {
			t.Errorf("Model B note count = %d, want 2", permCRUDCountNotes(t))
		}
		if !permCRUDNoteExists(t, note1.ID) || !permCRUDNoteExists(t, note2.ID) {
			t.Errorf("Model B notes unexpectedly deleted")
		}
		if got := permCRUDGetNote(t, note1.ID).Title; got != "SecretNote1" {
			t.Errorf("Model B note1 mutated: Title=%q, want 'SecretNote1'", got)
		}
	})

	t.Run("bulk_actions_and_bulk_delete_button_scoped_per_model", func(t *testing.T) {
		// User has view_list on BOTH Item and Note, but bulk_actions + delete ONLY on *TestItem
		// via HasObjectPermission (NOT on *TestNote or nil).
		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		perms.CheckFunc = func(_ *http.Request, obj any, checkPerms ...string) bool {
			for _, p := range checkPerms {
				switch p {
				case permCRUDAdminName + ":access_admin", permCRUDAdminName + ":view_list":
					continue
				case permCRUDAdminName + ":bulk_actions", permCRUDAdminName + ":delete":
					_, isItem := obj.(*TestItem)
					if !isItem {
						return false
					}
					continue
				default:
					return false
				}
			}
			return true
		}

		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{ID: 61, Username: "itembulkonly", LoggedIn: true, IsAdministrator: false}),
			withPermissions(perms),
			withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				permCRUDFullModelConfig[*TestItem](
					ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
					AdminListView[*TestItem]{
						FieldsView:  FieldsView{Fields: []string{"Name"}},
						BulkActions: []BulkAction[*TestItem]{BulkActionDelete[*TestItem]()},
					},
					AdminCreateView[*TestItem]{},
					AdminEditView[*TestItem]{},
					AdminDeleteView[*TestItem]{},
					AdminBulkDeleteView[*TestItem]{},
				),
				permCRUDFullModelConfig[*TestNote](
					ModelOptions[*TestNote]{Model: &TestNote{}, NameOverride: "note"},
					AdminListView[*TestNote]{
						FieldsView:  FieldsView{Fields: []string{"Title"}},
						BulkActions: []BulkAction[*TestNote]{BulkActionDelete[*TestNote]()},
					},
					AdminCreateView[*TestNote]{},
					AdminEditView[*TestNote]{},
					AdminDeleteView[*TestNote]{},
					AdminBulkDeleteView[*TestNote]{},
				),
			),
		)

		permCRUDSeed(t,
			&TestItem{Name: "BulkItem", Category: "a", Order: 1},
			&TestNote{Title: "NoBulkNote", Body: "b"},
		)

		// Model A (TestItem) SHOULD show BulkActionDelete button (has object-level bulk_actions + delete).
		docItem := env.ParseHTML(env.Get(permCRUDBaseURL + "/apps/catalog/item/"))
		if docItem.Find(`button[name="list_action"][value="delete"]`).Length() == 0 {
			t.Errorf("expected BulkActionDelete button on Model A (TestItem) when bulk_actions + delete granted per-model via HasObjectPermission (BulkActionsMixin/BulkActionDelete call HasPermission without model object)")
		}

		// Model B (TestNote) MUST NOT show BulkActionDelete button.
		docNote := env.ParseHTML(env.Get(permCRUDBaseURL + "/apps/catalog/note/"))
		if docNote.Find(`button[name="list_action"][value="delete"]`).Length() != 0 {
			t.Errorf("did not expect BulkActionDelete button on Model B (TestNote)")
		}
	})
}

// -----------------------------------------------------------------------------
// 8. Non-Existent & Invalid Object PKs With and Without Permissions
//    - With permissions: nonexistent PK -> 404, invalid PK -> 400
//    - Without permissions: MUST reject with permission denial (303 relogin)
//      and NOT leak 404 vs 303 existence oracle (permission checked before DB load)
//    - Unauthenticated: redirects to login (302) before DB load
// -----------------------------------------------------------------------------

func TestPermCRUD_NonExistentAndInvalidObjectPKs(t *testing.T) {
	t.Run("with_permissions_returns_404_and_400", func(t *testing.T) {
		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		perms.Grant(
			permCRUDAdminName+":access_admin",
			permCRUDAdminName+":edit",
			permCRUDAdminName+":delete",
			permCRUDAdminName+":bulk_actions",
		)

		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{ID: 70, Username: "editor", LoggedIn: true, IsAdministrator: false}),
			withPermissions(perms),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				permCRUDFullModelConfig[*TestItem](
					ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
					AdminListView[*TestItem]{},
					AdminCreateView[*TestItem]{},
					AdminEditView[*TestItem]{},
					AdminDeleteView[*TestItem]{},
					AdminBulkDeleteView[*TestItem]{},
				),
			),
		)

		for _, tc := range []struct {
			label string
			rec   *httptest.ResponseRecorder
			want  int
		}{
			{"GET edit 999999", env.Get(permCRUDBaseURL + "/apps/catalog/item/edit/999999/"), http.StatusNotFound},
			{"POST edit 999999", env.PostForm(permCRUDBaseURL+"/apps/catalog/item/edit/999999/", permCRUDValidItemForm("X", "c", 1)), http.StatusNotFound},
			{"GET edit invalid", env.Get(permCRUDBaseURL + "/apps/catalog/item/edit/not-an-id/"), http.StatusBadRequest},
			{"POST edit invalid", env.PostForm(permCRUDBaseURL+"/apps/catalog/item/edit/not-an-id/", permCRUDValidItemForm("X", "c", 1)), http.StatusBadRequest},
			{"GET delete 999999", env.Get(permCRUDBaseURL + "/apps/catalog/item/delete/999999/"), http.StatusNotFound},
			{"POST delete 999999", env.PostForm(permCRUDBaseURL+"/apps/catalog/item/delete/999999/", url.Values{}), http.StatusNotFound},
			{"GET delete invalid", env.Get(permCRUDBaseURL + "/apps/catalog/item/delete/not-an-id/"), http.StatusBadRequest},
			{"POST delete invalid", env.PostForm(permCRUDBaseURL+"/apps/catalog/item/delete/not-an-id/", url.Values{}), http.StatusBadRequest},
			{"GET bulk delete 999999", env.Get(permCRUDBaseURL + "/apps/catalog/item/delete/?pk_list=999999"), http.StatusNotFound},
			{"POST bulk delete 999999", env.PostForm(permCRUDBaseURL+"/apps/catalog/item/delete/?pk_list=999999", url.Values{}), http.StatusNotFound},
		} {
			if tc.rec.Code != tc.want {
				t.Errorf("%s: got %d, want %d", tc.label, tc.rec.Code, tc.want)
			}
		}
	})

	t.Run("without_permissions_nonexistent_pk_must_deny_not_leak_404", func(t *testing.T) {
		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		// User has ONLY access_admin (zero edit/delete permissions).
		perms.Grant(permCRUDAdminName + ":access_admin")

		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{ID: 71, Username: "noperm", LoggedIn: true, IsAdministrator: false}),
			withPermissions(perms),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				permCRUDFullModelConfig[*TestItem](
					ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
					AdminListView[*TestItem]{},
					AdminCreateView[*TestItem]{},
					AdminEditView[*TestItem]{},
					AdminDeleteView[*TestItem]{},
					AdminBulkDeleteView[*TestItem]{},
				),
			),
		)

		existing := &TestItem{Name: "RealItem", Category: "c", Order: 1}
		permCRUDSeed(t, existing)

		// Existing PK returns 303 relogin.
		existingEdit := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, existing.ID)
		existingDel := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, existing.ID)
		existingBulkPath := permCRUDBaseURL + "/apps/catalog/item/delete/"
		existingBulk := fmt.Sprintf("%s?pk_list=%d", existingBulkPath, existing.ID)

		permCRUDAssertReloginRedirect(t, "existing edit GET", env.Get(existingEdit), existingEdit)
		permCRUDAssertReloginRedirect(t, "existing delete GET", env.Get(existingDel), existingDel)
		permCRUDAssertReloginRedirect(t, "existing bulk delete GET", env.Get(existingBulk), existingBulkPath)

		// Nonexistent PK MUST ALSO return 303 relogin (permission checked before DB lookup),
		// NOT 404 Not Found (which creates an object-existence enumeration oracle)!
		missingEdit := permCRUDBaseURL + "/apps/catalog/item/edit/999999/"
		missingDel := permCRUDBaseURL + "/apps/catalog/item/delete/999999/"
		missingBulk := permCRUDBaseURL + "/apps/catalog/item/delete/?pk_list=999999"

		permCRUDAssertReloginRedirect(t, "unauthorized GET nonexistent edit", env.Get(missingEdit), missingEdit)
		permCRUDAssertReloginRedirect(t, "unauthorized POST nonexistent edit", env.PostForm(missingEdit, permCRUDValidItemForm("X", "c", 1)), missingEdit)
		permCRUDAssertReloginRedirect(t, "unauthorized GET nonexistent delete", env.Get(missingDel), missingDel)
		permCRUDAssertReloginRedirect(t, "unauthorized POST nonexistent delete", env.PostForm(missingDel, url.Values{}), missingDel)
		permCRUDAssertReloginRedirect(t, "unauthorized GET nonexistent bulk delete", env.Get(missingBulk), existingBulkPath)
		permCRUDAssertReloginRedirect(t, "unauthorized POST nonexistent bulk delete", env.PostForm(missingBulk, url.Values{}), existingBulkPath)

		// Invalid PK for unauthorized user should also deny permission instead of returning 400.
		invalidEdit := permCRUDBaseURL + "/apps/catalog/item/edit/not-an-id/"
		invalidDel := permCRUDBaseURL + "/apps/catalog/item/delete/not-an-id/"
		permCRUDAssertReloginRedirect(t, "unauthorized GET invalid edit PK", env.Get(invalidEdit), invalidEdit)
		permCRUDAssertReloginRedirect(t, "unauthorized GET invalid delete PK", env.Get(invalidDel), invalidDel)
	})

	t.Run("unauthenticated_nonexistent_pk_redirects_to_login_before_404", func(t *testing.T) {
		env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
			withUser(&TestUser{LoggedIn: false, IsAdministrator: false}),
			withPermissions(newMockPermissionTester(false)),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				permCRUDFullModelConfig[*TestItem](
					ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
					AdminListView[*TestItem]{},
					AdminCreateView[*TestItem]{},
					AdminEditView[*TestItem]{},
					AdminDeleteView[*TestItem]{},
					AdminBulkDeleteView[*TestItem]{},
				),
			),
		)

		missingEdit := permCRUDBaseURL + "/apps/catalog/item/edit/999999/"
		missingDel := permCRUDBaseURL + "/apps/catalog/item/delete/999999/"
		missingBulkPath := permCRUDBaseURL + "/apps/catalog/item/delete/"
		missingBulk := missingBulkPath + "?pk_list=999999"

		permCRUDAssertLoginRedirect(t, "unauth GET nonexistent edit", env.Get(missingEdit), missingEdit)
		permCRUDAssertLoginRedirect(t, "unauth POST nonexistent edit", env.PostForm(missingEdit, permCRUDValidItemForm("X", "c", 1)), missingEdit)
		permCRUDAssertLoginRedirect(t, "unauth GET nonexistent delete", env.Get(missingDel), missingDel)
		permCRUDAssertLoginRedirect(t, "unauth POST nonexistent delete", env.PostForm(missingDel, url.Values{}), missingDel)
		permCRUDAssertLoginRedirect(t, "unauth GET nonexistent bulk delete", env.Get(missingBulk), missingBulkPath)
		permCRUDAssertLoginRedirect(t, "unauth POST nonexistent bulk delete", env.PostForm(missingBulk, url.Values{}), missingBulkPath)
	})
}

// -----------------------------------------------------------------------------
// 9. GetHandler Overrides Must Never Bypass Permission Checks
// -----------------------------------------------------------------------------

func TestPermCRUD_GetHandlerCannotBypassPermissions(t *testing.T) {
	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.Grant(permCRUDAdminName + ":access_admin")

	var listHits, addHits, editHits, delHits, bulkHits int

	env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
		withUser(&TestUser{ID: 80, Username: "noperm", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			permCRUDFullModelConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
				AdminListView[*TestItem]{
					GetHandler: func(_ *http.Request, _ *AdminListView[*TestItem]) views.View {
						return &permCRUDMarkerView{
							BaseView: views.BaseView{AllowedMethods: []string{http.MethodGet, http.MethodPost}},
							marker:   "list",
							calls:    &listHits,
						}
					},
				},
				AdminCreateView[*TestItem]{
					GetHandler: func(_ *http.Request, _ *TestItem) views.View {
						return &permCRUDMarkerView{
							BaseView: views.BaseView{AllowedMethods: []string{http.MethodGet, http.MethodPost}},
							marker:   "create",
							calls:    &addHits,
						}
					},
				},
				AdminEditView[*TestItem]{
					GetHandler: func(_ *http.Request, _ *TestItem) views.View {
						return &permCRUDMarkerView{
							BaseView: views.BaseView{AllowedMethods: []string{http.MethodGet, http.MethodPost}},
							marker:   "edit",
							calls:    &editHits,
						}
					},
				},
				AdminDeleteView[*TestItem]{
					GetHandler: func(_ *http.Request, _ []*TestItem) views.View {
						return &permCRUDMarkerView{
							BaseView: views.BaseView{AllowedMethods: []string{http.MethodGet, http.MethodPost}},
							marker:   "delete",
							calls:    &delHits,
						}
					},
				},
				AdminBulkDeleteView[*TestItem]{
					GetHandler: func(_ *http.Request, _ []*TestItem) views.View {
						return &permCRUDMarkerView{
							BaseView: views.BaseView{AllowedMethods: []string{http.MethodGet, http.MethodPost}},
							marker:   "bulk_delete",
							calls:    &bulkHits,
						}
					},
				},
			),
		),
	)

	item := &TestItem{Name: "HandlerTarget", Category: "c", Order: 1}
	permCRUDSeed(t, item)

	listURL := permCRUDBaseURL + "/apps/catalog/item/"
	addURL := permCRUDBaseURL + "/apps/catalog/item/add/"
	editURL := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, item.ID)
	delURL := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, item.ID)
	bulkPath := permCRUDBaseURL + "/apps/catalog/item/delete/"
	bulkURL := fmt.Sprintf("%s?pk_list=%d", bulkPath, item.ID)

	// Without respective CRUD permissions: GetHandler MUST NOT execute on GET or POST.
	permCRUDAssertReloginRedirect(t, "GetHandler list GET denied", env.Get(listURL), listURL)
	permCRUDAssertReloginRedirect(t, "GetHandler list POST denied", env.PostForm(listURL, url.Values{}), listURL)
	permCRUDAssertReloginRedirect(t, "GetHandler add GET denied", env.Get(addURL), addURL)
	permCRUDAssertReloginRedirect(t, "GetHandler add POST denied", env.PostForm(addURL, url.Values{}), addURL)
	permCRUDAssertReloginRedirect(t, "GetHandler edit GET denied", env.Get(editURL), editURL)
	permCRUDAssertReloginRedirect(t, "GetHandler edit POST denied", env.PostForm(editURL, url.Values{}), editURL)
	permCRUDAssertReloginRedirect(t, "GetHandler delete GET denied", env.Get(delURL), delURL)
	permCRUDAssertReloginRedirect(t, "GetHandler delete POST denied", env.PostForm(delURL, url.Values{}), delURL)
	permCRUDAssertReloginRedirect(t, "GetHandler bulk delete GET denied", env.Get(bulkURL), bulkPath)
	permCRUDAssertReloginRedirect(t, "GetHandler bulk delete POST denied", env.PostForm(bulkURL, url.Values{}), bulkPath)

	if listHits+addHits+editHits+delHits+bulkHits != 0 {
		t.Fatalf("GetHandler executed despite missing permissions: list=%d add=%d edit=%d del=%d bulk=%d",
			listHits, addHits, editHits, delHits, bulkHits)
	}

	// Grant all CRUD permissions -> all 5 GetHandlers execute cleanly on GET and POST.
	perms.Grant(
		permCRUDAdminName+":view_list",
		permCRUDAdminName+":add",
		permCRUDAdminName+":edit",
		permCRUDAdminName+":delete",
		permCRUDAdminName+":bulk_actions",
	)

	for _, ep := range []struct {
		url    string
		marker string
	}{
		{listURL, "list"},
		{addURL, "create"},
		{editURL, "edit"},
		{delURL, "delete"},
		{bulkURL, "bulk_delete"},
	} {
		if rec := env.Get(ep.url); rec.Code != http.StatusOK || rec.Body.String() != "handler:"+ep.marker {
			t.Errorf("GET %s with perm = (%d, %q), want (200, %q)", ep.url, rec.Code, rec.Body.String(), "handler:"+ep.marker)
		}
		if rec := env.PostForm(ep.url, url.Values{}); rec.Code != http.StatusOK || rec.Body.String() != "handler-post:"+ep.marker {
			t.Errorf("POST %s with perm = (%d, %q), want (200, %q)", ep.url, rec.Code, rec.Body.String(), "handler-post:"+ep.marker)
		}
	}
}

// -----------------------------------------------------------------------------
// 10. Nil Permission Tester Fallback (fail-closed for non-admins, allow admins)
// -----------------------------------------------------------------------------

func TestPermCRUD_NilPermissionTesterFailsClosedForNonAdmin(t *testing.T) {
	nonAdmin := &TestUser{ID: 90, Username: "regular", LoggedIn: true, IsAdministrator: false}
	superUser := &TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}

	env := newTestEnv(t, permCRUDAdminName, permCRUDBaseURL,
		withUser(nonAdmin),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
			permCRUDFullModelConfig[*TestItem](
				ModelOptions[*TestItem]{Model: &TestItem{}, NameOverride: "item"},
				AdminListView[*TestItem]{},
				AdminCreateView[*TestItem]{},
				AdminEditView[*TestItem]{},
				AdminDeleteView[*TestItem]{},
				AdminBulkDeleteView[*TestItem]{},
			),
		),
	)
	permissions.Tester = nil

	item := &TestItem{Name: "FallbackItem", Category: "c", Order: 1}
	permCRUDSeed(t, item)

	listURL := permCRUDBaseURL + "/apps/catalog/item/"
	addURL := permCRUDBaseURL + "/apps/catalog/item/add/"
	editURL := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", permCRUDBaseURL, item.ID)
	delURL := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", permCRUDBaseURL, item.ID)

	// Non-admin must fail closed on ALL CRUD GET & POST when permissions.Tester == nil.
	permCRUDAssertReloginRedirect(t, "nil tester non-admin GET list", env.Get(listURL), listURL)
	permCRUDAssertReloginRedirect(t, "nil tester non-admin GET add", env.Get(addURL), addURL)
	permCRUDAssertReloginRedirect(t, "nil tester non-admin POST add", env.PostForm(addURL, permCRUDValidItemForm("X", "c", 2)), addURL)
	permCRUDAssertReloginRedirect(t, "nil tester non-admin GET edit", env.Get(editURL), editURL)
	permCRUDAssertReloginRedirect(t, "nil tester non-admin POST edit", env.PostForm(editURL, permCRUDValidItemForm("X", "c", 2)), editURL)
	permCRUDAssertReloginRedirect(t, "nil tester non-admin GET delete", env.Get(delURL), delURL)
	permCRUDAssertReloginRedirect(t, "nil tester non-admin POST delete", env.PostForm(delURL, url.Values{}), delURL)

	// Superuser (IsAdmin()==true) still allowed when permissions.Tester == nil.
	env.SetUser(superUser)
	if rec := env.Get(listURL); rec.Code != http.StatusOK {
		t.Errorf("nil tester admin GET list = %d, want 200", rec.Code)
	}
	if rec := env.Get(addURL); rec.Code != http.StatusOK {
		t.Errorf("nil tester admin GET add = %d, want 200", rec.Code)
	}
	if rec := env.Get(editURL); rec.Code != http.StatusOK {
		t.Errorf("nil tester admin GET edit = %d, want 200", rec.Code)
	}
	if rec := env.Get(delURL); rec.Code != http.StatusOK {
		t.Errorf("nil tester admin GET delete = %d, want 200", rec.Code)
	}
}
