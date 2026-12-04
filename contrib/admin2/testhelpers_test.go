//go:build test
// +build test

package admin2

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin/searches"
	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/goldcrest"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/PuerkitoBio/goquery"
)

var (
	initTestDefaultsOnce  sync.Once
	defaultMainMenuHooks  []HookTemplateMainMenu
	defaultFooterHooks    []HookTemplateFooterMenu
	origFirstRenderSignal signals.Signal[*tpl.TemplateRenderer]
)

func ensureTestDefaults() {
	initTestDefaultsOnce.Do(func() {
		origFirstRenderSignal = tpl.Global.FirstRender()
		firstInit()
		for hook := range HOOK_TPL_MAIN_MENU.Iter {
			defaultMainMenuHooks = append(defaultMainMenuHooks, hook)
		}
		for hook := range HOOK_TPL_FOOTER_MENU.Iter {
			defaultFooterHooks = append(defaultFooterHooks, hook)
		}
		// Register autherrors -> HOOK_SERVER_ERROR dispatcher once so
		// autherrors.Fail(...) triggers admin2's instance-scoped AUTH_ERROR_HOOK.
		autherrors.RegisterHook("nonexistent-fallback")
	})
}

func resetTemplateRenderer() {
	r := tpl.NewRenderer()
	tpl.Global = r
	if origFirstRenderSignal != nil {
		_, _ = r.FirstRender().Listen(context.Background(), func(ctx context.Context, _ signals.Signal[*tpl.TemplateRenderer], tr *tpl.TemplateRenderer) error {
			return origFirstRenderSignal.Send(ctx, tr)
		})
	}
}

func resetAdmin2Hooks() {
	ensureTestDefaults()
	admin2Hooks = make(goldcrest.HookRegistry)
	for _, h := range defaultMainMenuHooks {
		HOOK_TPL_MAIN_MENU.RegisterHook(0, h)
	}
	for _, h := range defaultFooterHooks {
		HOOK_TPL_FOOTER_MENU.RegisterHook(0, h)
	}
}

func resetTestGlobals(t *testing.T) {
	t.Helper()
	ensureTestDefaults()

	prevPerms := permissions.Tester
	prevAuth := DefaultAuthentication()
	ConfigureAuthentication(nil)
	django.Global = nil
	resetTemplateRenderer()
	if dbtype.IsLocked() {
		dbtype.TYPES.Unlock()
	}
	resetAdmin2Hooks()

	t.Cleanup(func() {
		permissions.Tester = prevPerms
		ConfigureAuthentication(prevAuth)
		django.Global = nil
		resetTemplateRenderer()
		if dbtype.IsLocked() {
			dbtype.TYPES.Unlock()
		}
		resetAdmin2Hooks()
	})
}

// TestItem is a reusable SQLite-backed model implementing attrs.Definer, Save, and Delete.
type TestItem struct {
	ID       int    `attrs:"primary;readonly"`
	Name     string `attrs:"label=Name"`
	Category string `attrs:"label=Category"`
	Order    int    `attrs:"label=Order"`
	Active   bool   `attrs:"label=Active"`
}

func (m *TestItem) String() string {
	return m.Name
}

func (m *TestItem) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*TestItem](ctx, m)
}

func (m *TestItem) Save() (err error) {
	if m.ID == 0 {
		_, err = queries.GetQuerySet(m).ExplicitSave().Create(m)
	} else {
		_, err = queries.GetQuerySet(m).ExplicitSave().Update(m)
	}
	return err
}

func (m *TestItem) Delete() error {
	_, err := queries.GetQuerySet(m).
		Filter("ID", m.ID).
		ExplicitSave().
		Delete()
	return err
}

// TestNote is a second SQLite-backed model for multi-model SearchView & URL tests.
type TestNote struct {
	ID    int    `attrs:"primary;readonly"`
	Title string `attrs:"label=Title"`
	Body  string `attrs:"label=Body"`
}

func (m *TestNote) String() string {
	return m.Title
}

