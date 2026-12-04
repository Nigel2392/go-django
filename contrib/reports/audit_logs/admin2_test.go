//go:build (!mysql && !postgres && !mariadb && !mysql_local) || (!mysql && !postgres && !mysql_local && !mariadb && !sqlite)

package auditlogs_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin2"
	auditlogs "github.com/Nigel2392/go-django/contrib/reports/audit_logs"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	testsql "github.com/Nigel2392/go-django/queries/src/migrator/sql/test_sql"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/PuerkitoBio/goquery"
)

type allowAllPermissions struct{}

func (allowAllPermissions) HasPermission(*http.Request, ...string) bool { return true }
func (allowAllPermissions) HasObjectPermission(*http.Request, any, ...string) bool {
	return true
}

func newTestAdmin2Router(t *testing.T, adminName, baseURL string) (*admin2.Admin, *mux.Mux) {
	t.Helper()

	dbVal, _ := django.Global.Settings.Get(django.APPVAR_DATABASE)
	schemaEditor, err := migrator.GetSchemaEditor(dbVal.(drivers.Database).Driver())
	if err != nil {
		t.Fatalf("GetSchemaEditor failed: %v", err)
	}
	if err := schemaEditor.CreateTable(context.Background(), migrator.NewModelTable(&testsql.User{}), true); err != nil {
		t.Fatalf("CreateTable(User) failed: %v", err)
	}

	prevPerms := permissions.Tester
	permissions.Tester = allowAllPermissions{}
	t.Cleanup(func() {
		permissions.Tester = prevPerms
	})

	adm := admin2.NewAdmin(adminName, baseURL, admin2.Config{
		HomeView:   admin2.HomeView,
		SearchView: admin2.SearchView,
		Authenticate: admin2.ViewAuthentication{
			LoginHandler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
			},
		},
	})

	app := &admin2.Application{
		Name:  "auditlogs",
		Label: trans.S("Audit Logs"),
	}
	if err := adm.Register(app, auditlogs.EntryAdmin); err != nil {
		t.Fatalf("adm.Register failed: %v", err)
	}
	if err := adm.Initialize(django.Global.Settings); err != nil {
		t.Fatalf("adm.Initialize failed: %v", err)
	}

	rt := mux.New()
	rt.Use(authentication.AddUserMiddleware(func(*http.Request) authentication.User {
		return &testsql.User{ID: 1, Name: "admin", IsActive: true}
	}))
	adm.BuildRouting(rt)
	tpl.Add(*adm.Templates())
	if err := adm.OnReady(); err != nil {
		t.Fatalf("adm.OnReady failed: %v", err)
	}

	return adm, rt
}

