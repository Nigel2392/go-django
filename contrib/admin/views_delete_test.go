//go:build test
// +build test

package admin

import (
	"context"
	"database/sql"
	stderrors "errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/views"
)

type testDeleteOnlyModel[T attrs.Definer] struct {
	*OptionsModel[T]
	DeleteFn     func(*Admin, Model) DeleteView
	BulkDeleteFn func(*Admin, Model) BulkDeleteView
}

func (m *testDeleteOnlyModel[T]) DeleteView(a *Admin, mdl Model) DeleteView {
	return m.DeleteFn(a, mdl)
}

func (m *testDeleteOnlyModel[T]) BulkDeleteView(a *Admin, mdl Model) BulkDeleteView {
	return m.BulkDeleteFn(a, mdl)
}

func newTestDeleteCRUDModelConfig[T attrs.Definer](
	opts ModelOptions[T],
	deleteView AdminDeleteView[T],
	bulkDeleteView AdminBulkDeleteView[T],
) ModelConfig {
	opts.BindModel = func(_ *Admin, _ App, base *OptionsModel[T]) (Model, error) {
		return &testCRUDModel[T]{
			testListModel: &testListModel[T]{
				OptionsModel: base,
				View:         AdminListView[T]{},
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

func newTestDeleteOnlyModelConfig[T attrs.Definer](
	opts ModelOptions[T],
	deleteView AdminDeleteView[T],
	bulkDeleteView AdminBulkDeleteView[T],
) ModelConfig {
	opts.BindModel = func(_ *Admin, _ App, base *OptionsModel[T]) (Model, error) {
		return &testDeleteOnlyModel[T]{
			OptionsModel: base,
			DeleteFn: func(a *Admin, mdl Model) DeleteView {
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

func itemExistsInDB(t *testing.T, id int) bool {
	t.Helper()
	cnt, err := queries.GetQuerySet(&TestItem{}).Filter("ID", id).Count()
	if err != nil {
		t.Fatalf("Count TestItem %d failed: %v", id, err)
	}
	return cnt > 0
}

func TestAdminDeleteViewGETPOSTHookAndRedirects(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	var hookAdmin *Admin
	var hookModel Model
	var hookInstances []attrs.Definer
	var hookCalls int

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			newTestDeleteCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminDeleteView[*TestItem]{},
				AdminBulkDeleteView[*TestItem]{},
			),
		),
	)

	HOOK_MODEL_DELETE.RegisterHook(0, func(a *Admin, r *http.Request, m Model, instances []attrs.Definer) {
		hookCalls++
		hookAdmin = a
		hookModel = m
		hookInstances = instances
	})

	item1 := &TestItem{Name: "Alpha Widget", Category: "tools", Order: 1, Active: true}
	item2 := &TestItem{Name: "Bravo Widget", Category: "tools", Order: 2, Active: true}
	item3 := &TestItem{Name: "Charlie Widget", Category: "tools", Order: 3, Active: true}
	seedObjects(t, item1, item2, item3)

	deleteURL := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", baseURL, item1.ID)
	editURL := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", baseURL, item1.ID)
	indexURL := baseURL + "/apps/catalog/item/"

	// 1. GET confirmation page without next param
	rec := env.Get(deleteURL)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200: %s", deleteURL, rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	assertNoAdminURLLeaks(t, body)

	doc := env.ParseHTML(rec)
	if title := strings.TrimSpace(doc.Find("title").Text()); !strings.Contains(title, "Delete Item") {
		t.Errorf("expected page title to contain 'Delete Item', got %q", title)
	}
	if h1 := strings.TrimSpace(doc.Find("#content__header").Text()); !strings.Contains(h1, "Delete Item") {
		t.Errorf("expected header to contain 'Delete Item', got %q", h1)
	}
	alertText := doc.Find(".alert.danger").Text()
	wantConfirm := fmt.Sprintf("Are you sure you want to delete object %q with id %d?", item1.Name, item1.ID)
	if !strings.Contains(alertText, wantConfirm) {
		t.Errorf("expected alert text to contain %q, got %q", wantConfirm, alertText)
	}
	previewItems := collectTexts(doc.Find("ul.instances-preview li"))
	if len(previewItems) != 1 || previewItems[0] != item1.Name {
		t.Errorf("expected instances-preview [%q], got %v", item1.Name, previewItems)
	}
	cancelHref, exists := doc.Find(`.form-buttons a.button.secondary`).Attr("href")
	if !exists || cancelHref != editURL {
		t.Errorf("expected Cancel href %q, got %q (exists=%v)", editURL, cancelHref, exists)
	}
	if doc.Find(`input[name="_next"]`).Length() != 0 {
		t.Error("expected no hidden next input when next param is absent")
	}

	// 2. GET confirmation page with ?_next=... sets BackURL hidden input and Cancel href
	customNext := baseURL + "/custom/back/"
	recNext := env.Get(deleteURL + "?_next=" + url.QueryEscape(customNext))
	if recNext.Code != http.StatusOK {
		t.Fatalf("GET with next = %d, want 200: %s", recNext.Code, recNext.Body.String())
	}
	assertNoAdminURLLeaks(t, recNext.Body.String())
	docNext := env.ParseHTML(recNext)
	if got, _ := docNext.Find(`input[type="hidden"][name="_next"]`).Attr("value"); got != customNext {
		t.Errorf("expected hidden next value %q, got %q", customNext, got)
	}
	if got, _ := docNext.Find(`.form-buttons a.button.secondary`).Attr("href"); got != customNext {
		t.Errorf("expected Cancel href %q, got %q", customNext, got)
	}

	// 3. POST deletes item1, fires HOOK_MODEL_DELETE, redirects to indexURL, flashes warning message
	cli := env.Client(false)
	resp, err := cli.PostForm("http://example.com"+deleteURL, url.Values{})
	if err != nil {
		t.Fatalf("POST %s failed: %v", deleteURL, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST %s status = %d, want 303", deleteURL, resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != indexURL {
		t.Errorf("POST redirect Location = %q, want %q", loc, indexURL)
	}
	if itemExistsInDB(t, item1.ID) {
		t.Errorf("expected item1 (ID=%d) to be deleted from SQLite", item1.ID)
	}
	if !itemExistsInDB(t, item2.ID) || !itemExistsInDB(t, item3.ID) {
		t.Error("expected unselected items to remain in SQLite")
	}
	if hookCalls != 1 {
		t.Fatalf("expected HOOK_MODEL_DELETE called 1 time, got %d", hookCalls)
	}
	if hookAdmin != env.Admin || hookModel == nil || hookModel.GetName() != "item" {
		t.Errorf("unexpected hook args: admin=%v model=%v", hookAdmin, hookModel)
	}
	if len(hookInstances) != 1 {
		t.Fatalf("unexpected hook instances length: %#v", hookInstances)
	}
	hookItem, ok := hookInstances[0].(*TestItem)
	if !ok || hookItem.ID != item1.ID {
		t.Errorf("unexpected hook instance: %#v, want TestItem ID=%d", hookInstances[0], item1.ID)
	}

	// Verify flash warning message persisted across redirect
	respAfter, err := cli.Get("http://example.com" + indexURL)
	if err != nil {
		t.Fatalf("GET %s after delete failed: %v", indexURL, err)
	}
	afterBytes, _ := io.ReadAll(respAfter.Body)
	_ = respAfter.Body.Close()
	if !strings.Contains(string(afterBytes), fmt.Sprintf("Successfully deleted Item (%d)", item1.ID)) {
		t.Errorf("expected warning flash message after delete; body:\n%s", string(afterBytes))
	}

	// 4. POST with next form value redirects to next URL
	deleteURL2 := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", baseURL, item2.ID)
	recPostNext := env.PostForm(deleteURL2, url.Values{"_next": {customNext}})
	if recPostNext.Code != http.StatusSeeOther {
		t.Fatalf("POST with next = %d, want 303: %s", recPostNext.Code, recPostNext.Body.String())
	}
	if loc := recPostNext.Header().Get("Location"); loc != customNext {
		t.Errorf("POST with next Location = %q, want %q", loc, customNext)
	}
	if itemExistsInDB(t, item2.ID) {
		t.Errorf("expected item2 (ID=%d) to be deleted", item2.ID)
	}
	if !itemExistsInDB(t, item3.ID) {
		t.Errorf("expected item3 (ID=%d) to remain", item3.ID)
	}
}

func TestAdminDeleteViewNonListableRedirectsHome(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			newTestDeleteOnlyModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminDeleteView[*TestItem]{},
				AdminBulkDeleteView[*TestItem]{},
			),
		),
	)

	item := &TestItem{Name: "Delete Only Item", Category: "misc", Order: 1}
	seedObjects(t, item)

	deleteURL := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", baseURL, item.ID)

	recGet := env.Get(deleteURL)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET delete-only model = %d, want 200: %s", recGet.Code, recGet.Body.String())
	}
	assertNoAdminURLLeaks(t, recGet.Body.String())

	recPost := env.PostForm(deleteURL, url.Values{})
	if recPost.Code != http.StatusSeeOther {
		t.Fatalf("POST delete-only model = %d, want 303: %s", recPost.Code, recPost.Body.String())
	}
	if loc := recPost.Header().Get("Location"); loc != baseURL+"/" {
		t.Errorf("expected redirect to admin home %q, got %q", baseURL+"/", loc)
	}
	if itemExistsInDB(t, item.ID) {
		t.Error("expected item to be deleted from SQLite")
	}
}

func TestAdminDeleteViewCustomGetInstanceAndDeleteInstances(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	var customGetCalledID string
	var customDeleteCalls int
	var customDeleted []*TestItem
	var customDeleteErr error
	var customGetReturnNil bool
	var customGetErr error

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			newTestDeleteCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminDeleteView[*TestItem]{
					GetInstance: func(r *http.Request, adminSite *Admin, model DeleteableModel[*TestItem], id string) (*TestItem, error) {
						customGetCalledID = id
						if customGetErr != nil {
							return nil, customGetErr
						}
						if customGetReturnNil {
							return nil, nil
						}
						return &TestItem{ID: 777, Name: "Synthetic " + id}, nil
					},
					DeleteInstances: func(ctx context.Context, instances []*TestItem) error {
						customDeleteCalls++
						customDeleted = instances
						return customDeleteErr
					},
				},
				AdminBulkDeleteView[*TestItem]{},
			),
		),
	)

	item := &TestItem{Name: "Persisted Item", Category: "a", Order: 1}
	seedObjects(t, item)

	deleteURL := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", baseURL, item.ID)
	indexURL := baseURL + "/apps/catalog/item/"

	// 1. Custom GetInstance used on GET
	rec := env.Get(deleteURL)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET with custom GetInstance = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if customGetCalledID != fmt.Sprint(item.ID) {
		t.Errorf("expected GetInstance called with %q, got %q", fmt.Sprint(item.ID), customGetCalledID)
	}
	if !strings.Contains(rec.Body.String(), fmt.Sprintf("Synthetic %d", item.ID)) {
		t.Errorf("expected rendered confirmation to use custom GetInstance result")
	}

	// 2. Custom DeleteInstances called on POST (persisted row untouched)
	recPost := env.PostForm(deleteURL, url.Values{})
	if recPost.Code != http.StatusSeeOther {
		t.Fatalf("POST with custom DeleteInstances = %d, want 303", recPost.Code)
	}
	if customDeleteCalls != 1 || len(customDeleted) != 1 || customDeleted[0].ID != 777 {
		t.Errorf("unexpected custom DeleteInstances invocation: calls=%d deleted=%#v", customDeleteCalls, customDeleted)
	}
	if !itemExistsInDB(t, item.ID) {
		t.Error("expected persisted row to remain untouched when custom DeleteInstances overrides DB delete")
	}

	// 3. Custom DeleteInstances returning an error flashes error message and redirects
	customDeleteErr = stderrors.New("protected record")
	cli := env.Client(false)
	respErr, err := cli.PostForm("http://example.com"+deleteURL, url.Values{})
	if err != nil {
		t.Fatalf("POST failed: %v", err)
	}
	_ = respErr.Body.Close()
	if respErr.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303 on DeleteInstances error, got %d", respErr.StatusCode)
	}
	respMsg, err := cli.Get("http://example.com" + indexURL)
	if err != nil {
		t.Fatalf("GET %s failed: %v", indexURL, err)
	}
	msgBytes, _ := io.ReadAll(respMsg.Body)
	_ = respMsg.Body.Close()
	if !strings.Contains(string(msgBytes), "Failed to delete Item (777): protected record") {
		t.Errorf("expected error flash message, got:\n%s", string(msgBytes))
	}

	// 4. Custom GetInstance returning (nil, nil) -> 404 Not Found
	customDeleteErr = nil
	customGetReturnNil = true
	recNil := env.Get(deleteURL)
	if recNil.Code != http.StatusNotFound {
		t.Errorf("expected 404 when GetInstance returns nil, got %d: %s", recNil.Code, recNil.Body.String())
	}

	// 5. Custom GetInstance returning except.ServerError preserves HTTP status code
	customGetReturnNil = false
	customGetErr = except.RaiseForbidden("cannot delete locked record")
	recForbidden := env.Get(deleteURL)
	if recForbidden.Code != http.StatusForbidden {
		t.Errorf("expected 403 when GetInstance returns RaiseForbidden, got %d: %s", recForbidden.Code, recForbidden.Body.String())
	}

	// 6. Custom GetInstance returning sql.ErrNoRows -> 404 Not Found
	customGetErr = sql.ErrNoRows
	recSQLNoRows := env.Get(deleteURL)
	if recSQLNoRows.Code != http.StatusNotFound {
		t.Errorf("expected 404 when GetInstance returns sql.ErrNoRows, got %d: %s", recSQLNoRows.Code, recSQLNoRows.Body.String())
	}
}

