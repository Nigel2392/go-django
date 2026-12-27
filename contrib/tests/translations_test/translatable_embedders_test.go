//go:build test

package translations_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin"
	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	"github.com/Nigel2392/go-django/contrib/chooser"
	"github.com/Nigel2392/go-django/contrib/messages"
	auditlogs "github.com/Nigel2392/go-django/contrib/reports/audit_logs"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/contrib/translations"
	"github.com/Nigel2392/go-django/contrib/treenode"
	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/go-telepath/telepath"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/a-h/templ"
	"github.com/biter777/countries"
)

// ---------------------------------------------------------------------------
// Test models & isolated environment helpers
// ---------------------------------------------------------------------------

type embedTestArticle struct {
	translations.TranslatableMixin[*embedTestArticle]
	ID    uint64
	Title string
	Slug  string
}

func (a *embedTestArticle) String() string { return a.Title }

func (a *embedTestArticle) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, a,
		fattrs.Field(a, "ID", &a.ID, func() fattrs.PtrFieldConfig[*embedTestArticle, uint64] {
			return fattrs.PtrFieldConfig[*embedTestArticle, uint64]{
				Primary:  true,
				ReadOnly: true,
			}
		}),
		fattrs.Field(a, "Title", &a.Title, func() fattrs.PtrFieldConfig[*embedTestArticle, string] {
			return fattrs.PtrFieldConfig[*embedTestArticle, string]{
				Blank: false,
			}
		}),
		fattrs.Field(a, "Slug", &a.Slug, func() fattrs.PtrFieldConfig[*embedTestArticle, string] {
			return fattrs.PtrFieldConfig[*embedTestArticle, string]{
				Blank: false,
			}
		}),
	)
}

func (a *embedTestArticle) Save() (err error) {
	if a.ID == 0 {
		_, err = queries.GetQuerySet(a).ExplicitSave().Create(a)
	} else {
		_, err = queries.GetQuerySet(a).ExplicitSave().Update(a)
	}
	return err
}

type embedTestTreeNode struct {
	treenode.TreeNode[*embedTestTreeNode]
	translations.TranslatableMixin[*embedTestTreeNode]
	ID   uint64
	Name string
	Slug string
}

func (n *embedTestTreeNode) String() string { return n.Name }

func (n *embedTestTreeNode) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, n,
		fattrs.Field(n, "ID", &n.ID, func() fattrs.PtrFieldConfig[*embedTestTreeNode, uint64] {
			return fattrs.PtrFieldConfig[*embedTestTreeNode, uint64]{
				Primary:  true,
				ReadOnly: true,
			}
		}),
		fattrs.Field(n, "Name", &n.Name, func() fattrs.PtrFieldConfig[*embedTestTreeNode, string] {
			return fattrs.PtrFieldConfig[*embedTestTreeNode, string]{
				Blank: false,
			}
		}),
		fattrs.Field(n, "Slug", &n.Slug, func() fattrs.PtrFieldConfig[*embedTestTreeNode, string] {
			return fattrs.PtrFieldConfig[*embedTestTreeNode, string]{
				Blank: false,
			}
		}),
	)
}

type embedTestLogEntry struct {
	*auditlogs.Entry
	translations.TranslatableMixin[*embedTestLogEntry]
}

func (e *embedTestLogEntry) FieldDefs(ctx context.Context) attrs.Definitions {
	if e.Entry == nil {
		e.Entry = &auditlogs.Entry{}
	}
	return attrs.Make(ctx, e, e.Entry.Fields(e))
}

var _ auditlogs.LogEntry = (*embedTestLogEntry)(nil)

type embedTestUser struct {
	ID              uint64
	Username        string
	LoggedIn        bool
	IsAdministrator bool
}

func (u *embedTestUser) IsAuthenticated() bool { return u.LoggedIn }
func (u *embedTestUser) IsAdmin() bool         { return u.IsAdministrator }

type embedTestPermAllowAll struct{}

func (embedTestPermAllowAll) HasPermission(*http.Request, ...string) bool           { return true }
func (embedTestPermAllowAll) HasObjectPermission(*http.Request, any, ...string) bool { return true }

var (
	embedTestInitOnce  sync.Once
	embedTestOrigFirst signals.Signal[*tpl.TemplateRenderer]
)

type embedTestEnv struct {
	t     *testing.T
	DB    drivers.Database
	App   *django.Application
	Admin *admin.Admin
	User  *embedTestUser
}

