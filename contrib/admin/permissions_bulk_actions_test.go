//go:build test
// +build test

package admin

import (
	stderrors "errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/a-h/templ"
)

const (
	permBulkAdminName = "staff"
	permBulkBaseURL   = "/staff"
)

// permBulkCRUDModelConfig wires both AdminListView (including BulkActions) and AdminBulkDeleteView
// onto a testCRUDModel so tests can exercise both list-view bulk actions and bulk delete views.
func permBulkCRUDModelConfig[T attrs.Definer](
	opts ModelOptions[T],
	listView AdminListView[T],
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
			DeleteViewFn: func(a *Admin, mdl Model) DeleteView {
				return AdminDeleteView[T]{
					BaseAdminView: BaseAdminView[DeleteableModel[T]]{
						Admin: a,
						Model: mdl.(DeleteableModel[T]),
					},
				}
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

// permBulkRecordingAction is a configurable custom BulkAction[*TestItem] that records invocations
// and optionally updates matched rows (setting Active=false) or filters by HasObjectPermission.
type permBulkRecordingAction struct {
	id             string
	label          string
	order          int
	perms          []string
	permsFn        func(r *http.Request, model Model) bool
	objectPerm     string
	atomicObjCheck bool
	mutateDB       bool

	calls       int
	executedIDs []int
	deniedIDs   []int
}

func (a *permBulkRecordingAction) reset() {
	a.calls = 0
	a.executedIDs = nil
	a.deniedIDs = nil
}

func (a *permBulkRecordingAction) toBulkAction() BulkAction[*TestItem] {
	return &BaseBulkAction[*TestItem]{
		ID:            a.id,
		Ordering:      a.order,
		Btn:           BulkActionButton(trans.S(a.label), components.ClassTypeSecondary, a.id, true),
		Permissions:   a.perms,
		PermissionsFn: a.permsFn,
		Func: func(w http.ResponseWriter, r *http.Request, model Model, qs *queries.QuerySet[*TestItem]) (int, error) {
			a.calls++
			rows, err := qs.All()
			if err != nil {
				return 0, err
			}

			var allowed []*TestItem
			for _, row := range rows {
				if a.objectPerm != "" && !permissions.HasObjectPermission(r, row.Object, a.objectPerm) {
					a.deniedIDs = append(a.deniedIDs, row.Object.ID)
					if a.atomicObjCheck {
						return 0, stderrors.New("object permission denied")
					}
					continue
				}
				allowed = append(allowed, row.Object)
			}

			if len(allowed) == 0 {
				return 0, nil
			}

			ids := make([]int, 0, len(allowed))
			for _, it := range allowed {
				ids = append(ids, it.ID)
				a.executedIDs = append(a.executedIDs, it.ID)
			}

			if a.mutateDB {
				updated, err := queries.GetQuerySetWithContext(r.Context(), &TestItem{}).
					Filter("ID__in", ids).
					Select("Active").
					Update(&TestItem{Active: false})
				if err != nil {
					return 0, err
				}
				return int(updated), nil
			}
			return len(allowed), nil
		},
	}
}

func permBulkNoteExistsInDB(t *testing.T, id int) bool {
	t.Helper()
	cnt, err := queries.GetQuerySet(&TestNote{}).Filter("ID", id).Count()
	if err != nil {
		t.Fatalf("Count TestNote %d failed: %v", id, err)
	}
	return cnt > 0
}

func permBulkItemCountInDB(t *testing.T) int64 {
	t.Helper()
	cnt, err := queries.GetQuerySet(&TestItem{}).Count()
	if err != nil {
		t.Fatalf("Count TestItem failed: %v", err)
	}
	return cnt
}

func permBulkRequest(env *testEnv, method, target string, form url.Values) *httptest.ResponseRecorder {
	var bodyReader *strings.Reader
	if form != nil {
		bodyReader = strings.NewReader(form.Encode())
	} else {
		bodyReader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, bodyReader)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return env.Do(req)
}

func permBulkAssertReloginRedirect(t *testing.T, rec *httptest.ResponseRecorder, label string) {
	t.Helper()
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("%s: status = %d, want 303 SeeOther (Location=%q, body=%q)", label, rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, permBulkBaseURL+"/relogin/?_next=") {
		t.Fatalf("%s: Location = %q, want prefix %q", label, loc, permBulkBaseURL+"/relogin/?_next=")
	}
}

func permBulkAssertLoginRedirect(t *testing.T, rec *httptest.ResponseRecorder, label string) {
	t.Helper()
	if rec.Code != http.StatusFound {
		t.Fatalf("%s: status = %d, want 302 Found (Location=%q, body=%q)", label, rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, permBulkBaseURL+"/login/?_next=") {
		t.Fatalf("%s: Location = %q, want prefix %q", label, loc, permBulkBaseURL+"/login/?_next=")
	}
}

func permBulkAssertDeniedStatus(t *testing.T, rec *httptest.ResponseRecorder, label string) {
	t.Helper()
	loc := rec.Header().Get("Location")
	isRelogin := rec.Code == http.StatusSeeOther && strings.HasPrefix(loc, permBulkBaseURL+"/relogin/")
	isLogin := rec.Code == http.StatusFound && strings.HasPrefix(loc, permBulkBaseURL+"/login/")
	isClientDenied := rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized || rec.Code == http.StatusBadRequest
	if !isRelogin && !isLogin && !isClientDenied {
		t.Errorf("%s: expected denial (403/401/400 or login/relogin redirect), got status=%d Location=%q", label, rec.Code, loc)
	}
}

func permBulkNewStandardEnv(
	t *testing.T,
	perms *mockPermissionTester,
	bulkActions []BulkAction[*TestItem],
	bulkDeleteView AdminBulkDeleteView[*TestItem],
) *testEnv {
	t.Helper()
	return newTestEnv(t, permBulkAdminName, permBulkBaseURL,
		withUser(&TestUser{ID: 10, Username: "staffuser", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}, &TestNote{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			permBulkCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminListView[*TestItem]{
					FieldsView:  FieldsView{Fields: []string{"ID", "Name", "Category", "Active"}},
					BulkActions: bulkActions,
					Ordering:    []string{"ID"},
				},
				bulkDeleteView,
			),
			permBulkCRUDModelConfig[*TestNote](
				ModelOptions[*TestNote]{
					Model:        &TestNote{},
					NameOverride: "note",
					Label:        trans.S("Note"),
					PluralLabel:  trans.S("Notes"),
				},
				AdminListView[*TestNote]{
					FieldsView:  FieldsView{Fields: []string{"ID", "Title"}},
					BulkActions: []BulkAction[*TestNote]{BulkActionDelete[*TestNote]()},
					Ordering:    []string{"ID"},
				},
				AdminBulkDeleteView[*TestNote]{},
			),
		),
	)
}

// TestPermBulk_DeleteViewRoleMatrix tests GET confirmation and POST execution of the
// built-in bulk delete view across unauthenticated, non-admin, view-only, change-only,
// add/bulk_actions-without-delete, explicit-deny admin, delete-permitted staff, and superuser roles.
func TestPermBulk_DeleteViewRoleMatrix(t *testing.T) {
	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	env := permBulkNewStandardEnv(t, perms, []BulkAction[*TestItem]{BulkActionDelete[*TestItem]()}, AdminBulkDeleteView[*TestItem]{})

	var hookCalls int
	var hookInstances []attrs.Definer
	HOOK_MODEL_DELETE.RegisterHook(0, func(_ *Admin, _ *http.Request, _ Model, instances []attrs.Definer) {
		hookCalls++
		hookInstances = instances
	})

	item1 := &TestItem{Name: "Alpha", Category: "a", Order: 1, Active: true}
	item2 := &TestItem{Name: "Bravo", Category: "b", Order: 2, Active: true}
	item3 := &TestItem{Name: "Charlie", Category: "c", Order: 3, Active: true}
	item4 := &TestItem{Name: "Delta", Category: "d", Order: 4, Active: true}
	seedObjects(t, item1, item2, item3, item4)

	bulkBaseURL := permBulkBaseURL + "/apps/catalog/item/delete/"
	indexURL := permBulkBaseURL + "/apps/catalog/item/"
	target12 := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", bulkBaseURL, item1.ID, item2.ID)

	deniedCases := []struct {
		name       string
		user       *TestUser
		allowAdmin bool
		grant      []string
		wantLogin  bool
	}{
		{
			name:      "unauthenticated",
			user:      &TestUser{LoggedIn: false, IsAdministrator: false},
			wantLogin: true,
		},
		{
			name: "authenticated_non_admin_no_access_admin",
			user: &TestUser{ID: 2, Username: "regular", LoggedIn: true, IsAdministrator: false},
		},
		{
			name:  "staff_access_admin_only",
			user:  &TestUser{ID: 10, Username: "staff", LoggedIn: true, IsAdministrator: false},
			grant: []string{permBulkAdminName + ":access_admin"},
		},
		{
			name:  "staff_view_only",
			user:  &TestUser{ID: 10, Username: "viewer", LoggedIn: true, IsAdministrator: false},
			grant: []string{permBulkAdminName + ":access_admin", permBulkAdminName + ":view_list"},
		},
		{
			name:  "staff_change_only",
			user:  &TestUser{ID: 10, Username: "editor", LoggedIn: true, IsAdministrator: false},
			grant: []string{permBulkAdminName + ":access_admin", permBulkAdminName + ":view_list", permBulkAdminName + ":edit"},
		},
		{
			name: "staff_add_edit_bulk_actions_without_delete",
			user: &TestUser{ID: 10, Username: "power_editor", LoggedIn: true, IsAdministrator: false},
			grant: []string{
				permBulkAdminName + ":access_admin",
				permBulkAdminName + ":view_list",
				permBulkAdminName + ":add",
				permBulkAdminName + ":edit",
				permBulkAdminName + ":bulk_actions",
			},
		},
		{
			name:       "admin_flag_true_with_tester_denying_delete",
			user:       &TestUser{ID: 1, Username: "restricted_admin", LoggedIn: true, IsAdministrator: true},
			allowAdmin: false,
			grant:      []string{permBulkAdminName + ":view_list", permBulkAdminName + ":edit"},
		},
	}

	for _, tc := range deniedCases {
		t.Run(tc.name, func(t *testing.T) {
			hookCalls = 0
			hookInstances = nil

			p := newMockPermissionTester(false)
			p.AllowAdmin = tc.allowAdmin
			p.Grant(tc.grant...)
			env.SetPermissions(p)
			env.SetUser(tc.user)

			recGet := env.Get(target12)
			recPost := env.PostForm(target12, url.Values{})

			if tc.wantLogin {
				permBulkAssertLoginRedirect(t, recGet, tc.name+" GET")
				permBulkAssertLoginRedirect(t, recPost, tc.name+" POST")
			} else {
				permBulkAssertReloginRedirect(t, recGet, tc.name+" GET")
				permBulkAssertReloginRedirect(t, recPost, tc.name+" POST")
			}

			if !itemExistsInDB(t, item1.ID) || !itemExistsInDB(t, item2.ID) {
				t.Fatalf("%s: items were unexpectedly deleted in DB", tc.name)
			}
			if hookCalls != 0 {
				t.Errorf("%s: HOOK_MODEL_DELETE called %d times, want 0", tc.name, hookCalls)
			}
		})
	}

	// Authorized staff user with staff:access_admin + staff:delete -> GET 200, POST 303 deletes selected
	t.Run("staff_with_delete_permission", func(t *testing.T) {
		hookCalls = 0
		hookInstances = nil

		p := newMockPermissionTester(false)
		p.AllowAdmin = false
		p.Grant(permBulkAdminName+":access_admin", permBulkAdminName+":delete", permBulkAdminName+":bulk_actions")
		env.SetPermissions(p)
		env.SetUser(&TestUser{ID: 11, Username: "deleter", LoggedIn: true, IsAdministrator: false})

		recGet := env.Get(target12)
		if recGet.Code != http.StatusOK {
			t.Fatalf("GET bulk delete with delete perm = %d, want 200: %s", recGet.Code, recGet.Body.String())
		}
		if !strings.Contains(recGet.Body.String(), "Alpha") || !strings.Contains(recGet.Body.String(), "Bravo") {
			t.Errorf("expected confirmation page to list selected items Alpha and Bravo")
		}
		// GET must not delete
		if !itemExistsInDB(t, item1.ID) || !itemExistsInDB(t, item2.ID) {
			t.Fatalf("GET confirmation must not delete items")
		}

		recPost := env.PostForm(target12, url.Values{})
		if recPost.Code != http.StatusSeeOther || recPost.Header().Get("Location") != indexURL {
			t.Fatalf("POST bulk delete = (%d, %q), want (303, %q)", recPost.Code, recPost.Header().Get("Location"), indexURL)
		}
		if itemExistsInDB(t, item1.ID) || itemExistsInDB(t, item2.ID) {
			t.Error("expected item1 and item2 to be deleted in DB")
		}
		if !itemExistsInDB(t, item3.ID) || !itemExistsInDB(t, item4.ID) {
			t.Error("expected unselected item3 and item4 to remain intact")
		}
		if hookCalls != 1 || len(hookInstances) != 2 {
			t.Errorf("expected HOOK_MODEL_DELETE called once with 2 instances, got calls=%d len=%d", hookCalls, len(hookInstances))
		}
	})

	// Superuser (IsAdministrator: true, AllowAdmin: true) deletes remaining item3
	t.Run("superuser_all_permissions", func(t *testing.T) {
		hookCalls = 0
		hookInstances = nil

		p := newMockPermissionTester(false)
		p.AllowAdmin = true
		env.SetPermissions(p)
		env.SetUser(&TestUser{ID: 1, Username: "superuser", LoggedIn: true, IsAdministrator: true})

		target3 := fmt.Sprintf("%s?pk_list=%d", bulkBaseURL, item3.ID)
		recGet := env.Get(target3)
		if recGet.Code != http.StatusOK {
			t.Fatalf("superuser GET bulk delete = %d, want 200: %s", recGet.Code, recGet.Body.String())
		}
		recPost := env.PostForm(target3, url.Values{})
		if recPost.Code != http.StatusSeeOther {
			t.Fatalf("superuser POST bulk delete = %d, want 303", recPost.Code)
		}
		if itemExistsInDB(t, item3.ID) {
			t.Error("expected item3 to be deleted by superuser")
		}
		if !itemExistsInDB(t, item4.ID) {
			t.Error("expected unselected item4 to remain intact")
		}
		if hookCalls != 1 || len(hookInstances) != 1 {
			t.Errorf("expected HOOK_MODEL_DELETE called once with 1 instance, got calls=%d len=%d", hookCalls, len(hookInstances))
		}
	})
}

// TestPermBulk_DeleteListFlowAndVisibility tests BulkActionDelete button visibility in the
// list view HTML and the POST list_action=delete -> confirmation -> POST delete flow.
func TestPermBulk_DeleteListFlowAndVisibility(t *testing.T) {
	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	env := permBulkNewStandardEnv(t, perms, []BulkAction[*TestItem]{BulkActionDelete[*TestItem]()}, AdminBulkDeleteView[*TestItem]{})

	item1 := &TestItem{Name: "FlowOne", Category: "a", Active: true}
	item2 := &TestItem{Name: "FlowTwo", Category: "b", Active: true}
	seedObjects(t, item1, item2)

	indexURL := permBulkBaseURL + "/apps/catalog/item/"
	bulkBaseURL := permBulkBaseURL + "/apps/catalog/item/delete/"

	// 1. Unauthenticated POST list_action=delete -> 302 login
	env.SetUser(&TestUser{LoggedIn: false})
	recUnauth := env.PostForm(indexURL, url.Values{
		"list_action":      {"delete"},
		"list__row_select": {fmt.Sprint(item1.ID)},
	})
	permBulkAssertLoginRedirect(t, recUnauth, "unauthenticated POST list_action=delete")

	// 2. Non-admin POST list_action=delete -> 303 relogin
	env.SetUser(&TestUser{ID: 2, Username: "nonadmin", LoggedIn: true, IsAdministrator: false})
	recNonAdmin := env.PostForm(indexURL, url.Values{
		"list_action":      {"delete"},
		"list__row_select": {fmt.Sprint(item1.ID)},
	})
	permBulkAssertReloginRedirect(t, recNonAdmin, "non-admin POST list_action=delete")

	// 3. View-only staff: Delete button & checkboxes hidden; POST list_action=delete must NOT redirect to bulk delete
	env.SetUser(&TestUser{ID: 10, Username: "staff", LoggedIn: true, IsAdministrator: false})
	perms.Grant(permBulkAdminName+":access_admin", permBulkAdminName+":view_list")

	recViewGet := env.Get(indexURL)
	if recViewGet.Code != http.StatusOK {
		t.Fatalf("view-only GET list = %d, want 200", recViewGet.Code)
	}
	docView := env.ParseHTML(recViewGet)
	if docView.Find(`button[name="list_action"][value="delete"]`).Length() != 0 {
		t.Error("expected Delete bulk action button to be hidden for view-only user")
	}
	if docView.Find(`input[name="list__row_select"]`).Length() != 0 {
		t.Error("expected row select checkboxes to be hidden without bulk_actions perm")
	}

	recViewPost := env.PostForm(indexURL, url.Values{
		"list_action":      {"delete"},
		"list__row_select": {fmt.Sprint(item1.ID)},
	})
	if strings.HasPrefix(recViewPost.Header().Get("Location"), bulkBaseURL) {
		t.Fatalf("view-only user was unexpectedly redirected to bulk delete: %q", recViewPost.Header().Get("Location"))
	}
	if !itemExistsInDB(t, item1.ID) {
		t.Fatal("item1 must not be deleted by view-only user")
	}

	// 4. Staff with view_list + edit + bulk_actions (NO delete): Delete button still hidden, POST blocked
	perms.Grant(permBulkAdminName+":edit", permBulkAdminName+":bulk_actions")
	recEditGet := env.Get(indexURL)
	docEdit := env.ParseHTML(recEditGet)
	if docEdit.Find(`button[name="list_action"][value="delete"]`).Length() != 0 {
		t.Error("expected Delete bulk action button to be hidden for edit+bulk_actions user without delete perm")
	}
	recEditPost := env.PostForm(indexURL, url.Values{
		"list_action":      {"delete"},
		"list__row_select": {fmt.Sprint(item1.ID)},
	})
	if strings.HasPrefix(recEditPost.Header().Get("Location"), bulkBaseURL) {
		t.Fatalf("edit-only user was unexpectedly redirected to bulk delete: %q", recEditPost.Header().Get("Location"))
	}

	// 5. Staff with view_list + delete WITHOUT bulk_actions: Delete button hidden, POST does not redirect to bulk delete
	pNoBulk := newMockPermissionTester(false)
	pNoBulk.AllowAdmin = false
	pNoBulk.Grant(permBulkAdminName+":access_admin", permBulkAdminName+":view_list", permBulkAdminName+":delete")
	env.SetPermissions(pNoBulk)

	recNoBulkGet := env.Get(indexURL)
	docNoBulk := env.ParseHTML(recNoBulkGet)
	if docNoBulk.Find(`button[name="list_action"][value="delete"]`).Length() != 0 {
		t.Error("expected Delete bulk action button to be hidden when staff:bulk_actions is missing")
	}
	recNoBulkPost := env.PostForm(indexURL, url.Values{
		"list_action":      {"delete"},
		"list__row_select": {fmt.Sprint(item1.ID)},
	})
	if strings.HasPrefix(recNoBulkPost.Header().Get("Location"), bulkBaseURL) {
		t.Fatalf("user without staff:bulk_actions was unexpectedly redirected to bulk delete: %q", recNoBulkPost.Header().Get("Location"))
	}

	// 6. Staff with view_list + bulk_actions + delete: full 2-step bulk delete succeeds
	pFull := newMockPermissionTester(false)
	pFull.AllowAdmin = false
	pFull.Grant(
		permBulkAdminName+":access_admin",
		permBulkAdminName+":view_list",
		permBulkAdminName+":bulk_actions",
		permBulkAdminName+":delete",
	)
	env.SetPermissions(pFull)

	recFullGet := env.Get(indexURL)
	if recFullGet.Code != http.StatusOK {
		t.Fatalf("GET list with delete+bulk_actions = %d, want 200", recFullGet.Code)
	}
	docFull := env.ParseHTML(recFullGet)
	if docFull.Find(`button[name="list_action"][value="delete"]`).Length() == 0 {
		t.Fatalf("expected Delete bulk action button to be visible when bulk_actions+delete granted")
	}
	if docFull.Find(`input[name="list__row_select"]`).Length() == 0 {
		t.Fatalf("expected row select checkboxes to be visible")
	}

	recStep1 := env.PostForm(indexURL, url.Values{
		"list_action":      {"delete"},
		"list__row_select": {fmt.Sprint(item1.ID)},
	})
	if recStep1.Code != http.StatusSeeOther {
		t.Fatalf("POST list_action=delete status = %d, want 303", recStep1.Code)
	}
	confirmURL := recStep1.Header().Get("Location")
	if !strings.HasPrefix(confirmURL, bulkBaseURL+"?") || !strings.Contains(confirmURL, fmt.Sprintf("pk_list=%d", item1.ID)) {
		t.Fatalf("unexpected bulk delete redirect Location %q", confirmURL)
	}
	// Step 1 must NOT have deleted yet
	if !itemExistsInDB(t, item1.ID) {
		t.Fatal("POST list_action=delete must only redirect to confirmation, not delete immediately")
	}

	recStep2 := env.Get(confirmURL)
	if recStep2.Code != http.StatusOK {
		t.Fatalf("GET bulk delete confirmation = %d, want 200: %s", recStep2.Code, recStep2.Body.String())
	}
	recStep3 := env.PostForm(confirmURL, url.Values{})
	if recStep3.Code != http.StatusSeeOther {
		t.Fatalf("POST bulk delete confirm = %d, want 303", recStep3.Code)
	}
	if itemExistsInDB(t, item1.ID) {
		t.Error("expected item1 to be deleted after confirmation POST")
	}
	if !itemExistsInDB(t, item2.ID) {
		t.Error("expected unselected item2 to remain intact")
	}
}

// TestPermBulk_DeleteCustomPermissionsOverride verifies AdminBulkDeleteView respects
// explicit multiple Permissions configured on BaseAdminView (requiring ALL of them).
func TestPermBulk_DeleteCustomPermissionsOverride(t *testing.T) {
	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.Grant(permBulkAdminName + ":access_admin")

	env := permBulkNewStandardEnv(
		t,
		perms,
		[]BulkAction[*TestItem]{BulkActionDelete[*TestItem]()},
		AdminBulkDeleteView[*TestItem]{
			BaseAdminView: BaseAdminView[BulkDeleteableModel]{
				Permissions: []string{permBulkAdminName + ":delete", permBulkAdminName + ":purge_items"},
			},
		},
	)

	item := &TestItem{Name: "PurgeMe", Category: "special", Active: true}
	seedObjects(t, item)
	target := fmt.Sprintf("%s/apps/catalog/item/delete/?pk_list=%d", permBulkBaseURL, item.ID)

	// Only staff:delete -> denied on GET & POST
	perms.Grant(permBulkAdminName + ":delete")
	permBulkAssertReloginRedirect(t, env.Get(target), "only delete perm GET")
	permBulkAssertReloginRedirect(t, env.PostForm(target, url.Values{}), "only delete perm POST")
	if !itemExistsInDB(t, item.ID) {
		t.Fatal("item must not be deleted when missing second required permission")
	}

	// Only staff:purge_items (without staff:delete) -> denied on GET & POST
	pOnlyPurge := newMockPermissionTester(false)
	pOnlyPurge.AllowAdmin = false
	pOnlyPurge.Grant(permBulkAdminName+":access_admin", permBulkAdminName+":purge_items")
	env.SetPermissions(pOnlyPurge)
	permBulkAssertReloginRedirect(t, env.Get(target), "only purge_items GET")
	permBulkAssertReloginRedirect(t, env.PostForm(target, url.Values{}), "only purge_items POST")
	if !itemExistsInDB(t, item.ID) {
		t.Fatal("item must not be deleted when missing first required permission")
	}

	// Both required permissions granted -> succeeds
	pOnlyPurge.Grant(permBulkAdminName + ":delete")
	recGet := env.Get(target)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET with all custom perms = %d, want 200", recGet.Code)
	}
	recPost := env.PostForm(target, url.Values{})
	if recPost.Code != http.StatusSeeOther {
		t.Fatalf("POST with all custom perms = %d, want 303", recPost.Code)
	}
	if itemExistsInDB(t, item.ID) {
		t.Error("expected item to be deleted once all required custom permissions are granted")
	}
}

// TestPermBulk_DeleteObjectLevelPermissions extensively tests HasObjectPermission on bulk delete:
// all permitted, all denied, mixed batches in various orders, and _next redirect safety when denied.
func TestPermBulk_DeleteObjectLevelPermissions(t *testing.T) {
	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.CheckFunc = func(r *http.Request, obj any, p ...string) bool {
		for _, perm := range p {
			switch perm {
			case permBulkAdminName + ":access_admin", permBulkAdminName + ":view_list", permBulkAdminName + ":bulk_actions":
				continue
			case permBulkAdminName + ":delete":
				it, ok := obj.(*TestItem)
				if !ok || it == nil || it.Category == "protected" {
					return false
				}
			default:
				return false
			}
		}
		return true
	}

	env := permBulkNewStandardEnv(t, perms, []BulkAction[*TestItem]{BulkActionDelete[*TestItem]()}, AdminBulkDeleteView[*TestItem]{})

	var hookCalls int
	HOOK_MODEL_DELETE.RegisterHook(0, func(_ *Admin, _ *http.Request, _ Model, _ []attrs.Definer) {
		hookCalls++
	})

	allow1 := &TestItem{Name: "AllowOne", Category: "open", Order: 1, Active: true}
	allow2 := &TestItem{Name: "AllowTwo", Category: "open", Order: 2, Active: true}
	allow3 := &TestItem{Name: "AllowThree", Category: "open", Order: 3, Active: true}
	deny1 := &TestItem{Name: "SecretLockedOne", Category: "protected", Order: 4, Active: true}
	deny2 := &TestItem{Name: "SecretLockedTwo", Category: "protected", Order: 5, Active: true}
	seedObjects(t, allow1, allow2, allow3, deny1, deny2)

	bulkBaseURL := permBulkBaseURL + "/apps/catalog/item/delete/"

	// 1. All selected objects denied -> GET & POST denied, nothing deleted
	t.Run("all_selected_denied", func(t *testing.T) {
		hookCalls = 0
		u := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", bulkBaseURL, deny1.ID, deny2.ID)
		recGet := env.Get(u)
		permBulkAssertReloginRedirect(t, recGet, "all denied GET")
		if strings.Contains(recGet.Body.String(), "SecretLockedOne") || strings.Contains(recGet.Body.String(), "SecretLockedTwo") {
			t.Error("forbidden object names must not leak in denied GET response")
		}
		recPost := env.PostForm(u, url.Values{})
		permBulkAssertReloginRedirect(t, recPost, "all denied POST")
		if !itemExistsInDB(t, deny1.ID) || !itemExistsInDB(t, deny2.ID) {
			t.Fatal("denied objects must NEVER be deleted in DB")
		}
		if hookCalls != 0 {
			t.Errorf("HOOK_MODEL_DELETE calls = %d, want 0", hookCalls)
		}
	})

	// 2. Mixed batch [allowed, denied] -> forbidden NEVER deleted, whole batch denied
	t.Run("mixed_batch_allowed_first", func(t *testing.T) {
		hookCalls = 0
		u := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", bulkBaseURL, allow1.ID, deny1.ID)
		recGet := env.Get(u)
		permBulkAssertReloginRedirect(t, recGet, "mixed [allow,deny] GET")
		if strings.Contains(recGet.Body.String(), "SecretLockedOne") {
			t.Error("forbidden object name leaked in mixed batch GET response")
		}
		recPost := env.PostForm(u, url.Values{})
		permBulkAssertReloginRedirect(t, recPost, "mixed [allow,deny] POST")
		if !itemExistsInDB(t, deny1.ID) {
			t.Fatal("CRITICAL: forbidden object deny1 was deleted in mixed batch!")
		}
		if !itemExistsInDB(t, allow1.ID) {
			t.Error("expected atomic rejection so allow1 is also preserved in denied mixed batch")
		}
		if hookCalls != 0 {
			t.Errorf("HOOK_MODEL_DELETE calls = %d, want 0", hookCalls)
		}
	})

	// 3. Mixed batch [denied, allowed] -> forbidden NEVER deleted
	t.Run("mixed_batch_denied_first", func(t *testing.T) {
		hookCalls = 0
		u := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", bulkBaseURL, deny1.ID, allow1.ID)
		permBulkAssertReloginRedirect(t, env.Get(u), "mixed [deny,allow] GET")
		permBulkAssertReloginRedirect(t, env.PostForm(u, url.Values{}), "mixed [deny,allow] POST")
		if !itemExistsInDB(t, deny1.ID) || !itemExistsInDB(t, allow1.ID) {
			t.Fatal("neither item should be deleted in denied mixed batch")
		}
		if hookCalls != 0 {
			t.Errorf("HOOK_MODEL_DELETE calls = %d, want 0", hookCalls)
		}
	})

	// 4. Mixed batch [allowed1, allowed2, denied2] -> none deleted, _next cannot hijack denial redirect
	t.Run("mixed_batch_many_allowed_one_denied_with_next", func(t *testing.T) {
		hookCalls = 0
		u := fmt.Sprintf("%s?pk_list=%d&pk_list=%d&pk_list=%d", bulkBaseURL, allow1.ID, allow2.ID, deny2.ID)
		recPost := env.PostForm(u, url.Values{"_next": {"/hijacked-redirect/"}})
		permBulkAssertReloginRedirect(t, recPost, "mixed batch with _next POST")
		if recPost.Header().Get("Location") == "/hijacked-redirect/" {
			t.Fatal("_next param must not override permission denial redirect")
		}
		if !itemExistsInDB(t, deny2.ID) || !itemExistsInDB(t, allow1.ID) || !itemExistsInDB(t, allow2.ID) {
			t.Fatal("expected all items to remain intact in denied mixed batch")
		}
		if hookCalls != 0 {
			t.Errorf("HOOK_MODEL_DELETE calls = %d, want 0", hookCalls)
		}
	})

	// 5. All selected objects permitted -> GET 200, POST deletes ONLY selected permitted objects
	t.Run("all_selected_permitted", func(t *testing.T) {
		hookCalls = 0
		u := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", bulkBaseURL, allow1.ID, allow2.ID)
		recGet := env.Get(u)
		if recGet.Code != http.StatusOK {
			t.Fatalf("GET all permitted = %d, want 200: %s", recGet.Code, recGet.Body.String())
		}
		recPost := env.PostForm(u, url.Values{})
		if recPost.Code != http.StatusSeeOther {
			t.Fatalf("POST all permitted = %d, want 303", recPost.Code)
		}
		if itemExistsInDB(t, allow1.ID) || itemExistsInDB(t, allow2.ID) {
			t.Error("expected allow1 and allow2 to be deleted")
		}
		if !itemExistsInDB(t, allow3.ID) || !itemExistsInDB(t, deny1.ID) || !itemExistsInDB(t, deny2.ID) {
			t.Error("expected unselected allow3 and protected deny1/deny2 to remain intact in DB")
		}
		if hookCalls != 1 {
			t.Errorf("expected HOOK_MODEL_DELETE called once, got %d", hookCalls)
		}
	})
}

// TestPermBulk_DeleteModelScopedObjectPermissions checks whether bulk actions and bulk delete
// respect model-scoped HasObjectPermission (e.g., delete allowed on TestItem, denied on TestNote).
func TestPermBulk_DeleteModelScopedObjectPermissions(t *testing.T) {
	// Subtest A: Direct AdminBulkDeleteView enforces per-model object permissions (TestItem allowed, TestNote denied)
	t.Run("direct_bulk_delete_model_isolation", func(t *testing.T) {
		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		perms.CheckFunc = func(r *http.Request, obj any, p ...string) bool {
			for _, perm := range p {
				if perm == permBulkAdminName+":access_admin" {
					continue
				}
				if perm == permBulkAdminName+":delete" || perm == permBulkAdminName+":bulk_actions" {
					if _, isItem := obj.(*TestItem); isItem {
						continue
					}
					return false
				}
				return false
			}
			return true
		}

		env := permBulkNewStandardEnv(t, perms, []BulkAction[*TestItem]{BulkActionDelete[*TestItem]()}, AdminBulkDeleteView[*TestItem]{})
		item := &TestItem{Name: "DeletableItem", Active: true}
		note := &TestNote{Title: "ProtectedNote", Body: "keep"}
		seedObjects(t, item, note)

		// TestNote bulk delete must be denied on GET and POST
		noteBulkURL := fmt.Sprintf("%s/apps/catalog/note/delete/?pk_list=%d", permBulkBaseURL, note.ID)
		permBulkAssertReloginRedirect(t, env.Get(noteBulkURL), "TestNote bulk delete GET")
		permBulkAssertReloginRedirect(t, env.PostForm(noteBulkURL, url.Values{}), "TestNote bulk delete POST")
		if !permBulkNoteExistsInDB(t, note.ID) {
			t.Fatal("TestNote must NOT be deleted when delete perm is only granted for TestItem")
		}

		// TestItem bulk delete succeeds
		itemBulkURL := fmt.Sprintf("%s/apps/catalog/item/delete/?pk_list=%d", permBulkBaseURL, item.ID)
		if rec := env.Get(itemBulkURL); rec.Code != http.StatusOK {
			t.Fatalf("TestItem bulk delete GET = %d, want 200", rec.Code)
		}
		if rec := env.PostForm(itemBulkURL, url.Values{}); rec.Code != http.StatusSeeOther {
			t.Fatalf("TestItem bulk delete POST = %d, want 303", rec.Code)
		}
		if itemExistsInDB(t, item.ID) {
			t.Error("expected TestItem to be deleted")
		}
		if !permBulkNoteExistsInDB(t, note.ID) {
			t.Error("expected TestNote to remain untouched")
		}
	})

	// Subtest B: Model-scoped HasObjectPermission for bulk_actions + delete on TestItem only
	// (global HasPermission returns false because permissions are scoped per model).
	// Expected: BulkActionsMixin and BulkActionDelete pass model.GetObject() to HasObjectPermission
	// (matching view_list/add/edit/export in AdminListView) so TestItem shows the Delete action while TestNote hides it.
	t.Run("list_view_bulk_action_delete_uses_model_object_permission", func(t *testing.T) {
		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		perms.CheckFunc = func(r *http.Request, obj any, p ...string) bool {
			for _, perm := range p {
				if perm == permBulkAdminName+":access_admin" {
					continue
				}
				if perm == permBulkAdminName+":view_list" {
					if obj != nil {
						continue
					}
					return false
				}
				if perm == permBulkAdminName+":bulk_actions" || perm == permBulkAdminName+":delete" {
					// Granted ONLY on TestItem via HasObjectPermission (obj == *TestItem), NOT globally (obj == nil) and NOT on TestNote.
					if _, isItem := obj.(*TestItem); isItem {
						continue
					}
					return false
				}
				return false
			}
			return true
		}

		env := permBulkNewStandardEnv(t, perms, []BulkAction[*TestItem]{BulkActionDelete[*TestItem]()}, AdminBulkDeleteView[*TestItem]{})
		item := &TestItem{Name: "ModelScopedItem", Active: true}
		note := &TestNote{Title: "ModelScopedNote", Body: "keep"}
		seedObjects(t, item, note)

		recItem := env.Get(permBulkBaseURL + "/apps/catalog/item/")
		if recItem.Code != http.StatusOK {
			t.Fatalf("GET item list = %d, want 200", recItem.Code)
		}
		docItem := env.ParseHTML(recItem)
		if docItem.Find(`button[name="list_action"][value="delete"]`).Length() == 0 {
			t.Errorf("expected BulkActionDelete button on TestItem when HasObjectPermission(*TestItem, bulk_actions/delete) is true (BulkActionsMixin/BulkActionDelete likely calls HasPermission instead of HasObjectPermission)")
		}

		recNote := env.Get(permBulkBaseURL + "/apps/catalog/note/")
		if recNote.Code != http.StatusOK {
			t.Fatalf("GET note list = %d, want 200", recNote.Code)
		}
		docNote := env.ParseHTML(recNote)
		if docNote.Find(`button[name="list_action"][value="delete"]`).Length() != 0 {
			t.Errorf("expected BulkActionDelete button hidden on TestNote")
		}
	})

	// Subtest C: Global HasPermission("staff:bulk_actions"/"staff:delete") is true (e.g. user can delete TestItem),
	// while HasObjectPermission denies delete on TestNote.
	// Expected: BulkActionDelete must NOT be shown or accepted on TestNote list view!
	t.Run("bulk_action_delete_hidden_on_denied_model_when_global_perm_true", func(t *testing.T) {
		perms := newMockPermissionTester(false)
		perms.AllowAdmin = false
		perms.CheckFunc = func(r *http.Request, obj any, p ...string) bool {
			for _, perm := range p {
				if perm == permBulkAdminName+":access_admin" || perm == permBulkAdminName+":view_list" {
					continue
				}
				if perm == permBulkAdminName+":bulk_actions" || perm == permBulkAdminName+":delete" {
					if obj == nil {
						// Global capability true (user can bulk-delete some models)
						return true
					}
					if _, isNote := obj.(*TestNote); isNote {
						// Explicitly denied for TestNote
						return false
					}
					return true
				}
				return false
			}
			return true
		}

		env := permBulkNewStandardEnv(t, perms, []BulkAction[*TestItem]{BulkActionDelete[*TestItem]()}, AdminBulkDeleteView[*TestItem]{})
		note := &TestNote{Title: "NoDeleteNote", Body: "keep"}
		seedObjects(t, note)

		noteIndexURL := permBulkBaseURL + "/apps/catalog/note/"
		recNote := env.Get(noteIndexURL)
		if recNote.Code != http.StatusOK {
			t.Fatalf("GET note list = %d, want 200", recNote.Code)
		}
		docNote := env.ParseHTML(recNote)
		if docNote.Find(`button[name="list_action"][value="delete"]`).Length() != 0 {
			t.Errorf("expected BulkActionDelete button hidden on TestNote when HasObjectPermission(*TestNote, staff:delete) is false")
		}

		recPostNote := env.PostForm(noteIndexURL, url.Values{
			"list_action":      {"delete"},
			"list__row_select": {fmt.Sprint(note.ID)},
		})
		if strings.HasPrefix(recPostNote.Header().Get("Location"), permBulkBaseURL+"/apps/catalog/note/delete/") {
			t.Errorf("POST list_action=delete on TestNote must not redirect to bulk delete when HasObjectPermission(*TestNote, staff:delete) is false (got Location=%q)", recPostNote.Header().Get("Location"))
		}
		if !permBulkNoteExistsInDB(t, note.ID) {
			t.Fatal("TestNote must not be deleted")
		}
	})
}

// TestPermBulk_DisallowDelete verifies that DisallowDelete on LegacyModelOptions (and models not
// implementing BulkDeleteableModel) blocks bulk delete even when the user is a superuser with all perms.
func TestPermBulk_DisallowDelete(t *testing.T) {
	t.Run("legacy_model_options_disallow_delete_only_delete_action", func(t *testing.T) {
		app := &AppDefinition{
			Name: "catalog",
			Options: AppOptions{
				AppLabel: trans.S("Catalog"),
			},
		}
		itemOpts := LegacyModelOptions[*TestItem]{
			Name:           "item",
			Model:          &TestItem{},
			DisallowDelete: true,
			ListView: ListViewOptions[*TestItem]{
				ViewOptions: ViewOptions{Fields: []string{"ID", "Name", "Active"}},
				BulkActions: []BulkAction[*TestItem]{BulkActionDelete[*TestItem]()},
			},
		}

		env := newTestEnv(t, permBulkAdminName, permBulkBaseURL,
			withUser(&TestUser{ID: 1, Username: "superuser", LoggedIn: true, IsAdministrator: true}),
			withPermissions(newMockPermissionTester(true)),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(app, itemOpts),
		)

		var hookCalls int
		HOOK_MODEL_DELETE.RegisterHook(0, func(_ *Admin, _ *http.Request, _ Model, _ []attrs.Definer) {
			hookCalls++
		})

		item := &TestItem{Name: "Indestructible", Category: "core", Active: true}
		seedObjects(t, item)

		indexURL := permBulkBaseURL + "/apps/catalog/item/"
		bulkDeleteURL := fmt.Sprintf("%s/apps/catalog/item/delete/?pk_list=%d", permBulkBaseURL, item.ID)

		// 1. List view hides Delete button and checkboxes even for superuser
		recList := env.Get(indexURL)
		if recList.Code != http.StatusOK {
			t.Fatalf("GET list = %d, want 200", recList.Code)
		}
		doc := env.ParseHTML(recList)
		if doc.Find(`button[name="list_action"][value="delete"]`).Length() != 0 {
			t.Error("expected Delete bulk action button hidden when DisallowDelete=true")
		}
		if doc.Find(`input[name="list__row_select"]`).Length() != 0 {
			t.Error("expected row select checkboxes hidden when only action is disallowed Delete")
		}

		// 2. Direct POST list_action=delete on list view must NOT redirect to bulk delete
		recListPost := env.PostForm(indexURL, url.Values{
			"list_action":      {"delete"},
			"list__row_select": {fmt.Sprint(item.ID)},
		})
		if strings.Contains(recListPost.Header().Get("Location"), "/delete/") {
			t.Fatalf("DisallowDelete=true must prevent list_action=delete redirect, got Location=%q", recListPost.Header().Get("Location"))
		}

		// 3. Direct GET and POST to bulk delete endpoint must be rejected (404 route not registered)
		recBulkGet := env.Get(bulkDeleteURL)
		if recBulkGet.Code != http.StatusNotFound && recBulkGet.Code != http.StatusMethodNotAllowed && recBulkGet.Code != http.StatusForbidden {
			t.Errorf("GET bulk delete with DisallowDelete=true = %d, want 404/405/403", recBulkGet.Code)
		}
		recBulkPost := env.PostForm(bulkDeleteURL, url.Values{})
		if recBulkPost.Code != http.StatusNotFound && recBulkPost.Code != http.StatusMethodNotAllowed && recBulkPost.Code != http.StatusForbidden {
			t.Errorf("POST bulk delete with DisallowDelete=true = %d, want 404/405/403", recBulkPost.Code)
		}

		if !itemExistsInDB(t, item.ID) {
			t.Fatal("CRITICAL: item was deleted despite DisallowDelete=true")
		}
		if hookCalls != 0 {
			t.Errorf("HOOK_MODEL_DELETE called %d times, want 0", hookCalls)
		}
	})

	t.Run("disallow_delete_alongside_allowed_custom_bulk_action", func(t *testing.T) {
		publishAct := &permBulkRecordingAction{
			id:       "publish",
			label:    "Publish",
			order:    10,
			mutateDB: true,
		}
		app := &AppDefinition{
			Name:    "catalog",
			Options: AppOptions{AppLabel: trans.S("Catalog")},
		}
		itemOpts := LegacyModelOptions[*TestItem]{
			Name:           "item",
			Model:          &TestItem{},
			DisallowDelete: true,
			ListView: ListViewOptions[*TestItem]{
				ViewOptions: ViewOptions{Fields: []string{"ID", "Name", "Active"}},
				BulkActions: []BulkAction[*TestItem]{
					BulkActionDelete[*TestItem](),
					publishAct.toBulkAction(),
				},
			},
		}

		env := newTestEnv(t, permBulkAdminName, permBulkBaseURL,
			withUser(&TestUser{ID: 1, Username: "superuser", LoggedIn: true, IsAdministrator: true}),
			withPermissions(newMockPermissionTester(true)),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(app, itemOpts),
		)

		item := &TestItem{Name: "PublishableOnly", Active: true}
		seedObjects(t, item)
		indexURL := permBulkBaseURL + "/apps/catalog/item/"

		recList := env.Get(indexURL)
		doc := env.ParseHTML(recList)
		if doc.Find(`button[name="list_action"][value="publish"]`).Length() == 0 {
			t.Error("expected allowed custom bulk action button to remain visible")
		}
		if doc.Find(`button[name="list_action"][value="delete"]`).Length() != 0 {
			t.Error("expected Delete bulk action button hidden when DisallowDelete=true")
		}

		// Forged POST list_action=delete returns 400 Bad Request
		recDel := env.PostForm(indexURL, url.Values{
			"list_action":      {"delete"},
			"list__row_select": {fmt.Sprint(item.ID)},
		})
		if recDel.Code != http.StatusBadRequest {
			t.Errorf("POST list_action=delete with DisallowDelete=true = %d, want 400", recDel.Code)
		}
		if !itemExistsInDB(t, item.ID) {
			t.Fatal("item must remain in DB")
		}

		// Allowed publish action still succeeds
		recPub := env.PostForm(indexURL, url.Values{
			"list_action":      {"publish"},
			"list__row_select": {fmt.Sprint(item.ID)},
		})
		if recPub.Code != http.StatusSeeOther {
			t.Fatalf("POST allowed publish action = %d, want 303", recPub.Code)
		}
		if publishAct.calls != 1 {
			t.Errorf("publishAct.calls = %d, want 1", publishAct.calls)
		}
		assertItemActive(t, item.ID, false)
	})

	t.Run("non_bulk_deletable_model_blocks_bulk_delete_action", func(t *testing.T) {
		env := newTestEnv(t, permBulkAdminName, permBulkBaseURL,
			withUser(&TestUser{ID: 1, Username: "superuser", LoggedIn: true, IsAdministrator: true}),
			withPermissions(newMockPermissionTester(true)),
			withOnlyAppModels("catalog", &TestItem{}),
			withAdminApp(&Application{Name: "catalog", Label: trans.S("Catalog")},
				// Listable-only model does not implement BulkDeleteableModel
				newTestListModelConfig[*TestItem](
					ModelOptions[*TestItem]{
						Model:        &TestItem{},
						NameOverride: "item",
						Label:        trans.S("Item"),
						PluralLabel:  trans.S("Items"),
					},
					AdminListView[*TestItem]{
						FieldsView:  FieldsView{Fields: []string{"ID", "Name"}},
						BulkActions: []BulkAction[*TestItem]{BulkActionDelete[*TestItem]()},
					},
				),
			),
		)

		item := &TestItem{Name: "ListOnlyItem", Active: true}
		seedObjects(t, item)
		indexURL := permBulkBaseURL + "/apps/catalog/item/"

		rec := env.Get(indexURL)
		doc := env.ParseHTML(rec)
		if doc.Find(`button[name="list_action"][value="delete"]`).Length() != 0 {
			t.Error("expected Delete bulk action button hidden on non-BulkDeleteableModel")
		}
		recBulk := env.PostForm(fmt.Sprintf("%sdelete/?pk_list=%d", indexURL, item.ID), url.Values{})
		if recBulk.Code != http.StatusNotFound && recBulk.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST bulk delete on non-BulkDeleteableModel = %d, want 404/405", recBulk.Code)
		}
		if !itemExistsInDB(t, item.ID) {
			t.Fatal("item must not be deleted on non-BulkDeleteableModel")
		}
	})
}

// TestPermBulk_CustomActionSingleAndMultiplePermissions verifies single, multiple, and
// PermissionsFn+Permissions enforcement for custom BulkActions in both HTML visibility and POST execution.
func TestPermBulk_CustomActionSingleAndMultiplePermissions(t *testing.T) {
	publishAct := &permBulkRecordingAction{
		id:       "publish",
		label:    "Publish",
		order:    1,
		perms:    []string{"catalog:publish"},
		mutateDB: true,
	}
	exportAct := &permBulkRecordingAction{
		id:    "export_csv",
		label: "Export CSV",
		order: 2,
		perms: []string{"catalog:export"},
	}
	publishAndExportAct := &permBulkRecordingAction{
		id:       "publish_and_export",
		label:    "Publish & Export",
		order:    3,
		perms:    []string{"catalog:publish", "catalog:export"},
		mutateDB: true,
	}
	var allowFnFlag bool
	fnAndPermAct := &permBulkRecordingAction{
		id:    "guarded_archive",
		label: "Guarded Archive",
		order: 4,
		perms: []string{"catalog:archive"},
		permsFn: func(_ *http.Request, _ Model) bool {
			return allowFnFlag
		},
		mutateDB: true,
	}

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.Grant(permBulkAdminName+":access_admin", permBulkAdminName+":view_list")

	env := permBulkNewStandardEnv(
		t,
		perms,
		[]BulkAction[*TestItem]{
			publishAct.toBulkAction(),
			exportAct.toBulkAction(),
			publishAndExportAct.toBulkAction(),
			fnAndPermAct.toBulkAction(),
		},
		AdminBulkDeleteView[*TestItem]{},
	)

	item1 := &TestItem{Name: "Draft One", Category: "news", Active: true}
	item2 := &TestItem{Name: "Draft Two", Category: "news", Active: true}
	seedObjects(t, item1, item2)
	indexURL := permBulkBaseURL + "/apps/catalog/item/"

	resetAll := func() {
		publishAct.reset()
		exportAct.reset()
		publishAndExportAct.reset()
		fnAndPermAct.reset()
	}

	// 1. User has catalog:publish + catalog:export WITHOUT staff:bulk_actions -> ALL hidden, direct POSTs do NOT execute
	t.Run("custom_perms_without_bulk_actions_gate", func(t *testing.T) {
		resetAll()
		p := newMockPermissionTester(false)
		p.AllowAdmin = false
		p.Grant(permBulkAdminName+":access_admin", permBulkAdminName+":view_list", "catalog:publish", "catalog:export")
		env.SetPermissions(p)

		doc := env.ParseHTML(env.Get(indexURL))
		for _, id := range []string{"publish", "export_csv", "publish_and_export", "guarded_archive"} {
			if doc.Find(fmt.Sprintf(`button[name="list_action"][value="%s"]`, id)).Length() != 0 {
				t.Errorf("expected action %q hidden without %s:bulk_actions", id, permBulkAdminName)
			}
		}

		for _, id := range []string{"publish", "export_csv", "publish_and_export"} {
			env.PostForm(indexURL, url.Values{
				"list_action":      {id},
				"list__row_select": {fmt.Sprint(item1.ID)},
			})
		}
		if publishAct.calls != 0 || exportAct.calls != 0 || publishAndExportAct.calls != 0 {
			t.Fatalf("callbacks must NOT execute without bulk_actions perm: publish=%d export=%d both=%d",
				publishAct.calls, exportAct.calls, publishAndExportAct.calls)
		}
		assertItemActive(t, item1.ID, true)
	})

	// 2. User has staff:bulk_actions + catalog:publish ONLY (no catalog:export, no catalog:archive)
	t.Run("single_custom_perm_visibility_and_direct_post_enforcement", func(t *testing.T) {
		resetAll()
		p := newMockPermissionTester(false)
		p.AllowAdmin = false
		p.Grant(permBulkAdminName+":access_admin", permBulkAdminName+":view_list", permBulkAdminName+":bulk_actions", "catalog:publish")
		env.SetPermissions(p)

		doc := env.ParseHTML(env.Get(indexURL))
		if doc.Find(`button[name="list_action"][value="publish"]`).Length() == 0 {
			t.Error("expected publish button visible when catalog:publish granted")
		}
		if doc.Find(`button[name="list_action"][value="export_csv"]`).Length() != 0 {
			t.Error("expected export_csv button hidden without catalog:export")
		}
		if doc.Find(`button[name="list_action"][value="publish_and_export"]`).Length() != 0 {
			t.Error("expected publish_and_export button hidden when only one of two required perms granted")
		}
		if doc.Find(`button[name="list_action"][value="guarded_archive"]`).Length() != 0 {
			t.Error("expected guarded_archive button hidden without catalog:archive")
		}

		// Direct POST to forbidden export_csv -> 400 Bad Request, callback NOT called
		recExport := env.PostForm(indexURL, url.Values{
			"list_action":      {"export_csv"},
			"list__row_select": {fmt.Sprint(item1.ID)},
		})
		if recExport.Code != http.StatusBadRequest && recExport.Code != http.StatusForbidden {
			t.Errorf("POST forbidden export_csv = %d, want 400/403", recExport.Code)
		}
		if exportAct.calls != 0 {
			t.Fatalf("CRITICAL: forbidden export_csv callback executed (%d calls)", exportAct.calls)
		}

		// Direct POST to multi-perm publish_and_export (has only 1 of 2 perms) -> 400/403, callback NOT called
		recBoth := env.PostForm(indexURL, url.Values{
			"list_action":      {"publish_and_export"},
			"list__row_select": {fmt.Sprint(item1.ID)},
		})
		if recBoth.Code != http.StatusBadRequest && recBoth.Code != http.StatusForbidden {
			t.Errorf("POST partial-perm publish_and_export = %d, want 400/403", recBoth.Code)
		}
		if publishAndExportAct.calls != 0 {
			t.Fatalf("CRITICAL: publish_and_export callback executed with partial permissions")
		}
		assertItemActive(t, item1.ID, true)

		// Direct POST to permitted publish on item1 only -> 303, executes ONLY for item1
		recPub := env.PostForm(indexURL, url.Values{
			"list_action":      {"publish"},
			"list__row_select": {fmt.Sprint(item1.ID)},
		})
		if recPub.Code != http.StatusSeeOther {
			t.Fatalf("POST permitted publish = %d, want 303", recPub.Code)
		}
		if publishAct.calls != 1 || len(publishAct.executedIDs) != 1 || publishAct.executedIDs[0] != item1.ID {
			t.Errorf("unexpected publish execution: calls=%d ids=%v", publishAct.calls, publishAct.executedIDs)
		}
		assertItemActive(t, item1.ID, false)
		assertItemActive(t, item2.ID, true)
	})

	// 3. Grant BOTH catalog:publish + catalog:export -> publish_and_export now visible and executable
	t.Run("multiple_custom_perms_all_granted", func(t *testing.T) {
		resetAll()
		p := newMockPermissionTester(false)
		p.AllowAdmin = false
		p.Grant(
			permBulkAdminName+":access_admin",
			permBulkAdminName+":view_list",
			permBulkAdminName+":bulk_actions",
			"catalog:publish",
			"catalog:export",
		)
		env.SetPermissions(p)

		doc := env.ParseHTML(env.Get(indexURL))
		if doc.Find(`button[name="list_action"][value="publish_and_export"]`).Length() == 0 {
			t.Error("expected publish_and_export button visible once both perms granted")
		}

		rec := env.PostForm(indexURL, url.Values{
			"list_action":      {"publish_and_export"},
			"list__row_select": {fmt.Sprint(item2.ID)},
		})
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("POST publish_and_export with both perms = %d, want 303", rec.Code)
		}
		if publishAndExportAct.calls != 1 || len(publishAndExportAct.executedIDs) != 1 || publishAndExportAct.executedIDs[0] != item2.ID {
			t.Errorf("unexpected publish_and_export execution: calls=%d ids=%v", publishAndExportAct.calls, publishAndExportAct.executedIDs)
		}
		assertItemActive(t, item2.ID, false)
	})

	// 4. PermissionsFn AND Permissions on BaseBulkAction must BOTH pass
	t.Run("permissions_fn_combined_with_permissions_slice", func(t *testing.T) {
		resetAll()
		if _, err := queries.GetQuerySet(&TestItem{}).Filter("ID", item1.ID).Select("Active").Update(&TestItem{Active: true}); err != nil {
			t.Fatalf("failed to reset item1.Active: %v", err)
		}
		p := newMockPermissionTester(false)
		p.AllowAdmin = false
		p.Grant(
			permBulkAdminName+":access_admin",
			permBulkAdminName+":view_list",
			permBulkAdminName+":bulk_actions",
			"catalog:publish", // keeps len(m.Actions) > 0
			"catalog:archive",
		)
		env.SetPermissions(p)

		// Permissions slice granted, but PermissionsFn returns false -> hidden & rejected
		allowFnFlag = false
		docDenied := env.ParseHTML(env.Get(indexURL))
		if docDenied.Find(`button[name="list_action"][value="guarded_archive"]`).Length() != 0 {
			t.Error("expected guarded_archive hidden when PermissionsFn returns false")
		}
		recDenied := env.PostForm(indexURL, url.Values{
			"list_action":      {"guarded_archive"},
			"list__row_select": {fmt.Sprint(item1.ID)},
		})
		if recDenied.Code != http.StatusBadRequest && recDenied.Code != http.StatusForbidden {
			t.Errorf("POST guarded_archive when PermissionsFn=false = %d, want 400/403", recDenied.Code)
		}
		if fnAndPermAct.calls != 0 {
			t.Fatal("guarded_archive must not execute when PermissionsFn returns false")
		}

		// PermissionsFn returns true, but Permissions slice NOT granted -> hidden & rejected
		allowFnFlag = true
		p.Deny("catalog:archive")
		docNoSlice := env.ParseHTML(env.Get(indexURL))
		if docNoSlice.Find(`button[name="list_action"][value="guarded_archive"]`).Length() != 0 {
			t.Error("expected guarded_archive hidden when Permissions slice denied")
		}
		recNoSlice := env.PostForm(indexURL, url.Values{
			"list_action":      {"guarded_archive"},
			"list__row_select": {fmt.Sprint(item1.ID)},
		})
		if recNoSlice.Code != http.StatusBadRequest && recNoSlice.Code != http.StatusForbidden {
			t.Errorf("POST guarded_archive when Permissions slice denied = %d, want 400/403", recNoSlice.Code)
		}
		if fnAndPermAct.calls != 0 {
			t.Fatal("guarded_archive must not execute when Permissions slice is denied")
		}

		// Both PermissionsFn and Permissions slice granted -> visible & executes
		p.Grant("catalog:archive")
		docAllowed := env.ParseHTML(env.Get(indexURL))
		if docAllowed.Find(`button[name="list_action"][value="guarded_archive"]`).Length() == 0 {
			t.Error("expected guarded_archive visible when both PermissionsFn and Permissions pass")
		}
		recAllowed := env.PostForm(indexURL, url.Values{
			"list_action":      {"guarded_archive"},
			"list__row_select": {fmt.Sprint(item1.ID)},
		})
		if recAllowed.Code != http.StatusSeeOther {
			t.Fatalf("POST guarded_archive when permitted = %d, want 303", recAllowed.Code)
		}
		if fnAndPermAct.calls != 1 {
			t.Errorf("fnAndPermAct.calls = %d, want 1", fnAndPermAct.calls)
		}
	})
}

