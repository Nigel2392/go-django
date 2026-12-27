//go:build test

package treenode_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/treenode"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	dbErrors "github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

func TestFixTreeCompactsPaths(t *testing.T) {
	t.Run("decimal", func(t *testing.T) {
		testFixTreePaths[decimalPathTestConfig](t, "001", "002", "003", "009", 4)
	})
	t.Run("hexadecimal", func(t *testing.T) {
		testFixTreePaths[hexPathTestConfig](t, "01", "02", "03", "0F", 13)
	})
	t.Run("letters", func(t *testing.T) {
		testFixTreePaths[lettersPathTestConfig](t, "AB", "AC", "AD", "AH", 21)
	})
	t.Run("binary", func(t *testing.T) {
		testFixTreePaths[binaryPathTestConfig](t, "AB", "BA", "BB", "BB", 32)
	})
	t.Run("single character", func(t *testing.T) {
		testFixTreePaths[singlePathTestConfig](t, "b", "c", "d", "d", 40)
	})
}

func testFixTreePaths[C pathTestConfig](t *testing.T, first, second, third, last string, depth int) {
	setupTreeTest(t, &pathTestModel[C]{})
	var ctx = t.Context()
	var qs = treenode.NewTreeQuerySet(&pathTestModel[C]{}).WithContext(ctx)
	var nodes = []*pathTestModel[C]{
		fixTreeNode[C]("right", last, 4, 1),
		fixTreeNode[C]("sibling", second+third, -3, 4),
		fixTreeNode[C]("left", second, 6, -1),
	}
	for i := depth; i >= 1; i-- {
		nodes = append(nodes, fixTreeNode[C](fmt.Sprintf("level_%d", i), strings.Repeat(second, i+1), 50, 90))
	}
	if _, err := qs.Base().BulkCreate(nodes); err != nil {
		t.Fatal(err)
	}
	if err := qs.Select("Key").OrderBy("-Key").Offset(1).Limit(1).FixTree(); err != nil {
		t.Fatal(err)
	}

	var left = requireFixTreeNode(t, qs, "left", first, 0, 2)
	requireFixTreeNode(t, qs, "right", second, 0, 0)
	requireFixTreeNode(t, qs, "sibling", first+second, 1, 0)
	for i := 1; i < depth; i++ {
		requireFixTreeNode(t, qs, fmt.Sprintf("level_%d", i), strings.Repeat(first, i+1), int64(i), 1)
	}
	var leaf = requireFixTreeNode(t, qs, fmt.Sprintf("level_%d", depth), strings.Repeat(first, depth+1), int64(depth), 0)
	if parent, err := leaf.Parent(ctx); err != nil || parent.Key != fmt.Sprintf("level_%d", depth-1) {
		t.Fatalf("repaired leaf parent = %v, %v", parent, err)
	}
	if count, err := left.Descendants().Count(); err != nil || count != int64(depth+1) {
		t.Fatalf("repaired descendants = %d, %v", count, err)
	}
	if err := qs.FixTree(); !errors.Is(err, dbErrors.NoChanges) {
		t.Fatalf("second repair = %v, want NoChanges", err)
	}

	var newChild = &pathTestModel[C]{Key: "new"}
	if err := left.AddChild(ctx, newChild); err != nil {
		t.Fatal(err)
	}
	requireFixTreeNode(t, qs, newChild.Key, first+third, 1, 0)
	if err := qs.FixTree(); !errors.Is(err, dbErrors.NoChanges) {
		t.Fatalf("repair after adding child = %v, want NoChanges", err)
	}
}

func TestFixTreeRejectsAmbiguousPaths(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
		want string
	}{
		{"empty", "", "invalid path length"},
		{"partial root segment", "02", "invalid path length"},
		{"partial child segment", "00301", "invalid path length"},
		{"unsupported digit", "00Q", "invalid digit"},
		{"unsupported child digit", "00300Q", "invalid digit"},
		{"missing root", "008001", "has no parent at"},
		{"missing intermediate parent", "003008001", "has no parent at"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupTreeTest(t, &pathTestModel[decimalPathTestConfig]{})
			var qs = treenode.NewTreeQuerySet(&pathTestModel[decimalPathTestConfig]{}).WithContext(t.Context())
			var root = fixTreeNode[decimalPathTestConfig]("root", "003", 8, 10)
			var bad = fixTreeNode[decimalPathTestConfig]("bad", tc.path, -2, -3)
			if _, err := qs.Base().BulkCreate([]*pathTestModel[decimalPathTestConfig]{root, bad}); err != nil {
				t.Fatal(err)
			}
			if err := qs.FixTree(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("repair = %v, want %q", err, tc.want)
			}
			requireFixTreeNode(t, qs, root.Key, root.Path, root.Depth, root.Numchild)
			requireFixTreeNode(t, qs, bad.Key, bad.Path, bad.Depth, bad.Numchild)
		})
	}
}