func newEmbedTestEnv(t *testing.T, translationsEnabled bool, locales []trans.Tag, models ...attrs.Definer) *embedTestEnv {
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
	testApp.ModelObjects = models

	regApp := apps.NewAppConfig("_embedtest_admin_reg")
	regApp.Init = func(django.Settings) error {
		var modelOpts []admin.ModelConfigOrModel
		for _, mdl := range models {
			switch mdl.(type) {
			case *embedTestArticle:
				modelOpts = append(modelOpts, admin.LegacyModelOptions[*embedTestArticle]{
					Name:  "article",
					Model: &embedTestArticle{},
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
				})
			}
		}
		if len(modelOpts) == 0 {
			return nil
		}
		return adminSite.Register(
			&admin.Application{
				Name:  "embedtest",
				Label: trans.S("Embed Test"),
			},
			modelOpts...,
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

	// Ensure static attrs model metadata reflects this env's APPVAR_TRANSLATIONS_ENABLED.
	_ = attrs.ResetDefinitions.Send(context.Background(), nil)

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

	if len(models) > 0 {
		tableModels := make([]attrs.Definer, 0, len(models)+1)
		if translationsEnabled {
			tableModels = append(tableModels, &translations.Locale{})
		}
		tableModels = append(tableModels, models...)
		tables := quest.Table(t, tableModels...)
		tables.IfNotExists = true
		tables.Create()
		if translationsEnabled {
			seedTestLocales(t, locales)
		}

		schema, err := migrator.GetSchemaEditor(db.Driver())
		if err != nil {
			t.Fatalf("GetSchemaEditor failed: %v", err)
		}
		for _, mdl := range models {
			tbl := migrator.NewModelTable(mdl)
			for _, idx := range tbl.Indexes() {
				if err := schema.AddIndex(t.Context(), tbl, idx, true); err != nil {
					t.Fatalf("AddIndex %s failed: %v", idx.Name(), err)
				}
			}
		}

		t.Cleanup(tables.Drop)
	}

	t.Cleanup(func() {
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

func seedTestLocales(t testing.TB, locales []trans.Tag) {
	t.Helper()
	tags := make([]trans.Tag, 0, len(locales)+1)
	tags = append(tags, trans.DefaultLocale())
	tags = append(tags, locales...)
	seen := make(map[string]struct{}, len(tags))
	rows := make([]*translations.Locale, 0, len(tags))
	for _, tag := range tags {
		key := tag.String()
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		rows = append(rows, &translations.Locale{LanguageTag: tag})
	}
	if len(rows) > 0 {
		if _, err := queries.GetQuerySetWithContext(t.Context(), &translations.Locale{}).BulkCreate(rows); err != nil {
			t.Fatalf("seed locales: %v", err)
		}
	}
}

func (e *embedTestEnv) do(req *http.Request) *httptest.ResponseRecorder {
	e.t.Helper()
	if req.RemoteAddr == "" {
		req.RemoteAddr = "127.0.0.1:12345"
	}
	rec := httptest.NewRecorder()
	e.App.Mux.ServeHTTP(rec, req)
	return rec
}

func (e *embedTestEnv) get(path string) *httptest.ResponseRecorder {
	return e.do(httptest.NewRequest(http.MethodGet, path, nil))
}

func (e *embedTestEnv) postForm(path string, values url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return e.do(req)
}

// ---------------------------------------------------------------------------
// 1. attrs.FieldEmbedders -> TranslatableMixinFields
// ---------------------------------------------------------------------------

func TestTranslatableMixin_FieldEmbedders(t *testing.T) {
	t.Run("enabled attaches TranslationKey and Locale fields", func(t *testing.T) {
		_ = newEmbedTestEnv(t, true, []trans.Tag{trans.Dutch, trans.German}, &embedTestArticle{})
		defs := attrs.Define(t.Context(), &embedTestArticle{})

		tk, ok := defs.Field("TranslationKey")
		if !ok {
			t.Fatal("expected TranslationKey field when translations enabled")
		}
		if tk.ColumnName() != "translation_key" || tk.AllowNull() || tk.AllowEdit() {
			t.Errorf("TranslationKey metadata = col=%q null=%t edit=%t", tk.ColumnName(), tk.AllowNull(), tk.AllowEdit())
		}

		loc, ok := defs.Field("Locale")
		if !ok {
			t.Fatal("expected Locale field when translations enabled")
		}
		if loc.ColumnName() != "locale_id" || loc.AllowNull() || loc.AllowEdit() || loc.Rel() == nil || loc.Rel().Type() != attrs.RelManyToOne {
			t.Errorf("Locale metadata = col=%q null=%t edit=%t rel=%v", loc.ColumnName(), loc.AllowNull(), loc.AllowEdit(), loc.Rel())
		}

		// CtxFlagEmbedded skips attaching TranslatableMixin fields.
		embCtx := attrs.ContextWithFlags(t.Context(), attrs.CtxFlagEmbedded, true)
		embDefs := attrs.Define(embCtx, &embedTestArticle{})
		if _, ok := embDefs.Field("TranslationKey"); ok {
			t.Error("did not expect TranslationKey when CtxFlagEmbedded is set")
		}
		if _, ok := embDefs.Field("Locale"); ok {
			t.Error("did not expect Locale when CtxFlagEmbedded is set")
		}

		// Per-context disable override omits fields even when app setting is true.
		disCtx := trans.SetContextState(t.Context(), false)
		disDefs := attrs.Define(disCtx, &embedTestArticle{})
		if _, ok := disDefs.Field("Locale"); ok {
			t.Error("did not expect Locale when trans.SetContextState(ctx, false)")
		}
	})

	t.Run("disabled omits TranslationKey and Locale fields", func(t *testing.T) {
		_ = newEmbedTestEnv(t, false, []trans.Tag{trans.Dutch, trans.German}, &embedTestArticle{})
		defs := attrs.Define(t.Context(), &embedTestArticle{})
		if _, ok := defs.Field("TranslationKey"); ok {
			t.Error("did not expect TranslationKey when translations disabled")
		}
		if _, ok := defs.Field("Locale"); ok {
			t.Error("did not expect Locale when translations disabled")
		}

		// Per-context enable override attaches fields even when app setting is false.
		enCtx := trans.SetContextState(t.Context(), true)
		enDefs := attrs.Define(enCtx, &embedTestArticle{})
		if _, ok := enDefs.Field("Locale"); !ok {
			t.Error("expected Locale when trans.SetContextState(ctx, true)")
		}
	})
}

// ---------------------------------------------------------------------------
// 2. migrator.MigratorIndexEmbedders -> TranslatableMixinMigratorIndex
// ---------------------------------------------------------------------------

func TestTranslatableMixin_MigratorIndexEmbedders(t *testing.T) {
	t.Run("enabled adds unique (TranslationKey, Locale) index and enforces it in SQLite", func(t *testing.T) {
		_ = newEmbedTestEnv(t, true, []trans.Tag{trans.Dutch, trans.German}, &embedTestArticle{})

		tbl := migrator.NewModelTable(&embedTestArticle{})
		var found bool
		for _, idx := range tbl.Indexes() {
			if idx.Identifier == "embed_test_article_translations_locale_key_unique_idx" &&
				idx.Unique &&
				len(idx.Fields) == 2 &&
				idx.Fields[0] == "TranslationKey" &&
				idx.Fields[1] == "Locale" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected unique (TranslationKey, Locale) index, got %+v", tbl.Indexes())
		}

		sharedKey := drivers.NewULID()
		qs := queries.GetQuerySetWithContext(t.Context(), &embedTestArticle{})
		if _, err := qs.ExplicitSave().Create(&embedTestArticle{
			Title: "NL", Slug: "nl",
			TranslatableMixin: translations.TranslatableMixin[*embedTestArticle]{
				TranslationKey: sharedKey,
				Locale:         &translations.Locale{LanguageTag: trans.Dutch},
			},
		}); err != nil {
			t.Fatalf("first insert failed: %v", err)
		}

		// Same TranslationKey with a different Locale succeeds.
		if _, err := qs.ExplicitSave().Create(&embedTestArticle{
			Title: "DE", Slug: "de",
			TranslatableMixin: translations.TranslatableMixin[*embedTestArticle]{
				TranslationKey: sharedKey,
				Locale:         &translations.Locale{LanguageTag: trans.German},
			},
		}); err != nil {
			t.Fatalf("same TranslationKey different Locale failed: %v", err)
		}

		// Duplicate (TranslationKey, Locale) violates the unique index.
		if _, err := qs.ExplicitSave().Create(&embedTestArticle{
			Title: "NL Dup", Slug: "nl-dup",
			TranslatableMixin: translations.TranslatableMixin[*embedTestArticle]{
				TranslationKey: sharedKey,
				Locale:         &translations.Locale{LanguageTag: trans.Dutch},
			},
		}); err == nil {
			t.Fatal("expected unique index violation for duplicate (TranslationKey, Locale)")
		}
	})

	t.Run("disabled omits translatable unique index", func(t *testing.T) {
		_ = newEmbedTestEnv(t, false, []trans.Tag{trans.Dutch, trans.German}, &embedTestArticle{})
		tbl := migrator.NewModelTable(&embedTestArticle{})
		for _, idx := range tbl.Indexes() {
			if strings.Contains(idx.Identifier, "translations_locale_key_unique_idx") {
				t.Errorf("did not expect translatable unique index when disabled, got %+v", idx)
			}
		}
	})
}

// ---------------------------------------------------------------------------
// 3 & 4. treenode.BeforeAddChildEmbedders & BeforeMoveNodeEmbedders
// ---------------------------------------------------------------------------

func TestTranslatableMixin_TreeNodeBeforeAddChildAndMoveNodeEmbedders(t *testing.T) {
	nlBE := trans.NewTag("nl", countries.BE)
	deDE := trans.FromCountry(countries.DE)

	t.Run("enabled enforces locale inheritance on add child and blocks cross-locale move", func(t *testing.T) {
		_ = newEmbedTestEnv(t, true, []trans.Tag{nlBE, deDE}, &embedTestTreeNode{})
		qs := treenode.NewTreeQuerySet(&embedTestTreeNode{}).WithContext(t.Context())

		nlRoot := &embedTestTreeNode{
			Name: "NL Root", Slug: "nl-root",
			TranslatableMixin: translations.TranslatableMixin[*embedTestTreeNode]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}
		nlRoot2 := &embedTestTreeNode{
			Name: "NL Root 2", Slug: "nl-root-2",
			TranslatableMixin: translations.TranslatableMixin[*embedTestTreeNode]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}
		deRoot := &embedTestTreeNode{
			Name: "DE Root", Slug: "de-root",
			TranslatableMixin: translations.TranslatableMixin[*embedTestTreeNode]{
				Locale: &translations.Locale{LanguageTag: deDE},
			},
		}
		if err := qs.AddRoots(nlRoot, nlRoot2, deRoot); err != nil {
			t.Fatalf("AddRoots failed: %v", err)
		}

		// BeforeAddChild: child without explicit locale inherits parent locale.
		nlChild := &embedTestTreeNode{Name: "NL Child", Slug: "nl-child"}
		if err := nlRoot.AddChild(t.Context(), nlChild); err != nil {
			t.Fatalf("AddChild(nil locale) failed: %v", err)
		}
		reloaded, err := qs.Filter("ID", nlChild.ID).Get()
		if err != nil {
			t.Fatalf("reload child failed: %v", err)
		}
		if reloaded.Object.Locale == nil || reloaded.Object.Locale.LanguageTag != nlBE {
			t.Fatalf("inherited child locale = %v, want %s", reloaded.Object.Locale, nlBE)
		}

		// BeforeAddChild: child with matching locale succeeds.
		nlChild2 := &embedTestTreeNode{
			Name: "NL Child 2", Slug: "nl-child-2",
			TranslatableMixin: translations.TranslatableMixin[*embedTestTreeNode]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}
		if err := nlRoot.AddChild(t.Context(), nlChild2); err != nil {
			t.Fatalf("AddChild(matching locale) failed: %v", err)
		}

		// BeforeAddChild: child with mismatched locale is rejected.
		deUnderNL := &embedTestTreeNode{
			Name: "DE Under NL", Slug: "de-under-nl",
			TranslatableMixin: translations.TranslatableMixin[*embedTestTreeNode]{
				Locale: &translations.Locale{LanguageTag: deDE},
			},
		}
		if err := nlRoot.AddChild(t.Context(), deUnderNL); err == nil || !strings.Contains(err.Error(), "cannot add child with locale") {
			t.Fatalf("AddChild(mismatched locale) err = %v, want locale mismatch error", err)
		}

		// BeforeMoveNode: moving across locales is rejected.
		if err := qs.MoveNode(reloaded.Object, deRoot); err == nil || !strings.Contains(err.Error(), "cannot move node with locale") {
			t.Fatalf("MoveNode(cross-locale) err = %v, want locale mismatch error", err)
		}

		// BeforeMoveNode: moving to same-locale target succeeds.
		if err := qs.MoveNode(reloaded.Object, nlRoot2); err != nil {
			t.Fatalf("MoveNode(same-locale) failed: %v", err)
		}

		// Adding a depth-2 child under a valid depth-1 node whose locale agrees with its root succeeds.
		nlGrandChild := &embedTestTreeNode{Name: "NL GrandChild", Slug: "nl-grandchild"}
		if err := nlChild2.AddChild(t.Context(), nlGrandChild); err != nil {
			t.Fatalf("AddChild(depth-2 valid) failed: %v", err)
		}
		if nlGrandChild.Locale == nil || nlGrandChild.Locale.LanguageTag != nlBE {
			t.Fatalf("depth-2 child locale = %v, want %s", nlGrandChild.Locale, nlBE)
		}
	})

	t.Run("rejects adding child or moving node under parent whose locale disagrees with root ancestor", func(t *testing.T) {
		_ = newEmbedTestEnv(t, true, []trans.Tag{nlBE, deDE}, &embedTestTreeNode{})
		qs := treenode.NewTreeQuerySet(&embedTestTreeNode{}).WithContext(t.Context())

		deRoot := &embedTestTreeNode{
			Name: "DE Root", Slug: "de-root",
			TranslatableMixin: translations.TranslatableMixin[*embedTestTreeNode]{
				Locale: &translations.Locale{LanguageTag: deDE},
			},
		}
		nlRoot := &embedTestTreeNode{
			Name: "NL Root", Slug: "nl-root",
			TranslatableMixin: translations.TranslatableMixin[*embedTestTreeNode]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}
		if err := qs.AddRoots(deRoot, nlRoot); err != nil {
			t.Fatalf("AddRoots failed: %v", err)
		}

		corruptChild := &embedTestTreeNode{
			Name: "Corrupt Child", Slug: "corrupt-child",
			TranslatableMixin: translations.TranslatableMixin[*embedTestTreeNode]{
				Locale: &translations.Locale{LanguageTag: deDE},
			},
		}
		if err := deRoot.AddChild(t.Context(), corruptChild); err != nil {
			t.Fatalf("AddChild corruptChild failed: %v", err)
		}

		// Corrupt the child's locale directly in DB so it disagrees with its German root.
		if _, err := queries.GetQuerySetWithContext(t.Context(), &embedTestTreeNode{}).
			Select("Locale").
			Filter("ID", corruptChild.ID).
			ExplicitSave().
			Update(&embedTestTreeNode{
				TranslatableMixin: translations.TranslatableMixin[*embedTestTreeNode]{
					Locale: &translations.Locale{LanguageTag: nlBE},
				},
			}); err != nil {
			t.Fatalf("corrupt child locale failed: %v", err)
		}

		// Adding a child matching the corrupt parent's locale must fail because the root is DE.
		grandChildExplicit := &embedTestTreeNode{
			Name: "GrandChild Explicit", Slug: "grandchild-explicit",
			TranslatableMixin: translations.TranslatableMixin[*embedTestTreeNode]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}
		if err := corruptChild.AddChild(t.Context(), grandChildExplicit); err == nil || !strings.Contains(err.Error(), "whose root ancestor has locale") {
			t.Fatalf("AddChild(explicit locale under corrupt parent) err = %v, want root ancestor mismatch error", err)
		}

		// Adding a child with nil locale under the corrupt parent must also fail.
		grandChildNil := &embedTestTreeNode{Name: "GrandChild Nil", Slug: "grandchild-nil"}
		if err := corruptChild.AddChild(t.Context(), grandChildNil); err == nil || !strings.Contains(err.Error(), "whose root ancestor has locale") {
			t.Fatalf("AddChild(nil locale under corrupt parent) err = %v, want root ancestor mismatch error", err)
		}

		// Moving a valid NL child under the corrupt NL child of a DE root must fail.
		nlMover := &embedTestTreeNode{
			Name: "NL Mover", Slug: "nl-mover",
			TranslatableMixin: translations.TranslatableMixin[*embedTestTreeNode]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}
		if err := nlRoot.AddChild(t.Context(), nlMover); err != nil {
			t.Fatalf("AddChild nlMover failed: %v", err)
		}
		if err := qs.MoveNode(nlMover, corruptChild); err == nil || !strings.Contains(err.Error(), "whose root ancestor has locale") {
			t.Fatalf("MoveNode(under corrupt parent) err = %v, want root ancestor mismatch error", err)
		}
	})

	t.Run("disabled makes BeforeAddChild and BeforeMoveNode no-ops", func(t *testing.T) {
		_ = newEmbedTestEnv(t, false, []trans.Tag{nlBE, deDE}, &embedTestTreeNode{})
		qs := treenode.NewTreeQuerySet(&embedTestTreeNode{}).WithContext(t.Context())

		nlRoot := &embedTestTreeNode{
			Name: "NL Root", Slug: "nl-root",
			TranslatableMixin: translations.TranslatableMixin[*embedTestTreeNode]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}
		deRoot := &embedTestTreeNode{
			Name: "DE Root", Slug: "de-root",
			TranslatableMixin: translations.TranslatableMixin[*embedTestTreeNode]{
				Locale: &translations.Locale{LanguageTag: deDE},
			},
		}
		if err := qs.AddRoots(nlRoot, deRoot); err != nil {
			t.Fatalf("AddRoots failed: %v", err)
		}

		deUnderNL := &embedTestTreeNode{
			Name: "DE Under NL", Slug: "de-under-nl",
			TranslatableMixin: translations.TranslatableMixin[*embedTestTreeNode]{
				Locale: &translations.Locale{LanguageTag: deDE},
			},
		}
		if err := nlRoot.AddChild(t.Context(), deUnderNL); err != nil {
			t.Fatalf("AddChild when disabled failed: %v", err)
		}
		if deUnderNL.Locale == nil || deUnderNL.Locale.LanguageTag != deDE {
			t.Errorf("child locale mutated while disabled: got %v, want DE", deUnderNL.Locale)
		}

		if err := qs.MoveNode(deUnderNL, deRoot); err != nil {
			t.Fatalf("MoveNode when disabled failed: %v", err)
		}
	})
}

// ---------------------------------------------------------------------------
// 5. auditlogs.TitleEmbedders -> TranslatableMixinLogEntryTitle
// ---------------------------------------------------------------------------

type stubAuditDefinition struct{ label string }

func (d stubAuditDefinition) TypeLabel(*http.Request, string) string { return d.label }
func (d stubAuditDefinition) GetLabel(*http.Request, auditlogs.LogEntry) string {
	return d.label
}
func (d stubAuditDefinition) FormatMessage(*http.Request, auditlogs.LogEntry) any { return d.label }
func (d stubAuditDefinition) GetActions(*http.Request, auditlogs.LogEntry) []auditlogs.LogEntryAction {
	return nil
}

func TestTranslatableMixin_AuditLogTitleEmbedders(t *testing.T) {
	nlBE := trans.NewTag("nl", countries.BE)

	t.Run("enabled appends locale suffix and handles nil or Und safely", func(t *testing.T) {
		_ = newEmbedTestEnv(t, true, []trans.Tag{nlBE})
		auditlogs.TitleEmbedders.Register(&embedTestLogEntry{})

		req := httptest.NewRequest(http.MethodGet, "/admin/auditlogs/", nil)
		def := stubAuditDefinition{label: "Article created"}

		withLocale := &embedTestLogEntry{
			Entry: &auditlogs.Entry{Typ: "article:create"},
			TranslatableMixin: translations.TranslatableMixin[*embedTestLogEntry]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}
		bd := auditlogs.BoundDefinition{Request: req, Definition: def, LogEntry: withLocale}
		if got := bd.Label(); got != "Article created (nl-BE)" {
			t.Errorf("BoundDefinition.Label() = %q, want %q", got, "Article created (nl-BE)")
		}

		// Nil locale must not panic or append.
		nilLocale := &embedTestLogEntry{Entry: &auditlogs.Entry{Typ: "article:create"}}
		bdNil := auditlogs.BoundDefinition{Request: req, Definition: def, LogEntry: nilLocale}
		if got := bdNil.Label(); got != "Article created" {
			t.Errorf("BoundDefinition.Label(nil locale) = %q, want %q", got, "Article created")
		}

		// Und locale must not append.
		undLocale := &embedTestLogEntry{
			Entry: &auditlogs.Entry{Typ: "article:create"},
			TranslatableMixin: translations.TranslatableMixin[*embedTestLogEntry]{
				Locale: &translations.Locale{LanguageTag: trans.Und},
			},
		}
		bdUnd := auditlogs.BoundDefinition{Request: req, Definition: def, LogEntry: undLocale}
		if got := bdUnd.Label(); got != "Article created" {
			t.Errorf("BoundDefinition.Label(und locale) = %q, want %q", got, "Article created")
		}
	})

	t.Run("disabled does not append locale suffix", func(t *testing.T) {
		_ = newEmbedTestEnv(t, false, []trans.Tag{nlBE})
		auditlogs.TitleEmbedders.Register(&embedTestLogEntry{})

		req := httptest.NewRequest(http.MethodGet, "/admin/auditlogs/", nil)
		withLocale := &embedTestLogEntry{
			Entry: &auditlogs.Entry{Typ: "article:create"},
			TranslatableMixin: translations.TranslatableMixin[*embedTestLogEntry]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}
		bd := auditlogs.BoundDefinition{Request: req, Definition: stubAuditDefinition{label: "Article created"}, LogEntry: withLocale}
		if got := bd.Label(); got != "Article created" {
			t.Errorf("BoundDefinition.Label() when disabled = %q, want %q", got, "Article created")
		}
	})
}

// ---------------------------------------------------------------------------
// 6. httputils.RequestParameterEmbeddersRegistry -> DjangoRequestParameters_For_TranslatableMixin
// ---------------------------------------------------------------------------

func TestTranslatableMixin_RequestParameterEmbedders(t *testing.T) {
	nlBE := trans.NewTag("nl", countries.BE)
	deDE := trans.FromCountry(countries.DE)

	t.Run("enabled resolves persisted locale, query param, and unpersisted locale in priority order", func(t *testing.T) {
		_ = newEmbedTestEnv(t, true, []trans.Tag{nlBE, deDE}, &embedTestArticle{})

		// 1. Persisted model's Locale wins over query param.
		persisted := &embedTestArticle{
			ID: 42, Title: "NL", Slug: "nl",
			TranslatableMixin: translations.TranslatableMixin[*embedTestArticle]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}
		req := httptest.NewRequest(http.MethodGet, "/articles/?__loc=DE", nil)
		reqOut, params, err := httputils.RequestParametersForModel(req, persisted)
		if err != nil {
			t.Fatalf("RequestParametersForModel(persisted) error: %v", err)
		}
		if params.Get(translations.LOCALE_PARAM) != "nl-BE" {
			t.Errorf("persisted params = %v, want __loc=nl-BE", params)
		}
		if ctxParams, ok := httputils.RequestParametersFromContext(reqOut.Context()); !ok || ctxParams.Get(translations.LOCALE_PARAM) != "nl-BE" {
			t.Errorf("context params = (%v, %t), want __loc=nl-BE", ctxParams, ok)
		}

		// 2. Unpersisted model uses query param over its own Locale.
		unpersistedWithLoc := &embedTestArticle{
			TranslatableMixin: translations.TranslatableMixin[*embedTestArticle]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}
		_, params, err = httputils.RequestParametersForModel(req, unpersistedWithLoc)
		if err != nil {
			t.Fatalf("RequestParametersForModel(query) error: %v", err)
		}
		if params.Get(translations.LOCALE_PARAM) != "DE" {
			t.Errorf("unpersisted+query params = %v, want __loc=DE", params)
		}

		// 3. Unpersisted model with no query param falls back to its own Locale (over default locale).
		reqNoQuery := httptest.NewRequest(http.MethodGet, "/articles/", nil)
		unpersistedDE := &embedTestArticle{
			TranslatableMixin: translations.TranslatableMixin[*embedTestArticle]{
				Locale: &translations.Locale{LanguageTag: deDE},
			},
		}
		_, params, err = httputils.RequestParametersForModel(reqNoQuery, unpersistedDE)
		if err != nil {
			t.Fatalf("RequestParametersForModel(fallback) error: %v", err)
		}
		if params.Get(translations.LOCALE_PARAM) != "DE" {
			t.Errorf("unpersisted fallback params = %v, want __loc=DE", params)
		}

		// 4. Unpersisted model with nil Locale and no query param falls back to default locale.
		_, params, err = httputils.RequestParametersForModel(reqNoQuery, &embedTestArticle{})
		if err != nil {
			t.Fatalf("RequestParametersForModel(empty) error: %v", err)
		}
		if params.Get(translations.LOCALE_PARAM) != "nl-BE" {
			t.Errorf("empty params = %v, want __loc=nl-BE", params)
		}
	})

	t.Run("disabled returns empty request parameters", func(t *testing.T) {
		_ = newEmbedTestEnv(t, false, []trans.Tag{nlBE, deDE}, &embedTestArticle{})
		persisted := &embedTestArticle{
			ID: 42,
			TranslatableMixin: translations.TranslatableMixin[*embedTestArticle]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}
		req := httptest.NewRequest(http.MethodGet, "/articles/?__loc=DE", nil)
		reqOut, params, err := httputils.RequestParametersForModel(req, persisted)
		if err != nil {
			t.Fatalf("RequestParametersForModel(disabled) error: %v", err)
		}
		if len(params) != 0 {
			t.Errorf("disabled params = %v, want empty", params)
		}
		if _, ok := httputils.RequestParametersFromContext(reqOut.Context()); ok {
			t.Error("expected no RequestParameters attached to context when disabled")
		}
	})
}

// ---------------------------------------------------------------------------
// 7. queries.QuerySetEmbedders -> SetupTranslatableMixinQuerySet
// ---------------------------------------------------------------------------

func TestTranslatableMixin_QuerySetEmbedders(t *testing.T) {
	nlBE := trans.NewTag("nl", countries.BE)
	deDE := trans.FromCountry(countries.DE)

	t.Run("enabled filters queryset by __loc in context (direct and via ChooserListPage)", func(t *testing.T) {
		_ = newEmbedTestEnv(t, true, []trans.Tag{nlBE, deDE}, &embedTestArticle{})

		seedQS := queries.GetQuerySetWithContext(t.Context(), &embedTestArticle{}).ExplicitSave()
		if _, err := seedQS.Create(&embedTestArticle{
			Title: "Dutch Item", Slug: "dutch-item",
			TranslatableMixin: translations.TranslatableMixin[*embedTestArticle]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}); err != nil {
			t.Fatalf("seed nl article: %v", err)
		}
		if _, err := seedQS.Create(&embedTestArticle{
			Title: "German Item", Slug: "german-item",
			TranslatableMixin: translations.TranslatableMixin[*embedTestArticle]{
				Locale: &translations.Locale{LanguageTag: deDE},
			},
		}); err != nil {
			t.Fatalf("seed de article: %v", err)
		}

		// Attach __loc=DE via RequestParametersForModel, then run QuerySetEmbedders directly AND via ChooserListPage.
		def := &chooser.ChooserDefinition[*embedTestArticle]{
			Model: &embedTestArticle{},
			Title: "Articles",
			ListPage: &chooser.ChooserListPage[*embedTestArticle]{
				Fields: []string{"Title"},
			},
		}
		if err := def.BuildRouting(mux.New()); err != nil {
			t.Fatalf("ChooserDefinition.BuildRouting: %v", err)
		}

		reqDE := httptest.NewRequest(http.MethodGet, "/chooser/?__loc=DE", nil)
		reqDE, _, err := httputils.RequestParametersForModel(reqDE, &embedTestArticle{})
		if err != nil {
			t.Fatalf("RequestParametersForModel: %v", err)
		}

		qs := queries.GetQuerySetWithContext(reqDE.Context(), &embedTestArticle{})
		if err := queries.QuerySetEmbedders.Call(&embedTestArticle{}, reqDE.Context(), &embedTestArticle{}, qs); err != nil {
			t.Fatalf("QuerySetEmbedders.Call(DE): %v", err)
		}
		rows, err := qs.All()
		if err != nil {
			t.Fatalf("qs.All(DE): %v", err)
		}
		if len(rows) != 1 || rows[0].Object.Title != "German Item" {
			t.Fatalf("filtered rows for DE = %d (%v), want 1 (German Item)", len(rows), rows)
		}

		// Real ChooserListPage.GetQuerySet invokes QuerySetEmbedders automatically.
		chooserQS, err := def.ListPage.GetQuerySet(reqDE)
		if err != nil {
			t.Fatalf("ChooserListPage.GetQuerySet(DE): %v", err)
		}
		chooserRows, err := chooserQS.All()
		if err != nil {
			t.Fatalf("chooserQS.All(DE): %v", err)
		}
		if len(chooserRows) != 1 || chooserRows[0].Object.Title != "German Item" {
			t.Fatalf("ChooserListPage rows for DE = %d, want 1 (German Item)", len(chooserRows))
		}

		// Multiple __loc values in context params do not apply a single-locale filter.
		reqMulti := httptest.NewRequest(http.MethodGet, "/chooser/?__loc=nl-BE&__loc=DE", nil)
		reqMulti, multiParams, err := httputils.RequestParametersForModel(reqMulti, &embedTestArticle{})
		if err != nil {
			t.Fatalf("RequestParametersForModel(multi): %v", err)
		}
		multiParams.Add(translations.LOCALE_PARAM, "DE")
		qsMulti := queries.GetQuerySetWithContext(reqMulti.Context(), &embedTestArticle{})
		if err := queries.QuerySetEmbedders.Call(&embedTestArticle{}, reqMulti.Context(), &embedTestArticle{}, qsMulti); err != nil {
			t.Fatalf("QuerySetEmbedders.Call(multi): %v", err)
		}
		multiRows, err := qsMulti.All()
		if err != nil {
			t.Fatalf("qsMulti.All(): %v", err)
		}
		if len(multiRows) != 2 {
			t.Fatalf("rows with multiple __loc values = %d, want 2", len(multiRows))
		}

		// Without __loc in context, returns all rows.
		qsAll := queries.GetQuerySetWithContext(t.Context(), &embedTestArticle{})
		if err := queries.QuerySetEmbedders.Call(&embedTestArticle{}, t.Context(), &embedTestArticle{}, qsAll); err != nil {
			t.Fatalf("QuerySetEmbedders.Call(no loc): %v", err)
		}
		allRows, err := qsAll.All()
		if err != nil {
			t.Fatalf("qsAll.All(): %v", err)
		}
		if len(allRows) != 2 {
			t.Fatalf("unfiltered rows = %d, want 2", len(allRows))
		}

		// Context-disabled override skips filtering even though __loc=DE is in context.
		disCtx := trans.SetContextState(reqDE.Context(), false)
		qsDis := queries.GetQuerySetWithContext(disCtx, &embedTestArticle{})
		if err := queries.QuerySetEmbedders.Call(&embedTestArticle{}, disCtx, &embedTestArticle{}, qsDis); err != nil {
			t.Fatalf("QuerySetEmbedders.Call(context disabled): %v", err)
		}
		disCount, err := qsDis.Count()
		if err != nil {
			t.Fatalf("qsDis.Count(): %v", err)
		}
		if disCount != 2 {
			t.Fatalf("row count with SetContextState(false) = %d, want 2", disCount)
		}
	})

	t.Run("disabled does not filter or fail when Locale column is absent", func(t *testing.T) {
		_ = newEmbedTestEnv(t, false, []trans.Tag{nlBE, deDE}, &embedTestArticle{})
		seedQS := queries.GetQuerySetWithContext(t.Context(), &embedTestArticle{}).ExplicitSave()
		if _, err := seedQS.Create(&embedTestArticle{Title: "Only Item", Slug: "only-item"}); err != nil {
			t.Fatalf("seed article: %v", err)
		}

		// Even if context carries __loc (e.g. from an enabled sub-context), disabled QuerySetEmbedders must not filter.
		reqEnabled := httptest.NewRequest(http.MethodGet, "/chooser/?__loc=DE", nil).
			WithContext(trans.SetContextState(t.Context(), true))
		reqWithParams, _, err := httputils.RequestParametersForModel(reqEnabled, &embedTestArticle{})
		if err != nil {
			t.Fatalf("RequestParametersForModel: %v", err)
		}
		disCtx := trans.SetContextState(reqWithParams.Context(), false)
		qs := queries.GetQuerySetWithContext(disCtx, &embedTestArticle{})
		if err := queries.QuerySetEmbedders.Call(&embedTestArticle{}, disCtx, &embedTestArticle{}, qs); err != nil {
			t.Fatalf("QuerySetEmbedders.Call(disabled): %v", err)
		}
		rows, err := qs.All()
		if err != nil {
			t.Fatalf("qs.All(disabled): %v", err)
		}
		if len(rows) != 1 || rows[0].Object.Title != "Only Item" {
			t.Fatalf("rows when disabled = %d, want 1", len(rows))
		}
	})
}

// ---------------------------------------------------------------------------
// 8. admin.InitialDataEmbedders -> AdminAddTranslatableMixinInitialData
// ---------------------------------------------------------------------------

func TestTranslatableMixin_InitialDataEmbedders(t *testing.T) {
	nlBE := trans.NewTag("nl", countries.BE)
	deDE := trans.FromCountry(countries.DE)

	t.Run("enabled sets TranslationKey and __loc initial data and persists through AdminCreateView", func(t *testing.T) {
		env := newEmbedTestEnv(t, true, []trans.Tag{nlBE, deDE}, &embedTestArticle{})

		// Direct registry invocation with ?__loc=DE.
		inst := &embedTestArticle{}
		initial := map[string]any{}
		req := httptest.NewRequest(http.MethodGet, "/tstaff/apps/embedtest/article/add/?__loc=DE", nil)
		if err := admin.InitialDataEmbedders.Call(inst, req, inst, initial); err != nil {
			t.Fatalf("InitialDataEmbedders.Call(DE): %v", err)
		}
		if tk, ok := initial["TranslationKey"].(drivers.ULID); !ok || tk.IsZero() {
			t.Errorf("initial[TranslationKey] = %#v, want non-zero ULID", initial["TranslationKey"])
		}
		if loc, ok := initial["Locale"].(trans.Tag); !ok || loc != deDE {
			t.Errorf("initial[Locale] = %#v, want %s", initial["Locale"], deDE)
		}
		if inst.TranslationKey.IsZero() {
			t.Error("expected inst.TranslationKey set on model via defs.Set")
		}
		if inst.Locale == nil || inst.Locale.LanguageTag != deDE {
			t.Errorf("inst.Locale = %v, want %s", inst.Locale, deDE)
		}

		// Direct registry invocation without ?__loc populates TranslationKey only.
		instNoLoc := &embedTestArticle{}
		initialNoLoc := map[string]any{}
		reqNoLoc := httptest.NewRequest(http.MethodGet, "/tstaff/apps/embedtest/article/add/", nil)
		if err := admin.InitialDataEmbedders.Call(instNoLoc, reqNoLoc, instNoLoc, initialNoLoc); err != nil {
			t.Fatalf("InitialDataEmbedders.Call(no loc): %v", err)
		}
		if tk, ok := initialNoLoc["TranslationKey"].(drivers.ULID); !ok || tk.IsZero() {
			t.Errorf("initialNoLoc[TranslationKey] = %#v, want non-zero ULID", initialNoLoc["TranslationKey"])
		}
		if _, exists := initialNoLoc["Locale"]; exists {
			t.Errorf("did not expect initialNoLoc[Locale] when __loc absent, got %#v", initialNoLoc["Locale"])
		}

		// End-to-end AdminCreateView POST with ?__loc=DE persists Locale=DE.
		rec := env.postForm("/tstaff/apps/embedtest/article/add/?__loc=DE", url.Values{
			"Title": {"Created German"},
			"Slug":  {"created-german"},
		})
		if rec.Code != http.StatusSeeOther && rec.Code != http.StatusFound {
			t.Fatalf("POST add?__loc=DE = %d, want redirect:\n%s", rec.Code, rec.Body.String())
		}
		saved, err := queries.GetQuerySetWithContext(t.Context(), &embedTestArticle{}).
			Filter("Slug", "created-german").
			Get()
		if err != nil {
			t.Fatalf("query created article: %v", err)
		}
		if saved.Object.TranslationKey.IsZero() {
			t.Error("expected persisted article to have non-zero TranslationKey")
		}
		if saved.Object.Locale == nil || saved.Object.Locale.LanguageTag != deDE {
			t.Errorf("persisted article Locale = %v, want %s", saved.Object.Locale, deDE)
		}
	})

	t.Run("disabled is a no-op", func(t *testing.T) {
		_ = newEmbedTestEnv(t, false, []trans.Tag{nlBE, deDE}, &embedTestArticle{})
		inst := &embedTestArticle{}
		initial := map[string]any{}
		req := httptest.NewRequest(http.MethodGet, "/tstaff/apps/embedtest/article/add/?__loc=DE", nil)
		if err := admin.InitialDataEmbedders.Call(inst, req, inst, initial); err != nil {
			t.Fatalf("InitialDataEmbedders.Call(disabled): %v", err)
		}
		if len(initial) != 0 || !inst.TranslationKey.IsZero() || inst.Locale != nil {
			t.Errorf("expected no-op when disabled, got initial=%v tk=%v locale=%v", initial, inst.TranslationKey, inst.Locale)
		}
	})
}

// ---------------------------------------------------------------------------
// 9 & 10. admin.View_List_MixinEmbedders & View_List_HeaderActionsEmbedders
// ---------------------------------------------------------------------------

func TestTranslatableMixin_AdminListMixinAndHeaderActionsEmbedders(t *testing.T) {
	nlBE := trans.NewTag("nl", countries.BE)
	deDE := trans.FromCountry(countries.DE)

	t.Run("enabled registers mixin and header action on unpersisted prototype, skips persisted model, and filters AdminListView", func(t *testing.T) {
		env := newEmbedTestEnv(t, true, []trans.Tag{nlBE, deDE}, &embedTestArticle{})

		proto := &embedTestArticle{}
		persisted := &embedTestArticle{ID: 7, Title: "Persisted", Slug: "persisted"}
		req := httptest.NewRequest(http.MethodGet, "/tstaff/apps/embedtest/article/?__loc=DE", nil)

		mixinReg := admin.View_List_MixinEmbedders(proto)
		if mixinReg == nil {
			t.Fatal("View_List_MixinEmbedders returned nil for *embedTestArticle")
		}
		var mixins []views.View
		if err := mixinReg.Call(proto, req, env.Admin, nil, proto, &mixins); err != nil {
			t.Fatalf("MixinEmbedders.Call(proto): %v", err)
		}
		if len(mixins) != 1 {
			t.Fatalf("mixins for unpersisted prototype = %d, want 1", len(mixins))
		}
		if _, ok := mixins[0].(translations.TranslatableAdminMixin[*embedTestArticle]); !ok {
			t.Errorf("mixin[0] type = %T, want TranslatableAdminMixin[*embedTestArticle]", mixins[0])
		}

		var persistedMixins []views.View
		if err := mixinReg.Call(persisted, req, env.Admin, nil, persisted, &persistedMixins); err != nil {
			t.Fatalf("MixinEmbedders.Call(persisted): %v", err)
		}
		if len(persistedMixins) != 0 {
			t.Errorf("mixins for persisted model = %d, want 0", len(persistedMixins))
		}

		headerReg := admin.View_List_HeaderActionsEmbedders(proto)
		if headerReg == nil {
			t.Fatal("View_List_HeaderActionsEmbedders returned nil for *embedTestArticle")
		}
		var headers []templ.Component
		if err := headerReg.Call(proto, req, env.Admin, nil, proto, &headers); err != nil {
			t.Fatalf("HeaderActionsEmbedders.Call(proto): %v", err)
		}
		if len(headers) != 1 {
			t.Fatalf("header actions for unpersisted prototype = %d, want 1", len(headers))
		}
		if _, ok := headers[0].(translations.TranslatableAdminHeaderComponent); !ok {
			t.Errorf("header[0] type = %T, want TranslatableAdminHeaderComponent", headers[0])
		}

		var persistedHeaders []templ.Component
		if err := headerReg.Call(persisted, req, env.Admin, nil, persisted, &persistedHeaders); err != nil {
			t.Fatalf("HeaderActionsEmbedders.Call(persisted): %v", err)
		}
		if len(persistedHeaders) != 0 {
			t.Errorf("header actions for persisted model = %d, want 0", len(persistedHeaders))
		}

		// End-to-end AdminListView HTTP checks: seed NL and DE rows and verify filtering + locale selector HTML.
		seedQS := queries.GetQuerySetWithContext(t.Context(), &embedTestArticle{}).ExplicitSave()
		if _, err := seedQS.Create(&embedTestArticle{
			Title: "List NL Row", Slug: "list-nl-row",
			TranslatableMixin: translations.TranslatableMixin[*embedTestArticle]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}); err != nil {
			t.Fatalf("seed nl: %v", err)
		}
		if _, err := seedQS.Create(&embedTestArticle{
			Title: "List DE Row", Slug: "list-de-row",
			TranslatableMixin: translations.TranslatableMixin[*embedTestArticle]{
				Locale: &translations.Locale{LanguageTag: deDE},
			},
		}); err != nil {
			t.Fatalf("seed de: %v", err)
		}

		recNL := env.get("/tstaff/apps/embedtest/article/?__loc=nl-BE")
		if recNL.Code != http.StatusOK {
			t.Fatalf("GET list?__loc=nl-BE = %d: %s", recNL.Code, recNL.Body.String())
		}
		bodyNL := recNL.Body.String()
		if !strings.Contains(bodyNL, "List NL Row") || strings.Contains(bodyNL, "List DE Row") {
			t.Errorf("GET list?__loc=nl-BE did not filter rows properly")
		}
		if !strings.Contains(bodyNL, "translatable-mixin--locale-selector") {
			t.Errorf("GET list?__loc=nl-BE missing locale selector header action")
		}

		recDE := env.get("/tstaff/apps/embedtest/article/?__loc=DE")
		if recDE.Code != http.StatusOK {
			t.Fatalf("GET list?__loc=DE = %d: %s", recDE.Code, recDE.Body.String())
		}
		bodyDE := recDE.Body.String()
		if !strings.Contains(bodyDE, "List DE Row") || strings.Contains(bodyDE, "List NL Row") {
			t.Errorf("GET list?__loc=DE did not filter rows properly")
		}
	})

	t.Run("disabled skips both mixin and header action and lists all rows without selector", func(t *testing.T) {
		env := newEmbedTestEnv(t, false, []trans.Tag{nlBE, deDE}, &embedTestArticle{})

		proto := &embedTestArticle{}
		req := httptest.NewRequest(http.MethodGet, "/tstaff/apps/embedtest/article/?__loc=DE", nil)

		var mixins []views.View
		if err := admin.View_List_MixinEmbedders(proto).Call(proto, req, env.Admin, nil, proto, &mixins); err != nil {
			t.Fatalf("MixinEmbedders.Call(disabled): %v", err)
		}
		if len(mixins) != 0 {
			t.Errorf("mixins when disabled = %d, want 0", len(mixins))
		}

		var headers []templ.Component
		if err := admin.View_List_HeaderActionsEmbedders(proto).Call(proto, req, env.Admin, nil, proto, &headers); err != nil {
			t.Fatalf("HeaderActionsEmbedders.Call(disabled): %v", err)
		}
		if len(headers) != 0 {
			t.Errorf("headers when disabled = %d, want 0", len(headers))
		}

		seedQS := queries.GetQuerySetWithContext(t.Context(), &embedTestArticle{}).ExplicitSave()
		for i, title := range []string{"Row A", "Row B"} {
			if _, err := seedQS.Create(&embedTestArticle{Title: title, Slug: fmt.Sprintf("row-%d", i)}); err != nil {
				t.Fatalf("seed %s: %v", title, err)
			}
		}

		rec := env.get("/tstaff/apps/embedtest/article/?__loc=DE")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET list when disabled = %d: %s", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, "Row A") || !strings.Contains(body, "Row B") {
			t.Errorf("expected all rows visible when disabled")
		}
		if strings.Contains(body, "translatable-mixin--locale-selector") {
			t.Errorf("did not expect locale selector when disabled")
		}
	})
}

// ---------------------------------------------------------------------------
// 11. treenode.MenuFilterEmbedders -> TranslatableMixinMenuFilters
// ---------------------------------------------------------------------------

func TestTranslatableMixin_MenuFilterEmbedders(t *testing.T) {
	nlBE := trans.NewTag("nl", countries.BE)
	deDE := trans.FromCountry(countries.DE)

	t.Run("enabled with multiple locales emits telepath TranslatableMenuFilter", func(t *testing.T) {
		env := newEmbedTestEnv(t, true, []trans.Tag{nlBE, deDE}, &embedTestTreeNode{})
		proto := &embedTestTreeNode{}
		reg := treenode.MenuFilterEmbedders(proto)
		if reg == nil {
			t.Fatal("MenuFilterEmbedders returned nil for *embedTestTreeNode")
		}

		req := httptest.NewRequest(http.MethodGet, "/tstaff/?__loc=DE", nil)
		var items []telepath.AdapterGetter
		if err := reg.Call(proto, req, env.Admin, nil, proto, &items); err != nil {
			t.Fatalf("MenuFilterEmbedders.Call(enabled multi): %v", err)
		}
		if len(items) != 1 {
			t.Fatalf("menu filters = %d, want 1", len(items))
		}
		mf, ok := items[0].(*translations.TranslatableMenuFilter)
		if !ok {
			t.Fatalf("menu filter type = %T, want *translations.TranslatableMenuFilter", items[0])
		}
		if mf.QueryParam != translations.LOCALE_PARAM || mf.Selected != "DE" || len(mf.Options) != 2 {
			t.Errorf("TranslatableMenuFilter = %+v, want __loc / DE / 2 options", mf)
		}

		packed, err := telepath.PackJSON(req.Context(), treenode.MenuJSContext, items)
		if err != nil {
			t.Fatalf("telepath.PackJSON: %v", err)
		}
		if !json.Valid([]byte(packed)) {
			t.Fatalf("packed telepath output is invalid JSON: %s", packed)
		}
		if !strings.Contains(packed, "django.translations.MenuLocaleFilter") || !strings.Contains(packed, translations.LOCALE_PARAM) || !strings.Contains(packed, `"DE"`) {
			t.Errorf("packed telepath filters missing expected fields: %s", packed)
		}
	})

	t.Run("enabled with single locale omits menu filter", func(t *testing.T) {
		env := newEmbedTestEnv(t, true, []trans.Tag{nlBE}, &embedTestTreeNode{})
		proto := &embedTestTreeNode{}
		req := httptest.NewRequest(http.MethodGet, "/tstaff/", nil)
		var items []telepath.AdapterGetter
		if err := treenode.MenuFilterEmbedders(proto).Call(proto, req, env.Admin, nil, proto, &items); err != nil {
			t.Fatalf("MenuFilterEmbedders.Call(single): %v", err)
		}
		if len(items) != 0 {
			t.Errorf("menu filters with 1 locale = %d, want 0", len(items))
		}
	})

	t.Run("disabled with multiple locales omits menu filter", func(t *testing.T) {
		env := newEmbedTestEnv(t, false, []trans.Tag{nlBE, deDE}, &embedTestTreeNode{})
		proto := &embedTestTreeNode{}
		req := httptest.NewRequest(http.MethodGet, "/tstaff/?__loc=DE", nil)
		var items []telepath.AdapterGetter
		if err := treenode.MenuFilterEmbedders(proto).Call(proto, req, env.Admin, nil, proto, &items); err != nil {
			t.Fatalf("MenuFilterEmbedders.Call(disabled): %v", err)
		}
		if len(items) != 0 {
			t.Errorf("menu filters when disabled = %d, want 0", len(items))
		}
	})
}
