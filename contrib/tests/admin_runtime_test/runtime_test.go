//go:build test

package admin_runtime_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/auth"
	"github.com/Nigel2392/go-django/contrib/auth/users"
	"github.com/Nigel2392/go-django/contrib/blocks"
	"github.com/Nigel2392/go-django/contrib/documents"
	"github.com/Nigel2392/go-django/contrib/editor"
	_ "github.com/Nigel2392/go-django/contrib/editor/features"
	"github.com/Nigel2392/go-django/contrib/images"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/pages"
	pagessettings "github.com/Nigel2392/go-django/contrib/pages/settings"
	"github.com/Nigel2392/go-django/contrib/reports"
	auditlogs "github.com/Nigel2392/go-django/contrib/reports/audit_logs"
	"github.com/Nigel2392/go-django/contrib/revisions"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/contrib/shop"
	_ "github.com/Nigel2392/go-django/contrib/shop/core/shared/relations/modelkeys"
	"github.com/Nigel2392/go-django/contrib/shop/models/categories"
	"github.com/Nigel2392/go-django/contrib/shop/models/coupons"
	"github.com/Nigel2392/go-django/contrib/shop/models/customers"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/contrib/translations"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/queries/src/migrator/sql/sqlite"
	"github.com/Nigel2392/go-django/queries/src/models"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles"
	mediafs "github.com/Nigel2392/go-django/src/core/filesystem/mediafiles/fs"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/secrets"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/PuerkitoBio/goquery"
	_ "github.com/mattn/go-sqlite3"
)

var (
	runtimeApp   *django.Application
	runtimeDB    drivers.Database
	testAdminUsr *auth.User
	autoAuthUser atomic.Bool
)

// TestArticlePage is a minimal pages.Page implementation used to exercise
// PagesAdminApp create/list/edit/revisions/menu/choosers flows at runtime.
type TestArticlePage struct {
	models.Model `table:"runtime_test_article_pages"`
	Page         *pages.PageNode `proxy:"true"`
	Summary      string
}

func (p *TestArticlePage) ID() int64 {
	if p.Page == nil {
		return 0
	}
	return p.Page.PageID
}

func (p *TestArticlePage) Reference() *pages.PageNode {
	if p.Page == nil {
		p.Page = &pages.PageNode{}
	}
	return p.Page
}

func (p *TestArticlePage) Save(ctx context.Context) error {
	if p.Page == nil {
		p.Page = &pages.PageNode{}
	}
	if p.Page.PageID == 0 {
		_, err := queries.GetQuerySetWithContext(ctx, &TestArticlePage{}).ExplicitSave().Create(p)
		return err
	}
	_, err := queries.GetQuerySetWithContext(ctx, &TestArticlePage{}).ExplicitSave().Update(p)
	return err
}

func (p *TestArticlePage) FieldDefs(ctx context.Context) attrs.Definitions {
	if p.Page == nil {
		p.Page = &pages.PageNode{}
	}
	return p.Model.Define(ctx, p,
		attrs.NewField(p.Page, "PageID", &attrs.Config{Primary: true, ReadOnly: true, Column: "id"}),
		attrs.NewField(p.Page, "Title", &attrs.Config{IsEmbedded: true}),
		attrs.NewField(p.Page, "Slug", &attrs.Config{IsEmbedded: true, Blank: true}),
		attrs.NewField(p.Page, "UrlPath", &attrs.Config{IsEmbedded: true, ReadOnly: true}),
		attrs.NewField(p, "Summary", &attrs.Config{Blank: true}),
	)
}

func newTestCMSAppConfig() django.AppConfig {
	cfg := apps.NewAppConfig("runtime_cms")
	cfg.ModelObjects = []attrs.Definer{
		&TestArticlePage{},
	}
	return cfg
}

