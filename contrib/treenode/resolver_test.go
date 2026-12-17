//go:build test

package treenode_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/Nigel2392/go-django/contrib/treenode"
	qerrors "github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/mux/v2"
)

type resolverPlainNode struct {
	models.Model `table:"treenode_resolver_plain"`
	treenode.TreeNode[*resolverPlainNode]
	ID    uint64
	Label string
}

func (n *resolverPlainNode) FieldDefs(ctx context.Context) attrs.Definitions {
	return n.Model.Define(ctx, n,
		attrs.NewField(n, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(n, "Label", &attrs.Config{}),
	)
}

type resolverCategoryNode struct {
	models.Model `table:"treenode_resolver_categories"`
	treenode.TreeNode[*resolverCategoryNode]
	ID      uint64
	Name    string
	Slug    string
	URLPath string
	Tenant  string
}

func (*resolverCategoryNode) TraverseBy() string { return "Slug" }

func (c *resolverCategoryNode) BeforeCreate(ctx context.Context) error {
	if parent, ok := treenode.ParentFromContext[*resolverCategoryNode](ctx); ok && parent.URLPath != "" {
		c.URLPath = parent.URLPath + "/" + c.Slug
	} else {
		c.URLPath = "/" + c.Slug
	}
	return nil
}

func (c *resolverCategoryNode) FieldDefs(ctx context.Context) attrs.Definitions {
	return c.Model.Define(ctx, c,
		attrs.NewField(c, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(c, "Name", &attrs.Config{}),
		attrs.NewField(c, "Slug", &attrs.Config{}),
		attrs.NewField(c, "URLPath", &attrs.Config{Blank: true}),
		attrs.NewField(c, "Tenant", &attrs.Config{Blank: true}),
	)
}

type resolverCodeNode struct {
	models.Model `table:"treenode_resolver_codes"`
	treenode.TreeNode[*resolverCodeNode]
	ID    int64
	Title string
	Code  string
}

func (*resolverCodeNode) TraverseBy() string { return "Code" }

func (n *resolverCodeNode) FieldDefs(ctx context.Context) attrs.Definitions {
	return n.Model.Define(ctx, n,
		attrs.NewField(n, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(n, "Title", &attrs.Config{}),
		attrs.NewField(n, "Code", &attrs.Config{}),
	)
}

type tenantContextKey struct{}

func TestTreeNodeResolver_DefaultPathTraversal(t *testing.T) {
	setupTreeTest(t, &resolverPlainNode{})

	ctx := t.Context()
	qs := treenode.NewTreeQuerySet(&resolverPlainNode{}).WithContext(ctx)

	root := &resolverPlainNode{Label: "Root"}
	if err := qs.AddRoot(root); err != nil {
		t.Fatalf("AddRoot failed: %v", err)
	}
	child := &resolverPlainNode{Label: "Child"}
	if err := qs.AddChildren(root, child); err != nil {
		t.Fatalf("AddChildren failed: %v", err)
	}
	grand := &resolverPlainNode{Label: "Grand"}
	if err := qs.AddChildren(child, grand); err != nil {
		t.Fatalf("AddChildren grandchild failed: %v", err)
	}

	plainResolver := treenode.ResolverForModel(&resolverPlainNode{})
	router := mux.New()
	var served *resolverPlainNode
	router.Get("/nodes/*", plainResolver.HandleNode(func(w http.ResponseWriter, r *http.Request, node *resolverPlainNode) {
		served = node
		_, _ = fmt.Fprintf(w, "%s:%s", node.Label, node.Path)
	}), "node")

	// Default TraverseBy is "Path" -> reverses into StepLen segments (e.g. /nodes/001/001/001).
	gotURL, err := router.Reverse("node", grand)
	if err != nil {
		t.Fatalf("Reverse(grand) error: %v", err)
	}
	if gotURL != "/nodes/001/001/001" {
		t.Fatalf("Reverse(grand) = %q, want %q", gotURL, "/nodes/001/001/001")
	}
	if gotByID, err := router.Reverse("node", grand.ID); err != nil || gotByID != "/nodes/001/001/001" {
		t.Fatalf("Reverse(grand.ID) = (%q, %v), want (/nodes/001/001/001, nil)", gotByID, err)
	}

	// HTTP GET with segmented path resolves grandchild.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, gotURL, nil))
	if rec.Code != http.StatusOK || served == nil || served.ID != grand.ID {
		t.Fatalf("GET %s -> code=%d served=%+v, want ID %d", gotURL, rec.Code, served, grand.ID)
	}

	// Compact raw path segment also resolves to the same node.
	if gotCompact, err := plainResolver.Resolve(ctx, []string{grand.Path}); err != nil || gotCompact.ID != grand.ID {
		t.Fatalf("Resolve(compact %q) = (%+v, %v), want ID %d", grand.Path, gotCompact, err, grand.ID)
	}
}

func TestTreeNodeResolver_URLPathAndMuxRoundTrip(t *testing.T) {
	setupTreeTest(t, &resolverCategoryNode{})

	ctx := t.Context()
	qs := treenode.NewTreeQuerySet(&resolverCategoryNode{}).WithContext(ctx)

	games := &resolverCategoryNode{Name: "Games", Slug: "games"}
	if err := qs.AddRoot(games); err != nil {
		t.Fatalf("AddRoot failed: %v", err)
	}
	ps := &resolverCategoryNode{Name: "PlayStation", Slug: "playstation"}
	if err := qs.AddChildren(games, ps); err != nil {
		t.Fatalf("AddChildren failed: %v", err)
	}
	ps20 := &resolverCategoryNode{Name: "PSN 20", Slug: "psn-20"}
	if err := qs.AddChildren(ps, ps20); err != nil {
		t.Fatalf("AddChildren grandchild failed: %v", err)
	}

	categoryResolver := treenode.ResolverForModel(&resolverCategoryNode{})

	router := mux.New()
	var served *resolverCategoryNode
	router.Get("/shop/c/*", categoryResolver.HandleNode(func(w http.ResponseWriter, r *http.Request, node *resolverCategoryNode) {
		served = node
		_, _ = fmt.Fprintf(w, "cat:%d:%s", node.ID, node.URLPath)
	}), "category")

	// Reverse using model instance, exact PK (uint64), convertible int, and string PK.
	for _, arg := range []any{
		ps20,
		ps20.ID,
		int(ps20.ID),
		strconv.FormatUint(ps20.ID, 10),
	} {
		gotURL, err := router.Reverse("category", arg)
		if err != nil {
			t.Fatalf("Reverse(%T=%v) error: %v", arg, arg, err)
		}
		if gotURL != "/shop/c/games/playstation/psn-20" {
			t.Fatalf("Reverse(%T=%v) = %q, want %q", arg, arg, gotURL, "/shop/c/games/playstation/psn-20")
		}
	}

	// Zero-DB fast path when an unsaved instance already carries URLPath.
	unsaved := &resolverCategoryNode{URLPath: "/gift-cards/steam"}
	if gotURL, err := router.Reverse("category", unsaved); err != nil || gotURL != "/shop/c/gift-cards/steam" {
		t.Fatalf("Reverse(unsaved) = (%q, %v), want (/shop/c/gift-cards/steam, nil)", gotURL, err)
	}

	// End-to-end HTTP GET round-trip through mux + HandleNode.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/shop/c/games/playstation/psn-20", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET resolved category = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	if served == nil || served.ID != ps20.ID {
		t.Fatalf("served node = %+v, want ID %d", served, ps20.ID)
	}
	wantBody := fmt.Sprintf("cat:%d:/games/playstation/psn-20", ps20.ID)
	if rec.Body.String() != wantBody {
		t.Fatalf("body = %q, want %q", rec.Body.String(), wantBody)
	}

	// Unknown path -> 404 from HandleNode.
	rec404 := httptest.NewRecorder()
	router.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/shop/c/games/does-not-exist", nil))
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("GET unknown category = %d, want 404", rec404.Code)
	}

	// Validation errors on Reverse.
	if _, err := router.Reverse("category"); !errors.Is(err, mux.ErrNotEnoughVariables) {
		t.Fatalf("Reverse(0 args) err = %v, want ErrNotEnoughVariables", err)
	}
	if _, err := router.Reverse("category", ps20, "extra"); !errors.Is(err, mux.ErrTooManyVariables) {
		t.Fatalf("Reverse(2 args) err = %v, want ErrTooManyVariables", err)
	}
	if _, err := router.Reverse("category", -5); !errors.Is(err, qerrors.ValueError) {
		t.Fatalf("Reverse(negative uint) err = %v, want ValueError", err)
	}
	if _, err := router.Reverse("category", "not-a-number"); !errors.Is(err, qerrors.ValueError) {
		t.Fatalf("Reverse(bad string) err = %v, want ValueError", err)
	}
	if _, err := router.Reverse("category", struct{}{}); !errors.Is(err, qerrors.TypeMismatch) {
		t.Fatalf("Reverse(struct) err = %v, want TypeMismatch", err)
	}
}

func TestTreeNodeResolver_TraverseByInterfaceAndDisambiguation(t *testing.T) {
	setupTreeTest(t, &resolverCodeNode{})

	ctx := t.Context()
	qs := treenode.NewTreeQuerySet(&resolverCodeNode{}).WithContext(ctx)

	eu := &resolverCodeNode{Title: "Europe", Code: "eu"}
	us := &resolverCodeNode{Title: "United States", Code: "us"}
	if err := qs.AddRoots(eu, us); err != nil {
		t.Fatalf("AddRoots failed: %v", err)
	}
	euCards := &resolverCodeNode{Title: "EU Cards", Code: "cards"}
	usCards := &resolverCodeNode{Title: "US Cards", Code: "cards"}
	if err := qs.AddChildren(eu, euCards); err != nil {
		t.Fatalf("AddChildren eu failed: %v", err)
	}
	if err := qs.AddChildren(us, usCards); err != nil {
		t.Fatalf("AddChildren us failed: %v", err)
	}
	euSteam := &resolverCodeNode{Title: "EU Steam", Code: "steam"}
	if err := qs.AddChildren(euCards, euSteam); err != nil {
		t.Fatalf("AddChildren euSteam failed: %v", err)
	}

	// Zero-option ResolverForModel picks up TraverseBy() -> "Code".
	codeResolver := treenode.ResolverForModel(&resolverCodeNode{})
	router := mux.New()
	router.Get("/regions/*", codeResolver, "region")

	if u, err := router.Reverse("region", euSteam); err != nil || u != "/regions/eu/cards/steam" {
		t.Fatalf("Reverse(euSteam) = (%q, %v), want (/regions/eu/cards/steam, nil)", u, err)
	}
	if u, err := router.Reverse("region", usCards.ID); err != nil || u != "/regions/us/cards" {
		t.Fatalf("Reverse(usCards.ID) = (%q, %v), want (/regions/us/cards, nil)", u, err)
	}

	// Resolve disambiguates identical leaf Code ("cards") across branches.
	gotEU, err := codeResolver.Resolve(ctx, []string{"eu", "cards"})
	if err != nil || gotEU.ID != euCards.ID {
		t.Fatalf("Resolve(eu/cards) = (%+v, %v), want ID %d", gotEU, err, euCards.ID)
	}
	gotUS, err := codeResolver.Resolve(ctx, []string{"us", "cards"})
	if err != nil || gotUS.ID != usCards.ID {
		t.Fatalf("Resolve(us/cards) = (%+v, %v), want ID %d", gotUS, err, usCards.ID)
	}
	if _, err := codeResolver.Resolve(ctx, []string{"us", "cards", "steam"}); !errors.Is(err, qerrors.NoRows) {
		t.Fatalf("Resolve(us/cards/steam) err = %v, want NoRows", err)
	}
}

func TestTreeNodeResolver_SkipRootAndScopedQuerySet(t *testing.T) {
	setupTreeTest(t, &resolverCodeNode{})
	setupTreeTest(t, &resolverCategoryNode{})

	ctx := t.Context()

	// 1. SkipRoot behaves like contrib/pages (depth-0 root omitted from URLs).
	codeQS := treenode.NewTreeQuerySet(&resolverCodeNode{}).WithContext(ctx)
	siteRoot := &resolverCodeNode{Title: "Root", Code: "root"}
	if err := codeQS.AddRoot(siteRoot); err != nil {
		t.Fatalf("AddRoot failed: %v", err)
	}
	blog := &resolverCodeNode{Title: "Blog", Code: "blog"}
	if err := codeQS.AddChildren(siteRoot, blog); err != nil {
		t.Fatalf("AddChildren blog failed: %v", err)
	}
	post := &resolverCodeNode{Title: "Hello", Code: "hello"}
	if err := codeQS.AddChildren(blog, post); err != nil {
		t.Fatalf("AddChildren post failed: %v", err)
	}

	pagesLike := treenode.ResolverForModel(
		&resolverCodeNode{},
		treenode.WithResolverSkipRoot[*resolverCodeNode](true),
	)
	router := mux.New()
	router.Get("/pages/*", pagesLike, "page")

	if u, err := router.Reverse("page", siteRoot); err != nil || u != "/pages/" {
		t.Fatalf("Reverse(siteRoot) = (%q, %v), want (/pages/, nil)", u, err)
	}
	if u, err := router.Reverse("page", post.ID); err != nil || u != "/pages/blog/hello" {
		t.Fatalf("Reverse(post.ID) = (%q, %v), want (/pages/blog/hello, nil)", u, err)
	}
	if gotRoot, err := pagesLike.Resolve(ctx, nil); err != nil || gotRoot.ID != siteRoot.ID {
		t.Fatalf("Resolve(nil) = (%+v, %v), want siteRoot ID %d", gotRoot, err, siteRoot.ID)
	}
	if gotPost, err := pagesLike.Resolve(ctx, []string{"blog", "hello"}); err != nil || gotPost.ID != post.ID {
		t.Fatalf("Resolve(blog/hello) = (%+v, %v), want post ID %d", gotPost, err, post.ID)
	}

	// 2. WithResolverQuerySet scopes Resolve/Reverse by context (e.g. locale or tenant).
	catQS := treenode.NewTreeQuerySet(&resolverCategoryNode{}).WithContext(ctx)
	nlGames := &resolverCategoryNode{Name: "Games NL", Slug: "games", Tenant: "nl"}
	deGames := &resolverCategoryNode{Name: "Games DE", Slug: "games", Tenant: "de"}
	if err := catQS.AddRoots(nlGames, deGames); err != nil {
		t.Fatalf("AddRoots tenant categories failed: %v", err)
	}

	scopedResolver := treenode.ResolverForModel(
		&resolverCategoryNode{},
		treenode.WithResolverQuerySet(func(c context.Context, qs *treenode.TreeQuerySet[*resolverCategoryNode]) *treenode.TreeQuerySet[*resolverCategoryNode] {
			if tenant, ok := c.Value(tenantContextKey{}).(string); ok && tenant != "" {
				return qs.Filter("Tenant", tenant)
			}
			return qs
		}),
	)

	gotNL, err := scopedResolver.Resolve(context.WithValue(ctx, tenantContextKey{}, "nl"), []string{"games"})
	if err != nil || gotNL.ID != nlGames.ID {
		t.Fatalf("Resolve(nl, games) = (%+v, %v), want ID %d", gotNL, err, nlGames.ID)
	}
	gotDE, err := scopedResolver.Resolve(context.WithValue(ctx, tenantContextKey{}, "de"), []string{"games"})
	if err != nil || gotDE.ID != deGames.ID {
		t.Fatalf("Resolve(de, games) = (%+v, %v), want ID %d", gotDE, err, deGames.ID)
	}

	// 3. WithResolverResolveQuerySet scopes Resolve by context without breaking
	// cross-tenant/default-context Reverse-by-PK lookups.
	resolveOnlyScoped := treenode.ResolverForModel(
		&resolverCategoryNode{},
		treenode.WithResolverResolveQuerySet(func(c context.Context, qs *treenode.TreeQuerySet[*resolverCategoryNode]) *treenode.TreeQuerySet[*resolverCategoryNode] {
			tenant, _ := c.Value(tenantContextKey{}).(string)
			if tenant == "" {
				tenant = "nl"
			}
			return qs.Filter("Tenant", tenant)
		}),
	)
	router.Get("/cats/*", resolveOnlyScoped, "cats")

	if got, err := resolveOnlyScoped.Resolve(context.WithValue(ctx, tenantContextKey{}, "de"), []string{"games"}); err != nil || got.ID != deGames.ID {
		t.Fatalf("resolveOnlyScoped.Resolve(de, games) = (%+v, %v), want ID %d", got, err, deGames.ID)
	}
	if _, err := resolveOnlyScoped.Resolve(context.WithValue(ctx, tenantContextKey{}, "fr"), []string{"games"}); !errors.Is(err, qerrors.NoRows) {
		t.Fatalf("resolveOnlyScoped.Resolve(fr, games) err = %v, want NoRows", err)
	}
	// Reverse by PK with background context (default tenant "nl") must still find deGames.
	if u, err := router.Reverse("cats", deGames.ID); err != nil || u != "/cats/games" {
		t.Fatalf("Reverse(cats, deGames.ID) = (%q, %v), want (/cats/games, nil)", u, err)
	}
}
