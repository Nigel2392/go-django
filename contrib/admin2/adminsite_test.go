//go:build test
// +build test

package admin2

import (
	"bytes"
	"context"
	stderrors "errors"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/icons"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	srccomponents "github.com/Nigel2392/go-django/src/components"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/core/command"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/mux/v2"
	"github.com/a-h/templ"
	"github.com/elliotchance/orderedmap/v2"
)

type testHookApp struct {
	*Application
	onRegErr   error
	onReadyErr error
	onReadyHit bool
	checkMsgs  []checks.Message
}

func (a *testHookApp) OnRegister(adm *Admin) error {
	if a.onRegErr != nil {
		return a.onRegErr
	}
	return a.Application.OnRegister(adm)
}

func (a *testHookApp) OnReady(adm *Admin) error {
	a.onReadyHit = true
	if a.onReadyErr != nil {
		return a.onReadyErr
	}
	return a.Application.OnReady(adm)
}

func (a *testHookApp) Check(context.Context) []checks.Message {
	return a.checkMsgs
}

type testCheckOnRegModel struct {
	*OptionsModel[*TestItem]
	onRegCalled bool
	checkMsgs   []checks.Message
}

func (m *testCheckOnRegModel) OnRegister(app App) {
	m.onRegCalled = true
}

func (m *testCheckOnRegModel) Check(context.Context) []checks.Message {
	return m.checkMsgs
}

type testContextEditor string

func (e testContextEditor) EditContext(key string, c ctx.Context) {
	c.Set(key+"_edited", string(e))
}

type testShowableComponent struct {
	shown bool
	text  string
}

func (c testShowableComponent) IsShown(*http.Request) bool {
	return c.shown
}

func (c testShowableComponent) Render(_ context.Context, w io.Writer) error {
	_, err := io.WriteString(w, c.text)
	return err
}

type adminSiteTestPageComponent struct {
	order int
	html  template.HTML
	med   media.Media
}

func (c adminSiteTestPageComponent) Ordering() int       { return c.order }
func (c adminSiteTestPageComponent) HTML() template.HTML { return c.html }
func (c adminSiteTestPageComponent) Media() media.Media  { return c.med }

type adminSiteTestSidePanel struct {
	med media.Media
}

func (p adminSiteTestSidePanel) Order() int               { return 1 }
func (p adminSiteTestSidePanel) Name() string             { return "test_panel" }
func (p adminSiteTestSidePanel) IsShown() bool            { return true }
func (p adminSiteTestSidePanel) Media() media.Media       { return p.med }
func (p adminSiteTestSidePanel) Label() string            { return "Panel" }
func (p adminSiteTestSidePanel) Icon() templ.Component    { return templ.Raw("<span>i</span>") }
func (p adminSiteTestSidePanel) Content() templ.Component { return templ.Raw("<div>panel</div>") }

func TestNewAdminAndConfig(t *testing.T) {
	resetTestGlobals(t)

	var initHookCalled bool
	HOOK_ADMIN_INIT.RegisterHook(0, func(a *Admin) {
		initHookCalled = true
	})

	defaultAdm := NewAdmin("admin", "/admin")
	if defaultAdm.Name() != "admin" {
		t.Fatalf("expected Name() == %q, got %q", "admin", defaultAdm.Name())
	}
	if !initHookCalled {
		t.Fatal("expected HOOK_ADMIN_INIT to be called")
	}
	if len(defaultAdm.Dependencies()) != 1 || defaultAdm.Dependencies()[0] != "messages" {
		t.Fatalf("expected default dependencies [messages], got %v", defaultAdm.Dependencies())
	}
	if len(defaultAdm.Models()) != 0 {
		t.Fatalf("expected empty Models(), got %v", defaultAdm.Models())
	}

	var mwCalled bool
	var procCalled bool
	cmd := &command.Cmd[any]{ID: "dummy_cmd"}
	staffAdm := NewAdmin("staff", "/staff", Config{
		Dependencies: []string{"messages", "session"},
		Commands:     []command.Command{cmd},
		ContextProcessors: []func(ctx.ContextWithRequest){
			func(c ctx.ContextWithRequest) { procCalled = true },
		},
		Middleware: []func(http.Handler) http.Handler{
			func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					mwCalled = true
					next.ServeHTTP(w, r)
				})
			},
		},
		Authenticate: newMockFormAuth(),
		HomeView:     HomeView,
	})

	if staffAdm.Name() != "staff" {
		t.Fatalf("expected Name() == %q, got %q", "staff", staffAdm.Name())
	}
	if len(staffAdm.Commands()) != 1 {
		t.Fatalf("expected 1 command, got %d", len(staffAdm.Commands()))
	}
	if len(staffAdm.Processors()) != 1 {
		t.Fatalf("expected 1 context processor, got %d", len(staffAdm.Processors()))
	}
	staffAdm.Processors()[0](nil)
	if !procCalled {
		t.Fatal("expected custom ContextProcessor to be stored")
	}

	// Verify middleware runs on custom baseUrl
	env := newTestEnv(t, "staff", "/staff", withAdminConfig(Config{
		Dependencies: []string{"messages"},
		Middleware: []func(http.Handler) http.Handler{
			func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					mwCalled = true
					next.ServeHTTP(w, r)
				})
			},
		},
		Authenticate: newMockFormAuth(),
		HomeView:     HomeView,
	}), withUser(&TestUser{Username: "alice", LoggedIn: true, IsAdministrator: true}))

	rec := env.Get("/staff/")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on /staff/, got %d", rec.Code)
	}
	if !mwCalled {
		t.Fatal("expected Config.Middleware to run on /staff/")
	}
}