func TestMain(m *testing.M) {
	mediaDir, err := os.MkdirTemp("", "admin_runtime_media_*")
	if err != nil {
		panic(fmt.Errorf("create temp media dir: %w", err))
	}
	defer os.RemoveAll(mediaDir)
	mediaBackend := mediafs.NewBackend(mediaDir, 0)
	mediafiles.RegisterBackend("filesystem", mediaBackend)
	mediafiles.SetDefault("filesystem")

	db, err := drivers.Open(context.Background(), "sqlite3", "file:admin_runtime_suite?mode=memory&cache=shared")
	if err != nil {
		panic(fmt.Errorf("open sqlite memory db: %w", err))
	}
	runtimeDB = db
	defer db.Close()

	keyHash := sha256.Sum256([]byte("admin-runtime-test-secret-key"))

	pages.Register(&pages.PageDefinition{
		ContentTypeDefinition: &contenttypes.ContentTypeDefinition{
			ContentObject:  &TestArticlePage{},
			GetLabel:       trans.S("Article Page"),
			GetPluralLabel: trans.S("Article Pages"),
			GetDescription: trans.S("Runtime test article page"),
		},
		AddPanels: func(r *http.Request, page pages.Page) []panels.Panel {
			return []panels.Panel{
				panels.FieldPanel("Title"),
				panels.FieldPanel("Slug"),
				panels.FieldPanel("Summary"),
			}
		},
		EditPanels: func(r *http.Request, page pages.Page) []panels.Panel {
			return []panels.Panel{
				panels.FieldPanel("Title"),
				panels.FieldPanel("Slug"),
				panels.FieldPanel("Summary"),
			}
		},
		GetForID: func(ctx context.Context, ref *pages.PageNode, id int64) (pages.Page, error) {
			row, err := queries.GetQuerySetWithContext(ctx, &TestArticlePage{}).
				Filter("PageID", id).
				Get()
			if err != nil {
				return nil, err
			}
			row.Object.Page = ref
			return row.Object, nil
		},
	})

	pages.SetRoutePrefix("/site-pages")

	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_ALLOWED_HOSTS:       []string{"*"},
			django.APPVAR_DEBUG:               true,
			django.APPVAR_DATABASE:            db,
			django.APPVAR_RECOVERER:           true,
			django.APPVAR_DISABLE_NOSURF:      true,
			secrets.APPVAR_SECRET_KEY:         string(keyHash[:]),
			auth.APPVAR_AUTH_EMAIL_LOGIN:      true,
			trans.APPVAR_TRANSLATIONS_ENABLED: true,
		}),
		django.AppLogger(&logger.Logger{
			Level:       logger.ERR,
			OutputError: os.Stderr,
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
			editor.NewAppConfig,
			blocks.NewAppConfig,
			func() django.AppConfig { return documents.NewAppConfig(nil) },
			func() django.AppConfig { return images.NewAppConfig(nil) },
			pages.NewAppConfig,
			pagessettings.NewAppConfig,
			shop.NewAppConfig,
			newTestCMSAppConfig,
		),
		django.Flag(
			django.FlagSkipCmds,
			django.FlagSkipChecks,
		),
	)

	// Create schema tables and indexes for every registered app model as soon as
	// models are registered (before app Init/Ready may query tables like `sites`).
	editorSQL := sqlite.NewSQLiteSchemaEditor(db)
	core.OnModelsReady.Listen(context.Background(), func(ctx context.Context, _ signals.Signal[any], _ any) error {
		for _, appCfg := range app.Apps.Iter {
			for _, mdl := range appCfg.Models() {
				tbl := migrator.NewModelTable(mdl)
				if err := editorSQL.CreateTable(ctx, tbl, true); err != nil {
					return fmt.Errorf("create table %s (%T): %w", tbl.TableName(), mdl, err)
				}
				for _, idx := range tbl.Indexes() {
					if err := editorSQL.AddIndex(ctx, tbl, idx, true); err != nil {
						return fmt.Errorf("add index %s on %s: %w", idx.Name(), tbl.TableName(), err)
					}
				}
			}
		}
		return nil
	})

	if err := app.Initialize(); err != nil {
		panic(fmt.Errorf("django app.Initialize failed: %w", err))
	}
	runtimeApp = app

	// Seed an active administrator user.
	testAdminUsr = &auth.User{
		Email:           drivers.MustParseEmail("admin@example.com"),
		Username:        "admin",
		FirstName:       "Admin",
		LastName:        "User",
		Password:        auth.NewPassword("Administrator123!"),
		IsAdministrator: true,
		IsActive:        true,
		IsLoggedIn:      true,
	}
	if _, err := queries.GetQuerySet(&auth.User{}).ExplicitSave().Create(testAdminUsr); err != nil {
		panic(fmt.Errorf("create admin user: %w", err))
	}

	// Toggleable authentication middleware: authenticated by default for admin requests,
	// disabled temporarily when testing unauthenticated redirects / login view.
	autoAuthUser.Store(true)
	app.Mux.Use(authentication.AddUserMiddleware(func(r *http.Request) authentication.User {
		if !autoAuthUser.Load() {
			return nil
		}
		return testAdminUsr
	}))

	os.Exit(m.Run())
}

func doRequest(t *testing.T, method, target string, form url.Values, authenticated bool) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if form != nil {
		req = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	req.Host = "127.0.0.1"

	prev := autoAuthUser.Swap(authenticated)
	defer autoAuthUser.Store(prev)
	if authenticated {
		req = req.WithContext(authentication.ContextWithUser(req.Context(), testAdminUsr))
	}

	rr := httptest.NewRecorder()
	runtimeApp.Mux.ServeHTTP(rr, req)
	return rr
}

