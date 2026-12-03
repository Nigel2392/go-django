//go:build test
// +build test

package treenode_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin2"
	"github.com/Nigel2392/go-django/contrib/treenode"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/trans"
)

type testMenuItemJSON struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Numchild int64  `json:"numchild"`
}

type testMenuResponseJSON struct {
	ParentItem *testMenuItemJSON  `json:"parent_item,omitempty"`
	Items      []testMenuItemJSON `json:"items"`
}

func TestTreeNodeMenuHandlerPagesParity(t *testing.T) {
	// Mirrors contrib/pages/test/django_admin_api_menus_test.go (14-node, 4-level tree).
	env := newTestTreeAdminEnv(
		t,
		"staff",
		"/staff",
		&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
		treenode.TreeNodeModelOptions[*AdminTreeSection]{
			ModelOptions: admin2.ModelOptions[*AdminTreeSection]{
				Model:        &AdminTreeSection{},
				NameOverride: "section",
				Label:        trans.S("Section"),
				PluralLabel:  trans.S("Sections"),
			},
		},
	)

	// Build exact 14-node tree from contrib/pages/test/django_admin_api_menus_test.go:
	// 1 Home (001)
	//   2 About (001001)
	//     6 History (001001001) -> 12 Our History (001001001001)
	//     7 Vision (001001002)  -> 13 Our Vision (001001002001)
	//     8 Mission (001001003) -> 14 Our Mission (001001003001)
	//   3 Contact (001002) -> 9 Contact Us (001002001)
	//   4 Services (001003) -> 10 Services Offered (001003001)
	//   5 Team (001004) -> 11 Our Team (001004001)
	ctx := t.Context()
	qs := treenode.NewTreeQuerySet(&AdminTreeSection{}).WithContext(ctx)

	home := &AdminTreeSection{Title: "Home"}
	if err := qs.AddRoot(home); err != nil {
		t.Fatal(err)
	}
	about := &AdminTreeSection{Title: "About"}
	contact := &AdminTreeSection{Title: "Contact"}
	services := &AdminTreeSection{Title: "Services"}
	team := &AdminTreeSection{Title: "Team"}
	if err := qs.AddChildren(home, about, contact, services, team); err != nil {
		t.Fatal(err)
	}
	history := &AdminTreeSection{Title: "History"}
	vision := &AdminTreeSection{Title: "Vision"}
	mission := &AdminTreeSection{Title: "Mission"}
	if err := qs.AddChildren(about, history, vision, mission); err != nil {
		t.Fatal(err)
	}
	contactUs := &AdminTreeSection{Title: "Contact Us"}
	if err := qs.AddChildren(contact, contactUs); err != nil {
		t.Fatal(err)
	}
	servicesOffered := &AdminTreeSection{Title: "Services Offered"}
	if err := qs.AddChildren(services, servicesOffered); err != nil {
		t.Fatal(err)
	}
	ourTeam := &AdminTreeSection{Title: "Our Team"}
	if err := qs.AddChildren(team, ourTeam); err != nil {
		t.Fatal(err)
	}
	ourHistory := &AdminTreeSection{Title: "Our History"}
	if err := qs.AddChildren(history, ourHistory); err != nil {
		t.Fatal(err)
	}
	ourVision := &AdminTreeSection{Title: "Our Vision"}
	if err := qs.AddChildren(vision, ourVision); err != nil {
		t.Fatal(err)
	}
	ourMission := &AdminTreeSection{Title: "Our Mission"}
	if err := qs.AddChildren(mission, ourMission); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name           string
		mainItemID     string
		getParent      string
		wantStatus     int
		wantParentID   string
		wantItemTitles []string
	}{
		{
			name:           "empty_id_returns_roots",
			mainItemID:     "",
			wantStatus:     http.StatusOK,
			wantItemTitles: []string{"Home"},
		},
		{
			name:           "empty_id_ignores_get_parent",
			mainItemID:     "",
			getParent:      "notabool",
			wantStatus:     http.StatusOK,
			wantItemTitles: []string{"Home"},
		},
		{
			name:           "home_children",
			mainItemID:     strconv.FormatInt(home.ID, 10),
			wantStatus:     http.StatusOK,
			wantParentID:   strconv.FormatInt(home.ID, 10),
			wantItemTitles: []string{"About", "Contact", "Services", "Team"},
		},
		{
			name:           "home_get_parent_returns_roots_no_parent",
			mainItemID:     strconv.FormatInt(home.ID, 10),
			getParent:      "true",
			wantStatus:     http.StatusOK,
			wantParentID:   "",
			wantItemTitles: []string{"Home"},
		},
		{
			name:           "about_get_parent_returns_home_and_siblings",
			mainItemID:     strconv.FormatInt(about.ID, 10),
			getParent:      "true",
			wantStatus:     http.StatusOK,
			wantParentID:   strconv.FormatInt(home.ID, 10),
			wantItemTitles: []string{"About", "Contact", "Services", "Team"},
		},
		{
			name:           "about_get_parent_false_returns_about_children",
			mainItemID:     strconv.FormatInt(about.ID, 10),
			getParent:      "false",
			wantStatus:     http.StatusOK,
			wantParentID:   strconv.FormatInt(about.ID, 10),
			wantItemTitles: []string{"History", "Vision", "Mission"},
		},
		{
			name:           "about_children",
			mainItemID:     strconv.FormatInt(about.ID, 10),
			wantStatus:     http.StatusOK,
			wantParentID:   strconv.FormatInt(about.ID, 10),
			wantItemTitles: []string{"History", "Vision", "Mission"},
		},
		{
			name:           "contact_children",
			mainItemID:     strconv.FormatInt(contact.ID, 10),
			wantStatus:     http.StatusOK,
			wantParentID:   strconv.FormatInt(contact.ID, 10),
			wantItemTitles: []string{"Contact Us"},
		},
		{
			name:           "services_children",
			mainItemID:     strconv.FormatInt(services.ID, 10),
			wantStatus:     http.StatusOK,
			wantParentID:   strconv.FormatInt(services.ID, 10),
			wantItemTitles: []string{"Services Offered"},
		},
		{
			name:           "team_children",
			mainItemID:     strconv.FormatInt(team.ID, 10),
			wantStatus:     http.StatusOK,
			wantParentID:   strconv.FormatInt(team.ID, 10),
			wantItemTitles: []string{"Our Team"},
		},
		{
			name:           "history_children",
			mainItemID:     strconv.FormatInt(history.ID, 10),
			wantStatus:     http.StatusOK,
			wantParentID:   strconv.FormatInt(history.ID, 10),
			wantItemTitles: []string{"Our History"},
		},
		{
			name:           "history_get_parent_returns_about_and_children",
			mainItemID:     strconv.FormatInt(history.ID, 10),
			getParent:      "true",
			wantStatus:     http.StatusOK,
			wantParentID:   strconv.FormatInt(about.ID, 10),
			wantItemTitles: []string{"History", "Vision", "Mission"},
		},
		{
			name:           "depth3_leaf_returns_empty_items",
			mainItemID:     strconv.FormatInt(ourHistory.ID, 10),
			wantStatus:     http.StatusOK,
			wantParentID:   strconv.FormatInt(ourHistory.ID, 10),
			wantItemTitles: []string{},
		},
		{
			name:           "depth3_leaf_get_parent_returns_history",
			mainItemID:     strconv.FormatInt(ourHistory.ID, 10),
			getParent:      "true",
			wantStatus:     http.StatusOK,
			wantParentID:   strconv.FormatInt(history.ID, 10),
			wantItemTitles: []string{"Our History"},
		},
		{
			name:       "invalid_get_parent_returns_400",
			mainItemID: strconv.FormatInt(about.ID, 10),
			getParent:  "notabool",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "missing_node_returns_404",
			mainItemID: "999999",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "non_numeric_id_returns_404",
			mainItemID: "notanint",
			wantStatus: http.StatusNotFound,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			q := url.Values{}
			if tc.mainItemID != "" {
				q.Set(treenode.TreeNodeIDVariableName, tc.mainItemID)
			}
			if tc.getParent != "" {
				q.Set("get_parent", tc.getParent)
			}
			target := "/staff/apps/content/section/menu/"
			if len(q) > 0 {
				target += "?" + q.Encode()
			}
			rec := env.get(target)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantStatus != http.StatusOK {
				return
			}
			if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
				t.Fatalf("Content-Type = %q, want application/json", ct)
			}
			var got testMenuResponseJSON
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("json.Unmarshal failed: %v\nbody=%s", err, rec.Body.String())
			}
			if tc.wantParentID == "" && got.ParentItem != nil {
				t.Fatalf("expected nil ParentItem, got %+v", got.ParentItem)
			}
			if tc.wantParentID != "" {
				if got.ParentItem == nil || got.ParentItem.ID != tc.wantParentID {
					t.Fatalf("ParentItem = %+v, want ID %q", got.ParentItem, tc.wantParentID)
				}
			}
			if got.Items == nil {
				t.Fatalf("expected non-nil Items slice in JSON: %s", rec.Body.String())
			}
			gotTitles := make([]string, len(got.Items))
			for i, item := range got.Items {
				gotTitles[i] = item.Title
			}
			if len(gotTitles) != len(tc.wantItemTitles) {
				t.Fatalf("items = %v, want %v", gotTitles, tc.wantItemTitles)
			}
			for i := range gotTitles {
				if gotTitles[i] != tc.wantItemTitles[i] {
					t.Fatalf("item[%d] = %q, want %q (all=%v)", i, gotTitles[i], tc.wantItemTitles[i], gotTitles)
				}
			}
		})
	}
}

