//go:build test
// +build test

package adminsite_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/shop/models/categories"
	"github.com/Nigel2392/go-django/contrib/translations"
	"github.com/Nigel2392/go-django/contrib/treenode"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/trans"
)

// TestCategoryViewsLocaleRepro reproduces the commerce locale setup
// (default=nl, locales=[nl, en, BE, fr, de] + TranslatorMiddleware) and
// exercises every category view path for adding roots and children across locales.
func TestCategoryViewsLocaleRepro(t *testing.T) {
	commerceLocales := []trans.Tag{
		trans.Dutch,
		trans.English,
		trans.CountryBelgium,
		trans.French,
		trans.German,
	}

	setupCommerceEnv := func(t *testing.T) *categoryTestEnv {
		t.Helper()
		env := newCategoryTestEnv(
			t,
			&testCategoryUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
			newTestPermTester(true),
		)
		env.App.Settings.Set(trans.APPVAR_TRANSLATIONS_LOCALES, commerceLocales)
		env.App.Settings.Set(trans.APPVAR_TRANSLATIONS_DEFAULT_LOCALE, trans.Dutch.String())
		env.App.Mux.Use(translations.TranslatorMiddleware())
		return env
	}

	doWithLang := func(env *categoryTestEnv, method, path, acceptLang string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		var req *http.Request
		if form != nil {
			req = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		} else {
			req = httptest.NewRequest(method, path, nil)
		}
		if acceptLang != "" {
			req.Header.Set("Accept-Language", acceptLang)
		}
		return env.do(req)
	}

	// Repro 1: Clean tree with en & de roots (same Name "TEST"), Accept-Language: en-US.
	// Verify every link on /category/?__loc=en points strictly to the en root, and
	// adding children via the rendered links lands under the en root (NEVER under de).
	t.Run("eng locale page links and child creation stay under eng root", func(t *testing.T) {
		env := setupCommerceEnv(t)
		qs := categoryQS(t)

		deRoot := &categories.Category{
			Name: "TEST",
			Slug: "TEST",
			TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
				Locale: &translations.Locale{LanguageTag: trans.German},
			},
		}
		nlRoot := &categories.Category{
			Name: "DUTCH",
			Slug: "dutch",
			TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
				Locale: &translations.Locale{LanguageTag: trans.Dutch},
			},
		}
		enRoot := &categories.Category{
			Name: "TEST",
			Slug: "test",
			TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
				Locale: &translations.Locale{LanguageTag: trans.English},
			},
		}
		if err := qs.AddRoots(deRoot, nlRoot, enRoot); err != nil {
			t.Fatalf("AddRoots: %v", err)
		}

		// Open English root list page with Accept-Language: en-US.
		recEN := doWithLang(env, http.MethodGet, "/staff/apps/shop/category/?__loc=en", "en-US,en;q=0.9", nil)
		if recEN.Code != http.StatusOK {
			t.Fatalf("GET en root list -> %d: %s", recEN.Code, recEN.Body.String())
		}
		docEN := env.parseHTML(recEN)

		if rows := docEN.Find("table tbody tr").Length(); rows != 1 {
			t.Fatalf("expected 1 en root row, got %d\n%s", rows, recEN.Body.String())
		}

		// Verify title link & row "Add Child" action point to enRoot.ID (NOT deRoot.ID).
		addChildHref, ok := docEN.Find(fmt.Sprintf(`a[href^="/staff/apps/shop/category/add/%d/"]`, enRoot.ID)).Attr("href")
		if !ok {
			t.Fatalf("expected Add Child link for enRoot (%d); body:\n%s", enRoot.ID, recEN.Body.String())
		}
		if docEN.Find(fmt.Sprintf(`a[href*="/%d/"]`, deRoot.ID)).Length() != 0 {
			t.Fatalf("en root list leaked links to deRoot (%d)", deRoot.ID)
		}

		// Follow the exact rendered Add Child link from the en root list!
		recAddChild := doWithLang(env, http.MethodPost, addChildHref, "en-US,en;q=0.9", url.Values{
			"Name": {"settings:edit"},
			"Slug": {"settingsedit"},
		})
		if recAddChild.Code != http.StatusSeeOther {
			t.Fatalf("POST %s -> %d: %s", addChildHref, recAddChild.Code, recAddChild.Body.String())
		}

		// Check where the redirect lands: does _next preserve ?__loc=en?
		redirLoc := recAddChild.Header().Get("Location")
		t.Logf("Add Child href = %q -> POST redirect Location = %q", addChildHref, redirLoc)

		childRow, err := qs.Filter("Slug", "settingsedit").Get()
		if err != nil {
			t.Fatalf("fetch created child: %v", err)
		}
		if !strings.HasPrefix(childRow.Object.Path, enRoot.Path) {
			t.Fatalf("child path = %q, want prefix %q (enRoot), got under deRoot %q!", childRow.Object.Path, enRoot.Path, deRoot.Path)
		}
		if childRow.Object.Depth != 1 || childRow.Object.Locale == nil || childRow.Object.Locale.LanguageTag != trans.English {
			t.Fatalf("child depth/locale = (%d, %v), want (1, en)", childRow.Object.Depth, childRow.Object.Locale)
		}

		// Check if redirect dropped __loc=en!
		parsedRedir, err := url.Parse(redirLoc)
		if err != nil {
			t.Fatalf("parse redirect %q: %v", redirLoc, err)
		}
		if gotLoc := parsedRedir.Query().Get(translations.LOCALE_PARAM); gotLoc != "en" {
			t.Errorf("BUG: Add Child row action _next dropped __loc=en; redirected to %q instead of keeping ?__loc=en", redirLoc)
		}
	})

	// Repro 2: Exact database shape reported by the user where row 3 (path 001002, depth 1)
	// already has locale=en underneath German root row 1 (path 001, depth 0, locale=de).
	t.Run("corrupted en child under de root allows adding depth-2 en descendants under de tree and leaks across views", func(t *testing.T) {
		env := setupCommerceEnv(t)
		qs := categoryQS(t)

		// Seed rows mirroring the reported DB table:
		// 1: 001 (depth 0, de) "TEST"
		// 2: 001001 (depth 1, de) "TESSST"
		// 3: 001002 (depth 1, en) "TEST" (mismatched locale under de root 1!)
		// 13: 002 (depth 0, en) "TEST"
		deRoot := &categories.Category{
			Name: "TEST",
			Slug: "TEST",
			TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
				Locale: &translations.Locale{LanguageTag: trans.German},
			},
		}
		enRoot := &categories.Category{
			Name: "TEST",
			Slug: "test",
			TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
				Locale: &translations.Locale{LanguageTag: trans.English},
			},
		}
		if err := qs.AddRoots(deRoot, enRoot); err != nil {
			t.Fatalf("AddRoots: %v", err)
		}
		deChild := &categories.Category{
			Name: "TESSST",
			Slug: "TESEEEEE",
			TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
				Locale: &translations.Locale{LanguageTag: trans.German},
			},
		}
		if err := deRoot.AddChild(t.Context(), deChild); err != nil {
			t.Fatalf("AddChild deChild: %v", err)
		}
		// Simulate legacy row 3 (path 001002, depth 1, locale=en) under deRoot (path 001, locale=de).
		corruptChild := &categories.Category{
			Name: "TEST",
			Slug: "test12312312",
			TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
				Locale: &translations.Locale{LanguageTag: trans.German},
			},
		}
		if err := deRoot.AddChild(t.Context(), corruptChild); err != nil {
			t.Fatalf("AddChild corruptChild: %v", err)
		}
		if _, err := queries.GetQuerySetWithContext(t.Context(), &categories.Category{}).
			Select("Locale").
			Filter("ID", corruptChild.ID).
			ExplicitSave().
			Update(&categories.Category{
				TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
					Locale: &translations.Locale{LanguageTag: trans.English},
				},
			}); err != nil {
			t.Fatalf("force corruptChild locale=en: %v", err)
		}

		// 1. Check /category/?__loc=en: should only show enRoot, NOT corruptChild.
		recRootEN := doWithLang(env, http.MethodGet, "/staff/apps/shop/category/?__loc=en", "en-US", nil)
		if recRootEN.Code != http.StatusOK {
			t.Fatalf("GET root en -> %d", recRootEN.Code)
		}
		docRootEN := env.parseHTML(recRootEN)
		if rows := docRootEN.Find("table tbody tr").Length(); rows != 1 {
			t.Fatalf("GET /category/?__loc=en rows = %d, want 1", rows)
		}
		if docRootEN.Find(fmt.Sprintf(`a[href*="/%d/"]`, corruptChild.ID)).Length() != 0 {
			t.Fatal("depth-1 corruptChild appeared on root list")
		}

		// 2. Check /category/menu/?__loc=en: should only show enRoot, NOT corruptChild.
		recMenuEN := doWithLang(env, http.MethodGet, "/staff/apps/shop/category/menu/?__loc=en", "en-US", nil)
		if recMenuEN.Code != http.StatusOK {
			t.Fatalf("GET menu en -> %d", recMenuEN.Code)
		}
		var menuEN struct {
			Items []struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			} `json:"items"`
		}
		if err := json.Unmarshal(recMenuEN.Body.Bytes(), &menuEN); err != nil {
			t.Fatalf("decode menu en: %v", err)
		}
		if len(menuEN.Items) != 1 || menuEN.Items[0].ID != fmt.Sprintf("%d", enRoot.ID) {
			t.Fatalf("menu ?__loc=en items = %+v, want only enRoot (%d)", menuEN.Items, enRoot.ID)
		}

		// 3. Open German root children view (/category/{deRoot.ID}/):
		// corruptChild (en) appears under German root 1, and its row Add Child link carries ?__loc=de!
		recDEChildren := doWithLang(env, http.MethodGet, fmt.Sprintf("/staff/apps/shop/category/%d/", deRoot.ID), "en-US", nil)
		if recDEChildren.Code != http.StatusOK {
			t.Fatalf("GET deRoot children -> %d", recDEChildren.Code)
		}
		docDEChildren := env.parseHTML(recDEChildren)
		t.Logf("deRoot children rows = %d", docDEChildren.Find("table tbody tr").Length())
		if href, ok := docDEChildren.Find(fmt.Sprintf(`a[href^="/staff/apps/shop/category/add/%d/"]`, corruptChild.ID)).Attr("href"); ok {
			t.Logf("corruptChild row Add Child href on deRoot page = %q", href)
		}

		// 4. Open corruptChild children view (/category/{corruptChild.ID}/):
		// Even though its root ancestor (deRoot) is German, its header Add Child link has ?__loc=en
		// and its Root Categories breadcrumb links to /category/?__loc=en!
		recCorruptChildren := doWithLang(env, http.MethodGet, fmt.Sprintf("/staff/apps/shop/category/%d/", corruptChild.ID), "en-US", nil)
		if recCorruptChildren.Code != http.StatusOK {
			t.Fatalf("GET corruptChild children -> %d", recCorruptChildren.Code)
		}
		docCorrupt := env.parseHTML(recCorruptChildren)
		corruptAddHref, _ := docCorrupt.Find(fmt.Sprintf(`.page-actions a[href^="/staff/apps/shop/category/add/%d/"]`, corruptChild.ID)).Attr("href")
		t.Logf("corruptChild header Add Child href = %q", corruptAddHref)

		// Submitting Add Child under corruptChild (mirroring row 14) must be rejected
		// because the tree root (001) is German while corruptChild is English.
		recRow14 := doWithLang(env, http.MethodPost, corruptAddHref, "en-US", url.Values{
			"Name": {"settings:edit"},
			"Slug": {"settingsedit"},
		})
		t.Logf("POST %s (under corrupt en child of de root) -> status %d", corruptAddHref, recRow14.Code)
		if recRow14.Code == http.StatusSeeOther {
			row14, err := qs.Filter("Slug", "settingsedit").Get()
			if err != nil {
				t.Fatalf("query row14: %v", err)
			}
			t.Errorf("BUG: created row14 (path=%q, depth=%d, locale=%v) with locale=en under German root (path=%q, locale=%v)",
				row14.Object.Path, row14.Object.Depth, row14.Object.Locale, deRoot.Path, deRoot.Locale)
		}
		if cnt, err := qs.Filter("Slug", "settingsedit").Count(); err != nil {
			t.Fatalf("count settingsedit: %v", err)
		} else if cnt != 0 {
			t.Fatalf("expected 0 persisted settingsedit rows after root-locale mismatch rejection, got %d", cnt)
		}
	})

	// Repro 3: Adding a child under a German node WITHOUT ?__loc= when Accept-Language is en-US
	// (TranslatorMiddleware puts "en" into request context).
	t.Run("adding child under de root without __loc query while Accept-Language is en must stay de", func(t *testing.T) {
		env := setupCommerceEnv(t)
		qs := categoryQS(t)

		deRoot := &categories.Category{
			Name: "TEST DE",
			Slug: "test-de",
			TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
				Locale: &translations.Locale{LanguageTag: trans.German},
			},
		}
		if err := qs.AddRoot(deRoot); err != nil {
			t.Fatalf("AddRoot: %v", err)
		}

		// POST /add/{deRoot.ID}/ WITHOUT ?__loc=, with Accept-Language: en-US.
		rec := doWithLang(env, http.MethodPost, fmt.Sprintf("/staff/apps/shop/category/add/%d/", deRoot.ID), "en-US,en;q=0.9", url.Values{
			"Name": {"Child Under DE"},
			"Slug": {"child-under-de"},
		})
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("POST add child under de -> %d: %s", rec.Code, rec.Body.String())
		}
		child, err := qs.Filter("Slug", "child-under-de").Get()
		if err != nil {
			t.Fatalf("fetch child: %v", err)
		}
		if child.Object.Locale == nil || child.Object.Locale.LanguageTag != trans.German {
			t.Fatalf("child under de root got locale %v, want de", child.Object.Locale)
		}
	})

	// Repro 4: TreeNodeListView without ?__loc= in URL when Accept-Language is de vs default nl:
	// Header "Add Root" link & row "Add Child" link should preserve the active locale,
	// and clicking CategoryChooser "Create new" under a parent should create under that parent (or honor locale).
	t.Run("root list without __loc query propagates active locale and chooser create honors parent", func(t *testing.T) {
		env := setupCommerceEnv(t)
		qs := categoryQS(t)

		deRoot := &categories.Category{
			Name: "DE Root",
			Slug: "de-root",
			TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
				Locale: &translations.Locale{LanguageTag: trans.German},
			},
		}
		enRoot := &categories.Category{
			Name: "EN Root",
			Slug: "en-root",
			TranslatableMixin: translations.TranslatableMixin[*categories.Category]{
				Locale: &translations.Locale{LanguageTag: trans.English},
			},
		}
		if err := qs.AddRoots(deRoot, enRoot); err != nil {
			t.Fatalf("AddRoots: %v", err)
		}

		// Browse /category/?__loc=de -> click into deRoot -> verify BackURL / breadcrumbs / redirect keep de.
		recChildren := doWithLang(env, http.MethodGet, fmt.Sprintf("/staff/apps/shop/category/%d/?__loc=en", deRoot.ID), "en-US", nil)
		if recChildren.Code != http.StatusOK {
			t.Fatalf("GET deRoot children with ?__loc=en -> %d", recChildren.Code)
		}
		doc := env.parseHTML(recChildren)
		addChildHref, ok := doc.Find(fmt.Sprintf(`.page-actions a[href^="/staff/apps/shop/category/add/%d/"]`, deRoot.ID)).Attr("href")
		if !ok {
			t.Fatal("missing Add Child header action on deRoot children view")
		}
		parsed, err := url.Parse(addChildHref)
		if err != nil {
			t.Fatalf("parse %q: %v", addChildHref, err)
		}
		if got := parsed.Query().Get(translations.LOCALE_PARAM); got != "de" {
			t.Errorf("Add Child on deRoot page with ?__loc=en had __loc=%q, want de", got)
		}

		// Verify TreeNodeQuerySet AddChild from non-zero-depth node (depth 1 -> depth 2) stays under that node and locale.
		deLvl1 := &categories.Category{Name: "DE L1", Slug: "de-l1"}
		if err := deRoot.AddChild(t.Context(), deLvl1); err != nil {
			t.Fatalf("AddChild L1: %v", err)
		}
		recAddL2 := doWithLang(env, http.MethodPost, fmt.Sprintf("/staff/apps/shop/category/add/%d/?__loc=de", deLvl1.ID), "en-US", url.Values{
			"Name": {"DE L2"},
			"Slug": {"de-l2"},
		})
		if recAddL2.Code != http.StatusSeeOther {
			t.Fatalf("POST DE L2 -> %d: %s", recAddL2.Code, recAddL2.Body.String())
		}
		deL2Row, err := qs.Filter("Slug", "de-l2").Get()
		if err != nil {
			t.Fatalf("query de-l2: %v", err)
		}
		if deL2Row.Object.Depth != 2 || !strings.HasPrefix(deL2Row.Object.Path, deLvl1.Path) || deL2Row.Object.Locale.LanguageTag != trans.German {
			t.Fatalf("DE L2 = (path=%q depth=%d locale=%v), want prefix %q depth 2 locale de",
				deL2Row.Object.Path, deL2Row.Object.Depth, deL2Row.Object.Locale, deLvl1.Path)
		}

		// Check if CategoryChooser create with ?parent=<deRoot.ID>&__loc=de creates a child or a root!
		registerChooserTemplatesForRepro(t)
		recChooser := doWithLang(env, http.MethodPost, fmt.Sprintf("/staff/apps/shop/category/chooser/create/?__loc=de&parent=%d", deRoot.ID), "en-US", url.Values{
			"chooser_form-Name": {"Chooser Child"},
			"chooser_form-Slug": {"chooser-child"},
		})
		if recChooser.Code != http.StatusOK {
			t.Fatalf("POST chooser create with parent -> %d: %s", recChooser.Code, recChooser.Body.String())
		}
		chooserRow, err := qs.Filter("Slug", "chooser-child").Get()
		if err != nil {
			t.Fatalf("query chooser-child: %v", err)
		}
		t.Logf("Chooser create with ?parent=%d&__loc=de created: path=%q depth=%d locale=%v",
			deRoot.ID, chooserRow.Object.Path, chooserRow.Object.Depth, chooserRow.Object.Locale)
		if chooserRow.Object.Depth != 1 || !strings.HasPrefix(chooserRow.Object.Path, deRoot.Path) {
			t.Errorf("BUG: CategoryChooser Create new with ?parent=%d created a ROOT (path=%q depth=%d) instead of a child of %d (%q)",
				deRoot.ID, chooserRow.Object.Path, chooserRow.Object.Depth, deRoot.ID, deRoot.Path)
		}

		// CategoryChooser create with mismatched ?__loc=en under German parent must fail cleanly with 0 rows created.
		recMismatch := doWithLang(env, http.MethodPost, fmt.Sprintf("/staff/apps/shop/category/chooser/create/?__loc=en&parent=%d", deRoot.ID), "en-US", url.Values{
			"chooser_form-Name": {"Wrong Locale Child"},
			"chooser_form-Slug": {"wrong-locale-child"},
		})
		if recMismatch.Code != http.StatusOK {
			t.Fatalf("POST chooser create mismatch -> %d: %s", recMismatch.Code, recMismatch.Body.String())
		}
		if cnt, err := qs.Filter("Slug", "wrong-locale-child").Count(); err != nil {
			t.Fatalf("count wrong-locale-child: %v", err)
		} else if cnt != 0 {
			t.Fatalf("expected 0 wrong-locale-child rows, got %d", cnt)
		}

		// CategoryChooser create with a non-existent ?parent= returns 404.
		recMissingParent := doWithLang(env, http.MethodPost, "/staff/apps/shop/category/chooser/create/?__loc=de&parent=999999", "en-US", url.Values{
			"chooser_form-Name": {"Ghost Child"},
			"chooser_form-Slug": {"ghost-child"},
		})
		if recMissingParent.Code != http.StatusNotFound {
			t.Fatalf("POST chooser create missing parent -> %d, want 404", recMissingParent.Code)
		}

		// CategoryChooser create without ?parent= still creates a depth-0 root in the requested locale.
		recChooserRoot := doWithLang(env, http.MethodPost, "/staff/apps/shop/category/chooser/create/?__loc=de", "en-US", url.Values{
			"chooser_form-Name": {"Chooser Root DE"},
			"chooser_form-Slug": {"chooser-root-de"},
		})
		if recChooserRoot.Code != http.StatusOK {
			t.Fatalf("POST chooser create root -> %d: %s", recChooserRoot.Code, recChooserRoot.Body.String())
		}
		chooserRootRow, err := qs.Filter("Slug", "chooser-root-de").Get()
		if err != nil {
			t.Fatalf("query chooser-root-de: %v", err)
		}
		if chooserRootRow.Object.Depth != 0 || chooserRootRow.Object.Locale == nil || chooserRootRow.Object.Locale.LanguageTag != trans.German {
			t.Fatalf("chooser root = (path=%q depth=%d locale=%v), want depth 0 locale de",
				chooserRootRow.Object.Path, chooserRootRow.Object.Depth, chooserRootRow.Object.Locale)
		}

		// Unused reference guard
		_ = treenode.URL_CHILDREN
	})
}

func registerChooserTemplatesForRepro(t *testing.T) {
	t.Helper()
	// Already imported os/filepath/tpl in admin_category_test.go; reuse via inline helper.
	registerCategoryChooserTemplates(t)
}
