//go:build test
// +build test

package treenode_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/treenode"
	"github.com/Nigel2392/go-django/src/core/trans"
)

type fullTreeSectionModel struct {
	*treenode.TreeNodeModel[*AdminTreeSection]
	validateMove func(r *http.Request, node, newParent *AdminTreeSection) error
}

var (
	_ admin.DeleteableModel[*AdminTreeSection] = (*fullTreeSectionModel)(nil)
	_ admin.BulkDeleteableModel                = (*fullTreeSectionModel)(nil)
	_ treenode.MoveableModel                   = (*fullTreeSectionModel)(nil)
)

func (m *fullTreeSectionModel) DeleteView(adminSite *admin.Admin, model admin.Model) admin.DeleteView {
	return treenode.TreeNodeDeleteView[*AdminTreeSection]{
		BaseAdminView: admin.BaseAdminView[admin.DeleteableModel[*AdminTreeSection]]{
			Admin: adminSite,
			Model: model.(admin.DeleteableModel[*AdminTreeSection]),
		},
	}
}

func (m *fullTreeSectionModel) BulkDeleteView(adminSite *admin.Admin, model admin.Model) admin.BulkDeleteView {
	return treenode.TreeNodeBulkDeleteView[*AdminTreeSection]{
		BaseAdminView: admin.BaseAdminView[admin.BulkDeleteableModel]{
			Admin: adminSite,
			Model: model.(admin.BulkDeleteableModel),
		},
	}
}

func (m *fullTreeSectionModel) MoveView(adminSite *admin.Admin, model admin.Model) admin.AdminView {
	return treenode.TreeNodeMoveView[*AdminTreeSection]{
		BaseAdminView: admin.BaseAdminView[admin.Model]{
			Admin: adminSite,
			Model: model,
		},
		ValidateMove: m.validateMove,
	}
}

func newFullTreeSectionEnv(
	t *testing.T,
	user *testAdminUser,
	perms *testPermTester,
	validateMove func(r *http.Request, node, newParent *AdminTreeSection) error,
) *testTreeAdminEnv {
	t.Helper()
	return newTestTreeAdminEnv(t, "staff", "/staff", user, perms, treenode.TreeNodeModelOptions[*AdminTreeSection]{
		ModelOptions: admin.ModelOptions[*AdminTreeSection]{
			Model:       &AdminTreeSection{},
			Label:       trans.S("Section"),
			PluralLabel: trans.S("Sections"),
		},
		BindModel: func(_ *admin.Admin, _ admin.App, base *treenode.TreeNodeModel[*AdminTreeSection]) (admin.Model, error) {
			return &fullTreeSectionModel{TreeNodeModel: base, validateMove: validateMove}, nil
		},
	})
}

func mustReloadSection(t *testing.T, id int64) *AdminTreeSection {
	t.Helper()
	n, err := treenode.NewTreeQuerySet(&AdminTreeSection{}).WithContext(t.Context()).GetNodeByID(id)
	if err != nil {
		t.Fatalf("reload section %d: %v", id, err)
	}
	return n
}

func sectionExists(t *testing.T, id int64) bool {
	t.Helper()
	exists, err := treenode.NewTreeQuerySet(&AdminTreeSection{}).WithContext(t.Context()).Filter("ID", id).Exists()
	if err != nil {
		t.Fatalf("exists section %d: %v", id, err)
	}
	return exists
}

