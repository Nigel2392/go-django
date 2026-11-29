//go:build test

package treenode_test

import (
	"context"
	"slices"
	"testing"

	"github.com/Nigel2392/go-django/contrib/treenode"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
)

type ArchiveCurator struct {
	ID   int64 `attrs:"primary"`
	Name string
}

func (c *ArchiveCurator) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, c,
		attrs.NewField(c, "ID"),
		attrs.NewField(c, "Name"),
	)
}

type ArchiveProfile struct {
	ID     int64 `attrs:"primary"`
	Medium string
}

func (p *ArchiveProfile) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, p,
		attrs.NewField(p, "ID"),
		attrs.NewField(p, "Medium"),
	)
}

type ArchiveTag struct {
	ID    int64 `attrs:"primary"`
	Label string
}

func (g *ArchiveTag) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, g,
		attrs.NewField(g, "ID"),
		attrs.NewField(g, "Label"),
	)
}

type ArchiveFolder struct {
	models.Model
	treenode.TreeNode[*ArchiveFolder]
	ID      int64 `attrs:"primary"`
	Title   string
	Curator *ArchiveCurator
	Profile *ArchiveProfile
	Tags    *queries.RelM2M[*ArchiveTag, *ArchiveFolderTag]
}

func (f *ArchiveFolder) FieldDefs(ctx context.Context) attrs.Definitions {
	return f.Model.Define(ctx, f,
		attrs.NewField(f, "ID"),
		attrs.NewField(f, "Title"),
		attrs.NewField(f, "Curator", &attrs.Config{
			Column:        "curator_id",
			RelForeignKey: attrs.Relate(&ArchiveCurator{}, "", nil),
		}),
		attrs.NewField(f, "Profile", &attrs.Config{
			Column:      "profile_id",
			Null:        true,
			Blank:       true,
			RelOneToOne: attrs.Relate(&ArchiveProfile{}, "", nil),
		}),
		fattrs.Field(f, "Tags", &f.Tags, func() fattrs.PtrFieldConfig[*ArchiveFolder, *queries.RelM2M[*ArchiveTag, *ArchiveFolderTag]] {
			return fattrs.PtrFieldConfig[*ArchiveFolder, *queries.RelM2M[*ArchiveTag, *ArchiveFolderTag]]{
				Config: attrs.Config{
					Blank: true,
					RelManyToMany: attrs.Relate(&ArchiveTag{}, "", &attrs.ThroughModel{
						This:   &ArchiveFolderTag{},
						Source: "Folder",
						Target: "Tag",
					}),
				},
			}
		}),
		f.TreeNode.Fields,
	)
}

type ArchiveFolderTag struct {
	ID     int64 `attrs:"primary"`
	Folder *ArchiveFolder
	Tag    *ArchiveTag
}

func (ft *ArchiveFolderTag) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, ft,
		attrs.NewField(ft, "ID"),
		attrs.NewField(ft, "Folder", &attrs.Config{
			Column:        "folder_id",
			RelForeignKey: attrs.Relate(&ArchiveFolder{}, "", nil),
		}),
		attrs.NewField(ft, "Tag", &attrs.Config{
			Column:        "tag_id",
			RelForeignKey: attrs.Relate(&ArchiveTag{}, "", nil),
		}),
	)
}

type archiveTree struct {
	qs                         *treenode.TreeQuerySet[*ArchiveFolder]
	main, annex, letters, leaf *ArchiveFolder
	maps, annexReference       *ArchiveFolder
	alex, bea                  *ArchiveCurator
	paper, digital             *ArchiveProfile
	rare, cataloged            *ArchiveTag
}