func TestAdminRegisterInitializeOnReadyAndCheckNotReady(t *testing.T) {
	resetTestGlobals(t)

	// Setup minimal django app with registered djangoapp + contenttypes without calling Admin.OnReady yet.
	djApp := apps.NewAppConfig("testapp")
	djApp.ModelObjects = []attrs.Definer{&TestItem{}}

	adm := NewAdmin("staff", "/staff", Config{
		Dependencies: []string{},
	})

	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_ALLOWED_HOSTS: []string{"*"},
			django.APPVAR_DEBUG:         true,
		}),
		django.Apps(djApp),
		django.Flag(django.FlagSkipCmds, django.FlagSkipChecks, django.FlagSkipDepsCheck),
	)
	if err := app.Initialize(); err != nil {
		t.Fatalf("django App.Initialize failed: %v", err)
	}

	// Unregistered djangoapp fails
	if err := adm.Register(&Application{Name: "not_registered"}); err == nil {
		t.Fatal("expected error registering app not in djangoapps")
	}

	// Hook errors are wrapped and stop registration
	HOOK_ADMIN_APP_REGISTERED.RegisterHook(0, func(*Admin, App) error {
		return stderrors.New("app hook boom")
	})
	if err := adm.Register(&Application{Name: "testapp"}); err == nil || !strings.Contains(err.Error(), "app hook boom") {
		t.Fatalf("expected wrapped app hook error, got %v", err)
	}
	resetAdmin2Hooks()

	if err := adm.Register(&testHookApp{
		Application: &Application{Name: "testapp"},
		onRegErr:    stderrors.New("onreg boom"),
	}); err == nil || !strings.Contains(err.Error(), "onreg boom") {
		t.Fatalf("expected OnRegister error, got %v", err)
	}

	HOOK_ADMIN_MODEL_REGISTERED.RegisterHook(0, func(*Admin, App, Model) error {
		return stderrors.New("model hook boom")
	})
	if err := adm.Register(&Application{Name: "testapp"}, ModelOptions[*TestItem]{Model: &TestItem{}}); err == nil || !strings.Contains(err.Error(), "model hook boom") {
		t.Fatalf("expected model hook error, got %v", err)
	}
	resetAdmin2Hooks()

	// Successful registration with both ModelConfig and OnRegisterModel
	var appHookHit, modelHookHit bool
	HOOK_ADMIN_APP_REGISTERED.RegisterHook(0, func(a *Admin, registeredApp App) error {
		appHookHit = a == adm && registeredApp.GetName() == "testapp"
		return nil
	})
	HOOK_ADMIN_MODEL_REGISTERED.RegisterHook(0, func(a *Admin, registeredApp App, registeredModel Model) error {
		modelHookHit = a == adm && registeredApp.GetName() == "testapp" && registeredModel.GetName() == "test_item"
		return nil
	})

	var wrappedModel *testCheckOnRegModel
	hookApp := &testHookApp{Application: &Application{Name: "testapp"}}
	err := adm.Register(hookApp, ModelOptions[*TestItem]{
		Model: &TestItem{},
		BindModel: func(_ *Admin, _ App, base *OptionsModel[*TestItem]) (Model, error) {
			wrappedModel = &testCheckOnRegModel{OptionsModel: base}
			return wrappedModel, nil
		},
	})
	if err != nil {
		t.Fatalf("unexpected Register error: %v", err)
	}
	if !appHookHit || !modelHookHit {
		t.Fatalf("expected app/model registration hooks to fire, got app=%v model=%v", appHookHit, modelHookHit)
	}
	if wrappedModel == nil || !wrappedModel.onRegCalled {
		t.Fatal("expected OnRegisterModel.OnRegister to be called")
	}

	// Duplicate app fails
	if err := adm.Register(&Application{Name: "testapp"}); err == nil {
		t.Fatal("expected error registering duplicate app")
	}

	// Initialize sets djangoApp
	if err := adm.Initialize(app.Settings); err != nil {
		t.Fatalf("Admin.Initialize failed: %v", err)
	}
	if adm.djangoApp != app {
		t.Fatal("expected adm.djangoApp to be set by Initialize")
	}

	// OnReady fails if auth is not configured
	if err := adm.OnReady(); err == nil {
		t.Fatal("expected OnReady to fail when auth is nil")
	}

	// Configure auth and test app.OnReady error propagation
	adm.ConfigureAuthentication(newMockFormAuth())
	hookApp.onReadyErr = stderrors.New("ready boom")
	if err := adm.OnReady(); err == nil || !strings.Contains(err.Error(), "ready boom") {
		t.Fatalf("expected wrapped app.OnReady error, got %v", err)
	}

	// Succeed OnReady
	hookApp.onReadyErr = nil
	hookApp.onReadyHit = false
	if err := adm.OnReady(); err != nil {
		t.Fatalf("unexpected OnReady error: %v", err)
	}
	if !hookApp.onReadyHit {
		t.Fatal("expected app.OnReady to be called")
	}

	// checkNotReady must panic on mutating/lifecycle methods once ready
	assertPanics := func(name string, fn func()) {
		t.Helper()
		defer func() {
			if r := recover(); r == nil {
				t.Fatalf("expected %s to panic after OnReady", name)
			}
		}()
		fn()
	}
	assertPanics("checkNotReady", func() { adm.checkNotReady() })
	assertPanics("Register", func() { _ = adm.Register(&Application{Name: "testapp"}) })
	assertPanics("Initialize", func() { _ = adm.Initialize(app.Settings) })
	assertPanics("OnReady", func() { _ = adm.OnReady() })
	assertPanics("BuildRouting", func() { adm.BuildRouting(mux.New()) })
}

