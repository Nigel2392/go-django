//go:build test

package treenode_test

import (
	"errors"
	"testing"

	"github.com/Nigel2392/go-django/contrib/treenode"
)

func TestTreeQuerySetTree(t *testing.T) {
	setupTreeTest(t, &Category{})

	var ctx = t.Context()
	var qs = treenode.NewTreeQuerySet(&Category{}).WithContext(ctx)

	t.Run("empty", func(t *testing.T) {
		tree, err := qs.Tree()
		if err != nil {
			t.Fatalf("empty Tree() error = %v", err)
		}
		if tree == nil || tree.Model != nil || tree.Parent != nil || len(tree.Children) != 0 {
			t.Fatalf("unexpected empty tree: %+v", tree)
		}
	})

	var (
		rootA  = &Category{Key: "a", Name: "Zebra"}
		rootB  = &Category{Key: "b", Name: "Apple"}
		a1     = &Category{Key: "a1", Name: "Charlie"}
		a2     = &Category{Key: "a2", Name: "Alpha"}
		a3     = &Category{Key: "a3", Name: "Alpha"}
		a21    = &Category{Key: "a21", Name: "Delta"}
		a22    = &Category{Key: "a22", Name: "Bravo"}
		b1     = &Category{Key: "b1", Name: "Echo"}
	)
	if err := qs.AddRoots(rootA, rootB); err != nil {
		t.Fatal(err)
	}
	if err := qs.AddChildren(rootA, a1, a2, a3); err != nil {
		t.Fatal(err)
	}
	if err := qs.AddChildren(a2, a21, a22); err != nil {
		t.Fatal(err)
	}
	if err := qs.AddChildren(rootB, b1); err != nil {
		t.Fatal(err)
	}

	t.Run("full tree default path order", func(t *testing.T) {
		tree, err := qs.Tree()
		if err != nil {
			t.Fatalf("Tree() error = %v", err)
		}
		if tree.Model != nil || tree.Parent != nil {
			t.Fatalf("virtual root should have nil Model and Parent: %+v", tree)
		}
		if len(tree.Children) != 2 || tree.Children[0].Model.Key != "a" || tree.Children[1].Model.Key != "b" {
			t.Fatalf("unexpected roots: %+v", tree.Children)
		}

		nodeA := tree.Children[0]
		nodeB := tree.Children[1]
		if nodeA.Parent != nil || nodeB.Parent != nil {
			t.Fatalf("top-level nodes should have nil Parent")
		}
		if len(nodeA.Children) != 3 ||
			nodeA.Children[0].Model.Key != "a1" ||
			nodeA.Children[1].Model.Key != "a2" ||
			nodeA.Children[2].Model.Key != "a3" {
			t.Fatalf("unexpected children of a: %+v", nodeA.Children)
		}

		nodeA2 := nodeA.Children[1]
		if nodeA2.Parent != nodeA {
			t.Fatalf("a2.Parent = %v, want %v", nodeA2.Parent, nodeA)
		}
		if len(nodeA2.Children) != 2 ||
			nodeA2.Children[0].Model.Key != "a21" ||
			nodeA2.Children[1].Model.Key != "a22" {
			t.Fatalf("unexpected children of a2: %+v", nodeA2.Children)
		}
		if nodeA2.Children[0].Parent != nodeA2 || nodeA2.Children[1].Parent != nodeA2 {
			t.Fatalf("grandchild Parent pointers mismatch")
		}
		if len(nodeB.Children) != 1 || nodeB.Children[0].Model.Key != "b1" || nodeB.Children[0].Parent != nodeB {
			t.Fatalf("unexpected children of b: %+v", nodeB.Children)
		}

		if p, err := nodeA2.Children[0].Model.Parent(ctx); err != nil || p != nodeA2.Model {
			t.Fatalf("cached parent on a21 = %v, %v; want %v", p, err, nodeA2.Model)
		}
	})

	t.Run("custom orderBy with path tie-breaker", func(t *testing.T) {
		tree, err := qs.Tree("Name")
		if err != nil {
			t.Fatalf("Tree(Name) error = %v", err)
		}
		if len(tree.Children) != 2 || tree.Children[0].Model.Key != "b" || tree.Children[1].Model.Key != "a" {
			t.Fatalf("roots not ordered by Name: %+v", tree.Children)
		}
		nodeA := tree.Children[1]
		if len(nodeA.Children) != 3 ||
			nodeA.Children[0].Model.Key != "a2" ||
			nodeA.Children[1].Model.Key != "a3" ||
			nodeA.Children[2].Model.Key != "a1" {
			t.Fatalf("children of a not ordered by Name, Path: %+v", nodeA.Children)
		}
		nodeA2 := nodeA.Children[0]
		if len(nodeA2.Children) != 2 ||
			nodeA2.Children[0].Model.Key != "a22" ||
			nodeA2.Children[1].Model.Key != "a21" {
			t.Fatalf("children of a2 not ordered by Name: %+v", nodeA2.Children)
		}
	})

	t.Run("reverse path orderBy", func(t *testing.T) {
		tree, err := qs.Tree("-Path")
		if err != nil {
			t.Fatalf("Tree(-Path) error = %v", err)
		}
		if len(tree.Children) != 2 || tree.Children[0].Model.Key != "b" || tree.Children[1].Model.Key != "a" {
			t.Fatalf("roots not reverse ordered: %+v", tree.Children)
		}
		nodeA := tree.Children[1]
		if len(nodeA.Children) != 3 ||
			nodeA.Children[0].Model.Key != "a3" ||
			nodeA.Children[1].Model.Key != "a2" ||
			nodeA.Children[2].Model.Key != "a1" {
			t.Fatalf("children of a not reverse ordered: %+v", nodeA.Children)
		}
		if nodeA.Children[1].Parent != nodeA {
			t.Fatalf("parent link broken on reverse order")
		}
	})

	t.Run("preserves queryset OrderBy when orderBy omitted", func(t *testing.T) {
		tree, err := qs.OrderBy("-Name").Tree()
		if err != nil {
			t.Fatalf("OrderBy(-Name).Tree() error = %v", err)
		}
		if len(tree.Children) != 2 || tree.Children[0].Model.Key != "a" || tree.Children[1].Model.Key != "b" {
			t.Fatalf("roots not ordered by -Name: %+v", tree.Children)
		}
		nodeA := tree.Children[0]
		if len(nodeA.Children) != 3 || nodeA.Children[0].Model.Key != "a1" {
			t.Fatalf("children of a not ordered by -Name: %+v", nodeA.Children)
		}
	})

	t.Run("subtree inclusive and exclusive descendants", func(t *testing.T) {
		incl, err := qs.DescendantOf(a2, true).Tree()
		if err != nil {
			t.Fatalf("DescendantOf(a2, true).Tree() error = %v", err)
		}
		if len(incl.Children) != 1 || incl.Children[0].Model.Key != "a2" || incl.Children[0].Parent != nil {
			t.Fatalf("unexpected inclusive subtree root: %+v", incl.Children)
		}
		if len(incl.Children[0].Children) != 2 ||
			incl.Children[0].Children[0].Model.Key != "a21" ||
			incl.Children[0].Children[1].Model.Key != "a22" ||
			incl.Children[0].Children[0].Parent != incl.Children[0] {
			t.Fatalf("unexpected inclusive subtree children: %+v", incl.Children[0].Children)
		}

		excl, err := qs.DescendantOf(rootA).Tree()
		if err != nil {
			t.Fatalf("DescendantOf(rootA).Tree() error = %v", err)
		}
		if len(excl.Children) != 3 ||
			excl.Children[0].Model.Key != "a1" ||
			excl.Children[1].Model.Key != "a2" ||
			excl.Children[2].Model.Key != "a3" {
			t.Fatalf("unexpected exclusive subtree roots: %+v", excl.Children)
		}
		if excl.Children[1].Parent != nil || len(excl.Children[1].Children) != 2 {
			t.Fatalf("unexpected exclusive subtree a2: %+v", excl.Children[1])
		}
	})

	t.Run("sparse filtered queryset links to nearest present ancestor without corrupting _parent", func(t *testing.T) {
		tree, err := qs.Filter("Key__in", []string{"a", "a21", "a22"}).Tree()
		if err != nil {
			t.Fatalf("filtered Tree() error = %v", err)
		}
		if len(tree.Children) != 1 || tree.Children[0].Model.Key != "a" {
			t.Fatalf("unexpected filtered root: %+v", tree.Children)
		}
		nodeA := tree.Children[0]
		if len(nodeA.Children) != 2 ||
			nodeA.Children[0].Model.Key != "a21" ||
			nodeA.Children[1].Model.Key != "a22" ||
			nodeA.Children[0].Parent != nodeA {
			t.Fatalf("expected grandchildren to attach to nearest ancestor a: %+v", nodeA.Children)
		}
		p, err := nodeA.Children[0].Model.Parent(ctx)
		if err != nil || p.Key != "a2" {
			t.Fatalf("Model.Parent(ctx) = %v, %v; want real DB parent a2", p, err)
		}
	})

	t.Run("invalid path returns error", func(t *testing.T) {
		var bad = &Category{Key: "bad", Name: "Bad"}
		bad.Path = "01"
		if _, err := qs.Base().ExplicitSave().Create(bad); err != nil {
			t.Fatal(err)
		}
		_, err := qs.Filter("Key", "bad").Tree()
		if !errors.Is(err, treenode.ErrInvalidPathLength) {
			t.Fatalf("Tree() on invalid path error = %v, want ErrInvalidPathLength", err)
		}
	})
}
