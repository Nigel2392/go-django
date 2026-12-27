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
	"github.com/Nigel2392/go-django/src/core/attrs"
)

type pathTestConfig interface {
	config() treenode.PathConfig
	tableName() string
}

type decimalPathTestConfig struct{}
type hexPathTestConfig struct{}
type lettersPathTestConfig struct{}
type binaryPathTestConfig struct{}
type singlePathTestConfig struct{}

func (decimalPathTestConfig) config() treenode.PathConfig {
	return treenode.PathConfig{}
}

func (hexPathTestConfig) config() treenode.PathConfig {
	return treenode.PathConfig{Alphabet: "0123456789ABCDEF", StepLen: 2}
}

func (lettersPathTestConfig) config() treenode.PathConfig {
	return treenode.PathConfig{Alphabet: "ABCDEFGH", StepLen: 2}
}

func (binaryPathTestConfig) config() treenode.PathConfig {
	return treenode.PathConfig{Alphabet: "AB", StepLen: 2}
}

func (singlePathTestConfig) config() treenode.PathConfig {
	return treenode.PathConfig{Alphabet: "abcd", StepLen: 1}
}

func (decimalPathTestConfig) tableName() string { return "tree_path_test_decimal" }
func (hexPathTestConfig) tableName() string     { return "tree_path_test_hex" }
func (lettersPathTestConfig) tableName() string { return "tree_path_test_letters" }
func (binaryPathTestConfig) tableName() string  { return "tree_path_test_binary" }
func (singlePathTestConfig) tableName() string  { return "tree_path_test_single" }

type pathTestModel[C pathTestConfig] struct {
	treenode.TreeNode[*pathTestModel[C]]
	Key string `attrs:"primary;max_length=255"`
}

func (n *pathTestModel[C]) FieldDefs(ctx context.Context) attrs.Definitions {
	var config C
	return attrs.Make[*pathTestModel[C], any](ctx, n,
		attrs.NewField(n, "Key"),
		n.TreeNode.Fields,
	).WithTableName(config.tableName())
}

func (n *pathTestModel[C]) TreePathConfig() treenode.PathConfig {
	var config C
	return config.config()
}

func TestTreePathDepthAndAlphabet(t *testing.T) {
	t.Run("decimal", func(t *testing.T) {
		testTreePathDepth[decimalPathTestConfig](t, 3, "001", "002")
	})
	t.Run("hexadecimal", func(t *testing.T) {
		testTreePathDepth[hexPathTestConfig](t, 8, "01", "02")
	})
	t.Run("letters", func(t *testing.T) {
		testTreePathDepth[lettersPathTestConfig](t, 18, "AB", "AC")
	})
	t.Run("single character", func(t *testing.T) {
		testTreePathDepth[singlePathTestConfig](t, 36, "b", "c")
	})
}

func testTreePathDepth[C pathTestConfig](t *testing.T, depth int, firstStep, secondStep string) {
	setupTreeTest(t, &pathTestModel[C]{})
	var ctx = t.Context()
	var qs = treenode.NewTreeQuerySet(&pathTestModel[C]{}).WithContext(ctx)
	var left = &pathTestModel[C]{Key: "left"}
	var right = &pathTestModel[C]{Key: "right"}
	if err := qs.AddRoots(left, right); err != nil {
		t.Fatal(err)
	}
	requireTreePath(t, left, firstStep, 0)
	requireTreePath(t, right, secondStep, 0)

	var branch = &pathTestModel[C]{Key: "branch"}
	var sibling = &pathTestModel[C]{Key: "sibling"}
	if err := qs.AddChildren(left, branch, sibling); err != nil {
		t.Fatal(err)
	}
	var leaf = branch
	for i := 2; i <= depth; i++ {
		var next = &pathTestModel[C]{Key: fmt.Sprintf("branch_%d", i)}
		if err := leaf.AddChild(ctx, next); err != nil {
			t.Fatal(err)
		}
		leaf = next
	}
	requireTreePath(t, leaf, strings.Repeat(firstStep, depth+1), int64(depth))
	requireTreeAncestors(t, leaf, depth, false)
	if err := branch.Move(ctx, leaf); err == nil {
		t.Fatal("moving a branch under its own descendant succeeded")
	}

	var rightChild = &pathTestModel[C]{Key: "right_child"}
	var destination = &pathTestModel[C]{Key: "destination"}
	var existing = &pathTestModel[C]{Key: "existing"}
	if err := right.AddChild(ctx, rightChild); err != nil {
		t.Fatal(err)
	}
	if err := rightChild.AddChild(ctx, destination); err != nil {
		t.Fatal(err)
	}
	if err := destination.AddChild(ctx, existing); err != nil {
		t.Fatal(err)
	}

	if err := branch.Move(ctx, destination); err != nil {
		t.Fatal(err)
	}
	requireTreePath(t, branch, destination.Path+secondStep, 3)
	leaf, err := qs.GetNodeByID(leaf.Key)
	if err != nil {
		t.Fatal(err)
	}
	requireTreePath(t, leaf, branch.Path+strings.Repeat(firstStep, depth-1), int64(depth+2))
	requireTreeAncestors(t, leaf, depth+2, true)
	if parent, err := branch.Parent(ctx, true); err != nil || parent == nil || parent.Key != destination.Key {
		t.Fatalf("parent after moving deeper = %v, %v", parent, err)
	}
	if count, err := branch.Siblings().Count(); err != nil || count != 1 {
		t.Fatalf("moved branch siblings = %d, %v", count, err)
	}
	if count, err := left.Descendants(true).Count(); err != nil || count != 2 {
		t.Fatalf("original subtree size after moving = %d, %v", count, err)
	}

	if err := branch.Move(ctx, right); err != nil {
		t.Fatal(err)
	}
	requireTreePath(t, branch, right.Path+secondStep, 1)
	leaf, err = qs.GetNodeByID(leaf.Key)
	if err != nil {
		t.Fatal(err)
	}
	requireTreePath(t, leaf, branch.Path+strings.Repeat(firstStep, depth-1), int64(depth))
	requireTreeAncestors(t, leaf, depth, true)
	if deleted, err := qs.Delete(branch, leaf); err != nil || deleted != int64(depth) {
		t.Fatalf("deleted overlapping branch and leaf = %d, %v, want %d", deleted, err, depth)
	}
	if loaded, err := qs.GetNodeByID(right.Key); err != nil || loaded.Numchild != 1 {
		t.Fatalf("right root after deleting branch = %v, %v", loaded, err)
	}
	if count, err := qs.Count(); err != nil || count != 6 {
		t.Fatalf("nodes after deleting branch = %d, %v, want 6", count, err)
	}
}

