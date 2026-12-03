//go:build test
// +build test

package treenode_test

import (
	stderrors "errors"
	"slices"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/treenode"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/migrator"
)

func seedPagesParityTree(t *testing.T) (
	qs *treenode.TreeQuerySet[*AdminTreeSection],
	nodes map[string]*AdminTreeSection,
) {
	t.Helper()
	setupTreeTest(t, &AdminTreeSection{})
	ctx := t.Context()
	qs = treenode.NewTreeQuerySet(&AdminTreeSection{}).WithContext(ctx)
	nodes = make(map[string]*AdminTreeSection)

	addRoot := func(title string) *AdminTreeSection {
		n := &AdminTreeSection{Title: title}
		if err := qs.AddRoot(n); err != nil {
			t.Fatalf("AddRoot(%q): %v", title, err)
		}
		nodes[title] = n
		return n
	}
	addChildren := func(parent *AdminTreeSection, titles ...string) []*AdminTreeSection {
		out := make([]*AdminTreeSection, len(titles))
		for i, title := range titles {
			out[i] = &AdminTreeSection{Title: title}
			nodes[title] = out[i]
		}
		if err := qs.AddChildren(parent, out...); err != nil {
			t.Fatalf("AddChildren(%q): %v", parent.Title, err)
		}
		return out
	}

	home := addRoot("Home")
	_ = addRoot("Landing")
	homeKids := addChildren(home, "About", "Contact", "Services", "Team")
	about, contact, services, team := homeKids[0], homeKids[1], homeKids[2], homeKids[3]

	aboutKids := addChildren(about, "History", "Vision", "Mission")
	addChildren(contact, "Contact Us")
	addChildren(services, "Services Offered")
	addChildren(team, "Our Team")
	addChildren(aboutKids[0], "Our History")
	addChildren(aboutKids[1], "Our Vision")
	addChildren(aboutKids[2], "Our Mission")

	return qs, nodes
}

func titlesOf(nodes []*AdminTreeSection) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.Title
	}
	return out
}

