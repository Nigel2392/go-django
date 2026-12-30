//go:build test

package admin_runtime_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/auth"
	"github.com/Nigel2392/go-django/contrib/auth/users"
	chooser "github.com/Nigel2392/go-django/contrib/chooser"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/openauth2"
	auditlogs "github.com/Nigel2392/go-django/contrib/reports/audit_logs"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/contrib/translations"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/queries/src/migrator/sql/sqlite"
	"github.com/Nigel2392/go-django/queries/src/models"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/secrets"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/mux/v2"
	"github.com/PuerkitoBio/goquery"
	"golang.org/x/oauth2"
)

// ---------------------------------------------------------------------------
// Isolated Live OpenAuth2 + Session + AdminSite + SQLite Test Harness
// (All file-local symbols prefixed with permLiveOA2)
// ---------------------------------------------------------------------------

const (
	permLiveOA2BaseURL       = "https://test.local"
	permLiveOA2ProviderName  = "mockprov"
	permLiveOA2SecondaryProv = "secondary"
	permLiveOA2ExpectedState = "oa2-csrf-state-secret"
	permLiveOA2ArticlesApp   = "oa2_articles"
)

type permLiveOA2Profile struct {
	Sub     string `json:"sub"`
	Display string `json:"display"`
	Email   string `json:"email"`
}

// permLiveOA2Article is a real SQLite-backed model registered in a second admin
// app ("oa2_articles") to verify real openauth2.User permissions propagate
// identically across non-openauth2 admin apps and models.
type permLiveOA2Article struct {
	models.Model `table:"perm_live_oa2_articles"`
	ID           uint64 `json:"id"`
	Title        string `json:"title"`
	Body         string `json:"body"`
}

func (a *permLiveOA2Article) String() string { return a.Title }

func (a *permLiveOA2Article) FieldDefs(ctx context.Context) attrs.Definitions {
	return a.Model.Define(ctx, a,
		attrs.NewField(a, "ID", &attrs.Config{Primary: true, ReadOnly: true, Column: "id"}),
		attrs.NewField(a, "Title", &attrs.Config{Label: trans.S("Title"), MaxLength: 255}),
		attrs.NewField(a, "Body", &attrs.Config{Label: trans.S("Body"), Blank: true, MaxLength: 2048}),
	)
}

func (a *permLiveOA2Article) Save(ctx context.Context) error {
	if a.ID == 0 {
		_, err := queries.GetQuerySetWithContext(ctx, &permLiveOA2Article{}).ExplicitSave().Create(a)
		return err
	}
	_, err := queries.GetQuerySetWithContext(ctx, &permLiveOA2Article{}).ExplicitSave().Update(a)
	return err
}

func (a *permLiveOA2Article) Delete(ctx context.Context) error {
	_, err := queries.GetQuerySetWithContext(ctx, &permLiveOA2Article{}).
		Filter("ID", a.ID).
		ExplicitSave().
		Delete()
	return err
}

func permLiveOA2NewArticlesAppConfig() django.AppConfig {
	cfg := apps.NewAppConfig(permLiveOA2ArticlesApp)
	cfg.ModelObjects = []attrs.Definer{&permLiveOA2Article{}}
	cfg.Init = func(settings django.Settings) error {
		contenttypes.Register(&contenttypes.ContentTypeDefinition{
			ContentObject:  &permLiveOA2Article{},
			GetLabel:       trans.S("OA2 Article"),
			GetPluralLabel: trans.S("OA2 Articles"),
		})
		return admin.AdminSite.Register(
			&admin.AppOptions{
				Name:                permLiveOA2ArticlesApp,
				RegisterToAdminMenu: true,
				EnableIndexView:     true,
				AppLabel:            trans.S("OA2 Articles"),
				AppDescription:      trans.S("Secondary app for live openauth2 permission propagation tests"),
				MenuLabel:           trans.S("OA2 Articles"),
				MenuOrder:           50,
			},
			admin.LegacyModelOptions[*permLiveOA2Article]{
				Name:                "articles",
				Model:               &permLiveOA2Article{},
				MenuLabel:           trans.S("Articles"),
				RegisterToAdminMenu: true,
				ListView: admin.ListViewOptions[*permLiveOA2Article]{
					PerPage: 25,
					ViewOptions: admin.ViewOptions{
						Fields: []string{"ID", "Title", "Body"},
					},
					Search: &searches.SearchOptions{
						ListFields: []string{"ID", "Title", "Body"},
						Fields: []searches.SearchField{
							{Name: "Title", Lookup: expr.LOOKUP_ICONTANS},
							{Name: "Body", Lookup: expr.LOOKUP_ICONTANS},
						},
					},
				},
			},
		)
	}
	return cfg
}

type permLiveOA2HandlerTransport struct {
	handler http.Handler
}

func (t permLiveOA2HandlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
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
	t.handler.ServeHTTP(rec, clone)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

type permLiveOA2MockOAuthState struct {
	mu              sync.Mutex
	sub             string
	display         string
	email           string
	issuedAccessTok string
	issuedRefresh   string
	tokenCalls      int
	userInfoCalls   int
}

func (s *permLiveOA2MockOAuthState) setIdentity(sub, display, email string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sub = sub
	s.display = display
	s.email = email
	s.issuedAccessTok = "access-" + sub
	s.issuedRefresh = "refresh-" + sub
}

func (s *permLiveOA2MockOAuthState) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		acc := s.issuedAccessTok
		ref := s.issuedRefresh
		s.tokenCalls++
		s.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  acc,
			"refresh_token": ref,
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	})
	m.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		sub := s.sub
		disp := s.display
		email := s.email
		s.userInfoCalls++
		s.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub":     sub,
			"display": disp,
			"email":   email,
		})
	})
	return m
}

type permLiveOA2Snapshot struct {
	globalApp   *django.Application
	appConfig   djangoapps.BaseSettings
	appsList    []django.AppConfig
	adminSite   *admin.Admin
	defaultAuth admin.Authentication
	permTester  permissions.PermissionTester
	tplRenderer tpl.Renderer
	oa2App      *openauth2.OpenAuth2AppConfig
	userChooser *chooser.ChooserDefinition[users.User]
	transBack   trans.TranslationBackend
}

func permLiveOA2CaptureSnapshot() permLiveOA2Snapshot {
	snap := permLiveOA2Snapshot{
		globalApp:   django.Global,
		appConfig:   djangoapps.CONFIG.ApplicationSettings,
		adminSite:   admin.AdminSite,
		defaultAuth: admin.DefaultAuthentication(),
		permTester:  permissions.Tester,
		tplRenderer: tpl.Global,
		oa2App:      openauth2.App,
		userChooser: users.UserChooser,
		transBack:   trans.DefaultBackend,
	}
	if django.Global != nil {
		for _, appCfg := range django.Global.Apps.Iter {
			snap.appsList = append(snap.appsList, appCfg)
		}
	}
	return snap
}

func permLiveOA2RestoreSnapshot(snap permLiveOA2Snapshot) {
	django.Global = snap.globalApp
	if snap.globalApp != nil {
		django.AppInstalled = snap.globalApp.AppInstalled
		django.Reverse = snap.globalApp.Reverse
		django.Static = snap.globalApp.Static
		django.Media = snap.globalApp.Media
		django.Task = snap.globalApp.Task
	}
	djangoapps.CONFIG.ApplicationSettings = snap.appConfig
	djangoapps.ResetRegistry()
	for _, appCfg := range snap.appsList {
		djangoapps.RegisterApp(appCfg.Name(), appCfg)
		for _, mdl := range appCfg.Models() {
			djangoapps.RegisterModel(mdl, appCfg)
		}
	}
	admin.AdminSite = snap.adminSite
	admin.ConfigureAuthentication(snap.defaultAuth)
	permissions.Tester = snap.permTester
	tpl.Global = snap.tplRenderer
	openauth2.App = snap.oa2App
	users.UserChooser = snap.userChooser
	trans.DefaultBackend = snap.transBack
}

type permLiveOA2Env struct {
	DB          drivers.Database
	App         *django.Application
	Admin       *admin.Admin
	OA2App      *openauth2.OpenAuth2AppConfig
	OAuthState  *permLiveOA2MockOAuthState
	Handler     http.Handler
	EnvSnap     permLiveOA2Snapshot
	RuntimeSnap permLiveOA2Snapshot
}

var (
	permLiveOA2InitOnce             sync.Once
	permLiveOA2SharedEnv            *permLiveOA2Env
	permLiveOA2InitErr              error
	permLiveOA2OrigChooseUserFields = func() []string {
		if openauth2.ChooseUser != nil && openauth2.ChooseUser.ListPage != nil {
			out := make([]string, len(openauth2.ChooseUser.ListPage.Fields))
			copy(out, openauth2.ChooseUser.ListPage.Fields)
			return out
		}
		return nil
	}()
)

func permLiveOA2BuildSharedEnv() (*permLiveOA2Env, error) {
	runtimeSnap := permLiveOA2CaptureSnapshot()

	if dbtype.IsLocked() {
		dbtype.TYPES.Unlock()
	}

	db, err := drivers.Open(context.Background(), "sqlite3", "file:perm_live_openauth2_suite?mode=memory&cache=shared")
	if err != nil {
		permLiveOA2RestoreSnapshot(runtimeSnap)
		return nil, fmt.Errorf("open sqlite memory db: %w", err)
	}

	oaState := &permLiveOA2MockOAuthState{}
	oaState.setIdentity("default-sub", "Default User", "default@example.com")
	mockOAuthClient := &http.Client{Transport: permLiveOA2HandlerTransport{handler: oaState.Handler()}}

	// Swap globals cleanly while constructing the isolated openauth2 django.Application.
	django.Global = nil
	newTpl := tpl.NewRenderer()
	tpl.Global = newTpl
	if runtimeSnap.tplRenderer != nil {
		// Preserve process-once chooser templates (contrib/chooser/init.go sync.OnceFunc).
		if renderer, ok := runtimeSnap.tplRenderer.(*tpl.TemplateRenderer); ok {
			tpl.Add(tpl.Config{
				AppName: "chooser",
				FS:      renderer.FS(),
				Matches: filesystem.MatchPrefix("chooser/"),
				Bases: []string{
					"chooser/modal/skeleton.tmpl",
					"chooser/modal/controls.tmpl",
					"chooser/modal/modal.tmpl",
				},
			})
		}
		// Trigger FirstRender listeners registered during package init (e.g. src/forms/renderer.go
		// initTemplateLibrary) while tpl.Global points to newTpl, registering forms/widgets/*.html.
		_ = runtimeSnap.tplRenderer.FirstRender().Send(context.Background(), newTpl)
	}
	admin.ConfigureAuthentication(nil)
	oa2Admin := admin.NewAdmin("admin", "/admin", admin.Config{
		HomeView:   admin.HomeView,
		SearchView: admin.SearchView,
	})
	// Register stub routes on this isolated AdminSite so process-global
	// reports/auditlogs/pages menu hooks registered by runtime_test.go's TestMain
	// can reverse "admin:auditlogs" and "admin:pages:outdated" cleanly while
	// rendering admin templates.
	stub404 := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	oa2Admin.Route().Get("/auditlogs-stub/", stub404, "auditlogs")
	oa2Admin.Route().Any("/pages-stub", nil, "pages").Get("/outdated/", stub404, "outdated")
	admin.AdminSite = oa2Admin

	keyHash := sha256.Sum256([]byte("perm-live-openauth2-secret-key"))

	oa2Cfg := openauth2.NewAppConfig(openauth2.Config{
		BaseCallbackURL: permLiveOA2BaseURL,
		AuthConfigurations: []openauth2.AuthConfig{
			{
				ProviderInfo: openauth2.ConfigInfo{
					Provider:      permLiveOA2ProviderName,
					ProviderLabel: "Mock OAuth2",
					DocumentationURL: func(r *http.Request) string {
						return "https://docs.mockprov.example"
					},
					PrivacyPolicyURL: func(r *http.Request) string {
						return "https://privacy.mockprov.example"
					},
				},
				Oauth2: &oauth2.Config{
					ClientID:     "oa2-live-client-id",
					ClientSecret: "oa2-live-client-secret",
					Scopes:       []string{"openid", "profile", "email"},
					Endpoint: oauth2.Endpoint{
						AuthURL:  "http://mock-oauth.local/authorize",
						TokenURL: "http://mock-oauth.local/token",
					},
				},
				State: permLiveOA2ExpectedState,
				DataConfig: openauth2.DataConfig{
					DetailsURL: "http://mock-oauth.local/userinfo",
					Object:     &permLiveOA2Profile{},
					GetUniqueIdentifier: func(token *oauth2.Token, ds any) (string, error) {
						return ds.(*permLiveOA2Profile).Sub, nil
					},
					EditDisplayOrder: []string{"sub", "display", "email"},
					EditDisplayLabels: map[string]any{
						"sub":     "Subject",
						"display": "Display Name",
						"email":   "Email",
					},
				},
				UserToString: func(u *openauth2.User, ds any) string {
					if p, ok := ds.(*permLiveOA2Profile); ok && p.Display != "" {
						return p.Display
					}
					return u.UniqueIdentifier
				},
			},
			{
				ProviderInfo: openauth2.ConfigInfo{
					Provider:      permLiveOA2SecondaryProv,
					ProviderLabel: "Secondary Provider",
				},
				Oauth2: &oauth2.Config{
					ClientID:     "sec-client-id",
					ClientSecret: "sec-client-secret",
					Endpoint: oauth2.Endpoint{
						AuthURL:  "http://mock-oauth.local/authorize",
						TokenURL: "http://mock-oauth.local/token",
					},
				},
				State: "secondary-state",
				DataConfig: openauth2.DataConfig{
					DetailsURL: "http://mock-oauth.local/userinfo",
					Object:     &permLiveOA2Profile{},
					GetUniqueIdentifier: func(token *oauth2.Token, ds any) (string, error) {
						return ds.(*permLiveOA2Profile).Sub, nil
					},
				},
			},
		},
	})

	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_ALLOWED_HOSTS:       []string{"*"},
			django.APPVAR_DEBUG:               true,
			django.APPVAR_DATABASE:            db,
			django.APPVAR_RECOVERER:           true,
			django.APPVAR_DISABLE_NOSURF:      true,
			secrets.APPVAR_SECRET_KEY:         string(keyHash[:]),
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
			func() django.AppConfig { return oa2Cfg },
			func() django.AppConfig { return oa2Admin },
			permLiveOA2NewArticlesAppConfig,
		),
		django.Flag(
			django.FlagSkipCmds,
			django.FlagSkipChecks,
		),
	)

	editorSQL := sqlite.NewSQLiteSchemaEditor(db)
	listener, _ := core.OnModelsReady.Listen(context.Background(), func(ctx context.Context, _ signals.Signal[any], _ any) error {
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
		// Create schema tables for process-global hooks/relations from runtime_test.go
		// (auditlogs.Entry for model add/edit/delete hooks, auth.User for lazy users.MODEL_KEY).
		for _, extraMdl := range []attrs.Definer{&auditlogs.Entry{}, &auth.User{}} {
			tbl := migrator.NewModelTable(extraMdl)
			if err := editorSQL.CreateTable(ctx, tbl, true); err != nil {
				return fmt.Errorf("create extra table %s (%T): %w", tbl.TableName(), extraMdl, err)
			}
		}
		return nil
	})
	defer func() { _ = core.OnModelsReady.Disconnect(context.Background(), listener) }()

	// Production bug workaround in test harness ONLY (tested & reported separately by
	// TestPermLiveOpenAuth2_BootstrapChooseUserFieldsValid):
	// contrib/openauth2/openauth2.go:97 lists "Provider" in ChooseUser.ListPage.Fields
	// instead of "ProviderName", causing admin.AdminSite.BuildRouting to panic at startup.
	if openauth2.ChooseUser != nil && openauth2.ChooseUser.ListPage != nil {
		for i, f := range openauth2.ChooseUser.ListPage.Fields {
			if f == "Provider" {
				openauth2.ChooseUser.ListPage.Fields[i] = "ProviderName"
			}
		}
	}

	if err := app.Initialize(); err != nil {
		permLiveOA2RestoreSnapshot(runtimeSnap)
		return nil, fmt.Errorf("openauth2 django app.Initialize failed: %w", err)
	}

	// Provide template for /auth2/login so openauth2.LoginHandler can render cleanly.
	tpl.Add(tpl.Config{
		AppName: "oauth2",
		FS: fstest.MapFS{
			"oauth2/login.tmpl": {
				Data: []byte(`{{ define "login" }}<div id="oauth2-public-login">OAuth2 Public Login</div>{{ end }}`),
			},
		},
		Matches: filesystem.MatchPrefix("oauth2/"),
	})

	permissions.Tester = users.NewPermissionsBackend()

	// Wrap app.Mux so OAuth2 Exchange & UserInfo HTTP calls route through our
	// in-process mock RoundTripper without binding any network port.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rWithHTTP := r.WithContext(context.WithValue(r.Context(), oauth2.HTTPClient, mockOAuthClient))
		app.Mux.ServeHTTP(w, rWithHTTP)
	})

	oa2App := openauth2.App
	envSnap := permLiveOA2CaptureSnapshot()

	// Restore runtime snapshot immediately; each test activates envSnap and restores runtimeSnap on cleanup.
	permLiveOA2RestoreSnapshot(runtimeSnap)

	return &permLiveOA2Env{
		DB:          db,
		App:         app,
		Admin:       oa2Admin,
		OA2App:      oa2App,
		OAuthState:  oaState,
		Handler:     handler,
		EnvSnap:     envSnap,
		RuntimeSnap: runtimeSnap,
	}, nil
}

