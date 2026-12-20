//go:build test

package treenode_test

import (
	"fmt"
	"testing"

	"github.com/Nigel2392/go-django/contrib/treenode"
	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

// BenchmarkTreeNode measures TreeNode object lifecycle, SQLite queries, and Tree() assembly.
func BenchmarkTreeNode(b *testing.B) {
	_, db := testdb.Open()
	if django.Global == nil {
		_ = django.App(django.Configure(map[string]any{
			django.APPVAR_DATABASE: db,
		}))
	}

	tables := quest.Table(b, &Category{})
	tables.Create()
	b.Cleanup(tables.Drop)

	schema, err := migrator.GetSchemaEditor(db.Driver())
	if err != nil {
		b.Fatal(err)
	}
	table := migrator.NewModelTable(&Category{})
	for _, index := range table.Indexes() {
		if err := schema.AddIndex(b.Context(), table, index, false); err != nil {
			b.Fatal(err)
		}
	}

	ctx := drivers.SetLogSQLContext(b.Context(), false)
	qs := treenode.NewTreeQuerySet(&Category{}).WithContext(ctx)

	// Build a 3-level tree: 5 roots × 5 children × 4 grandchildren = 130 nodes.
	var roots []*Category
	for r := range 5 {
		root := &Category{Key: fmt.Sprintf("r%d", r), Name: fmt.Sprintf("Root %d", r)}
		if err := qs.AddRoot(root); err != nil {
			b.Fatal(err)
		}
		roots = append(roots, root)

		children := make([]*Category, 5)
		for c := range 5 {
			children[c] = &Category{Key: fmt.Sprintf("r%d_c%d", r, c), Name: fmt.Sprintf("Child %d.%d", r, c)}
		}
		if err := qs.AddChildren(root, children...); err != nil {
			b.Fatal(err)
		}
		for c, child := range children {
			gchildren := make([]*Category, 4)
			for g := range 4 {
				gchildren[g] = &Category{Key: fmt.Sprintf("r%d_c%d_g%d", r, c, g), Name: fmt.Sprintf("Grand %d.%d.%d", r, c, g)}
			}
			if err := qs.AddChildren(child, gchildren...); err != nil {
				b.Fatal(err)
			}
		}
	}

	b.Run("NewObject_Define", func(b *testing.B) {
		proto := &Category{}
		b.ReportAllocs()
		for b.Loop() {
			actx, _ := attrs.AttributeContext(ctx)
			obj := attrs.NewObject[*Category](actx, proto)
			if attrs.Define(actx, obj) == nil {
				b.Fatal("nil defs")
			}
		}
	})

	b.Run("All_130Nodes", func(b *testing.B) {
		allQS := treenode.NewTreeQuerySet(&Category{}).WithContext(ctx).Limit(500)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			rows, err := allQS.All()
			if err != nil {
				b.Fatal(err)
			}
			if len(rows) != 130 {
				b.Fatalf("got %d rows, want 130", len(rows))
			}
		}
	})

	b.Run("Descendants_25Nodes", func(b *testing.B) {
		descQS := roots[0].Descendants().WithContext(ctx).Limit(100)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			rows, err := descQS.All()
			if err != nil {
				b.Fatal(err)
			}
			if len(rows) != 25 {
				b.Fatalf("got %d rows, want 25", len(rows))
			}
		}
	})

	b.Run("Tree_Build_130Nodes", func(b *testing.B) {
		treeQS := treenode.NewTreeQuerySet(&Category{}).WithContext(ctx).Limit(500)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			tree, err := treeQS.Tree()
			if err != nil {
				b.Fatal(err)
			}
			if len(tree.Children) != 5 {
				b.Fatalf("got %d roots, want 5", len(tree.Children))
			}
		}
	})
}
