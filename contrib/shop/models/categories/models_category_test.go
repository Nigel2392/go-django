//go:build test
// +build test

package categories_test

import (
	"context"
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/shop/models/categories"
	"github.com/Nigel2392/go-django/contrib/treenode"
	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	qerrors "github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	_ "github.com/Nigel2392/go-django/queries/src/fields/formfields"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/formsets"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/mux/v2"
)

func TestMain(m *testing.M) {
	testing.Init()
	flag.Parse()

	var which, db = testdb.Open()
	var settings = map[string]interface{}{
		django.APPVAR_DATABASE: db,
	}

	logger.Setup(&logger.Logger{
		Level:       logger.DBG,
		WrapPrefix:  logger.ColoredLogWrapper,
		OutputDebug: os.Stdout,
		OutputInfo:  os.Stdout,
		OutputWarn:  os.Stdout,
		OutputError: os.Stdout,
	})

	django.App(
		django.Configure(settings),
		django.Flag(django.FlagSkipCmds, django.FlagSkipChecks),
	)

	logger.Debugf(context.Background(),

		"Using %s database for shop/models tests", which)

	if !testing.Verbose() {
		logger.SetLevel(logger.WRN)
	}

	var tables = quest.Table[*testing.T](nil, &categories.Category{})
	tables.IfNotExists = true
	tables.Create()

	_ = attrs.ResetDefinitions.Send(context.Background(), nil)

	exitCode := m.Run()
	tables.Drop()
	os.Exit(exitCode)
}

func categoryAdminPanels() []panels.Panel {
	// Mirrors contrib/shop/app.go Category EditView panels.
	return []panels.Panel{
		panels.FieldPanel("Name"),
		panels.FieldPanel("Slug"),
	}
}

func newCategoryAdminForm(req *http.Request, cat *categories.Category) *panels.PanelForm[modelforms.ModelForm[*categories.Category], *categories.Category] {
	if req == nil {
		req = httptest.NewRequest(http.MethodGet, "/admin/shop/category", nil)
	}
	mf := modelforms.NewBaseModelForm(req.Context(), cat)
	var iface modelforms.ModelForm[*categories.Category] = mf
	af := panels.NewPanelForm(req, iface, categoryAdminPanels()...)
	af.Load()
	return af
}

func unwrapCategoryChildrenFormSet(t *testing.T, af *panels.PanelForm[modelforms.ModelForm[*categories.Category], *categories.Category]) formsets.ListFormSet[modelforms.ModelForm[*categories.Category]] {
	t.Helper()
	fs := af.FormSet()
	if fs == nil {
		t.Fatalf("expected non-nil FormSet() from Category AdminForm with Children ModelFormPanel")
	}
	subForms, err := fs.Forms()
	if err != nil {
		t.Fatalf("FormSet().Forms() failed: %v", err)
	}
	if len(subForms) != 1 {
		t.Fatalf("expected 1 panel formset in AdminForm.FormSet(), got %d", len(subForms))
	}
	if wrapper, ok := subForms[0].(interface {
		Form() formsets.BaseFormSetForm
	}); ok {
		subForms[0] = wrapper.Form()
	}
	childrenFS, ok := subForms[0].(formsets.ListFormSet[modelforms.ModelForm[*categories.Category]])
	if !ok {
		t.Fatalf("expected ListFormSet[ModelForm[*categories.Category]], got %T", subForms[0])
	}
	return childrenFS
}

func clearCategoryTable(t *testing.T) {
	t.Helper()
	if _, err := queries.GetQuerySet(&categories.Category{}).WithContext(context.Background()).Delete(); err != nil {
		t.Fatalf("failed to clear category table: %v", err)
	}
}

func mustLoadCategory(t *testing.T, id uint64) *categories.Category {
	t.Helper()
	row, err := categories.CategoryQueryset().WithContext(t.Context()).Filter("ID", id).Get()
	if err != nil {
		t.Fatalf("failed to load category %d: %v", id, err)
	}
	return row.Object
}