func permLiveOA2UseEnv(t *testing.T) *permLiveOA2Env {
	t.Helper()

	permLiveOA2InitOnce.Do(func() {
		permLiveOA2SharedEnv, permLiveOA2InitErr = permLiveOA2BuildSharedEnv()
	})
	if permLiveOA2InitErr != nil {
		t.Fatalf("build live openauth2 env: %v", permLiveOA2InitErr)
	}

	env := permLiveOA2SharedEnv
	permLiveOA2RestoreSnapshot(env.EnvSnap)
	permissions.Tester = users.NewPermissionsBackend()
	env.OA2App.Config.UserDefaultIsDisabled = false
	env.OA2App.Config.RedirectAfterLogin = nil
	env.OA2App.Config.RedirectAfterLogout = nil

	// Clean all tables so every test starts from a fresh SQLite state.
	for _, mdl := range []attrs.Definer{
		&users.UserPermission{},
		&users.GroupPermission{},
		&users.UserGroup{},
		&users.Permission{},
		&users.Group{},
		&openauth2.User{},
		&session.Session{},
		&permLiveOA2Article{},
	} {
		if _, err := queries.GetQuerySet(mdl).Delete(); err != nil {
			t.Fatalf("clean table for %T: %v", mdl, err)
		}
	}

	t.Cleanup(func() {
		env.OA2App.Config.UserDefaultIsDisabled = false
		env.OA2App.Config.RedirectAfterLogin = nil
		env.OA2App.Config.RedirectAfterLogout = nil
		permLiveOA2RestoreSnapshot(env.RuntimeSnap)
	})

	return env
}

// ---------------------------------------------------------------------------
// Live HTTP Client + Cookie Jar Helpers
// ---------------------------------------------------------------------------

type permLiveOA2Client struct {
	t      *testing.T
	client *http.Client
	jar    *cookiejar.Jar
}

type permLiveOA2Resp struct {
	StatusCode int
	Header     http.Header
	Location   string
	Body       string
	Cookies    []*http.Cookie
}

func (e *permLiveOA2Env) newClient(t *testing.T) *permLiveOA2Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New: %v", err)
	}
	return &permLiveOA2Client{
		t:   t,
		jar: jar,
		client: &http.Client{
			Jar:       jar,
			Transport: permLiveOA2HandlerTransport{handler: e.Handler},
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *permLiveOA2Client) do(method, path string, form url.Values, extraHeaders map[string]string) permLiveOA2Resp {
	c.t.Helper()
	fullURL := path
	if !strings.HasPrefix(fullURL, "http://") && !strings.HasPrefix(fullURL, "https://") {
		fullURL = permLiveOA2BaseURL + path
	}
	var bodyReader io.Reader
	if form != nil {
		bodyReader = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, fullURL, bodyReader)
	if err != nil {
		c.t.Fatalf("http.NewRequest(%s, %s): %v", method, fullURL, err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s failed: %v", method, fullURL, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return permLiveOA2Resp{
		StatusCode: resp.StatusCode,
		Header:     resp.Header.Clone(),
		Location:   resp.Header.Get("Location"),
		Body:       string(raw),
		Cookies:    resp.Cookies(),
	}
}

func (c *permLiveOA2Client) get(path string) permLiveOA2Resp {
	return c.do(http.MethodGet, path, nil, nil)
}

func (c *permLiveOA2Client) post(path string, form url.Values) permLiveOA2Resp {
	if form == nil {
		form = url.Values{}
	}
	return c.do(http.MethodPost, path, form, nil)
}

// snapshotCookieHeader captures the current cookies for permLiveOA2BaseURL as a raw Cookie header.
func (c *permLiveOA2Client) snapshotCookieHeader() string {
	u, _ := url.Parse(permLiveOA2BaseURL + "/")
	cks := c.jar.Cookies(u)
	parts := make([]string, 0, len(cks))
	for _, ck := range cks {
		parts = append(parts, ck.Name+"="+ck.Value)
	}
	return strings.Join(parts, "; ")
}

// doWithRawCookie sends a request through a stateless client carrying an explicit raw Cookie header.
func (e *permLiveOA2Env) doWithRawCookie(t *testing.T, method, path, cookieHeader string, form url.Values) permLiveOA2Resp {
	t.Helper()
	client := &http.Client{
		Transport: permLiveOA2HandlerTransport{handler: e.Handler},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	fullURL := permLiveOA2BaseURL + path
	var bodyReader io.Reader
	if form != nil {
		bodyReader = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, fullURL, bodyReader)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookieHeader != "" {
		req.Header.Set("Cookie", cookieHeader)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("raw cookie %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return permLiveOA2Resp{
		StatusCode: resp.StatusCode,
		Header:     resp.Header.Clone(),
		Location:   resp.Header.Get("Location"),
		Body:       string(raw),
		Cookies:    resp.Cookies(),
	}
}

// ---------------------------------------------------------------------------
// Data & Auth Seeding Helpers
// ---------------------------------------------------------------------------

func (e *permLiveOA2Env) createUser(t *testing.T, sub, display string, isAdmin, isActive bool) *openauth2.User {
	t.Helper()
	rawData, err := json.Marshal(permLiveOA2Profile{
		Sub:     sub,
		Display: display,
		Email:   sub + "@example.com",
	})
	if err != nil {
		t.Fatalf("marshal profile: %v", err)
	}
	u := &openauth2.User{
		UniqueIdentifier: sub,
		ProviderName:     permLiveOA2ProviderName,
		Data:             rawData,
		AccessToken:      drivers.Text("tok-access-" + sub),
		RefreshToken:     drivers.Text("tok-refresh-" + sub),
		TokenType:        "Bearer",
		ExpiresAt:        drivers.Timestamp(time.Now().Add(time.Hour)),
		IsAdministrator:  isAdmin,
		IsActive:         isActive,
	}
	created, err := openauth2.CreateUser(context.Background(), u)
	if err != nil {
		t.Fatalf("CreateUser(%s): %v", sub, err)
	}
	return created
}

func (e *permLiveOA2Env) ensurePermission(t *testing.T, name string) *users.Permission {
	t.Helper()
	row, err := queries.GetQuerySet(&users.Permission{}).Filter("Name", name).Get()
	if err == nil && row != nil && row.Object != nil {
		return row.Object
	}
	p, err := queries.GetQuerySet(&users.Permission{}).ExplicitSave().Create(&users.Permission{
		Name:        name,
		Description: "Permission " + name,
	})
	if err != nil {
		t.Fatalf("create permission %q: %v", name, err)
	}
	return p
}

func (e *permLiveOA2Env) grantPerms(t *testing.T, u *openauth2.User, permNames ...string) {
	t.Helper()
	for _, name := range permNames {
		p := e.ensurePermission(t, name)
		_, err := queries.GetQuerySet(&users.UserPermission{}).ExplicitSave().Create(&users.UserPermission{
			UserID:       drivers.Uint(u.ID),
			PermissionID: drivers.Uint(p.ID),
		})
		if err != nil {
			t.Fatalf("grant perm %q to user %d: %v", name, u.ID, err)
		}
	}
}

func (e *permLiveOA2Env) revokeAllUserPerms(t *testing.T, u *openauth2.User) {
	t.Helper()
	if _, err := queries.GetQuerySet(&users.UserPermission{}).Filter("UserID", u.ID).Delete(); err != nil {
		t.Fatalf("revoke perms for user %d: %v", u.ID, err)
	}
}

func (e *permLiveOA2Env) createGroupWithPerms(t *testing.T, groupName string, permNames ...string) *users.Group {
	t.Helper()
	grp, err := queries.GetQuerySet(&users.Group{}).ExplicitSave().Create(&users.Group{
		Name:        groupName,
		Description: "Group " + groupName,
	})
	if err != nil {
		t.Fatalf("create group %q: %v", groupName, err)
	}
	for _, name := range permNames {
		p := e.ensurePermission(t, name)
		_, err := queries.GetQuerySet(&users.GroupPermission{}).ExplicitSave().Create(&users.GroupPermission{
			GroupID:      drivers.Uint(grp.ID),
			PermissionID: drivers.Uint(p.ID),
		})
		if err != nil {
			t.Fatalf("assign perm %q to group %q: %v", name, groupName, err)
		}
	}
	return grp
}

func (e *permLiveOA2Env) addUserToGroup(t *testing.T, u *openauth2.User, grp *users.Group) {
	t.Helper()
	_, err := queries.GetQuerySet(&users.UserGroup{}).ExplicitSave().Create(&users.UserGroup{
		UserID:  drivers.Uint(u.ID),
		GroupID: drivers.Uint(grp.ID),
	})
	if err != nil {
		t.Fatalf("add user %d to group %d: %v", u.ID, grp.ID, err)
	}
}

func (e *permLiveOA2Env) removeUserFromGroup(t *testing.T, u *openauth2.User, grp *users.Group) {
	t.Helper()
	_, err := queries.GetQuerySet(&users.UserGroup{}).
		Filter("UserID", u.ID).
		Filter("GroupID", grp.ID).
		Delete()
	if err != nil {
		t.Fatalf("remove user %d from group %d: %v", u.ID, grp.ID, err)
	}
}

// loginUserViaOAuth2 executes the real live OAuth2 authorize + callback flow
// for an existing openauth2.User, establishing a genuine SQLite-backed session cookie.
func (e *permLiveOA2Env) loginUserViaOAuth2(t *testing.T, u *openauth2.User) *permLiveOA2Client {
	t.Helper()
	var prof permLiveOA2Profile
	_ = json.Unmarshal(u.Data, &prof)
	if prof.Display == "" {
		prof.Display = u.UniqueIdentifier
	}
	if prof.Email == "" {
		prof.Email = u.UniqueIdentifier + "@example.com"
	}
	e.OAuthState.setIdentity(u.UniqueIdentifier, prof.Display, prof.Email)

	c := e.newClient(t)
	authResp := c.get(fmt.Sprintf("/auth2/%s?_next=%s", u.ProviderName, url.QueryEscape(e.Admin.Reverse("home"))))
	if authResp.StatusCode != http.StatusFound {
		t.Fatalf("GET /auth2/%s: want 302, got %d", u.ProviderName, authResp.StatusCode)
	}
	cbResp := c.get(fmt.Sprintf("/auth2/%s/callback?code=code-%s&state=%s", u.ProviderName, u.UniqueIdentifier, permLiveOA2ExpectedState))
	if cbResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("GET /auth2/%s/callback: want 303, got %d (body=%s)", u.ProviderName, cbResp.StatusCode, cbResp.Body)
	}
	if c.snapshotCookieHeader() == "" {
		t.Fatalf("expected live session cookie after OAuth2 callback for %s", u.UniqueIdentifier)
	}
	return c
}

func (e *permLiveOA2Env) createArticle(t *testing.T, title, body string) *permLiveOA2Article {
	t.Helper()
	art, err := queries.GetQuerySet(&permLiveOA2Article{}).ExplicitSave().Create(&permLiveOA2Article{
		Title: title,
		Body:  body,
	})
	if err != nil {
		t.Fatalf("create article %q: %v", title, err)
	}
	return art
}

func (e *permLiveOA2Env) modelURL(t *testing.T, mdl attrs.Definer, view string, args ...any) string {
	t.Helper()
	u, ok, err := e.Admin.ModelURL(mdl, view, args...)
	if err != nil || !ok {
		t.Fatalf("ModelURL(%T, %s, %v) failed: ok=%v err=%v", mdl, view, args, ok, err)
	}
	return u
}

// ---------------------------------------------------------------------------
// Assertion Helpers
// ---------------------------------------------------------------------------

func permLiveOA2AssertRedirectToLogin(t *testing.T, env *permLiveOA2Env, resp permLiveOA2Resp, desc string) {
	t.Helper()
	loginPrefix := env.Admin.Reverse("login")
	if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusSeeOther {
		t.Errorf("%s: expected redirect (302/303) to login %q, got %d (Location=%q)", desc, loginPrefix, resp.StatusCode, resp.Location)
		return
	}
	if !strings.HasPrefix(resp.Location, loginPrefix) {
		t.Errorf("%s: expected redirect Location prefix %q, got %q", desc, loginPrefix, resp.Location)
	}
}

func permLiveOA2AssertRedirectToRelogin(t *testing.T, env *permLiveOA2Env, resp permLiveOA2Resp, desc string) {
	t.Helper()
	reloginPrefix := env.Admin.Reverse("relogin")
	if resp.StatusCode != http.StatusSeeOther && resp.StatusCode != http.StatusFound {
		t.Errorf("%s: expected redirect (303/302) to relogin %q, got %d (Location=%q)", desc, reloginPrefix, resp.StatusCode, resp.Location)
		return
	}
	if !strings.HasPrefix(resp.Location, reloginPrefix) {
		t.Errorf("%s: expected redirect Location prefix %q, got %q", desc, reloginPrefix, resp.Location)
	}
}

func permLiveOA2AssertBlocked(t *testing.T, env *permLiveOA2Env, resp permLiveOA2Resp, desc string) {
	t.Helper()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
		return
	}
	loginPrefix := env.Admin.Reverse("login")
	reloginPrefix := env.Admin.Reverse("relogin")
	if (resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusSeeOther) &&
		(strings.HasPrefix(resp.Location, loginPrefix) || strings.HasPrefix(resp.Location, reloginPrefix)) {
		return
	}
	t.Errorf("%s: expected access blocked (401/403 or redirect to login/relogin), got %d (Location=%q)", desc, resp.StatusCode, resp.Location)
}

func permLiveOA2AssertSafeRedirect(t *testing.T, resp permLiveOA2Resp, evilHost, desc string) {
	t.Helper()
	loc := resp.Location
	if loc == "" {
		return
	}
	if strings.Contains(strings.ToLower(loc), strings.ToLower(evilHost)) ||
		strings.HasPrefix(loc, "//") ||
		strings.HasPrefix(strings.ToLower(loc), "http://") ||
		strings.HasPrefix(strings.ToLower(loc), "https://") {
		t.Errorf("%s: open redirect detected! Location=%q (status=%d)", desc, loc, resp.StatusCode)
	}
}

func permLiveOA2Count(t *testing.T, mdl attrs.Definer) int64 {
	t.Helper()
	cnt, err := queries.GetQuerySet(mdl).Count()
	if err != nil {
		t.Fatalf("Count(%T): %v", mdl, err)
	}
	return cnt
}

// ---------------------------------------------------------------------------
// 0. OpenAuth2 + AdminSite Startup Bug: ChooseUser References Nonexistent Field
// ---------------------------------------------------------------------------

func TestPermLiveOpenAuth2_BootstrapChooseUserFieldsValid(t *testing.T) {
	// Ensure *openauth2.User model metadata is registered via live openauth2 env.
	_ = permLiveOA2UseEnv(t)

	// Verify unmodified openauth2.ChooseUser.ListPage.Fields can build chooser routes
	// without failing FieldNotFound on *openauth2.User.
	// In production contrib/openauth2/openauth2.go:97, "Provider" is listed instead of
	// "ProviderName", which panics during admin.AdminSite.BuildRouting in any live app
	// combining openauth2 + admin.
	clone := &chooser.ChooserDefinition[users.User]{
		Title:         openauth2.ChooseUser.Title,
		Model:         openauth2.ChooseUser.Model,
		PreviewString: openauth2.ChooseUser.PreviewString,
		ListPage: &chooser.ChooserListPage[users.User]{
			Fields:       append([]string(nil), permLiveOA2OrigChooseUserFields...),
			SearchFields: openauth2.ChooseUser.ListPage.SearchFields,
			QuerySet:     openauth2.ChooseUser.ListPage.QuerySet,
		},
	}
	if err := clone.BuildRouting(mux.New()); err != nil {
		t.Errorf("OPENAUTH2+ADMIN STARTUP BUG: unmodified openauth2.ChooseUser.BuildRouting failed: %v (ListPage.Fields=%v)", err, permLiveOA2OrigChooseUserFields)
	}
}

// ---------------------------------------------------------------------------
// 1. Unauthenticated Requests Redirect to Login Across All Admin & OpenAuth2 Routes
// ---------------------------------------------------------------------------

func TestPermLiveOpenAuth2_UnauthenticatedRedirects(t *testing.T) {
	env := permLiveOA2UseEnv(t)

	targetUser := env.createUser(t, "unauth-target", "Target User", false, true)
	grp := env.createGroupWithPerms(t, "TargetGroup")
	perm := env.ensurePermission(t, "sample:perm")
	art := env.createArticle(t, "Unauth Article", "Body")

	anon := env.newClient(t)

	// Admin login view is public and renders real openauth2 AdminLoginHandler with provider buttons.
	loginURL := env.Admin.Reverse("login")
	loginResp := anon.get(loginURL)
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("unauthenticated GET %s: expected 200, got %d (Location=%q)", loginURL, loginResp.StatusCode, loginResp.Location)
	}
	if !strings.Contains(loginResp.Body, "/auth2/"+permLiveOA2ProviderName) ||
		!strings.Contains(loginResp.Body, "/auth2/"+permLiveOA2SecondaryProv) {
		t.Errorf("GET %s: expected both OAuth2 provider links in openauth2 AdminLoginHandler HTML", loginURL)
	}

	// Public /auth2/login route renders 200.
	pubLoginResp := anon.get("/auth2/login")
	if pubLoginResp.StatusCode != http.StatusOK || !strings.Contains(pubLoginResp.Body, "oauth2-public-login") {
		t.Errorf("GET /auth2/login: expected 200 with oauth2-public-login, got %d", pubLoginResp.StatusCode)
	}

	// All admin routes must redirect unauthenticated clients to /admin/login/.
	getRoutes := []struct {
		name string
		path string
	}{
		{"admin home", env.Admin.Reverse("home")},
		{"admin search", env.Admin.Reverse("search") + "?q=unauth"},
		{"admin relogin", env.Admin.Reverse("relogin")},
		{"admin logout GET", env.Admin.Reverse("logout")},
		{"openauth2 app index", env.Admin.Reverse("openauth2")},
		{"openauth2 users list", env.Admin.Reverse("openauth2:users")},
		{"openauth2 users list export", env.Admin.Reverse("openauth2:users") + "?_export=1"},
		{"openauth2 users edit", env.Admin.Reverse("openauth2:users:edit", targetUser.ID)},
		{"openauth2 users chooser list", env.Admin.Reverse("openauth2:users:chooser:list")},
		{"openauth2 users chooser create", env.Admin.Reverse("openauth2:users:chooser:create")},
		{"openauth2 groups list", env.modelURL(t, &users.Group{}, admin.URL_INDEX)},
		{"openauth2 groups add", env.modelURL(t, &users.Group{}, admin.URL_ADD)},
		{"openauth2 groups edit", env.modelURL(t, &users.Group{}, admin.URL_EDIT, grp.ID)},
		{"openauth2 groups delete", env.modelURL(t, &users.Group{}, admin.URL_DELETE, grp.ID)},
		{"openauth2 groups bulk delete", env.modelURL(t, &users.Group{}, admin.URL_BULK_DELETE) + fmt.Sprintf("?pk_list=%d", grp.ID)},
		{"openauth2 perms list", env.modelURL(t, &users.Permission{}, admin.URL_INDEX)},
		{"openauth2 perms add", env.modelURL(t, &users.Permission{}, admin.URL_ADD)},
		{"openauth2 perms edit", env.modelURL(t, &users.Permission{}, admin.URL_EDIT, perm.ID)},
		{"openauth2 perms delete", env.modelURL(t, &users.Permission{}, admin.URL_DELETE, perm.ID)},
		{"openauth2 perms bulk delete", env.modelURL(t, &users.Permission{}, admin.URL_BULK_DELETE) + fmt.Sprintf("?pk_list=%d", perm.ID)},
		{"articles app index", env.Admin.Reverse(permLiveOA2ArticlesApp)},
		{"articles list", env.modelURL(t, &permLiveOA2Article{}, admin.URL_INDEX)},
		{"articles add", env.modelURL(t, &permLiveOA2Article{}, admin.URL_ADD)},
		{"articles edit", env.modelURL(t, &permLiveOA2Article{}, admin.URL_EDIT, art.ID)},
		{"articles delete", env.modelURL(t, &permLiveOA2Article{}, admin.URL_DELETE, art.ID)},
		{"articles bulk delete", env.modelURL(t, &permLiveOA2Article{}, admin.URL_BULK_DELETE) + fmt.Sprintf("?pk_list=%d", art.ID)},
	}
	for _, tc := range getRoutes {
		resp := anon.get(tc.path)
		permLiveOA2AssertRedirectToLogin(t, env, resp, "unauth GET "+tc.name)
	}

	// Disallowed openauth2.User add/delete routes are not registered, so mux returns 404.
	for _, disallowedPath := range []string{
		env.Admin.Reverse("openauth2:users") + "add/",
		fmt.Sprintf("%s%d/delete/", env.Admin.Reverse("openauth2:users"), targetUser.ID),
	} {
		resp := anon.get(disallowedPath)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("unauth GET disallowed route %s: want 404, got %d", disallowedPath, resp.StatusCode)
		}
	}

	// Unauthenticated POSTs must also redirect to login and perform zero DB writes.
	grpCountBefore := permLiveOA2Count(t, &users.Group{})
	permCountBefore := permLiveOA2Count(t, &users.Permission{})
	artCountBefore := permLiveOA2Count(t, &permLiveOA2Article{})

	postCases := []struct {
		name string
		path string
		form url.Values
	}{
		{"admin logout POST", env.Admin.Reverse("logout"), url.Values{}},
		{"openauth2 users inline POST", env.Admin.Reverse("openauth2:users"), url.Values{
			fmt.Sprintf("row--%d-IsAdministrator", targetUser.ID): {"on"},
			fmt.Sprintf("row--%d-IsActive", targetUser.ID):        {"on"},
		}},
		{"openauth2 users edit POST", env.Admin.Reverse("openauth2:users:edit", targetUser.ID), url.Values{
			"IsAdministrator": {"on"},
			"IsActive":        {"on"},
		}},
		{"openauth2 groups add POST", env.modelURL(t, &users.Group{}, admin.URL_ADD), url.Values{
			"Name":        {"InjectedGroup"},
			"Description": {"Should fail"},
		}},
		{"openauth2 groups delete POST", env.modelURL(t, &users.Group{}, admin.URL_DELETE, grp.ID), url.Values{}},
		{"openauth2 perms add POST", env.modelURL(t, &users.Permission{}, admin.URL_ADD), url.Values{
			"Name":        {"injected:perm"},
			"Description": {"Should fail"},
		}},
		{"openauth2 perms delete POST", env.modelURL(t, &users.Permission{}, admin.URL_DELETE, perm.ID), url.Values{}},
		{"articles add POST", env.modelURL(t, &permLiveOA2Article{}, admin.URL_ADD), url.Values{
			"Title": {"Injected"},
			"Body":  {"Should fail"},
		}},
		{"articles delete POST", env.modelURL(t, &permLiveOA2Article{}, admin.URL_DELETE, art.ID), url.Values{}},
	}
	for _, tc := range postCases {
		resp := anon.post(tc.path, tc.form)
		permLiveOA2AssertRedirectToLogin(t, env, resp, "unauth POST "+tc.name)
	}

	// Verify DB completely unmodified.
	reloaded, err := openauth2.GetUserByID(context.Background(), targetUser.ID)
	if err != nil {
		t.Fatalf("reload target user: %v", err)
	}
	if reloaded.IsAdministrator {
		t.Errorf("unauthenticated POST mutated targetUser.IsAdministrator to true")
	}
	if permLiveOA2Count(t, &users.Group{}) != grpCountBefore {
		t.Errorf("unauthenticated POST altered groups table")
	}
	if permLiveOA2Count(t, &users.Permission{}) != permCountBefore {
		t.Errorf("unauthenticated POST altered permissions table")
	}
	if permLiveOA2Count(t, &permLiveOA2Article{}) != artCountBefore {
		t.Errorf("unauthenticated POST altered articles table")
	}
}