// TestPermBulk_DirectPOSTForbiddenActionWhenZeroActionsAllowed verifies that when a user has
// view_list permission but ZERO permitted bulk actions (e.g. lacks staff:bulk_actions or lacks
// every configured action's permissions), a direct POST attempting to execute a bulk action:
// 1. NEVER executes the action callback or mutates DB, AND
// 2. Returns an HTTP denial/error status rather than silently returning 200 OK.
func TestPermBulk_DirectPOSTForbiddenActionWhenZeroActionsAllowed(t *testing.T) {
	publishAct := &permBulkRecordingAction{
		id:       "publish",
		label:    "Publish",
		order:    1,
		perms:    []string{"catalog:publish"},
		mutateDB: true,
	}

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	env := permBulkNewStandardEnv(
		t,
		perms,
		[]BulkAction[*TestItem]{
			BulkActionDelete[*TestItem](),
			publishAct.toBulkAction(),
		},
		AdminBulkDeleteView[*TestItem]{},
	)

	item := &TestItem{Name: "ProtectedDraft", Category: "secret", Active: true}
	seedObjects(t, item)
	indexURL := permBulkBaseURL + "/apps/catalog/item/"

	cases := []struct {
		name   string
		grant  []string
		action string
	}{
		{
			name:   "no_bulk_actions_perm_posting_custom_action",
			grant:  []string{permBulkAdminName + ":access_admin", permBulkAdminName + ":view_list"},
			action: "publish",
		},
		{
			name:   "has_bulk_actions_perm_but_lacks_all_action_perms_posting_custom_action",
			grant:  []string{permBulkAdminName + ":access_admin", permBulkAdminName + ":view_list", permBulkAdminName + ":bulk_actions"},
			action: "publish",
		},
		{
			name:   "no_bulk_actions_perm_posting_delete_action",
			grant:  []string{permBulkAdminName + ":access_admin", permBulkAdminName + ":view_list"},
			action: "delete",
		},
		{
			name:   "has_bulk_actions_perm_no_delete_posting_delete_action",
			grant:  []string{permBulkAdminName + ":access_admin", permBulkAdminName + ":view_list", permBulkAdminName + ":bulk_actions"},
			action: "delete",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			publishAct.reset()
			p := newMockPermissionTester(false)
			p.AllowAdmin = false
			p.Grant(tc.grant...)
			env.SetPermissions(p)

			rec := env.PostForm(indexURL, url.Values{
				"list_action":      {tc.action},
				"list__row_select": {fmt.Sprint(item.ID)},
			})

			// Invariant 1: Callback must NEVER run and DB must remain untouched
			if publishAct.calls != 0 {
				t.Fatalf("CRITICAL: forbidden bulk action %q executed callback!", tc.action)
			}
			assertItemActive(t, item.ID, true)
			if !itemExistsInDB(t, item.ID) {
				t.Fatal("CRITICAL: item was deleted by forbidden bulk action!")
			}

			// Invariant 2: Unauthorized POST with list_action should be explicitly rejected (403/400/relogin), NOT 200 OK
			permBulkAssertDeniedStatus(t, rec, tc.name)
		})
	}
}