func TestFixTreeRejectsDuplicatePaths(t *testing.T) {
	var model = &pathTestModel[decimalPathTestConfig]{}
	setupTreeTest(t, model)
	var qs = treenode.NewTreeQuerySet(model).WithContext(t.Context())
	var table = migrator.NewModelTable(model)
	var schema, err = migrator.GetSchemaEditor(qs.Base().DB().Driver())
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.DropIndex(t.Context(), table, table.Indexes()[0], false); err != nil {
		t.Fatal(err)
	}
	var first = fixTreeNode[decimalPathTestConfig]("first", "003", 5, 8)
	var second = fixTreeNode[decimalPathTestConfig]("second", "003", 10, -1)
	if _, err := qs.Base().BulkCreate([]*pathTestModel[decimalPathTestConfig]{first, second}); err != nil {
		t.Fatal(err)
	}
	if err := qs.FixTree(); err == nil || !strings.Contains(err.Error(), "duplicate node path") {
		t.Fatalf("repair with duplicate paths = %v", err)
	}
	requireFixTreeNode(t, qs, first.Key, first.Path, first.Depth, first.Numchild)
	requireFixTreeNode(t, qs, second.Key, second.Path, second.Depth, second.Numchild)
}

func TestFixTreeCapacity(t *testing.T) {
	for _, prefix := range []string{"", "AB"} {
		t.Run(fmt.Sprintf("parent_%q", prefix), func(t *testing.T) {
			setupTreeTest(t, &pathTestModel[binaryPathTestConfig]{})
			var qs = treenode.NewTreeQuerySet(&pathTestModel[binaryPathTestConfig]{}).WithContext(t.Context())
			var nodes []*pathTestModel[binaryPathTestConfig]
			if prefix != "" {
				nodes = append(nodes, fixTreeNode[binaryPathTestConfig]("parent", prefix, 51, 64))
			}
			for _, step := range []string{"AA", "AB", "BA", "BB"} {
				nodes = append(nodes, fixTreeNode[binaryPathTestConfig](step, prefix+step, 4, 2))
			}
			if _, err := qs.Base().BulkCreate(nodes); err != nil {
				t.Fatal(err)
			}
			if err := qs.FixTree(); !errors.Is(err, treenode.ErrTooManyAncestors) {
				t.Fatalf("repair over capacity = %v, want ErrTooManyAncestors", err)
			}
			for _, node := range nodes {
				requireFixTreeNode(t, qs, node.Key, node.Path, node.Depth, node.Numchild)
			}
			if _, err := qs.Base().Filter("Key", "BB").Delete(); err != nil {
				t.Fatal(err)
			}
			if err := qs.FixTree(); err != nil {
				t.Fatal(err)
			}
			requireFixTreeNode(t, qs, "AA", prefix+"AB", int64(len(prefix)/2), 0)
			requireFixTreeNode(t, qs, "AB", prefix+"BA", int64(len(prefix)/2), 0)
			requireFixTreeNode(t, qs, "BA", prefix+"BB", int64(len(prefix)/2), 0)
		})
	}
}