func requireTreePath[C pathTestConfig](t *testing.T, node *pathTestModel[C], path string, depth int64) {
	t.Helper()
	if node.Path != path || node.Depth != depth {
		t.Fatalf("node %s has path %q and depth %d, want %q and %d", node.Key, node.Path, node.Depth, path, depth)
	}
}

func requireTreeAncestors[C pathTestConfig](t *testing.T, leaf *pathTestModel[C], depth int, inclusive bool) {
	t.Helper()
	var ancestors, err = leaf.Ancestors(inclusive).OrderBy("Path").AllNodes()
	if err != nil {
		t.Fatal(err)
	}
	var count = depth
	if inclusive {
		count++
	}
	if len(ancestors) != count {
		t.Fatalf("ancestors of %s = %d, want %d", leaf.Key, len(ancestors), count)
	}
	var stepLen = len(leaf.Path) / (depth + 1)
	for i, node := range ancestors {
		requireTreePath(t, node, leaf.Path[:(i+1)*stepLen], int64(i))
	}
}

func TestTreePathAlphabetRollover(t *testing.T) {
	t.Run("decimal", func(t *testing.T) {
		testTreePathAlphabetRollover[decimalPathTestConfig](t,
			[]string{"001", "002", "003", "004", "005", "006", "007", "008", "009", "010"}, "011")
	})
	t.Run("hexadecimal", func(t *testing.T) {
		testTreePathAlphabetRollover[hexPathTestConfig](t,
			[]string{"01", "02", "03", "04", "05", "06", "07", "08", "09", "0A", "0B", "0C", "0D", "0E", "0F", "10"}, "11")
	})
	t.Run("letters", func(t *testing.T) {
		testTreePathAlphabetRollover[lettersPathTestConfig](t,
			[]string{"AB", "AC", "AD", "AE", "AF", "AG", "AH", "BA"}, "BB")
	})
}

func testTreePathAlphabetRollover[C pathTestConfig](t *testing.T, steps []string, nextStep string) {
	setupTreeTest(t, &pathTestModel[C]{})
	var ctx = t.Context()
	var qs = treenode.NewTreeQuerySet(&pathTestModel[C]{}).WithContext(ctx)
	var root = &pathTestModel[C]{Key: "root"}
	if err := qs.AddRoot(root); err != nil {
		t.Fatal(err)
	}
	var children = make([]*pathTestModel[C], len(steps))
	for i := range children {
		children[i] = &pathTestModel[C]{Key: fmt.Sprintf("child_%d", i)}
	}
	if err := qs.AddChildren(root, children...); err != nil {
		t.Fatal(err)
	}
	var paths = make([]string, len(steps))
	for i, step := range steps {
		paths[i] = root.Path + step
		requireTreePath(t, children[i], paths[i], 1)
	}
	if _, err := qs.Delete(children[1]); err != nil {
		t.Fatal(err)
	}
	var newChild = &pathTestModel[C]{Key: "new_child"}
	if err := root.AddChild(ctx, newChild); err != nil {
		t.Fatal(err)
	}
	requireTreePath(t, newChild, root.Path+nextStep, 1)
	paths = append(slices.Delete(paths, 1, 2), newChild.Path)

	var loaded, err = root.Children().OrderBy("Path").AllNodes()
	if err != nil {
		t.Fatal(err)
	}
	var got = make([]string, len(loaded))
	for i, child := range loaded {
		got[i] = child.Path
	}
	if !slices.Equal(got, paths) {
		t.Fatalf("child paths = %v, want %v", got, paths)
	}
}

