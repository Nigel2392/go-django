//go:build test

package treenode_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/Nigel2392/go-django/contrib/treenode"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/embedder"
)

var (
	_ treenode.Model = (*TreeShelf)(nil)
	_ treenode.Model = (*TreeArchive)(nil)
	_ treenode.Model = (*TreeLabel)(nil)
)

type TreeShelf struct {
	treenode.TreeNode[*TreeShelf]
	Number int64 `attrs:"primary"`
	Label  string
}

func (s *TreeShelf) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*TreeShelf, any](ctx, s,
		attrs.NewField(s, "Number"),
		attrs.NewField(s, "Label"),
		s.TreeNode.Fields,
	)
}

type TreeArchive struct {
	Node *treenode.TreeNode[*TreeArchive]
	Key  drivers.ULID `attrs:"primary"`
	Name string
}

func (a *TreeArchive) TreeNodeObject() *treenode.TreeNode[treenode.Model] {
	return a.Node.TreeNodeObject()
}

func (a *TreeArchive) DatabaseIndexes(obj attrs.Definer) []migrator.Index {
	return a.Node.DatabaseIndexes(obj)
}

func (a *TreeArchive) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*TreeArchive, any](ctx, a,
		attrs.NewField(a, "Key"),
		attrs.NewField(a, "Name"),
		a.Node.Fields,
	)
}

type TreeLabel struct {
	treenode.TreeNode[treenode.Model]
	Code string `attrs:"primary;max_length=255"`
}

func (l *TreeLabel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*TreeLabel, any](ctx, l,
		attrs.NewField(l, "Code"),
		l.TreeNode.Fields,
	)
}

func TestTreeNodeValueEmbedder(t *testing.T) {
	setupTreeTest(t, &TreeShelf{})

	var ctx = t.Context()
	var qs = treenode.NewTreeQuerySet(&TreeShelf{}).WithContext(ctx)
	var root = &TreeShelf{Label: "Fiction"}
	var other = &TreeShelf{Label: "History"}
	if err := qs.AddRoots(root, other); err != nil {
		t.Fatal(err)
	}
	if root.Number == 0 || other.Number == 0 || root.Number == other.Number {
		t.Fatalf("root primary keys = %d, %d", root.Number, other.Number)
	}
	if root.Embedder() != root || root.ID() != uint64(root.Number) {
		t.Fatalf("root binding = %p, primary key = %v", root.Embedder(), root.ID())
	}
	if parent, err := root.Parent(ctx); err != nil || parent != nil {
		t.Fatalf("root parent = %v, %v", parent, err)
	}

	var child = &TreeShelf{Label: "Novels"}
	if err := root.AddChild(nil, child); err != nil {
		t.Fatal(err)
	}
	if child.Number == 0 || child.Embedder() != child || child.Depth != 1 || root.Numchild != 1 {
		t.Fatalf("child primary key = %d, depth = %d, root child count = %d", child.Number, child.Depth, root.Numchild)
	}
	if parent, err := child.Parent(ctx); err != nil || parent != root {
		t.Fatalf("cached parent = %p, %v", parent, err)
	}

	var copied = *child
	if err := embedder.Init.Bind(ctx, &copied); err != nil {
		t.Fatal(err)
	}
	if copied.Embedder() != &copied || child.Embedder() != child {
		t.Fatal("rebinding the copied node changed the wrong embedder")
	}
	if parent, err := copied.Parent(ctx); err != nil || parent == nil || parent == root || parent.Number != root.Number {
		t.Fatalf("reloaded parent after rebinding = %p, %v", parent, err)
	}
	if err := root.TreeNode.SetupEmbedded(ctx, child); err == nil || root.Embedder() != root {
		t.Fatalf("bound a node to an object owning another node: %v", err)
	}

	var loaded, err = qs.GetNodesByIDs([]int64{root.Number, child.Number})
	if err != nil || len(loaded) != 2 {
		t.Fatalf("rows by primary key = %d, %v", len(loaded), err)
	}
	for _, row := range loaded {
		if row.Embedder() != row {
			t.Fatalf("row %d bound to %p, want %p", row.Number, row.Embedder(), row)
		}
	}
}