func TestTreeNodeMoveView_SubtreeHierarchyAndCycles(t *testing.T) {
	var rejectTitle string
	env := newFullTreeSectionEnv(
		t,
		&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
		func(_ *http.Request, _ *AdminTreeSection, newParent *AdminTreeSection) error {
			if rejectTitle != "" && newParent.Title == rejectTitle {
				return errors.New("destination locked by policy")
			}
			return nil
		},
	)

	qs := treenode.NewTreeQuerySet(&AdminTreeSection{}).WithContext(t.Context())
	rootA := &AdminTreeSection{Title: "RootA"}
	rootB := &AdminTreeSection{Title: "RootB"}
	if err := qs.AddRoots(rootA, rootB); err != nil {
		t.Fatal(err)
	}
	parent := &AdminTreeSection{Title: "Parent"}
	sibling := &AdminTreeSection{Title: "Sibling"}
	if err := qs.AddChildren(rootA, parent, sibling); err != nil {
		t.Fatal(err)
	}
	child := &AdminTreeSection{Title: "Child"}
	if err := qs.AddChildren(parent, child); err != nil {
		t.Fatal(err)
	}
	grandchild := &AdminTreeSection{Title: "Grandchild"}
	if err := qs.AddChildren(child, grandchild); err != nil {
		t.Fatal(err)
	}
	destBranch := &AdminTreeSection{Title: "DestBranch"}
	if err := qs.AddChildren(rootB, destBranch); err != nil {
		t.Fatal(err)
	}

	moveParentURL := fmt.Sprintf("/staff/apps/content/admin_tree_section/move/%d/", parent.ID)
	origParentPath, origChildPath, origGrandPath := parent.Path, child.Path, grandchild.Path

	// 1. Root cannot be moved -> 400.
	if rec := env.get(fmt.Sprintf("/staff/apps/content/admin_tree_section/move/%d/", rootA.ID)); rec.Code != http.StatusBadRequest {
		t.Fatalf("GET move root -> %d, want 400", rec.Code)
	}
	if rec := env.postForm(fmt.Sprintf("/staff/apps/content/admin_tree_section/move/%d/", rootA.ID), url.Values{"new-parent": {fmt.Sprint(rootB.ID)}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("POST move root -> %d, want 400", rec.Code)
	}

	// 2. Cannot move parent under itself, its direct child, or its deep grandchild.
	for _, tc := range []struct {
		name     string
		targetID int64
	}{
		{"self", parent.ID},
		{"direct child", child.ID},
		{"deep grandchild", grandchild.ID},
	} {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			rec := env.postForm(moveParentURL, url.Values{"new-parent": {fmt.Sprint(tc.targetID)}})
			if rec.Code != http.StatusOK {
				t.Fatalf("POST move under %s -> %d, want 200 form error", tc.name, rec.Code)
			}
			if got := mustReloadSection(t, parent.ID); got.Path != origParentPath || got.Depth != 1 || got.Numchild != 1 {
				t.Fatalf("parent mutated after %s rejection: %+v", tc.name, got)
			}
			if got := mustReloadSection(t, child.ID); got.Path != origChildPath || got.Depth != 2 {
				t.Fatalf("child mutated after %s rejection: %+v", tc.name, got)
			}
			if got := mustReloadSection(t, grandchild.ID); got.Path != origGrandPath || got.Depth != 3 {
				t.Fatalf("grandchild mutated after %s rejection: %+v", tc.name, got)
			}
		})
	}

	// 3. ValidateMove hook rejects disallowed destination with form error.
	rejectTitle = "DestBranch"
	recPolicy := env.postForm(moveParentURL, url.Values{"new-parent": {fmt.Sprint(destBranch.ID)}})
	if recPolicy.Code != http.StatusOK || !strings.Contains(recPolicy.Body.String(), "destination locked by policy") {
		t.Fatalf("POST ValidateMove rejection -> %d, expected policy error in body", recPolicy.Code)
	}
	if mustReloadSection(t, parent.ID).Path != origParentPath {
		t.Fatal("parent moved despite ValidateMove rejection")
	}
	rejectTitle = ""

	// 4. Moving under current parent (no-op) succeeds without corrupting Numchild.
	recNoop := env.postForm(moveParentURL, url.Values{"new-parent": {fmt.Sprint(rootA.ID)}})
	if recNoop.Code != http.StatusSeeOther {
		t.Fatalf("POST no-op move -> %d, want 303", recNoop.Code)
	}
	if got := mustReloadSection(t, rootA.ID).Numchild; got != 2 {
		t.Fatalf("rootA.Numchild after no-op move = %d, want 2", got)
	}

	// 5. Moving subtree (Parent -> Child -> Grandchild) under deeper DestBranch shifts Depth (+1) and updates Numchild.
	wantDestURL := fmt.Sprintf("/staff/apps/content/admin_tree_section/%d/", destBranch.ID)
	recMove := env.postForm(moveParentURL, url.Values{"new-parent": {fmt.Sprint(destBranch.ID)}})
	if recMove.Code != http.StatusSeeOther || recMove.Header().Get("Location") != wantDestURL {
		t.Fatalf("POST move subtree -> (%d, %q), want (303, %q)", recMove.Code, recMove.Header().Get("Location"), wantDestURL)
	}

	rRootA := mustReloadSection(t, rootA.ID)
	rDest := mustReloadSection(t, destBranch.ID)
	rParent := mustReloadSection(t, parent.ID)
	rChild := mustReloadSection(t, child.ID)
	rGrand := mustReloadSection(t, grandchild.ID)
	rSibling := mustReloadSection(t, sibling.ID)

	if rRootA.Numchild != 1 {
		t.Fatalf("rootA.Numchild = %d, want 1", rRootA.Numchild)
	}
	if rDest.Numchild != 1 {
		t.Fatalf("destBranch.Numchild = %d, want 1", rDest.Numchild)
	}
	if rParent.Depth != 2 || !strings.HasPrefix(rParent.Path, rDest.Path) {
		t.Fatalf("moved parent = (path=%q, depth=%d), want child of %q depth 2", rParent.Path, rParent.Depth, rDest.Path)
	}
	if rChild.Depth != 3 || !strings.HasPrefix(rChild.Path, rParent.Path) {
		t.Fatalf("moved child = (path=%q, depth=%d), want child of %q depth 3", rChild.Path, rChild.Depth, rParent.Path)
	}
	if rGrand.Depth != 4 || !strings.HasPrefix(rGrand.Path, rChild.Path) {
		t.Fatalf("moved grandchild = (path=%q, depth=%d), want child of %q depth 4", rGrand.Path, rGrand.Depth, rChild.Path)
	}
	if rSibling.Depth != 1 || !strings.HasPrefix(rSibling.Path, rRootA.Path) {
		t.Fatalf("sibling unexpectedly altered: %+v", rSibling)
	}

	// 6. _next is honored on POST move.
	customNext := fmt.Sprintf("/staff/apps/content/admin_tree_section/%d/", rootA.ID)
	recNext := env.postForm(moveParentURL, url.Values{
		"new-parent": {fmt.Sprint(rootA.ID)},
		"_next":      {customNext},
	})
	if recNext.Code != http.StatusSeeOther || recNext.Header().Get("Location") != customNext {
		t.Fatalf("POST move with _next -> (%d, %q), want (303, %q)", recNext.Code, recNext.Header().Get("Location"), customNext)
	}
}