func getHTML(t *testing.T, target string) (*httptest.ResponseRecorder, *goquery.Document) {
	t.Helper()
	rr := doRequest(t, http.MethodGet, target, nil, true)
	if rr.Code != http.StatusOK {
		body := rr.Body.String()
		if len(body) > 600 {
			body = body[:600] + "..."
		}
		t.Fatalf("GET %s: expected 200 OK, got %d (Location=%q)\nbody: %s", target, rr.Code, rr.Header().Get("Location"), body)
	}
	body := rr.Body.String()
	if strings.Contains(body, "<no value>") {
		t.Errorf("GET %s: rendered HTML contains '<no value>' template error", target)
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(body))
	if err != nil {
		t.Fatalf("GET %s: parse HTML: %v", target, err)
	}
	return rr, doc
}

func verifyHTMLAssets(t *testing.T, pageURL string, doc *goquery.Document) []string {
	t.Helper()
	seen := make(map[string]bool)
	var assets []string
	collect := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "data:") || strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "#") {
			return
		}
		if seen[raw] {
			return
		}
		seen[raw] = true
		assets = append(assets, raw)
	}

	doc.Find("script[src]").Each(func(_ int, s *goquery.Selection) {
		if v, ok := s.Attr("src"); ok {
			collect(v)
		}
	})
	doc.Find(`link[rel="stylesheet"][href], link[rel="icon"][href]`).Each(func(_ int, s *goquery.Selection) {
		if v, ok := s.Attr("href"); ok {
			collect(v)
		}
	})
	doc.Find("img[src]").Each(func(_ int, s *goquery.Selection) {
		if v, ok := s.Attr("src"); ok {
			collect(v)
		}
	})

	for _, assetURL := range assets {
		rr := doRequest(t, http.MethodGet, assetURL, nil, true)
		if rr.Code != http.StatusOK {
			t.Errorf("asset %q referenced by %s returned HTTP %d (expected 200)", assetURL, pageURL, rr.Code)
			continue
		}
		if rr.Body.Len() == 0 {
			t.Errorf("asset %q referenced by %s returned empty body", assetURL, pageURL)
		}
	}
	return assets
}

func TestAdminHomeAndSidebarAndAssets(t *testing.T) {
	homeURL := admin.AdminSite.Reverse("home")
	rr, doc := getHTML(t, homeURL)
	body := rr.Body.String()

	if doc.Find("#sidebar[data-controller='sidebar']").Length() == 0 {
		t.Errorf("home page missing #sidebar[data-controller='sidebar']")
	}

	pagemenu := doc.Find("[data-controller='pagemenu']")
	if pagemenu.Length() == 0 {
		t.Errorf("home page sidebar missing pages menu [data-controller='pagemenu']")
	} else {
		menuAPIURL, ok := pagemenu.Attr("data-pagemenu-url-value")
		expectedMenuURL := admin.AdminSite.Reverse("pages:api:menu")
		if !ok || menuAPIURL != expectedMenuURL {
			t.Errorf("pagemenu data-pagemenu-url-value = %q (exists=%v), want %q", menuAPIURL, ok, expectedMenuURL)
		}
	}

	// Verify display panels and PagesAdminHomeComponent rendered on home page.
	if !strings.Contains(body, "display-panel") && doc.Find(".homepage-display-panels, .display-panels, .home-display-panels").Length() == 0 {
		t.Logf("note: checking display panel links on home page")
	}
	for _, wantHref := range []string{
		admin.AdminSite.Reverse("pages"),
		admin.AdminSite.Reverse("documents:document"),
		admin.AdminSite.Reverse("images:image"),
		admin.AdminSite.Reverse("auditlogs"),
		admin.AdminSite.Reverse("auth:user"),
		admin.AdminSite.Reverse("auth:groups"),
		admin.AdminSite.Reverse("auth:permissions"),
		admin.AdminSite.Reverse("settings:site"),
		admin.AdminSite.Reverse("shop:products"),
		admin.AdminSite.Reverse("pages:outdated"),
	} {
		if doc.Find(fmt.Sprintf(`a[href="%s"]`, wantHref)).Length() == 0 {
			t.Errorf("home page missing expected link href=%q", wantHref)
		}
	}

	assets := verifyHTMLAssets(t, homeURL, doc)
	var foundAdminJS, foundPagesJS, foundTranslationsJS bool
	for _, a := range assets {
		if strings.Contains(a, "admin/js/index.js") {
			foundAdminJS = true
		}
		if strings.Contains(a, "pages/admin/js/index.js") {
			foundPagesJS = true
		}
		if strings.Contains(a, "/i18n/translations.js") {
			foundTranslationsJS = true
		}
	}
	if !foundAdminJS {
		t.Errorf("home page did not reference admin/js/index.js; assets=%v", assets)
	}
	if !foundPagesJS {
		t.Errorf("home page did not reference pages/admin/js/index.js; assets=%v", assets)
	}
	if !foundTranslationsJS {
		t.Errorf("home page did not reference /i18n/translations.js; assets=%v", assets)
	}
}