// TestPermBulk_CustomActionObjectLevelPermissions verifies custom BulkActions that perform
// object-level permission checks (both filtering mode and fail-closed atomic mode).
func TestPermBulk_CustomActionObjectLevelPermissions(t *testing.T) {
	filterAct := &permBulkRecordingAction{
		id:         "publish_filtered",
		label:      "Publish Filtered",
		order:      1,
		perms:      []string{"catalog:publish"},
		objectPerm: "catalog:publish",
		mutateDB:   true,
	}
	atomicAct := &permBulkRecordingAction{
		id:             "publish_atomic",
		label:          "Publish Atomic",
		order:          2,
		perms:          []string{"catalog:publish"},
		objectPerm:     "catalog:publish",
		atomicObjCheck: true,
		mutateDB:       true,
	}

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.CheckFunc = func(r *http.Request, obj any, p ...string) bool {
		for _, perm := range p {
			switch perm {
			case permBulkAdminName + ":access_admin",
				permBulkAdminName + ":view_list",
				permBulkAdminName + ":bulk_actions":
				continue
			case "catalog:publish":
				if obj == nil {
					return true
				}
				if it, ok := obj.(*TestItem); ok {
					return it.Category != "locked"
				}
				return false
			default:
				return false
			}
		}
		return true
	}

	env := permBulkNewStandardEnv(
		t,
		perms,
		[]BulkAction[*TestItem]{
			filterAct.toBulkAction(),
			atomicAct.toBulkAction(),
		},
		AdminBulkDeleteView[*TestItem]{},
	)

	open1 := &TestItem{Name: "Open1", Category: "public", Active: true}
	open2 := &TestItem{Name: "Open2", Category: "public", Active: true}
	locked1 := &TestItem{Name: "Locked1", Category: "locked", Active: true}
	locked2 := &TestItem{Name: "Locked2", Category: "locked", Active: true}
	seedObjects(t, open1, open2, locked1, locked2)

	indexURL := permBulkBaseURL + "/apps/catalog/item/"

	// 1. Filtering action on mixed batch [open1, locked1]: mutates ONLY open1, locked1 untouched
	t.Run("filtering_action_mixed_batch", func(t *testing.T) {
		filterAct.reset()
		rec := env.PostForm(indexURL, url.Values{
			"list_action":      {"publish_filtered"},
			"list__row_select": {fmt.Sprint(open1.ID), fmt.Sprint(locked1.ID)},
		})
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("POST publish_filtered mixed = %d, want 303", rec.Code)
		}
		if len(filterAct.executedIDs) != 1 || filterAct.executedIDs[0] != open1.ID {
			t.Errorf("executedIDs = %v, want [%d]", filterAct.executedIDs, open1.ID)
		}
		if len(filterAct.deniedIDs) != 1 || filterAct.deniedIDs[0] != locked1.ID {
			t.Errorf("deniedIDs = %v, want [%d]", filterAct.deniedIDs, locked1.ID)
		}
		assertItemActive(t, open1.ID, false)
		assertItemActive(t, locked1.ID, true)
		assertItemActive(t, open2.ID, true)
	})

	// 2. Filtering action on all-denied batch [locked1, locked2]: mutates nothing
	t.Run("filtering_action_all_denied", func(t *testing.T) {
		filterAct.reset()
		env.PostForm(indexURL, url.Values{
			"list_action":      {"publish_filtered"},
			"list__row_select": {fmt.Sprint(locked1.ID), fmt.Sprint(locked2.ID)},
		})
		if len(filterAct.executedIDs) != 0 {
			t.Errorf("expected 0 executedIDs on all-denied batch, got %v", filterAct.executedIDs)
		}
		assertItemActive(t, locked1.ID, true)
		assertItemActive(t, locked2.ID, true)
	})

	// 3. Atomic action on mixed batch [open2, locked2]: fails and mutates NEITHER object
	t.Run("atomic_action_mixed_batch_rejects_all", func(t *testing.T) {
		atomicAct.reset()
		rec := env.PostForm(indexURL, url.Values{
			"list_action":      {"publish_atomic"},
			"list__row_select": {fmt.Sprint(open2.ID), fmt.Sprint(locked2.ID)},
		})
		if rec.Code == http.StatusOK || rec.Code == http.StatusSeeOther {
			t.Errorf("expected error status on atomic object permission failure, got %d", rec.Code)
		}
		assertItemActive(t, open2.ID, true)
		assertItemActive(t, locked2.ID, true)
	})

	// 4. Atomic action on permitted-only batch [open2]: succeeds
	t.Run("atomic_action_all_permitted", func(t *testing.T) {
		atomicAct.reset()
		rec := env.PostForm(indexURL, url.Values{
			"list_action":      {"publish_atomic"},
			"list__row_select": {fmt.Sprint(open2.ID)},
		})
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("POST publish_atomic permitted = %d, want 303", rec.Code)
		}
		assertItemActive(t, open2.ID, false)
		assertItemActive(t, locked2.ID, true)
	})
}