func TestAdminCheck(t *testing.T) {
	resetTestGlobals(t)

	badApp := apps.NewAppConfig("Bad-App")
	badApp.ModelObjects = []attrs.Definer{&TestIncompleteModel{}, &TestItem{}}

	adm := NewAdmin("staff", "/staff", Config{
		Dependencies: []string{},
		Authenticate: newMockFormAuth(),
	})

	app := django.App(
		django.Configure(map[string]any{django.APPVAR_ALLOWED_HOSTS: []string{"*"}}),
		django.Apps(badApp),
		django.Flag(django.FlagSkipCmds, django.FlagSkipChecks, django.FlagSkipDepsCheck),
	)
	if err := app.Initialize(); err != nil {
		t.Fatalf("App.Initialize failed: %v", err)
	}

	hookApp := &testHookApp{
		Application: &Application{Name: "Bad-App"},
		checkMsgs: []checks.Message{
			checks.Warning("app.custom_check", "app check warning", nil, ""),
		},
	}

	if err := adm.Register(
		hookApp,
		ModelOptions[*TestIncompleteModel]{
			Model:        &TestIncompleteModel{},
			NameOverride: "Bad-Model",
			BindModel: func(_ *Admin, _ App, base *OptionsModel[*TestIncompleteModel]) (Model, error) {
				return &struct {
					*OptionsModel[*TestIncompleteModel]
				}{base}, nil
			},
		},
		ModelOptions[*TestItem]{
			Model: &TestItem{},
			BindModel: func(_ *Admin, _ App, base *OptionsModel[*TestItem]) (Model, error) {
				return &testCheckOnRegModel{
					OptionsModel: base,
					checkMsgs: []checks.Message{
						checks.Warning("model.custom_check", "model check warning", nil, ""),
					},
				}, nil
			},
		},
	); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	// Manually add an unregistered djangoapp node to verify app_not_registered check
	adm.apps.Set("ghost_app", &appNode{
		app:          &Application{Name: "ghost_app"},
		modelsByType: orderedmap.NewOrderedMap[string, Model](),
		modelsByName: map[string]Model{},
	})

	var hookCheckCalled bool
	HOOK_ADMIN_CHECK.RegisterHook(0, func(a *Admin) []checks.Message {
		hookCheckCalled = a == adm
		return []checks.Message{
			checks.Info("staff.hook_check", "hook check ran", nil, ""),
		}
	})

	msgs := adm.Check(t.Context(), app.Settings)
	if !hookCheckCalled {
		t.Fatal("expected HOOK_ADMIN_CHECK to be called")
	}

	seenIDs := make(map[string]int)
	for _, msg := range msgs {
		seenIDs[msg.ID]++
	}

	expectedIDs := []string{
		"staff.app_name_invalid",
		"staff.app_not_registered",
		"staff.model_name_invalid",
		"staff.model_not_fully_implemented",
		"app.custom_check",
		"model.custom_check",
		"staff.hook_check",
	}
	for _, id := range expectedIDs {
		if seenIDs[id] == 0 {
			t.Fatalf("expected check message ID %q, got messages: %#v", id, msgs)
		}
	}
	if seenIDs["staff.model_not_fully_implemented"] != 1 {
		t.Fatalf("expected exactly 1 model_not_fully_implemented warning (only TestIncompleteModel, not TestItem), got %d", seenIDs["staff.model_not_fully_implemented"])
	}
}