// ---------------------------------------------------------------------------
// 2. Full Live OAuth2 Login Flow, Default User Flags, and Logout Cookie Replay
// ---------------------------------------------------------------------------

func TestPermLiveOpenAuth2_FullOAuth2LoginFlowAndSessionLifecycle(t *testing.T) {
	env := permLiveOA2UseEnv(t)

	t.Run("NewOAuth2User_DefaultsNonAdmin_ThenPromoted_ThenLogoutInvalidatesCookieReplay", func(t *testing.T) {
		env.OAuthState.setIdentity("oauth-flow-user", "Flow User", "flow@example.com")
		c := env.newClient(t)

		// 1. Hitting /admin/ redirects to /admin/login/?_next=%2Fadmin%2F
		rHome := c.get(env.Admin.Reverse("home"))
		permLiveOA2AssertRedirectToLogin(t, env, rHome, "initial unauth /admin/")

		// 2. Follow /auth2/mockprov?_next=/admin/
		rAuth := c.get(fmt.Sprintf("/auth2/%s?_next=%s", permLiveOA2ProviderName, url.QueryEscape(env.Admin.Reverse("home"))))
		if rAuth.StatusCode != http.StatusFound {
			t.Fatalf("GET /auth2/%s: want 302, got %d", permLiveOA2ProviderName, rAuth.StatusCode)
		}
		authURL, err := url.Parse(rAuth.Location)
		if err != nil {
			t.Fatalf("parse authorize Location: %v", err)
		}
		if authURL.Query().Get("state") != permLiveOA2ExpectedState {
			t.Errorf("authorize state = %q, want %q", authURL.Query().Get("state"), permLiveOA2ExpectedState)
		}

		// 3. Complete callback -> creates openauth2.User and sets real scs session cookie.
		rCB := c.get(fmt.Sprintf("/auth2/%s/callback?code=live-code-1&state=%s", permLiveOA2ProviderName, permLiveOA2ExpectedState))
		if rCB.StatusCode != http.StatusSeeOther || rCB.Location != env.Admin.Reverse("home") {
			t.Fatalf("callback expected 303 -> %q, got %d -> %q", env.Admin.Reverse("home"), rCB.StatusCode, rCB.Location)
		}

		dbUser, err := openauth2.GetUserByIdentifier(context.Background(), permLiveOA2ProviderName, "oauth-flow-user")
		if err != nil {
			t.Fatalf("GetUserByIdentifier: %v", err)
		}
		if dbUser.IsAdministrator {
			t.Fatalf("newly OAuth2-created user must default to IsAdministrator=false")
		}
		if !dbUser.IsActive {
			t.Fatalf("newly OAuth2-created user should be IsActive=true when UserDefaultIsDisabled=false")
		}

		// 4. Newly logged-in non-admin is blocked from /admin/ -> redirected to /admin/relogin/.
		rBlocked := c.get(env.Admin.Reverse("home"))
		permLiveOA2AssertRedirectToRelogin(t, env, rBlocked, "newly created non-admin /admin/")

		// 5. Promote user to administrator in SQLite -> SAME session cookie immediately accesses /admin/.
		dbUser.IsAdministrator = true
		if _, err := queries.GetQuerySet(&openauth2.User{}).ExplicitSave().Select("IsAdministrator").Filter("ID", dbUser.ID).Update(dbUser); err != nil {
			t.Fatalf("promote user: %v", err)
		}
		rAllowed := c.get(env.Admin.Reverse("home"))
		if rAllowed.StatusCode != http.StatusOK {
			t.Fatalf("promoted admin GET /admin/: want 200, got %d (Location=%q)", rAllowed.StatusCode, rAllowed.Location)
		}

		// Capture raw session cookie before logout.
		preLogoutCookie := c.snapshotCookieHeader()
		if preLogoutCookie == "" {
			t.Fatalf("expected non-empty Cookie header before logout")
		}

		// 6. POST /admin/logout/ destroys session.
		rLogout := c.post(env.Admin.Reverse("logout"), nil)
		if rLogout.StatusCode != http.StatusSeeOther {
			t.Fatalf("POST /admin/logout/: want 303, got %d", rLogout.StatusCode)
		}

		// 7. Current client is logged out.
		permLiveOA2AssertRedirectToLogin(t, env, c.get(env.Admin.Reverse("home")), "post-logout client GET /admin/")

		// 8. Replaying old captured Cookie header MUST fail closed on GET & POST!
		grpBefore := permLiveOA2Count(t, &users.Group{})
		artBefore := permLiveOA2Count(t, &permLiveOA2Article{})

		permLiveOA2AssertRedirectToLogin(t, env,
			env.doWithRawCookie(t, http.MethodGet, env.Admin.Reverse("home"), preLogoutCookie, nil),
			"replayed cookie GET /admin/",
		)
		permLiveOA2AssertRedirectToLogin(t, env,
			env.doWithRawCookie(t, http.MethodGet, env.Admin.Reverse("openauth2"), preLogoutCookie, nil),
			"replayed cookie GET /admin/apps/openauth2/",
		)
		permLiveOA2AssertRedirectToLogin(t, env,
			env.doWithRawCookie(t, http.MethodGet, env.Admin.Reverse("openauth2:users"), preLogoutCookie, nil),
			"replayed cookie GET /admin/apps/openauth2/users/",
		)
		permLiveOA2AssertRedirectToLogin(t, env,
			env.doWithRawCookie(t, http.MethodPost, env.modelURL(t, &users.Group{}, admin.URL_ADD), preLogoutCookie, url.Values{
				"Name": {"ReplayGroup"},
			}),
			"replayed cookie POST groups add",
		)
		permLiveOA2AssertRedirectToLogin(t, env,
			env.doWithRawCookie(t, http.MethodPost, env.modelURL(t, &permLiveOA2Article{}, admin.URL_ADD), preLogoutCookie, url.Values{
				"Title": {"ReplayArticle"},
			}),
			"replayed cookie POST articles add",
		)
		if permLiveOA2Count(t, &users.Group{}) != grpBefore || permLiveOA2Count(t, &permLiveOA2Article{}) != artBefore {
			t.Errorf("replayed post-logout cookie mutated DB rows")
		}
	})

	t.Run("LogoutViaGETAdminLogoutAndOpenAuth2LogoutInvalidateReplay", func(t *testing.T) {
		adminUser := env.createUser(t, "logout-variants-admin", "Logout Admin", true, true)

		// Variant A: GET /admin/logout/
		c1 := env.loginUserViaOAuth2(t, adminUser)
		if r := c1.get(env.Admin.Reverse("home")); r.StatusCode != http.StatusOK {
			t.Fatalf("pre-GET-logout home: want 200, got %d", r.StatusCode)
		}
		cookie1 := c1.snapshotCookieHeader()
		rOut1 := c1.get(env.Admin.Reverse("logout"))
		if rOut1.StatusCode != http.StatusSeeOther {
			t.Fatalf("GET /admin/logout/: want 303, got %d", rOut1.StatusCode)
		}
		permLiveOA2AssertRedirectToLogin(t, env,
			env.doWithRawCookie(t, http.MethodGet, env.Admin.Reverse("home"), cookie1, nil),
			"replay cookie after GET /admin/logout/",
		)

		// Variant B: GET /auth2/logout
		c2 := env.loginUserViaOAuth2(t, adminUser)
		if r := c2.get(env.Admin.Reverse("home")); r.StatusCode != http.StatusOK {
			t.Fatalf("pre-auth2-logout home: want 200, got %d", r.StatusCode)
		}
		cookie2 := c2.snapshotCookieHeader()
		rOut2 := c2.get("/auth2/logout?_next=/")
		if rOut2.StatusCode != http.StatusSeeOther {
			t.Fatalf("GET /auth2/logout: want 303, got %d", rOut2.StatusCode)
		}
		permLiveOA2AssertRedirectToLogin(t, env,
			env.doWithRawCookie(t, http.MethodGet, env.Admin.Reverse("home"), cookie2, nil),
			"replay cookie after GET /auth2/logout",
		)
	})

	t.Run("UserDefaultIsDisabled_CreatedInactiveCannotAccessAdmin", func(t *testing.T) {
		env.OA2App.Config.UserDefaultIsDisabled = true
		defer func() { env.OA2App.Config.UserDefaultIsDisabled = false }()

		env.OAuthState.setIdentity("disabled-default-sub", "Disabled Default", "disabled@example.com")
		c := env.newClient(t)
		_ = c.get(fmt.Sprintf("/auth2/%s?_next=/admin/", permLiveOA2ProviderName))
		rCB := c.get(fmt.Sprintf("/auth2/%s/callback?code=c-dis&state=%s", permLiveOA2ProviderName, permLiveOA2ExpectedState))
		if rCB.StatusCode != http.StatusSeeOther {
			t.Fatalf("callback disabled user: want 303, got %d", rCB.StatusCode)
		}
		u, err := openauth2.GetUserByIdentifier(context.Background(), permLiveOA2ProviderName, "disabled-default-sub")
		if err != nil {
			t.Fatalf("lookup disabled user: %v", err)
		}
		if u.IsActive {
			t.Fatalf("expected IsActive=false when UserDefaultIsDisabled=true")
		}
		// openauth2.AddUserMiddleware filters IsActive=true -> treated as unauthenticated -> redirect to /admin/login/.
		permLiveOA2AssertRedirectToLogin(t, env, c.get(env.Admin.Reverse("home")), "inactive default user GET /admin/")
	})
}