func TestAdminDeleteViewErrorsAndMissingID(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			newTestDeleteCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminDeleteView[*TestItem]{},
				AdminBulkDeleteView[*TestItem]{},
			),
		),
	)

	// 1. Nonexistent ID -> 404 Not Found
	recNotFound := env.Get(baseURL + "/apps/catalog/item/delete/99999/")
	if recNotFound.Code != http.StatusNotFound {
		t.Errorf("expected 404 for nonexistent model_id, got %d: %s", recNotFound.Code, recNotFound.Body.String())
	}

	// 2. Non-numeric ID for int PK -> 400 Bad Request
	recInvalid := env.Get(baseURL + "/apps/catalog/item/delete/not-an-id/")
	if recInvalid.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for invalid model_id, got %d: %s", recInvalid.Code, recInvalid.Body.String())
	}

	// 3. Missing model_id route var -> 400 Bad Request via Bind and via mounted route without <<model_id>>
	itemDef := env.Admin.FindDefinition(&TestItem{}).(DeleteableModel[*TestItem])
	deleteView := AdminDeleteView[*TestItem]{
		BaseAdminView: BaseAdminView[DeleteableModel[*TestItem]]{
			Admin: env.Admin,
			Model: itemDef,
		},
	}
	reqNoVar := newRequest(http.MethodGet, baseURL+"/no-id/")
	_, err := deleteView.Bind(nil, reqNoVar)
	serverErr := except.GetServerError(err)
	if serverErr == nil || serverErr.StatusCode() != http.StatusBadRequest {
		t.Fatalf("expected 400 ServerError for empty model_id, got %v", err)
	}

	env.App.Mux.Get("/test-missing-id/", views.Serve(deleteView))
	recMissing := env.Get("/test-missing-id/")
	if recMissing.Code != http.StatusBadRequest {
		t.Errorf("expected 400 HTTP response when model_id var is missing, got %d: %s", recMissing.Code, recMissing.Body.String())
	}
}