func TestAdminLoginAndSearchViews(t *testing.T) {
	homeURL := admin.AdminSite.Reverse("home")
	loginURL := admin.AdminSite.Reverse("login")

	// Unauthenticated GET to home redirects to login.
	rrUnauth := doRequest(t, http.MethodGet, homeURL, nil, false)
	if rrUnauth.Code != http.StatusFound && rrUnauth.Code != http.StatusSeeOther {
		t.Fatalf("unauthenticated GET %s: expected 302/303 redirect, got %d", homeURL, rrUnauth.Code)
	}
	if loc := rrUnauth.Header().Get("Location"); !strings.HasPrefix(loc, loginURL) {
		t.Errorf("unauthenticated redirect Location = %q, want prefix %q", loc, loginURL)
	}

	// Unauthenticated GET to login page returns 200 OK with form & valid assets.
	rrLogin := doRequest(t, http.MethodGet, loginURL, nil, false)
	if rrLogin.Code != http.StatusOK {
		t.Fatalf("GET %s: expected 200 OK, got %d", loginURL, rrLogin.Code)
	}
	loginDoc, err := goquery.NewDocumentFromReader(strings.NewReader(rrLogin.Body.String()))
	if err != nil {
		t.Fatalf("parse login HTML: %v", err)
	}
	if loginDoc.Find("form").Length() == 0 {
		t.Errorf("login page missing <form>")
	}
	verifyHTMLAssets(t, loginURL, loginDoc)

	// Authenticated search view (empty and with query).
	searchURL := admin.AdminSite.Reverse("search")
	_, searchDoc := getHTML(t, searchURL)
	verifyHTMLAssets(t, searchURL, searchDoc)

	searchWithQ := searchURL + "?q=admin"
	_, _ = getHTML(t, searchWithQ)
}

func TestAuthAdminCRUD(t *testing.T) {
	// Users list, add GET, edit GET
	userListURL := admin.AdminSite.Reverse("auth:user")
	_, doc := getHTML(t, userListURL)
	if !strings.Contains(doc.Text(), "admin@example.com") {
		t.Errorf("auth user list missing seeded admin@example.com")
	}
	verifyHTMLAssets(t, userListURL, doc)

	_, addDoc := getHTML(t, admin.AdminSite.Reverse("auth:user:add"))
	verifyHTMLAssets(t, admin.AdminSite.Reverse("auth:user:add"), addDoc)

	_, editDoc := getHTML(t, admin.AdminSite.Reverse("auth:user:edit", testAdminUsr.ID))
	verifyHTMLAssets(t, admin.AdminSite.Reverse("auth:user:edit", testAdminUsr.ID), editDoc)

	// Groups list, add GET/POST, edit GET
	groupListURL := admin.AdminSite.Reverse("auth:groups")
	_, _ = getHTML(t, groupListURL)
	groupAddURL := admin.AdminSite.Reverse("auth:groups:add")
	_, _ = getHTML(t, groupAddURL)

	rr := doRequest(t, http.MethodPost, groupAddURL, url.Values{
		"Name":        {"Editors"},
		"Description": {"Editorial team"},
	}, true)
	if rr.Code != http.StatusSeeOther && rr.Code != http.StatusFound && rr.Code != http.StatusOK {
		t.Fatalf("POST %s: unexpected status %d: %s", groupAddURL, rr.Code, rr.Body.String())
	}
	grpRow, err := queries.GetQuerySet(&users.Group{}).Filter("Name", "Editors").Get()
	if err != nil {
		t.Fatalf("expected created group 'Editors' in DB: %v", err)
	}
	_, _ = getHTML(t, admin.AdminSite.Reverse("auth:groups:edit", grpRow.Object.ID))

	// Permissions list, add GET/POST, edit GET
	permListURL := admin.AdminSite.Reverse("auth:permissions")
	_, _ = getHTML(t, permListURL)
	permAddURL := admin.AdminSite.Reverse("auth:permissions:add")
	_, _ = getHTML(t, permAddURL)

	rr = doRequest(t, http.MethodPost, permAddURL, url.Values{
		"Name":        {"runtime:test_perm"},
		"Description": {"Runtime test permission"},
	}, true)
	if rr.Code != http.StatusSeeOther && rr.Code != http.StatusFound && rr.Code != http.StatusOK {
		t.Fatalf("POST %s: unexpected status %d: %s", permAddURL, rr.Code, rr.Body.String())
	}
	permRow, err := queries.GetQuerySet(&users.Permission{}).Filter("Name", "runtime:test_perm").Get()
	if err != nil {
		t.Fatalf("expected created permission 'runtime:test_perm' in DB: %v", err)
	}
	_, _ = getHTML(t, admin.AdminSite.Reverse("auth:permissions:edit", permRow.Object.ID))
}