func TestPagesParityQuerySetLookups(t *testing.T) {
	qs, n := seedPagesParityTree(t)
	ctx := t.Context()

	// RootNodes
	roots, err := qs.RootNodes().OrderBy("Path").AllNodes()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(titlesOf(roots), []string{"Home", "Landing"}) {
		t.Fatalf("RootNodes = %v", titlesOf(roots))
	}

	// Ancestors & AncestorOf (exclusive vs inclusive)
	ancExcl, err := qs.AncestorOf(n["Our History"], false).OrderBy("Path").AllNodes()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(titlesOf(ancExcl), []string{"Home", "About", "History"}) {
		t.Fatalf("AncestorOf(excl) = %v", titlesOf(ancExcl))
	}
	ancIncl, err := qs.Ancestors(n["Our History"].Path, n["Our History"].Depth, true).OrderBy("Path").AllNodes()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(titlesOf(ancIncl), []string{"Home", "About", "History", "Our History"}) {
		t.Fatalf("Ancestors(incl) = %v", titlesOf(ancIncl))
	}
	if rootAnc, err := n["Home"].Ancestors().WithContext(ctx).AllNodes(); err != nil || len(rootAnc) != 0 {
		t.Fatalf("root ancestors = %v, %v", titlesOf(rootAnc), err)
	}

	// Descendants & DescendantOf (exclusive vs inclusive)
	descExcl, err := qs.DescendantOf(n["About"], false).OrderBy("Path").AllNodes()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(titlesOf(descExcl), []string{"History", "Our History", "Vision", "Our Vision", "Mission", "Our Mission"}) {
		t.Fatalf("DescendantOf(excl) = %v", titlesOf(descExcl))
	}
	descIncl, err := qs.Descendants(n["About"].Path, n["About"].Depth, true).OrderBy("Path").AllNodes()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(titlesOf(descIncl), []string{"About", "History", "Our History", "Vision", "Our Vision", "Mission", "Our Mission"}) {
		t.Fatalf("Descendants(incl) = %v", titlesOf(descIncl))
	}

	// Children, ChildrenOf & GetChildNodes (offset/limit/order)
	kids, err := qs.ChildrenOf(n["About"]).OrderBy("Path").AllNodes()
	if err != nil || !slices.Equal(titlesOf(kids), []string{"History", "Vision", "Mission"}) {
		t.Fatalf("ChildrenOf = %v, %v", titlesOf(kids), err)
	}
	pagedKids, err := qs.GetChildNodes(n["About"], 1, 2)
	if err != nil || !slices.Equal(titlesOf(pagedKids), []string{"Vision", "Mission"}) {
		t.Fatalf("GetChildNodes(1,2) = %v, %v", titlesOf(pagedKids), err)
	}

	// GetDescendants (offset/limit/order) & GetAncestors
	pagedDesc, err := qs.GetDescendants(n["About"].Path, n["About"].Depth, 2, 2)
	if err != nil || !slices.Equal(titlesOf(pagedDesc), []string{"Vision", "Our Vision"}) {
		t.Fatalf("GetDescendants(2,2) = %v, %v", titlesOf(pagedDesc), err)
	}
	gotAnc, err := qs.GetAncestors(n["Vision"].Path, n["Vision"].Depth)
	if err != nil || !slices.Equal(titlesOf(gotAnc), []string{"Home", "About"}) {
		t.Fatalf("GetAncestors = %v, %v", titlesOf(gotAnc), err)
	}

	// Siblings & SiblingsOf (exclusive vs inclusive)
	sibExcl, err := qs.SiblingsOf(n["About"]).OrderBy("Path").AllNodes()
	if err != nil || !slices.Equal(titlesOf(sibExcl), []string{"Contact", "Services", "Team"}) {
		t.Fatalf("SiblingsOf(excl) = %v, %v", titlesOf(sibExcl), err)
	}
	sibIncl, err := qs.Siblings(n["About"].Path, n["About"].Depth, true).OrderBy("Path").AllNodes()
	if err != nil || !slices.Equal(titlesOf(sibIncl), []string{"About", "Contact", "Services", "Team"}) {
		t.Fatalf("Siblings(incl) = %v, %v", titlesOf(sibIncl), err)
	}

	// GetNodesByDepth (offset/limit/order)
	depth1, err := qs.GetNodesByDepth(1, 1, 2)
	if err != nil || !slices.Equal(titlesOf(depth1), []string{"Contact", "Services"}) {
		t.Fatalf("GetNodesByDepth(1,1,2) = %v, %v", titlesOf(depth1), err)
	}

	// GetNodesByIDs, GetNodeByID, GetNodeByPath, ParentNode
	byIDs, err := qs.GetNodesByIDs([]int64{n["Home"].ID, n["Team"].ID})
	if err != nil || len(byIDs) != 2 {
		t.Fatalf("GetNodesByIDs = %d, %v", len(byIDs), err)
	}
	if byID, err := qs.GetNodeByID(n["Mission"].ID); err != nil || byID.Path != n["Mission"].Path {
		t.Fatalf("GetNodeByID = %v, %v", byID, err)
	}
	if byPath, err := qs.GetNodeByPath(n["History"].Path); err != nil || byPath.ID != n["History"].ID {
		t.Fatalf("GetNodeByPath = %v, %v", byPath, err)
	}
	if parent, err := qs.ParentNode(n["Our History"].Path, int(n["Our History"].Depth)); err != nil || parent.ID != n["History"].ID {
		t.Fatalf("ParentNode = %v, %v", parent, err)
	}
	if _, err := qs.ParentNode(n["Home"].Path, 0); !stderrors.Is(err, treenode.ErrNodeIsRoot) {
		t.Fatalf("ParentNode(root) = %v, want ErrNodeIsRoot", err)
	}
}