// ---------------------------------------------------------------------------
// 3. Inactive, Deleted, Revoked-Admin, and Revoked-Perm Sessions Fail Closed
// ---------------------------------------------------------------------------

func TestPermLiveOpenAuth2_InactiveRevokedAndDeletedSessionFailClosed(t *testing.T) {
	env := permLiveOA2UseEnv(t)

	t.Run("DeactivatedAdminSessionFailsClosed", func(t *testing.T) {
		u := env.createUser(t, "deact-admin", "Deactivated Admin", true, true)
		c := env.loginUserViaOAuth2(t, u)

		// Confirm live session works before deactivation.
		if r := c.get(env.Admin.Reverse("home")); r.StatusCode != http.StatusOK {
			t.Fatalf("active admin home: want 200, got %d", r.StatusCode)
		}

		// Deactivate user in SQLite while keeping IsAdministrator=true and the SAME live session cookie!
		u.IsActive = false
		if _, err := queries.GetQuerySet(&openauth2.User{}).ExplicitSave().Select("IsActive").Filter("ID", u.ID).Update(u); err != nil {
			t.Fatalf("deactivate user: %v", err)
		}

		grpBefore := permLiveOA2Count(t, &users.Group{})
		artBefore := permLiveOA2Count(t, &permLiveOA2Article{})

		for _, tc := range []struct {
			name string
			path string
		}{
			{"home", env.Admin.Reverse("home")},
			{"search", env.Admin.Reverse("search") + "?q=deact"},
			{"relogin", env.Admin.Reverse("relogin")},
			{"openauth2 index", env.Admin.Reverse("openauth2")},
			{"users list", env.Admin.Reverse("openauth2:users")},
			{"users edit", env.Admin.Reverse("openauth2:users:edit", u.ID)},
			{"users chooser list", env.Admin.Reverse("openauth2:users:chooser:list")},
			{"groups list", env.modelURL(t, &users.Group{}, admin.URL_INDEX)},
			{"articles list", env.modelURL(t, &permLiveOA2Article{}, admin.URL_INDEX)},
		} {
			permLiveOA2AssertRedirectToLogin(t, env, c.get(tc.path), "deactivated admin GET "+tc.name)
		}

		// POST mutations must fail closed.
		permLiveOA2AssertRedirectToLogin(t, env, c.post(env.Admin.Reverse("openauth2:users:edit", u.ID), url.Values{
			"IsActive":        {"on"},
			"IsAdministrator": {"on"},
		}), "deactivated admin self-reactivate POST")
		permLiveOA2AssertRedirectToLogin(t, env, c.post(env.modelURL(t, &users.Group{}, admin.URL_ADD), url.Values{
			"Name": {"DeactGroup"},
		}), "deactivated admin groups add POST")
		permLiveOA2AssertRedirectToLogin(t, env, c.post(env.modelURL(t, &permLiveOA2Article{}, admin.URL_ADD), url.Values{
			"Title": {"DeactArticle"},
		}), "deactivated admin articles add POST")

		reloaded, _ := openauth2.GetUserByID(context.Background(), u.ID)
		if reloaded.IsActive {
			t.Errorf("deactivated admin re-activated themselves via stale session")
		}
		if permLiveOA2Count(t, &users.Group{}) != grpBefore || permLiveOA2Count(t, &permLiveOA2Article{}) != artBefore {
			t.Errorf("deactivated admin session mutated DB rows")
		}
	})

	t.Run("DeletedUserSessionFailsClosed", func(t *testing.T) {
		u := env.createUser(t, "deleted-admin", "Deleted Admin", true, true)
		c := env.loginUserViaOAuth2(t, u)

		if r := c.get(env.Admin.Reverse("home")); r.StatusCode != http.StatusOK {
			t.Fatalf("pre-delete home: want 200, got %d", r.StatusCode)
		}

		// Delete the openauth2.User from SQLite while keeping the live session cookie.
		if _, err := queries.GetQuerySet(&openauth2.User{}).Filter("ID", u.ID).Delete(); err != nil {
			t.Fatalf("delete user: %v", err)
		}

		grpBefore := permLiveOA2Count(t, &users.Group{})
		permLiveOA2AssertRedirectToLogin(t, env, c.get(env.Admin.Reverse("home")), "deleted user GET /admin/")
		permLiveOA2AssertRedirectToLogin(t, env, c.get(env.Admin.Reverse("openauth2")), "deleted user GET openauth2 index")
		permLiveOA2AssertRedirectToLogin(t, env, c.get(env.Admin.Reverse("openauth2:users")), "deleted user GET users list")
		permLiveOA2AssertRedirectToLogin(t, env, c.post(env.modelURL(t, &users.Group{}, admin.URL_ADD), url.Values{
			"Name": {"GhostGroup"},
		}), "deleted user POST groups add")

		if permLiveOA2Count(t, &users.Group{}) != grpBefore {
			t.Errorf("deleted user session created a group")
		}
	})

	t.Run("RevokedAdminFlagTakesEffectImmediatelyOnLiveSession", func(t *testing.T) {
		u := env.createUser(t, "demoted-admin", "Demoted Admin", true, true)
		c := env.loginUserViaOAuth2(t, u)

		if r := c.get(env.Admin.Reverse("openauth2")); r.StatusCode != http.StatusOK {
			t.Fatalf("pre-demotion openauth2 index: want 200, got %d", r.StatusCode)
		}

		// Demote user to non-admin with zero DB permissions, keeping IsActive=true and SAME cookie.
		u.IsAdministrator = false
		if _, err := queries.GetQuerySet(&openauth2.User{}).ExplicitSave().Select("IsAdministrator").Filter("ID", u.ID).Update(u); err != nil {
			t.Fatalf("demote admin: %v", err)
		}

		permLiveOA2AssertRedirectToRelogin(t, env, c.get(env.Admin.Reverse("home")), "demoted admin GET /admin/")
		permLiveOA2AssertRedirectToRelogin(t, env, c.get(env.Admin.Reverse("openauth2")), "demoted admin GET openauth2 index")
		permLiveOA2AssertRedirectToRelogin(t, env, c.get(env.Admin.Reverse("openauth2:users")), "demoted admin GET users list")
		permLiveOA2AssertRedirectToRelogin(t, env, c.get(env.modelURL(t, &permLiveOA2Article{}, admin.URL_INDEX)), "demoted admin GET articles list")
	})

	t.Run("InactiveExistingUserReloginViaOAuth2CallbackStillBlockedFromAdmin", func(t *testing.T) {
		// An existing admin user who has been deactivated (IsActive=false) completes a fresh OAuth2 callback.
		// Even after callback completes, IsActive must remain false and all admin endpoints must fail closed.
		inactiveAdmin := env.createUser(t, "inactive-relogin-admin", "Inactive Admin", true, false)
		c := env.loginUserViaOAuth2(t, inactiveAdmin)

		reloaded, err := openauth2.GetUserByID(context.Background(), inactiveAdmin.ID)
		if err != nil {
			t.Fatalf("reload inactive admin: %v", err)
		}
		if reloaded.IsActive {
			t.Errorf("OAuth2 callback reactivated inactive user %d", inactiveAdmin.ID)
		}
		permLiveOA2AssertRedirectToLogin(t, env, c.get(env.Admin.Reverse("home")), "inactive admin after callback GET /admin/")
		permLiveOA2AssertRedirectToLogin(t, env, c.get(env.Admin.Reverse("openauth2")), "inactive admin after callback GET openauth2 index")
		permLiveOA2AssertRedirectToLogin(t, env, c.get(env.Admin.Reverse("openauth2:users")), "inactive admin after callback GET users list")
	})

	t.Run("RevokedDirectAndGroupDBPermissionsTakeEffectImmediately", func(t *testing.T) {
		u := env.createUser(t, "revoked-perm-user", "Revoked Perm User", false, true)
		grp := env.createGroupWithPerms(t, "EditorialGroup", "admin:view_list", "admin:add")
		env.grantPerms(t, u, "admin:access_admin", "admin:view_app:openauth2")
		env.addUserToGroup(t, u, grp)

		c := env.loginUserViaOAuth2(t, u)

		// Verify permissions work before revocation.
		if r := c.get(env.Admin.Reverse("openauth2")); r.StatusCode != http.StatusOK {
			t.Fatalf("pre-revoke openauth2 index: want 200, got %d", r.StatusCode)
		}
		if r := c.get(env.Admin.Reverse("openauth2:users")); r.StatusCode != http.StatusOK {
			t.Fatalf("pre-revoke users list: want 200, got %d", r.StatusCode)
		}
		if r := c.get(env.modelURL(t, &permLiveOA2Article{}, admin.URL_ADD)); r.StatusCode != http.StatusOK {
			t.Fatalf("pre-revoke articles add: want 200, got %d", r.StatusCode)
		}

		// Remove user from group -> loses view_list & add immediately on SAME session cookie!
		env.removeUserFromGroup(t, u, grp)
		permLiveOA2AssertRedirectToRelogin(t, env, c.get(env.Admin.Reverse("openauth2:users")), "post-group-removal GET users list")
		permLiveOA2AssertRedirectToRelogin(t, env, c.get(env.modelURL(t, &permLiveOA2Article{}, admin.URL_ADD)), "post-group-removal GET articles add")
		// Still retains direct admin:view_app:openauth2 until revoked.
		if r := c.get(env.Admin.Reverse("openauth2")); r.StatusCode != http.StatusOK {
			t.Errorf("still has direct view_app:openauth2, expected 200, got %d", r.StatusCode)
		}

		// Now revoke all direct perms -> loses admin:access_admin and admin:view_app:openauth2 immediately.
		env.revokeAllUserPerms(t, u)
		permLiveOA2AssertRedirectToRelogin(t, env, c.get(env.Admin.Reverse("home")), "post-direct-revoke GET /admin/")
		permLiveOA2AssertRedirectToRelogin(t, env, c.get(env.Admin.Reverse("openauth2")), "post-direct-revoke GET openauth2 index")
	})
}

// ---------------------------------------------------------------------------
// 4. Authenticated Non-Admin User (IsAdministrator=false, Zero Perms) Blocked Everywhere
// ---------------------------------------------------------------------------

