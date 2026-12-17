//go:build test

package treenode_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/Nigel2392/go-django/contrib/treenode"
)

type walkTree = treenode.Tree[*Category]

// newWalkTree builds an in-memory tree (virtual root has a nil Model):
//
//	(root)
//	├── a
//	│   ├── a1
//	│   │   └── a1x
//	│   └── a2
//	└── b
//	    └── b1
func newWalkTree() (root, a, a1, a1x, a2, b, b1 *walkTree) {
	root = &walkTree{}
	a = &walkTree{Model: &Category{Key: "a"}, Parent: root}
	a1 = &walkTree{Model: &Category{Key: "a1"}, Parent: a}
	a1x = &walkTree{Model: &Category{Key: "a1x"}, Parent: a1}
	a2 = &walkTree{Model: &Category{Key: "a2"}, Parent: a}
	b = &walkTree{Model: &Category{Key: "b"}, Parent: root}
	b1 = &walkTree{Model: &Category{Key: "b1"}, Parent: b}

	root.Children = []*walkTree{a, b}
	a.Children = []*walkTree{a1, a2}
	a1.Children = []*walkTree{a1x}
	b.Children = []*walkTree{b1}
	return
}

func visitKey(n *walkTree, depth int) string {
	if n.Model == nil {
		return fmt.Sprintf("(root)@%d", depth)
	}
	return fmt.Sprintf("%s@%d", n.Model.Key, depth)
}