func TestPagesParityMutationsAndErrors(t *testing.T) {
	qs, n := seedPagesParityTree(t)

	// AddRoots & AddChildren validation errors matching pages
	if err := qs.AddRoots(); err == nil {
		t.Fatal("expected AddRoots() error on empty slice")
	}
	if err := qs.AddRoot(&AdminTreeSection{Title: "Bad", TreeNode: treenode.TreeNode[*AdminTreeSection]{Path: "999"}}); err == nil {
		t.Fatal("expected AddRoot error when Path non-empty")
	}
	if err := qs.AddChildren(n["Home"]); err == nil {
		t.Fatal("expected AddChildren error on empty slice")
	}
	if err := qs.AddChildren(&AdminTreeSection{Title: "NoPath"}, &AdminTreeSection{Title: "Child"}); err == nil {
		t.Fatal("expected AddChildren error on empty parent path")
	}
	dup := &AdminTreeSection{Title: "Dup"}
	if err := qs.AddChildren(n["Home"], dup, dup); err == nil || !strings.Contains(err.Error(), "more than once") {
		t.Fatalf("expected duplicate node error, got %v", err)
	}

	// UpdateNode validation and field preservation
	if err := qs.UpdateNode(&AdminTreeSection{ID: n["About"].ID}); err == nil {
		t.Fatal("expected UpdateNode error when Path is empty")
	}
	if err := qs.UpdateNode(&AdminTreeSection{TreeNode: treenode.TreeNode[*AdminTreeSection]{Path: "001"}}); err == nil {
		t.Fatal("expected UpdateNode error when PK is zero")
	}
	n["About"].Title = "About Renamed"
	origPath := n["About"].Path
	n["About"].Path = "009" // mutated in memory before UpdateNode; UpdateNode must NOT overwrite Path/Depth/Numchild
	// Restore lookup match? UpdateNode selects all non-tree fields filtering by PK, using node.Path only for empty check
	if err := qs.UpdateNode(n["About"]); err != nil {
		t.Fatalf("UpdateNode failed: %v", err)
	}
	reloadedAbout, err := qs.GetNodeByID(n["About"].ID)
	if err != nil || reloadedAbout.Title != "About Renamed" || reloadedAbout.Path != origPath {
		t.Fatalf("UpdateNode corrupted node: %+v (err=%v)", reloadedAbout, err)
	}
	n["About"].Path = origPath

	// MoveNode validation errors
	if err := qs.MoveNode(n["Home"], n["Landing"]); !stderrors.Is(err, treenode.ErrNodeIsRoot) {
		t.Fatalf("MoveNode(root) = %v, want ErrNodeIsRoot", err)
	}
	if err := qs.MoveNode(n["About"], n["About"]); err == nil {
		t.Fatal("expected MoveNode(self) error")
	}
	if err := qs.MoveNode(n["About"], n["Our History"]); err == nil || !strings.Contains(err.Error(), "descendant") {
		t.Fatalf("expected MoveNode into descendant error, got %v", err)
	}
	if err := qs.MoveNode(&AdminTreeSection{}, n["Landing"]); err == nil {
		t.Fatal("expected MoveNode error on empty node path")
	}

	// MoveNode no-op to current parent succeeds silently
	if err := qs.MoveNode(n["About"], n["Home"]); err != nil {
		t.Fatalf("no-op MoveNode failed: %v", err)
	}

	// Valid MoveNode: move About subtree under Landing
	if err := qs.MoveNode(n["About"], n["Landing"]); err != nil {
		t.Fatalf("MoveNode(About -> Landing) failed: %v", err)
	}
	if n["About"].Path != "002001" || n["About"].Depth != 1 || n["Landing"].Numchild != 1 {
		t.Fatalf("moved About = {path=%q depth=%d}, Landing.Numchild=%d", n["About"].Path, n["About"].Depth, n["Landing"].Numchild)
	}
	movedLeaf, err := qs.GetNodeByID(n["Our History"].ID)
	if err != nil || movedLeaf.Path != "002001001001" || movedLeaf.Depth != 3 {
		t.Fatalf("moved descendant leaf = {path=%q depth=%d}, err=%v", movedLeaf.Path, movedLeaf.Depth, err)
	}

	// Delete error on WHERE clause + explicit nodes, then subtree delete decrements parent Numchild
	if _, err := qs.Filter("Title", "Home").Delete(n["Home"]); !stderrors.Is(err, errors.ValueError) {
		t.Fatalf("expected ValueError when Delete(node) has WHERE clause, got %v", err)
	}
	deleted, err := qs.Delete(n["About"])
	if err != nil || deleted != 7 {
		t.Fatalf("subtree delete count = %d, err=%v, want 7", deleted, err)
	}
	reloadedLanding, err := qs.GetNodeByID(n["Landing"].ID)
	if err != nil || reloadedLanding.Numchild != 0 {
		t.Fatalf("Landing.Numchild after subtree delete = %d, err=%v", reloadedLanding.Numchild, err)
	}

	// Verify unique path index is still intact
	if len(migrator.NewModelTable(&AdminTreeSection{}).Indexes()) != 1 {
		t.Fatalf("expected 1 unique Path index on AdminTreeSection")
	}

	// Disallowed direct mutation methods panic cleanly (parity with PageQuerySet)
	panicChecks := []struct {
		name string
		fn   func()
	}{
		{"Create", func() { _, _ = qs.Create(&AdminTreeSection{}) }},
		{"Update", func() { _, _ = qs.Update(&AdminTreeSection{}) }},
		{"BulkCreate", func() { _, _ = qs.BulkCreate(nil) }},
		{"BatchCreate", func() { _, _ = qs.BatchCreate(nil) }},
		{"BulkUpdate", func() { _, _ = qs.BulkUpdate() }},
		{"BatchUpdate", func() { _, _ = qs.BatchUpdate() }},
	}
	for _, tc := range panicChecks {
		t.Run("Panic_"+tc.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r == nil {
					t.Fatalf("expected %s to panic on TreeQuerySet", tc.name)
				}
			}()
			tc.fn()
		})
	}
}
