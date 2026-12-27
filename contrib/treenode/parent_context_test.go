//go:build test

package treenode_test

import (
	"context"
	"errors"
	"path"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/treenode"
	queries "github.com/Nigel2392/go-django/queries/src"
	qerrors "github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

var (
	observedEmbedderAfterMove []string
	observedEmbedderFixTree   []string
	failFixTreeForKey         string
)

type HookMixin struct{}

func (m *HookMixin) HookMixinAfterMoveNode(ctx context.Context, node attrs.Definer, newParent attrs.Definer) error {
	parent, ok := treenode.AnyParentFromContext(ctx)
	if !ok || parent != newParent {
		return errors.New("parent missing or mismatched in AfterMoveNode embedder context")
	}
	observedEmbedderAfterMove = append(observedEmbedderAfterMove, node.(treenode.Model).TreeNodeObject().Path)
	return nil
}

func (m *HookMixin) HookMixinFixTreeNode(ctx context.Context, node attrs.Definer, parent attrs.Definer) ([]string, error) {
	if !treenode.InFixTree(ctx) {
		return nil, errors.New("expected InFixTree(ctx) to be true inside FixTreeNode embedder")
	}
	ctxParent, ok := treenode.AnyParentFromContext(ctx)
	if parent == nil && ok {
		return nil, errors.New("expected no parent in context for root FixTreeNode")
	}
	if parent != nil && (!ok || ctxParent != parent) {
		return nil, errors.New("parent mismatch in FixTreeNode embedder context")
	}
	observedEmbedderFixTree = append(observedEmbedderFixTree, node.(treenode.Model).TreeNodeObject().Path)
	return nil, nil
}

type slugPathNode struct {
	models.Model
	treenode.TreeNode[*slugPathNode]
	HookMixin

	Key      string `attrs:"primary;max_length=255"`
	Slug     string `attrs:"blank"`
	SlugPath string `attrs:"blank"`

	beforeCreateFn func(ctx context.Context, n *slugPathNode) error
	afterCreateFn  func(ctx context.Context, n *slugPathNode) error
	beforeMoveFn   func(ctx context.Context, n *slugPathNode) error
	afterMoveFn    func(ctx context.Context, n *slugPathNode) error
}

var (
	_ queries.ActsBeforeCreate    = (*slugPathNode)(nil)
	_ queries.ActsAfterCreate     = (*slugPathNode)(nil)
	_ treenode.ActsBeforeMoveNode = (*slugPathNode)(nil)
	_ treenode.ActsAfterMoveNode  = (*slugPathNode)(nil)
	_ treenode.ActsOnFixTree      = (*slugPathNode)(nil)
)

func (n *slugPathNode) FieldDefs(ctx context.Context) attrs.Definitions {
	return n.Model.Define(ctx, n,
		attrs.NewField(n, "Key"),
		attrs.NewField(n, "Slug"),
		attrs.NewField(n, "SlugPath"),
		n.TreeNode.Fields,
	)
}

func (n *slugPathNode) BeforeCreate(ctx context.Context) error {
	if n.beforeCreateFn != nil {
		if err := n.beforeCreateFn(ctx, n); err != nil {
			return err
		}
	}
	if parent, ok := treenode.ParentFromContext[*slugPathNode](ctx); ok {
		n.SlugPath = path.Join(parent.SlugPath, n.Slug)
	} else {
		n.SlugPath = n.Slug
	}
	return nil
}

func (n *slugPathNode) AfterCreate(ctx context.Context) error {
	if n.afterCreateFn != nil {
		return n.afterCreateFn(ctx, n)
	}
	return nil
}

func (n *slugPathNode) BeforeMoveNode(ctx context.Context) error {
	if n.beforeMoveFn != nil {
		return n.beforeMoveFn(ctx, n)
	}
	return nil
}

func (n *slugPathNode) AfterMoveNode(ctx context.Context) error {
	if n.afterMoveFn != nil {
		if err := n.afterMoveFn(ctx, n); err != nil {
			return err
		}
	}
	parent, ok := treenode.ParentFromContext[*slugPathNode](ctx)
	if !ok {
		return errors.New("expected destination parent in AfterMoveNode context")
	}

	oldSlugPath := n.SlugPath
	newSlugPath := path.Join(parent.SlugPath, n.Slug)
	if oldSlugPath == newSlugPath {
		return nil
	}

	_, err := treenode.NewTreeQuerySet(&slugPathNode{}).
		WithContext(ctx).
		DescendantOf(n, true).
		Base().
		Select("SlugPath").
		ExplicitSave().
		BulkUpdate(
			expr.As("SlugPath", expr.CONCAT(
				expr.V(newSlugPath),
				expr.SUBSTR("SlugPath", len(oldSlugPath)+1, nil),
			)),
		)
	if err != nil {
		return err
	}
	n.SlugPath = newSlugPath
	return nil
}

func (n *slugPathNode) FixTreeNode(ctx context.Context) ([]string, error) {
	if !treenode.InFixTree(ctx) {
		return nil, errors.New("expected InFixTree(ctx) to be true inside FixTreeNode")
	}
	if failFixTreeForKey != "" && n.Key == failFixTreeForKey {
		return nil, errors.New("fixtree hook rejected node")
	}
	var want string
	if parent, ok := treenode.ParentFromContext[*slugPathNode](ctx); ok {
		want = path.Join(parent.SlugPath, n.Slug)
	} else {
		want = n.Slug
	}
	if n.SlugPath == want {
		return nil, nil
	}
	n.SlugPath = want
	return []string{"SlugPath"}, nil
}

func TestParentContextInAddNodes(t *testing.T) {
	setupTreeTest(t, &slugPathNode{})

	ctx := t.Context()
	qs := treenode.NewTreeQuerySet(&slugPathNode{}).WithContext(ctx)

	var rootSeenParent bool
	root := &slugPathNode{
		Key:  "games",
		Slug: "games",
		beforeCreateFn: func(ctx context.Context, _ *slugPathNode) error {
			_, rootSeenParent = treenode.ParentFromContext[*slugPathNode](ctx)
			return nil
		},
	}
	if err := qs.AddRoot(root); err != nil {
		t.Fatalf("AddRoot failed: %v", err)
	}
	if rootSeenParent {
		t.Fatalf("expected no parent in context for AddRoot")
	}
	if root.SlugPath != "games" {
		t.Fatalf("root.SlugPath = %q, want %q", root.SlugPath, "games")
	}

	// Even if an outer context carries a parent, AddRoot must clear it.
	otherRoot := &slugPathNode{Key: "cards", Slug: "cards"}
	if err := treenode.NewTreeQuerySet(&slugPathNode{}).
		WithContext(treenode.ContextWithParent(ctx, root)).
		AddRoot(otherRoot); err != nil {
		t.Fatalf("AddRoot with outer parent context failed: %v", err)
	}
	if otherRoot.SlugPath != "cards" {
		t.Fatalf("otherRoot.SlugPath = %q, want %q (outer parent leaked)", otherRoot.SlugPath, "cards")
	}

	var afterParentKey string
	var anyParentOK bool
	child := &slugPathNode{
		Key:  "playstation",
		Slug: "playstation",
		afterCreateFn: func(ctx context.Context, _ *slugPathNode) error {
			p, ok := treenode.ParentFromContext[*slugPathNode](ctx)
			if !ok {
				return errors.New("parent missing in AfterCreate")
			}
			afterParentKey = p.Key
			_, anyParentOK = treenode.AnyParentFromContext(ctx)
			return nil
		},
	}
	if err := qs.AddChildren(root, child); err != nil {
		t.Fatalf("AddChildren failed: %v", err)
	}
	if afterParentKey != "games" || !anyParentOK {
		t.Fatalf("AfterCreate parent = %q (anyOK=%v), want %q", afterParentKey, anyParentOK, "games")
	}
	if child.SlugPath != "games/playstation" {
		t.Fatalf("child.SlugPath = %q, want %q", child.SlugPath, "games/playstation")
	}

	grandchild := &slugPathNode{Key: "psn-20", Slug: "psn-20"}
	if err := qs.AddChildren(child, grandchild); err != nil {
		t.Fatalf("AddChildren grandchild failed: %v", err)
	}
	loaded, err := qs.GetNodeByID("psn-20")
	if err != nil {
		t.Fatalf("GetNodeByID failed: %v", err)
	}
	if loaded.SlugPath != "games/playstation/psn-20" {
		t.Fatalf("loaded.SlugPath = %q, want %q", loaded.SlugPath, "games/playstation/psn-20")
	}

	// Hook error in BeforeCreate must roll back the AddChildren transaction.
	failing := &slugPathNode{
		Key:  "fail-child",
		Slug: "fail-child",
		beforeCreateFn: func(ctx context.Context, _ *slugPathNode) error {
			return errors.New("boom before create")
		},
	}
	if err := qs.AddChildren(root, failing); err == nil || !strings.Contains(err.Error(), "boom before create") {
		t.Fatalf("expected boom before create error, got %v", err)
	}
	if failing.Path != "" {
		t.Fatalf("expected failing.Path to be rolled back, got %q", failing.Path)
	}
	if _, err := qs.GetNodeByID("fail-child"); err == nil {
		t.Fatalf("expected fail-child not to exist after rollback")
	}
}

func TestParentContextInMoveNode(t *testing.T) {
	setupTreeTest(t, &slugPathNode{})

	ctx := t.Context()
	qs := treenode.NewTreeQuerySet(&slugPathNode{}).WithContext(ctx)

	games := &slugPathNode{Key: "games", Slug: "games"}
	cards := &slugPathNode{Key: "cards", Slug: "cards"}
	if err := qs.AddRoots(games, cards); err != nil {
		t.Fatalf("AddRoots failed: %v", err)
	}

	ps := &slugPathNode{Key: "playstation", Slug: "playstation"}
	if err := qs.AddChildren(games, ps); err != nil {
		t.Fatalf("AddChildren failed: %v", err)
	}

	ps20 := &slugPathNode{Key: "psn-20", Slug: "psn-20"}
	if err := qs.AddChildren(ps, ps20); err != nil {
		t.Fatalf("AddChildren grandchild failed: %v", err)
	}

	// MoveNode invokes AfterMoveNode with destination parent in ctx and cascades SlugPath atomically.
	if err := qs.MoveNode(ps, cards); err != nil {
		t.Fatalf("MoveNode failed: %v", err)
	}

	movedPS, err := qs.GetNodeByID("playstation")
	if err != nil {
		t.Fatalf("GetNodeByID playstation failed: %v", err)
	}
	if movedPS.SlugPath != "cards/playstation" {
		t.Fatalf("movedPS.SlugPath = %q, want %q", movedPS.SlugPath, "cards/playstation")
	}

	movedPS20, err := qs.GetNodeByID("psn-20")
	if err != nil {
		t.Fatalf("GetNodeByID psn-20 failed: %v", err)
	}
	if movedPS20.SlugPath != "cards/playstation/psn-20" {
		t.Fatalf("movedPS20.SlugPath = %q, want %q", movedPS20.SlugPath, "cards/playstation/psn-20")
	}
	if movedPS20.Path != movedPS.Path+"001" {
		t.Fatalf("movedPS20.Path = %q, want %q", movedPS20.Path, movedPS.Path+"001")
	}
}

func TestMoveNodeHooksRollbackAndEmbedders(t *testing.T) {
	setupTreeTest(t, &slugPathNode{})
	observedEmbedderAfterMove = nil
	t.Cleanup(func() { observedEmbedderAfterMove = nil })

	ctx := t.Context()
	qs := treenode.NewTreeQuerySet(&slugPathNode{}).WithContext(ctx)

	a := &slugPathNode{Key: "a", Slug: "a"}
	b := &slugPathNode{Key: "b", Slug: "b"}
	if err := qs.AddRoots(a, b); err != nil {
		t.Fatalf("AddRoots failed: %v", err)
	}
	c := &slugPathNode{Key: "c", Slug: "c"}
	if err := qs.AddChildren(a, c); err != nil {
		t.Fatalf("AddChildren failed: %v", err)
	}

	if err := qs.MoveNode(c, b); err != nil {
		t.Fatalf("MoveNode failed: %v", err)
	}
	if len(observedEmbedderAfterMove) != 1 || observedEmbedderAfterMove[0] != "002001" {
		t.Fatalf("observedEmbedderAfterMove = %v, want [002001]", observedEmbedderAfterMove)
	}
	moved, err := qs.GetNodeByID("c")
	if err != nil {
		t.Fatalf("GetNodeByID failed: %v", err)
	}
	if moved.SlugPath != "b/c" {
		t.Fatalf("moved.SlugPath = %q, want %q", moved.SlugPath, "b/c")
	}
}

type failingAfterMoveNode struct {
	models.Model
	treenode.TreeNode[*failingAfterMoveNode]
	Key string `attrs:"primary;max_length=255"`
}

func (n *failingAfterMoveNode) FieldDefs(ctx context.Context) attrs.Definitions {
	return n.Model.Define(ctx, n, attrs.NewField(n, "Key"), n.TreeNode.Fields)
}

var (
	failingAfterMoveErr       error
	failingBeforeMoveErr      error
	observedBeforeMoveParents []string
	observedAfterMoveParents  []string
	observedAfterMovePaths    []string
)

func (n *failingAfterMoveNode) BeforeMoveNode(ctx context.Context) error {
	if p, ok := treenode.ParentFromContext[*failingAfterMoveNode](ctx); ok {
		observedBeforeMoveParents = append(observedBeforeMoveParents, p.Key)
	}
	return failingBeforeMoveErr
}

func (n *failingAfterMoveNode) AfterMoveNode(ctx context.Context) error {
	if p, ok := treenode.ParentFromContext[*failingAfterMoveNode](ctx); ok {
		observedAfterMoveParents = append(observedAfterMoveParents, p.Key)
	}
	observedAfterMovePaths = append(observedAfterMovePaths, n.Path)
	return failingAfterMoveErr
}

func TestMoveNodeHookErrorsRollBackTransaction(t *testing.T) {
	setupTreeTest(t, &failingAfterMoveNode{})

	t.Cleanup(func() {
		failingAfterMoveErr = nil
		failingBeforeMoveErr = nil
		observedBeforeMoveParents = nil
		observedAfterMoveParents = nil
		observedAfterMovePaths = nil
	})

	ctx := t.Context()
	qs := treenode.NewTreeQuerySet(&failingAfterMoveNode{}).WithContext(ctx)

	a := &failingAfterMoveNode{Key: "a"}
	b := &failingAfterMoveNode{Key: "b"}
	if err := qs.AddRoots(a, b); err != nil {
		t.Fatalf("AddRoots failed: %v", err)
	}
	c := &failingAfterMoveNode{Key: "c"}
	if err := qs.AddChildren(a, c); err != nil {
		t.Fatalf("AddChildren failed: %v", err)
	}
	origPath := c.Path

	// 1. BeforeMoveNode error rolls back without changing DB or in-memory path.
	failingBeforeMoveErr = errors.New("reject before move")
	if err := qs.MoveNode(c, b); !errors.Is(err, failingBeforeMoveErr) {
		t.Fatalf("expected reject before move, got %v", err)
	}
	if len(observedBeforeMoveParents) != 1 || observedBeforeMoveParents[0] != "b" {
		t.Fatalf("observedBeforeMoveParents = %v, want [b]", observedBeforeMoveParents)
	}
	if len(observedAfterMoveParents) != 0 {
		t.Fatalf("AfterMoveNode should not have run on BeforeMoveNode failure")
	}
	reloaded, err := qs.GetNodeByID("c")
	if err != nil || reloaded.Path != origPath {
		t.Fatalf("expected path %q after BeforeMoveNode error, got %q (%v)", origPath, reloaded.Path, err)
	}

	// 2. AfterMoveNode error rolls back Path, Depth, and Numchild atomically.
	failingBeforeMoveErr = nil
	failingAfterMoveErr = errors.New("reject after move")
	if err := qs.MoveNode(c, b); !errors.Is(err, failingAfterMoveErr) {
		t.Fatalf("expected reject after move, got %v", err)
	}
	if len(observedAfterMoveParents) != 1 || observedAfterMoveParents[0] != "b" {
		t.Fatalf("observedAfterMoveParents = %v, want [b]", observedAfterMoveParents)
	}
	if len(observedAfterMovePaths) != 1 || observedAfterMovePaths[0] != "002001" {
		t.Fatalf("AfterMoveNode should observe updated path 002001, got %v", observedAfterMovePaths)
	}
	if c.Path != origPath {
		t.Fatalf("in-memory c.Path changed to %q despite AfterMoveNode error", c.Path)
	}
	reloaded, err = qs.GetNodeByID("c")
	if err != nil || reloaded.Path != origPath {
		t.Fatalf("expected DB path %q after AfterMoveNode rollback, got %q (%v)", origPath, reloaded.Path, err)
	}
	reloadedA, _ := qs.GetNodeByID("a")
	reloadedB, _ := qs.GetNodeByID("b")
	if reloadedA.Numchild != 1 || reloadedB.Numchild != 0 {
		t.Fatalf("expected Numchild rolled back to a=1, b=0; got a=%d, b=%d", reloadedA.Numchild, reloadedB.Numchild)
	}
}

func TestFixTreeHooksAndParentContext(t *testing.T) {
	setupTreeTest(t, &slugPathNode{})
	observedEmbedderFixTree = nil
	failFixTreeForKey = ""
	t.Cleanup(func() {
		observedEmbedderFixTree = nil
		failFixTreeForKey = ""
	})

	ctx := t.Context()
	qs := treenode.NewTreeQuerySet(&slugPathNode{}).WithContext(ctx)

	root := &slugPathNode{Key: "games", Slug: "games"}
	if err := qs.AddRoot(root); err != nil {
		t.Fatalf("AddRoot failed: %v", err)
	}
	child := &slugPathNode{Key: "xbox", Slug: "xbox"}
	if err := qs.AddChildren(root, child); err != nil {
		t.Fatalf("AddChildren failed: %v", err)
	}
	grandchild := &slugPathNode{Key: "gp", Slug: "gp"}
	if err := qs.AddChildren(child, grandchild); err != nil {
		t.Fatalf("AddChildren grandchild failed: %v", err)
	}

	// Clean tree returns NoChanges even with FixTreeNode hooks attached.
	if err := qs.FixTree(); !errors.Is(err, qerrors.NoChanges) {
		t.Fatalf("FixTree on clean tree = %v, want NoChanges", err)
	}
	if len(observedEmbedderFixTree) != 3 {
		t.Fatalf("expected FixTreeNodeEmbedders called 3 times, got %v", observedEmbedderFixTree)
	}

	// Corrupt SlugPath only (paths/depths/numchild stay compact) -> FixTree repairs derived SlugPath top-down.
	if _, err := queries.GetQuerySet(&slugPathNode{}).
		WithContext(ctx).
		Filter("Key__in", []string{"games", "xbox", "gp"}).
		BulkUpdate(expr.As("SlugPath", expr.V("stale"))); err != nil {
		t.Fatalf("corrupt SlugPath failed: %v", err)
	}

	// Hook error must roll back all FixTree changes.
	failFixTreeForKey = "gp"
	if err := qs.FixTree(); err == nil || !strings.Contains(err.Error(), "fixtree hook rejected node") {
		t.Fatalf("expected fixtree hook error, got %v", err)
	}
	if row, err := qs.GetNodeByID("games"); err != nil || row.SlugPath != "stale" {
		t.Fatalf("expected rollback leaving games.SlugPath=stale, got %q (%v)", row.SlugPath, err)
	}

	// Now allow FixTree to succeed and verify all 3 SlugPaths are rebuilt top-down.
	failFixTreeForKey = ""
	if err := qs.FixTree(); err != nil {
		t.Fatalf("FixTree repair failed: %v", err)
	}
	for key, want := range map[string]string{
		"games": "games",
		"xbox":  "games/xbox",
		"gp":    "games/xbox/gp",
	} {
		got, err := qs.GetNodeByID(key)
		if err != nil {
			t.Fatalf("GetNodeByID(%q) failed: %v", key, err)
		}
		if got.SlugPath != want {
			t.Fatalf("%s.SlugPath = %q, want %q", key, got.SlugPath, want)
		}
	}

	// Subsequent FixTree returns NoChanges again.
	if err := qs.FixTree(); !errors.Is(err, qerrors.NoChanges) {
		t.Fatalf("second FixTree = %v, want NoChanges", err)
	}
}