func TestTreePathCapacity(t *testing.T) {
	setupTreeTest(t, &pathTestModel[binaryPathTestConfig]{})
	var ctx = t.Context()
	var qs = treenode.NewTreeQuerySet(&pathTestModel[binaryPathTestConfig]{}).WithContext(ctx)
	var left = &pathTestModel[binaryPathTestConfig]{Key: "left"}
	var right = &pathTestModel[binaryPathTestConfig]{Key: "right"}
	var last = &pathTestModel[binaryPathTestConfig]{Key: "last"}
	var extra = &pathTestModel[binaryPathTestConfig]{Key: "extra"}
	if err := qs.AddRoots(left, right); err != nil {
		t.Fatal(err)
	}
	if err := qs.AddRoots(last, extra); !errors.Is(err, treenode.ErrTooManyAncestors) {
		t.Fatalf("root batch beyond capacity = %v, want %v", err, treenode.ErrTooManyAncestors)
	}
	requireTreePath(t, last, "", 0)
	requireTreePath(t, extra, "", 0)
	if count, err := qs.RootNodes().Count(); err != nil || count != 2 {
		t.Fatalf("roots after rejected batch = %d, %v", count, err)
	}
	if err := qs.AddRoot(last); err != nil {
		t.Fatal(err)
	}
	requireTreePath(t, left, "AB", 0)
	requireTreePath(t, right, "BA", 0)
	requireTreePath(t, last, "BB", 0)
	if err := qs.AddRoot(extra); !errors.Is(err, treenode.ErrTooManyAncestors) {
		t.Fatalf("root beyond capacity = %v, want %v", err, treenode.ErrTooManyAncestors)
	}

	var children = []*pathTestModel[binaryPathTestConfig]{
		{Key: "left_first"},
		{Key: "left_second"},
		{Key: "left_third"},
	}
	if err := qs.AddChildren(left, children...); err != nil {
		t.Fatal(err)
	}
	requireTreePath(t, children[0], "ABAB", 1)
	requireTreePath(t, children[1], "ABBA", 1)
	requireTreePath(t, children[2], "ABBB", 1)
	var child = &pathTestModel[binaryPathTestConfig]{Key: "right_child"}
	if err := right.AddChild(ctx, child); err != nil {
		t.Fatal(err)
	}
	if err := child.Move(ctx, left); !errors.Is(err, treenode.ErrTooManyAncestors) {
		t.Fatalf("move into a full parent = %v, want %v", err, treenode.ErrTooManyAncestors)
	}
	requireTreePath(t, child, "BAAB", 1)
	var loaded, err = qs.GetNodeByID(child.Key)
	if err != nil {
		t.Fatal(err)
	}
	requireTreePath(t, loaded, "BAAB", 1)
	if left.Numchild != 3 || right.Numchild != 1 {
		t.Fatalf("parent counts after rejected move = %d, %d", left.Numchild, right.Numchild)
	}
	if _, err := qs.Delete(children[2]); err != nil {
		t.Fatal(err)
	}
	if err := child.Move(ctx, left); err != nil {
		t.Fatal(err)
	}
	requireTreePath(t, child, "ABBB", 1)
	if left.Numchild != 3 || right.Numchild != 0 {
		t.Fatalf("parent counts after successful move = %d, %d", left.Numchild, right.Numchild)
	}
}

type invalidPathTestModel struct {
	treenode.TreeNode[*invalidPathTestModel]
	Key    string `attrs:"primary;max_length=255"`
	config treenode.PathConfig
}

func (n *invalidPathTestModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*invalidPathTestModel, any](ctx, n,
		attrs.NewField(n, "Key"),
		n.TreeNode.Fields,
	).WithTableName("tree_path_test_invalid")
}

func (n *invalidPathTestModel) TreePathConfig() treenode.PathConfig {
	return n.config
}

func TestTreePathInvalidConfiguration(t *testing.T) {
	setupTreeTest(t, &invalidPathTestModel{})
	var cases = []struct {
		name   string
		config treenode.PathConfig
	}{
		{"single symbol", treenode.PathConfig{Alphabet: "A"}},
		{"duplicate symbol", treenode.PathConfig{Alphabet: "AAB"}},
		{"out of order", treenode.PathConfig{Alphabet: "BA"}},
		{"mixed case", treenode.PathConfig{Alphabet: "Ab"}},
		{"wildcard", treenode.PathConfig{Alphabet: "AB_"}},
		{"non-ASCII", treenode.PathConfig{Alphabet: "AÉ"}},
		{"negative width", treenode.PathConfig{StepLen: -1}},
		{"capacity overflow", treenode.PathConfig{Alphabet: "AB", StepLen: 64}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			defer func() {
				var recovered = recover()
				if err, ok := recovered.(error); !ok || !errors.Is(err, treenode.ErrInvalidPathConfig) {
					t.Fatalf("configuration %+v caused panic %v, want %v", c.config, recovered, treenode.ErrInvalidPathConfig)
				}
			}()
			treenode.NewTreeQuerySet(&invalidPathTestModel{config: c.config})
		})
	}
}