func TestAdminDeleteViewPermissions(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.Grant(adminName + ":access_admin")

	user := &TestUser{ID: 10, Username: "editor", LoggedIn: true, IsAdministrator: false}

	env := newTestEnv(t, adminName, baseURL,
		withUser(user),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			newTestDeleteCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminDeleteView[*TestItem]{},
				AdminBulkDeleteView[*TestItem]{},
			),
		),
	)

	var hookCalls int
	HOOK_MODEL_DELETE.RegisterHook(0, func(*Admin, *http.Request, Model, []attrs.Definer) {
		hookCalls++
	})

	item1 := &TestItem{Name: "Allowed Item", Category: "ok", Order: 1}
	item2 := &TestItem{Name: "Protected Item", Category: "locked", Order: 2}
	seedObjects(t, item1, item2)

	deleteURL1 := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", baseURL, item1.ID)
	deleteURL2 := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", baseURL, item2.ID)
	wantRelogin1 := baseURL + "/relogin/?_next=" + url.QueryEscape(deleteURL1)
	wantRelogin2 := baseURL + "/relogin/?_next=" + url.QueryEscape(deleteURL2)

	// 1. Without staff:delete -> GET and POST redirect to relogin, item untouched, hook not called
	recGetDenied := env.Get(deleteURL1)
	if recGetDenied.Code != http.StatusSeeOther || recGetDenied.Header().Get("Location") != wantRelogin1 {
		t.Fatalf("GET without delete perm = (%d, %q), want (303, %q)", recGetDenied.Code, recGetDenied.Header().Get("Location"), wantRelogin1)
	}
	recPostDenied := env.PostForm(deleteURL1, url.Values{})
	if recPostDenied.Code != http.StatusSeeOther || recPostDenied.Header().Get("Location") != wantRelogin1 {
		t.Fatalf("POST without delete perm = (%d, %q), want (303, %q)", recPostDenied.Code, recPostDenied.Header().Get("Location"), wantRelogin1)
	}
	if !itemExistsInDB(t, item1.ID) {
		t.Error("expected item1 NOT to be deleted when permission denied")
	}
	if hookCalls != 0 {
		t.Errorf("expected HOOK_MODEL_DELETE not to fire when permission denied, got %d calls", hookCalls)
	}

	// 2. Per-object permission check: allow item1, deny item2
	perms.CheckFunc = func(r *http.Request, obj any, p ...string) bool {
		for _, perm := range p {
			if perm == adminName+":access_admin" {
				return true
			}
			if perm == adminName+":delete" {
				if it, ok := obj.(*TestItem); ok {
					return it.Category != "locked"
				}
			}
		}
		return false
	}

	recGet2Denied := env.Get(deleteURL2)
	if recGet2Denied.Code != http.StatusSeeOther || recGet2Denied.Header().Get("Location") != wantRelogin2 {
		t.Fatalf("GET locked item = (%d, %q), want (303, %q)", recGet2Denied.Code, recGet2Denied.Header().Get("Location"), wantRelogin2)
	}

	recGet1Allowed := env.Get(deleteURL1)
	if recGet1Allowed.Code != http.StatusOK {
		t.Fatalf("GET allowed item = %d, want 200: %s", recGet1Allowed.Code, recGet1Allowed.Body.String())
	}
	recPost1Allowed := env.PostForm(deleteURL1, url.Values{})
	if recPost1Allowed.Code != http.StatusSeeOther {
		t.Fatalf("POST allowed item = %d, want 303", recPost1Allowed.Code)
	}
	if itemExistsInDB(t, item1.ID) {
		t.Error("expected allowed item1 to be deleted")
	}
	if !itemExistsInDB(t, item2.ID) {
		t.Error("expected locked item2 to remain")
	}
}