func TestAdmin2RegistrationAndReadOnly(t *testing.T) {
	if def := admin2.AdminSite.FindDefinition(&auditlogs.Entry{}); def == nil {
		t.Fatal("expected auditlogs.Entry to be registered on admin2.AdminSite")
	}

	adm, _ := newTestAdmin2Router(t, "auditadmin", "/auditadmin")

	model := adm.FindDefinition(&auditlogs.Entry{})
	if model == nil {
		t.Fatal("expected Entry model registered on fresh admin2.Admin")
	}

	if _, ok := model.(admin2.ListableModel[*auditlogs.Entry]); !ok {
		t.Fatalf("expected EntryAdmin model to implement ListableModel[*Entry], got %T", model)
	}
	if _, ok := model.(admin2.CreateableModel); ok {
		t.Fatal("audit log model must not implement CreateableModel")
	}
	if _, ok := model.(admin2.EditableModel[*auditlogs.Entry]); ok {
		t.Fatal("audit log model must not implement EditableModel")
	}
	if _, ok := model.(admin2.DeleteableModel[*auditlogs.Entry]); ok {
		t.Fatal("audit log model must not implement DeleteableModel")
	}
	if _, ok := model.(admin2.BulkDeleteableModel); ok {
		t.Fatal("audit log model must not implement BulkDeleteableModel")
	}

	if !adm.CanModelURL(&auditlogs.Entry{}, admin2.URL_INDEX) {
		t.Fatal("expected URL_INDEX to be enabled")
	}
	for _, viewName := range []string{admin2.URL_ADD, admin2.URL_EDIT, admin2.URL_DELETE, admin2.URL_BULK_DELETE} {
		if adm.CanModelURL(&auditlogs.Entry{}, viewName) {
			t.Fatalf("expected %q URL to be disabled for read-only audit log model", viewName)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/auditadmin/", nil)
	menuItem, ok := model.App().GetMenuItem(req).(*menu.Item)
	if !ok {
		t.Fatalf("expected *menu.Item, got %T", model.App().GetMenuItem(req))
	}
	if menuItem.Label != "Audit Logs" || menuItem.Link() != "/auditadmin/apps/auditlogs/entry/" {
		t.Fatalf("unexpected menu item: label=%q link=%q", menuItem.Label, menuItem.Link())
	}
}

func TestAdmin2ListViewGETAndFiltering(t *testing.T) {
	_, rt := newTestAdmin2Router(t, "auditadmin", "/auditadmin")
	listURL := "/auditadmin/apps/auditlogs/entry/"

	doGet := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		rt.ServeHTTP(rec, req)
		return rec
	}

	rec := doGet(listURL)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200: %s", listURL, rec.Code, rec.Body.String())
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(rec.Body.String()))
	if err != nil {
		t.Fatalf("parse HTML: %v", err)
	}

	headers := doc.Find("table thead th").Text()
	for _, want := range []string{"Type", "Level", "User", "Content Type", "Object ID", "Timestamp"} {
		if !strings.Contains(headers, want) {
			t.Errorf("expected table header %q in %q", want, headers)
		}
	}
	if rows := doc.Find("table tbody tr").Length(); rows != len(entryIds) {
		t.Fatalf("expected %d rows on unfiltered list view, got %d", len(entryIds), rows)
	}
	if doc.Find(`a[href*="/add/"]`).Length() != 0 || doc.Find(`a[href*="/edit/"]`).Length() != 0 {
		t.Fatal("did not expect add or edit links for read-only audit logs")
	}

	filterForm := doc.Find("form.filter-form")
	if filterForm.Length() == 0 {
		t.Fatal("expected filter form in side panel")
	}
	for _, inputName := range []string{"filters-type", "filters-level", "filters-user", "filters-content_type", "filters-object_id"} {
		if filterForm.Find(`[name="`+inputName+`"]`).Length() == 0 {
			t.Errorf("expected filter input %q in filter form", inputName)
		}
	}

	// Filter by type
	recType := doGet(listURL + "?filters-type=type-1")
	if recType.Code != http.StatusOK {
		t.Fatalf("filtered type GET = %d, want 200", recType.Code)
	}
	docType, _ := goquery.NewDocumentFromReader(strings.NewReader(recType.Body.String()))
	if rows := docType.Find("table tbody tr"); rows.Length() != 1 || !strings.Contains(rows.Text(), "type-1") {
		t.Fatalf("expected 1 row for type-1, got %d (%q)", rows.Length(), rows.Text())
	}

	// Filter by level
	recLevel := doGet(listURL + "?filters-level=ERROR")
	if recLevel.Code != http.StatusOK {
		t.Fatalf("filtered level GET = %d, want 200", recLevel.Code)
	}
	docLevel, _ := goquery.NewDocumentFromReader(strings.NewReader(recLevel.Body.String()))
	if rows := docLevel.Find("table tbody tr").Length(); rows != 6 {
		t.Fatalf("expected 6 ERROR rows, got %d", rows)
	}

	// Filter by content_type
	recCT := doGet(listURL + "?filters-content_type=audit_logs.Entry")
	if recCT.Code != http.StatusOK {
		t.Fatalf("filtered content_type GET = %d, want 200", recCT.Code)
	}
	docCT, _ := goquery.NewDocumentFromReader(strings.NewReader(recCT.Body.String()))
	if rows := docCT.Find("table tbody tr").Length(); rows != len(entryIds) {
		t.Fatalf("expected %d rows for content_type=auditlogs.Entry, got %d", len(entryIds), rows)
	}

	// Filter by object_id
	recObj := doGet(listURL + "?filters-object_id=object-2")
	if recObj.Code != http.StatusOK {
		t.Fatalf("filtered object_id GET = %d, want 200", recObj.Code)
	}
	docObj, _ := goquery.NewDocumentFromReader(strings.NewReader(recObj.Body.String()))
	if rows := docObj.Find("table tbody tr"); rows.Length() != 1 || !strings.Contains(rows.Text(), "type-2") {
		t.Fatalf("expected 1 row for object-2 (type-2), got %d (%q)", rows.Length(), rows.Text())
	}

	// Add route should not exist
	recAdd := doGet(listURL + "add/")
	if recAdd.Code == http.StatusOK {
		t.Fatalf("expected non-200 for disabled add route, got %d", recAdd.Code)
	}
}