func TestDocumentsAndImagesAdmin(t *testing.T) {
	// Documents: list, add, edit, delete
	docListURL := admin.AdminSite.Reverse("documents:document")
	_, docListHTML := getHTML(t, docListURL)
	verifyHTMLAssets(t, docListURL, docListHTML)

	docAddURL := admin.AdminSite.Reverse("documents:document:add")
	_, docAddHTML := getHTML(t, docAddURL)
	verifyHTMLAssets(t, docAddURL, docAddHTML)

	seededDoc := &documents.Document{
		Title: "Runtime Spec PDF",
		Path:  "documents/runtime-spec.pdf",
	}
	if _, err := queries.GetQuerySet(&documents.Document{}).ExplicitSave().Create(seededDoc); err != nil {
		t.Fatalf("seed document: %v", err)
	}
	_, docEditHTML := getHTML(t, admin.AdminSite.Reverse("documents:document:edit", seededDoc.ID))
	verifyHTMLAssets(t, admin.AdminSite.Reverse("documents:document:edit", seededDoc.ID), docEditHTML)
	_, _ = getHTML(t, admin.AdminSite.Reverse("documents:document:delete", seededDoc.ID))

	// Images: list, add, edit, delete
	imgListURL := admin.AdminSite.Reverse("images:image")
	_, imgListHTML := getHTML(t, imgListURL)
	verifyHTMLAssets(t, imgListURL, imgListHTML)

	imgAddURL := admin.AdminSite.Reverse("images:image:add")
	_, imgAddHTML := getHTML(t, imgAddURL)
	verifyHTMLAssets(t, imgAddURL, imgAddHTML)

	// Seed an actual file in the memory media backend so /media/... serves 200 OK.
	pngHeader := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	storedPath, err := mediafiles.GetDefault().Save("images/runtime-banner.png", bytes.NewReader(pngHeader))
	if err != nil {
		t.Fatalf("save test image to media backend: %v", err)
	}
	seededImg := &images.Image{
		Title: "Runtime Banner PNG",
		Path:  storedPath,
	}
	if _, err := queries.GetQuerySet(&images.Image{}).ExplicitSave().Create(seededImg); err != nil {
		t.Fatalf("seed image: %v", err)
	}
	_, imgEditHTML := getHTML(t, admin.AdminSite.Reverse("images:image:edit", seededImg.ID))
	verifyHTMLAssets(t, admin.AdminSite.Reverse("images:image:edit", seededImg.ID), imgEditHTML)
	_, _ = getHTML(t, admin.AdminSite.Reverse("images:image:delete", seededImg.ID))
}