func (m *TestNote) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*TestNote](ctx, m)
}

func (m *TestNote) Save() (err error) {
	if m.ID == 0 {
		_, err = queries.GetQuerySet(m).ExplicitSave().Create(m)
	} else {
		_, err = queries.GetQuerySet(m).ExplicitSave().Update(m)
	}
	return err
}

func (m *TestNote) Delete() error {
	_, err := queries.GetQuerySet(m).
		Filter("ID", m.ID).
		ExplicitSave().
		Delete()
	return err
}

// TestIncompleteModel implements attrs.Definer without Save/Delete for Admin.Check warnings.
type TestIncompleteModel struct {
	ID    int `attrs:"primary;readonly"`
	Title string
}

func (m *TestIncompleteModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*TestIncompleteModel](ctx, m)
}

// TestUser implements authentication.User and attrs.Definer.
type TestUser struct {
	ID              int `attrs:"primary;readonly"`
	Username        string
	LoggedIn        bool
	IsAdministrator bool
}

func (u *TestUser) String() string {
	return u.Username
}

func (u *TestUser) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions[*TestUser](ctx, u)
}

func (u *TestUser) IsAuthenticated() bool {
	return u.LoggedIn
}

func (u *TestUser) IsAdmin() bool {
	return u.IsAdministrator
}

// testListModel wraps *OptionsModel[T] and implements only ListableModel[T].
type testListModel[T attrs.Definer] struct {
	*OptionsModel[T]
	View    AdminListView[T]
	Columns map[string]list.ListColumn[T]
	Labels  map[string]func(context.Context) string
	Format  map[string]func(any) any
}

func (m *testListModel[T]) ListColumn(ctx context.Context, field string) list.ListColumn[T] {
	if m.Columns != nil {
		if col, ok := m.Columns[field]; ok && col != nil {
			return col
		}
	}
	return newTestListColumn[T](m.Options.Model, field, m.Labels, m.Format)
}

func (m *testListModel[T]) ListView(adminSite *Admin, model Model) ListView {
	v := m.View
	v.Admin = adminSite
	v.Model = model.(ListableModel[T])
	return v
}

func newTestListColumn[T attrs.Definer](
	mdl T,
	field string,
	labels map[string]func(context.Context) string,
	formats map[string]func(any) any,
) list.ListColumn[T] {
	var labelFn func(context.Context) string
	if labels != nil {
		labelFn = labels[field]
	}
	if labelFn == nil {
		if meta := attrs.GetModelMeta(mdl); meta != nil {
			if fd, ok := meta.Definitions().Field(field); ok {
				labelFn = fd.Label
			}
		}
	}
	if labelFn == nil {
		labelFn = func(context.Context) string { return field }
	}
	if formats != nil {
		if format, ok := formats[field]; ok && format != nil {
			return list.RenameColumn(list.Column[T](labelFn, func(_ *http.Request, defs attrs.Definitions, _ T) any {
				return format(defs.Get(field))
			}), field)
		}
	}
	return list.Column[T](labelFn, field)
}

func newTestListModelConfig[T attrs.Definer](opts ModelOptions[T], view AdminListView[T]) ModelConfig {
	opts.BindModel = func(_ *Admin, _ App, base *OptionsModel[T]) (Model, error) {
		return &testListModel[T]{
			OptionsModel: base,
			View:         view,
			Columns:      view.Columns,
			Labels:       view.Labels,
			Format:       view.Format,
		}, nil
	}
	return opts
}

// testSearchableListModel implements ListableModel[T] + SearchableModel.
type testSearchableListModel[T attrs.Definer] struct {
	*testListModel[T]
	SearchFn func(*http.Request, *Admin, Model) *searches.SearchOptions
}

func (m *testSearchableListModel[T]) SearchOptions(r *http.Request) *searches.SearchOptions {
	if m.SearchFn != nil {
		return m.SearchFn(r, m.admin, m)
	}
	return nil
}