// TestPermBulk_EdgeCasesForgedUnknownAndEmptyAction tests unknown/forged action names and empty action names.
func TestPermBulk_EdgeCasesForgedUnknownAndEmptyAction(t *testing.T) {
	publishAct := &permBulkRecordingAction{
		id:       "publish",
		label:    "Publish",
		order:    1,
		perms:    []string{"catalog:publish"},
		mutateDB: true,
	}

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.Grant(
		permBulkAdminName+":access_admin",
		permBulkAdminName+":view_list",
		permBulkAdminName+":bulk_actions",
		"catalog:publish",
	)
	env := permBulkNewStandardEnv(t, perms, []BulkAction[*TestItem]{publishAct.toBulkAction()}, AdminBulkDeleteView[*TestItem]{})

	item := &TestItem{Name: "EdgeItem", Active: true}
	seedObjects(t, item)
	indexURL := permBulkBaseURL + "/apps/catalog/item/"

	// 1. Forged/unknown action name when user has permitted actions -> 400 Bad Request, no execution
	t.Run("forged_action_with_permitted_actions", func(t *testing.T) {
		publishAct.reset()
		for _, forged := range []string{"nonexistent", "delete", "../admin", "PUBLISH", "publish;drop"} {
			rec := env.PostForm(indexURL, url.Values{
				"list_action":      {forged},
				"list__row_select": {fmt.Sprint(item.ID)},
			})
			if rec.Code != http.StatusBadRequest {
				t.Errorf("POST forged action %q = %d, want 400 Bad Request", forged, rec.Code)
			}
		}
		if publishAct.calls != 0 {
			t.Errorf("publishAct.calls = %d, want 0", publishAct.calls)
		}
		assertItemActive(t, item.ID, true)
	})

	// 2. Empty list_action="" -> must NOT execute any bulk action
	t.Run("empty_list_action_no_execution", func(t *testing.T) {
		publishAct.reset()
		rec := env.PostForm(indexURL, url.Values{
			"list_action":      {""},
			"list__row_select": {fmt.Sprint(item.ID)},
		})
		if rec.Code != http.StatusOK {
			t.Errorf("POST empty list_action = %d, want 200", rec.Code)
		}
		if publishAct.calls != 0 {
			t.Errorf("empty list_action must not invoke bulk action, got %d calls", publishAct.calls)
		}
		assertItemActive(t, item.ID, true)
	})

	// 3. Forged/unknown action name when user has ZERO permitted bulk actions -> must reject, not 200 OK
	t.Run("forged_action_with_zero_permitted_actions", func(t *testing.T) {
		publishAct.reset()
		pViewOnly := newMockPermissionTester(false)
		pViewOnly.AllowAdmin = false
		pViewOnly.Grant(permBulkAdminName+":access_admin", permBulkAdminName+":view_list")
		env.SetPermissions(pViewOnly)

		rec := env.PostForm(indexURL, url.Values{
			"list_action":      {"forged_action"},
			"list__row_select": {fmt.Sprint(item.ID)},
		})
		if publishAct.calls != 0 {
			t.Fatal("forged action must not invoke callbacks")
		}
		assertItemActive(t, item.ID, true)
		permBulkAssertDeniedStatus(t, rec, "forged action with zero permitted actions")
	})
}