func TestFixTreeEmptyHealthyAndScoped(t *testing.T) {
	setupTreeTest(t, &pathTestModel[decimalPathTestConfig]{})
	var ctx = t.Context()
	var qs = treenode.NewTreeQuerySet(&pathTestModel[decimalPathTestConfig]{}).WithContext(ctx)
	if err := qs.FixTree(); err != nil {
		t.Fatalf("empty repair = %v", err)
	}
	var root = &pathTestModel[decimalPathTestConfig]{Key: "root"}
	if err := qs.AddRoot(root); err != nil {
		t.Fatal(err)
	}
	if err := qs.FixTree(); !errors.Is(err, dbErrors.NoChanges) {
		t.Fatalf("healthy repair = %v, want NoChanges", err)
	}
	if _, err := qs.Base().Filter("Key", root.Key).BulkUpdate(expr.As("Numchild", expr.V(9))); err != nil {
		t.Fatal(err)
	}
	if err := qs.WithContext(queries.CommitContext(ctx, false)).FixTree(); err != nil {
		t.Fatalf("non-commit repair = %v", err)
	}
	for _, scoped := range []*treenode.TreeQuerySet[*pathTestModel[decimalPathTestConfig]]{
		qs.Filter("Key", root.Key),
		qs.GroupBy("Path"),
		qs.Having("Depth", 0),
	} {
		if err := scoped.FixTree(); err == nil || !strings.Contains(err.Error(), "requires an unfiltered") {
			t.Fatalf("scoped repair = %v", err)
		}
	}
	requireFixTreeNode(t, qs, root.Key, root.Path, 0, 9)
	if err := qs.FixTree(); err != nil {
		t.Fatal(err)
	}
	requireFixTreeNode(t, qs, root.Key, root.Path, 0, 0)
}