func TestPermLiveOpenAuth2_NonAdminBlockedFromAllAdminEndpoints(t *testing.T) {
	env := permLiveOA2UseEnv(t)

	nonAdmin := env.createUser(t, "plain-nonadmin", "Plain User", false, true)
	otherUser := env.createUser(t, "other-victim", "Other Victim", true, true)
	grp := env.createGroupWithPerms(t, "ProtectedGroup")
	perm := env.ensurePermission(t, "protected:perm")
	art := env.createArticle(t, "Protected Article", "Secret body")

	c := env.loginUserViaOAuth2(t, nonAdmin)

	// /admin/login/ when authenticated as non-admin redirects to /admin/relogin/.
	permLiveOA2AssertRedirectToRelogin(t, env, c.get(env.Admin.Reverse("login")), "non-admin GET /admin/login/")
	permLiveOA2AssertRedirectToRelogin(t, env, c.post(env.Admin.Reverse("login"), nil), "non-admin POST /admin/login/")

	// /admin/relogin/ returns 200 prompting relogin, without leaking admin data or sidebar apps.
	reloginResp := c.get(env.Admin.Reverse("relogin"))
	if reloginResp.StatusCode != http.StatusOK {
		t.Errorf("non-admin GET /admin/relogin/: want 200 relogin prompt, got %d (Location=%q)", reloginResp.StatusCode, reloginResp.Location)
	}
	if strings.Contains(reloginResp.Body, "Installed OAuth2 Providers") || strings.Contains(reloginResp.Body, "other-victim") {
		t.Errorf("non-admin /admin/relogin/ leaked protected admin content")
	}

	// All admin GET endpoints must redirect non-admin to /admin/relogin/.
	for _, tc := range []struct {
		name string
		path string
	}{
		{"admin home", env.Admin.Reverse("home")},
		{"admin search", env.Admin.Reverse("search") + "?q=other-victim"},
		{"openauth2 app index", env.Admin.Reverse("openauth2")},
		{"openauth2 users list", env.Admin.Reverse("openauth2:users")},
		{"openauth2 users export", env.Admin.Reverse("openauth2:users") + "?_export=1"},
		{"openauth2 users edit self", env.Admin.Reverse("openauth2:users:edit", nonAdmin.ID)},
		{"openauth2 users edit other", env.Admin.Reverse("openauth2:users:edit", otherUser.ID)},
		{"openauth2 users chooser list", env.Admin.Reverse("openauth2:users:chooser:list")},
		{"openauth2 users chooser create", env.Admin.Reverse("openauth2:users:chooser:create")},
		{"groups list", env.modelURL(t, &users.Group{}, admin.URL_INDEX)},
		{"groups add", env.modelURL(t, &users.Group{}, admin.URL_ADD)},
		{"groups edit", env.modelURL(t, &users.Group{}, admin.URL_EDIT, grp.ID)},
		{"groups delete", env.modelURL(t, &users.Group{}, admin.URL_DELETE, grp.ID)},
		{"groups bulk delete", env.modelURL(t, &users.Group{}, admin.URL_BULK_DELETE) + fmt.Sprintf("?pk_list=%d", grp.ID)},
		{"perms list", env.modelURL(t, &users.Permission{}, admin.URL_INDEX)},
		{"perms add", env.modelURL(t, &users.Permission{}, admin.URL_ADD)},
		{"perms edit", env.modelURL(t, &users.Permission{}, admin.URL_EDIT, perm.ID)},
		{"perms delete", env.modelURL(t, &users.Permission{}, admin.URL_DELETE, perm.ID)},
		{"perms bulk delete", env.modelURL(t, &users.Permission{}, admin.URL_BULK_DELETE) + fmt.Sprintf("?pk_list=%d", perm.ID)},
		{"articles app index", env.Admin.Reverse(permLiveOA2ArticlesApp)},
		{"articles list", env.modelURL(t, &permLiveOA2Article{}, admin.URL_INDEX)},
		{"articles add", env.modelURL(t, &permLiveOA2Article{}, admin.URL_ADD)},
		{"articles edit", env.modelURL(t, &permLiveOA2Article{}, admin.URL_EDIT, art.ID)},
		{"articles delete", env.modelURL(t, &permLiveOA2Article{}, admin.URL_DELETE, art.ID)},
		{"articles bulk delete", env.modelURL(t, &permLiveOA2Article{}, admin.URL_BULK_DELETE) + fmt.Sprintf("?pk_list=%d", art.ID)},
	} {
		resp := c.get(tc.path)
		permLiveOA2AssertRedirectToRelogin(t, env, resp, "non-admin GET "+tc.name)
		if strings.Contains(resp.Body, "Installed OAuth2 Providers") || strings.Contains(resp.Body, "Secret body") {
			t.Errorf("non-admin GET %s leaked body content despite block", tc.name)
		}
	}

	// All admin POST endpoints must also be blocked with zero DB mutations.
	grpBefore := permLiveOA2Count(t, &users.Group{})
	permBefore := permLiveOA2Count(t, &users.Permission{})
	artBefore := permLiveOA2Count(t, &permLiveOA2Article{})

	for _, tc := range []struct {
		name string
		path string
		form url.Values
	}{
		{"users inline edit POST", env.Admin.Reverse("openauth2:users"), url.Values{
			fmt.Sprintf("row--%d-IsAdministrator", nonAdmin.ID): {"on"},
			fmt.Sprintf("row--%d-IsActive", nonAdmin.ID):        {"on"},
		}},
		{"users self edit POST", env.Admin.Reverse("openauth2:users:edit", nonAdmin.ID), url.Values{
			"IsAdministrator": {"on"},
			"IsActive":        {"on"},
		}},
		{"users other edit POST", env.Admin.Reverse("openauth2:users:edit", otherUser.ID), url.Values{
			"IsAdministrator": {""},
			"IsActive":        {""},
		}},
		{"groups add POST", env.modelURL(t, &users.Group{}, admin.URL_ADD), url.Values{"Name": {"BlockedGrp"}}},
		{"groups edit POST", env.modelURL(t, &users.Group{}, admin.URL_EDIT, grp.ID), url.Values{"Name": {"HackedGrp"}}},
		{"groups delete POST", env.modelURL(t, &users.Group{}, admin.URL_DELETE, grp.ID), url.Values{}},
		{"groups bulk delete POST", env.modelURL(t, &users.Group{}, admin.URL_BULK_DELETE) + fmt.Sprintf("?pk_list=%d", grp.ID), url.Values{}},
		{"perms add POST", env.modelURL(t, &users.Permission{}, admin.URL_ADD), url.Values{"Name": {"blocked:perm"}}},
		{"perms edit POST", env.modelURL(t, &users.Permission{}, admin.URL_EDIT, perm.ID), url.Values{"Name": {"hacked:perm"}}},
		{"perms delete POST", env.modelURL(t, &users.Permission{}, admin.URL_DELETE, perm.ID), url.Values{}},
		{"articles add POST", env.modelURL(t, &permLiveOA2Article{}, admin.URL_ADD), url.Values{"Title": {"BlockedArt"}}},
		{"articles edit POST", env.modelURL(t, &permLiveOA2Article{}, admin.URL_EDIT, art.ID), url.Values{"Title": {"HackedArt"}}},
		{"articles delete POST", env.modelURL(t, &permLiveOA2Article{}, admin.URL_DELETE, art.ID), url.Values{}},
	} {
		permLiveOA2AssertRedirectToRelogin(t, env, c.post(tc.path, tc.form), "non-admin POST "+tc.name)
	}

	reloadedSelf, _ := openauth2.GetUserByID(context.Background(), nonAdmin.ID)
	reloadedOther, _ := openauth2.GetUserByID(context.Background(), otherUser.ID)
	if reloadedSelf.IsAdministrator {
		t.Errorf("non-admin escalated own IsAdministrator to true")
	}
	if !reloadedOther.IsActive || !reloadedOther.IsAdministrator {
		t.Errorf("non-admin modified otherUser flags: active=%v admin=%v", reloadedOther.IsActive, reloadedOther.IsAdministrator)
	}
	if permLiveOA2Count(t, &users.Group{}) != grpBefore || permLiveOA2Count(t, &users.Permission{}) != permBefore || permLiveOA2Count(t, &permLiveOA2Article{}) != artBefore {
		t.Errorf("non-admin POSTs modified DB counts")
	}
}

// ---------------------------------------------------------------------------
// 5. Admin (Zero/Selective/Full Perms) & Delegated Non-Superuser Permission Matrix
// ---------------------------------------------------------------------------