func TestAdminDeleteViewCustomPermissionsOverride(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.Grant(adminName+":access_admin", adminName+":delete")

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 10, Username: "editor", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			newTestDeleteCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminDeleteView[*TestItem]{
					BaseAdminView: BaseAdminView[DeleteableModel[*TestItem]]{
						Permissions: []string{adminName + ":purge_item"},
					},
				},
				AdminBulkDeleteView[*TestItem]{},
			),
		),
	)

	item := &TestItem{Name: "Special Item"}
	seedObjects(t, item)
	deleteURL := fmt.Sprintf("%s/apps/catalog/item/delete/%d/", baseURL, item.ID)

	// Even with staff:delete, missing custom staff:purge_item redirects to relogin
	recDenied := env.Get(deleteURL)
	if recDenied.Code != http.StatusSeeOther || !strings.HasPrefix(recDenied.Header().Get("Location"), baseURL+"/relogin/") {
		t.Fatalf("expected relogin redirect without custom perm, got (%d, %q)", recDenied.Code, recDenied.Header().Get("Location"))
	}

	// Granting custom perm allows access
	perms.Grant(adminName + ":purge_item")
	recAllowed := env.Get(deleteURL)
	if recAllowed.Code != http.StatusOK {
		t.Fatalf("expected 200 with custom perm, got %d: %s", recAllowed.Code, recAllowed.Body.String())
	}
}

