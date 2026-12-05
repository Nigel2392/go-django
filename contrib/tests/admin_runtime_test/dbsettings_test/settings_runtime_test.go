//go:build test

package dbsettings_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/auth"
	"github.com/Nigel2392/go-django/contrib/blocks"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/reports"
	auditlogs "github.com/Nigel2392/go-django/contrib/reports/audit_logs"
	"github.com/Nigel2392/go-django/contrib/revisions"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/contrib/settings"
	"github.com/Nigel2392/go-django/contrib/translations"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/queries/src/migrator/sql/sqlite"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/secrets"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/PuerkitoBio/goquery"
	_ "github.com/mattn/go-sqlite3"
)

var (
	settingsApp *django.Application
	adminUser   *auth.User
)

type stringSetting struct {
	defaultVal string
	label      func(context.Context) string
	desc       func(context.Context) string
}

func (s stringSetting) DBType() dbtype.Type                 { return dbtype.String }
func (s stringSetting) Permissions() []string               { return nil }
func (s stringSetting) DefaultValue() any                   { return s.defaultVal }
func (s stringSetting) Icon(context.Context) template.HTML  { return "" }
func (s stringSetting) Label(ctx context.Context) string    { return s.label(ctx) }
func (s stringSetting) Description(ctx context.Context) string { return s.desc(ctx) }
func (s stringSetting) FormField(context.Context) forms.Field {
	return fields.CharField()
}
func (s stringSetting) ValueFromDB(_ context.Context, val json.RawMessage) (any, error) {
	typ := drivers.DBToDefaultGoType(dbtype.String)
	nval := reflect.New(typ)
	err := json.Unmarshal(val, nval.Interface())
	return nval.Elem().Interface(), err
}

func TestMain(m *testing.M) {
	db, err := drivers.Open(context.Background(), "sqlite3", "file:admin_dbsettings_runtime?mode=memory&cache=shared")
	if err != nil {
		panic(fmt.Errorf("open sqlite memory db: %w", err))
	}
	defer db.Close()

	settings.RegisterGroup(1, "general", settings.SettingsGroup{
		Label:       trans.S("General"),
		Description: trans.S("General site configuration"),
	})
	settings.RegisterSetting(1, "general", "general.site_title", stringSetting{
		defaultVal: "Runtime Admin Site",
		label:      trans.S("Site Title"),
		desc:       trans.S("Displayed in admin settings"),
	})

	keyHash := sha256.Sum256([]byte("dbsettings-runtime-secret-key"))
	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_ALLOWED_HOSTS:  []string{"*"},
			django.APPVAR_DEBUG:          true,
			django.APPVAR_DATABASE:       db,
			django.APPVAR_RECOVERER:      false,
			django.APPVAR_DISABLE_NOSURF: true,
			secrets.APPVAR_SECRET_KEY:    string(keyHash[:]),
			auth.APPVAR_AUTH_EMAIL_LOGIN: true,
		}),
		django.AppLogger(&logger.Logger{
			Level: logger.ERR,
		}),
		django.Apps(
			session.NewAppConfig,
			messages.NewAppConfig,
			translations.NewAppConfig,
			auth.NewAppConfig,
			func() django.AppConfig { return admin.AdminSite },
			revisions.NewAppConfig,
			reports.NewAppConfig,
			auditlogs.NewAppConfig,
			blocks.NewAppConfig,
			settings.NewAppConfig,
		),
		django.Flag(
			django.FlagSkipCmds,
			django.FlagSkipChecks,
		),
	)

	if err := app.Initialize(); err != nil {
		panic(fmt.Errorf("django app.Initialize failed: %w", err))
	}
	settingsApp = app

	editorSQL := sqlite.NewSQLiteSchemaEditor(db)
	ctx := context.Background()
	for _, appCfg := range app.Apps.Iter {
		for _, mdl := range appCfg.Models() {
			tbl := migrator.NewModelTable(mdl)
			if err := editorSQL.CreateTable(ctx, tbl, true); err != nil {
				panic(fmt.Errorf("create table %s (%T): %w", tbl.TableName(), mdl, err))
			}
			for _, idx := range tbl.Indexes() {
				if err := editorSQL.AddIndex(ctx, tbl, idx, true); err != nil {
					panic(fmt.Errorf("add index %s on %s: %w", idx.Name(), tbl.TableName(), err))
				}
			}
		}
	}

	adminUser = &auth.User{
		Email:           drivers.MustParseEmail("admin@example.com"),
		Username:        "admin",
		Password:        auth.NewPassword("Administrator123!"),
		IsAdministrator: true,
		IsActive:        true,
		IsLoggedIn:      true,
	}
	if _, err := queries.GetQuerySet(&auth.User{}).ExplicitSave().Create(adminUser); err != nil {
		panic(fmt.Errorf("create admin user: %w", err))
	}

	app.Mux.Use(authentication.AddUserMiddleware(func(r *http.Request) authentication.User {
		return adminUser
	}))

	os.Exit(m.Run())
}

