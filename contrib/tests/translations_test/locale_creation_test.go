//go:build test

package translations_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/panels"
	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	"github.com/Nigel2392/go-django/contrib/blocks"
	"github.com/Nigel2392/go-django/contrib/chooser"
	"github.com/Nigel2392/go-django/contrib/editor"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/reports"
	auditlogs "github.com/Nigel2392/go-django/contrib/reports/audit_logs"
	"github.com/Nigel2392/go-django/contrib/revisions"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/contrib/shop"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	shopsignals "github.com/Nigel2392/go-django/contrib/shop/core/shared/signals"
	"github.com/Nigel2392/go-django/contrib/shop/models/carts"
	"github.com/Nigel2392/go-django/contrib/shop/models/categories"
	"github.com/Nigel2392/go-django/contrib/shop/models/coupons"
	"github.com/Nigel2392/go-django/contrib/shop/models/customers"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/contrib/translations"
	"github.com/Nigel2392/go-django/contrib/treenode"
	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	"github.com/Nigel2392/go-django/queries/src/fields"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles/memory"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/PuerkitoBio/goquery"
	"github.com/biter777/countries"
	"golang.org/x/text/currency"
)

func registerChooserTemplatesForTest(t *testing.T) {
	t.Helper()
	chooserTplDir := filepath.Join("..", "..", "chooser", "assets", "templates")
	if _, err := os.Stat(chooserTplDir); err != nil {
		t.Fatalf("chooser templates dir %q not found: %v", chooserTplDir, err)
	}
	tpl.Add(tpl.Config{
		AppName: "chooser",
		FS:      os.DirFS(chooserTplDir),
	})
	treenodeTplDir := filepath.Join("..", "..", "treenode", "assets", "templates")
	if _, err := os.Stat(treenodeTplDir); err != nil {
		t.Fatalf("treenode templates dir %q not found: %v", treenodeTplDir, err)
	}
	tpl.Add(tpl.Config{
		AppName: "treenode",
		FS:      os.DirFS(treenodeTplDir),
	})
}

func parseHTMLDoc(t *testing.T, rec *httptest.ResponseRecorder) *goquery.Document {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(rec.Body.String()))
	if err != nil {
		t.Fatalf("parse HTML: %v\nBody:\n%s", err, rec.Body.String())
	}
	return doc
}

// ---------------------------------------------------------------------------
// 1. Generic Admin + Chooser Locale-Specific Model Creation
// ---------------------------------------------------------------------------

func newArticleChooserEnv(t *testing.T, translationsEnabled bool, locales []trans.Tag) *embedTestEnv {
	t.Helper()
	embedTestInitOnce.Do(func() {
		embedTestOrigFirst = tpl.Global.FirstRender()
		autherrors.RegisterHook("nonexistent-fallback")
	})

	prevPerms := permissions.Tester
	django.Global = nil
	resetTpl := func() {
		r := tpl.NewRenderer()
		tpl.Global = r
		if embedTestOrigFirst != nil {
			_, _ = r.FirstRender().Listen(context.Background(), func(ctx context.Context, _ signals.Signal[*tpl.TemplateRenderer], tr *tpl.TemplateRenderer) error {
				return embedTestOrigFirst.Send(ctx, tr)
			})
		}
	}
	resetTpl()
	if dbtype.IsLocked() {
		dbtype.TYPES.Unlock()
	}

	_, db := testdb.Open()
	permissions.Tester = embedTestPermAllowAll{}

	articleChooser := &chooser.ChooserDefinition[*embedTestArticle]{
		Model: &embedTestArticle{},
		Title: trans.S("Choose Article"),
		PreviewString: func(_ context.Context, instance *embedTestArticle) string {
			return instance.Title
		},
		ListPage: &chooser.ChooserListPage[*embedTestArticle]{
			Fields: []string{"Title", "Slug"},
		},
		CreatePage: &chooser.ChooserFormPage[*embedTestArticle]{
			CreateView: admin.ChooserFormCreateView[*embedTestArticle],
		},
	}

	adminSite := admin.NewAdmin("tstaff", "/tstaff", admin.Config{
		Dependencies: []string{"messages"},
		HomeView:     admin.HomeView,
		SearchView:   admin.SearchView,
		Authenticate: admin.ViewAuthentication{
			LoginHandler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
			},
		},
	})

	testApp := apps.NewAppConfig("embedtest")
	testApp.ModelObjects = []attrs.Definer{&embedTestArticle{}}

	regApp := apps.NewAppConfig("_article_locale_admin_reg")
	regApp.Init = func(django.Settings) error {
		return adminSite.Register(
			&admin.Application{
				Name:  "embedtest",
				Label: trans.S("Embed Test"),
			},
			admin.LegacyModelOptions[*embedTestArticle]{
				Name:        "article",
				Model:       &embedTestArticle{},
				URLBuilders: []any{articleChooser},
				ListView: admin.ListViewOptions[*embedTestArticle]{
					ViewOptions: admin.ViewOptions{
						Fields: []string{"Title", "Slug"},
					},
				},
				AddView: admin.FormViewOptions[*embedTestArticle]{
					ViewOptions: admin.ViewOptions{
						Fields: []string{"Title", "Slug"},
					},
				},
			},
		)
	}

	cfg := map[string]any{
		django.APPVAR_ALLOWED_HOSTS:       []string{"*"},
		django.APPVAR_DISABLE_NOSURF:      true,
		django.APPVAR_DEBUG:               true,
		django.APPVAR_DATABASE:            db,
		trans.APPVAR_TRANSLATIONS_ENABLED: translationsEnabled,
	}
	if len(locales) > 0 {
		cfg[trans.APPVAR_TRANSLATIONS_LOCALES] = locales
		cfg[trans.APPVAR_TRANSLATIONS_DEFAULT_LOCALE] = locales[0]
	}

	app := django.App(
		django.Configure(cfg),
		django.Apps(
			session.NewAppConfig,
			messages.NewAppConfig,
			testApp,
			regApp,
			adminSite,
		),
		django.Flag(django.FlagSkipCmds, django.FlagSkipChecks, django.FlagSkipDepsCheck),
	)

	if err := app.Initialize(); err != nil {
		t.Fatalf("App.Initialize failed: %v", err)
	}
	_ = attrs.ResetDefinitions.Send(context.Background(), nil)
	registerChooserTemplatesForTest(t)

	env := &embedTestEnv{
		t:     t,
		DB:    db,
		App:   app,
		Admin: adminSite,
		User:  &embedTestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
	}

	app.Mux.Use(authentication.AddUserMiddleware(func(*http.Request) authentication.User {
		return env.User
	}))

	var tableModels []attrs.Definer
	if translationsEnabled {
		tableModels = append(tableModels, &translations.Locale{})
	}
	tableModels = append(tableModels, &embedTestArticle{})
	tables := quest.Table(t, tableModels...)
	tables.IfNotExists = true
	tables.Create()
	if translationsEnabled {
		seedTestLocales(t, locales)
	}
	t.Cleanup(func() {
		tables.Drop()
		permissions.Tester = prevPerms
		_ = attrs.ResetDefinitions.Send(context.Background(), nil)
		django.Global = nil
		resetTpl()
		if dbtype.IsLocked() {
			dbtype.TYPES.Unlock()
		}
	})

	return env
}