func TestTreeNodeNamedPointerEmbedder(t *testing.T) {
	setupTreeTest(t, &TreeArchive{})

	var indexes = migrator.NewModelTable(&TreeArchive{}).Indexes()
	if len(indexes) != 1 || !indexes[0].Unique || len(indexes[0].Fields) != 1 || indexes[0].Fields[0] != "Path" {
		t.Fatalf("fresh archive model indexes = %v", indexes)
	}

	var ctx = t.Context()
	var qs = treenode.NewTreeQuerySet(&TreeArchive{}).WithContext(ctx)
	var root = &TreeArchive{Key: drivers.NewULID(), Name: "Main archive"}
	if err := qs.AddRoot(root); err != nil {
		t.Fatal(err)
	}
	if root.Node == nil || root.Node.Embedder() != root || root.Node.ID() != root.Key.String() {
		t.Fatalf("pointer binding or ULID primary key failed for %s", root.Key)
	}
	var child = &TreeArchive{Key: drivers.NewULID(), Name: "Letters"}
	if err := root.Node.AddChild(ctx, child); err != nil {
		t.Fatal(err)
	}
	var loaded, err = qs.GetNodeByID(child.Key)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Node == nil || loaded.Node == child.Node || loaded.Node.Embedder() != loaded || loaded.Key != child.Key {
		t.Fatal("loading a node must allocate and bind its pointer field to its own row")
	}
	if parent, err := loaded.Node.Parent(ctx); err != nil || parent == nil || parent.Key != root.Key {
		t.Fatalf("parent of named pointer node = %v, %v", parent, err)
	}

	var defs = attrs.Define(ctx, loaded)
	for name, column := range map[string]string{"Path": "path", "Depth": "depth", "Numchild": "numchild"} {
		var field, ok = defs.Field(name)
		if !ok || field.ColumnName() != column || !field.AllowBlank() || field.Instance() != loaded {
			t.Errorf("field %q is missing or is bound to the wrong column or model", name)
			continue
		}
		var sf = field.(interface{ StructField() *reflect.StructField }).StructField()
		if sf == nil || len(sf.Index) != 2 {
			t.Errorf("field %q did not retain its nested struct index: %v", name, sf)
		}
	}
	for _, name := range []string{"SpecificID", "SpecificContentType"} {
		if _, ok := defs.Field(name); ok {
			t.Errorf("tree field definitions include %q", name)
		}
	}
	if err := defs.Set("Numchild", int64(7)); err != nil || loaded.Node.Numchild != 7 || child.Node.Numchild != 0 {
		t.Fatalf("field setter affected the wrong node: %v", err)
	}
	loaded.Name = "Archived letters"
	if err := qs.UpdateNode(loaded); err != nil {
		t.Fatal(err)
	}
	if reloaded, err := qs.GetNodeByID(child.Key); err != nil || reloaded.Name != loaded.Name || reloaded.Node.Numchild != 0 {
		t.Fatalf("updated archive = %v, %v", reloaded, err)
	}

	var duplicate = &TreeArchive{
		Key:  drivers.NewULID(),
		Name: "Duplicate path",
		Node: &treenode.TreeNode[*TreeArchive]{Path: root.Node.Path},
	}
	if _, err := qs.Base().ExplicitSave().Create(duplicate); err == nil {
		t.Fatal("there is no unique path index for the named pointer embedder")
	}
	if err := loaded.Node.DeleteObject(ctx); err != nil {
		t.Fatal(err)
	}
	if reloaded, err := qs.GetNodeByID(root.Key); err != nil || reloaded.Node.Numchild != 0 {
		t.Fatalf("archive parent after deleting its child = %v, %v", reloaded, err)
	}
}

func TestTreeNodeInterfaceEmbedder(t *testing.T) {
	setupTreeTest(t, &TreeLabel{}, &TreeShelf{})

	var ctx = t.Context()
	var labels = treenode.NewTreeQuerySet[treenode.Model](&TreeLabel{}).WithContext(ctx)
	var shelves = treenode.NewTreeQuerySet(&TreeShelf{}).WithContext(ctx)
	var label = &TreeLabel{Code: "science"}
	var shelf = &TreeShelf{Label: "Science"}
	if err := labels.AddRoot(label); err != nil {
		t.Fatal(err)
	}
	if err := shelves.AddRoot(shelf); err != nil {
		t.Fatal(err)
	}
	if label.Path != shelf.Path {
		t.Fatalf("separate tree tables assigned unrelated root paths: %q and %q", label.Path, shelf.Path)
	}
	var wrongTable = &TreeShelf{Label: "Misfiled"}
	if err := labels.AddRoot(wrongTable); err == nil || wrongTable.Path != "" {
		t.Fatalf("adding a root from another model assigned path %q, error = %v", wrongTable.Path, err)
	}
	if count, err := labels.Count(); err != nil || count != 1 {
		t.Fatalf("label rows after adding a foreign root = %d, %v", count, err)
	}
	if count, err := shelves.Count(); err != nil || count != 1 {
		t.Fatalf("shelf rows after adding a foreign root = %d, %v", count, err)
	}

	var child = &TreeLabel{Code: "biology"}
	if err := label.AddChild(ctx, child); err != nil {
		t.Fatal(err)
	}
	if label.Embedder() != label || child.Embedder() != child {
		t.Fatal("interface embedder lost its concrete model")
	}
	var page, err = label.Children().WithContext(ctx).Get()
	if err != nil {
		t.Fatal(err)
	}
	var row, ok = page.Object.(*TreeLabel)
	if !ok || row.Code != child.Code || row.Embedder() != row {
		t.Fatalf("interface queryset returned an incorrectly bound row: %T", page.Object)
	}
	if count, err := shelf.Children().WithContext(ctx).Count(); err != nil || count != 0 {
		t.Fatalf("children leaked across embedder tables: count = %d, error = %v", count, err)
	}
	if deleted, err := labels.Delete(label); err != nil || deleted != 2 {
		t.Fatalf("deleted interface-bound rows = %d, %v", deleted, err)
	}
	if count, err := shelves.RootNodes().Count(); err != nil || count != 1 {
		t.Fatalf("shelf roots after deleting from a separate tree = %d, %v", count, err)
	}
}