func TestTreeNodeMoveView_Permissions(t *testing.T) {
	perms := newTestPermTester(false)
	perms.AllowAdmin = false
	perms.Allowed["staff:access_admin"] = true
	perms.Allowed["staff:view_list"] = true

	user := &testAdminUser{ID: 7, Username: "editor", LoggedIn: true, IsAdministrator: false}
	env := newFullTreeSectionEnv(t, user, perms, nil)

	qs := treenode.NewTreeQuerySet(&AdminTreeSection{}).WithContext(t.Context())
	rootA := &AdminTreeSection{Title: "RootA"}
	rootB := &AdminTreeSection{Title: "RootB"}
	if err := qs.AddRoots(rootA, rootB); err != nil {
		t.Fatal(err)
	}
	child := &AdminTreeSection{Title: "Child"}
	if err := qs.AddChildren(rootA, child); err != nil {
		t.Fatal(err)
	}

	moveChildURL := fmt.Sprintf("/staff/apps/content/admin_tree_section/move/%d/", child.ID)
	origPath := child.Path

	// 1. Without model-level move permission: GET & POST (existing and nonexistent) redirect to login; Move button hidden.
	if rec := env.get(fmt.Sprintf("/staff/apps/content/admin_tree_section/%d/", rootA.ID)); rec.Code != http.StatusOK {
		t.Fatalf("GET children list -> %d", rec.Code)
	} else if strings.Contains(rec.Body.String(), "/move/") {
		t.Fatal("Move link should be hidden when user lacks staff:move")
	}
	for _, targetURL := range []string{moveChildURL, "/staff/apps/content/admin_tree_section/move/99999/"} {
		if rec := env.get(targetURL); rec.Code != http.StatusSeeOther {
			t.Fatalf("unauthorized GET %s -> %d, want 303", targetURL, rec.Code)
		}
		if rec := env.postForm(targetURL, url.Values{"new-parent": {fmt.Sprint(rootB.ID)}}); rec.Code != http.StatusSeeOther {
			t.Fatalf("unauthorized POST %s -> %d, want 303", targetURL, rec.Code)
		}
	}
	if mustReloadSection(t, child.ID).Path != origPath {
		t.Fatal("child moved despite lacking staff:move")
	}

	// 2. Grant model-level move, but deny object-level move on source child -> GET & POST redirect to login.
	perms.Allowed["staff:move"] = true
	perms.ObjectCheck = func(_ *http.Request, obj any, perm string) (bool, bool) {
		if perm != "staff:move" {
			return false, false
		}
		if sec, ok := obj.(*AdminTreeSection); ok && sec != nil && sec.ID == child.ID {
			return true, false
		}
		return false, false
	}
	if rec := env.get(moveChildURL); rec.Code != http.StatusSeeOther {
		t.Fatalf("source-denied GET move -> %d, want 303", rec.Code)
	}
	if rec := env.postForm(moveChildURL, url.Values{"new-parent": {fmt.Sprint(rootB.ID)}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("source-denied POST move -> %d, want 303", rec.Code)
	}
	if mustReloadSection(t, child.ID).Path != origPath {
		t.Fatal("child moved despite source object denial")
	}

	// 3. Allow source child, deny object-level move on destination rootB -> GET succeeds, POST redirects to login without moving.
	perms.ObjectCheck = func(_ *http.Request, obj any, perm string) (bool, bool) {
		if perm != "staff:move" {
			return false, false
		}
		if sec, ok := obj.(*AdminTreeSection); ok && sec != nil && sec.ID == rootB.ID {
			return true, false
		}
		return false, false
	}
	if rec := env.get(moveChildURL); rec.Code != http.StatusOK {
		t.Fatalf("GET move with allowed source -> %d, want 200", rec.Code)
	}
	if rec := env.postForm(moveChildURL, url.Values{"new-parent": {fmt.Sprint(rootB.ID)}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("destination-denied POST move -> %d, want 303", rec.Code)
	}
	if mustReloadSection(t, child.ID).Path != origPath || mustReloadSection(t, rootB.ID).Numchild != 0 {
		t.Fatal("child moved into unauthorized destination")
	}

	// 4. Allow both source and destination -> Move action visible on child (not root), POST succeeds.
	perms.ObjectCheck = nil
	if rec := env.get("/staff/apps/content/admin_tree_section/"); rec.Code != http.StatusOK {
		t.Fatalf("GET root list -> %d", rec.Code)
	} else if strings.Contains(rec.Body.String(), "/move/") {
		t.Fatal("Move link must not appear for root nodes")
	}
	if rec := env.get(fmt.Sprintf("/staff/apps/content/admin_tree_section/%d/", rootA.ID)); rec.Code != http.StatusOK {
		t.Fatalf("GET rootA children -> %d", rec.Code)
	} else if !strings.Contains(rec.Body.String(), moveChildURL) {
		t.Fatalf("expected Move link %q for non-root child", moveChildURL)
	}
	if rec := env.postForm(moveChildURL, url.Values{"new-parent": {fmt.Sprint(rootB.ID)}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("authorized POST move -> %d, want 303", rec.Code)
	}
	if mustReloadSection(t, rootB.ID).Numchild != 1 || mustReloadSection(t, rootA.ID).Numchild != 0 {
		t.Fatal("authorized move did not update parent Numchild counts")
	}
}

func TestTreeNodeDeleteViews_SubtreesRedirectsAndPermissions(t *testing.T) {
	perms := newTestPermTester(false)
	perms.AllowAdmin = false
	perms.Allowed["staff:access_admin"] = true
	perms.Allowed["staff:view_list"] = true
	perms.Allowed["staff:delete"] = true
	perms.Allowed["staff:bulk_actions"] = true

	user := &testAdminUser{ID: 8, Username: "moderator", LoggedIn: true, IsAdministrator: false}
	env := newFullTreeSectionEnv(t, user, perms, nil)

	qs := treenode.NewTreeQuerySet(&AdminTreeSection{}).WithContext(t.Context())
	root := &AdminTreeSection{Title: "Root"}
	if err := qs.AddRoot(root); err != nil {
		t.Fatal(err)
	}
	branchA := &AdminTreeSection{Title: "BranchA"}
	branchB := &AdminTreeSection{Title: "BranchB"}
	if err := qs.AddChildren(root, branchA, branchB); err != nil {
		t.Fatal(err)
	}
	leafA1 := &AdminTreeSection{Title: "LeafA1"}
	if err := qs.AddChildren(branchA, leafA1); err != nil {
		t.Fatal(err)
	}
	deepA1 := &AdminTreeSection{Title: "DeepA1"}
	if err := qs.AddChildren(leafA1, deepA1); err != nil {
		t.Fatal(err)
	}
	leafB1 := &AdminTreeSection{Title: "LeafB1"}
	if err := qs.AddChildren(branchB, leafB1); err != nil {
		t.Fatal(err)
	}

	delBranchAURL := fmt.Sprintf("/staff/apps/content/admin_tree_section/delete/%d/", branchA.ID)
	bulkURL := fmt.Sprintf("/staff/apps/content/admin_tree_section/delete/?pk_list=%d&pk_list=%d", branchA.ID, branchB.ID)

	// 1. Descendant delete permission denial blocks both single and bulk delete of parent subtree.
	perms.ObjectCheck = func(_ *http.Request, obj any, perm string) (bool, bool) {
		if perm != "staff:delete" {
			return false, false
		}
		if sec, ok := obj.(*AdminTreeSection); ok && sec != nil && sec.ID == deepA1.ID {
			return true, false
		}
		return false, false
	}
	if rec := env.get(delBranchAURL); rec.Code != http.StatusSeeOther {
		t.Fatalf("GET delete with protected descendant -> %d, want 303", rec.Code)
	}
	if rec := env.postForm(delBranchAURL, url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("POST delete with protected descendant -> %d, want 303", rec.Code)
	}
	if rec := env.get(bulkURL); rec.Code != http.StatusSeeOther {
		t.Fatalf("GET bulk delete with protected descendant -> %d, want 303", rec.Code)
	}
	if rec := env.postForm(bulkURL, url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("POST bulk delete with protected descendant -> %d, want 303", rec.Code)
	}
	if !sectionExists(t, branchA.ID) || !sectionExists(t, leafA1.ID) || !sectionExists(t, deepA1.ID) || !sectionExists(t, branchB.ID) {
		t.Fatal("protected descendant did not block deletion")
	}

	// 2. Missing bulk_actions permission blocks bulk delete.
	perms.ObjectCheck = nil
	perms.Allowed["staff:bulk_actions"] = false
	if rec := env.postForm(bulkURL, url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("POST bulk delete without bulk_actions -> %d, want 303", rec.Code)
	}
	if !sectionExists(t, branchA.ID) || !sectionExists(t, branchB.ID) {
		t.Fatal("bulk delete ran without bulk_actions permission")
	}
	perms.Allowed["staff:bulk_actions"] = true

	// 3. Single delete GET lists all descendants and accurate descendant count (2 child nodes).
	recGet := env.get(delBranchAURL)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET %s -> %d: %s", delBranchAURL, recGet.Code, recGet.Body.String())
	}
	body := recGet.Body.String()
	for _, want := range []string{"2 child nodes", "BranchA", "LeafA1", "DeepA1"} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in delete confirmation", want)
		}
	}

	// 4. POST delete with _next pointing to a deleted descendant ignores _next and redirects to parent Root.
	wantRootChildrenURL := fmt.Sprintf("/staff/apps/content/admin_tree_section/%d/", root.ID)
	deletedDescURL := fmt.Sprintf("/staff/apps/content/admin_tree_section/%d/", leafA1.ID)
	recPost := env.postForm(delBranchAURL, url.Values{"_next": {deletedDescURL}})
	if recPost.Code != http.StatusSeeOther || recPost.Header().Get("Location") != wantRootChildrenURL {
		t.Fatalf("POST delete with deleted _next -> (%d, %q), want (303, %q)", recPost.Code, recPost.Header().Get("Location"), wantRootChildrenURL)
	}
	if sectionExists(t, branchA.ID) || sectionExists(t, leafA1.ID) || sectionExists(t, deepA1.ID) {
		t.Fatal("expected BranchA subtree to be deleted")
	}
	if got := mustReloadSection(t, root.ID).Numchild; got != 1 {
		t.Fatalf("root.Numchild = %d, want 1", got)
	}

	// 5. Overlapping bulk delete (BranchB + its own child LeafB1) deduplicates and decrements root.Numchild once.
	overlapURL := fmt.Sprintf("/staff/apps/content/admin_tree_section/delete/?pk_list=%d&pk_list=%d", branchB.ID, leafB1.ID)
	recOverlapGet := env.get(overlapURL)
	if recOverlapGet.Code != http.StatusOK {
		t.Fatalf("GET overlapping bulk delete -> %d", recOverlapGet.Code)
	}
	if strings.Count(recOverlapGet.Body.String(), "LeafB1 (") != 1 {
		t.Fatalf("expected LeafB1 listed once (deduplicated) in overlapping bulk delete")
	}
	recOverlapPost := env.postForm(overlapURL, url.Values{})
	if recOverlapPost.Code != http.StatusSeeOther || recOverlapPost.Header().Get("Location") != "/staff/apps/content/admin_tree_section/" {
		t.Fatalf("POST overlapping bulk delete -> (%d, %q)", recOverlapPost.Code, recOverlapPost.Header().Get("Location"))
	}
	if sectionExists(t, branchB.ID) || sectionExists(t, leafB1.ID) {
		t.Fatal("expected BranchB and LeafB1 to be deleted")
	}
	if got := mustReloadSection(t, root.ID).Numchild; got != 0 {
		t.Fatalf("root.Numchild = %d after overlapping bulk delete, want 0", got)
	}

	// 6. Deleting root redirects to root index.
	recRootDel := env.postForm(fmt.Sprintf("/staff/apps/content/admin_tree_section/delete/%d/", root.ID), url.Values{})
	if recRootDel.Code != http.StatusSeeOther || recRootDel.Header().Get("Location") != "/staff/apps/content/admin_tree_section/" {
		t.Fatalf("POST delete root -> (%d, %q), want (303, /staff/apps/content/admin_tree_section/)", recRootDel.Code, recRootDel.Header().Get("Location"))
	}
	if sectionExists(t, root.ID) {
		t.Fatal("expected root to be deleted")
	}
}