func TestAdminTemplatesStaticAssetsAndIcons(t *testing.T) {
	resetTestGlobals(t)

	// Test Templates() self-contained without contrib/admin
	customFS := fstest.MapFS{
		"admin2/custom_override.tmpl": &fstest.MapFile{
			Data: []byte(`{{ template "base" . }}{{ define "content" }}<div id="custom-override">{{ custom_fn }}|{{ admin_perm "view_list" }}|{{ admin_url "login" }}</div>{{ end }}`),
		},
	}

	env := newTestEnv(t, "staff", "/staff",
		withAdminConfig(Config{
			Dependencies: []string{"messages"},
			HomeView:     HomeView,
			SearchView:   SearchView,
			Authenticate: newMockFormAuth(),
			Templates: &tpl.Config{
				AppName: "ignored_user_app_name",
				FS:      customFS,
				Matches: func(p string) bool { return p == "admin2/custom_override.tmpl" },
				Funcs: template.FuncMap{
					"custom_fn": func() string { return "from-user-override" },
					// User override should win over admin2 base func if overridden
					"string": func(v any) string { return "custom:" + attrs.ToString(v) },
				},
				RequestFuncs: func(r *http.Request) template.FuncMap {
					return template.FuncMap{
						"req_tag": func() string { return r.Method },
					}
				},
			},
		}),
		withAdminApp(&Application{Name: "testapp"}, newTestCRUDModelConfig[*TestItem](
			ModelOptions[*TestItem]{Model: &TestItem{}},
			AdminListView[*TestItem]{},
			nil,
		)),
	)

	if django.AppInstalled("admin") {
		t.Fatal("contrib/admin should NOT be installed in admin2 self-contained test")
	}

	cfg := env.Admin.Templates()
	if cfg.AppName != "staff" {
		t.Fatalf("expected Templates().AppName == %q, got %q", "staff", cfg.AppName)
	}
	if len(cfg.Bases) < 3 {
		t.Fatalf("expected at least 3 base templates, got %v", cfg.Bases)
	}
	if !cfg.Matches("admin2/views/home.tmpl") {
		t.Fatal("expected Matches to accept admin2/views/home.tmpl")
	}
	if cfg.Matches("admin/views/home.tmpl") {
		t.Fatal("expected Matches to reject root admin/views/home.tmpl")
	}

	// Verify static assets & telepath JS are served by staticFS
	for _, assetPath := range []string{
		"admin2/css/login.css",
		"admin2/css/home.css",
		"admin2/css/search.css",
		"admin2/js/index.js",
		"admin2/js/messages.js",
		"admin2/images/logo.png",
		"admin2/images/home_logo.png",
		"admin2/icons/view.svg",
	} {
		f, err := static.Open(assetPath)
		if err != nil {
			t.Fatalf("expected static asset %q to be registered: %v", assetPath, err)
		}
		_ = f.Close()
	}

	var foundTelepath bool
	if err := static.Collect(func(path string, f fs.File) error {
		if strings.HasPrefix(path, "telepath/") {
			foundTelepath = true
		}
		return nil
	}); err != nil {
		t.Fatalf("static.Collect failed: %v", err)
	}
	if !foundTelepath {
		t.Fatal("expected telepath/ static assets to be registered by admin2 firstInit")
	}

	// Verify icons & components registered under admin2
	registeredIcons := icons.Icons()
	if len(registeredIcons) < 20 {
		t.Fatalf("expected admin2 icons registered, got %d", len(registeredIcons))
	}
	defsHTML := string(icons.DefsHTML())
	if !strings.Contains(defsHTML, `id="icon-view"`) || !strings.Contains(defsHTML, `id="icon-funnel"`) {
		t.Fatalf("expected DefsHTML to contain registered SVG symbols, got %s", defsHTML)
	}

	for _, compName := range []string{
		"admin2.header", "admin2.heading", "admin2.heading1", "admin2.heading6",
		"admin2.button", "admin2.button.primary", "admin2.button.warning",
	} {
		var buf bytes.Buffer
		var c templ.Component
		switch {
		case compName == "admin2.header":
			c = srccomponents.Render(compName, 1, "Title", "Sub")
		case compName == "admin2.heading":
			c = srccomponents.Render(compName, uint8(2), "Heading")
		case strings.HasPrefix(compName, "admin2.heading"):
			c = srccomponents.Render(compName, "Heading")
		case compName == "admin2.button":
			c = srccomponents.Render(compName, "Btn")
		default:
			c = srccomponents.Render(compName, "Btn", "")
		}
		if err := c.Render(t.Context(), &buf); err != nil || buf.Len() == 0 {
			t.Fatalf("expected component %q to render, len=%d err=%v", compName, buf.Len(), err)
		}
	}

	// Verify template Funcs + RequestFuncs + user override merging
	req := httptest.NewRequest(http.MethodGet, "/staff/", nil)
	req.AddCookie(&http.Cookie{Name: "staff_sidebar_collapsed", Value: "true"})
	fm := cfg.Funcs
	rfm := cfg.RequestFuncs(req)

	if got := fm["admin_perm"].(func(string) string)("edit"); got != "staff:edit" {
		t.Fatalf("admin_perm returned %q, want %q", got, "staff:edit")
	}
	if got := fm["admin_url"].(func(string, ...any) string)("login"); got != "/staff/login/" {
		t.Fatalf("admin_url(login) returned %q, want %q", got, "/staff/login/")
	}
	if got := fm["model_url"].(func(any, string, ...any) string)(&TestItem{}, URL_EDIT, 7); got != "/staff/apps/testapp/test_item/edit/7/" {
		t.Fatalf("model_url(edit, 7) returned %q", got)
	}
	if got := fm["model_url"].(func(any, string, ...any) string)("missing", URL_INDEX); got != "" {
		t.Fatalf("expected empty model_url for unknown model, got %q", got)
	}
	if !fm["can_model_url"].(func(any, string) bool)(&TestItem{}, URL_EDIT) {
		t.Fatal("expected can_model_url(TestItem, edit) == true")
	}
	if fm["can_model_url"].(func(any, string) bool)("missing", URL_EDIT) {
		t.Fatal("expected can_model_url(missing, edit) == false")
	}
	if got := fm["string"].(func(any) string)("ok"); got != "custom:ok" {
		t.Fatalf("expected user override string func to win, got %q", got)
	}
	if got := rfm["getCookie"].(func(string) string)("staff_sidebar_collapsed"); got != "true" {
		t.Fatalf("expected getCookie to return %q, got %q", "true", got)
	}
	if got := rfm["req_tag"].(func() string)(); got != http.MethodGet {
		t.Fatalf("expected user RequestFunc req_tag to return GET, got %q", got)
	}
	templFn := rfm["templ"].(func(any) (template.HTML, error))
	if html, err := templFn(templ.Raw("<b>hi</b>")); err != nil || string(html) != "<b>hi</b>" {
		t.Fatalf("templ(Component) returned (%q, %v)", html, err)
	}
	if html, err := templFn(func(_ context.Context, w io.Writer) error {
		_, e := io.WriteString(w, "<i>fn</i>")
		return e
	}); err != nil || string(html) != "<i>fn</i>" {
		t.Fatalf("templ(func) returned (%q, %v)", html, err)
	}

	// Render custom merged template through tpl.Global without contrib/admin
	var out bytes.Buffer
	if err := tpl.FRender(&out, env.Admin.NewContext(req, nil), "staff", "admin2/custom_override.tmpl"); err != nil {
		t.Fatalf("tpl.FRender custom_override failed: %v", err)
	}
	if got := out.String(); !strings.Contains(got, "from-user-override|staff:view_list|/staff/login/") {
		t.Fatalf("unexpected custom_override render output: %q", got)
	}
}