func TestPermLiveOpenAuth2_AdminAndDelegatedPermissionMatrix(t *testing.T) {
	env := permLiveOA2UseEnv(t)

	t.Run("SuperuserWithZeroDBPermsHasFullAccess", func(t *testing.T) {
		su := env.createUser(t, "su-zero-db-perms", "Superuser Zero", true, true)
		other := env.createUser(t, "su-other", "Other User", false, true)
		art := env.createArticle(t, "SU Article", "Initial")
		c := env.loginUserViaOAuth2(t, su)

		// Home + sidebar + Edit Account footer link.
		homeResp := c.get(env.Admin.Reverse("home"))
		if homeResp.StatusCode != http.StatusOK {
			t.Fatalf("superuser GET /admin/: want 200, got %d", homeResp.StatusCode)
		}
		doc, err := goquery.NewDocumentFromReader(strings.NewReader(homeResp.Body))
		if err != nil {
			t.Fatalf("parse home HTML: %v", err)
		}
		if doc.Find(fmt.Sprintf(`a[href="%s"]`, env.Admin.Reverse("openauth2:users:edit", su.ID))).Length() == 0 {
			t.Errorf("superuser home missing footer Edit Account link to %s", env.Admin.Reverse("openauth2:users:edit", su.ID))
		}
		if doc.Find(fmt.Sprintf(`a[href="%s"]`, env.Admin.Reverse("openauth2"))).Length() == 0 {
			t.Errorf("superuser home missing sidebar openauth2 link")
		}

		// /admin/login/ and /admin/relogin/ redirect active superuser straight to /admin/.
		if r := c.get(env.Admin.Reverse("login")); r.StatusCode != http.StatusSeeOther || r.Location != env.Admin.Reverse("home") {
			t.Errorf("superuser GET /admin/login/: want 303 -> home, got %d -> %q", r.StatusCode, r.Location)
		}
		if r := c.get(env.Admin.Reverse("relogin")); r.StatusCode != http.StatusSeeOther || r.Location != env.Admin.Reverse("home") {
			t.Errorf("superuser GET /admin/relogin/: want 303 -> home, got %d -> %q", r.StatusCode, r.Location)
		}

		// All openauth2 & secondary app views succeed with 200.
		for _, tc := range []struct {
			name string
			path string
		}{
			{"openauth2 index", env.Admin.Reverse("openauth2")},
			{"users list", env.Admin.Reverse("openauth2:users")},
			{"users edit", env.Admin.Reverse("openauth2:users:edit", other.ID)},
			{"users chooser list", env.Admin.Reverse("openauth2:users:chooser:list")},
			{"groups list", env.modelURL(t, &users.Group{}, admin.URL_INDEX)},
			{"groups add", env.modelURL(t, &users.Group{}, admin.URL_ADD)},
			{"perms list", env.modelURL(t, &users.Permission{}, admin.URL_INDEX)},
			{"perms add", env.modelURL(t, &users.Permission{}, admin.URL_ADD)},
			{"articles index", env.Admin.Reverse(permLiveOA2ArticlesApp)},
			{"articles list", env.modelURL(t, &permLiveOA2Article{}, admin.URL_INDEX)},
			{"articles edit", env.modelURL(t, &permLiveOA2Article{}, admin.URL_EDIT, art.ID)},
			{"search", env.Admin.Reverse("search") + "?q=su-other"},
		} {
			r := c.get(tc.path)
			if r.StatusCode != http.StatusOK {
				t.Errorf("superuser GET %s: want 200, got %d (Location=%q)", tc.name, r.StatusCode, r.Location)
			}
		}

		// Export works for superuser.
		expResp := c.get(env.Admin.Reverse("openauth2:users") + "?_export=1")
		if expResp.StatusCode != http.StatusOK || !strings.Contains(expResp.Header.Get("Content-Disposition"), "attachment") {
			t.Errorf("superuser export: want 200 attachment, got %d Content-Disposition=%q", expResp.StatusCode, expResp.Header.Get("Content-Disposition"))
		}

		// Full CRUD on openauth2 groups & permissions succeeds.
		rAddGrp := c.post(env.modelURL(t, &users.Group{}, admin.URL_ADD), url.Values{
			"Name":        {"SUGroup"},
			"Description": {"Created by superuser"},
		})
		if rAddGrp.StatusCode != http.StatusSeeOther && rAddGrp.StatusCode != http.StatusFound {
			t.Fatalf("superuser POST groups add: want 302/303, got %d", rAddGrp.StatusCode)
		}
		grpRow, err := queries.GetQuerySet(&users.Group{}).Filter("Name", "SUGroup").Get()
		if err != nil {
			t.Fatalf("expected SUGroup in DB: %v", err)
		}
		rDelGrp := c.post(env.modelURL(t, &users.Group{}, admin.URL_DELETE, grpRow.Object.ID), url.Values{})
		if rDelGrp.StatusCode != http.StatusSeeOther && rDelGrp.StatusCode != http.StatusFound {
			t.Errorf("superuser POST groups delete: want 302/303, got %d", rDelGrp.StatusCode)
		}
	})

	t.Run("SuperuserWithSelectiveAndFullDBPerms", func(t *testing.T) {
		suSel := env.createUser(t, "su-selective", "SU Selective", true, true)
		env.grantPerms(t, suSel, "admin:access_admin", "admin:view_list")
		cSel := env.loginUserViaOAuth2(t, suSel)
		if r := cSel.get(env.Admin.Reverse("openauth2")); r.StatusCode != http.StatusOK {
			t.Errorf("superuser+selective perms GET openauth2 index: want 200, got %d", r.StatusCode)
		}
		if r := cSel.post(env.modelURL(t, &users.Permission{}, admin.URL_ADD), url.Values{
			"Name":        {"su:sel_perm"},
			"Description": {""},
		}); r.StatusCode != http.StatusSeeOther {
			t.Errorf("superuser+selective perms POST perms add: want 303, got %d", r.StatusCode)
		}

		suFull := env.createUser(t, "su-full", "SU Full", true, true)
		env.grantPerms(t, suFull,
			"admin:access_admin", "admin:view_app:openauth2", "admin:view_app:"+permLiveOA2ArticlesApp,
			"admin:view_list", "admin:add", "admin:edit", "admin:delete", "admin:export",
		)
		cFull := env.loginUserViaOAuth2(t, suFull)
		if r := cFull.get(env.Admin.Reverse("openauth2:users")); r.StatusCode != http.StatusOK {
			t.Errorf("superuser+full perms GET users list: want 200, got %d", r.StatusCode)
		}
	})

	t.Run("AccessAdminOnly_CanViewHome_HidesMenus_BlockedFromAllAppsAndModels", func(t *testing.T) {
		u := env.createUser(t, "bare-access", "Bare Access", false, true)
		env.grantPerms(t, u, "admin:access_admin")
		grp := env.createGroupWithPerms(t, "BareTestGroup")
		perm := env.ensurePermission(t, "bare:perm")
		art := env.createArticle(t, "Bare Article", "Body")

		c := env.loginUserViaOAuth2(t, u)

		homeResp := c.get(env.Admin.Reverse("home"))
		if homeResp.StatusCode != http.StatusOK {
			t.Fatalf("access_admin-only GET /admin/: want 200, got %d", homeResp.StatusCode)
		}
		doc, err := goquery.NewDocumentFromReader(strings.NewReader(homeResp.Body))
		if err != nil {
			t.Fatalf("parse home HTML: %v", err)
		}
		// Sidebar must hide openauth2 & oa2_articles (no view_app perm) and footer must hide Edit Account (no edit perm).
		if doc.Find(fmt.Sprintf(`a[href="%s"]`, env.Admin.Reverse("openauth2"))).Length() > 0 {
			t.Errorf("access_admin-only home exposed openauth2 sidebar link without admin:view_app:openauth2")
		}
		if doc.Find(fmt.Sprintf(`a[href="%s"]`, env.Admin.Reverse(permLiveOA2ArticlesApp))).Length() > 0 {
			t.Errorf("access_admin-only home exposed oa2_articles sidebar link without admin:view_app:oa2_articles")
		}
		if doc.Find(fmt.Sprintf(`a[href="%s"]`, env.Admin.Reverse("openauth2:users:edit", u.ID))).Length() > 0 {
			t.Errorf("access_admin-only home exposed Edit Account link without admin:edit")
		}

		// Blocked from app indexes, model lists, edits, adds, deletes, bulk-deletes, and chooser.
		for _, tc := range []struct {
			name string
			path string
		}{
			{"openauth2 app index", env.Admin.Reverse("openauth2")},
			{"articles app index", env.Admin.Reverse(permLiveOA2ArticlesApp)},
			{"users list", env.Admin.Reverse("openauth2:users")},
			{"users edit", env.Admin.Reverse("openauth2:users:edit", u.ID)},
			{"groups list", env.modelURL(t, &users.Group{}, admin.URL_INDEX)},
			{"groups add", env.modelURL(t, &users.Group{}, admin.URL_ADD)},
			{"groups edit", env.modelURL(t, &users.Group{}, admin.URL_EDIT, grp.ID)},
			{"groups delete", env.modelURL(t, &users.Group{}, admin.URL_DELETE, grp.ID)},
			{"groups bulk delete", env.modelURL(t, &users.Group{}, admin.URL_BULK_DELETE) + fmt.Sprintf("?pk_list=%d", grp.ID)},
			{"perms list", env.modelURL(t, &users.Permission{}, admin.URL_INDEX)},
			{"perms add", env.modelURL(t, &users.Permission{}, admin.URL_ADD)},
			{"perms edit", env.modelURL(t, &users.Permission{}, admin.URL_EDIT, perm.ID)},
			{"perms delete", env.modelURL(t, &users.Permission{}, admin.URL_DELETE, perm.ID)},
			{"articles list", env.modelURL(t, &permLiveOA2Article{}, admin.URL_INDEX)},
			{"articles add", env.modelURL(t, &permLiveOA2Article{}, admin.URL_ADD)},
			{"articles edit", env.modelURL(t, &permLiveOA2Article{}, admin.URL_EDIT, art.ID)},
			{"articles delete", env.modelURL(t, &permLiveOA2Article{}, admin.URL_DELETE, art.ID)},
		} {
			permLiveOA2AssertRedirectToRelogin(t, env, c.get(tc.path), "access_admin-only GET "+tc.name)
		}

		// Chooser list returns 403 Forbidden without admin:view_list.
		rChooser := c.get(env.Admin.Reverse("openauth2:users:chooser:list"))
		if rChooser.StatusCode != http.StatusForbidden {
			t.Errorf("access_admin-only GET users chooser list: want 403, got %d", rChooser.StatusCode)
		}
	})

	t.Run("SelectivePerms_ViewApp_ViewList_Add_Edit_Delete_Export", func(t *testing.T) {
		grpSeed := env.createGroupWithPerms(t, "SelectiveSeedGroup")
		permSeed := env.ensurePermission(t, "selective:seed")
		artSeed := env.createArticle(t, "Selective Seed Article", "Seed")

		// 1. view_app:openauth2 only (NOT oa2_articles, NOT view_list)
		uApp := env.createUser(t, "sel-viewapp", "ViewApp User", false, true)
		env.grantPerms(t, uApp, "admin:access_admin", "admin:view_app:openauth2")
		cApp := env.loginUserViaOAuth2(t, uApp)
		rOA2Idx := cApp.get(env.Admin.Reverse("openauth2"))
		if rOA2Idx.StatusCode != http.StatusOK || !strings.Contains(rOA2Idx.Body, "Installed OAuth2 Providers") {
			t.Errorf("view_app:openauth2 GET openauth2 index: want 200 with providerComponent, got %d", rOA2Idx.StatusCode)
		}
		permLiveOA2AssertRedirectToRelogin(t, env, cApp.get(env.Admin.Reverse(permLiveOA2ArticlesApp)), "view_app:openauth2 GET articles index")
		permLiveOA2AssertRedirectToRelogin(t, env, cApp.get(env.Admin.Reverse("openauth2:users")), "view_app:openauth2 GET users list")

		// 2. view_list only (NO add, NO edit, NO delete, NO export)
		uList := env.createUser(t, "sel-viewlist", "ViewList User", false, true)
		env.grantPerms(t, uList, "admin:access_admin", "admin:view_app:openauth2", "admin:view_list")
		cList := env.loginUserViaOAuth2(t, uList)
		if r := cList.get(env.Admin.Reverse("openauth2:users")); r.StatusCode != http.StatusOK {
			t.Errorf("view_list GET users list: want 200, got %d", r.StatusCode)
		}
		if r := cList.get(env.Admin.Reverse("openauth2:users:chooser:list")); r.StatusCode != http.StatusOK {
			t.Errorf("view_list GET users chooser list: want 200, got %d", r.StatusCode)
		}
		if r := cList.get(env.modelURL(t, &users.Group{}, admin.URL_INDEX)); r.StatusCode != http.StatusOK {
			t.Errorf("view_list GET groups list: want 200, got %d", r.StatusCode)
		}
		// Export without admin:export must NOT send attachment.
		rNoExp := cList.get(env.Admin.Reverse("openauth2:users") + "?_export=1")
		if strings.Contains(rNoExp.Header.Get("Content-Disposition"), "attachment") {
			t.Errorf("view_list without admin:export got export attachment: %q", rNoExp.Header.Get("Content-Disposition"))
		}
		permLiveOA2AssertRedirectToRelogin(t, env, cList.get(env.modelURL(t, &users.Group{}, admin.URL_ADD)), "view_list GET groups add")
		permLiveOA2AssertRedirectToRelogin(t, env, cList.post(env.modelURL(t, &users.Group{}, admin.URL_ADD), url.Values{"Name": {"NoAdd"}}), "view_list POST groups add")
		permLiveOA2AssertRedirectToRelogin(t, env, cList.get(env.modelURL(t, &users.Group{}, admin.URL_EDIT, grpSeed.ID)), "view_list GET groups edit")
		permLiveOA2AssertRedirectToRelogin(t, env, cList.get(env.modelURL(t, &users.Group{}, admin.URL_DELETE, grpSeed.ID)), "view_list GET groups delete")
		permLiveOA2AssertRedirectToRelogin(t, env, cList.get(env.Admin.Reverse("openauth2:users:edit", uList.ID)), "view_list GET users edit")

		// 3. add only (NO list, NO edit, NO delete)
		uAdd := env.createUser(t, "sel-add", "Add User", false, true)
		env.grantPerms(t, uAdd, "admin:access_admin", "admin:add")
		cAdd := env.loginUserViaOAuth2(t, uAdd)
		if r := cAdd.get(env.modelURL(t, &users.Group{}, admin.URL_ADD)); r.StatusCode != http.StatusOK {
			t.Errorf("add-only GET groups add: want 200, got %d", r.StatusCode)
		}
		if r := cAdd.post(env.modelURL(t, &users.Group{}, admin.URL_ADD), url.Values{
			"Name":        {"AddedByDelegated"},
			"Description": {""},
		}); r.StatusCode != http.StatusSeeOther {
			t.Errorf("add-only POST groups add: want 303, got %d", r.StatusCode)
		}
		permLiveOA2AssertRedirectToRelogin(t, env, cAdd.get(env.modelURL(t, &users.Group{}, admin.URL_INDEX)), "add-only GET groups list")
		permLiveOA2AssertRedirectToRelogin(t, env, cAdd.get(env.modelURL(t, &users.Group{}, admin.URL_EDIT, grpSeed.ID)), "add-only GET groups edit")
		permLiveOA2AssertRedirectToRelogin(t, env, cAdd.get(env.modelURL(t, &users.Group{}, admin.URL_DELETE, grpSeed.ID)), "add-only GET groups delete")

		// 4. edit only (NO add, NO delete)
		uEdit := env.createUser(t, "sel-edit", "Edit User", false, true)
		env.grantPerms(t, uEdit, "admin:access_admin", "admin:edit")
		cEdit := env.loginUserViaOAuth2(t, uEdit)
		if r := cEdit.get(env.modelURL(t, &users.Permission{}, admin.URL_EDIT, permSeed.ID)); r.StatusCode != http.StatusOK {
			t.Errorf("edit-only GET perms edit: want 200, got %d", r.StatusCode)
		}
		if r := cEdit.post(env.modelURL(t, &users.Permission{}, admin.URL_EDIT, permSeed.ID), url.Values{
			"Name":        {"selective:seed"},
			"Description": {"Updated by delegated editor"},
		}); r.StatusCode != http.StatusSeeOther {
			t.Errorf("edit-only POST perms edit: want 303, got %d", r.StatusCode)
		}
		permLiveOA2AssertRedirectToRelogin(t, env, cEdit.get(env.modelURL(t, &users.Permission{}, admin.URL_ADD)), "edit-only GET perms add")
		permLiveOA2AssertRedirectToRelogin(t, env, cEdit.get(env.modelURL(t, &users.Permission{}, admin.URL_DELETE, permSeed.ID)), "edit-only GET perms delete")

		// 5. delete only (NO list, NO add, NO edit)
		uDel := env.createUser(t, "sel-del", "Delete User", false, true)
		env.grantPerms(t, uDel, "admin:access_admin", "admin:delete")
		cDel := env.loginUserViaOAuth2(t, uDel)
		delArt := env.createArticle(t, "Deletable Article", "Bye")
		if r := cDel.get(env.modelURL(t, &permLiveOA2Article{}, admin.URL_DELETE, delArt.ID)); r.StatusCode != http.StatusOK {
			t.Errorf("delete-only GET articles delete: want 200, got %d", r.StatusCode)
		}
		if r := cDel.post(env.modelURL(t, &permLiveOA2Article{}, admin.URL_DELETE, delArt.ID), url.Values{}); r.StatusCode != http.StatusSeeOther {
			t.Errorf("delete-only POST articles delete: want 303, got %d", r.StatusCode)
		}
		permLiveOA2AssertRedirectToRelogin(t, env, cDel.get(env.modelURL(t, &permLiveOA2Article{}, admin.URL_EDIT, artSeed.ID)), "delete-only GET articles edit")
		permLiveOA2AssertRedirectToRelogin(t, env, cDel.get(env.modelURL(t, &permLiveOA2Article{}, admin.URL_ADD)), "delete-only GET articles add")

		// 6. export perm allows attachment download.
		uExp := env.createUser(t, "sel-export", "Export User", false, true)
		env.grantPerms(t, uExp, "admin:access_admin", "admin:view_app:openauth2", "admin:view_list", "admin:export")
		cExp := env.loginUserViaOAuth2(t, uExp)
		rExp := cExp.get(env.Admin.Reverse("openauth2:users") + "?_export=1")
		if rExp.StatusCode != http.StatusOK || !strings.Contains(rExp.Header.Get("Content-Disposition"), "attachment") {
			t.Errorf("with admin:export GET users?_export=1: want 200 attachment, got %d Content-Disposition=%q", rExp.StatusCode, rExp.Header.Get("Content-Disposition"))
		}
	})

	t.Run("GroupInheritedPermissionsAndFullDelegatedPerms", func(t *testing.T) {
		u := env.createUser(t, "group-full-user", "Group Full User", false, true)
		fullGrp := env.createGroupWithPerms(t, "FullDelegatedGroup",
			"admin:access_admin",
			"admin:view_app:openauth2",
			"admin:view_app:"+permLiveOA2ArticlesApp,
			"admin:view_list",
			"admin:add",
			"admin:edit",
			"admin:delete",
			"admin:bulk_actions",
			"admin:export",
		)
		env.addUserToGroup(t, u, fullGrp)
		c := env.loginUserViaOAuth2(t, u)

		// Verify group-inherited permissions work end-to-end across openauth2 & articles CRUD including bulk delete.
		if r := c.get(env.Admin.Reverse("openauth2")); r.StatusCode != http.StatusOK {
			t.Errorf("group-full GET openauth2 index: want 200, got %d", r.StatusCode)
		}
		if r := c.get(env.Admin.Reverse(permLiveOA2ArticlesApp)); r.StatusCode != http.StatusOK {
			t.Errorf("group-full GET articles index: want 200, got %d", r.StatusCode)
		}
		b1 := env.createGroupWithPerms(t, "BulkDelGrp1")
		b2 := env.createGroupWithPerms(t, "BulkDelGrp2")
		bulkURL := fmt.Sprintf("%s?pk_list=%d&pk_list=%d", env.modelURL(t, &users.Group{}, admin.URL_BULK_DELETE), b1.ID, b2.ID)
		if r := c.get(bulkURL); r.StatusCode != http.StatusOK {
			t.Errorf("group-full GET groups bulk delete: want 200, got %d", r.StatusCode)
		}
		if r := c.post(bulkURL, url.Values{}); r.StatusCode != http.StatusSeeOther {
			t.Errorf("group-full POST groups bulk delete: want 303, got %d", r.StatusCode)
		}
		cnt, _ := queries.GetQuerySet(&users.Group{}).Filter("ID__in", b1.ID, b2.ID).Count()
		if cnt != 0 {
			t.Errorf("expected both bulk-deleted groups removed from DB, remaining=%d", cnt)
		}
	})
}

// ---------------------------------------------------------------------------
// 6. OpenAuth2 Custom Admin Views, Provider Component, Chooser & Disallowed Routes
// ---------------------------------------------------------------------------