func TestFixTreeProcessesMoreThanDefaultLimit(t *testing.T) {
	setupTreeTest(t, &pathTestModel[decimalPathTestConfig]{})
	var qs = treenode.NewTreeQuerySet(&pathTestModel[decimalPathTestConfig]{}).WithContext(t.Context())
	const children = 512
	for branch, path := range []string{"004", "008"} {
		var nodes = []*pathTestModel[decimalPathTestConfig]{fixTreeNode[decimalPathTestConfig](fmt.Sprintf("root_%d", branch), path, 5, 1)}
		for i := 1; i <= children; i++ {
			nodes = append(nodes, fixTreeNode[decimalPathTestConfig](fmt.Sprintf("%d_%d", branch, i), fmt.Sprintf("%s%03d", path, i+19), 9, 9))
		}
		for batch := range slices.Chunk(nodes, 100) {
			if _, err := qs.Base().BulkCreate(batch); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := qs.FixTree(); err != nil {
		t.Fatal(err)
	}
	for branch, path := range []string{"001", "002"} {
		requireFixTreeNode(t, qs, fmt.Sprintf("root_%d", branch), path, 0, children)
		for _, i := range []int{1, 99, 100, 101, 500, children} {
			requireFixTreeNode(t, qs, fmt.Sprintf("%d_%d", branch, i), fmt.Sprintf("%s%03d", path, i), 1, 0)
		}
	}
	if count, err := qs.Count(); err != nil || count != 2*(children+1) {
		t.Fatalf("repaired node count = %d, %v", count, err)
	}
	if err := qs.FixTree(); !errors.Is(err, dbErrors.NoChanges) {
		t.Fatalf("second large repair = %v, want NoChanges", err)
	}
}

func TestFixTreePreservesRelations(t *testing.T) {
	var tree = setupArchiveTree(t)
	var paths = map[int64]string{tree.letters.ID: "001005", tree.leaf.ID: "001005009"}
	for id, path := range paths {
		if _, err := tree.qs.Base().Filter("ID", id).BulkUpdate(
			expr.As("Path", expr.V(path)),
			expr.As("Depth", expr.V(4)),
			expr.As("Numchild", expr.V(10)),
		); err != nil {
			t.Fatal(err)
		}
	}
	var scoped = tree.qs.SelectRelated("Curator", "Profile").Preload("Tags")
	if err := scoped.FixTree(); err != nil {
		t.Fatal(err)
	}
	var letters, err = scoped.GetNodeByID(tree.letters.ID)
	if err != nil {
		t.Fatal(err)
	}
	if letters.Path != "001002" || letters.Numchild != 1 || letters.Title != tree.letters.Title {
		t.Fatalf("repaired letters = %q, %d children, title %q", letters.Path, letters.Numchild, letters.Title)
	}
	if letters.Curator == nil || letters.Curator.ID != tree.bea.ID || letters.Profile == nil || letters.Profile.ID != tree.paper.ID {
		t.Fatal("repair changed the curator or profile")
	}
	if labels := archiveTagLabels(letters); !slices.Equal(labels, []string{"Cataloged", "Rare"}) {
		t.Fatalf("tags after repair = %v", labels)
	}
	if leaf, err := tree.qs.GetNodeByID(tree.leaf.ID); err != nil || leaf.Path != "001002001" || leaf.Depth != 2 || leaf.Numchild != 0 {
		t.Fatalf("repaired leaf = %v, %v", leaf, err)
	}
	if count, err := queries.GetQuerySetWithContext(t.Context(), &ArchiveFolderTag{}).Count(); err != nil || count != 5 {
		t.Fatalf("through rows after repair = %d, %v", count, err)
	}
}

func TestFixTreeRepairsOnlyItsModelTable(t *testing.T) {
	setupTreeTest(t, &TreeArchive{}, &TreeLabel{})
	var ctx = t.Context()
	var archives = treenode.NewTreeQuerySet(&TreeArchive{}).WithContext(ctx)
	var labels = treenode.NewTreeQuerySet[treenode.Model](&TreeLabel{}).WithContext(ctx)
	var archive = &TreeArchive{
		Key:  drivers.NewULID(),
		Name: "Letters",
		Node: &treenode.TreeNode[*TreeArchive]{Path: "004", Depth: 9, Numchild: 3},
	}
	var label = &TreeLabel{Code: "letters", TreeNode: treenode.TreeNode[treenode.Model]{Path: "004", Depth: 7, Numchild: 6}}
	if _, err := archives.Base().BulkCreate([]*TreeArchive{archive}); err != nil {
		t.Fatal(err)
	}
	if _, err := labels.Base().BulkCreate([]treenode.Model{label}); err != nil {
		t.Fatal(err)
	}
	if err := archives.FixTree(); err != nil {
		t.Fatal(err)
	}
	if repaired, err := archives.GetNodeByID(archive.Key); err != nil || repaired.Node.Path != "001" || repaired.Node.Depth != 0 || repaired.Node.Numchild != 0 || repaired.Name != archive.Name {
		t.Fatalf("repaired archive = %v, %v", repaired, err)
	}
	var other, err = labels.GetNodeByID(label.Code)
	if err != nil {
		t.Fatal(err)
	}
	if node := other.TreeNodeObject(); node.Path != "004" || node.Depth != 7 || node.Numchild != 6 {
		t.Fatalf("repair changed the other table: %+v", node)
	}
	if err := labels.FixTree(); err != nil {
		t.Fatal(err)
	}
	if other, err = labels.GetNodeByPath("001"); err != nil || other.(*TreeLabel).Code != label.Code {
		t.Fatalf("repaired label = %v, %v", other, err)
	}
}

func fixTreeNode[C pathTestConfig](key, path string, depth, numchild int64) *pathTestModel[C] {
	return &pathTestModel[C]{
		TreeNode: treenode.TreeNode[*pathTestModel[C]]{Path: path, Depth: depth, Numchild: numchild},
		Key:      key,
	}
}

func requireFixTreeNode[C pathTestConfig](t *testing.T, qs *treenode.TreeQuerySet[*pathTestModel[C]], key, path string, depth, numchild int64) *pathTestModel[C] {
	t.Helper()
	var node, err = qs.GetNodeByID(key)
	if err != nil {
		t.Fatal(err)
	}
	if node.Path != path || node.Depth != depth || node.Numchild != numchild {
		t.Fatalf("node %q = {%q %d %d}, want {%q %d %d}", key, node.Path, node.Depth, node.Numchild, path, depth, numchild)
	}
	return node
}

var errFixTreeBlocked = errors.New("blocked tree repair test update")

type RepairTestNode struct {
	treenode.TreeNode[*RepairTestNode]
	Key   string `attrs:"primary;max_length=255"`
	Block bool
}

func (n *RepairTestNode) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*RepairTestNode, any](ctx, n,
		attrs.NewField(n, "Key"),
		attrs.NewField(n, "Block"),
		n.TreeNode.Fields,
	)
}

func (n *RepairTestNode) BeforeUpdate(context.Context) error {
	if n.Block {
		return errFixTreeBlocked
	}
	return nil
}

