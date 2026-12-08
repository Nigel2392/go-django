//go:build test
// +build test

package admin

import (
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin/searches"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/PuerkitoBio/goquery"
)

type testPageComponent struct {
	html     template.HTML
	ordering int
	med      media.Media
}

func (c *testPageComponent) HTML() template.HTML { return c.html }
func (c *testPageComponent) Ordering() int       { return c.ordering }
func (c *testPageComponent) Media() media.Media  { return c.med }

func assertNoAdminURLLeaks(t *testing.T, body string) {
	t.Helper()
	leaks := []string{
		`href="/admin/`,
		`action="/admin/`,
		"admin_sidebar_collapsed",
		"admin.header",
		"admin:",
	}
	for _, leak := range leaks {
		if strings.Contains(body, leak) {
			t.Errorf("unexpected root admin leak %q in rendered HTML:\n%s", leak, body)
		}
	}
}

func TestHomeViewRenderingAndCustomBaseURL(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	var env *testEnv
	var itemModel Model
	env = newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "alice", LoggedIn: true, IsAdministrator: true}),
		withPermissions(newMockPermissionTester(true)),
		withAdminApp(&Application{
			Name:            "testapp",
			Label:           trans.S("Test Application"),
			Description:     trans.S("App for testing"),
			EnableIndexView: true,
		},
			newTestSearchableListModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminListView[*TestItem]{
					FieldsView: FieldsView{Fields: []string{"ID", "Name"}},
				},
				func(r *http.Request, a *Admin, m Model) *searches.SearchOptions {
					return defaultTestSearchOptions(a, m, []string{"ID", "Name"}, searches.NewSearchField("Name__icontains"))
				},
			),
		),
	)

	// Verify model was bound cleanly.
	itemModel = env.Admin.FindDefinition(&TestItem{})
	if itemModel == nil {
		t.Fatal("expected TestItem model to be registered")
	}

	// Register home hooks before requesting HomeView.
	HOOK_HOME_BREADCRUMBS.RegisterHook(0, func(r *http.Request, a *Admin, crumbs []BreadCrumb) []BreadCrumb {
		return append(crumbs,
			BreadCrumb{Title: "Portal", URL: a.Reverse("home")},
			BreadCrumb{Title: "Dashboard"},
		)
	})
	HOOK_HOME_ACTIONS.RegisterHook(0, func(r *http.Request, a *Admin, actions []Action) []Action {
		return append(actions, Action{
			Icon:  "icon-link",
			Title: "Quick Search",
			URL:   a.Reverse("search"),
		})
	})
	HOOK_HOME_COMPONENTS.RegisterHook(0, func(r *http.Request, a *Admin) AdminPageComponent {
		m := media.NewMedia()
		m.AddCSS(media.CSS("data:text/css,"))
		return &testPageComponent{
			ordering: 10,
			html:     `<div class="custom-home-widget" data-widget="second">Second Widget</div>`,
			med:      m,
		}
	})
	HOOK_HOME_COMPONENTS.RegisterHook(0, func(r *http.Request, a *Admin) AdminPageComponent {
		return &testPageComponent{
			ordering: 1,
			html:     `<div class="custom-home-widget" data-widget="first">First Widget</div>`,
		}
	})

	rec := env.Get(baseURL + "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from HomeView, got %d: %s", rec.Code, rec.Body.String())
	}

	body := rec.Body.String()
	assertNoAdminURLLeaks(t, body)

	doc := env.ParseHTML(rec)

	// <title> check
	titleText := strings.TrimSpace(doc.Find("title").Text())
	if !strings.Contains(titleText, "Home") || !strings.Contains(titleText, "Adminsite") {
		t.Errorf("unexpected <title> %q", titleText)
	}

	// Static CSS / JS / Home logo checks
	if doc.Find(`link[rel="stylesheet"][href*="admin/css/home.css"]`).Length() == 0 {
		t.Error("expected admin/css/home.css stylesheet link")
	}
	if doc.Find(`img.homepage-logo[src*="admin/images/home_logo.png"]`).Length() == 0 {
		t.Error("expected admin/images/home_logo.png image")
	}
	if doc.Find(`script[src*="admin/js/index.js"]`).Length() == 0 {
		t.Error("expected admin/js/index.js script")
	}
	if doc.Find(`script[src*="admin/js/messages.js"]`).Length() == 0 {
		t.Error("expected admin/js/messages.js script")
	}

	// Sidebar logo href == <baseUrl>/
	logoHref, exists := doc.Find(`a#sidebar-logo`).Attr("href")
	if !exists || logoHref != baseURL+"/" {
		t.Errorf("expected sidebar logo href %q, got %q (exists=%v)", baseURL+"/", logoHref, exists)
	}

	// Sidebar cookie attribute uses <adminName>_sidebar_collapsed and defaults to collapsed when cookie absent
	sidebar := doc.Find("#sidebar")
	cookieAttr, ok := sidebar.Attr("data-sidebar-cookie-name-value")
	if !ok || cookieAttr != adminName+"_sidebar_collapsed" {
		t.Errorf("expected data-sidebar-cookie-name-value %q, got %q (exists=%v)", adminName+"_sidebar_collapsed", cookieAttr, ok)
	}
	if !sidebar.HasClass("collapsed") {
		t.Error("expected #sidebar to have collapsed class when cookie is not set to true")
	}

	// Sidebar cookie set to "true" removes .collapsed class
	reqWithCookie := httptest.NewRequest(http.MethodGet, baseURL+"/", nil)
	reqWithCookie.AddCookie(&http.Cookie{Name: adminName + "_sidebar_collapsed", Value: "true"})
	recWithCookie := env.Do(reqWithCookie)
	if recWithCookie.Code != http.StatusOK {
		t.Fatalf("expected 200 OK with cookie, got %d", recWithCookie.Code)
	}
	docWithCookie := env.ParseHTML(recWithCookie)
	if docWithCookie.Find("#sidebar").HasClass("collapsed") {
		t.Error("expected #sidebar NOT to have collapsed class when cookie is true")
	}

	// Sidebar menu includes search form action == <baseUrl>/search/ and registered apps/models
	searchAction, exists := doc.Find(`#sidebar-content form.search-menu-item`).Attr("action")
	if !exists || searchAction != baseURL+"/search/" {
		t.Errorf("expected sidebar search form action %q, got %q (exists=%v)", baseURL+"/search/", searchAction, exists)
	}
	expectedModelIndex := baseURL + "/apps/testapp/item/"
	if doc.Find(fmt.Sprintf(`#sidebar-content a[href="%s"]`, expectedModelIndex)).Length() == 0 {
		t.Errorf("expected sidebar menu to contain link to %q; sidebar HTML:\n%s", expectedModelIndex, mustHTML(doc.Find("#sidebar-content")))
	}

	// Footer menu has Account Details & Logout pointing to <baseUrl>/logout/
	footerHTML := mustHTML(doc.Find("#sidebar-footer"))
	if !strings.Contains(footerHTML, "Account Details") {
		t.Errorf("expected Account Details in footer menu, got:\n%s", footerHTML)
	}
	if doc.Find(fmt.Sprintf(`#sidebar-footer a[href="%s/logout/"]`, baseURL)).Length() == 0 {
		t.Errorf("expected Logout link to %s/logout/ in footer menu:\n%s", baseURL, footerHTML)
	}

	// Hooks: breadcrumbs, actions, components (and ordering)
	if got := strings.TrimSpace(doc.Find(fmt.Sprintf(`.breadcrumbs a.breadcrumb[href="%s/"]`, baseURL)).Text()); got != "Portal" {
		t.Errorf("expected HOOK_HOME_BREADCRUMBS Portal link, got %q", got)
	}
	if got := strings.TrimSpace(doc.Find(`.breadcrumbs span.breadcrumb.active`).Text()); got != "Dashboard" {
		t.Errorf("expected HOOK_HOME_BREADCRUMBS active Dashboard breadcrumb, got %q", got)
	}
	if doc.Find(fmt.Sprintf(`#navigation_right .actions a.navigation__action[href="%s/search/"]`, baseURL)).Length() == 0 {
		t.Error("expected HOOK_HOME_ACTIONS Quick Search link")
	}
	widgets := doc.Find(".home-components .custom-home-widget")
	if widgets.Length() != 2 {
		t.Fatalf("expected 2 home components, got %d", widgets.Length())
	}
	if v, _ := widgets.Eq(0).Attr("data-widget"); v != "first" {
		t.Errorf("expected first component by ordering to be 'first', got %q", v)
	}
	if v, _ := widgets.Eq(1).Attr("data-widget"); v != "second" {
		t.Errorf("expected second component by ordering to be 'second', got %q", v)
	}
}