func TestAdminModelLocaleSpecificCreation(t *testing.T) {
	nlBE := trans.NewTag("nl", countries.BE)
	deDE := trans.FromCountry(countries.DE)
	enUS := trans.NewTag("en", countries.US)

	t.Run("enabled creates articles per locale via admin create view and chooser", func(t *testing.T) {
		env := newArticleChooserEnv(t, true, []trans.Tag{nlBE, deDE, enUS})

		// 1. Admin list with ?__loc=DE renders locale selector and propagates __loc=DE to Add link.
		recListDE := env.get("/tstaff/apps/embedtest/article/?__loc=DE")
		if recListDE.Code != http.StatusOK {
			t.Fatalf("GET list DE -> %d: %s", recListDE.Code, recListDE.Body.String())
		}
		if !strings.Contains(recListDE.Body.String(), "translatable-mixin--locale-selector") {
			t.Fatal("expected locale selector on admin list view")
		}
		docListDE := parseHTMLDoc(t, recListDE)
		addHref, ok := docListDE.Find(`a[href^="/tstaff/apps/embedtest/article/add/"]`).Attr("href")
		if !ok {
			t.Fatalf("expected Add button on DE list; body:\n%s", recListDE.Body.String())
		}
		parsedAdd, err := url.Parse(addHref)
		if err != nil {
			t.Fatalf("parse Add href %q: %v", addHref, err)
		}
		if got := parsedAdd.Query().Get(translations.LOCALE_PARAM); got != "DE" {
			t.Fatalf("Add href %q __loc = %q, want DE", addHref, got)
		}

		// 2. POST Add with ?__loc=DE creates a German article with non-zero TranslationKey.
		recDE := env.postForm("/tstaff/apps/embedtest/article/add/?__loc=DE", url.Values{
			"Title": {"Deutscher Artikel"},
			"Slug":  {"deutscher-artikel"},
		})
		if recDE.Code != http.StatusSeeOther {
			t.Fatalf("POST add DE -> %d: %s", recDE.Code, recDE.Body.String())
		}
		deRow, err := queries.GetQuerySetWithContext(t.Context(), &embedTestArticle{}).Filter("Slug", "deutscher-artikel").Get()
		if err != nil {
			t.Fatalf("query German article: %v", err)
		}
		if deRow.Object.Locale == nil || deRow.Object.Locale.LanguageTag != deDE {
			t.Fatalf("German article Locale = %v, want %v", deRow.Object.Locale, deDE)
		}
		if attrs.IsZero(deRow.Object.TranslationKey) {
			t.Fatal("expected non-zero TranslationKey on German article")
		}

		// 3. POST Add with ?__loc=nl-BE creates a Belgian Dutch article with distinct TranslationKey.
		recNL := env.postForm("/tstaff/apps/embedtest/article/add/?__loc=nl-BE", url.Values{
			"Title": {"Nederlands Artikel"},
			"Slug":  {"nederlands-artikel"},
		})
		if recNL.Code != http.StatusSeeOther {
			t.Fatalf("POST add nl-BE -> %d: %s", recNL.Code, recNL.Body.String())
		}
		nlRow, err := queries.GetQuerySetWithContext(t.Context(), &embedTestArticle{}).Filter("Slug", "nederlands-artikel").Get()
		if err != nil {
			t.Fatalf("query Dutch article: %v", err)
		}
		if nlRow.Object.Locale == nil || nlRow.Object.Locale.LanguageTag != nlBE {
			t.Fatalf("Dutch article Locale = %v, want %v", nlRow.Object.Locale, nlBE)
		}
		if attrs.IsZero(nlRow.Object.TranslationKey) || nlRow.Object.TranslationKey == deRow.Object.TranslationKey {
			t.Fatalf("Dutch article TranslationKey = %q (DE = %q), want distinct non-zero ULID", nlRow.Object.TranslationKey, deRow.Object.TranslationKey)
		}

		// 4. POST Add without ?__loc= defaults to configured default locale (nl-BE).
		recDefault := env.postForm("/tstaff/apps/embedtest/article/add/", url.Values{
			"Title": {"Standaard Artikel"},
			"Slug":  {"standaard-artikel"},
		})
		if recDefault.Code != http.StatusSeeOther {
			t.Fatalf("POST add default -> %d: %s", recDefault.Code, recDefault.Body.String())
		}
		defRow, err := queries.GetQuerySetWithContext(t.Context(), &embedTestArticle{}).Filter("Slug", "standaard-artikel").Get()
		if err != nil {
			t.Fatalf("query default article: %v", err)
		}
		if defRow.Object.Locale == nil || defRow.Object.Locale.LanguageTag != nlBE {
			t.Fatalf("default article Locale = %v, want %v", defRow.Object.Locale, nlBE)
		}

		// 5. Partial tag (?__loc=nl) resolves to configured nl-BE and malformed tag (?__loc=bad!!!) falls back to default (nl-BE).
		recPartial := env.postForm("/tstaff/apps/embedtest/article/add/?__loc=nl", url.Values{
			"Title": {"Partial Tag Artikel"},
			"Slug":  {"partial-tag-artikel"},
		})
		if recPartial.Code != http.StatusSeeOther {
			t.Fatalf("POST add partial tag -> %d: %s", recPartial.Code, recPartial.Body.String())
		}
		partialRow, err := queries.GetQuerySetWithContext(t.Context(), &embedTestArticle{}).Filter("Slug", "partial-tag-artikel").Get()
		if err != nil {
			t.Fatalf("query partial tag article: %v", err)
		}
		if partialRow.Object.Locale == nil || partialRow.Object.Locale.LanguageTag != nlBE {
			t.Fatalf("partial tag ?__loc=nl resolved to %v, want %v", partialRow.Object.Locale, nlBE)
		}

		recMalformed := env.postForm("/tstaff/apps/embedtest/article/add/?__loc=bad!!!", url.Values{
			"Title": {"Fallback Artikel"},
			"Slug":  {"fallback-artikel"},
		})
		if recMalformed.Code != http.StatusSeeOther {
			t.Fatalf("POST add malformed -> %d: %s", recMalformed.Code, recMalformed.Body.String())
		}
		malformedRow, err := queries.GetQuerySetWithContext(t.Context(), &embedTestArticle{}).Filter("Slug", "fallback-artikel").Get()
		if err != nil {
			t.Fatalf("query fallback article: %v", err)
		}
		if malformedRow.Object.Locale == nil || malformedRow.Object.Locale.LanguageTag != nlBE {
			t.Fatalf("malformed locale fallback = %v, want %v", malformedRow.Object.Locale, nlBE)
		}

		// 6. Chooser create with ?__loc=en-US creates an English article, and chooser list filters by locale.
		recChooserCreate := env.postForm("/tstaff/apps/embedtest/article/chooser/create/?__loc=en-US", url.Values{
			"chooser_form-Title": {"English Chooser Article"},
			"chooser_form-Slug":  {"english-chooser-article"},
		})
		if recChooserCreate.Code != http.StatusOK {
			t.Fatalf("POST chooser create en-US -> %d: %s", recChooserCreate.Code, recChooserCreate.Body.String())
		}
		var createResp chooser.ChooserResponse
		if err := json.Unmarshal(recChooserCreate.Body.Bytes(), &createResp); err != nil {
			t.Fatalf("decode chooser create JSON: %v (body=%s)", err, recChooserCreate.Body.String())
		}
		if createResp.PK == nil {
			t.Fatalf("expected non-nil PK from chooser create, got %+v", createResp)
		}
		enRow, err := queries.GetQuerySetWithContext(t.Context(), &embedTestArticle{}).Filter("Slug", "english-chooser-article").Get()
		if err != nil {
			t.Fatalf("query English chooser article: %v", err)
		}
		if enRow.Object.Locale == nil || enRow.Object.Locale.LanguageTag != enUS {
			t.Fatalf("English chooser article Locale = %v, want %v", enRow.Object.Locale, enUS)
		}

		recChooserListEN := env.get("/tstaff/apps/embedtest/article/chooser/list/?__loc=en-US")
		if recChooserListEN.Code != http.StatusOK {
			t.Fatalf("GET chooser list en-US -> %d: %s", recChooserListEN.Code, recChooserListEN.Body.String())
		}
		var listResp chooser.ChooserResponse
		if err := json.Unmarshal(recChooserListEN.Body.Bytes(), &listResp); err != nil {
			t.Fatalf("decode chooser list JSON: %v", err)
		}
		if !strings.Contains(listResp.HTML, "English Chooser Article") {
			t.Fatalf("expected English Chooser Article in en-US chooser list:\n%s", listResp.HTML)
		}
		if strings.Contains(listResp.HTML, "Deutscher Artikel") || strings.Contains(listResp.HTML, "Nederlands Artikel") {
			t.Fatalf("en-US chooser list leaked other locales:\n%s", listResp.HTML)
		}

		// 7. Admin list view strictly partitions created articles by ?__loc=.
		for _, tc := range []struct {
			loc  string
			want []string
			deny []string
		}{
			{
				loc:  "DE",
				want: []string{"Deutscher Artikel"},
				deny: []string{"Nederlands Artikel", "English Chooser Article"},
			},
			{
				loc:  "nl-BE",
				want: []string{"Nederlands Artikel", "Standaard Artikel", "Partial Tag Artikel", "Fallback Artikel"},
				deny: []string{"Deutscher Artikel", "English Chooser Article"},
			},
			{
				loc:  "en-US",
				want: []string{"English Chooser Article"},
				deny: []string{"Deutscher Artikel", "Nederlands Artikel"},
			},
		} {
			rec := env.get("/tstaff/apps/embedtest/article/?__loc=" + tc.loc)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET list %s -> %d", tc.loc, rec.Code)
			}
			body := rec.Body.String()
			for _, w := range tc.want {
				if !strings.Contains(body, w) {
					t.Errorf("list ?__loc=%s missing %q", tc.loc, w)
				}
			}
			for _, d := range tc.deny {
				if strings.Contains(body, d) {
					t.Errorf("list ?__loc=%s leaked %q", tc.loc, d)
				}
			}
		}
	})

	t.Run("disabled ignores __loc and creates articles without locale columns", func(t *testing.T) {
		env := newArticleChooserEnv(t, false, []trans.Tag{nlBE, deDE})

		recPost := env.postForm("/tstaff/apps/embedtest/article/add/?__loc=DE", url.Values{
			"Title": {"Plain Article"},
			"Slug":  {"plain-article"},
		})
		if recPost.Code != http.StatusSeeOther {
			t.Fatalf("POST add disabled -> %d: %s", recPost.Code, recPost.Body.String())
		}
		row, err := queries.GetQuerySetWithContext(t.Context(), &embedTestArticle{}).Filter("Slug", "plain-article").Get()
		if err != nil {
			t.Fatalf("query plain article: %v", err)
		}
		if row.Object.Title != "Plain Article" || row.Object.Locale != nil || !attrs.IsZero(row.Object.TranslationKey) {
			t.Fatalf("unexpected plain article when disabled: %+v", row.Object)
		}

		recList := env.get("/tstaff/apps/embedtest/article/?__loc=nl-BE")
		if recList.Code != http.StatusOK {
			t.Fatalf("GET list disabled -> %d", recList.Code)
		}
		if !strings.Contains(recList.Body.String(), "Plain Article") {
			t.Fatal("expected Plain Article visible when translations disabled")
		}
		if strings.Contains(recList.Body.String(), "translatable-mixin--locale-selector") {
			t.Fatal("did not expect locale selector when translations disabled")
		}
	})
}