func newTestSearchableListModelConfig[T attrs.Definer](
	opts ModelOptions[T],
	view AdminListView[T],
	searchFn func(*http.Request, *Admin, Model) *searches.SearchOptions,
) ModelConfig {
	opts.BindModel = func(_ *Admin, _ App, base *OptionsModel[T]) (Model, error) {
		return &testSearchableListModel[T]{
			testListModel: &testListModel[T]{
				OptionsModel: base,
				View:         view,
				Columns:      view.Columns,
				Labels:       view.Labels,
				Format:       view.Format,
			},
			SearchFn: searchFn,
		}, nil
	}
	return opts
}

// testCRUDModel implements CRUDModel[T] (ListableModel, CreateableModel, EditableModel,
// DeleteableModel, BulkDeleteableModel) and SearchableModel.
type testCRUDModel[T attrs.Definer] struct {
	*testListModel[T]
	SearchFn       func(*http.Request, *Admin, Model) *searches.SearchOptions
	CreateViewFn   func(*Admin, Model) CreateView
	EditViewFn     func(*Admin, Model) EditView
	DeleteViewFn   func(*Admin, Model) DeleteView
	BulkDeleteFn   func(*Admin, Model) BulkDeleteView
}

func (m *testCRUDModel[T]) SearchOptions(r *http.Request) *searches.SearchOptions {
	if m.SearchFn != nil {
		return m.SearchFn(r, m.admin, m)
	}
	return nil
}

func (m *testCRUDModel[T]) CreateView(a *Admin, mdl Model) CreateView {
	if m.CreateViewFn != nil {
		return m.CreateViewFn(a, mdl)
	}
	return newStubAdminView("create")
}

func (m *testCRUDModel[T]) EditView(a *Admin, mdl Model) EditView {
	if m.EditViewFn != nil {
		return m.EditViewFn(a, mdl)
	}
	return newStubAdminView("edit")
}

func (m *testCRUDModel[T]) DeleteView(a *Admin, mdl Model) DeleteView {
	if m.DeleteViewFn != nil {
		return m.DeleteViewFn(a, mdl)
	}
	return newStubAdminView("delete")
}

func (m *testCRUDModel[T]) BulkDeleteView(a *Admin, mdl Model) BulkDeleteView {
	if m.BulkDeleteFn != nil {
		return m.BulkDeleteFn(a, mdl)
	}
	return newStubAdminView("bulk_delete")
}

func newTestCRUDModelConfig[T attrs.Definer](
	opts ModelOptions[T],
	view AdminListView[T],
	searchFn func(*http.Request, *Admin, Model) *searches.SearchOptions,
) ModelConfig {
	opts.BindModel = func(_ *Admin, _ App, base *OptionsModel[T]) (Model, error) {
		return &testCRUDModel[T]{
			testListModel: &testListModel[T]{
				OptionsModel: base,
				View:         view,
				Columns:      view.Columns,
				Labels:       view.Labels,
				Format:       view.Format,
			},
			SearchFn: searchFn,
		}, nil
	}
	return opts
}

type stubAdminView struct {
	views.BaseView
	label string
}

func (v *stubAdminView) Render(w http.ResponseWriter, r *http.Request, _ []string, _ ctx.Context) error {
	_, err := fmt.Fprintf(w, "stub:%s", v.label)
	return err
}

func newStubAdminView(label string) AdminView {
	return &stubAdminView{
		BaseView: views.BaseView{
			AllowedMethods: []string{http.MethodGet, http.MethodPost},
		},
		label: label,
	}
}