func TestAdminBulkDeleteViewGETPOSTHookAndRedirects(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	var hookCalls int
	var hookInstances []attrs.Definer

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			newTestDeleteCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminDeleteView[*TestItem]{},
				AdminBulkDeleteView[*TestItem]{},
			),
		),
	)

	HOOK_MODEL_DELETE.RegisterHook(0, func(a *Admin, r *http.Request, m Model, instances []attrs.Definer) {
		hookCalls++
		hookInstances = instances
	})

	item1 := &TestItem{Name: "One", Category: "a", Order: 1, Active: true}
	item2 := &TestItem{Name: "Two", Category: "b", Order: 2, Active: true}
	item3 := &TestItem{Name: "Three", Category: "c", Order: 3, Active: true}
	item4 := &TestItem{Name: "Four", Category: "d", Order: 4, Active: true}
	seedObjects(t, item1, item2, item3, item4)

	bulkBaseURL := baseURL + "/apps/catalog/item/delete/"
	indexURL := baseURL + "/apps/catalog/item/"
	editURL1 := fmt.Sprintf("%s/apps/catalog/item/edit/%d/", baseURL, item1.ID)

	// 1. GET with multiple pk_list params
	multiURL := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", bulkBaseURL, item1.ID, item3.ID)
	recMulti := env.Get(multiURL)
	if recMulti.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200: %s", multiURL, recMulti.Code, recMulti.Body.String())
	}
	assertNoAdminURLLeaks(t, recMulti.Body.String())
	docMulti := env.ParseHTML(recMulti)
	if h1 := strings.TrimSpace(docMulti.Find("#content__header").Text()); !strings.Contains(h1, "Delete 2 Items") {
		t.Errorf("expected plural header 'Delete 2 Items', got %q", h1)
	}
	if alert := docMulti.Find(".alert.danger").Text(); !strings.Contains(alert, "Are you sure you want to delete objects with ids") {
		t.Errorf("expected plural confirmation text, got %q", alert)
	}
	previewMulti := collectTexts(docMulti.Find("ul.instances-preview li"))
	if len(previewMulti) != 2 {
		t.Fatalf("expected 2 preview items, got %v", previewMulti)
	}
	cancelMulti, _ := docMulti.Find(`.form-buttons a.button.secondary`).Attr("href")
	if cancelMulti != indexURL {
		t.Errorf("expected Cancel href %q for multi bulk delete, got %q", indexURL, cancelMulti)
	}

	// 2. GET with single pk_list param uses singular message and edit Cancel link
	singleURL := fmt.Sprintf("%s?pk_list=%d", bulkBaseURL, item1.ID)
	recSingle := env.Get(singleURL)
	if recSingle.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200: %s", singleURL, recSingle.Code, recSingle.Body.String())
	}
	assertNoAdminURLLeaks(t, recSingle.Body.String())
	docSingle := env.ParseHTML(recSingle)
	if h1 := strings.TrimSpace(docSingle.Find("#content__header").Text()); !strings.Contains(h1, "Delete Item") {
		t.Errorf("expected singular header 'Delete Item', got %q", h1)
	}
	wantSingleConfirm := fmt.Sprintf("Are you sure you want to delete object %q with id %d?", item1.Name, item1.ID)
	if alert := docSingle.Find(".alert.danger").Text(); !strings.Contains(alert, wantSingleConfirm) {
		t.Errorf("expected singular alert %q, got %q", wantSingleConfirm, alert)
	}
	cancelSingle, _ := docSingle.Find(`.form-buttons a.button.secondary`).Attr("href")
	if cancelSingle != editURL1 {
		t.Errorf("expected Cancel href %q for single bulk delete, got %q", editURL1, cancelSingle)
	}

	// 3. POST deletes selected instances (item1, item3) leaving item2, item4 intact, fires HOOK_MODEL_DELETE
	cli := env.Client(false)
	respPost, err := cli.PostForm("http://example.com"+multiURL, url.Values{})
	if err != nil {
		t.Fatalf("POST %s failed: %v", multiURL, err)
	}
	_ = respPost.Body.Close()
	if respPost.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST %s status = %d, want 303", multiURL, respPost.StatusCode)
	}
	if loc := respPost.Header.Get("Location"); loc != indexURL {
		t.Errorf("expected redirect Location %q, got %q", indexURL, loc)
	}
	if itemExistsInDB(t, item1.ID) || itemExistsInDB(t, item3.ID) {
		t.Error("expected item1 and item3 to be deleted from SQLite")
	}
	if !itemExistsInDB(t, item2.ID) || !itemExistsInDB(t, item4.ID) {
		t.Error("expected unselected item2 and item4 to remain in SQLite")
	}
	if hookCalls != 1 || len(hookInstances) != 2 {
		t.Errorf("expected HOOK_MODEL_DELETE called once with 2 instances, got calls=%d len=%d", hookCalls, len(hookInstances))
	}

	// Verify flash warning message
	respAfter, err := cli.Get("http://example.com" + indexURL)
	if err != nil {
		t.Fatalf("GET %s failed: %v", indexURL, err)
	}
	afterBytes, _ := io.ReadAll(respAfter.Body)
	_ = respAfter.Body.Close()
	if !strings.Contains(string(afterBytes), "Successfully deleted Item") {
		t.Errorf("expected warning flash message after bulk delete; body:\n%s", string(afterBytes))
	}

	// 4. POST with next redirect
	customNext := baseURL + "/after-bulk/"
	nextBulkURL := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", bulkBaseURL, item2.ID, item4.ID)
	recNext := env.PostForm(nextBulkURL, url.Values{"_next": {customNext}})
	if recNext.Code != http.StatusSeeOther || recNext.Header().Get("Location") != customNext {
		t.Fatalf("POST bulk with next = (%d, %q), want (303, %q)", recNext.Code, recNext.Header().Get("Location"), customNext)
	}
	if itemExistsInDB(t, item2.ID) || itemExistsInDB(t, item4.ID) {
		t.Error("expected item2 and item4 to be deleted")
	}
}