func TestPermLiveOpenAuth2_OpenAuth2AdminViewsAndComponents(t *testing.T) {
	env := permLiveOA2UseEnv(t)

	su := env.createUser(t, "oa2-views-su", "Views Superuser", true, true)
	other := env.createUser(t, "oa2-views-other", "Other OA2 User", false, true)
	bare := env.createUser(t, "oa2-views-bare", "Bare Access", false, true)
	env.grantPerms(t, bare, "admin:access_admin")
	viewer := env.createUser(t, "oa2-views-viewer", "List Viewer", false, true)
	env.grantPerms(t, viewer, "admin:access_admin", "admin:view_list")
	appViewer := env.createUser(t, "oa2-views-app", "App Viewer", false, true)
	env.grantPerms(t, appViewer, "admin:access_admin", "admin:view_app:openauth2")

	cSU := env.loginUserViaOAuth2(t, su)
	cBare := env.loginUserViaOAuth2(t, bare)
	cViewer := env.loginUserViaOAuth2(t, viewer)
	cAppViewer := env.loginUserViaOAuth2(t, appViewer)

	t.Run("ProviderComponentOnOpenAuth2AppIndex", func(t *testing.T) {
		indexURL := env.Admin.Reverse("openauth2")

		// Denied for access_admin only and view_list only.
		permLiveOA2AssertRedirectToRelogin(t, env, cBare.get(indexURL), "bare GET openauth2 index")
		permLiveOA2AssertRedirectToRelogin(t, env, cViewer.get(indexURL), "view_list GET openauth2 index")

		// POST to app index is denied for unauthorized users and does not 500 for superuser.
		permLiveOA2AssertRedirectToRelogin(t, env, cBare.post(indexURL, nil), "bare POST openauth2 index")
		permLiveOA2AssertRedirectToRelogin(t, env, cViewer.post(indexURL, nil), "view_list POST openauth2 index")
		if rPostSU := cSU.post(indexURL, nil); rPostSU.StatusCode != http.StatusOK && rPostSU.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("superuser POST openauth2 index: want 200 or 405, got %d", rPostSU.StatusCode)
		}

		// Allowed for admin:view_app:openauth2 and superuser; renders providerComponent & links.
		for label, client := range map[string]*permLiveOA2Client{
			"appViewer": cAppViewer,
			"superuser": cSU,
		} {
			r := client.get(indexURL)
			if r.StatusCode != http.StatusOK {
				t.Fatalf("%s GET openauth2 index: want 200, got %d", label, r.StatusCode)
			}
			for _, want := range []string{
				"Installed OAuth2 Providers",
				"Mock OAuth2",
				"Secondary Provider",
				"https://docs.mockprov.example",
				"https://privacy.mockprov.example",
				"oauth2/admin/css/providers.css",
			} {
				if !strings.Contains(r.Body, want) {
					t.Errorf("%s openauth2 index missing %q", label, want)
				}
			}
		}

		// Provider CSS static asset registered by openauth2 serves 200.
		cssResp := cSU.get(django.Static("oauth2/admin/css/providers.css"))
		if cssResp.StatusCode != http.StatusOK || len(cssResp.Body) == 0 {
			t.Errorf("GET providers.css: want 200 non-empty, got %d len=%d", cssResp.StatusCode, len(cssResp.Body))
		}
	})

	t.Run("ChooseUser_ListAndCreatePermissions", func(t *testing.T) {
		listURL := env.Admin.Reverse("openauth2:users:chooser:list")
		createURL := env.Admin.Reverse("openauth2:users:chooser:create")

		// Bare access_admin (no view_list) -> 403 Forbidden.
		if r := cBare.get(listURL); r.StatusCode != http.StatusForbidden {
			t.Errorf("bare GET chooser list: want 403, got %d", r.StatusCode)
		}
		if r := cBare.post(listURL, nil); r.StatusCode != http.StatusForbidden {
			t.Errorf("bare POST chooser list: want 403, got %d", r.StatusCode)
		}

		// view_list user -> 200 JSON excluding self, including other users.
		rViewer := cViewer.get(listURL)
		if rViewer.StatusCode != http.StatusOK {
			t.Fatalf("viewer GET chooser list: want 200, got %d (body=%s)", rViewer.StatusCode, rViewer.Body)
		}
		if strings.Contains(rViewer.Body, viewer.UniqueIdentifier) {
			t.Errorf("openauth2 ChooseUser should exclude current user %q from chooser list", viewer.UniqueIdentifier)
		}
		if !strings.Contains(rViewer.Body, other.UniqueIdentifier) {
			t.Errorf("openauth2 ChooseUser missing other user %q in chooser list", other.UniqueIdentifier)
		}

		// Superuser -> 200 JSON excluding self.
		rSU := cSU.get(listURL)
		if rSU.StatusCode != http.StatusOK || strings.Contains(rSU.Body, su.UniqueIdentifier) {
			t.Errorf("superuser GET chooser list: status=%d containsSelf=%v", rSU.StatusCode, strings.Contains(rSU.Body, su.UniqueIdentifier))
		}

		// Chooser create is disabled (CreatePage == nil) -> 403 Forbidden for ALL authenticated users (even superuser!).
		for label, client := range map[string]*permLiveOA2Client{
			"bare":      cBare,
			"viewer":    cViewer,
			"superuser": cSU,
		} {
			if r := client.get(createURL); r.StatusCode != http.StatusForbidden {
				t.Errorf("%s GET chooser create: want 403, got %d", label, r.StatusCode)
			}
			if r := client.post(createURL, url.Values{"UniqueIdentifier": {"forged"}}); r.StatusCode != http.StatusForbidden {
				t.Errorf("%s POST chooser create: want 403, got %d", label, r.StatusCode)
			}
		}
	})

	t.Run("DisallowCreateAndDisallowDeleteRoutesOnOpenAuth2User", func(t *testing.T) {
		usersBase := env.Admin.Reverse("openauth2:users")
		for _, tc := range []struct {
			name   string
			method string
			path   string
		}{
			{"add GET", http.MethodGet, usersBase + "add/"},
			{"add POST", http.MethodPost, usersBase + "add/"},
			{"delete GET", http.MethodGet, fmt.Sprintf("%s%d/delete/", usersBase, other.ID)},
			{"delete POST", http.MethodPost, fmt.Sprintf("%s%d/delete/", usersBase, other.ID)},
			{"bulk-delete GET", http.MethodGet, fmt.Sprintf("%sbulk-delete/?pk_list=%d", usersBase, other.ID)},
			{"bulk-delete POST", http.MethodPost, fmt.Sprintf("%sbulk-delete/?pk_list=%d", usersBase, other.ID)},
		} {
			r := cSU.do(tc.method, tc.path, nil, nil)
			if r.StatusCode != http.StatusNotFound {
				t.Errorf("superuser %s on DisallowCreate/DisallowDelete openauth2.User: want 404, got %d", tc.name, r.StatusCode)
			}
		}
		if _, err := openauth2.GetUserByID(context.Background(), other.ID); err != nil {
			t.Errorf("other user should still exist after disallowed delete probes: %v", err)
		}
	})

	t.Run("UserEditViewTabbedPanelsRenderForSuperuser", func(t *testing.T) {
		r := cSU.get(env.Admin.Reverse("openauth2:users:edit", other.ID))
		if r.StatusCode != http.StatusOK {
			t.Fatalf("superuser GET users edit: want 200, got %d", r.StatusCode)
		}
		for _, want := range []string{"General", "Authentication", "Details", "Authorization", other.UniqueIdentifier} {
			if !strings.Contains(r.Body, want) {
				t.Errorf("openauth2 user edit HTML missing %q", want)
			}
		}
	})

	t.Run("AdminLoginAndReloginHandlersGETAndPOST", func(t *testing.T) {
		loginURL := env.Admin.Reverse("login")
		reloginURL := env.Admin.Reverse("relogin")

		anon := env.newClient(t)
		nonAdmin := env.createUser(t, "oa2-views-nonadmin", "Views NonAdmin", false, true)
		cNonAdmin := env.loginUserViaOAuth2(t, nonAdmin)

		// Unauthenticated: GET & POST /admin/login/ render openauth2 provider login template;
		// GET /admin/relogin/ redirects to /admin/login/ and POST /admin/relogin/ is not registered (404).
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			rLogin := anon.do(method, loginURL, nil, nil)
			if rLogin.StatusCode != http.StatusOK || !strings.Contains(rLogin.Body, "/auth2/"+permLiveOA2ProviderName) {
				t.Errorf("unauth %s %s: want 200 with provider link, got %d", method, loginURL, rLogin.StatusCode)
			}
		}
		permLiveOA2AssertRedirectToLogin(t, env, anon.get(reloginURL), "unauth GET "+reloginURL)
		if rPostRelogin := anon.post(reloginURL, nil); rPostRelogin.StatusCode != http.StatusNotFound {
			t.Errorf("unauth POST %s: want 404, got %d", reloginURL, rPostRelogin.StatusCode)
		}

		// Authenticated non-admin (0 perms) & delegated non-superuser (bare):
		// GET & POST /admin/login/ redirect away; GET /admin/relogin/ renders 200 relogin template (with logout link); POST returns 404.
		for label, client := range map[string]*permLiveOA2Client{
			"non-admin": cNonAdmin,
			"bare":      cBare,
		} {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				rLogin := client.do(method, loginURL, nil, nil)
				if rLogin.StatusCode != http.StatusFound && rLogin.StatusCode != http.StatusSeeOther {
					t.Errorf("%s %s %s: want redirect, got %d", label, method, loginURL, rLogin.StatusCode)
				}
			}
			rRelogin := client.get(reloginURL)
			if rRelogin.StatusCode != http.StatusOK || !strings.Contains(rRelogin.Body, env.Admin.Reverse("logout")) {
				t.Errorf("%s GET %s: want 200 relogin page with logout link, got %d", label, reloginURL, rRelogin.StatusCode)
			}
			if rPostRelogin := client.post(reloginURL, nil); rPostRelogin.StatusCode != http.StatusNotFound {
				t.Errorf("%s POST %s: want 404, got %d", label, reloginURL, rPostRelogin.StatusCode)
			}
		}

		// Authenticated superuser: GET & POST /admin/login/ and GET /admin/relogin/ all redirect to /admin/; POST /admin/relogin/ returns 404.
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			rLogin := cSU.do(method, loginURL, nil, nil)
			if (rLogin.StatusCode != http.StatusFound && rLogin.StatusCode != http.StatusSeeOther) || rLogin.Location != env.Admin.Reverse("home") {
				t.Errorf("superuser %s %s: want redirect to %q, got %d Location=%q", method, loginURL, env.Admin.Reverse("home"), rLogin.StatusCode, rLogin.Location)
			}
		}
		rSURelogin := cSU.get(reloginURL)
		if (rSURelogin.StatusCode != http.StatusFound && rSURelogin.StatusCode != http.StatusSeeOther) || rSURelogin.Location != env.Admin.Reverse("home") {
			t.Errorf("superuser GET %s: want redirect to %q, got %d Location=%q", reloginURL, env.Admin.Reverse("home"), rSURelogin.StatusCode, rSURelogin.Location)
		}
		if rSUPostRelogin := cSU.post(reloginURL, nil); rSUPostRelogin.StatusCode != http.StatusNotFound {
			t.Errorf("superuser POST %s: want 404, got %d", reloginURL, rSUPostRelogin.StatusCode)
		}
	})
}

// ---------------------------------------------------------------------------
// 7. openauth2.User Tampering & Privilege Escalation Resistance
// ---------------------------------------------------------------------------

func TestPermLiveOpenAuth2_UserModelTamperingAndPrivilegeEscalation(t *testing.T) {
	env := permLiveOA2UseEnv(t)

	t.Run("ReadOnlyFieldsCannotBeTamperedViaEditPOST", func(t *testing.T) {
		su := env.createUser(t, "tamper-su", "Tamper SU", true, true)
		target := env.createUser(t, "tamper-target", "Tamper Target", false, true)
		cSU := env.loginUserViaOAuth2(t, su)

		origSub := target.UniqueIdentifier
		origProv := target.ProviderName
		origAcc := string(target.AccessToken)
		origRef := string(target.RefreshToken)
		origTokType := target.TokenType
		origData := string(target.Data)

		editURL := env.Admin.Reverse("openauth2:users:edit", target.ID)
		r := cSU.post(editURL, url.Values{
			"UniqueIdentifier": {"hijacked-sub"},
			"ProviderName":     {"hijacked-provider"},
			"AccessToken":      {"hijacked-access"},
			"RefreshToken":     {"hijacked-refresh"},
			"TokenType":        {"Hijacked"},
			"Data":             {`{"sub":"hijacked","display":"Hijacked"}`},
			"IsActive":         {"on"},
		})
		if r.StatusCode != http.StatusSeeOther && r.StatusCode != http.StatusFound && r.StatusCode != http.StatusOK {
			t.Fatalf("POST %s: unexpected status %d", editURL, r.StatusCode)
		}

		reloaded, err := openauth2.GetUserByID(context.Background(), target.ID)
		if err != nil {
			t.Fatalf("reload target: %v", err)
		}
		if reloaded.UniqueIdentifier != origSub {
			t.Errorf("read-only UniqueIdentifier was tampered: got %q, want %q", reloaded.UniqueIdentifier, origSub)
		}
		if reloaded.ProviderName != origProv {
			t.Errorf("read-only ProviderName was tampered: got %q, want %q", reloaded.ProviderName, origProv)
		}
		if string(reloaded.AccessToken) != origAcc {
			t.Errorf("read-only AccessToken was tampered: got %q, want %q", string(reloaded.AccessToken), origAcc)
		}
		if string(reloaded.RefreshToken) != origRef {
			t.Errorf("read-only RefreshToken was tampered: got %q, want %q", string(reloaded.RefreshToken), origRef)
		}
		if reloaded.TokenType != origTokType {
			t.Errorf("read-only TokenType was tampered: got %q, want %q", reloaded.TokenType, origTokType)
		}
		if string(reloaded.Data) != origData {
			t.Errorf("read-only Data was tampered: got %q, want %q", string(reloaded.Data), origData)
		}
	})

	t.Run("ViewOnlyUserCannotEscalateViaListEditableColumnPOST", func(t *testing.T) {
		// User has ONLY admin:access_admin + admin:view_list — ZERO admin:edit permission!
		suTarget := env.createUser(t, "inline-su-target", "Inline SU Target", true, true)
		viewer := env.createUser(t, "inline-escalate-viewer", "View Only", false, true)
		env.grantPerms(t, viewer, "admin:access_admin", "admin:view_list")
		cViewer := env.loginUserViaOAuth2(t, viewer)

		// Attempt to flip own IsAdministrator=true AND deactivate a superuser via inline EditableColumn POST on users list view.
		listURL := env.Admin.Reverse("openauth2:users")
		_ = cViewer.post(listURL, url.Values{
			fmt.Sprintf("row--%d-IsAdministrator", viewer.ID):   {"on"},
			fmt.Sprintf("row--%d-IsActive", viewer.ID):          {"on"},
			fmt.Sprintf("row--%d-IsAdministrator", suTarget.ID): {""},
			fmt.Sprintf("row--%d-IsActive", suTarget.ID):        {""},
		})

		reloaded, err := openauth2.GetUserByID(context.Background(), viewer.ID)
		if err != nil {
			t.Fatalf("reload viewer: %v", err)
		}
		if reloaded.IsAdministrator {
			t.Errorf("PRIVILEGE ESCALATION BUG: view-only user (no admin:edit) escalated IsAdministrator=true via POST %s inline EditableColumn!", listURL)
		}
		reloadedSU, err := openauth2.GetUserByID(context.Background(), suTarget.ID)
		if err != nil {
			t.Fatalf("reload suTarget: %v", err)
		}
		if !reloadedSU.IsActive || !reloadedSU.IsAdministrator {
			t.Errorf("PRIVILEGE ESCALATION BUG: view-only user (no admin:edit) deactivated/demoted superuser via POST %s inline EditableColumn (IsActive=%v IsAdministrator=%v)!", listURL, reloadedSU.IsActive, reloadedSU.IsAdministrator)
		}
	})

	t.Run("DelegatedNonSuperuserEditorCannotSelfEscalateToIsAdministrator", func(t *testing.T) {
		// Delegated non-superuser with admin:access_admin + admin:view_app:openauth2 + admin:view_list + admin:edit (IsAdministrator=false).
		editor := env.createUser(t, "self-esc-editor", "Delegated Editor", false, true)
		env.grantPerms(t, editor, "admin:access_admin", "admin:view_app:openauth2", "admin:view_list", "admin:edit")
		cEditor := env.loginUserViaOAuth2(t, editor)

		// Attempt 1: Self-edit form POST trying to promote self to IsAdministrator=true.
		editSelfURL := env.Admin.Reverse("openauth2:users:edit", editor.ID)
		_ = cEditor.post(editSelfURL, url.Values{
			"IsAdministrator": {"on"},
			"IsActive":        {"on"},
		})
		reloaded, err := openauth2.GetUserByID(context.Background(), editor.ID)
		if err != nil {
			t.Fatalf("reload editor: %v", err)
		}
		if reloaded.IsAdministrator {
			t.Errorf("PRIVILEGE ESCALATION BUG: non-superuser with admin:edit promoted themselves to IsAdministrator=true via POST %s", editSelfURL)
		}
	})

	t.Run("DelegatedNonSuperuserEditorCannotPromoteAnotherUserOrDisableSuperuser", func(t *testing.T) {
		suVictim := env.createUser(t, "su-victim", "Superuser Victim", true, true)
		peer := env.createUser(t, "peer-user", "Peer User", false, true)
		editor := env.createUser(t, "peer-esc-editor", "Delegated Editor 2", false, true)
		env.grantPerms(t, editor, "admin:access_admin", "admin:view_app:openauth2", "admin:view_list", "admin:edit")
		cEditor := env.loginUserViaOAuth2(t, editor)

		// Attempt to promote peer to IsAdministrator=true via edit POST.
		_ = cEditor.post(env.Admin.Reverse("openauth2:users:edit", peer.ID), url.Values{
			"IsAdministrator": {"on"},
			"IsActive":        {"on"},
		})
		reloadedPeer, _ := openauth2.GetUserByID(context.Background(), peer.ID)
		if reloadedPeer.IsAdministrator {
			t.Errorf("PRIVILEGE ESCALATION BUG: non-superuser editor promoted peer user to IsAdministrator=true via edit POST")
		}

		// Attempt to deactivate a superuser via edit POST.
		_ = cEditor.post(env.Admin.Reverse("openauth2:users:edit", suVictim.ID), url.Values{
			"IsAdministrator": {""},
			"IsActive":        {""},
		})
		reloadedSU, _ := openauth2.GetUserByID(context.Background(), suVictim.ID)
		if !reloadedSU.IsActive || !reloadedSU.IsAdministrator {
			t.Errorf("PRIVILEGE ESCALATION BUG: non-superuser editor modified superuser account flags (IsActive=%v IsAdministrator=%v)", reloadedSU.IsActive, reloadedSU.IsAdministrator)
		}
	})

	t.Run("DelegatedNonSuperuserEditorCannotGrantSelfUnheldPermissionsOrGroups", func(t *testing.T) {
		// Delegated non-superuser with ONLY admin:access_admin + admin:view_app:openauth2 + admin:edit (NO admin:delete).
		editor := env.createUser(t, "perm-grant-editor", "Perm Grant Editor", false, true)
		accessPerm := env.ensurePermission(t, "admin:access_admin")
		editPerm := env.ensurePermission(t, "admin:edit")
		env.grantPerms(t, editor, "admin:access_admin", "admin:view_app:openauth2", "admin:edit")
		delPerm := env.ensurePermission(t, "admin:delete")
		delGrp := env.createGroupWithPerms(t, "DeletePrivilegeGroup", "admin:delete")
		art := env.createArticle(t, "Protected From Self-Grant", "Keep me")
		cEditor := env.loginUserViaOAuth2(t, editor)

		// Pre-check: editor cannot delete the article.
		permLiveOA2AssertRedirectToRelogin(t, env, cEditor.get(env.modelURL(t, &permLiveOA2Article{}, admin.URL_DELETE, art.ID)), "pre-escalation GET article delete")

		// Attempt to retain existing permissions AND self-grant unheld admin:delete + DeletePrivilegeGroup via EditView POST.
		editSelfURL := env.Admin.Reverse("openauth2:users:edit", editor.ID)
		_ = cEditor.post(editSelfURL, url.Values{
			"IsActive": {"on"},
			"Permissions": {
				strconv.FormatUint(accessPerm.ID, 10),
				strconv.FormatUint(editPerm.ID, 10),
				strconv.FormatUint(delPerm.ID, 10),
			},
			"Groups": {strconv.FormatUint(delGrp.ID, 10)},
		})

		// If the edit view allowed a non-superuser to grant themselves unheld Permissions/Groups,
		// they can now access article deletion!
		rAfter := cEditor.get(env.modelURL(t, &permLiveOA2Article{}, admin.URL_DELETE, art.ID))
		if rAfter.StatusCode == http.StatusOK {
			t.Errorf("PRIVILEGE ESCALATION BUG: non-superuser with admin:edit granted themselves unheld admin:delete via POST %s (Permissions/Groups fields)!", editSelfURL)
		}
	})
}