func setupArchiveTree(t *testing.T) archiveTree {
	t.Helper()
	setupTreeTest(t, &ArchiveCurator{}, &ArchiveProfile{}, &ArchiveTag{}, &ArchiveFolder{}, &ArchiveFolderTag{})

	var ctx = t.Context()
	var tree = archiveTree{
		qs:        treenode.NewTreeQuerySet(&ArchiveFolder{}).WithContext(ctx),
		alex:      &ArchiveCurator{Name: "Alex"},
		bea:       &ArchiveCurator{Name: "Bea"},
		paper:     &ArchiveProfile{Medium: "Paper"},
		digital:   &ArchiveProfile{Medium: "Digital"},
		rare:      &ArchiveTag{Label: "Rare"},
		cataloged: &ArchiveTag{Label: "Cataloged"},
	}
	if _, err := queries.GetQuerySetWithContext(ctx, &ArchiveCurator{}).BulkCreate([]*ArchiveCurator{tree.alex, tree.bea}); err != nil {
		t.Fatal(err)
	}
	if _, err := queries.GetQuerySetWithContext(ctx, &ArchiveProfile{}).BulkCreate([]*ArchiveProfile{tree.paper, tree.digital}); err != nil {
		t.Fatal(err)
	}
	if _, err := queries.GetQuerySetWithContext(ctx, &ArchiveTag{}).BulkCreate([]*ArchiveTag{tree.rare, tree.cataloged}); err != nil {
		t.Fatal(err)
	}

	tree.main = &ArchiveFolder{Title: "Main", Curator: tree.alex}
	tree.annex = &ArchiveFolder{Title: "Annex", Curator: tree.bea}
	tree.letters = &ArchiveFolder{Title: "Letters", Curator: tree.bea, Profile: tree.paper}
	tree.maps = &ArchiveFolder{Title: "Maps", Curator: tree.alex, Profile: tree.digital}
	tree.leaf = &ArchiveFolder{Title: "Correspondence", Curator: tree.alex}
	tree.annexReference = &ArchiveFolder{Title: "Reference", Curator: tree.bea}
	if err := tree.qs.AddRoots(tree.main, tree.annex); err != nil {
		t.Fatal(err)
	}
	if err := tree.main.AddChild(ctx, tree.letters); err != nil {
		t.Fatal(err)
	}
	if err := tree.qs.AddChildren(tree.main, tree.maps); err != nil {
		t.Fatal(err)
	}
	if err := tree.letters.AddChild(ctx, tree.leaf); err != nil {
		t.Fatal(err)
	}
	if err := tree.annex.AddChild(ctx, tree.annexReference); err != nil {
		t.Fatal(err)
	}

	if _, err := queries.GetQuerySetWithContext(ctx, &ArchiveFolderTag{}).BulkCreate([]*ArchiveFolderTag{
		{Folder: tree.letters, Tag: tree.rare},
		{Folder: tree.letters, Tag: tree.cataloged},
		{Folder: tree.maps, Tag: tree.cataloged},
		{Folder: tree.leaf, Tag: tree.rare},
		{Folder: tree.annexReference, Tag: tree.rare},
	}); err != nil {
		t.Fatal(err)
	}
	return tree
}

func archiveTagLabels(folder *ArchiveFolder) []string {
	var labels = make([]string, 0, folder.Tags.Len())
	for _, relation := range folder.Tags.AsList() {
		labels = append(labels, relation.Object.Label)
	}
	slices.Sort(labels)
	return labels
}

func TestTreeNodeRelatedLookups(t *testing.T) {
	var tree = setupArchiveTree(t)

	t.Run("ForeignKeyAndOneToOne", func(t *testing.T) {
		var rows, err = tree.main.Children().
			WithContext(t.Context()).
			SelectRelated("Curator", "Profile").
			Filter("Curator.Name", "Bea").
			AllNodes()
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].ID != tree.letters.ID {
			t.Fatalf("got %d matching children, want Letters only", len(rows))
		}
		var folder = rows[0]
		if folder.Curator == nil || folder.Curator.Name != "Bea" || folder.Profile == nil || folder.Profile.Medium != "Paper" {
			t.Fatalf("child curator is %v and profile is %v", folder.Curator, folder.Profile)
		}
		if folder.Embedder() != folder {
			t.Fatal("related selection lost the tree node's embedder")
		}
	})

	t.Run("AncestorsWithNullableRelation", func(t *testing.T) {
		var rows, err = tree.qs.AncestorOf(tree.leaf, true).
			SelectRelated("Curator", "Profile").
			OrderBy("Path").
			AllNodes()
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 3 || rows[0].ID != tree.main.ID || rows[1].ID != tree.letters.ID || rows[2].ID != tree.leaf.ID {
			t.Fatalf("got %d ancestors, want Main, Letters, Correspondence", len(rows))
		}
		if rows[0].Curator == nil || rows[0].Curator.Name != "Alex" || rows[0].Profile != nil || rows[2].Profile != nil {
			t.Fatal("ancestor lookup did not preserve nullable profile and required curator")
		}
	})

	t.Run("ManyToManyPreload", func(t *testing.T) {
		var rows, err = tree.qs.DescendantOf(tree.main).
			Preload("Tags").
			OrderBy("Path").
			AllNodes()
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 3 {
			t.Fatalf("descendant count = %d, want 3", len(rows))
		}
		var expected = [][]string{{"Cataloged", "Rare"}, {"Rare"}, {"Cataloged"}}
		for i, folder := range rows {
			if labels := archiveTagLabels(folder); !slices.Equal(labels, expected[i]) {
				t.Errorf("%s tags = %v, want %v", folder.Title, labels, expected[i])
			}
		}
	})

	t.Run("FilterThroughManyToMany", func(t *testing.T) {
		var count, err = tree.qs.DescendantOf(tree.main).Filter("Tags.Label", "Rare").Count()
		if err != nil || count != 2 {
			t.Fatalf("rare descendants = %d, error %v, want 2", count, err)
		}
	})

	t.Run("IncomingForeignKey", func(t *testing.T) {
		var row, err = queries.GetQuerySetWithContext(t.Context(), &ArchiveFolderTag{}).
			Filter("Folder", tree.leaf.ID).
			Get()
		if err != nil {
			t.Fatal(err)
		}
		var folder = row.Object.Folder
		if folder == nil || folder.ID != tree.leaf.ID || folder.Embedder() != folder {
			t.Fatalf("link did not bind its folder to the scanned tree node: %v", folder)
		}
	})
}