// TestPermBulk_EdgeCasesEmptyPKList tests empty PK lists on both direct bulk delete and
// list-view bulk actions:
// - Direct bulk delete endpoint requires non-empty pk_list (400 Bad Request).
// - List-view bulk actions with empty list__row_select intentionally target all rows in the
//   filtered queryset when permitted, while still denying unauthorized users and respecting
//   object-level permissions.
func TestPermBulk_EdgeCasesEmptyPKList(t *testing.T) {
	deactivateAct := &permBulkRecordingAction{
		id:       "deactivate",
		label:    "Deactivate",
		order:    1,
		perms:    []string{"catalog:deactivate"},
		mutateDB: true,
	}
	deactivateObjAct := &permBulkRecordingAction{
		id:         "deactivate_obj",
		label:      "Deactivate Filtered",
		order:      2,
		perms:      []string{"catalog:deactivate"},
		objectPerm: "catalog:deactivate",
		mutateDB:   true,
	}

	perms := newMockPermissionTester(true)
	env := permBulkNewStandardEnv(
		t,
		perms,
		[]BulkAction[*TestItem]{
			BulkActionDelete[*TestItem](),
			deactivateAct.toBulkAction(),
			deactivateObjAct.toBulkAction(),
		},
		AdminBulkDeleteView[*TestItem]{},
	)
	env.SetUser(&TestUser{ID: 1, Username: "superuser", LoggedIn: true, IsAdministrator: true})

	var hookCalls int
	HOOK_MODEL_DELETE.RegisterHook(0, func(_ *Admin, _ *http.Request, _ Model, _ []attrs.Definer) {
		hookCalls++
	})

	item1 := &TestItem{Name: "RowOne", Category: "open", Active: true}
	item2 := &TestItem{Name: "RowTwo", Category: "locked", Active: true}
	seedObjects(t, item1, item2)

	indexURL := permBulkBaseURL + "/apps/catalog/item/"
	bulkBaseURL := permBulkBaseURL + "/apps/catalog/item/delete/"

	// 1. Direct bulk delete with missing / blank pk_list -> 400 Bad Request, nothing deleted
	t.Run("direct_bulk_delete_empty_pk_list", func(t *testing.T) {
		hookCalls = 0
		for _, target := range []string{
			bulkBaseURL,
			bulkBaseURL + "?pk_list=",
			bulkBaseURL + "?pk_list=&pk_list=",
		} {
			if rec := env.Get(target); rec.Code != http.StatusBadRequest {
				t.Errorf("GET %s = %d, want 400", target, rec.Code)
			}
			if rec := env.PostForm(target, url.Values{}); rec.Code != http.StatusBadRequest {
				t.Errorf("POST %s = %d, want 400", target, rec.Code)
			}
		}
		if permBulkItemCountInDB(t) != 2 {
			t.Fatalf("expected all 2 items intact, got %d", permBulkItemCountInDB(t))
		}
		if hookCalls != 0 {
			t.Errorf("HOOK_MODEL_DELETE calls = %d, want 0", hookCalls)
		}
	})

	// 2. Unauthorized user posting bulk action with empty list__row_select is still denied
	t.Run("list_view_empty_selection_denied_for_unauthorized_user", func(t *testing.T) {
		deactivateAct.reset()
		pNoBulk := newMockPermissionTester(false)
		pNoBulk.AllowAdmin = false
		pNoBulk.Grant(permBulkAdminName+":access_admin", permBulkAdminName+":view_list")
		env.SetPermissions(pNoBulk)
		env.SetUser(&TestUser{ID: 10, Username: "viewer", LoggedIn: true, IsAdministrator: false})

		recDel := env.PostForm(indexURL, url.Values{
			"list_action": {"delete"},
		})
		permBulkAssertDeniedStatus(t, recDel, "unauthorized empty selection delete")
		if strings.HasPrefix(recDel.Header().Get("Location"), bulkBaseURL) {
			t.Errorf("unauthorized user was redirected to bulk delete: %q", recDel.Header().Get("Location"))
		}

		recAct := env.PostForm(indexURL, url.Values{
			"list_action": {"deactivate"},
		})
		permBulkAssertDeniedStatus(t, recAct, "unauthorized empty selection deactivate")
		if deactivateAct.calls != 0 {
			t.Fatalf("unauthorized empty selection executed bulk action (%d calls)", deactivateAct.calls)
		}
		assertItemActive(t, item1.ID, true)
		assertItemActive(t, item2.ID, true)
		if permBulkItemCountInDB(t) != 2 {
			t.Fatalf("expected all 2 items intact, got %d", permBulkItemCountInDB(t))
		}
	})

	// 3. Authorized user with object-level restrictions: empty list__row_select applies to
	// all rows in the queryset while respecting per-object permissions.
	t.Run("list_view_empty_selection_respects_object_permissions", func(t *testing.T) {
		deactivateObjAct.reset()
		pObj := newMockPermissionTester(false)
		pObj.AllowAdmin = false
		pObj.CheckFunc = func(r *http.Request, obj any, p ...string) bool {
			for _, perm := range p {
				switch perm {
				case permBulkAdminName + ":access_admin",
					permBulkAdminName + ":view_list",
					permBulkAdminName + ":bulk_actions":
					continue
				case "catalog:deactivate", permBulkAdminName + ":delete":
					if obj == nil {
						return true
					}
					if it, ok := obj.(*TestItem); ok {
						return it.Category != "locked"
					}
					return false
				default:
					return false
				}
			}
			return true
		}
		env.SetPermissions(pObj)
		env.SetUser(&TestUser{ID: 11, Username: "scoped_staff", LoggedIn: true, IsAdministrator: false})

		rec := env.PostForm(indexURL, url.Values{
			"list_action": {"deactivate_obj"},
		})
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("POST deactivate_obj with empty selection = %d, want 303", rec.Code)
		}
		if len(deactivateObjAct.executedIDs) != 1 || deactivateObjAct.executedIDs[0] != item1.ID {
			t.Errorf("executedIDs = %v, want [%d]", deactivateObjAct.executedIDs, item1.ID)
		}
		if len(deactivateObjAct.deniedIDs) != 1 || deactivateObjAct.deniedIDs[0] != item2.ID {
			t.Errorf("deniedIDs = %v, want [%d]", deactivateObjAct.deniedIDs, item2.ID)
		}
		assertItemActive(t, item1.ID, false)
		assertItemActive(t, item2.ID, true)

		// Bulk delete with empty selection redirects with all rows, and confirmation view enforces object-level delete perms
		recDel := env.PostForm(indexURL, url.Values{
			"list_action": {"delete"},
		})
		if recDel.Code != http.StatusSeeOther {
			t.Fatalf("POST delete with empty selection = %d, want 303", recDel.Code)
		}
		confirmURL := recDel.Header().Get("Location")
		if !strings.HasPrefix(confirmURL, bulkBaseURL+"?") ||
			!strings.Contains(confirmURL, fmt.Sprintf("pk_list=%d", item1.ID)) ||
			!strings.Contains(confirmURL, fmt.Sprintf("pk_list=%d", item2.ID)) {
			t.Fatalf("expected bulk delete redirect with all queryset rows, got %q", confirmURL)
		}
		permBulkAssertReloginRedirect(t, env.PostForm(confirmURL, url.Values{}), "bulk delete confirm with locked object")
		if permBulkItemCountInDB(t) != 2 {
			t.Fatalf("expected both items preserved when batch contains locked object, got %d", permBulkItemCountInDB(t))
		}
	})

	// 4. List view POST list_action=delete with empty list__row_select intentionally targets all rows in queryset
	t.Run("list_view_bulk_delete_empty_selection_targets_all_rows", func(t *testing.T) {
		env.SetPermissions(newMockPermissionTester(true))
		env.SetUser(&TestUser{ID: 1, Username: "superuser", LoggedIn: true, IsAdministrator: true})

		rec := env.PostForm(indexURL, url.Values{
			"list_action": {"delete"},
		})
		loc := rec.Header().Get("Location")
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("POST list_action=delete with empty selection = %d, want 303 (Location=%q)", rec.Code, loc)
		}
		if !strings.HasPrefix(loc, bulkBaseURL+"?") ||
			!strings.Contains(loc, fmt.Sprintf("pk_list=%d", item1.ID)) ||
			!strings.Contains(loc, fmt.Sprintf("pk_list=%d", item2.ID)) {
			t.Errorf("expected POST list_action=delete with empty list__row_select to target all queryset rows, got Location=%q", loc)
		}
		if permBulkItemCountInDB(t) != 2 {
			t.Fatalf("step 1 redirect must not delete rows before confirmation, got count=%d", permBulkItemCountInDB(t))
		}
	})

	// 5. List view POST custom bulk action with empty list__row_select intentionally applies to all rows in queryset
	t.Run("list_view_custom_action_empty_selection_applies_to_all_rows", func(t *testing.T) {
		if _, err := queries.GetQuerySet(&TestItem{}).Filter("ID__in", []int{item1.ID, item2.ID}).Select("Active").Update(&TestItem{Active: true}); err != nil {
			t.Fatalf("reset Active=true failed: %v", err)
		}
		deactivateAct.reset()
		env.SetPermissions(newMockPermissionTester(true))
		env.SetUser(&TestUser{ID: 1, Username: "superuser", LoggedIn: true, IsAdministrator: true})

		rec := env.PostForm(indexURL, url.Values{
			"list_action": {"deactivate"},
		})
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("POST custom bulk action with empty selection = %d, want 303", rec.Code)
		}
		if deactivateAct.calls != 1 {
			t.Fatalf("deactivateAct.calls = %d, want 1", deactivateAct.calls)
		}
		if len(deactivateAct.executedIDs) != 2 || deactivateAct.executedIDs[0] != item1.ID || deactivateAct.executedIDs[1] != item2.ID {
			t.Errorf("executedIDs = %v, want [%d %d]", deactivateAct.executedIDs, item1.ID, item2.ID)
		}
		assertItemActive(t, item1.ID, false)
		assertItemActive(t, item2.ID, false)
	})
}