func TestAdminContextAndPageOptions(t *testing.T) {
	resetTestGlobals(t)
	adm := NewAdmin("staff", "/staff")
	req := httptest.NewRequest(http.MethodGet, "/staff/", nil)

	c := adm.NewContext(req, nil)
	if c.Request() != req {
		t.Fatal("expected Request() to match input request")
	}
	if c.Get("site") != adm || c.Get("Site") != adm {
		t.Fatal("expected Get(site/Site) to return adm")
	}

	c.Set("k1", "v1")
	if c.Get("k1") != "v1" {
		t.Fatalf("expected Get(k1) == v1, got %v", c.Get("k1"))
	}
	c.Set("ed", testContextEditor("val"))
	if c.Get("ed_edited") != "val" {
		t.Fatalf("expected ctx.Editor to set ed_edited=val, got %v", c.Get("ed_edited"))
	}

	otherAdm := NewAdmin("other", "/other")
	c.Set("site", otherAdm)
	if c.Get("Site") != otherAdm {
		t.Fatal("expected Set(site) to update Site")
	}
	c.Set("Site", adm)

	HOOK_PAGE_BREADCRUMBS.RegisterHook(0, func(a *Admin, r *http.Request) []BreadCrumb {
		return []BreadCrumb{{Title: "HookCrumb", URL: "/hook"}}
	})
	HOOK_PAGE_ACTIONS.RegisterHook(0, func(a *Admin, r *http.Request) []Action {
		return []Action{{Title: "HookAction", URL: "/act", Icon: "icon-view"}}
	})

	pageMedia := media.NewMedia()
	pageMedia.AddCSS(media.CSS("/static/page.css"))
	panelMedia := media.NewMedia()
	panelMedia.AddJS(media.JS("/static/panel.js"))

	c.SetPage(PageOptions{
		TitleFn:    func(context.Context) string { return "PageTitle" },
		SubtitleFn: func(context.Context) string { return "PageSub" },
		MediaFn:    func() media.Media { return pageMedia },
		BreadCrumbs: []BreadCrumb{
			{Title: "BaseCrumb", URL: "/base"},
		},
		Actions: []Action{
			{Title: "BaseAction", URL: "/base-act"},
		},
		HeaderActions: []templ.Component{
			testShowableComponent{shown: true, text: "shown"},
			testShowableComponent{shown: false, text: "hidden"},
			templ.Raw("always"),
		},
		SidePanels: &menu.SidePanels{
			Panels: []menu.SidePanel{adminSiteTestSidePanel{med: panelMedia}},
		},
	})

	if c.Page.Admin != adm || c.Page.Request != req {
		t.Fatal("expected SetPage to bind Admin and Request")
	}
	if c.Get("page") != c.Page || c.Get("Page") != c.Page {
		t.Fatal("expected Get(page/Page) to return c.Page")
	}
	if c.Page.Title() != "PageTitle" || c.Page.Subtitle() != "PageSub" {
		t.Fatalf("unexpected Title/Subtitle: %q / %q", c.Page.Title(), c.Page.Subtitle())
	}
	if crumbs := c.Page.GetBreadCrumbs(); len(crumbs) != 2 || crumbs[1].Title != "HookCrumb" {
		t.Fatalf("unexpected GetBreadCrumbs: %#v", crumbs)
	}
	if acts := c.Page.GetActions(); len(acts) != 2 || acts[1].Title != "HookAction" {
		t.Fatalf("unexpected GetActions: %#v", acts)
	}
	if sp := c.Page.GetSidePanels(); sp == nil || len(sp.Panels) != 1 {
		t.Fatalf("unexpected GetSidePanels: %#v", sp)
	}
	if comps := c.Page.GetHeaderComponents(); len(comps) != 2 {
		t.Fatalf("expected 2 shown header components, got %d", len(comps))
	}
	if merged := c.Page.Media(); len(merged.CSS()) == 0 || len(merged.JS()) == 0 {
		t.Fatalf("expected PageOptions.Media() to merge page and sidepanel media, got css=%d js=%d", len(merged.CSS()), len(merged.JS()))
	}

	// Empty PageOptions defaults
	emptyPage := PageOptions{Request: req}
	if emptyPage.Title() != "" || emptyPage.Subtitle() != "" || len(emptyPage.GetSidePanels().Panels) != 0 {
		t.Fatal("unexpected non-empty defaults on zero PageOptions")
	}

	data := c.Data()
	if data["site"] != adm || data["page"] != c.Page || data["k1"] != "v1" {
		t.Fatalf("unexpected Data() map: %#v", data)
	}

	cloned, err := c.Clone("extra", "123")
	if err != nil {
		t.Fatalf("Clone failed: %v", err)
	}
	if cloned.Get("extra") != "123" || cloned.Get("site") != adm || cloned.Get("page") != c.Page {
		t.Fatalf("unexpected cloned context values: extra=%v site=%v page=%v", cloned.Get("extra"), cloned.Get("site"), cloned.Get("page"))
	}
	if c.Get("extra") != nil {
		t.Fatal("Clone mutated parent context")
	}
}

