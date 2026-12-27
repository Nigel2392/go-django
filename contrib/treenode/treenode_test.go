//go:build test

package treenode_test

import (
	"context"
	"testing"

	"github.com/Nigel2392/go-django/contrib/treenode"
	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/queries/src/models"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

type Category struct {
	models.Model
	treenode.TreeNode[*Category]
	Key  string `attrs:"primary;max_length=255"`
	Name string `attrs:"blank"`
}

func (c *Category) FieldDefs(ctx context.Context) attrs.Definitions {
	return c.Model.Define(ctx, c,
		attrs.NewField(c, "Key"),
		attrs.NewField(c, "Name"),
		c.TreeNode.Fields,
	)
}

func (c *Category) SaveObject(ctx context.Context, cnf models.SaveConfig) error {
	return c.TreeNode.SaveObject(ctx, cnf)
}

func (c *Category) DeleteObject(ctx context.Context) error {
	return c.TreeNode.DeleteObject(ctx)
}

func setupTreeTest(t *testing.T, models ...attrs.Definer) {
	t.Helper()
	var _, db = testdb.Open()
	if django.Global == nil {
		_ = django.App(django.Configure(map[string]any{
			django.APPVAR_DATABASE: db,
		}))
	}

	var tables = quest.Table(t, models...)
	tables.Create()
	t.Cleanup(tables.Drop)

	var schema, err = migrator.GetSchemaEditor(db.Driver())
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range models {
		var table = migrator.NewModelTable(model)
		for _, index := range table.Indexes() {
			if err := schema.AddIndex(t.Context(), table, index, false); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestTreeNode(t *testing.T) {
	setupTreeTest(t, &Category{})

	var ctx = t.Context()
	var qs = treenode.NewTreeQuerySet(&Category{}).WithContext(ctx)
	var root = attrs.NewObject[*Category](ctx, &Category{})
	var other = &Category{Key: "other", Name: "Other"}
	root.Key = "root"
	root.Name = "Root"
	attrs.Define(ctx, root)
	if err := root.Save(ctx); err != nil {
		t.Fatal(err)
	}
	if err := qs.AddRoot(other); err != nil {
		t.Fatal(err)
	}
	if root.Embedder() != root || root.ID() != "root" || root.Path != "001" || !root.IsRoot() || other.Path != "002" {
		t.Fatalf("unexpected root nodes: %v, %v", root.Path, other.Path)
	}
	if count, err := root.Ancestors().Count(); err != nil || count != 0 {
		t.Fatalf("root ancestors = %d, %v", count, err)
	}

	var child = &Category{Key: "child", Name: "Child"}
	var sibling = &Category{Key: "sibling", Name: "Sibling"}
	if err := qs.AddChildren(root, child, sibling); err != nil {
		t.Fatal(err)
	}
	var grandchild = &Category{Key: "grandchild", Name: "Grandchild"}
	if err := child.AddChild(ctx, grandchild); err != nil {
		t.Fatal(err)
	}
	if parent, err := child.Parent(ctx); err != nil || parent != root {
		t.Fatalf("parent cache = %p, %v", parent, err)
	}
	if count, err := child.Siblings().Count(); err != nil || count != 1 {
		t.Fatalf("siblings = %d, %v", count, err)
	}
	if count, err := grandchild.Ancestors(true).Count(); err != nil || count != 3 {
		t.Fatalf("inclusive ancestors = %d, %v", count, err)
	}

	if err := qs.Filter("Key", child.Key).MoveNode(child, other); err != nil {
		t.Fatal(err)
	}
	var moved, err = qs.GetNodeByID(grandchild.Key)
	if err != nil {
		t.Fatal(err)
	}
	if moved.Embedder() != moved || moved.Path != "002001001" || moved.Depth != 2 || root.Numchild != 1 || other.Numchild != 1 {
		t.Fatalf("move produced path %q, depth %d and parent counts %d, %d", moved.Path, moved.Depth, root.Numchild, other.Numchild)
	}
	if parent, err := child.Parent(ctx, true); err != nil || parent.Key != other.Key {
		t.Fatalf("could not reload moved child's parent: %v, %v", parent, err)
	}
	moved.Name = "Updated"
	if err := moved.Save(ctx); err != nil {
		t.Fatal(err)
	}
	if reloaded, err := qs.GetNodeByID(moved.Key); err != nil || reloaded.Name != moved.Name {
		t.Fatalf("could not reload updated grandchild: %v, %v", reloaded, err)
	}

	var child2 = &Category{Key: "child2", Name: "New child"}
	if err := root.AddChild(ctx, child2); err != nil {
		t.Fatal(err)
	}
	if child2.Path != "001003" {
		t.Fatalf("new child reused a sibling path: %q", child2.Path)
	}
	if deleted, err := qs.Delete(sibling, child2); err != nil || deleted != 2 {
		t.Fatalf("deleted siblings = %d, %v", deleted, err)
	}
	root.Name = ""
	if err := root.Save(ctx); err != nil {
		t.Fatal(err)
	}
	if reloaded, err := qs.GetNodeByID(root.Key); err != nil || reloaded.Numchild != 0 || reloaded.Name != "" {
		t.Fatalf("could not reload emptied root: %v, %v", reloaded, err)
	}
	if err := other.Delete(ctx); err != nil {
		t.Fatal(err)
	}
	if count, err := qs.Count(); err != nil || count != 1 {
		t.Fatalf("remaining nodes = %d, %v", count, err)
	}

	var duplicate = &Category{Key: root.Key, Name: "Duplicate"}
	if err := qs.AddRoot(duplicate); err == nil || duplicate.Path != "" {
		t.Fatalf("failed create left path %q, error %v", duplicate.Path, err)
	}
	duplicate.Key = "retry"
	if err := qs.AddRoot(duplicate); err != nil {
		t.Fatal(err)
	}
	if count, err := queries.GetQuerySet(&Category{}).Count(); err != nil || count != 2 {
		t.Fatalf("nodes after retry = %d, %v", count, err)
	}
}