func TestTreeNodeMenuHandlerStringPK(t *testing.T) {
	env := newTestTreeAdminEnvModels(
		t,
		"staff",
		"/staff",
		&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
		[]attrs.Definer{&AdminTreeSlugNode{}},
		[]admin2.ModelConfigOrModel{
			treenode.TreeNodeModelOptions[*AdminTreeSlugNode]{
				ModelOptions: admin2.ModelOptions[*AdminTreeSlugNode]{
					Model:        &AdminTreeSlugNode{},
					NameOverride: "slugnode",
					Label:        trans.S("Slug Node"),
					PluralLabel:  trans.S("Slug Nodes"),
				},
			},
		},
	)

	qs := treenode.NewTreeQuerySet(&AdminTreeSlugNode{}).WithContext(t.Context())
	docs := &AdminTreeSlugNode{Key: "docs", Title: "Docs"}
	guides := &AdminTreeSlugNode{Key: "guides", Title: "Guides"}
	intro := &AdminTreeSlugNode{Key: "intro", Title: "Intro"}
	if err := qs.AddRoot(docs); err != nil {
		t.Fatal(err)
	}
	if err := qs.AddChildren(docs, guides); err != nil {
		t.Fatal(err)
	}
	if err := qs.AddChildren(guides, intro); err != nil {
		t.Fatal(err)
	}

	// Root list
	rec := env.get("/staff/apps/content/slugnode/menu/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"docs"`) || !strings.Contains(rec.Body.String(), `"numchild":1`) {
		t.Fatalf("unexpected string-PK root menu response: %d %s", rec.Code, rec.Body.String())
	}

	// Drill into docs
	rec = env.get("/staff/apps/content/slugnode/menu/?" + treenode.TreeNodeIDVariableName + "=docs")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"parent_item":{"id":"docs"`) || !strings.Contains(rec.Body.String(), `"id":"guides"`) {
		t.Fatalf("unexpected string-PK child menu response: %d %s", rec.Code, rec.Body.String())
	}

	// Up from intro -> parent_item=guides, items=[intro]
	rec = env.get("/staff/apps/content/slugnode/menu/?" + treenode.TreeNodeIDVariableName + "=intro&get_parent=true")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"parent_item":{"id":"guides"`) || !strings.Contains(rec.Body.String(), `"id":"intro"`) {
		t.Fatalf("unexpected string-PK get_parent menu response: %d %s", rec.Code, rec.Body.String())
	}

	// Missing key -> 404
	rec = env.get("/staff/apps/content/slugnode/menu/?" + treenode.TreeNodeIDVariableName + "=missing")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing string PK, got %d", rec.Code)
	}
}