// ---------------------------------------------------------------------------
// 2. Real Shop Products & Categories Locale-Specific Creation
// ---------------------------------------------------------------------------

type shopLocaleTestUser struct {
	ID              uint64 `attrs:"primary"`
	Username        string
	LoggedIn        bool
	IsAdministrator bool
}

func (u *shopLocaleTestUser) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*shopLocaleTestUser](ctx, u).(*attrs.ObjectDefinitions).
		WithTableName("shop_locale_test_users")
}
func (u *shopLocaleTestUser) IsAuthenticated() bool { return u.LoggedIn }
func (u *shopLocaleTestUser) IsAdmin() bool         { return u.IsAdministrator }

type localeTestSupplierProduct struct {
	*products.Product
	SKU string
}

func (p *localeTestSupplierProduct) ProductPrice(ctx context.Context) price.Money {
	return price.Money{
		Currency: currency.EUR,
		Amount:   p.Price,
	}
}

func (p *localeTestSupplierProduct) FieldDefs(ctx context.Context) attrs.Definitions {
	if p.Product == nil {
		p.Product = &products.Product{Instance: p}
	}
	if p.Product.Image == nil {
		p.Product.Image = &mediafiles.SimpleStoredObject{Filepath: "default-locale-product.png"}
	}
	if p.Product.Editor == nil {
		p.Product.Editor = &editor.EditorJSBlockData{}
	}
	return attrs.Make[*localeTestSupplierProduct, any](ctx, p,
		fields.Embed(ctx, &p.Product, fields.EmbedOptions{
			EmbedFields: []any{
				"ID",
				"Image",
				"Title",
				"Slug",
				"Editor",
				"Category",
				"Supplier",
				"Price",
				"TaxRate",
				"DiscountPrice",
				"Ranking",
			},
		}),
		fattrs.Field(p, "SKU", &p.SKU, func() fattrs.PtrFieldConfig[*localeTestSupplierProduct, string] {
			return fattrs.PtrFieldConfig[*localeTestSupplierProduct, string]{
				Config: attrs.Config{
					Blank: false,
				},
			}
		}),
	)
}