func doSettingsReq(t *testing.T, method, target string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if form != nil {
		req = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	req.Host = "127.0.0.1"
	req = req.WithContext(authentication.ContextWithUser(req.Context(), adminUser))
	rr := httptest.NewRecorder()
	settingsApp.Mux.ServeHTTP(rr, req)
	return rr
}

func TestSettingsAdminViewsAndAssets(t *testing.T) {
	// Home page renders Settings menu item pointing to admin settings route.
	homeURL := admin.AdminSite.Reverse("home")
	settingsURL := admin.AdminSite.Reverse("settings")
	settingsEditURL := admin.AdminSite.Reverse("settings:edit")

	rrHome := doSettingsReq(t, http.MethodGet, homeURL, nil)
	if rrHome.Code != http.StatusOK {
		t.Fatalf("GET %s: expected 200 OK, got %d: %s", homeURL, rrHome.Code, rrHome.Body.String())
	}
	homeDoc, err := goquery.NewDocumentFromReader(strings.NewReader(rrHome.Body.String()))
	if err != nil {
		t.Fatalf("parse home HTML: %v", err)
	}
	if homeDoc.Find(fmt.Sprintf(`a[href="%s"]`, settingsURL)).Length() == 0 {
		t.Errorf("home sidebar missing Settings link href=%q", settingsURL)
	}

	// Settings list/view page
	rrList := doSettingsReq(t, http.MethodGet, settingsURL, nil)
	if rrList.Code != http.StatusOK {
		t.Fatalf("GET %s: expected 200 OK, got %d: %s", settingsURL, rrList.Code, rrList.Body.String())
	}
	listBody := rrList.Body.String()
	if strings.Contains(listBody, "<no value>") {
		t.Errorf("GET %s rendered '<no value>'", settingsURL)
	}
	if !strings.Contains(listBody, "Site Title") {
		t.Errorf("GET %s missing registered setting 'Site Title'", settingsURL)
	}

	// Settings edit page (GET) + asset checks
	rrEdit := doSettingsReq(t, http.MethodGet, settingsEditURL, nil)
	if rrEdit.Code != http.StatusOK {
		t.Fatalf("GET %s: expected 200 OK, got %d: %s", settingsEditURL, rrEdit.Code, rrEdit.Body.String())
	}
	editDoc, err := goquery.NewDocumentFromReader(strings.NewReader(rrEdit.Body.String()))
	if err != nil {
		t.Fatalf("parse edit HTML: %v", err)
	}
	if editDoc.Find("form").Length() == 0 {
		t.Errorf("GET %s missing <form>", settingsEditURL)
	}

	seen := map[string]bool{}
	checkAsset := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" || strings.HasPrefix(u, "data:") || strings.HasPrefix(u, "http") || seen[u] {
			return
		}
		seen[u] = true
		rr := doSettingsReq(t, http.MethodGet, u, nil)
		if rr.Code != http.StatusOK || rr.Body.Len() == 0 {
			t.Errorf("asset %q on %s returned status=%d len=%d", u, settingsEditURL, rr.Code, rr.Body.Len())
		}
	}
	editDoc.Find("script[src]").Each(func(_ int, s *goquery.Selection) {
		if v, ok := s.Attr("src"); ok {
			checkAsset(v)
		}
	})
	editDoc.Find(`link[rel="stylesheet"][href], link[rel="icon"][href]`).Each(func(_ int, s *goquery.Selection) {
		if v, ok := s.Attr("href"); ok {
			checkAsset(v)
		}
	})
}