func TestTreeWalk(t *testing.T) {
	walkKeys := func(tree *walkTree, fn func(n *walkTree, depth int) (bool, error)) ([]string, *walkTree, error) {
		var got []string
		found, err := tree.Walk(func(n *walkTree, depth int) (bool, error) {
			got = append(got, visitKey(n, depth))
			if fn == nil {
				return true, nil
			}
			return fn(n, depth)
		})
		return got, found, err
	}
	isKey := func(n *walkTree, key string) bool { return n.Model != nil && n.Model.Key == key }

	t.Run("visits receiver first, then descendants in pre-order with depth", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		got, found, err := walkKeys(root, nil)
		if err != nil || found != nil {
			t.Fatalf("Walk = %v, %v; want nil, nil", found, err)
		}
		want := []string{"(root)@0", "a@1", "a1@2", "a1x@3", "a2@2", "b@1", "b1@2"}
		if !slices.Equal(got, want) {
			t.Fatalf("visited %v, want %v", got, want)
		}
	})

	t.Run("receiver is passed as the node itself", func(t *testing.T) {
		_, a, _, _, _, _, _ := newWalkTree()
		var first *walkTree
		_, _ = a.Walk(func(n *walkTree, depth int) (bool, error) {
			if first == nil {
				first = n
			}
			return false, nil
		})
		if first != a {
			t.Fatalf("first visited = %v, want receiver", first)
		}
	})

	t.Run("subtree starts at depth 0 with the subtree root", func(t *testing.T) {
		_, a, _, _, _, _, _ := newWalkTree()
		got, _, err := walkKeys(a, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"a@0", "a1@1", "a1x@2", "a2@1"}
		if !slices.Equal(got, want) {
			t.Fatalf("visited %v, want %v", got, want)
		}
	})

	t.Run("leaf receiver is visited once", func(t *testing.T) {
		_, _, _, a1x, _, _, _ := newWalkTree()
		got, found, err := walkKeys(a1x, nil)
		if err != nil || found != nil || !slices.Equal(got, []string{"a1x@0"}) {
			t.Fatalf("visited %v, found %v, err %v", got, found, err)
		}
	})

	t.Run("empty tree visits only the receiver", func(t *testing.T) {
		got, _, err := walkKeys(&walkTree{}, nil)
		if err != nil || !slices.Equal(got, []string{"(root)@0"}) {
			t.Fatalf("visited %v, err %v", got, err)
		}
	})

	t.Run("leaf returning deeper continues with later siblings", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		got, _, _ := walkKeys(root, nil)
		if len(got) != 7 {
			t.Fatalf("visited %v, want 7 nodes", got)
		}
		iA2, iB := slices.Index(got, "a2@2"), slices.Index(got, "b@1")
		if iA2 < 0 || iB < 0 || iA2 > iB {
			t.Fatalf("siblings out of order: %v", got)
		}
	})

	t.Run("deeper false on receiver visits only the receiver", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		got, _, _ := walkKeys(root, func(n *walkTree, depth int) (bool, error) { return false, nil })
		if !slices.Equal(got, []string{"(root)@0"}) {
			t.Fatalf("visited %v", got)
		}
	})

	t.Run("deeper false skips that subtree only", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		got, _, _ := walkKeys(root, func(n *walkTree, depth int) (bool, error) { return !isKey(n, "a"), nil })
		want := []string{"(root)@0", "a@1", "b@1", "b1@2"}
		if !slices.Equal(got, want) {
			t.Fatalf("visited %v, want %v", got, want)
		}
	})

	t.Run("deeper false on a nested node skips only its children", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		got, _, _ := walkKeys(root, func(n *walkTree, depth int) (bool, error) { return !isKey(n, "a1"), nil })
		want := []string{"(root)@0", "a@1", "a1@2", "a2@2", "b@1", "b1@2"}
		if !slices.Equal(got, want) {
			t.Fatalf("visited %v, want %v", got, want)
		}
	})

	t.Run("deeper false at depth 1 visits only top level", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		got, _, _ := walkKeys(root, func(n *walkTree, depth int) (bool, error) { return depth < 1, nil })
		want := []string{"(root)@0", "a@1", "b@1"}
		if !slices.Equal(got, want) {
			t.Fatalf("visited %v, want %v", got, want)
		}
	})

	t.Run("ErrStopTreeIter returns the node and stops", func(t *testing.T) {
		root, _, _, a1x, _, _, _ := newWalkTree()
		got, found, err := walkKeys(root, func(n *walkTree, depth int) (bool, error) {
			if isKey(n, "a1x") {
				return true, treenode.ErrStopTreeIter
			}
			return true, nil
		})
		if err != nil || found != a1x {
			t.Fatalf("found = %v, err = %v", found, err)
		}
		want := []string{"(root)@0", "a@1", "a1@2", "a1x@3"}
		if !slices.Equal(got, want) {
			t.Fatalf("visited %v, want %v", got, want)
		}
	})

	t.Run("ErrStopTreeIter on the receiver returns the receiver", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		got, found, err := walkKeys(root, func(n *walkTree, depth int) (bool, error) {
			return true, treenode.ErrStopTreeIter
		})
		if err != nil || found != root || len(got) != 1 {
			t.Fatalf("found = %v, err = %v, visited %v", found, err, got)
		}
	})

	t.Run("wrapped ErrStopTreeIter stops", func(t *testing.T) {
		root, _, _, _, a2, _, _ := newWalkTree()
		_, found, err := walkKeys(root, func(n *walkTree, depth int) (bool, error) {
			if isKey(n, "a2") {
				return false, fmt.Errorf("found it: %w", treenode.ErrStopTreeIter)
			}
			return true, nil
		})
		if err != nil || found != a2 {
			t.Fatalf("found = %v, err = %v", found, err)
		}
	})

	t.Run("other errors are returned and stop the walk", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		boom := errors.New("boom")
		got, found, err := walkKeys(root, func(n *walkTree, depth int) (bool, error) {
			if isKey(n, "a1") {
				return true, boom
			}
			return true, nil
		})
		if !errors.Is(err, boom) || found != nil {
			t.Fatalf("found = %v, err = %v; want nil, boom", found, err)
		}
		if !slices.Equal(got, []string{"(root)@0", "a@1", "a1@2"}) {
			t.Fatalf("visited %v", got)
		}
	})

	t.Run("nil receiver", func(t *testing.T) {
		var root *walkTree
		found, err := root.Walk(func(n *walkTree, depth int) (bool, error) {
			t.Fatal("walk must not be called")
			return true, nil
		})
		if err != nil || found != nil {
			t.Fatalf("found = %v, err = %v", found, err)
		}
	})

	t.Run("depth equals Parent chain length", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		_, _ = root.Walk(func(n *walkTree, depth int) (bool, error) {
			var d int
			for p := n.Parent; p != nil; p = p.Parent {
				d++
			}
			if d != depth {
				t.Fatalf("node %v: depth %d, parent chain %d", n.Model, depth, d)
			}
			return true, nil
		})
	})

	t.Run("deep chain does not overflow", func(t *testing.T) {
		root := &walkTree{}
		current := root
		const depth = 50000
		for i := 0; i < depth; i++ {
			child := &walkTree{Model: &Category{Key: "n"}, Parent: current}
			current.Children = []*walkTree{child}
			current = child
		}
		var count, maxDepth int
		_, err := root.Walk(func(n *walkTree, d int) (bool, error) {
			count++
			maxDepth = d
			return true, nil
		})
		if err != nil || count != depth+1 || maxDepth != depth {
			t.Fatalf("count = %d, maxDepth = %d, err = %v", count, maxDepth, err)
		}
	})

	t.Run("wide tree visits every child in order", func(t *testing.T) {
		root := &walkTree{}
		const width = 1000
		for i := 0; i < width; i++ {
			root.Children = append(root.Children, &walkTree{Model: &Category{Key: fmt.Sprint(i)}, Parent: root})
		}
		count := -1 // the receiver is visited first
		_, err := root.Walk(func(n *walkTree, d int) (bool, error) {
			if count >= 0 && (n.Model.Key != fmt.Sprint(count) || d != 1) {
				t.Fatalf("node %s at depth %d, want %d at 1", n.Model.Key, d, count)
			}
			count++
			return true, nil
		})
		if err != nil || count != width {
			t.Fatalf("count = %d, err = %v", count, err)
		}
	})
}