// defaultTestSearchOptions builds a valid *searches.SearchOptions wired to adminSite for model.
func defaultTestSearchOptions(adminSite *Admin, model Model, listFields []string, searchFields ...searches.SearchField) *searches.SearchOptions {
	obj := model.GetObject()
	return &searches.SearchOptions{
		Model:      obj,
		Fields:     searchFields,
		ListFields: listFields,
		PluralLabel: func(c context.Context) string {
			return model.GetPluralLabel(c)
		},
		AllowEdit: func(r *http.Request) bool {
			return adminSite != nil && adminSite.CanModelURL(obj, URL_EDIT)
		},
		GetEditLink: func(r *http.Request, id any) string {
			if adminSite == nil {
				return ""
			}
			u, impl, err := adminSite.ModelURL(obj, URL_EDIT, id)
			if !impl || err != nil {
				return ""
			}
			return u
		},
		GetColumn: func(c context.Context, _ *searches.SearchOptions, field string) list.ListColumn[attrs.Definer] {
			return newTestListColumn[attrs.Definer](obj, field, nil, nil)
		},
	}
}

// mockLoginForm implements admin2.LoginForm for testing LoginFormAuthentication.
type mockLoginForm struct {
	*forms.BaseForm
	req  *http.Request
	auth *mockFormAuth
}

func (f *mockLoginForm) SetRequest(req *http.Request) {
	f.req = req
}

func (f *mockLoginForm) Login() error {
	cleaned := f.CleanedData()
	username, _ := cleaned["username"].(string)
	password, _ := cleaned["password"].(string)
	if username != f.auth.ValidUsername || password != f.auth.ValidPassword {
		return fmt.Errorf("invalid credentials")
	}
	f.auth.LoginCalls++
	if f.auth.LoginUser != nil {
		f.auth.CurrentUser = f.auth.LoginUser
	} else {
		f.auth.CurrentUser = &TestUser{ID: 1, Username: username, LoggedIn: true, IsAdministrator: true}
	}
	return nil
}

// mockFormAuth implements LoginFormAuthentication.
type mockFormAuth struct {
	ValidUsername string
	ValidPassword string
	CurrentUser   authentication.User
	LoginUser     authentication.User
	LoginCalls    int
	LogoutCalls   int
	LogoutErr     error
}

func newMockFormAuth() *mockFormAuth {
	return &mockFormAuth{
		ValidUsername: "admin",
		ValidPassword: "secret",
	}
}

func (m *mockFormAuth) FormLogin(r *http.Request) LoginForm {
	f := forms.NewBaseForm(r.Context(), forms.WithRequestData(http.MethodPost, r))
	f.AddField("username", fields.CharField(
		fields.Label(trans.S("Username")),
		fields.Required(true),
	))
	f.AddField("password", fields.CharField(
		fields.Label(trans.S("Password")),
		fields.Required(true),
	))
	return &mockLoginForm{
		BaseForm: f,
		auth:     m,
	}
}

func (m *mockFormAuth) Logout(r *http.Request) error {
	m.LogoutCalls++
	if m.LogoutErr != nil {
		return m.LogoutErr
	}
	m.CurrentUser = nil
	return nil
}

// mockViewAuth implements LoginViewAuthentication.
type mockViewAuth struct {
	CurrentUser      authentication.User
	HandleLoginCalls int
	LogoutCalls      int
	LogoutErr        error
	LoginStatus      int
	LoginBody        string
	OnHandleLogin    func(w http.ResponseWriter, r *http.Request)
}