func TestTreeNodeMenuHandlerEmptyTreeAndMutations(t *testing.T) {
	env := newTestTreeAdminEnv(
		t,
		"staff",
		"/staff",
		&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
		treenode.TreeNodeModelOptions[*AdminTreeSection]{
			ModelOptions: admin2.ModelOptions[*AdminTreeSection]{
				Model:        &AdminTreeSection{},
				NameOverride: "section",
			},
		},
	)

	// Empty tree returns {"items":[]}
	rec := env.get("/staff/apps/content/section/menu/")
	if rec.Code != http.StatusOK {
		t.Fatalf("empty menu status = %d", rec.Code)
	}
	var got testMenuResponseJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal empty menu failed: %v", err)
	}
	if len(got.Items) != 0 || got.ParentItem != nil {
		t.Fatalf("expected empty items and nil parent, got %+v", got)
	}

	// Seed and mutate live tree, verify menu immediately reflects Numchild & parent changes
	qs := treenode.NewTreeQuerySet(&AdminTreeSection{}).WithContext(t.Context())
	r1 := &AdminTreeSection{Title: "Root One"}
	r2 := &AdminTreeSection{Title: "Root Two"}
	if err := qs.AddRoots(r1, r2); err != nil {
		t.Fatal(err)
	}
	c1 := &AdminTreeSection{Title: "Child One"}
	if err := qs.AddChildren(r1, c1); err != nil {
		t.Fatal(err)
	}

	// Before move: r1 has numchild 1, r2 has 0
	rec = env.get("/staff/apps/content/section/menu/")
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if len(got.Items) != 2 || got.Items[0].Numchild != 1 || got.Items[1].Numchild != 0 {
		t.Fatalf("before move root items = %+v", got.Items)
	}

	// Move c1 from r1 to r2 -> r1 has 0, r2 has 1
	if err := qs.MoveNode(c1, r2); err != nil {
		t.Fatal(err)
	}
	rec = env.get("/staff/apps/content/section/menu/")
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Items[0].Numchild != 0 || got.Items[1].Numchild != 1 {
		t.Fatalf("after move root items = %+v", got.Items)
	}

	// Reload r2 from menu endpoint
	rec = env.get(fmt.Sprintf("/staff/apps/content/section/menu/?%s=%d", treenode.TreeNodeIDVariableName, r2.ID))
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.ParentItem == nil || got.ParentItem.Numchild != 1 || len(got.Items) != 1 || got.Items[0].Title != "Child One" {
		t.Fatalf("after move r2 menu = %+v", got)
	}

	// Delete c1 -> r2 back to 0 children
	if _, err := qs.Delete(c1); err != nil {
		t.Fatal(err)
	}
	rec = env.get(fmt.Sprintf("/staff/apps/content/section/menu/?%s=%d", treenode.TreeNodeIDVariableName, r2.ID))
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.ParentItem == nil || got.ParentItem.Numchild != 0 || len(got.Items) != 0 {
		t.Fatalf("after delete r2 menu = %+v", got)
	}
}