func TestTreeForEach(t *testing.T) {
	t.Run("top down visits receiver first then children pre-order", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		var got []string
		err := root.ForEach(true, func(n *walkTree, depth int) error {
			got = append(got, visitKey(n, depth))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		var want = []string{"(root)@0", "a@1", "a1@2", "a1x@3", "a2@2", "b@1", "b1@2"}
		if !slices.Equal(got, want) {
			t.Fatalf("visited %v, want %v", got, want)
		}
	})

	t.Run("bottom up visits children before parents", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		var got []string
		err := root.ForEach(false, func(n *walkTree, depth int) error {
			got = append(got, visitKey(n, depth))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		var want = []string{"a1x@3", "a1@2", "a2@2", "a@1", "b1@2", "b@1", "(root)@0"}
		if !slices.Equal(got, want) {
			t.Fatalf("visited %v, want %v", got, want)
		}
	})

	t.Run("subtree receiver starts at depth 0", func(t *testing.T) {
		_, a, _, _, _, _, _ := newWalkTree()
		var got []string
		_ = a.ForEach(true, func(n *walkTree, depth int) error {
			got = append(got, visitKey(n, depth))
			return nil
		})
		var want = []string{"a@0", "a1@1", "a1x@2", "a2@1"}
		if !slices.Equal(got, want) {
			t.Fatalf("visited %v, want %v", got, want)
		}
	})

	t.Run("leaf receiver is visited once", func(t *testing.T) {
		_, _, _, a1x, _, _, _ := newWalkTree()
		for _, topDown := range []bool{true, false} {
			var got []string
			var err = a1x.ForEach(topDown, func(n *walkTree, depth int) error {
				got = append(got, visitKey(n, depth))
				return nil
			})
			if err != nil || !slices.Equal(got, []string{"a1x@0"}) {
				t.Fatalf("topDown=%v visited %v, err %v", topDown, got, err)
			}
		}
	})

	t.Run("empty tree visits only the receiver", func(t *testing.T) {
		var root = &walkTree{}
		var calls int
		for _, topDown := range []bool{true, false} {
			calls = 0
			var err = root.ForEach(topDown, func(n *walkTree, depth int) error {
				calls++
				return nil
			})
			if err != nil || calls != 1 {
				t.Fatalf("topDown=%v calls = %d, err = %v", topDown, calls, err)
			}
		}
	})

	t.Run("ErrStopTreeIter stops top down and returns nil", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		var got []string
		err := root.ForEach(true, func(n *walkTree, depth int) error {
			got = append(got, visitKey(n, depth))
			if n.Model != nil && n.Model.Key == "a1x" {
				return treenode.ErrStopTreeIter
			}
			return nil
		})
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		var want = []string{"(root)@0", "a@1", "a1@2", "a1x@3"}
		if !slices.Equal(got, want) {
			t.Fatalf("visited %v, want %v", got, want)
		}
	})

	t.Run("ErrStopTreeIter stops bottom up and returns nil", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		var got []string
		err := root.ForEach(false, func(n *walkTree, depth int) error {
			got = append(got, visitKey(n, depth))
			if n.Model != nil && n.Model.Key == "a1" {
				return treenode.ErrStopTreeIter
			}
			return nil
		})
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		var want = []string{"a1x@3", "a1@2"}
		if !slices.Equal(got, want) {
			t.Fatalf("visited %v, want %v", got, want)
		}
	})

	t.Run("ErrStopTreeIter on the receiver", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		var calls int
		var err = root.ForEach(true, func(n *walkTree, depth int) error {
			calls++
			return treenode.ErrStopTreeIter
		})
		if err != nil || calls != 1 {
			t.Fatalf("calls = %d, err = %v", calls, err)
		}
	})

	t.Run("wrapped ErrStopTreeIter stops and returns nil", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		var calls int
		var err = root.ForEach(true, func(n *walkTree, depth int) error {
			calls++
			if calls == 3 {
				return fmt.Errorf("enough: %w", treenode.ErrStopTreeIter)
			}
			return nil
		})
		if err != nil || calls != 3 {
			t.Fatalf("calls = %d, err = %v", calls, err)
		}
	})

	t.Run("other errors are returned and stop iteration", func(t *testing.T) {
		var boom = errors.New("boom")
		for _, topDown := range []bool{true, false} {
			root, _, _, _, _, _, _ := newWalkTree()
			var calls int
			var err = root.ForEach(topDown, func(n *walkTree, depth int) error {
				calls++
				if calls == 2 {
					return boom
				}
				return nil
			})
			if !errors.Is(err, boom) || calls != 2 {
				t.Fatalf("topDown=%v calls = %d, err = %v", topDown, calls, err)
			}
		}
	})

	t.Run("visits every node exactly once", func(t *testing.T) {
		for _, topDown := range []bool{true, false} {
			root, _, _, _, _, _, _ := newWalkTree()
			var seen = map[*walkTree]int{}
			_ = root.ForEach(topDown, func(n *walkTree, depth int) error {
				seen[n]++
				return nil
			})
			if len(seen) != 7 {
				t.Fatalf("topDown=%v saw %d distinct nodes, want 7", topDown, len(seen))
			}
			for n, c := range seen {
				if c != 1 {
					t.Fatalf("topDown=%v node %v visited %d times", topDown, n.Model, c)
				}
			}
		}
	})

	t.Run("depth matches Parent chain length", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		_ = root.ForEach(true, func(n *walkTree, depth int) error {
			var d int
			for p := n.Parent; p != nil; p = p.Parent {
				d++
			}
			if d != depth {
				t.Fatalf("node %v: depth %d, parent chain %d", n.Model, depth, d)
			}
			return nil
		})
	})
}