func TestPagesAdminAppEndToEnd(t *testing.T) {
	ct := contenttypes.NewContentType(&TestArticlePage{})

	// 1. Root list & root type chooser
	rootListURL := admin.AdminSite.Reverse("pages")
	_, rootListDoc := getHTML(t, rootListURL)
	verifyHTMLAssets(t, rootListURL, rootListDoc)

	rootTypeURL := admin.AdminSite.Reverse("pages:root_type")
	_, rootTypeDoc := getHTML(t, rootTypeURL)
	if !strings.Contains(rootTypeDoc.Text(), "Article Page") {
		t.Errorf("root type chooser missing 'Article Page'")
	}

	// 2. Add root page (GET + POST)
	rootAddURL := admin.AdminSite.Reverse("pages:root_add", ct.AppLabel(), ct.Model())
	_, rootAddDoc := getHTML(t, rootAddURL)
	verifyHTMLAssets(t, rootAddURL, rootAddDoc)

	rr := doRequest(t, http.MethodPost, rootAddURL, url.Values{
		"Title":   {"Home Root"},
		"Slug":    {"home-root"},
		"Summary": {"Root summary"},
	}, true)
	if rr.Code != http.StatusSeeOther && rr.Code != http.StatusFound {
		t.Fatalf("POST %s: expected 302/303 redirect, got %d: %s", rootAddURL, rr.Code, rr.Body.String())
	}

	roots, err := pages.NewPageQuerySet().RootPages().AllNodes()
	if err != nil || len(roots) == 0 {
		t.Fatalf("expected created root page, got %d (err=%v)", len(roots), err)
	}
	rootNode := roots[len(roots)-1]

	// 3. Child type chooser & Add child page (GET + POST)
	_, _ = getHTML(t, admin.AdminSite.Reverse("pages:type", rootNode.ID()))
	childAddURL := admin.AdminSite.Reverse("pages:add", rootNode.ID(), ct.AppLabel(), ct.Model())
	_, childAddDoc := getHTML(t, childAddURL)
	verifyHTMLAssets(t, childAddURL, childAddDoc)

	rr = doRequest(t, http.MethodPost, childAddURL, url.Values{
		"Title":   {"Welcome Article"},
		"Slug":    {"welcome-article"},
		"Summary": {"Initial article summary"},
	}, true)
	if rr.Code != http.StatusSeeOther && rr.Code != http.StatusFound {
		t.Fatalf("POST %s: expected 302/303 redirect, got %d: %s", childAddURL, rr.Code, rr.Body.String())
	}

	children, err := pages.NewPageQuerySet().GetChildNodes(rootNode, pages.StatusFlagNone, 0, 50)
	if err != nil || len(children) == 0 {
		t.Fatalf("expected created child page under root %d, got %d (err=%v)", rootNode.ID(), len(children), err)
	}
	childNode := children[0]

	// 4. Child list view
	childListURL := admin.AdminSite.Reverse("pages:list", rootNode.ID())
	_, childListDoc := getHTML(t, childListURL)
	if !strings.Contains(childListDoc.Text(), "Welcome Article") {
		t.Errorf("child list %s missing 'Welcome Article'", childListURL)
	}
	verifyHTMLAssets(t, childListURL, childListDoc)

	// 5. Edit page (GET + POST)
	editURL := admin.AdminSite.Reverse("pages:edit", childNode.ID())
	_, editDoc := getHTML(t, editURL)
	verifyHTMLAssets(t, editURL, editDoc)

	rr = doRequest(t, http.MethodPost, editURL, url.Values{
		"Title":   {"Welcome Article Updated"},
		"Slug":    {"welcome-article"},
		"Summary": {"Updated article summary"},
	}, true)
	if rr.Code != http.StatusSeeOther && rr.Code != http.StatusFound && rr.Code != http.StatusOK {
		t.Fatalf("POST %s: expected 200/302/303, got %d: %s", editURL, rr.Code, rr.Body.String())
	}

	// 6. Revisions list, detail, compare
	revsURL := admin.AdminSite.Reverse("pages:revisions", childNode.ID())
	_, revsDoc := getHTML(t, revsURL)
	verifyHTMLAssets(t, revsURL, revsDoc)

	revRows, err := revisions.NewRevisionQuerySet().ForObjects(childNode).OrderBy("-CreatedAt").All()
	if err != nil || len(revRows) == 0 {
		t.Fatalf("expected revisions for child page %d, got %d (err=%v)", childNode.ID(), len(revRows), err)
	}
	revID := revRows[0].Object.ID
	_, _ = getHTML(t, admin.AdminSite.Reverse("pages:revisions:detail", childNode.ID(), revID))
	_, _ = getHTML(t, admin.AdminSite.Reverse("pages:revisions:compare", childNode.ID(), revID))

	// 7. Publish (GET + POST) -> Unpublish (GET) -> Move/Delete GET views & Outdated pages
	publishURL := admin.AdminSite.Reverse("pages:publish", childNode.ID())
	_, _ = getHTML(t, publishURL)
	rrPub := doRequest(t, http.MethodPost, publishURL, url.Values{"publish-node": {"publish-node"}}, true)
	if rrPub.Code != http.StatusSeeOther && rrPub.Code != http.StatusFound && rrPub.Code != http.StatusOK {
		t.Fatalf("POST %s: expected 200/302/303, got %d", publishURL, rrPub.Code)
	}
	_, _ = getHTML(t, admin.AdminSite.Reverse("pages:unpublish", childNode.ID()))
	_, _ = getHTML(t, admin.AdminSite.Reverse("pages:move", childNode.ID()))
	_, _ = getHTML(t, admin.AdminSite.Reverse("pages:delete", childNode.ID()))
	_, _ = getHTML(t, admin.AdminSite.Reverse("pages:outdated"))

	// 8. /api/menu JSON (root + child + parent navigation)
	menuBaseURL := admin.AdminSite.Reverse("pages:api:menu")
	type menuPayload struct {
		ParentItem *struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
		} `json:"parent_item"`
		Items []struct {
			ID       int64  `json:"id"`
			Title    string `json:"title"`
			NumChild int    `json:"numchild"`
		} `json:"items"`
	}

	rrMenu := doRequest(t, http.MethodGet, menuBaseURL+"?page_id=", nil, true)
	if rrMenu.Code != http.StatusOK {
		t.Fatalf("GET %s?page_id=: expected 200, got %d: %s", menuBaseURL, rrMenu.Code, rrMenu.Body.String())
	}
	var rootMenu menuPayload
	if err := json.Unmarshal(rrMenu.Body.Bytes(), &rootMenu); err != nil {
		t.Fatalf("unmarshal root /api/menu JSON: %v (body=%s)", err, rrMenu.Body.String())
	}
	if len(rootMenu.Items) == 0 {
		t.Errorf("expected at least 1 root item from /api/menu, got 0")
	}

	rrChildMenu := doRequest(t, http.MethodGet, fmt.Sprintf("%s?page_id=%d", menuBaseURL, rootNode.ID()), nil, true)
	if rrChildMenu.Code != http.StatusOK {
		t.Fatalf("GET child /api/menu: expected 200, got %d", rrChildMenu.Code)
	}
	var childMenu menuPayload
	if err := json.Unmarshal(rrChildMenu.Body.Bytes(), &childMenu); err != nil {
		t.Fatalf("unmarshal child /api/menu JSON: %v", err)
	}
	if childMenu.ParentItem == nil || childMenu.ParentItem.ID != rootNode.ID() {
		t.Errorf("child /api/menu expected parent_item.id=%d, got %+v", rootNode.ID(), childMenu.ParentItem)
	}
	if len(childMenu.Items) == 0 {
		t.Errorf("child /api/menu expected child items, got 0")
	}

	// 9. Choosers (all, root, revisions)
	for _, tc := range []struct {
		route string
		query string
	}{
		{"pages:api:choosers:all:chooser:list", ""},
		{"pages:api:choosers:root:chooser:list", ""},
		{"pages:api:choosers:revisions:chooser:list", fmt.Sprintf("?page-id=%d", childNode.ID())},
	} {
		u := admin.AdminSite.Reverse(tc.route) + tc.query
		_, _ = getHTML(t, u)
	}

	// 10. Pages settings (settings:site) list, add, edit
	site := &pages.Site{
		Name:    "Main Site",
		Domain:  "example.com",
		Port:    80,
		Default: false,
		Root:    rootNode,
	}
	if _, err := queries.GetQuerySet(&pages.Site{}).ExplicitSave().Create(site); err != nil {
		t.Fatalf("seed pages.Site: %v", err)
	}
	siteListURL := admin.AdminSite.Reverse("settings:site")
	_, siteListDoc := getHTML(t, siteListURL)
	if !strings.Contains(siteListDoc.Text(), "Main Site") {
		t.Errorf("settings:site list missing 'Main Site'")
	}
	verifyHTMLAssets(t, siteListURL, siteListDoc)
	_, _ = getHTML(t, admin.AdminSite.Reverse("settings:site:add"))
	_, _ = getHTML(t, admin.AdminSite.Reverse("settings:site:edit", site.ID))
}