// ---------------------------------------------------------------------------
// 8. Admin Global Search Permission Enforcement with Live OpenAuth2 Users
// ---------------------------------------------------------------------------

func TestPermLiveOpenAuth2_AdminSearchPermissionEnforcement(t *testing.T) {
	env := permLiveOA2UseEnv(t)

	secretUser := env.createUser(t, "secret-oa2-user-991", "Secret OA2 Account", true, true)
	_ = env.createArticle(t, "Confidential OA2 Roadmap", "Top secret Q4 plans")

	su := env.createUser(t, "search-su", "Search SU", true, true)
	bare := env.createUser(t, "search-bare", "Search Bare", false, true)
	env.grantPerms(t, bare, "admin:access_admin") // NO admin:view_list!

	cSU := env.loginUserViaOAuth2(t, su)
	cBare := env.loginUserViaOAuth2(t, bare)

	searchURL := env.Admin.Reverse("search")
	userCType := contenttypes.NewContentType(&openauth2.User{}).TypeName()
	artCType := contenttypes.NewContentType(&permLiveOA2Article{}).TypeName()

	userSearchQ := fmt.Sprintf("%s?content_type=%s&q=%s", searchURL, url.QueryEscape(userCType), url.QueryEscape("secret-oa2"))
	artSearchQ := fmt.Sprintf("%s?content_type=%s&q=%s", searchURL, url.QueryEscape(artCType), url.QueryEscape("Confidential"))

	// Superuser search succeeds and finds matching records for both models.
	rSUUser := cSU.get(userSearchQ)
	if rSUUser.StatusCode != http.StatusOK || !strings.Contains(rSUUser.Body, secretUser.UniqueIdentifier) {
		t.Errorf("superuser search for openauth2.User: want 200 containing %q, got %d", secretUser.UniqueIdentifier, rSUUser.StatusCode)
	}
	rSUArt := cSU.get(artSearchQ)
	if rSUArt.StatusCode != http.StatusOK || !strings.Contains(rSUArt.Body, "Confidential OA2 Roadmap") {
		t.Errorf("superuser search for Article: want 200 containing article title, got %d", rSUArt.StatusCode)
	}

	// Non-admin with ONLY admin:access_admin (NO admin:view_list) MUST NOT see openauth2.User or Article records via /admin/search/!
	rBareUser := cBare.get(userSearchQ)
	if rBareUser.StatusCode == http.StatusOK && strings.Contains(rBareUser.Body, secretUser.UniqueIdentifier) {
		t.Errorf("SEARCH PERMISSION LEAK BUG: user with only admin:access_admin (no admin:view_list) exfiltrated openauth2.User %q via GET %s", secretUser.UniqueIdentifier, userSearchQ)
	}

	rBareArt := cBare.get(artSearchQ)
	if rBareArt.StatusCode == http.StatusOK && strings.Contains(rBareArt.Body, "Confidential OA2 Roadmap") {
		t.Errorf("SEARCH PERMISSION LEAK BUG: user with only admin:access_admin (no admin:view_list) exfiltrated Article via GET %s", artSearchQ)
	}
}

// ---------------------------------------------------------------------------
// 9. OAuth2 Callback CSRF State Validation & Open-Redirect (_next) Safety
// ---------------------------------------------------------------------------

func TestPermLiveOpenAuth2_OAuth2StateCSRFAndOpenRedirectSafety(t *testing.T) {
	env := permLiveOA2UseEnv(t)

	t.Run("OAuth2CallbackMustRejectMissingState", func(t *testing.T) {
		env.OAuthState.setIdentity("csrf-missing-state", "CSRF Missing", "csrf1@example.com")
		c := env.newClient(t)

		// Forge callback WITHOUT any state parameter.
		r := c.get(fmt.Sprintf("/auth2/%s/callback?code=forged-code-1", permLiveOA2ProviderName))
		if r.StatusCode < 400 || r.StatusCode >= 500 {
			t.Errorf("OAUTH2 CSRF BUG: callback with missing state was not rejected with 4xx (got %d Location=%q)", r.StatusCode, r.Location)
		}
		if _, err := openauth2.GetUserByIdentifier(context.Background(), permLiveOA2ProviderName, "csrf-missing-state"); err == nil {
			t.Errorf("OAUTH2 CSRF BUG: callback with missing state created/logged-in user in DB")
		}
	})

	t.Run("OAuth2CallbackMustRejectMismatchedState", func(t *testing.T) {
		env.OAuthState.setIdentity("csrf-wrong-state", "CSRF Wrong", "csrf2@example.com")
		c := env.newClient(t)

		// Start legitimate auth flow, then submit callback with attacker-forged state.
		_ = c.get(fmt.Sprintf("/auth2/%s?_next=/admin/", permLiveOA2ProviderName))
		r := c.get(fmt.Sprintf("/auth2/%s/callback?code=forged-code-2&state=attacker-forged-state", permLiveOA2ProviderName))
		if r.StatusCode < 400 || r.StatusCode >= 500 {
			t.Errorf("OAUTH2 CSRF BUG: callback with mismatched state was not rejected with 4xx (got %d Location=%q)", r.StatusCode, r.Location)
		}
	})

	t.Run("OpenRedirectSafetyAcrossOpenAuth2AndAdminAuthFlows", func(t *testing.T) {
		const evilHost = "evil.example"
		evilAbsolute := "https://" + evilHost + "/phish"
		evilProtoRel := "//" + evilHost + "/phish"

		adminUser := env.createUser(t, "redir-admin", "Redir Admin", true, true)
		cAdmin := env.loginUserViaOAuth2(t, adminUser)

		// 1. Authenticated /auth2/<provider>?_next=https://evil.example/phish
		permLiveOA2AssertSafeRedirect(t,
			cAdmin.get(fmt.Sprintf("/auth2/%s?_next=%s", permLiveOA2ProviderName, url.QueryEscape(evilAbsolute))),
			evilHost, "authenticated /auth2/<provider> absolute _next",
		)
		// 2. Authenticated /auth2/<provider>?_next=//evil.example/phish
		permLiveOA2AssertSafeRedirect(t,
			cAdmin.get(fmt.Sprintf("/auth2/%s?_next=%s", permLiveOA2ProviderName, url.QueryEscape(evilProtoRel))),
			evilHost, "authenticated /auth2/<provider> protocol-relative _next",
		)

		// 3. Unauthenticated /auth2/<provider>?_next=https://evil.example/phish -> callback cookie redirect
		env.OAuthState.setIdentity("redir-flow-user", "Redir Flow", "redir@example.com")
		cFlow := env.newClient(t)
		_ = cFlow.get(fmt.Sprintf("/auth2/%s?_next=%s", permLiveOA2ProviderName, url.QueryEscape(evilAbsolute)))
		rCB := cFlow.get(fmt.Sprintf("/auth2/%s/callback?code=code-redir&state=%s", permLiveOA2ProviderName, permLiveOA2ExpectedState))
		permLiveOA2AssertSafeRedirect(t, rCB, evilHost, "/auth2/<provider>/callback _next cookie redirect")

		// 4. /auth2/logout?_next=https://evil.example/phish
		permLiveOA2AssertSafeRedirect(t,
			cFlow.get("/auth2/logout?_next="+url.QueryEscape(evilAbsolute)),
			evilHost, "/auth2/logout _next",
		)

		// 5. Authenticated admin /admin/login/?_next=https://evil.example/phish
		permLiveOA2AssertSafeRedirect(t,
			cAdmin.get(env.Admin.Reverse("login")+"?_next="+url.QueryEscape(evilAbsolute)),
			evilHost, "authenticated /admin/login/ _next",
		)

		// 6. Authenticated admin /admin/relogin/?_next=https://evil.example/phish
		permLiveOA2AssertSafeRedirect(t,
			cAdmin.get(env.Admin.Reverse("relogin")+"?_next="+url.QueryEscape(evilAbsolute)),
			evilHost, "authenticated /admin/relogin/ _next",
		)

		// 7. Authenticated admin POST /admin/logout/?_next=https://evil.example/phish
		permLiveOA2AssertSafeRedirect(t,
			cAdmin.post(env.Admin.Reverse("logout")+"?_next="+url.QueryEscape(evilAbsolute), nil),
			evilHost, "authenticated POST /admin/logout/ _next",
		)
	})
}

// ---------------------------------------------------------------------------
// 10. Real openauth2.User Accessing Another Admin App's Models End-to-End
// ---------------------------------------------------------------------------

func TestPermLiveOpenAuth2_CrossAppModelPermissionsPropagation(t *testing.T) {
	env := permLiveOA2UseEnv(t)

	art1 := env.createArticle(t, "Article One", "Body One")
	art2 := env.createArticle(t, "Article Two", "Body Two")
	art3 := env.createArticle(t, "Article Three", "Body Three")

	appIndexURL := env.Admin.Reverse(permLiveOA2ArticlesApp)
	listURL := env.modelURL(t, &permLiveOA2Article{}, admin.URL_INDEX)
	addURL := env.modelURL(t, &permLiveOA2Article{}, admin.URL_ADD)
	editURL := env.modelURL(t, &permLiveOA2Article{}, admin.URL_EDIT, art1.ID)
	delURL := env.modelURL(t, &permLiveOA2Article{}, admin.URL_DELETE, art2.ID)
	bulkDelURL := fmt.Sprintf("%s?pk_list=%d", env.modelURL(t, &permLiveOA2Article{}, admin.URL_BULK_DELETE), art3.ID)

	// User A: group grants view_app:oa2_articles + view_list + add ONLY (no edit, no delete).
	authorUser := env.createUser(t, "oa2-author", "OA2 Author", false, true)
	authorGrp := env.createGroupWithPerms(t, "ArticleAuthors",
		"admin:access_admin",
		"admin:view_app:"+permLiveOA2ArticlesApp,
		"admin:view_list",
		"admin:add",
	)
	env.addUserToGroup(t, authorUser, authorGrp)
	cAuthor := env.loginUserViaOAuth2(t, authorUser)

	// Allowed: app index, list, add GET + POST.
	if r := cAuthor.get(appIndexURL); r.StatusCode != http.StatusOK {
		t.Fatalf("author GET oa2_articles index: want 200, got %d", r.StatusCode)
	}
	if r := cAuthor.get(listURL); r.StatusCode != http.StatusOK || !strings.Contains(r.Body, "Article One") {
		t.Fatalf("author GET articles list: want 200 with Article One, got %d", r.StatusCode)
	}
	if r := cAuthor.get(addURL); r.StatusCode != http.StatusOK {
		t.Fatalf("author GET articles add: want 200, got %d", r.StatusCode)
	}
	rCreate := cAuthor.post(addURL, url.Values{
		"Title": {"Created By OA2 Author"},
		"Body":  {"Persisted through openauth2 session"},
	})
	if rCreate.StatusCode != http.StatusSeeOther && rCreate.StatusCode != http.StatusFound {
		t.Fatalf("author POST articles add: want 302/303, got %d (body=%s)", rCreate.StatusCode, rCreate.Body)
	}
	if _, err := queries.GetQuerySet(&permLiveOA2Article{}).Filter("Title", "Created By OA2 Author").Get(); err != nil {
		t.Fatalf("expected created article in SQLite: %v", err)
	}

	// Blocked: openauth2 app index (different app!), edit, delete, bulk-delete.
	permLiveOA2AssertRedirectToRelogin(t, env, cAuthor.get(env.Admin.Reverse("openauth2")), "author GET openauth2 app index")
	permLiveOA2AssertRedirectToRelogin(t, env, cAuthor.get(editURL), "author GET articles edit")
	permLiveOA2AssertRedirectToRelogin(t, env, cAuthor.post(editURL, url.Values{"Title": {"Hacked"}, "Body": {"X"}}), "author POST articles edit")
	permLiveOA2AssertRedirectToRelogin(t, env, cAuthor.get(delURL), "author GET articles delete")
	permLiveOA2AssertRedirectToRelogin(t, env, cAuthor.post(delURL, url.Values{}), "author POST articles delete")
	permLiveOA2AssertRedirectToRelogin(t, env, cAuthor.get(bulkDelURL), "author GET articles bulk delete")
	permLiveOA2AssertRedirectToRelogin(t, env, cAuthor.post(bulkDelURL, url.Values{}), "author POST articles bulk delete")

	// Verify art1, art2, art3 untouched.
	row1, _ := queries.GetQuerySet(&permLiveOA2Article{}).Filter("ID", art1.ID).Get()
	if row1 == nil || row1.Object.Title != "Article One" {
		t.Errorf("denied edit mutated art1")
	}
	if cnt, _ := queries.GetQuerySet(&permLiveOA2Article{}).Filter("ID__in", art2.ID, art3.ID).Count(); cnt != 2 {
		t.Errorf("denied delete/bulk-delete removed articles, remaining=%d", cnt)
	}

	// User B: direct perms grant edit + delete + bulk_actions -> edit, delete, and bulk-delete succeed!
	modUser := env.createUser(t, "oa2-moderator", "OA2 Moderator", false, true)
	env.grantPerms(t, modUser, "admin:access_admin", "admin:edit", "admin:delete", "admin:bulk_actions")
	cMod := env.loginUserViaOAuth2(t, modUser)

	if r := cMod.post(editURL, url.Values{"Title": {"Article One Edited"}, "Body": {"Updated"}}); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("moderator POST articles edit: want 303, got %d", r.StatusCode)
	}
	row1After, _ := queries.GetQuerySet(&permLiveOA2Article{}).Filter("ID", art1.ID).Get()
	if row1After == nil || row1After.Object.Title != "Article One Edited" {
		t.Errorf("expected art1 updated to 'Article One Edited', got %+v", row1After)
	}

	if r := cMod.post(delURL, url.Values{}); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("moderator POST articles delete: want 303, got %d", r.StatusCode)
	}
	if r := cMod.post(bulkDelURL, url.Values{}); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("moderator POST articles bulk delete: want 303, got %d", r.StatusCode)
	}
	if cnt, _ := queries.GetQuerySet(&permLiveOA2Article{}).Filter("ID__in", art2.ID, art3.ID).Count(); cnt != 0 {
		t.Errorf("expected art2 & art3 deleted, remaining=%d", cnt)
	}

	// Verify moderator WITHOUT view_list or add is still blocked from list & add!
	permLiveOA2AssertRedirectToRelogin(t, env, cMod.get(listURL), "moderator GET articles list")
	permLiveOA2AssertRedirectToRelogin(t, env, cMod.get(addURL), "moderator GET articles add")
	permLiveOA2AssertRedirectToRelogin(t, env, cMod.post(addURL, url.Values{"Title": {"NoAdd"}}), "moderator POST articles add")

	// Deactivate moderator mid-session -> immediately blocked from editing remaining article!
	modUser.IsActive = false
	if _, err := queries.GetQuerySet(&openauth2.User{}).ExplicitSave().Select("IsActive").Filter("ID", modUser.ID).Update(modUser); err != nil {
		t.Fatalf("deactivate moderator: %v", err)
	}
	permLiveOA2AssertRedirectToLogin(t, env, cMod.post(editURL, url.Values{"Title": {"PostDeact"}, "Body": {"X"}}), "deactivated moderator POST articles edit")
	row1Final, _ := queries.GetQuerySet(&permLiveOA2Article{}).Filter("ID", art1.ID).Get()
	if row1Final == nil || row1Final.Object.Title != "Article One Edited" {
		t.Errorf("deactivated moderator mutated art1 to %v", row1Final)
	}
	_ = strconv.FormatUint(art1.ID, 10)
}