func TestTreeWalkAndForEachAgree(t *testing.T) {
	root, _, _, _, _, _, _ := newWalkTree()

	var walked []string
	_, _ = root.Walk(func(n *walkTree, depth int) (bool, error) {
		walked = append(walked, visitKey(n, depth))
		return true, nil
	})

	var each []string
	_ = root.ForEach(true, func(n *walkTree, depth int) error {
		each = append(each, visitKey(n, depth))
		return nil
	})

	if !slices.Equal(walked, each) {
		t.Fatalf("Walk order %v != ForEach(topDown) order %v", walked, each)
	}
}

// TestTreeWalkFromQuerySet runs Walk and ForEach on a tree built from the database.
func TestTreeWalkFromQuerySet(t *testing.T) {
	setupTreeTest(t, &Category{})

	var ctx = t.Context()
	var qs = treenode.NewTreeQuerySet(&Category{}).WithContext(ctx)
	var (
		r1  = &Category{Key: "r1"}
		r2  = &Category{Key: "r2"}
		c1  = &Category{Key: "c1"}
		c2  = &Category{Key: "c2"}
		gc1 = &Category{Key: "gc1"}
	)
	if err := qs.AddRoots(r1, r2); err != nil {
		t.Fatal(err)
	}
	if err := qs.AddChildren(r1, c1, c2); err != nil {
		t.Fatal(err)
	}
	if err := qs.AddChildren(c1, gc1); err != nil {
		t.Fatal(err)
	}

	tree, err := qs.Tree()
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	found, err := tree.Walk(func(n *walkTree, depth int) (bool, error) {
		got = append(got, visitKey(n, depth))
		if n.Model != nil && depth != int(n.Model.Depth)+1 {
			t.Errorf("%s: walk depth %d != model depth %d + 1", n.Model.Key, depth, n.Model.Depth)
		}
		return true, nil
	})
	if err != nil || found != nil {
		t.Fatalf("found = %v, err = %v", found, err)
	}
	var want = []string{"(root)@0", "r1@1", "c1@2", "gc1@3", "c2@2", "r2@1"}
	if !slices.Equal(got, want) {
		t.Fatalf("visited %v, want %v", got, want)
	}

	found, err = tree.Walk(func(n *walkTree, depth int) (bool, error) {
		if n.Model != nil && n.Model.Key == "c2" {
			return false, treenode.ErrStopTreeIter
		}
		return true, nil
	})
	if err != nil || found == nil || found.Model.Key != "c2" || found.Parent == nil || found.Parent.Model.Key != "r1" {
		t.Fatalf("found = %v, err = %v", found, err)
	}

	var bottomUp []string
	if err = tree.ForEach(false, func(n *walkTree, depth int) error {
		if n.Model != nil {
			bottomUp = append(bottomUp, n.Model.Key)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want = []string{"gc1", "c1", "c2", "r1", "r2"}
	if !slices.Equal(bottomUp, want) {
		t.Fatalf("bottom-up visited %v, want %v", bottomUp, want)
	}
}

func TestTreeDescendants(t *testing.T) {
	keysOf := func(nodes []*walkTree) []string {
		out := make([]string, 0, len(nodes))
		for _, n := range nodes {
			if n.Model == nil {
				out = append(out, "(root)")
			} else {
				out = append(out, n.Model.Key)
			}
		}
		return out
	}

	t.Run("exclusive default omits receiver", func(t *testing.T) {
		root, a, _, a1x, _, _, _ := newWalkTree()

		if got := keysOf(root.Descendants()); !slices.Equal(got, []string{"a", "a1", "a1x", "a2", "b", "b1"}) {
			t.Fatalf("root.Descendants() = %v", got)
		}
		if got := keysOf(a.Descendants()); !slices.Equal(got, []string{"a1", "a1x", "a2"}) {
			t.Fatalf("a.Descendants() = %v", got)
		}
		if got := a1x.Descendants(); len(got) != 0 {
			t.Fatalf("leaf.Descendants() = %v, want empty", keysOf(got))
		}
	})

	t.Run("inclusive includes receiver first", func(t *testing.T) {
		root, a, _, a1x, _, _, _ := newWalkTree()

		if got := keysOf(root.Descendants(true)); !slices.Equal(got, []string{"(root)", "a", "a1", "a1x", "a2", "b", "b1"}) {
			t.Fatalf("root.Descendants(true) = %v", got)
		}
		if got := keysOf(a.Descendants(true)); !slices.Equal(got, []string{"a", "a1", "a1x", "a2"}) {
			t.Fatalf("a.Descendants(true) = %v", got)
		}
		if got := keysOf(a1x.Descendants(true)); !slices.Equal(got, []string{"a1x"}) {
			t.Fatalf("leaf.Descendants(true) = %v", got)
		}
	})

	t.Run("DescendantsIter stops early on break", func(t *testing.T) {
		root, _, _, _, _, _, _ := newWalkTree()
		var got []string
		for n := range root.DescendantsIter() {
			got = append(got, n.Model.Key)
			if n.Model.Key == "a1" {
				break
			}
		}
		if !slices.Equal(got, []string{"a", "a1"}) {
			t.Fatalf("early-stopped DescendantsIter = %v, want [a a1]", got)
		}
	})

	t.Run("nil receiver", func(t *testing.T) {
		var nilTree *walkTree
		if got := nilTree.Descendants(); len(got) != 0 {
			t.Fatalf("nil.Descendants() = %v, want empty", got)
		}
		if got := nilTree.Descendants(true); len(got) != 0 {
			t.Fatalf("nil.Descendants(true) = %v, want empty", got)
		}
	})
}