func localeProductPanels(_ context.Context) []panels.Panel {
	return []panels.Panel{
		panels.FieldPanel("Title"),
		panels.FieldPanel("Slug"),
		panels.FieldPanel("Category"),
		panels.FieldPanel("Price"),
		panels.FieldPanel("TaxRate"),
		panels.FieldPanel("DiscountPrice"),
		panels.FieldPanel("Ranking"),
		panels.FieldPanel("SKU"),
	}
}

func TestShopProductsAndCategoriesLocaleSpecificCreation(t *testing.T) {
	nlBE := trans.NewTag("nl", countries.BE)
	deDE := trans.FromCountry(countries.DE)

	embedTestInitOnce.Do(func() {
		embedTestOrigFirst = tpl.Global.FirstRender()
		autherrors.RegisterHook("nonexistent-fallback")
	})

	prevPerms := permissions.Tester
	django.Global = nil
	if dbtype.IsLocked() {
		dbtype.TYPES.Unlock()
	}

	_, db := testdb.Open()

	mediafiles.RegisterBackend("memory", memory.NewBackend(5))
	mediafiles.SetDefault("memory")
	permissions.Tester = embedTestPermAllowAll{}

	admin.ConfigureAuthentication(admin.ViewAuthentication{
		LoginHandler: func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		},
	})

	attrs.RegisterModel(&shopLocaleTestUser{})
	contenttypes.Register(&contenttypes.ContentTypeDefinition{
		ContentObject:  &shopLocaleTestUser{},
		GetObject:      func() any { return &shopLocaleTestUser{} },
		GetLabel:       func(context.Context) string { return "Shop Locale Test User" },
		GetPluralLabel: func(context.Context) string { return "Shop Locale Test Users" },
	})

	orders.RegisterSupplier(&orders.Supplier{
		Order: 1,
		Name:  "locale_supplier",
		TextLabel: func(context.Context) string {
			return "Locale Supplier"
		},
		TextDescription: func(context.Context) string {
			return "Supplier for locale-specific product creation tests"
		},
		ProductModel: func(context.Context) products.ProductModel {
			return &localeTestSupplierProduct{}
		},
		AddPanel:  localeProductPanels,
		EditPanel: localeProductPanels,
	})

	var tables *quest.DBTables[*testing.T]
	setupApp := func() django.AppConfig {
		cfg := apps.NewDBAppConfig("shop_locale_creation_test")
		cfg.ModelObjects = []attrs.Definer{
			&shopLocaleTestUser{},
			&translations.Locale{},
			&localeTestSupplierProduct{},
		}
		cfg.Init = func(django.Settings, drivers.Database) error {
			userTbl := quest.Table(t, &shopLocaleTestUser{})
			userTbl.IfNotExists = true
			userTbl.Create()
			return nil
		}
		return cfg
	}

	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_ALLOWED_HOSTS:            []string{"*"},
			django.APPVAR_DISABLE_NOSURF:           true,
			django.APPVAR_DEBUG:                    true,
			django.APPVAR_DATABASE:                 db,
			trans.APPVAR_TRANSLATIONS_ENABLED:      true,
			trans.APPVAR_TRANSLATIONS_LOCALES:      []trans.Tag{nlBE, deDE},
			trans.APPVAR_TRANSLATIONS_DEFAULT_LOCALE: nlBE,
		}),
		django.Apps(
			session.NewAppConfig,
			messages.NewAppConfig,
			func() django.AppConfig { return admin.AdminSite },
			setupApp,
			reports.NewAppConfig,
			auditlogs.NewAppConfig,
			editor.NewAppConfig,
			blocks.NewAppConfig,
			revisions.NewAppConfig,
			shop.NewAppConfig,
		),
		django.Flag(django.FlagSkipCmds, django.FlagSkipChecks, django.FlagSkipDepsCheck),
	)

	if err := app.Initialize(); err != nil {
		t.Fatalf("App.Initialize failed: %v", err)
	}
	_ = attrs.ResetDefinitions.Send(context.Background(), nil)
	registerChooserTemplatesForTest(t)

	adminUser := &shopLocaleTestUser{ID: 1, Username: "shop_admin", LoggedIn: true, IsAdministrator: true}
	app.Mux.Use(authentication.AddUserMiddleware(func(*http.Request) authentication.User {
		return adminUser
	}))

	tables = quest.Table(t,
		&shopLocaleTestUser{},
		&translations.Locale{},
		&auditlogs.Entry{},
		&revisions.Revision{},
		&categories.Category{},
		&orders.SupplierModel{},
		&localeTestSupplierProduct{},
		&products.Product{},
		&customers.Customer{},
		&carts.Cart{},
		&carts.CartItem{},
		&coupons.Coupon{},
		&coupons.CouponProductThrough{},
		&orders.OrderState{},
		&orders.Order{},
		&orders.OrderItem{},
		&payments.ProviderAccount{},
		&payments.Payment{},
		&coupons.Redemption{},
	)
	tables.IfNotExists = true
	tables.Create()

	createdAdmin, err := queries.GetQuerySetWithContext(t.Context(), &shopLocaleTestUser{}).ExplicitSave().Create(&shopLocaleTestUser{
		Username:        "shop_admin",
		LoggedIn:        true,
		IsAdministrator: true,
	})
	if err != nil {
		t.Fatalf("seed admin user: %v", err)
	}
	adminUser.ID = createdAdmin.ID

	if err := orders.SuppliersQuery().Sync(); err != nil {
		t.Fatalf("SuppliersQuery.Sync: %v", err)
	}
	for _, tag := range []trans.Tag{nlBE, deDE} {
		if _, err := queries.GetQuerySetWithContext(t.Context(), &translations.Locale{}).ExplicitSave().Create(&translations.Locale{
			LanguageTag: tag,
		}); err != nil {
			t.Fatalf("seed Locale %s: %v", tag, err)
		}
	}

	t.Cleanup(func() {
		tables.Drop()
		permissions.Tester = prevPerms
		_ = attrs.ResetDefinitions.Send(context.Background(), nil)
		django.Global = nil
		if dbtype.IsLocked() {
			dbtype.TYPES.Unlock()
		}
	})

	doReq := func(req *http.Request) *httptest.ResponseRecorder {
		t.Helper()
		if req.RemoteAddr == "" {
			req.RemoteAddr = "127.0.0.1:12345"
		}
		rec := httptest.NewRecorder()
		app.Mux.ServeHTTP(rec, req)
		return rec
	}
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		return doReq(httptest.NewRequest(http.MethodGet, path, nil))
	}
	postForm := func(path string, values url.Values) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return doReq(req)
	}

	// =========================================================================
	// Part A: Shop Categories (root, child, mismatch rejection, chooser)
	// =========================================================================
	catAddURL, ok, err := admin.AdminSite.ModelURL(&categories.Category{}, admin.URL_ADD)
	if err != nil || !ok {
		t.Fatalf("Category ModelURL(add) = (%q, %v, %v)", catAddURL, ok, err)
	}
	catListURL, ok, err := admin.AdminSite.ModelURL(&categories.Category{}, admin.URL_INDEX)
	if err != nil || !ok {
		t.Fatalf("Category ModelURL(index) = (%q, %v, %v)", catListURL, ok, err)
	}

	// Create German & Dutch root categories via admin create view.
	recCatDE := postForm(catAddURL+"?__loc=DE", url.Values{
		"Name": {"Elektronik"},
		"Slug": {"elektronik"},
	})
	if recCatDE.Code != http.StatusSeeOther {
		t.Fatalf("POST German category -> %d: %s", recCatDE.Code, recCatDE.Body.String())
	}
	recCatNL := postForm(catAddURL+"?__loc=nl-BE", url.Values{
		"Name": {"Elektronica"},
		"Slug": {"elektronica"},
	})
	if recCatNL.Code != http.StatusSeeOther {
		t.Fatalf("POST Dutch category -> %d: %s", recCatNL.Code, recCatNL.Body.String())
	}

	catQS := treenode.NewTreeQuerySet(&categories.Category{}).WithContext(t.Context())
	deCatRow, err := catQS.Filter("Slug", "elektronik").Get()
	if err != nil {
		t.Fatalf("query German category: %v", err)
	}
	deCat := deCatRow.Object
	if deCat.Locale == nil || deCat.Locale.LanguageTag != deDE || attrs.IsZero(deCat.TranslationKey) {
		t.Fatalf("German category locale/key = (%v, %q), want (%v, non-zero)", deCat.Locale, deCat.TranslationKey, deDE)
	}

	nlCatRow, err := catQS.Filter("Slug", "elektronica").Get()
	if err != nil {
		t.Fatalf("query Dutch category: %v", err)
	}
	nlCat := nlCatRow.Object
	if nlCat.Locale == nil || nlCat.Locale.LanguageTag != nlBE || attrs.IsZero(nlCat.TranslationKey) {
		t.Fatalf("Dutch category locale/key = (%v, %q), want (%v, non-zero)", nlCat.Locale, nlCat.TranslationKey, nlBE)
	}

	// Add matching child under German category and verify mismatched locale child under Dutch category is rejected.
	deAddChildURL, ok, err := admin.AdminSite.ModelURL(&categories.Category{}, treenode.URL_ADD_CHILD, deCat.ID)
	if err != nil || !ok {
		t.Fatalf("Category ModelURL(add_child) = (%q, %v, %v)", deAddChildURL, ok, err)
	}
	recChildDE := postForm(deAddChildURL+"?__loc=DE", url.Values{
		"Name": {"Laptops DE"},
		"Slug": {"laptops-de"},
	})
	if recChildDE.Code != http.StatusSeeOther {
		t.Fatalf("POST German child category -> %d: %s", recChildDE.Code, recChildDE.Body.String())
	}
	deChildRow, err := catQS.Filter("Slug", "laptops-de").Get()
	if err != nil {
		t.Fatalf("query German child category: %v", err)
	}
	if deChildRow.Object.Locale == nil || deChildRow.Object.Locale.LanguageTag != deDE {
		t.Fatalf("German child category Locale = %v, want %v", deChildRow.Object.Locale, deDE)
	}

	nlAddChildURL, ok, err := admin.AdminSite.ModelURL(&categories.Category{}, treenode.URL_ADD_CHILD, nlCat.ID)
	if err != nil || !ok {
		t.Fatalf("Category ModelURL(add_child nl) = (%q, %v, %v)", nlAddChildURL, ok, err)
	}
	recMismatchChild := postForm(nlAddChildURL+"?__loc=DE", url.Values{
		"Name": {"Mismatch Child"},
		"Slug": {"mismatch-child"},
	})
	if recMismatchChild.Code != http.StatusOK {
		t.Fatalf("POST mismatched child category -> %d, want 200 form error", recMismatchChild.Code)
	}
	if cnt, err := catQS.Filter("Slug", "mismatch-child").Count(); err != nil || cnt != 0 {
		t.Fatalf("mismatched child should not be created (cnt=%d, err=%v)", cnt, err)
	}

	// Category chooser root list filters strictly to German root categories when ?__loc=DE is passed,
	// and drilling into parent=deCat.ID returns German children while preserving ?__loc=DE on chooser actions.
	recCatChooserDE := get(catListURL + "chooser/list/?__loc=DE")
	if recCatChooserDE.Code != http.StatusOK {
		t.Fatalf("GET category chooser list DE -> %d: %s", recCatChooserDE.Code, recCatChooserDE.Body.String())
	}
	var catChooserResp chooser.ChooserResponse
	if err := json.Unmarshal(recCatChooserDE.Body.Bytes(), &catChooserResp); err != nil {
		t.Fatalf("decode category chooser JSON: %v", err)
	}
	if !strings.Contains(catChooserResp.HTML, "Elektronik") {
		t.Fatalf("category chooser DE missing German root category:\n%s", catChooserResp.HTML)
	}
	if !strings.Contains(catChooserResp.HTML, "chooser/create/?__loc=DE") {
		t.Fatalf("category chooser DE Create link missing __loc=DE:\n%s", catChooserResp.HTML)
	}
	if strings.Contains(catChooserResp.HTML, "Elektronica") {
		t.Fatalf("category chooser DE leaked Dutch category:\n%s", catChooserResp.HTML)
	}

	recCatChooserChildDE := get(fmt.Sprintf("%schooser/list/?parent=%d&__loc=DE", catListURL, deCat.ID))
	if recCatChooserChildDE.Code != http.StatusOK {
		t.Fatalf("GET category chooser children DE -> %d: %s", recCatChooserChildDE.Code, recCatChooserChildDE.Body.String())
	}
	var catChooserChildResp chooser.ChooserResponse
	if err := json.Unmarshal(recCatChooserChildDE.Body.Bytes(), &catChooserChildResp); err != nil {
		t.Fatalf("decode category chooser child JSON: %v", err)
	}
	if !strings.Contains(catChooserChildResp.HTML, "Laptops DE") {
		t.Fatalf("category chooser children DE missing Laptops DE:\n%s", catChooserChildResp.HTML)
	}

	// =========================================================================
	// Part B: Shop Products multi-step locale-specific creation & filtering
	// =========================================================================
	prodListURL := admin.AdminSite.Reverse("shop:products")
	prodAddURL := admin.AdminSite.Reverse("shop:products:add")
	prodAddWithSupURL := admin.AdminSite.Reverse("shop:products:new_with_supplier", "locale_supplier")

	// 1. Product list with ?__loc=DE renders locale selector and puts __loc=DE on Add button.
	recProdListDE := get(prodListURL + "?__loc=DE")
	if recProdListDE.Code != http.StatusOK {
		t.Fatalf("GET product list DE -> %d: %s", recProdListDE.Code, recProdListDE.Body.String())
	}
	if !strings.Contains(recProdListDE.Body.String(), "translatable-mixin--locale-selector") {
		t.Fatal("expected locale selector on shop product list")
	}
	docProdListDE := parseHTMLDoc(t, recProdListDE)
	prodAddHref, ok := docProdListDE.Find(fmt.Sprintf(`a[href^="%s"]`, prodAddURL)).Attr("href")
	if !ok {
		t.Fatalf("expected Add product link starting with %q; body:\n%s", prodAddURL, recProdListDE.Body.String())
	}
	parsedProdAdd, err := url.Parse(prodAddHref)
	if err != nil {
		t.Fatalf("parse product Add href %q: %v", prodAddHref, err)
	}
	if got := parsedProdAdd.Query().Get(translations.LOCALE_PARAM); got != "DE" {
		t.Fatalf("product Add href %q __loc = %q, want DE", prodAddHref, got)
	}

	// 2. Supplier selection step preserves ?__loc=DE on supplier link and BackURL.
	recSupDE := get(prodAddURL + "?__loc=DE")
	if recSupDE.Code != http.StatusOK {
		t.Fatalf("GET supplier picker DE -> %d: %s", recSupDE.Code, recSupDE.Body.String())
	}
	docSupDE := parseHTMLDoc(t, recSupDE)
	supHref, ok := docSupDE.Find(fmt.Sprintf(`div.admin-list a[href^="%s"]`, prodAddWithSupURL)).Attr("href")
	if !ok {
		t.Fatalf("expected supplier link starting with %q; body:\n%s", prodAddWithSupURL, recSupDE.Body.String())
	}
	if parsedSup, err := url.Parse(supHref); err != nil || parsedSup.Query().Get(translations.LOCALE_PARAM) != "DE" {
		t.Fatalf("supplier link %q did not preserve __loc=DE (err=%v)", supHref, err)
	}
	backHrefSup, _ := docSupDE.Find(`a.button.warning`).Attr("href")
	if parsedBack, err := url.Parse(backHrefSup); err != nil || parsedBack.Query().Get(translations.LOCALE_PARAM) != "DE" {
		t.Fatalf("supplier BackURL %q did not preserve __loc=DE (err=%v)", backHrefSup, err)
	}

	// 3. GET Add Product form with ?__loc=DE preserves __loc=DE on form action (PostURL) and Cancel (BackURL).
	recAddFormDE := get(prodAddWithSupURL + "?__loc=DE")
	if recAddFormDE.Code != http.StatusOK {
		t.Fatalf("GET ViewAddProduct DE -> %d: %s", recAddFormDE.Code, recAddFormDE.Body.String())
	}
	docAddFormDE := parseHTMLDoc(t, recAddFormDE)
	formAction, _ := docAddFormDE.Find("form.admin-form").Attr("action")
	if parsedAct, err := url.Parse(formAction); err != nil || parsedAct.Query().Get(translations.LOCALE_PARAM) != "DE" {
		t.Fatalf("product add form action %q did not preserve __loc=DE (err=%v)", formAction, err)
	}
	cancelHref, _ := docAddFormDE.Find(`.form-buttons a.button.warning`).Attr("href")
	if parsedCancel, err := url.Parse(cancelHref); err != nil || parsedCancel.Query().Get(translations.LOCALE_PARAM) != "DE" {
		t.Fatalf("product add cancel BackURL %q did not preserve __loc=DE (err=%v)", cancelHref, err)
	}

	// Listen for products.Signals.Created to verify created Product locale in signal payload.
	var createdSignals []products.ProductCreatedSignal
	sigCtx, cancelSig := context.WithCancel(t.Context())
	defer cancelSig()
	if _, err := products.Signals.Created.Listen(sigCtx, func(_ context.Context, _ shopsignals.Signal[products.ProductCreatedSignal], sig products.ProductCreatedSignal) error {
		createdSignals = append(createdSignals, sig)
		return nil
	}); err != nil {
		t.Fatalf("listen products.Signals.Created: %v", err)
	}

	// 4. POST Add Product with ?__loc=DE creates German product + specific model and redirects back to ?__loc=DE.
	recCreateProdDE := postForm(prodAddWithSupURL+"?__loc=DE", url.Values{
		"Title":         {"Mechanische Tastatur"},
		"Slug":          {"mechanische-tastatur"},
		"Category":      {fmt.Sprintf("%d", deCat.ID)},
		"Price":         {"129.00"},
		"TaxRate":       {"19.00"},
		"DiscountPrice": {"109.00"},
		"Ranking":       {"4"},
		"SKU":           {"SKU-DE-KEY-01"},
	})
	if recCreateProdDE.Code != http.StatusSeeOther {
		t.Fatalf("POST German product -> %d: %s", recCreateProdDE.Code, recCreateProdDE.Body.String())
	}
	if loc := recCreateProdDE.Header().Get("Location"); loc != prodListURL+"?__loc=DE" {
		t.Fatalf("POST German product redirect = %q, want %q", loc, prodListURL+"?__loc=DE")
	}
	if len(createdSignals) != 1 {
		t.Fatalf("expected 1 Created signal after German product, got %d", len(createdSignals))
	}
	if createdSignals[0].Product.Locale == nil || createdSignals[0].Product.Locale.LanguageTag != deDE {
		t.Fatalf("Created signal Product.Locale = %v, want %v", createdSignals[0].Product.Locale, deDE)
	}

	deProdRow, err := queries.GetQuerySetWithContext(t.Context(), &products.Product{}).
		SelectRelated("Category").
		Filter("Slug", "mechanische-tastatur").
		Get()
	if err != nil {
		t.Fatalf("query German product: %v", err)
	}
	deProd := deProdRow.Object
	if deProd.Locale == nil || deProd.Locale.LanguageTag != deDE {
		t.Fatalf("DB German product Locale = %v, want %v", deProd.Locale, deDE)
	}
	if attrs.IsZero(deProd.TranslationKey) {
		t.Fatal("expected non-zero TranslationKey on German product")
	}
	if deProd.Supplier != "locale_supplier" || deProd.Category == nil || deProd.Category.ID != deCat.ID {
		t.Fatalf("unexpected German product supplier/category: supplier=%q category=%v", deProd.Supplier, deProd.Category)
	}
	deSpec, err := deProd.Specific.Specific(t.Context(), true)
	if err != nil {
		t.Fatalf("load German product specific model: %v", err)
	}
	if typed, ok := deSpec.(*localeTestSupplierProduct); !ok || typed.SKU != "SKU-DE-KEY-01" {
		t.Fatalf("German product specific = %#v, want SKU-DE-KEY-01", deSpec)
	}

	// 5. POST Add Product with ?__loc=nl-BE creates Dutch product with distinct TranslationKey and redirects to ?__loc=nl-BE.
	recCreateProdNL := postForm(prodAddWithSupURL+"?__loc=nl-BE", url.Values{
		"Title":         {"Mechanisch Toetsenbord"},
		"Slug":          {"mechanisch-toetsenbord"},
		"Category":      {fmt.Sprintf("%d", nlCat.ID)},
		"Price":         {"129.00"},
		"TaxRate":       {"21.00"},
		"DiscountPrice": {"119.00"},
		"Ranking":       {"5"},
		"SKU":           {"SKU-NL-KEY-01"},
	})
	if recCreateProdNL.Code != http.StatusSeeOther {
		t.Fatalf("POST Dutch product -> %d: %s", recCreateProdNL.Code, recCreateProdNL.Body.String())
	}
	if loc := recCreateProdNL.Header().Get("Location"); loc != prodListURL+"?__loc=nl-BE" {
		t.Fatalf("POST Dutch product redirect = %q, want %q", loc, prodListURL+"?__loc=nl-BE")
	}
	nlProdRow, err := queries.GetQuerySetWithContext(t.Context(), &products.Product{}).
		Filter("Slug", "mechanisch-toetsenbord").
		Get()
	if err != nil {
		t.Fatalf("query Dutch product: %v", err)
	}
	if nlProdRow.Object.Locale == nil || nlProdRow.Object.Locale.LanguageTag != nlBE {
		t.Fatalf("DB Dutch product Locale = %v, want %v", nlProdRow.Object.Locale, nlBE)
	}
	if attrs.IsZero(nlProdRow.Object.TranslationKey) || nlProdRow.Object.TranslationKey == deProd.TranslationKey {
		t.Fatalf("Dutch product TranslationKey = %q (DE = %q), want distinct non-zero ULID", nlProdRow.Object.TranslationKey, deProd.TranslationKey)
	}

	// 6. POST Add Product without ?__loc= falls back to configured default locale (nl-BE).
	recCreateProdDefault := postForm(prodAddWithSupURL, url.Values{
		"Title":         {"Standaard Muis"},
		"Slug":          {"standaard-muis"},
		"Category":      {fmt.Sprintf("%d", nlCat.ID)},
		"Price":         {"49.95"},
		"TaxRate":       {"21.00"},
		"DiscountPrice": {"0.00"},
		"Ranking":       {"2"},
		"SKU":           {"SKU-NL-MOU-01"},
	})
	if recCreateProdDefault.Code != http.StatusSeeOther {
		t.Fatalf("POST default-locale product -> %d: %s", recCreateProdDefault.Code, recCreateProdDefault.Body.String())
	}
	defProdRow, err := queries.GetQuerySetWithContext(t.Context(), &products.Product{}).
		Filter("Slug", "standaard-muis").
		Get()
	if err != nil {
		t.Fatalf("query default-locale product: %v", err)
	}
	if defProdRow.Object.Locale == nil || defProdRow.Object.Locale.LanguageTag != nlBE {
		t.Fatalf("default-locale product Locale = %v, want %v", defProdRow.Object.Locale, nlBE)
	}

	// 7. Product list partitions products strictly by ?__loc= and preserves ?__loc= on row edit links.
	recListAfterDE := get(prodListURL + "?__loc=DE")
	if recListAfterDE.Code != http.StatusOK {
		t.Fatalf("GET product list DE after create -> %d", recListAfterDE.Code)
	}
	if !strings.Contains(recListAfterDE.Body.String(), "Mechanische Tastatur") ||
		strings.Contains(recListAfterDE.Body.String(), "Mechanisch Toetsenbord") ||
		strings.Contains(recListAfterDE.Body.String(), "Standaard Muis") {
		t.Fatalf("product list DE should contain only Mechanische Tastatur:\n%s", recListAfterDE.Body.String())
	}
	editProdDEURL := admin.AdminSite.Reverse("shop:products:edit", deProd.ID.String())
	docListAfterDE := parseHTMLDoc(t, recListAfterDE)
	if docListAfterDE.Find(fmt.Sprintf(`a[href="%s?__loc=DE"]`, editProdDEURL)).Length() == 0 {
		t.Fatalf("expected German product edit link %q with __loc=DE preserved", editProdDEURL+"?__loc=DE")
	}

	recListAfterNL := get(prodListURL + "?__loc=nl-BE")
	if recListAfterNL.Code != http.StatusOK {
		t.Fatalf("GET product list nl-BE after create -> %d", recListAfterNL.Code)
	}
	if !strings.Contains(recListAfterNL.Body.String(), "Mechanisch Toetsenbord") ||
		!strings.Contains(recListAfterNL.Body.String(), "Standaard Muis") ||
		strings.Contains(recListAfterNL.Body.String(), "Mechanische Tastatur") {
		t.Fatalf("product list nl-BE should contain only Dutch products:\n%s", recListAfterNL.Body.String())
	}

	// 8. Product chooser list filters strictly by ?__loc=DE.
	recProdChooserDE := get(prodListURL + "chooser/list/?__loc=DE")
	if recProdChooserDE.Code != http.StatusOK {
		t.Fatalf("GET product chooser list DE -> %d: %s", recProdChooserDE.Code, recProdChooserDE.Body.String())
	}
	var prodChooserResp chooser.ChooserResponse
	if err := json.Unmarshal(recProdChooserDE.Body.Bytes(), &prodChooserResp); err != nil {
		t.Fatalf("decode product chooser JSON: %v", err)
	}
	if !strings.Contains(prodChooserResp.HTML, "Mechanische Tastatur") {
		t.Fatalf("product chooser DE missing Mechanische Tastatur:\n%s", prodChooserResp.HTML)
	}
	if strings.Contains(prodChooserResp.HTML, "Mechanisch Toetsenbord") || strings.Contains(prodChooserResp.HTML, "Standaard Muis") {
		t.Fatalf("product chooser DE leaked Dutch products:\n%s", prodChooserResp.HTML)
	}

	// 9. Editing the German product without ?__loc= extracts __loc=DE from the persisted instance and preserves Locale & TranslationKey.
	recEditGetDE := get(editProdDEURL)
	if recEditGetDE.Code != http.StatusOK {
		t.Fatalf("GET edit German product -> %d: %s", recEditGetDE.Code, recEditGetDE.Body.String())
	}
	docEditDE := parseHTMLDoc(t, recEditGetDE)
	editAction, _ := docEditDE.Find("form.admin-form").Attr("action")
	if parsedEditAct, err := url.Parse(editAction); err != nil || parsedEditAct.Query().Get(translations.LOCALE_PARAM) != "DE" {
		t.Fatalf("edit German product form action %q did not carry __loc=DE from persisted model (err=%v)", editAction, err)
	}

	origKey := deProd.TranslationKey
	recEditPostDE := postForm(editProdDEURL, url.Values{
		"Title":         {"Mechanische Tastatur Pro"},
		"Slug":          {"mechanische-tastatur"},
		"Category":      {fmt.Sprintf("%d", deCat.ID)},
		"Price":         {"149.00"},
		"TaxRate":       {"19.00"},
		"DiscountPrice": {"129.00"},
		"Ranking":       {"4"},
		"SKU":           {"SKU-DE-KEY-PRO"},
	})
	if recEditPostDE.Code != http.StatusSeeOther {
		t.Fatalf("POST edit German product -> %d: %s", recEditPostDE.Code, recEditPostDE.Body.String())
	}
	if loc := recEditPostDE.Header().Get("Location"); loc != prodListURL+"?__loc=DE" {
		t.Fatalf("POST edit German product redirect = %q, want %q", loc, prodListURL+"?__loc=DE")
	}

	updatedDE, err := queries.GetQuerySetWithContext(t.Context(), &products.Product{}).
		Filter("ID", deProd.ID).
		Get()
	if err != nil {
		t.Fatalf("reload edited German product: %v", err)
	}
	if updatedDE.Object.Title != "Mechanische Tastatur Pro" ||
		updatedDE.Object.Locale == nil || updatedDE.Object.Locale.LanguageTag != deDE ||
		updatedDE.Object.TranslationKey != origKey {
		t.Fatalf("edited German product changed locale/key unexpectedly: title=%q locale=%v key=%q (want %q)",
			updatedDE.Object.Title, updatedDE.Object.Locale, updatedDE.Object.TranslationKey, origKey)
	}
}