func TestAdminAppIndexView(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"
	const appName = "blog"

	perms := newMockPermissionTester(false)
	perms.AllowAdmin = false
	perms.Grant(adminName + ":access_admin")

	user := &TestUser{ID: 1, Username: "editor", LoggedIn: true, IsAdministrator: false}

	env := newTestEnv(t, adminName, baseURL,
		withUser(user),
		withPermissions(perms),
		withDjangoAppModels(appName, &TestNote{}),
		withAdminApp(&Application{
			Name:            appName,
			Label:           trans.S("Blog Engine"),
			Description:     trans.S("Manage blog articles and notes"),
			EnableIndexView: true,
		},
			newTestListModelConfig[*TestNote](
				ModelOptions[*TestNote]{
					Model:       &TestNote{},
					Label:       trans.S("Note"),
					PluralLabel: trans.S("Notes"),
				},
				AdminListView[*TestNote]{},
			),
		),
	)

	HOOK_TPL_APP_COMPONENTS.RegisterVariableHook([]string{appName}, 0, func(a *Admin, r *http.Request, app App) AdminPageComponent {
		return &testPageComponent{
			ordering: 1,
			html:     `<section class="app-hook-component">Blog Stats Widget</section>`,
		}
	})

	appURL := baseURL + "/apps/" + appName + "/"

	// Without <name>:view_app:<app> permission -> redirects to <baseUrl>/relogin/?_next=...
	recDenied := env.Get(appURL)
	if recDenied.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect without view_app permission, got %d", recDenied.Code)
	}
	loc := recDenied.Header().Get("Location")
	if !strings.HasPrefix(loc, baseURL+"/relogin/?_next=") {
		t.Errorf("expected redirect to %s/relogin/?_next=..., got %q", baseURL, loc)
	}

	// Grant <name>:view_app:<app> -> 200 OK
	perms.Grant(fmt.Sprintf("%s:view_app:%s", adminName, appName))

	recAllowed := env.Get(appURL)
	if recAllowed.Code != http.StatusOK {
		t.Fatalf("expected 200 OK with view_app permission, got %d: %s", recAllowed.Code, recAllowed.Body.String())
	}

	body := recAllowed.Body.String()
	assertNoAdminURLLeaks(t, body)

	doc := env.ParseHTML(recAllowed)
	if !strings.Contains(doc.Find("title").Text(), "Blog Engine") {
		t.Errorf("expected title to contain app label 'Blog Engine', got %q", doc.Find("title").Text())
	}
	headerText := doc.Find("#content__header").Text()
	if !strings.Contains(headerText, "Blog Engine") {
		t.Errorf("expected app label in header, got %q", headerText)
	}
	if !strings.Contains(headerText, "Manage blog articles and notes") {
		t.Errorf("expected app description in header, got %q", headerText)
	}
	if doc.Find(".components .app-hook-component").Text() != "Blog Stats Widget" {
		t.Errorf("expected HOOK_TPL_APP_COMPONENTS output, got %q", doc.Find(".components").Text())
	}
}