func TestAdminBulkDeleteViewEmptyAndNonexistentPKList(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			newTestDeleteCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminDeleteView[*TestItem]{},
				AdminBulkDeleteView[*TestItem]{},
			),
		),
	)

	bulkBaseURL := baseURL + "/apps/catalog/item/delete/"

	// 1. No pk_list -> 400 Bad Request
	recEmpty := env.Get(bulkBaseURL)
	if recEmpty.Code != http.StatusBadRequest {
		t.Errorf("GET without pk_list = %d, want 400: %s", recEmpty.Code, recEmpty.Body.String())
	}

	// 2. Empty pk_list value -> 400 Bad Request
	recBlank := env.Get(bulkBaseURL + "?pk_list=")
	if recBlank.Code != http.StatusBadRequest {
		t.Errorf("GET with empty pk_list = %d, want 400: %s", recBlank.Code, recBlank.Body.String())
	}

	// 3. Nonexistent pk_list -> 404 Not Found (no template panic on index .Data.pk_list 0)
	recNone := env.Get(bulkBaseURL + "?pk_list=9999&pk_list=8888")
	if recNone.Code != http.StatusNotFound {
		t.Errorf("GET with nonexistent pk_list = %d, want 404: %s", recNone.Code, recNone.Body.String())
	}

	recPostNone := env.PostForm(bulkBaseURL+"?pk_list=9999", url.Values{})
	if recPostNone.Code != http.StatusNotFound {
		t.Errorf("POST with nonexistent pk_list = %d, want 404: %s", recPostNone.Code, recPostNone.Body.String())
	}
}