func TestTreeNodeRelatedMutations(t *testing.T) {
	var tree = setupArchiveTree(t)
	var ctx = t.Context()
	if err := tree.letters.Move(ctx, tree.annex); err != nil {
		t.Fatal(err)
	}
	var rows, err = tree.qs.ChildrenOf(tree.annex).
		SelectRelated("Curator", "Profile").
		Preload("Tags").
		OrderBy("Path").
		AllNodes()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != tree.annexReference.ID || rows[1].ID != tree.letters.ID {
		t.Fatalf("got %d children under Annex, want Reference and Letters", len(rows))
	}
	var moved = rows[1]
	if moved.Path != tree.letters.Path || moved.Curator == nil || moved.Curator.ID != tree.bea.ID || moved.Profile == nil || moved.Profile.ID != tree.paper.ID {
		t.Fatalf("reloaded folder has path %s, curator %v and profile %v after move", moved.Path, moved.Curator, moved.Profile)
	}
	if labels := archiveTagLabels(moved); !slices.Equal(labels, []string{"Cataloged", "Rare"}) {
		t.Fatalf("moved folder tags = %v, want Cataloged and Rare", labels)
	}
	if count, err := moved.Descendants().WithContext(ctx).Filter("Tags.Label", "Rare").Count(); err != nil || count != 1 {
		t.Fatalf("moved rare descendants = %d, error %v, want 1", count, err)
	}

	moved.Curator = tree.alex
	moved.Profile = nil
	if err := tree.qs.UpdateNode(moved); err != nil {
		t.Fatal(err)
	}
	var changed, loadErr = tree.qs.SelectRelated("Curator", "Profile").Preload("Tags").GetNodeByID(moved.ID)
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if changed.Curator == nil || changed.Curator.Name != "Alex" || changed.Profile != nil || changed.Path != moved.Path {
		t.Fatalf("updated folder = path %s, curator %v and profile %v", changed.Path, changed.Curator, changed.Profile)
	}
	if labels := archiveTagLabels(changed); !slices.Equal(labels, []string{"Cataloged", "Rare"}) {
		t.Fatalf("updated folder tags = %v, want Cataloged and Rare", labels)
	}

	if _, err := queries.GetQuerySetWithContext(ctx, &ArchiveFolderTag{}).
		Filter("Folder__in", []int64{moved.ID, tree.leaf.ID}).
		Delete(); err != nil {
		t.Fatal(err)
	}
	if deleted, err := tree.qs.ChildrenOf(tree.annex).Filter("Curator.Name", "Alex").Delete(); err != nil || deleted != 2 {
		t.Fatalf("deleted moved subtree = %d, error %v, want 2", deleted, err)
	}
	if remaining, err := tree.qs.ChildrenOf(tree.annex).Filter("Tags.Label", "Rare").Count(); err != nil || remaining != 1 {
		t.Fatalf("rare children remaining in Annex = %d, error %v, want 1", remaining, err)
	}
	if count, err := queries.GetQuerySetWithContext(ctx, &ArchiveTag{}).Count(); err != nil || count != 2 {
		t.Fatalf("tags remaining = %d, error %v, want 2", count, err)
	}
}