// TestPermBulk_EdgeCasesTamperedPKsAndExistenceOracle tests cross-model PK tampering, invalid/SQLi PKs,
// mixed valid+nonexistent PKs with object denial, and unauthorized existence oracle probes.
func TestPermBulk_EdgeCasesTamperedPKsAndExistenceOracle(t *testing.T) {
	deactivateAct := &permBulkRecordingAction{
		id:       "deactivate",
		label:    "Deactivate",
		order:    1,
		perms:    []string{"catalog:deactivate"},
		mutateDB: true,
	}

	perms := newMockPermissionTester(true)
	env := permBulkNewStandardEnv(
		t,
		perms,
		[]BulkAction[*TestItem]{
			BulkActionDelete[*TestItem](),
			deactivateAct.toBulkAction(),
		},
		AdminBulkDeleteView[*TestItem]{},
	)
	env.SetUser(&TestUser{ID: 1, Username: "superuser", LoggedIn: true, IsAdministrator: true})

	item1 := &TestItem{Name: "Item1", Category: "ok", Active: true}
	itemLocked := &TestItem{Name: "LockedItem", Category: "locked", Active: true}
	note1 := &TestNote{Title: "Note1", Body: "body1"}
	note2 := &TestNote{Title: "Note2", Body: "body2"}
	note3 := &TestNote{Title: "Note3", Body: "body3"}
	seedObjects(t, item1, itemLocked, note1, note2, note3)

	indexURL := permBulkBaseURL + "/apps/catalog/item/"
	bulkBaseURL := permBulkBaseURL + "/apps/catalog/item/delete/"

	// 1. Cross-model PK tampering: passing TestNote-only ID (note3.ID) to TestItem bulk delete & custom action
	t.Run("cross_model_pk_tampering", func(t *testing.T) {
		deactivateAct.reset()

		// note3.ID does not exist in TestItem table -> 404, note3 untouched
		otherModelURL := fmt.Sprintf("%s?pk_list=%d", bulkBaseURL, note3.ID)
		if rec := env.Get(otherModelURL); rec.Code != http.StatusNotFound {
			t.Errorf("GET TestItem bulk delete with TestNote-only ID %d = %d, want 404", note3.ID, rec.Code)
		}
		if rec := env.PostForm(otherModelURL, url.Values{}); rec.Code != http.StatusNotFound {
			t.Errorf("POST TestItem bulk delete with TestNote-only ID %d = %d, want 404", note3.ID, rec.Code)
		}
		if !permBulkNoteExistsInDB(t, note3.ID) {
			t.Fatal("CRITICAL: TestNote was deleted via TestItem bulk delete endpoint!")
		}

		// Custom action on TestItem with TestNote-only ID -> 0 TestItems modified, TestNote untouched
		env.PostForm(indexURL, url.Values{
			"list_action":      {"deactivate"},
			"list__row_select": {fmt.Sprint(note3.ID)},
		})
		if len(deactivateAct.executedIDs) != 0 {
			t.Errorf("expected 0 executed TestItem IDs for TestNote-only ID, got %v", deactivateAct.executedIDs)
		}
		if !permBulkNoteExistsInDB(t, note3.ID) {
			t.Fatal("TestNote must remain untouched")
		}

		// Overlapping numeric ID (item1.ID == note1.ID): deleting TestItem must NEVER delete TestNote
		overlapURL := fmt.Sprintf("%s?pk_list=%d", bulkBaseURL, item1.ID)
		recOverlap := env.PostForm(overlapURL, url.Values{})
		if recOverlap.Code != http.StatusSeeOther {
			t.Fatalf("POST TestItem bulk delete overlapping ID = %d, want 303", recOverlap.Code)
		}
		if itemExistsInDB(t, item1.ID) {
			t.Error("expected TestItem item1 to be deleted")
		}
		if !permBulkNoteExistsInDB(t, note1.ID) || !permBulkNoteExistsInDB(t, note2.ID) || !permBulkNoteExistsInDB(t, note3.ID) {
			t.Fatal("CRITICAL: TestNote was deleted when bulk deleting TestItem with overlapping PK!")
		}
	})

	// 2. Malformed / SQL-injection PK tampering -> must fail cleanly and never delete or mutate rows
	t.Run("invalid_and_sqli_pks", func(t *testing.T) {
		deactivateAct.reset()
		for _, badPK := range []string{"not-an-int", "1 OR 1=1", "1; DROP TABLE test_item; --", "-99999"} {
			u := bulkBaseURL + "?pk_list=" + url.QueryEscape(badPK)
			recGet := env.Get(u)
			if recGet.Code != http.StatusBadRequest && recGet.Code != http.StatusNotFound {
				t.Errorf("GET bulk delete bad pk %q = %d, want 400/404", badPK, recGet.Code)
			}
			recPost := env.PostForm(u, url.Values{})
			if recPost.Code != http.StatusBadRequest && recPost.Code != http.StatusNotFound {
				t.Errorf("POST bulk delete bad pk %q = %d, want 400/404", badPK, recPost.Code)
			}
		}
		if !itemExistsInDB(t, itemLocked.ID) {
			t.Fatal("itemLocked must remain intact after malformed PK probes")
		}

		// Malformed PK in list view bulk action
		recBadBulk := env.PostForm(indexURL, url.Values{
			"list_action":      {"deactivate"},
			"list__row_select": {"1 OR 1=1"},
		})
		if recBadBulk.Code == http.StatusSeeOther {
			t.Errorf("malformed PK in list__row_select should not succeed with 303")
		}
		assertItemActive(t, itemLocked.ID, true)
	})

	// 3. Mixed locked item + nonexistent PK -> still denied by object permission, nothing deleted
	t.Run("mixed_forbidden_and_nonexistent_pk", func(t *testing.T) {
		pObj := newMockPermissionTester(false)
		pObj.AllowAdmin = false
		pObj.CheckFunc = func(r *http.Request, obj any, p ...string) bool {
			for _, perm := range p {
				if perm == permBulkAdminName+":access_admin" {
					continue
				}
				if perm == permBulkAdminName+":delete" || perm == permBulkAdminName+":bulk_actions" {
					if it, ok := obj.(*TestItem); ok {
						return it.Category != "locked"
					}
				}
				return false
			}
			return true
		}
		env.SetPermissions(pObj)
		env.SetUser(&TestUser{ID: 10, Username: "staff", LoggedIn: true, IsAdministrator: false})

		u := fmt.Sprintf("%s?pk_list=%d&pk_list=999999", bulkBaseURL, itemLocked.ID)
		permBulkAssertReloginRedirect(t, env.Get(u), "mixed locked+nonexistent GET")
		permBulkAssertReloginRedirect(t, env.PostForm(u, url.Values{}), "mixed locked+nonexistent POST")
		if !itemExistsInDB(t, itemLocked.ID) {
			t.Fatal("locked item must not be deleted")
		}
	})

	// 4. Unauthorized existence oracle: user WITHOUT delete permission probing nonexistent/empty PKs
	// Permission check MUST run before DB lookup / 404 so unauthorized users cannot enumerate existing IDs!
	t.Run("unauthorized_bulk_delete_must_not_leak_404_existence_oracle", func(t *testing.T) {
		pNoDel := newMockPermissionTester(false)
		pNoDel.AllowAdmin = false
		pNoDel.Grant(permBulkAdminName+":access_admin", permBulkAdminName+":view_list")
		env.SetPermissions(pNoDel)
		env.SetUser(&TestUser{ID: 10, Username: "viewer", LoggedIn: true, IsAdministrator: false})

		// Existing PK returns 303 relogin
		recExisting := env.Get(fmt.Sprintf("%s?pk_list=%d", bulkBaseURL, itemLocked.ID))
		permBulkAssertReloginRedirect(t, recExisting, "unauthorized existing PK GET")

		// Nonexistent PK MUST also be denied with permission error (303 relogin / 403), NOT 404 Not Found!
		recNonExistent := env.Get(bulkBaseURL + "?pk_list=999999")
		if recNonExistent.Code == http.StatusNotFound {
			t.Errorf("EXISTENCE ORACLE BUG: unauthorized user without delete perm got 404 Not Found for nonexistent pk_list=999999 vs 303 relogin for existing pk_list=%d (permission checked only after DB lookup in boundDeleteView.Setup)", itemLocked.ID)
		}
		recNonExistentPost := env.PostForm(bulkBaseURL+"?pk_list=999999", url.Values{})
		if recNonExistentPost.Code == http.StatusNotFound {
			t.Errorf("EXISTENCE ORACLE BUG: unauthorized POST without delete perm got 404 Not Found for nonexistent pk_list=999999")
		}

		// Empty PK list without delete perm should also deny permission before 400 validation
		recEmpty := env.Get(bulkBaseURL)
		if recEmpty.Code == http.StatusBadRequest {
			t.Errorf("PERMISSION ORDER BUG: unauthorized user without delete perm got 400 Bad Request for empty pk_list instead of permission denial")
		}
	})
}