func TestTreeNodeMenuHandlerObjectPermissions(t *testing.T) {
	perms := newTestPermTester(false)
	perms.Allowed["staff:access_admin"] = true
	perms.Allowed["staff:view_list"] = true

	env := newTestTreeAdminEnv(
		t,
		"staff",
		"/staff",
		&testAdminUser{ID: 2, Username: "editor", LoggedIn: true, IsAdministrator: false},
		perms,
		treenode.TreeNodeModelOptions[*AdminTreeSection]{
			ModelOptions: admin2.ModelOptions[*AdminTreeSection]{
				Model:        &AdminTreeSection{},
				NameOverride: "section",
			},
		},
	)

	rootA, _, _, childA1, _, grandA1a := seedAdminTreeSample(t)

	// Deny object permission specifically on rootA
	perms.ObjectCheck = func(_ *http.Request, obj any, perm string) (bool, bool) {
		if perm != "staff:view_list" {
			return false, false
		}
		if sec, ok := obj.(*AdminTreeSection); ok && sec.ID == rootA.ID {
			return true, false
		}
		return false, false
	}

	// Direct request for rootA -> 403 Forbidden
	rec := env.get(fmt.Sprintf("/staff/apps/content/section/menu/?%s=%d", treenode.TreeNodeIDVariableName, rootA.ID))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for denied target object rootA, got %d", rec.Code)
	}

	// get_parent=true from childA1 resolves parent rootA -> 403 Forbidden
	rec = env.get(fmt.Sprintf("/staff/apps/content/section/menu/?%s=%d&get_parent=true", treenode.TreeNodeIDVariableName, childA1.ID))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when parent object rootA is denied on get_parent=true, got %d", rec.Code)
	}

	// get_parent=true from grandA1a resolves allowed childA1 -> 200 OK
	rec = env.get(fmt.Sprintf("/staff/apps/content/section/menu/?%s=%d&get_parent=true", treenode.TreeNodeIDVariableName, grandA1a.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 when parent object childA1 is allowed, got %d", rec.Code)
	}

	// Global view_list denial -> 403 even with empty ID
	perms.Allowed["staff:view_list"] = false
	rec = env.get("/staff/apps/content/section/menu/")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without global view_list, got %d", rec.Code)
	}
}