func TestReportsAuditLogsAndTranslations(t *testing.T) {
	auditURL := admin.AdminSite.Reverse("auditlogs")
	_, auditDoc := getHTML(t, auditURL)
	verifyHTMLAssets(t, auditURL, auditDoc)

	i18nURL := django.Reverse("translations.js")
	rr := doRequest(t, http.MethodGet, i18nURL, nil, true)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET %s: expected 200 OK, got %d", i18nURL, rr.Code)
	}
	if rr.Body.Len() == 0 {
		t.Errorf("GET %s returned empty body", i18nURL)
	}

	findTranslationsScript := func(doc *goquery.Document) string {
		var found string
		doc.Find("script[src]").Each(func(_ int, s *goquery.Selection) {
			if src, ok := s.Attr("src"); ok && strings.Contains(src, "/i18n/translations.js") {
				found = src
			}
		})
		return found
	}

	parseCatalogMaps := func(t *testing.T, body string) (map[string][]string, map[string]map[string][]string) {
		t.Helper()
		extract := func(prefix string, dst any) {
			t.Helper()
			_, rest, ok := strings.Cut(strings.ReplaceAll(body, "\r\n", "\n"), prefix)
			val, _, ended := strings.Cut(rest, ") ?? {};")
			if !ok || !ended {
				t.Fatalf("missing JS catalog after %q", prefix)
			}
			var rawJSON string
			if err := json.Unmarshal([]byte(val), &rawJSON); err != nil {
				t.Fatalf("unmarshal JS string literal after %q: %v", prefix, err)
			}
			if err := json.Unmarshal([]byte(rawJSON), dst); err != nil {
				t.Fatalf("unmarshal JSON catalog after %q: %v", prefix, err)
			}
		}
		var merged map[string][]string
		var byApp map[string]map[string][]string
		extract("let _translations = JSON.parse(", &merged)
		extract("let _appTranslations = JSON.parse(", &byApp)
		return merged, byApp
	}

	fetchCatalogNL := func(t *testing.T, path string) (map[string][]string, map[string]map[string][]string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept-Language", "nl")
		rec := httptest.NewRecorder()
		django.Global.Mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s (nl): expected 200 OK, got %d (%s)", path, rec.Code, rec.Body.String())
		}
		return parseCatalogMaps(t, rec.Body.String())
	}

	// Admin home page includes signed ?apps=admin catalog (must NOT include shop-only app translations).
	_, homeDoc := getHTML(t, admin.AdminSite.Reverse("home"))
	homeSrc := findTranslationsScript(homeDoc)
	wantHomeSrc := translations.CatalogURL(t.Context(), admin.AdminSite.Name())
	if homeSrc != wantHomeSrc {
		t.Errorf("admin home translations script = %q, want %q", homeSrc, wantHomeSrc)
	}
	homeMerged, homeByApp := fetchCatalogNL(t, homeSrc)
	if _, hasShop := homeByApp["shop"]; hasShop {
		t.Errorf("admin home catalog unexpectedly included shop app translations: keys=%d", len(homeByApp["shop"]))
	}
	if _, hasShopKey := homeMerged["Choose Supplier"]; hasShopKey {
		t.Errorf("admin home catalog leaked shop-only translation 'Choose Supplier': %v", homeMerged["Choose Supplier"])
	}

	// Shop admin add/edit route resolves "shop" from AppFromContext -> signed ?apps=admin,shop,
	// returning shop's Dutch translations in both _appTranslations["shop"] and merged _translations.
	productAddURL, ok, err := admin.AdminSite.ModelURL(&products.Product{}, admin.URL_ADD)
	if err != nil || !ok {
		t.Fatalf("ModelURL(Product, URL_ADD) failed: ok=%v err=%v", ok, err)
	}
	_, shopAddDoc := getHTML(t, productAddURL)
	shopSrc := findTranslationsScript(shopAddDoc)
	wantShopSrc := translations.CatalogURL(t.Context(), admin.AdminSite.Name(), "shop")
	if shopSrc != wantShopSrc {
		t.Errorf("shop admin add translations script = %q, want %q", shopSrc, wantShopSrc)
	}
	shopMerged, shopByApp := fetchCatalogNL(t, shopSrc)
	if got := shopByApp["shop"]["Choose Supplier"]; len(got) == 0 || got[0] != "Leverancier kiezen" {
		t.Errorf("shop _appTranslations[shop]['Choose Supplier'] = %v, want [Leverancier kiezen]", got)
	}
	if got := shopMerged["Choose Supplier"]; len(got) == 0 || got[0] != "Leverancier kiezen" {
		t.Errorf("shop merged _translations['Choose Supplier'] = %v, want [Leverancier kiezen]", got)
	}

	// Unsigned / forged ?apps=admin,shop is rejected with 400.
	if rrBad := doRequest(t, http.MethodGet, i18nURL+"?apps=admin,shop", nil, false); rrBad.Code != http.StatusBadRequest {
		t.Fatalf("GET unsigned ?apps=admin,shop: expected 400, got %d", rrBad.Code)
	}
}