// TestPermBulk_EdgeCasesHTTPMethodMisuse verifies GET cannot trigger state-changing bulk actions
// or bulk deletes, and disallowed HTTP methods (PUT/DELETE/PATCH) are rejected without side effects.
func TestPermBulk_EdgeCasesHTTPMethodMisuse(t *testing.T) {
	deactivateAct := &permBulkRecordingAction{
		id:       "deactivate",
		label:    "Deactivate",
		order:    1,
		perms:    []string{"catalog:deactivate"},
		mutateDB: true,
	}

	env := permBulkNewStandardEnv(
		t,
		newMockPermissionTester(true),
		[]BulkAction[*TestItem]{
			BulkActionDelete[*TestItem](),
			deactivateAct.toBulkAction(),
		},
		AdminBulkDeleteView[*TestItem]{},
	)
	env.SetUser(&TestUser{ID: 1, Username: "superuser", LoggedIn: true, IsAdministrator: true})

	var hookCalls int
	HOOK_MODEL_DELETE.RegisterHook(0, func(_ *Admin, _ *http.Request, _ Model, _ []attrs.Definer) {
		hookCalls++
	})

	item := &TestItem{Name: "MethodGuardItem", Category: "ok", Active: true}
	seedObjects(t, item)

	indexURL := permBulkBaseURL + "/apps/catalog/item/"
	bulkDeleteURL := fmt.Sprintf("%s/apps/catalog/item/delete/?pk_list=%d", permBulkBaseURL, item.ID)

	// 1. GET with bulk action query params must NEVER execute custom bulk action
	t.Run("get_with_custom_bulk_action_params_must_not_execute", func(t *testing.T) {
		deactivateAct.reset()
		u := fmt.Sprintf("%s?list_action=deactivate&list__row_select=%d", indexURL, item.ID)
		rec := env.Get(u)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", u, rec.Code)
		}
		if deactivateAct.calls != 0 {
			t.Fatalf("CRITICAL: GET request executed bulk action callback (%d calls)!", deactivateAct.calls)
		}
		assertItemActive(t, item.ID, true)
	})

	// 2. GET with list_action=delete query params must NOT redirect to bulk delete or delete
	t.Run("get_with_delete_bulk_action_params_must_not_execute", func(t *testing.T) {
		u := fmt.Sprintf("%s?list_action=delete&list__row_select=%d", indexURL, item.ID)
		rec := env.Get(u)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", u, rec.Code)
		}
		if !itemExistsInDB(t, item.ID) {
			t.Fatal("GET list view must never delete item")
		}
	})

	// 3. GET on bulk delete confirmation endpoint must NEVER delete
	t.Run("get_bulk_delete_confirmation_must_not_delete", func(t *testing.T) {
		hookCalls = 0
		rec := env.Get(bulkDeleteURL)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET bulk delete = %d, want 200", rec.Code)
		}
		if !itemExistsInDB(t, item.ID) {
			t.Fatal("CRITICAL: GET on bulk delete endpoint deleted the record!")
		}
		if hookCalls != 0 {
			t.Errorf("HOOK_MODEL_DELETE called %d times on GET, want 0", hookCalls)
		}
	})

	// 4. Disallowed HTTP methods (DELETE, PUT, PATCH) on bulk delete endpoint must be rejected and never delete
	t.Run("disallowed_methods_on_bulk_delete_endpoint", func(t *testing.T) {
		hookCalls = 0
		for _, method := range []string{http.MethodDelete, http.MethodPut, http.MethodPatch} {
			rec := permBulkRequest(env, method, bulkDeleteURL, url.Values{})
			if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
				t.Errorf("%s %s = %d, want 405 or 404", method, bulkDeleteURL, rec.Code)
			}
			if !itemExistsInDB(t, item.ID) {
				t.Fatalf("CRITICAL: %s on bulk delete endpoint deleted the record!", method)
			}
		}
		if hookCalls != 0 {
			t.Errorf("HOOK_MODEL_DELETE called %d times on disallowed methods, want 0", hookCalls)
		}
	})

	// 5. Disallowed HTTP methods (DELETE, PUT, PATCH) on list view bulk action endpoint
	// Must NEVER execute bulk actions AND should reject disallowed methods with 405 Method Not Allowed!
	t.Run("disallowed_methods_on_list_view_endpoint", func(t *testing.T) {
		for _, method := range []string{http.MethodDelete, http.MethodPut, http.MethodPatch} {
			deactivateAct.reset()
			rec := permBulkRequest(env, method, indexURL, url.Values{
				"list_action":      {"deactivate"},
				"list__row_select": {fmt.Sprint(item.ID)},
			})
			if deactivateAct.calls != 0 {
				t.Fatalf("CRITICAL: %s on list view executed bulk action!", method)
			}
			assertItemActive(t, item.ID, true)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("METHOD ENFORCEMENT BUG: %s %s returned %d instead of 405 Method Not Allowed (AdminListView does not enforce AllowedMethods before Bind)", method, indexURL, rec.Code)
			}
		}
	})
}

// Compile-time check that permBulkRecordingAction's BaseBulkAction satisfies BulkAction[*TestItem]
var _ func() templ.Component = (&BaseBulkAction[*TestItem]{}).Button