func TestTreeNodeSidebarMenuComponent(t *testing.T) {
	t.Run("PagesParityLinkToChildrenEvenWhenEditableAndCustomMenu", func(t *testing.T) {
		perms := newTestPermTester(true)
		env := newTestTreeAdminEnv(
			t,
			"staff",
			"/staff",
			&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
			perms,
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin2.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
					Label:        trans.S("Section"),
					PluralLabel:  trans.S("Sections"),
					Menu: admin2.ModelMenuOptions{
						Label: trans.S("Tree Explorer"),
						Icon:  func(context.Context) string { return `<svg class="custom-tree-icon"></svg>` },
						Order: 3,
					},
				},
				BindModel: func(_ *admin2.Admin, _ admin2.App, base *treenode.TreeNodeModel[*AdminTreeSection]) (admin2.Model, error) {
					return &testFullTreeModel[*AdminTreeSection]{TreeNodeModel: base}, nil
				},
			},
		)

		// Verify GetMenuItem sets Logo, Label, Ordering directly (while TreeNodeMenuItem.Inner(true) hides logo in sidebar, 1-1 with PagesMenuItem)
		req, _ := http.NewRequest(http.MethodGet, "/staff/", nil)
		def := env.Admin.FindDefinition(&AdminTreeSection{})
		menuItem, ok := def.GetMenuItem(req).(*treenode.TreeNodeMenuItem)
		if !ok || menuItem.Logo == nil || menuItem.Order() != 3 || menuItem.Label != "Tree Explorer" {
			t.Fatalf("unexpected GetMenuItem result: %+v (ok=%v)", menuItem, ok)
		}

		homeRec := env.get("/staff/")
		if homeRec.Code != http.StatusOK {
			t.Fatalf("GET /staff/ -> %d", homeRec.Code)
		}
		homeBody := homeRec.Body.String()
		if !strings.Contains(homeBody, "Tree Explorer") {
			t.Fatalf("expected custom Menu.Label 'Tree Explorer'")
		}
		doc := env.parseHTML(homeRec)
		ctrl := doc.Find(`[data-controller="treemenu"]`)
		if ctrl.Length() != 1 {
			t.Fatalf("expected 1 treemenu controller element, got %d", ctrl.Length())
		}
		if got, _ := ctrl.Attr("data-treemenu-url-value"); got != "/staff/apps/content/section/menu/" {
			t.Fatalf("data-treemenu-url-value = %q", got)
		}
		if got, _ := ctrl.Attr("data-treemenu-urlquery-value"); got != treenode.TreeNodeIDVariableName {
			t.Fatalf("data-treemenu-urlquery-value = %q", got)
		}
		rootLink, _ := ctrl.Find("a.menu-item-link").First().Attr("href")
		if rootLink != "/staff/apps/content/section/" {
			t.Fatalf("root link href = %q, want /staff/apps/content/section/", rootLink)
		}
		// 1-1 compliance with contrib/pages/django_admin.templ (PagesMenuItem links to list/children, NOT edit!)
		tplHTML, _ := ctrl.Find("template").Html()
		if !strings.Contains(tplHTML, `href="/staff/apps/content/section/__NODE_ID__/"`) {
			t.Fatalf("expected template ItemURL to point to children list /staff/apps/content/section/__NODE_ID__/, got:\n%s", tplHTML)
		}
	})

	t.Run("HiddenWithoutPermission", func(t *testing.T) {
		perms := newTestPermTester(false)
		perms.Allowed["staff:access_admin"] = true
		user := &testAdminUser{ID: 2, Username: "viewer", LoggedIn: true, IsAdministrator: false}

		// Without view_list -> menu item Hidden=true (not rendered in sidebar), fallback PluralLabel used
		envHidden := newTestTreeAdminEnv(
			t,
			"staff",
			"/staff",
			user,
			perms,
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin2.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
					Label:        trans.S("Section"),
					PluralLabel:  trans.S("All Sections"),
				},
			},
		)
		rec := envHidden.get("/staff/")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /staff/ -> %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), `data-controller="treemenu"`) {
			t.Fatalf("expected treemenu item to be hidden without staff:view_list")
		}
	})

	t.Run("FallbackPluralLabel", func(t *testing.T) {
		envFallback := newTestTreeAdminEnv(
			t,
			"staff",
			"/staff",
			&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
			newTestPermTester(true),
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin2.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
					Label:        trans.S("Section"),
					PluralLabel:  trans.S("All Sections"),
				},
			},
		)
		rec := envFallback.get("/staff/")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "All Sections") {
			t.Fatalf("expected fallback PluralLabel 'All Sections', status=%d", rec.Code)
		}
	})

	t.Run("GetMenuItemOverride", func(t *testing.T) {
		perms := newTestPermTester(false)
		perms.Allowed["staff:access_admin"] = true
		perms.Allowed["staff:view_list"] = true
		user := &testAdminUser{ID: 2, Username: "viewer", LoggedIn: true, IsAdministrator: false}

		var overrideCalled bool
		envOverride := newTestTreeAdminEnv(
			t,
			"staff",
			"/staff",
			user,
			perms,
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin2.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
					Label:        trans.S("Section"),
					PluralLabel:  trans.S("All Sections"),
					GetMenuItem: func(_ *http.Request, m admin2.Model) menu.MenuItem {
						overrideCalled = true
						return &menu.Item{
							BaseItem: menu.BaseItem{
								ItemName: "custom_tree_override",
								Label:    "Custom Tree Item",
							},
							Link: func() string { return "/custom-tree-url/" + m.GetName() + "/" },
						}
					},
				},
			},
		)
		rec := envOverride.get("/staff/")
		if rec.Code != http.StatusOK || !overrideCalled {
			t.Fatalf("expected custom GetMenuItem override to run (status=%d called=%v)", rec.Code, overrideCalled)
		}
		if !strings.Contains(rec.Body.String(), "Custom Tree Item") || !strings.Contains(rec.Body.String(), "/custom-tree-url/section/") {
			t.Fatalf("expected custom menu item output, got:\n%s", rec.Body.String())
		}
	})
}