func TestAdminBulkDeleteViewCustomQuerySetDeleteInstancesAndHomeFallback(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	var customDeletedIDs []int

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			// Non-ListableModel -> falls back to admin home on redirect
			newTestDeleteOnlyModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminDeleteView[*TestItem]{},
				AdminBulkDeleteView[*TestItem]{
					GetQuerySet: func(r *http.Request, adminSite *Admin, model Model) *queries.QuerySet[*TestItem] {
						return queries.GetQuerySetWithContext(r.Context(), &TestItem{}).Filter("Active", true)
					},
					DeleteInstances: func(ctx context.Context, instances []*TestItem) error {
						customDeletedIDs = nil
						for _, inst := range instances {
							customDeletedIDs = append(customDeletedIDs, inst.ID)
						}
						return nil
					},
				},
			),
		),
	)

	activeItem := &TestItem{Name: "Active One", Active: true}
	inactiveItem := &TestItem{Name: "Inactive One", Active: false}
	seedObjects(t, activeItem, inactiveItem)

	bulkBaseURL := baseURL + "/apps/catalog/item/delete/"

	// Inactive item filtered out by GetQuerySet -> 404
	recInactive := env.Get(fmt.Sprintf("%s?pk_list=%d", bulkBaseURL, inactiveItem.ID))
	if recInactive.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when GetQuerySet filters out pk, got %d", recInactive.Code)
	}

	// Requesting both active & inactive only loads active item and calls custom DeleteInstances
	recPost := env.PostForm(fmt.Sprintf("%s?pk_list=%d&pk_list=%d", bulkBaseURL, activeItem.ID, inactiveItem.ID), url.Values{})
	if recPost.Code != http.StatusSeeOther {
		t.Fatalf("expected 303, got %d: %s", recPost.Code, recPost.Body.String())
	}
	if loc := recPost.Header().Get("Location"); loc != baseURL+"/" {
		t.Errorf("expected fallback redirect to home %q, got %q", baseURL+"/", loc)
	}
	if len(customDeletedIDs) != 1 || customDeletedIDs[0] != activeItem.ID {
		t.Errorf("expected custom DeleteInstances to receive only active item [%d], got %v", activeItem.ID, customDeletedIDs)
	}
	// Custom DeleteInstances didn't delete from DB, verifying default delete was bypassed
	if !itemExistsInDB(t, activeItem.ID) {
		t.Error("expected DB row to remain when custom DeleteInstances bypassed DB delete")
	}
}

func TestAdminBulkDeleteViewPermissionsPerObject(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.CheckFunc = func(r *http.Request, obj any, p ...string) bool {
		for _, perm := range p {
			if perm == adminName+":access_admin" {
				return true
			}
			if perm == adminName+":delete" {
				if it, ok := obj.(*TestItem); ok {
					return it.Category != "locked"
				}
			}
		}
		return false
	}

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 10, Username: "editor", LoggedIn: true, IsAdministrator: false}),
		withPermissions(perms),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			newTestDeleteCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminDeleteView[*TestItem]{},
				AdminBulkDeleteView[*TestItem]{},
			),
		),
	)

	var hookCalls int
	HOOK_MODEL_DELETE.RegisterHook(0, func(*Admin, *http.Request, Model, []attrs.Definer) {
		hookCalls++
	})

	itemAllowed := &TestItem{Name: "Open Item", Category: "open"}
	itemLocked := &TestItem{Name: "Locked Item", Category: "locked"}
	seedObjects(t, itemAllowed, itemLocked)

	bulkBaseURL := baseURL + "/apps/catalog/item/delete/"
	mixedURL := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", bulkBaseURL, itemAllowed.ID, itemLocked.ID)
	wantRelogin := baseURL + "/relogin/?_next=" + url.QueryEscape(bulkBaseURL)

	// 1. Mixed selection (one allowed, one denied) -> GET and POST both denied and redirect to relogin
	recGetMixed := env.Get(mixedURL)
	if recGetMixed.Code != http.StatusSeeOther || recGetMixed.Header().Get("Location") != wantRelogin {
		t.Fatalf("GET mixed bulk delete = (%d, %q), want (303, %q)", recGetMixed.Code, recGetMixed.Header().Get("Location"), wantRelogin)
	}
	recPostMixed := env.PostForm(mixedURL, url.Values{})
	if recPostMixed.Code != http.StatusSeeOther || recPostMixed.Header().Get("Location") != wantRelogin {
		t.Fatalf("POST mixed bulk delete = (%d, %q), want (303, %q)", recPostMixed.Code, recPostMixed.Header().Get("Location"), wantRelogin)
	}
	if !itemExistsInDB(t, itemAllowed.ID) || !itemExistsInDB(t, itemLocked.ID) {
		t.Error("expected neither item to be deleted when one object lacks delete permission")
	}
	if hookCalls != 0 {
		t.Errorf("expected HOOK_MODEL_DELETE not to fire on denied bulk delete, got %d calls", hookCalls)
	}

	// 2. Selecting only the allowed object succeeds
	allowedURL := fmt.Sprintf("%s?pk_list=%d", bulkBaseURL, itemAllowed.ID)
	recGetAllowed := env.Get(allowedURL)
	if recGetAllowed.Code != http.StatusOK {
		t.Fatalf("GET allowed bulk delete = %d, want 200: %s", recGetAllowed.Code, recGetAllowed.Body.String())
	}
	recPostAllowed := env.PostForm(allowedURL, url.Values{})
	if recPostAllowed.Code != http.StatusSeeOther {
		t.Fatalf("POST allowed bulk delete = %d, want 303", recPostAllowed.Code)
	}
	if itemExistsInDB(t, itemAllowed.ID) {
		t.Error("expected allowed item to be deleted")
	}
	if !itemExistsInDB(t, itemLocked.ID) {
		t.Error("expected locked item to remain intact")
	}
}