func TestSearchViewMultiModelSwitchingAndEditLinks(t *testing.T) {
	const adminName = "staff"
	const baseURL = "/staff"

	perms := newMockPermissionTester(true)

	env := newTestEnv(t, adminName, baseURL,
		withUser(&TestUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}),
		withPermissions(perms),
		withAdminApp(&Application{
			Name:  "testapp",
			Label: trans.S("Test App"),
		},
			newTestCRUDModelConfig[*TestItem](
				ModelOptions[*TestItem]{
					Model:        &TestItem{},
					NameOverride: "item",
					Label:        trans.S("Item"),
					PluralLabel:  trans.S("Items"),
				},
				AdminListView[*TestItem]{},
				func(r *http.Request, a *Admin, m Model) *searches.SearchOptions {
					opts := defaultTestSearchOptions(a, m, []string{"ID", "Name", "Category"},
						searches.NewSearchField("Name__icontains"),
						searches.NewSearchField("Category__icontains"),
					)
					opts.Order = 1
					return opts
				},
			),
			newTestCRUDModelConfig[*TestNote](
				ModelOptions[*TestNote]{
					Model:        &TestNote{},
					NameOverride: "note",
					Label:        trans.S("Note"),
					PluralLabel:  trans.S("Notes"),
				},
				AdminListView[*TestNote]{},
				func(r *http.Request, a *Admin, m Model) *searches.SearchOptions {
					opts := defaultTestSearchOptions(a, m, []string{"ID", "Title", "Body"},
						searches.NewSearchField("Title__icontains"),
						searches.NewSearchField("Body__icontains"),
					)
					opts.Order = 2
					return opts
				},
			),
		),
	)

	// Seed SQLite rows for both models.
	seedObjects(t,
		&TestItem{Name: "Alpha Widget", Category: "Hardware", Order: 1, Active: true},
		&TestItem{Name: "Beta Gadget", Category: "Software", Order: 2, Active: true},
		&TestNote{Title: "Alpha Architecture", Body: "Notes about widgets"},
		&TestNote{Title: "Gamma Release", Body: "Changelog"},
	)

	// 1. Default model search (TestItem)
	searchPath := baseURL + "/search/?global-search=Alpha"
	rec := env.Get(searchPath)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from SearchView, got %d: %s", rec.Code, rec.Body.String())
	}

	body := rec.Body.String()
	assertNoAdminURLLeaks(t, body)

	doc := env.ParseHTML(rec)
	if doc.Find(`link[rel="stylesheet"][href*="admin/css/search.css"]`).Length() == 0 {
		t.Error("expected admin/css/search.css stylesheet link")
	}

	formAction, exists := doc.Find(`form.searchable-models__form`).Attr("action")
	if !exists || formAction != baseURL+"/search/" {
		t.Errorf("expected search form action %q, got %q (exists=%v)", baseURL+"/search/", formAction, exists)
	}

	// Model choice links must point to <baseUrl>/search/
	choices := doc.Find(`.searchable-models__choices a`)
	if choices.Length() != 2 {
		t.Fatalf("expected 2 model choice links, got %d", choices.Length())
	}
	choices.Each(func(i int, s *goquery.Selection) {
		href, _ := s.Attr("href")
		if !strings.HasPrefix(href, baseURL+"/search/?") {
			t.Errorf("choice link %d href %q does not start with %s/search/?", i, href, baseURL)
		}
	})

	// Matching TestItem row rendered, non-matching omitted
	tableText := doc.Find("#list_root").Text()
	if !strings.Contains(tableText, "Alpha Widget") {
		t.Errorf("expected matching item 'Alpha Widget' in search results:\n%s", tableText)
	}
	if strings.Contains(tableText, "Beta Gadget") {
		t.Errorf("did not expect non-matching item 'Beta Gadget' in search results")
	}

	// Edit link includes ?_next= pointing to <baseUrl>/search/
	itemEditLinks := doc.Find(fmt.Sprintf(`#list_root a[href^="%s/apps/testapp/item/edit/"]`, baseURL))
	if itemEditLinks.Length() == 0 {
		t.Fatalf("expected edit link for TestItem in search results; HTML:\n%s", mustHTML(doc.Find("#list_root")))
	}
	editHref, _ := itemEditLinks.First().Attr("href")
	parsedEdit, err := url.Parse(editHref)
	if err != nil {
		t.Fatalf("failed to parse edit link %q: %v", editHref, err)
	}
	nextVal := parsedEdit.Query().Get("_next")
	if !strings.HasPrefix(nextVal, baseURL+"/search/?") {
		t.Errorf("expected edit link ?_next= to point to %s/search/?..., got %q (full href=%q)", baseURL, nextVal, editHref)
	}

	// 2. Switch model via ?content_type=<TestNote ShortTypeName> (proves swapped FindDefinition fix)
	noteCType := contenttypes.DefinitionForObject(&TestNote{}).ContentType().ShortTypeName()
	switchPath := fmt.Sprintf("%s/search/?global-search=Alpha&content_type=%s", baseURL, url.QueryEscape(noteCType))
	recNote := env.Get(switchPath)
	if recNote.Code != http.StatusOK {
		t.Fatalf("expected 200 OK when switching content_type=%q, got %d: %s", noteCType, recNote.Code, recNote.Body.String())
	}

	noteBody := recNote.Body.String()
	assertNoAdminURLLeaks(t, noteBody)

	noteDoc := env.ParseHTML(recNote)
	noteListText := noteDoc.Find("#list_root").Text()
	if !strings.Contains(noteListText, "Alpha Architecture") {
		t.Errorf("expected matching TestNote 'Alpha Architecture' after switching content_type, got:\n%s", noteListText)
	}
	if strings.Contains(noteListText, "Gamma Release") || strings.Contains(noteListText, "Alpha Widget") {
		t.Errorf("unexpected rows in TestNote search results:\n%s", noteListText)
	}

	// Verify hidden content_type input & active choice link reflect TestNote
	hiddenCType, _ := noteDoc.Find(`form.searchable-models__form input[name="content_type"]`).Attr("value")
	if hiddenCType != noteCType {
		t.Errorf("expected hidden content_type value %q, got %q", noteCType, hiddenCType)
	}

	noteEditLinks := noteDoc.Find(fmt.Sprintf(`#list_root a[href^="%s/apps/testapp/note/edit/"]`, baseURL))
	if noteEditLinks.Length() == 0 {
		t.Fatalf("expected edit link for TestNote in search results; HTML:\n%s", mustHTML(noteDoc.Find("#list_root")))
	}
	noteEditHref, _ := noteEditLinks.First().Attr("href")
	parsedNoteEdit, err := url.Parse(noteEditHref)
	if err != nil {
		t.Fatalf("failed to parse note edit link %q: %v", noteEditHref, err)
	}
	if next := parsedNoteEdit.Query().Get("_next"); !strings.HasPrefix(next, baseURL+"/search/?") {
		t.Errorf("expected note edit link ?_next= to point to %s/search/?..., got %q", baseURL, next)
	}

	// 3. Without <name>:edit permission, edit links are omitted cleanly
	permsNoEdit := newMockPermissionTester(false)
	permsNoEdit.AllowAdmin = false
	permsNoEdit.Grant(adminName+":access_admin", adminName+":view_list")
	env.SetUser(&TestUser{ID: 2, Username: "viewer", LoggedIn: true, IsAdministrator: false})
	env.SetPermissions(permsNoEdit)

	recNoEdit := env.Get(searchPath)
	if recNoEdit.Code != http.StatusOK {
		t.Fatalf("expected 200 OK without edit perm, got %d", recNoEdit.Code)
	}
	docNoEdit := env.ParseHTML(recNoEdit)
	if docNoEdit.Find(fmt.Sprintf(`#list_root a[href^="%s/apps/testapp/item/edit/"]`, baseURL)).Length() != 0 {
		t.Error("expected no edit links in SearchView when user lacks <name>:edit permission")
	}
}

func seedObjects(t *testing.T, objs ...attrs.Definer) {
	t.Helper()
	for _, obj := range objs {
		if _, err := queries.GetQuerySet(obj).ExplicitSave().Create(obj); err != nil {
			t.Fatalf("failed to seed %T: %v", obj, err)
		}
	}
}

func mustHTML(s *goquery.Selection) string {
	h, err := s.Html()
	if err != nil {
		return err.Error()
	}
	return h
}