func TestAllAdmin2HookTypes(t *testing.T) {
	resetTestGlobals(t)

	var (
		initCalled          bool
		checkCalled         bool
		routeCalled         bool
		routeCtxCalled      bool
		appRegCalled        bool
		modelRegCalled      bool
		pageCrumbsCalled    bool
		pageActionsCalled   bool
		homeCrumbsCalled    bool
		homeActionsCalled   bool
		homeCompCalled      bool
		appMenuCalled       bool
		appCompCalled       bool
		mainMenuCalled      bool
		footerMenuCalled    bool
		mediaHookCalled     bool
	)

	env := newTestEnv(t, "staff", "/staff",
		withHookSetup(func() {
			HOOK_ADMIN_INIT.RegisterHook(0, func(*Admin) { initCalled = true })
			HOOK_ADMIN_CHECK.RegisterHook(0, func(*Admin) []checks.Message { checkCalled = true; return nil })
			HOOK_ADMIN_ROUTE.RegisterHook(0, func(a *Admin, r mux.Multiplexer) {
				routeCalled = true
				r.Get("custom-hook/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.WriteString(w, "custom-route-ok")
				}), "custom_hook")
			})
			HOOK_ADMIN_ROUTE_CONTEXT.RegisterHook(0, func(a *Admin, w http.ResponseWriter, r *http.Request, next http.Handler) (http.ResponseWriter, *http.Request, http.Handler) {
				routeCtxCalled = true
				if r.URL.Query().Get("hijack") == "1" {
					w.WriteHeader(http.StatusTeapot)
					_, _ = io.WriteString(w, "hijacked")
					return nil, nil, nil
				}
				return w, r, next
			})
			HOOK_ADMIN_APP_REGISTERED.RegisterHook(0, func(*Admin, App) error { appRegCalled = true; return nil })
			HOOK_ADMIN_MODEL_REGISTERED.RegisterHook(0, func(*Admin, App, Model) error { modelRegCalled = true; return nil })
			HOOK_PAGE_BREADCRUMBS.RegisterHook(0, func(*Admin, *http.Request) []BreadCrumb {
				pageCrumbsCalled = true
				return []BreadCrumb{{Title: "PageHook"}}
			})
			HOOK_PAGE_ACTIONS.RegisterHook(0, func(*Admin, *http.Request) []Action {
				pageActionsCalled = true
				return []Action{{Title: "PageAct", URL: "/pa"}}
			})
			HOOK_HOME_BREADCRUMBS.RegisterHook(0, func(_ *http.Request, _ *Admin, c []BreadCrumb) []BreadCrumb {
				homeCrumbsCalled = true
				return append(c, BreadCrumb{Title: "HomeHook"})
			})
			HOOK_HOME_ACTIONS.RegisterHook(0, func(_ *http.Request, _ *Admin, a []Action) []Action {
				homeActionsCalled = true
				return append(a, Action{Title: "HomeAct", URL: "/ha"})
			})
			HOOK_HOME_COMPONENTS.RegisterHook(0, func(*http.Request, *Admin) AdminPageComponent {
				homeCompCalled = true
				return adminSiteTestPageComponent{order: 1, html: "<div id=\"home-hook-comp\">home</div>"}
			})
			HOOK_TPL_APP_MENU.RegisterVariableHook([]string{"testapp"}, 0, func(*Admin, *http.Request, App) []menu.MenuItem {
				appMenuCalled = true
				return []menu.MenuItem{&menu.Item{ItemName: "app_hook_item", Label: "AppHookItem", Link: func() string { return "/app-hook" }}}
			})
			HOOK_TPL_APP_COMPONENTS.RegisterVariableHook([]string{"testapp"}, 0, func(*Admin, *http.Request, App) AdminPageComponent {
				appCompCalled = true
				return adminSiteTestPageComponent{order: 1, html: "<div id=\"app-hook-comp\">app</div>"}
			})
			HOOK_TPL_MAIN_MENU.RegisterHook(0, func(_ *Admin, _ *http.Request, items components.Items[menu.MenuItem]) {
				mainMenuCalled = true
				items.Append(&menu.Item{ItemName: "main_hook_item", Label: "MainHookItem", Link: func() string { return "/main-hook" }})
			})
			HOOK_TPL_FOOTER_MENU.RegisterHook(0, func(_ *Admin, _ *http.Request, items components.Items[menu.MenuItem]) {
				footerMenuCalled = true
				items.Append(&menu.Item{ItemName: "footer_hook_item", Label: "FooterHookItem", Link: func() string { return "/footer-hook" }})
			})
			HOOK_TPL_MEDIA.RegisterHook(0, func(*Admin) media.Media {
				mediaHookCalled = true
				m := media.NewMedia()
				m.AddCSS(media.CSS("/static/hook_extra.css"))
				return m
			})
		}),
		withAdminApp(&Application{
			Name:            "testapp",
			Label:           "Test App",
			EnableIndexView: true,
		}, newTestCRUDModelConfig[*TestItem](
			ModelOptions[*TestItem]{Model: &TestItem{}},
			AdminListView[*TestItem]{},
			nil,
		)),
		withUser(&TestUser{Username: "admin", LoggedIn: true, IsAdministrator: true}),
	)

	// Trigger check hook
	_ = env.Admin.Check(t.Context(), env.App.Settings)

	// Hit home view (triggers route context, home breadcrumbs/actions/components, page breadcrumbs/actions, main menu, app menu, footer menu, tpl media)
	homeRec := env.Get("/staff/")
	if homeRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on /staff/, got %d: %s", homeRec.Code, homeRec.Body.String())
	}
	homeBody := homeRec.Body.String()
	for _, want := range []string{"home-hook-comp", "MainHookItem", "AppHookItem", "FooterHookItem", "/static/hook_extra.css"} {
		if !strings.Contains(homeBody, want) {
			t.Fatalf("expected home HTML to contain %q", want)
		}
	}

	// Hit app index view (triggers HOOK_TPL_APP_COMPONENTS)
	appRec := env.Get("/staff/apps/testapp/")
	if appRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on /staff/apps/testapp/, got %d: %s", appRec.Code, appRec.Body.String())
	}
	if !strings.Contains(appRec.Body.String(), "app-hook-comp") {
		t.Fatal("expected app index HTML to contain app-hook-comp")
	}

	// Hit custom route added by HOOK_ADMIN_ROUTE
	customRec := env.Get("/staff/custom-hook/")
	if customRec.Code != http.StatusOK || customRec.Body.String() != "custom-route-ok" {
		t.Fatalf("unexpected custom-hook response: %d %q", customRec.Code, customRec.Body.String())
	}

	// Test HOOK_ADMIN_ROUTE_CONTEXT hijack
	hijackRec := env.Get("/staff/?hijack=1")
	if hijackRec.Code != http.StatusTeapot || hijackRec.Body.String() != "hijacked" {
		t.Fatalf("unexpected hijack response: %d %q", hijackRec.Code, hijackRec.Body.String())
	}

	for name, ok := range map[string]bool{
		"HOOK_ADMIN_INIT":             initCalled,
		"HOOK_ADMIN_CHECK":            checkCalled,
		"HOOK_ADMIN_ROUTE":            routeCalled,
		"HOOK_ADMIN_ROUTE_CONTEXT":    routeCtxCalled,
		"HOOK_ADMIN_APP_REGISTERED":   appRegCalled,
		"HOOK_ADMIN_MODEL_REGISTERED": modelRegCalled,
		"HOOK_PAGE_BREADCRUMBS":       pageCrumbsCalled,
		"HOOK_PAGE_ACTIONS":           pageActionsCalled,
		"HOOK_HOME_BREADCRUMBS":       homeCrumbsCalled,
		"HOOK_HOME_ACTIONS":           homeActionsCalled,
		"HOOK_HOME_COMPONENTS":        homeCompCalled,
		"HOOK_TPL_APP_MENU":           appMenuCalled,
		"HOOK_TPL_APP_COMPONENTS":     appCompCalled,
		"HOOK_TPL_MAIN_MENU":          mainMenuCalled,
		"HOOK_TPL_FOOTER_MENU":        footerMenuCalled,
		"HOOK_TPL_MEDIA":              mediaHookCalled,
	} {
		if !ok {
			t.Fatalf("hook %s was never invoked", name)
		}
	}
}