func TestFixTreeSkipsHealthyRowsAndRespectsCancellation(t *testing.T) {
	setupTreeTest(t, &RepairTestNode{})
	var ctx = t.Context()
	var qs = treenode.NewTreeQuerySet(&RepairTestNode{}).WithContext(ctx)
	var healthy = &RepairTestNode{Key: "healthy", Block: true, TreeNode: treenode.TreeNode[*RepairTestNode]{Path: "001"}}
	var sparse = &RepairTestNode{Key: "sparse", TreeNode: treenode.TreeNode[*RepairTestNode]{Path: "008", Depth: 4}}
	if _, err := qs.Base().BulkCreate([]*RepairTestNode{healthy, sparse}); err != nil {
		t.Fatal(err)
	}
	var canceled, cancel = context.WithCancel(ctx)
	cancel()
	if err := qs.WithContext(canceled).FixTree(); err == nil {
		t.Fatal("canceled repair succeeded")
	}
	if sparse, err := qs.GetNodeByID(sparse.Key); err != nil || sparse.Path != "008" || sparse.Depth != 4 {
		t.Fatalf("node after cancellation = %v, %v", sparse, err)
	}
	if err := qs.FixTree(); err != nil {
		t.Fatal(err)
	}
	if healthy, err := qs.GetNodeByID(healthy.Key); err != nil || healthy.Path != "001" || !healthy.Block {
		t.Fatalf("healthy node after repair = %v, %v", healthy, err)
	}
	if sparse, err := qs.GetNodeByID(sparse.Key); err != nil || sparse.Path != "002" || sparse.Depth != 0 {
		t.Fatalf("sparse node after repair = %v, %v", sparse, err)
	}
}

func TestFixTreeRollsBackTemporaryPaths(t *testing.T) {
	for _, nested := range []bool{false, true} {
		t.Run(fmt.Sprintf("nested_%t", nested), func(t *testing.T) {
			setupTreeTest(t, &RepairTestNode{})
			var ctx = t.Context()
			var qs = treenode.NewTreeQuerySet(&RepairTestNode{}).WithContext(ctx)
			var parent = &RepairTestNode{Key: "parent", TreeNode: treenode.TreeNode[*RepairTestNode]{Path: "004", Numchild: 7}}
			var child = &RepairTestNode{Key: "child", Block: true, TreeNode: treenode.TreeNode[*RepairTestNode]{Path: "004007", Depth: 10}}
			if _, err := qs.Base().BulkCreate([]*RepairTestNode{parent, child}); err != nil {
				t.Fatal(err)
			}
			var repairQS = qs
			if nested {
				var txCtx, tx, err = queries.StartTransaction(ctx)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = tx.Rollback(txCtx) })
				repairQS = qs.WithContext(txCtx)
				if _, err := repairQS.Base().Filter("Key", parent.Key).BulkUpdate(expr.As("Numchild", expr.V(8))); err != nil {
					t.Fatal(err)
				}
				if err := repairQS.FixTree(); err == nil || !strings.Contains(err.Error(), "outside an active transaction") {
					t.Fatalf("nested repair = %v, want active transaction error", err)
				}
				if err := tx.Commit(txCtx); err != nil {
					t.Fatal(err)
				}
			} else {
				var implicit = queries.QUERYSET_CREATE_IMPLICIT_TRANSACTION
				queries.QUERYSET_CREATE_IMPLICIT_TRANSACTION = false
				t.Cleanup(func() { queries.QUERYSET_CREATE_IMPLICIT_TRANSACTION = implicit })
				if err := repairQS.FixTree(); !errors.Is(err, errFixTreeBlocked) {
					t.Fatalf("repair = %v, want blocked update", err)
				}
			}
			var wantCount int64 = 7
			if nested {
				wantCount = 8
			}
			if row, err := qs.GetNodeByID(parent.Key); err != nil || row.Path != parent.Path || row.Numchild != wantCount {
				t.Fatalf("parent after rollback = %v, %v", row, err)
			}
			if row, err := qs.GetNodeByID(child.Key); err != nil || row.Path != child.Path || row.Depth != child.Depth || !row.Block {
				t.Fatalf("child after rollback = %v, %v", row, err)
			}
			if _, err := qs.Base().Filter("Key", child.Key).BulkUpdate(expr.As("Block", expr.V(false))); err != nil {
				t.Fatal(err)
			}
			if err := qs.FixTree(); err != nil {
				t.Fatal(err)
			}
			if row, err := qs.GetNodeByID(child.Key); err != nil || row.Path != "001001" || row.Depth != 1 {
				t.Fatalf("child after retry = %v, %v", row, err)
			}
		})
	}
}