func TestAdmin2ModelHooks(t *testing.T) {
	adm, _ := newTestAdmin2Router(t, "hookadmin", "/hookadmin")
	model := adm.FindDefinition(&auditlogs.Entry{})
	if model == nil {
		t.Fatal("expected registered model")
	}

	target := &testsql.User{ID: 777, Name: "hookuser"}
	req := httptest.NewRequest(http.MethodPost, "/hookadmin/", nil)

	for hook := range admin2.HOOK_MODEL_ADD.Iter {
		hook(adm, req, model, target)
	}
	for hook := range admin2.HOOK_MODEL_EDIT.Iter {
		hook(adm, req, model, target)
	}
	for hook := range admin2.HOOK_MODEL_DELETE.Iter {
		hook(adm, req, model, []attrs.Definer{target})
	}

	hookTypes := []string{
		string(admin2.HOOK_MODEL_ADD),
		string(admin2.HOOK_MODEL_EDIT),
		string(admin2.HOOK_MODEL_DELETE),
	}
	t.Cleanup(func() {
		_, _ = queries.GetQuerySet(&auditlogs.Entry{}).Filter("Type__in", hookTypes).Delete()
	})

	expectedLevels := map[string]logger.LogLevel{
		string(admin2.HOOK_MODEL_ADD):    logger.INF,
		string(admin2.HOOK_MODEL_EDIT):   logger.INF,
		string(admin2.HOOK_MODEL_DELETE): logger.WRN,
	}

	rows, err := queries.GetQuerySet(&auditlogs.Entry{}).Filter("Type__in", hookTypes).All()
	if err != nil {
		t.Fatalf("failed to query hook log entries: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("expected 3 hook log entries, got %d", len(rows))
	}

	seen := make(map[string]bool)
	for _, row := range rows {
		entry := row.Object
		seen[entry.Type()] = true
		if wantLvl := expectedLevels[entry.Type()]; entry.Level() != wantLvl {
			t.Errorf("hook %q level = %v, want %v", entry.Type(), entry.Level(), wantLvl)
		}
		if entry.Data()["model_name"] != "entry" {
			t.Errorf("hook %q model_name = %v, want entry", entry.Type(), entry.Data()["model_name"])
		}
		if entry.ObjectID() != float64(777) && entry.ObjectID() != int64(777) {
			t.Errorf("hook %q object_id = %v (%T), want 777", entry.Type(), entry.ObjectID(), entry.ObjectID())
		}
	}

	for _, typ := range hookTypes {
		if !seen[typ] {
			t.Errorf("missing audit log entry for hook %q", typ)
		}
	}
}