func (m *mockViewAuth) HandleLogin(w http.ResponseWriter, r *http.Request) {
	m.HandleLoginCalls++
	if m.OnHandleLogin != nil {
		m.OnHandleLogin(w, r)
		return
	}
	status := m.LoginStatus
	if status == 0 {
		status = http.StatusOK
	}
	body := m.LoginBody
	if body == "" {
		body = "custom-login-view"
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func (m *mockViewAuth) Logout(r *http.Request) error {
	m.LogoutCalls++
	if m.LogoutErr != nil {
		return m.LogoutErr
	}
	m.CurrentUser = nil
	return nil
}

// mockPermissionTester implements permissions.PermissionTester.
type mockPermissionTester struct {
	DefaultAllow   bool
	AllowAdmin     bool
	Allowed        map[string]bool
	AllowedObjects map[string]bool
	Calls          []string
	CheckFunc      func(r *http.Request, obj any, perms ...string) bool
}

func newMockPermissionTester(defaultAllow bool) *mockPermissionTester {
	return &mockPermissionTester{
		DefaultAllow:   defaultAllow,
		AllowAdmin:     true,
		Allowed:        make(map[string]bool),
		AllowedObjects: make(map[string]bool),
	}
}

func (m *mockPermissionTester) Grant(perms ...string) {
	for _, p := range perms {
		m.Allowed[p] = true
	}
}

func (m *mockPermissionTester) Deny(perms ...string) {
	for _, p := range perms {
		m.Allowed[p] = false
	}
}

func (m *mockPermissionTester) HasPermission(r *http.Request, perms ...string) bool {
	m.Calls = append(m.Calls, perms...)
	if m.CheckFunc != nil {
		return m.CheckFunc(r, nil, perms...)
	}
	if m.AllowAdmin {
		if u := authentication.Retrieve(r); u != nil && u.IsAdmin() {
			return true
		}
	}
	for _, p := range perms {
		if allowed, ok := m.Allowed[p]; ok {
			if !allowed {
				return false
			}
			continue
		}
		if !m.DefaultAllow {
			return false
		}
	}
	return true
}

func (m *mockPermissionTester) HasObjectPermission(r *http.Request, obj any, perms ...string) bool {
	m.Calls = append(m.Calls, perms...)
	if m.CheckFunc != nil {
		return m.CheckFunc(r, obj, perms...)
	}
	if m.AllowAdmin {
		if u := authentication.Retrieve(r); u != nil && u.IsAdmin() {
			return true
		}
	}
	for _, p := range perms {
		if allowed, ok := m.AllowedObjects[p]; ok {
			if !allowed {
				return false
			}
			continue
		}
		if allowed, ok := m.Allowed[p]; ok {
			if !allowed {
				return false
			}
			continue
		}
		if !m.DefaultAllow {
			return false
		}
	}
	return true
}

// testEnv holds an isolated, in-process Django + Admin test environment.
type testEnv struct {
	t        *testing.T
	DB       drivers.Database
	App      *django.Application
	Admin    *Admin
	Perms    *mockPermissionTester
	FormAuth *mockFormAuth
	ViewAuth *mockViewAuth
	user     authentication.User
	userMu   sync.RWMutex
}

type testEnvConfig struct {
	adminCfg        Config
	hasAdminCfg     bool
	models          []attrs.Definer
	extraApps       []any
	appModels       map[string][]attrs.Definer
	adminRegs       []testAdminReg
	settings        map[string]any
	perms           *mockPermissionTester
	initialUser     authentication.User
	skipAdminReady  bool
	disableSessions bool
	hookSetup       func()
}

type testAdminReg struct {
	app     App
	configs []ModelConfigOrModel
}

type testEnvOption func(*testEnvConfig)

func withAdminConfig(cfg Config) testEnvOption {
	return func(c *testEnvConfig) {
		c.adminCfg = cfg
		c.hasAdminCfg = true
	}
}

func withFormAuth() testEnvOption {
	return func(c *testEnvConfig) {
		c.adminCfg.Authenticate = newMockFormAuth()
	}
}

func withViewAuth(auth *mockViewAuth) testEnvOption {
	return func(c *testEnvConfig) {
		c.adminCfg.Authenticate = auth
	}
}

func withTestModels(mdls ...attrs.Definer) testEnvOption {
	return func(c *testEnvConfig) {
		c.models = append([]attrs.Definer(nil), mdls...)
	}
}

func withDjangoAppModels(appName string, mdls ...attrs.Definer) testEnvOption {
	return func(c *testEnvConfig) {
		if c.appModels == nil {
			c.appModels = make(map[string][]attrs.Definer)
		}
		c.appModels[appName] = append(c.appModels[appName], mdls...)
	}
}

func withOnlyAppModels(appName string, mdls ...attrs.Definer) testEnvOption {
	return func(c *testEnvConfig) {
		c.models = nil
		if c.appModels == nil {
			c.appModels = make(map[string][]attrs.Definer)
		}
		c.appModels[appName] = append(c.appModels[appName], mdls...)
	}
}

func withExtraApps(extra ...any) testEnvOption {
	return func(c *testEnvConfig) {
		c.extraApps = append(c.extraApps, extra...)
	}
}

func withAdminApp(app App, configs ...ModelConfigOrModel) testEnvOption {
	return func(c *testEnvConfig) {
		c.adminRegs = append(c.adminRegs, testAdminReg{app: app, configs: configs})
	}
}

func withTestSettings(s map[string]any) testEnvOption {
	return func(c *testEnvConfig) {
		if c.settings == nil {
			c.settings = make(map[string]any)
		}
		maps.Copy(c.settings, s)
	}
}

func withPermissions(p *mockPermissionTester) testEnvOption {
	return func(c *testEnvConfig) {
		c.perms = p
	}
}

func withUser(u authentication.User) testEnvOption {
	return func(c *testEnvConfig) {
		c.initialUser = u
	}
}

func withHookSetup(fn func()) testEnvOption {
	return func(c *testEnvConfig) {
		c.hookSetup = fn
	}
}

func newTestEnv(t *testing.T, adminName, baseURL string, opts ...testEnvOption) *testEnv {
	t.Helper()
	resetTestGlobals(t)

	_, db := testdb.Open()

	cfg := &testEnvConfig{
		adminCfg: Config{
			Dependencies: []string{"messages"},
			HomeView:     HomeView,
			SearchView:   SearchView,
			Authenticate: newMockFormAuth(),
		},
		models: []attrs.Definer{&TestItem{}, &TestNote{}},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(cfg)
		}
	}

	if cfg.hookSetup != nil {
		cfg.hookSetup()
	}

	if cfg.adminCfg.Dependencies == nil {
		cfg.adminCfg.Dependencies = []string{"messages"}
	}

	env := &testEnv{
		t:     t,
		DB:    db,
		Perms: cfg.perms,
		user:  cfg.initialUser,
	}

	if fa, ok := cfg.adminCfg.Authenticate.(*mockFormAuth); ok {
		env.FormAuth = fa
	}
	if va, ok := cfg.adminCfg.Authenticate.(*mockViewAuth); ok {
		env.ViewAuth = va
	}

	if env.Perms != nil {
		permissions.Tester = env.Perms
	}

	env.Admin = NewAdmin(adminName, baseURL, cfg.adminCfg)

	settings := map[string]any{
		django.APPVAR_ALLOWED_HOSTS:  []string{"*"},
		django.APPVAR_DISABLE_NOSURF: true,
		django.APPVAR_DEBUG:          true,
		django.APPVAR_DATABASE:       db,
	}
	maps.Copy(settings, cfg.settings)

	var appConfigs []any
	if !cfg.disableSessions {
		appConfigs = append(appConfigs, session.NewAppConfig, messages.NewAppConfig)
	} else {
		appConfigs = append(appConfigs, messages.NewAppConfig)
	}

	// Register a backing djangoapp for any admin apps registered via withAdminApp
	// that don't already have an app config in extraApps.
	if len(cfg.models) > 0 {
		modelsApp := apps.NewAppConfig("testapp")
		modelsApp.ModelObjects = cfg.models
		appConfigs = append(appConfigs, modelsApp)
	}
	for appName, mdls := range cfg.appModels {
		a := apps.NewAppConfig(appName)
		a.ModelObjects = mdls
		appConfigs = append(appConfigs, a)
	}
	appConfigs = append(appConfigs, cfg.extraApps...)
	appConfigs = append(appConfigs, env.Admin)

	if len(cfg.adminRegs) > 0 {
		regApp := apps.NewAppConfig("_test_admin_registrar")
		regApp.Init = func(s django.Settings) error {
			for _, reg := range cfg.adminRegs {
				if err := env.Admin.Register(reg.app, reg.configs...); err != nil {
					return err
				}
			}
			return nil
		}
		// Insert before env.Admin so admin registrations happen after contenttypes/attrs
		// registration and before BuildRouting / Templates / OnReady.
		appConfigs = append(appConfigs[:len(appConfigs)-1], regApp, env.Admin)
	}

	env.App = django.App(
		django.Configure(settings),
		django.Apps(appConfigs...),
		django.Flag(django.FlagSkipCmds, django.FlagSkipChecks, django.FlagSkipDepsCheck),
	)

	if err := env.App.Initialize(); err != nil {
		t.Fatalf("App.Initialize() failed: %v", err)
	}

	env.App.Mux.Use(authentication.AddUserMiddleware(func(r *http.Request) authentication.User {
		return env.getRequestUser()
	}))

	// Collect all unique models for SQLite table creation.
	var tableModels []attrs.Definer
	seenModels := make(map[reflect.Type]struct{})
	addTableModel := func(m attrs.Definer) {
		rt := reflect.TypeOf(m)
		if _, ok := seenModels[rt]; ok {
			return
		}
		seenModels[rt] = struct{}{}
		tableModels = append(tableModels, m)
	}
	for _, m := range cfg.models {
		addTableModel(m)
	}
	for _, mdls := range cfg.appModels {
		for _, m := range mdls {
			addTableModel(m)
		}
	}
	if len(tableModels) > 0 {
		tables := quest.Table(t, tableModels...)
		tables.IfNotExists = true
		tables.Create()
		t.Cleanup(tables.Drop)
	}

	return env
}

func (e *testEnv) SetUser(u authentication.User) {
	e.userMu.Lock()
	defer e.userMu.Unlock()
	e.user = u
}

func (e *testEnv) getRequestUser() authentication.User {
	e.userMu.RLock()
	u := e.user
	e.userMu.RUnlock()
	if u != nil {
		return u
	}
	if e.FormAuth != nil && e.FormAuth.CurrentUser != nil {
		return e.FormAuth.CurrentUser
	}
	if e.ViewAuth != nil && e.ViewAuth.CurrentUser != nil {
		return e.ViewAuth.CurrentUser
	}
	return &TestUser{LoggedIn: false, IsAdministrator: false}
}

func (e *testEnv) SetPermissions(p *mockPermissionTester) {
	e.Perms = p
	permissions.Tester = p
}

// Do executes req in-process against e.App.Mux using httptest.NewRecorder().
func (e *testEnv) Do(req *http.Request) *httptest.ResponseRecorder {
	e.t.Helper()
	if req.RemoteAddr == "" {
		req.RemoteAddr = "127.0.0.1:12345"
	}
	rec := httptest.NewRecorder()
	e.App.Mux.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) Get(target string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	return e.Do(req)
}

func (e *testEnv) PostForm(target string, form url.Values) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return e.Do(req)
}

func (e *testEnv) ParseHTML(rec *httptest.ResponseRecorder) *goquery.Document {
	e.t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(rec.Body.String()))
	if err != nil {
		e.t.Fatalf("goquery.NewDocumentFromReader failed: %v\nbody:\n%s", err, rec.Body.String())
	}
	return doc
}

type inProcessTransport struct {
	handler http.Handler
}

func (rt inProcessTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if clone.URL.Path == "" {
		clone.URL.Path = "/"
	}
	clone.RequestURI = clone.URL.RequestURI()
	if clone.Host == "" {
		clone.Host = clone.URL.Host
	}
	if clone.RemoteAddr == "" {
		clone.RemoteAddr = "127.0.0.1:12345"
	}
	rec := httptest.NewRecorder()
	rt.handler.ServeHTTP(rec, clone)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

// Client returns an in-process *http.Client backed by e.App.Mux with a cookie jar.
func (e *testEnv) Client(followRedirects bool) *http.Client {
	jar, _ := cookiejar.New(nil)
	cli := &http.Client{
		Transport: inProcessTransport{handler: e.App.Mux},
		Jar:       jar,
	}
	if !followRedirects {
		cli.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	return cli
}