func TestAdminDeleteAndBulkDeleteTemplateNameOverride(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withOnlyAppModels("catalog", &TestItem{}),
		withAdminApp(&Application{
			Name:  "catalog",
			Label: trans.S("Catalog"),
		},
			newTestDeleteCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminDeleteView[*TestItem]{
					TemplateName: "custom/delete.tmpl",
				},
				AdminBulkDeleteView[*TestItem]{
					TemplateName: "custom/bulk_delete.tmpl",
				},
			),
		),
	)

	item := &TestItem{Name: "Template Test Item"}
	seedObjects(t, item)

	itemDef := env.Admin.FindDefinition(&TestItem{})

	// Verify AdminDeleteView propagates custom TemplateName onto the bound view.
	dv := AdminDeleteView[*TestItem]{
		BaseAdminView: BaseAdminView[DeleteableModel[*TestItem]]{
			Admin: env.Admin,
			Model: itemDef.(DeleteableModel[*TestItem]),
		},
		TemplateName: "custom/delete.tmpl",
		GetInstance: func(r *http.Request, a *Admin, m DeleteableModel[*TestItem], id string) (*TestItem, error) {
			return item, nil
		},
	}
	reqDel := newRequest(http.MethodGet, fmt.Sprintf("%s/apps/catalog/item/delete/%d/", baseURL, item.ID))
	// Route through mux var via Bind on BulkDeleteView & direct bound view check:
	bdv := AdminBulkDeleteView[*TestItem]{
		BaseAdminView: BaseAdminView[BulkDeleteableModel]{
			Admin: env.Admin,
			Model: itemDef.(BulkDeleteableModel),
		},
		TemplateName: "custom/bulk_delete.tmpl",
	}
	reqBulk := newRequest(http.MethodGet, fmt.Sprintf("%s/apps/catalog/item/delete/?pk_list=%d", baseURL, item.ID))
	boundBulk, err := bdv.Bind(nil, reqBulk)
	if err != nil {
		t.Fatalf("AdminBulkDeleteView.Bind failed: %v", err)
	}
	tpls := boundBulk.(views.TemplatesGetter).GetTemplates(reqBulk)
	if len(tpls) != 1 || tpls[0] != "custom/bulk_delete.tmpl" {
		t.Errorf("expected custom bulk template, got %v", tpls)
	}

	// Verify AdminDeleteView default TemplateName when unset.
	boundDefault := newBoundDeleteView(env.Admin, itemDef, "", nil, []*TestItem{item}, nil)
	defTpls := boundDefault.GetTemplates(reqDel)
	if len(defTpls) != 1 || defTpls[0] != defaultDeleteTemplate {
		t.Errorf("expected default delete template %q, got %v", defaultDeleteTemplate, defTpls)
	}

	boundCustom := newBoundDeleteView(env.Admin, itemDef, dv.TemplateName, nil, []*TestItem{item}, nil)
	customTpls := boundCustom.GetTemplates(reqDel)
	if len(customTpls) != 1 || customTpls[0] != "custom/delete.tmpl" {
		t.Errorf("expected custom delete template, got %v", customTpls)
	}
}