func TestShopAdminViews(t *testing.T) {
	// Shop app index view
	shopIndexURL := admin.AdminSite.Reverse("shop")
	_, shopIndexDoc := getHTML(t, shopIndexURL)
	verifyHTMLAssets(t, shopIndexURL, shopIndexDoc)

	// Model list views via ModelURL + Reverse
	modelsToCheck := []struct {
		name  string
		model attrs.Definer
	}{
		{"products", &products.Product{}},
		{"orders", &orders.Order{}},
		{"coupons", &coupons.Coupon{}},
		{"customers", &customers.Customer{}},
		{"categories", &categories.Category{}},
	}
	for _, tc := range modelsToCheck {
		listURL, ok, err := admin.AdminSite.ModelURL(tc.model, admin.URL_INDEX)
		if err != nil || !ok {
			t.Fatalf("ModelURL(%s, URL_INDEX) failed: ok=%v err=%v", tc.name, ok, err)
		}
		_, listDoc := getHTML(t, listURL)
		verifyHTMLAssets(t, listURL, listDoc)
	}

	// Add views for coupons, customers, categories
	for _, mdl := range []attrs.Definer{&coupons.Coupon{}, &customers.Customer{}, &categories.Category{}} {
		addURL, ok, err := admin.AdminSite.ModelURL(mdl, admin.URL_ADD)
		if err != nil || !ok {
			t.Fatalf("ModelURL(%T, URL_ADD) failed: ok=%v err=%v", mdl, ok, err)
		}
		_, addDoc := getHTML(t, addURL)
		verifyHTMLAssets(t, addURL, addDoc)
	}
}