func TestCategoryURLPathLifecycle(t *testing.T) {
	clearCategoryTable(t)
	t.Cleanup(func() { clearCategoryTable(t) })

	ctx := t.Context()
	qs := treenode.NewTreeQuerySet(&categories.Category{}).WithContext(ctx)

	games := &categories.Category{Name: "Games", Slug: "games"}
	cards := &categories.Category{Name: "Gift Cards"} // Slug auto-generated from Name
	if err := qs.AddRoots(games, cards); err != nil {
		t.Fatalf("AddRoots failed: %v", err)
	}
	if games.URLPath != "/games" {
		t.Fatalf("games.URLPath = %q, want %q", games.URLPath, "/games")
	}
	if cards.Slug != "gift-cards" || cards.URLPath != "/gift-cards" {
		t.Fatalf("cards = (%q, %q), want (gift-cards, /gift-cards)", cards.Slug, cards.URLPath)
	}

	ps := &categories.Category{Name: "PlayStation", Slug: "playstation"}
	xbox := &categories.Category{Name: "Xbox", Slug: "xbox"}
	if err := qs.AddChildren(games, ps, xbox); err != nil {
		t.Fatalf("AddChildren failed: %v", err)
	}
	if ps.URLPath != "/games/playstation" || xbox.URLPath != "/games/xbox" {
		t.Fatalf("children URLPaths = (%q, %q)", ps.URLPath, xbox.URLPath)
	}

	ps20 := &categories.Category{Name: "PSN 20", Slug: "psn-20"}
	if err := qs.AddChildren(ps, ps20); err != nil {
		t.Fatalf("AddChildren grandchild failed: %v", err)
	}
	if ps20.URLPath != "/games/playstation/psn-20" {
		t.Fatalf("ps20.URLPath = %q, want %q", ps20.URLPath, "/games/playstation/psn-20")
	}

	// Rename root slug via UpdateNode -> cascades to children and grandchildren.
	games.Slug = "gaming"
	if err := qs.UpdateNode(games); err != nil {
		t.Fatalf("UpdateNode(games) failed: %v", err)
	}
	for id, want := range map[uint64]string{
		games.ID: "/gaming",
		ps.ID:    "/gaming/playstation",
		xbox.ID:  "/gaming/xbox",
		ps20.ID:  "/gaming/playstation/psn-20",
	} {
		if got := mustLoadCategory(t, id).URLPath; got != want {
			t.Fatalf("after root rename, category %d URLPath = %q, want %q", id, got, want)
		}
	}

	// Narrow Select("Slug") UpdateNode on a child also persists URLPath and cascades to its children.
	ps = mustLoadCategory(t, ps.ID)
	ps.Slug = "psn"
	if err := qs.Select("Slug").UpdateNode(ps); err != nil {
		t.Fatalf("Select(Slug).UpdateNode(ps) failed: %v", err)
	}
	if got := mustLoadCategory(t, ps.ID).URLPath; got != "/gaming/psn" {
		t.Fatalf("after child rename, ps.URLPath = %q, want %q", got, "/gaming/psn")
	}
	if got := mustLoadCategory(t, ps20.ID).URLPath; got != "/gaming/psn/psn-20" {
		t.Fatalf("after child rename, ps20.URLPath = %q, want %q", got, "/gaming/psn/psn-20")
	}

	// MoveNode moves subtree under cards -> updates moved node and all descendants atomically.
	ps = mustLoadCategory(t, ps.ID)
	cards = mustLoadCategory(t, cards.ID)
	if err := qs.MoveNode(ps, cards); err != nil {
		t.Fatalf("MoveNode(ps, cards) failed: %v", err)
	}
	if got := mustLoadCategory(t, ps.ID).URLPath; got != "/gift-cards/psn" {
		t.Fatalf("after MoveNode, ps.URLPath = %q, want %q", got, "/gift-cards/psn")
	}
	if got := mustLoadCategory(t, ps20.ID).URLPath; got != "/gift-cards/psn/psn-20" {
		t.Fatalf("after MoveNode, ps20.URLPath = %q, want %q", got, "/gift-cards/psn/psn-20")
	}
	if got := mustLoadCategory(t, xbox.ID).URLPath; got != "/gaming/xbox" {
		t.Fatalf("sibling xbox.URLPath unexpectedly changed to %q", got)
	}
}

func TestCategoryFixTreeRepairsURLPath(t *testing.T) {
	clearCategoryTable(t)
	t.Cleanup(func() { clearCategoryTable(t) })

	ctx := t.Context()
	qs := treenode.NewTreeQuerySet(&categories.Category{}).WithContext(ctx)

	root := &categories.Category{Name: "Prepaid", Slug: "prepaid"}
	if err := qs.AddRoot(root); err != nil {
		t.Fatalf("AddRoot failed: %v", err)
	}
	child := &categories.Category{Name: "Mobile", Slug: "mobile"}
	if err := qs.AddChildren(root, child); err != nil {
		t.Fatalf("AddChildren failed: %v", err)
	}
	leaf := &categories.Category{Name: "Topup", Slug: "topup"}
	if err := qs.AddChildren(child, leaf); err != nil {
		t.Fatalf("AddChildren leaf failed: %v", err)
	}

	// Already clean tree returns NoChanges.
	if err := qs.FixTree(); !errors.Is(err, qerrors.NoChanges) {
		t.Fatalf("FixTree on clean tree = %v, want NoChanges", err)
	}

	// Wipe URLPath (simulating legacy rows before migration) and leave paths compact.
	if _, err := queries.GetQuerySet(&categories.Category{}).
		WithContext(ctx).
		BulkUpdate(expr.As("URLPath", expr.V(""))); err != nil {
		t.Fatalf("wipe URLPath failed: %v", err)
	}

	if err := qs.FixTree(); err != nil {
		t.Fatalf("FixTree repair failed: %v", err)
	}
	for id, want := range map[uint64]string{
		root.ID:  "/prepaid",
		child.ID: "/prepaid/mobile",
		leaf.ID:  "/prepaid/mobile/topup",
	} {
		if got := mustLoadCategory(t, id).URLPath; got != want {
			t.Fatalf("after FixTree, category %d URLPath = %q, want %q", id, got, want)
		}
	}

	// Subsequent FixTree returns NoChanges.
	if err := qs.FixTree(); !errors.Is(err, qerrors.NoChanges) {
		t.Fatalf("second FixTree = %v, want NoChanges", err)
	}
}

func TestCategoryBeforeCreateDelegatesToTranslatableMixin(t *testing.T) {
	ctx := trans.SetContextState(t.Context(), true)
	parent := &categories.Category{Name: "Games", Slug: "games", URLPath: "/games"}
	child := &categories.Category{Name: "PlayStation", Slug: "playstation"}

	if err := child.BeforeCreate(treenode.ContextWithParent(ctx, parent)); err != nil {
		t.Fatalf("BeforeCreate failed: %v", err)
	}
	if attrs.IsZero(child.TranslationKey) {
		t.Fatal("expected BeforeCreate to populate TranslationKey via TranslatableMixin")
	}
	if child.Locale == nil || child.Locale.LanguageTag == trans.Und {
		t.Fatalf("expected BeforeCreate to populate Locale via TranslatableMixin, got %v", child.Locale)
	}
	if child.URLPath != "/games/playstation" {
		t.Fatalf("child.URLPath = %q, want %q", child.URLPath, "/games/playstation")
	}
}

func TestCategoryResolverForModel(t *testing.T) {
	clearCategoryTable(t)
	t.Cleanup(func() { clearCategoryTable(t) })

	ctx := t.Context()
	qs := treenode.NewTreeQuerySet(&categories.Category{}).WithContext(ctx)

	games := &categories.Category{Name: "Games", Slug: "games"}
	if err := qs.AddRoot(games); err != nil {
		t.Fatalf("AddRoot failed: %v", err)
	}
	ps := &categories.Category{Name: "PlayStation", Slug: "playstation"}
	if err := qs.AddChildren(games, ps); err != nil {
		t.Fatalf("AddChildren failed: %v", err)
	}

	catResolver := treenode.ResolverForModel(&categories.Category{})
	router := mux.New()
	router.Get("/i/*", catResolver, "category")

	if got, err := router.Reverse("category", ps); err != nil || got != "/i/games/playstation" {
		t.Fatalf("Reverse(ps) = (%q, %v), want (/i/games/playstation, nil)", got, err)
	}
	if got, err := router.Reverse("category", ps.ID); err != nil || got != "/i/games/playstation" {
		t.Fatalf("Reverse(ps.ID) = (%q, %v), want (/i/games/playstation, nil)", got, err)
	}
	resolved, err := catResolver.Resolve(ctx, []string{"games", "playstation"})
	if err != nil || resolved.ID != ps.ID {
		t.Fatalf("Resolve(games/playstation) = (%+v, %v), want ID %d", resolved, err, ps.ID)
	}
}
