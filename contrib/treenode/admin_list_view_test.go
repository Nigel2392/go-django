//go:build test
// +build test

package treenode_test

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components/columns"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/filters"
	"github.com/Nigel2392/go-django/contrib/treenode"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/PuerkitoBio/goquery"
)

func TestTreeNodeRootListViewEmptyAndHeader(t *testing.T) {
	perms := newTestPermTester(false)
	perms.Allowed["staff:access_admin"] = true
	perms.Allowed["staff:view_list"] = true
	perms.Allowed["staff:add"] = true
	user := &testAdminUser{ID: 2, Username: "editor", LoggedIn: true, IsAdministrator: false}

	t.Run("CreateableModel", func(t *testing.T) {
		env := newTestTreeAdminEnv(
			t,
			"staff",
			"/staff",
			user,
			perms,
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
					Label:        trans.S("Section"),
					PluralLabel:  trans.S("Sections"),
				},
				BindModel: func(_ *admin.Admin, _ admin.App, base *treenode.TreeNodeModel[*AdminTreeSection]) (admin.Model, error) {
					return &testFullTreeModel[*AdminTreeSection]{TreeNodeModel: base}, nil
				},
				List: treenode.TreeNodeListOptions[*AdminTreeSection]{
					BulkActions: []admin.BulkAction[*AdminTreeSection]{&testTreeDeactivateAction{}},
				},
			},
		)

		// Empty table -> Root Sections (0), Add Root Section visible, no bulk action buttons rendered
		rec := env.get("/staff/apps/content/section/")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET empty root list -> %d: %s", rec.Code, rec.Body.String())
		}
		doc := env.parseHTML(rec)
		if h := doc.Find("#content__header").Text(); !strings.Contains(h, "Root Sections (0)") {
			t.Fatalf("header = %q, want Root Sections (0)", h)
		}
		wantAddHref := "/staff/apps/content/section/add/?_next=" + url.QueryEscape("/staff/apps/content/section/")
		addBtn := doc.Find(fmt.Sprintf(`a[href="%s"]`, wantAddHref))
		if addBtn.Length() == 0 || !strings.Contains(addBtn.Text(), "Add Root Section") {
			t.Fatalf("expected 'Add Root Section' button linking to %s, got %q", wantAddHref, addBtn.Text())
		}
		if strings.Contains(rec.Body.String(), `name="list_action"`) {
			t.Fatalf("did not expect bulk action submit button when root count == 0")
		}

		// Revoke staff:add -> Add Root Section button hidden
		perms.Allowed["staff:add"] = false
		rec = env.get("/staff/apps/content/section/")
		doc = env.parseHTML(rec)
		if doc.Find(fmt.Sprintf(`a[href="%s"]`, wantAddHref)).Length() != 0 {
			t.Fatal("expected Add Root Section button hidden when staff:add is denied")
		}
	})

	// List-only model (no CreateableModel) -> Add button never shown even for superuser
	t.Run("ListOnlyModel", func(t *testing.T) {
		envListOnly := newTestTreeAdminEnv(
			t,
			"staff",
			"/staff",
			&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
			newTestPermTester(true),
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
					Label:        trans.S("Section"),
					PluralLabel:  trans.S("Sections"),
				},
			},
		)
		recListOnly := envListOnly.get("/staff/apps/content/section/")
		if envListOnly.parseHTML(recListOnly).Find(`a[href="/staff/apps/content/section/add/"]`).Length() != 0 {
			t.Fatal("did not expect Add Root button on list-only treenode model")
		}
	})
}

func TestTreeNodeRootListViewColumnsAndChildrenColumn(t *testing.T) {
	t.Run("AutoExclusionLabelsFormatAndChildrenBadgeSingularPlural", func(t *testing.T) {
		env := newTestTreeAdminEnv(
			t,
			"staff",
			"/staff",
			&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
			newTestPermTester(true),
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
					Label:        trans.S("Section"),
					PluralLabel:  trans.S("Sections"),
				},
				BindModel: func(_ *admin.Admin, _ admin.App, base *treenode.TreeNodeModel[*AdminTreeSection]) (admin.Model, error) {
					return &testFullTreeModel[*AdminTreeSection]{TreeNodeModel: base}, nil
				},
				List: treenode.TreeNodeListOptions[*AdminTreeSection]{
					FieldsView: admin.FieldsView{
						Exclude: []string{"ID"},
						Labels: map[string]func(context.Context) string{
							"Title": trans.S("Section Name"),
						},
					},
					Format: map[string]func(v any) any{
						"Category": func(v any) any {
							return strings.ToUpper(fmt.Sprint(v))
						},
					},
				},
			},
		)

		qs := treenode.NewTreeQuerySet(&AdminTreeSection{}).WithContext(t.Context())
		r0 := &AdminTreeSection{Title: "Zero Children Root", Category: "alpha"}
		r1 := &AdminTreeSection{Title: "One Child Root", Category: "beta"}
		r2 := &AdminTreeSection{Title: "Two Children Root", Category: "gamma"}
		if err := qs.AddRoots(r0, r1, r2); err != nil {
			t.Fatal(err)
		}
		if err := qs.AddChildren(r1, &AdminTreeSection{Title: "Only Child"}); err != nil {
			t.Fatal(err)
		}
		if err := qs.AddChildren(r2, &AdminTreeSection{Title: "Child One"}, &AdminTreeSection{Title: "Child Two"}); err != nil {
			t.Fatal(err)
		}

		rec := env.get("/staff/apps/content/section/")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET root list -> %d", rec.Code)
		}
		doc := env.parseHTML(rec)
		var headers []string
		doc.Find("table thead th").Each(func(_ int, s *goquery.Selection) {
			headers = append(headers, strings.TrimSpace(s.Text()))
		})
		// Column 0: Section Name (Title), Column 1: ListActionsColumn (empty header), remaining fields, last: Children
		if len(headers) < 3 || headers[0] != "Section Name" {
			t.Fatalf("expected Section Name first, got headers %v", headers)
		}
		for _, excluded := range []string{"ID", "Path", "Depth", "Numchild"} {
			if slices.Contains(headers, excluded) {
				t.Fatalf("expected %q excluded from auto headers %v", excluded, headers)
			}
		}

		rows := doc.Find("table tbody tr")
		if rows.Length() != 3 {
			t.Fatalf("expected 3 root rows, got %d", rows.Length())
		}
		// Row 0 has no children -> no children button
		if rows.Eq(0).Find("a.button.secondary.hollow").Length() != 0 {
			t.Fatalf("expected no children button for 0-child root, got %q", rows.Eq(0).Text())
		}
		// Row 1 has 1 child -> "1 child"
		r1Btn := rows.Eq(1).Find(fmt.Sprintf(`a.button.secondary.hollow[href="/staff/apps/content/section/%d/"]`, r1.ID))
		if r1Btn.Length() != 1 || strings.TrimSpace(r1Btn.Text()) != "1 child" {
			t.Fatalf("expected '1 child' button for r1, got %q", rows.Eq(1).Text())
		}
		// Row 2 has 2 children -> "2 children"
		r2Btn := rows.Eq(2).Find(fmt.Sprintf(`a.button.secondary.hollow[href="/staff/apps/content/section/%d/"]`, r2.ID))
		if r2Btn.Length() != 1 || strings.TrimSpace(r2Btn.Text()) != "2 children" {
			t.Fatalf("expected '2 children' button for r2, got %q", rows.Eq(2).Text())
		}
		// Category formatted uppercase
		if !strings.Contains(rows.Eq(0).Text(), "ALPHA") || !strings.Contains(rows.Eq(1).Text(), "BETA") {
			t.Fatalf("expected uppercase Category formatting")
		}
	})

	t.Run("ExplicitFieldsWithMiddleChildrenAndTreeFields", func(t *testing.T) {
		env := newTestTreeAdminEnv(
			t,
			"staff",
			"/staff",
			&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
			newTestPermTester(true),
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
				},
				List: treenode.TreeNodeListOptions[*AdminTreeSection]{
					FieldsView: admin.FieldsView{
						Fields: []string{"Title", "Children", "Path", "Depth"},
					},
				},
			},
		)

		rootA, _, _, _, _, _ := seedAdminTreeSample(t)
		rec := env.get("/staff/apps/content/section/")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET explicit fields root list -> %d: %s", rec.Code, rec.Body.String())
		}
		doc := env.parseHTML(rec)
		var headers []string
		doc.Find("table thead th").Each(func(_ int, s *goquery.Selection) {
			headers = append(headers, strings.TrimSpace(s.Text()))
		})
		// Explicitly requested Path and Depth appear; Children is NOT duplicated
		joined := strings.Join(headers, "|")
		if !strings.Contains(joined, "Title") || !strings.Contains(joined, "Path") || !strings.Contains(joined, "Depth") {
			t.Fatalf("expected explicit Path & Depth headers, got %v", headers)
		}
		if count := doc.Find(fmt.Sprintf(`a[href="/staff/apps/content/section/%d/"].button.secondary.hollow`, rootA.ID)).Length(); count != 1 {
			t.Fatalf("expected exactly 1 built-in Children badge when Children is explicit in Fields, got %d", count)
		}
	})

	t.Run("CustomChildrenColumnOverride", func(t *testing.T) {
		env := newTestTreeAdminEnv(
			t,
			"staff",
			"/staff",
			&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
			newTestPermTester(true),
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
				},
				List: treenode.TreeNodeListOptions[*AdminTreeSection]{
					FieldsView: admin.FieldsView{
						Fields: []string{"Title", "Children"},
					},
					Columns: map[string]list.ListColumn[*AdminTreeSection]{
						"Children": list.Column[*AdminTreeSection](trans.S("Subnodes"), func(_ *http.Request, _ attrs.Definitions, row *AdminTreeSection) any {
							return template.HTML(fmt.Sprintf(`<span class="custom-sub">%d</span>`, row.Numchild))
						}),
					},
				},
			},
		)

		_, _, _, _, _, _ = seedAdminTreeSample(t)
		rec := env.get("/staff/apps/content/section/")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET custom Children col -> %d", rec.Code)
		}
		doc := env.parseHTML(rec)
		if !strings.Contains(rec.Body.String(), "Subnodes") || doc.Find("span.custom-sub").Length() != 3 {
			t.Fatalf("expected custom Children column override to render 3 .custom-sub elements")
		}
	})
}

func TestTreeNodeRootListViewSortingPaginationFiltersExportAndHooks(t *testing.T) {
	categoryFilter := &filters.BaseFilterSpec[*queries.QuerySet[*AdminTreeSection]]{
		SpecName: "category",
		FormField: fields.CharField(
			fields.Label(trans.S("Category")),
			fields.Required(false),
		),
		Apply: func(_ *http.Request, v any, qs *queries.QuerySet[*AdminTreeSection]) (*queries.QuerySet[*AdminTreeSection], error) {
			s, _ := v.(string)
			if s == "" {
				return qs, nil
			}
			return qs.Filter("Category", s), nil
		},
	}

	perms := newTestPermTester(true)
	env := newTestTreeAdminEnv(
		t,
		"staff",
		"/staff",
		&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		perms,
		treenode.TreeNodeModelOptions[*AdminTreeSection]{
			ModelOptions: admin.ModelOptions[*AdminTreeSection]{
				Model:        &AdminTreeSection{},
				NameOverride: "section",
				Label:        trans.S("Section"),
				PluralLabel:  trans.S("Sections"),
			},
			List: treenode.TreeNodeListOptions[*AdminTreeSection]{
				PerPage:  2,
				Ordering: []string{"-Order"},
				Filters:  []filters.FilterSpec[*AdminTreeSection]{categoryFilter},
			},
		},
	)

	rootA, rootB, rootC, childA1, _, _ := seedAdminTreeSample(t)

	// Custom Ordering: ["-Order"] puts rootC (3), rootA (2) on page 1
	rec := env.get("/staff/apps/content/section/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET root list -> %d", rec.Code)
	}
	doc := env.parseHTML(rec)
	rows := doc.Find("table tbody tr")
	if rows.Length() != 2 || !strings.Contains(rows.Eq(0).Text(), rootC.Title) || !strings.Contains(rows.Eq(1).Text(), rootA.Title) {
		t.Fatalf("expected default custom Ordering (-Order) [Gamma, Alpha], got row0=%q row1=%q", rows.Eq(0).Text(), rows.Eq(1).Text())
	}

	// ?sort=Order -> Beta(1), Alpha(2)
	recSortAsc := env.get("/staff/apps/content/section/?sort=Order")
	rowsAsc := env.parseHTML(recSortAsc).Find("table tbody tr")
	if !strings.Contains(rowsAsc.Eq(0).Text(), rootB.Title) || !strings.Contains(rowsAsc.Eq(1).Text(), rootA.Title) {
		t.Fatalf("expected ?sort=Order -> [Beta, Alpha]")
	}

	// ?sort=-Numchild -> rootA (2 children) appears first
	recSortNum := env.get("/staff/apps/content/section/?sort=-Numchild")
	rowsNum := env.parseHTML(recSortNum).Find("table tbody tr")
	if !strings.Contains(rowsNum.Eq(0).Text(), rootA.Title) {
		t.Fatalf("expected ?sort=-Numchild -> Alpha Root first, got %q", rowsNum.Eq(0).Text())
	}

	// Unsortable / bogus ?sort=Bogus is safely ignored without 500 error
	recBogus := env.get("/staff/apps/content/section/?sort=Bogus")
	if recBogus.Code != http.StatusOK {
		t.Fatalf("expected 200 when bogus sort param provided, got %d", recBogus.Code)
	}

	// Pagination: ?page=2 shows remaining item (Beta Root), ?amount=1 shows 1 item
	recP2 := env.get("/staff/apps/content/section/?page=2")
	if recP2.Code != http.StatusOK || !strings.Contains(recP2.Body.String(), rootB.Title) {
		t.Fatalf("expected Beta Root on page 2")
	}
	recAmt1 := env.get("/staff/apps/content/section/?amount=1")
	if amtRows := env.parseHTML(recAmt1).Find("table tbody tr").Length(); amtRows != 1 {
		t.Fatalf("expected 1 row with ?amount=1, got %d", amtRows)
	}

	// Filtering preserves query parameters in Export action URL
	recFiltered := env.get("/staff/apps/content/section/?filters-category=news")
	if recFiltered.Code != http.StatusOK {
		t.Fatalf("filtered request -> %d", recFiltered.Code)
	}
	fBody := recFiltered.Body.String()
	if !strings.Contains(fBody, rootB.Title) || strings.Contains(fBody, rootA.Title) {
		t.Fatalf("expected only Beta Root for category=news")
	}
	fDoc := env.parseHTML(recFiltered)
	expHref, exists := fDoc.Find(`a[href*="_export=1"]`).Attr("href")
	if !exists || !strings.Contains(expHref, "filters-category=news") {
		t.Fatalf("expected export link to preserve filter query, got %q (exists=%v)", expHref, exists)
	}

	// Export ?_export=1 from the root list strips the Depth=0 root filter and exports the full tree as CSV
	recExp := env.get("/staff/apps/content/section/?_export=1")
	if recExp.Code != http.StatusOK || !strings.Contains(recExp.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("export failed: code=%d ct=%q", recExp.Code, recExp.Header().Get("Content-Type"))
	}
	if !strings.Contains(recExp.Body.String(), rootA.Title) || !strings.Contains(recExp.Body.String(), childA1.Title) {
		t.Fatalf("export content mismatch: %s", recExp.Body.String())
	}

	// Export permission denied hides export button and ?_export=1 does not export text/csv
	nonAdmin := &testAdminUser{ID: 2, Username: "viewer", LoggedIn: true, IsAdministrator: false}
	env.user = nonAdmin
	perms.DefaultAllow = false
	perms.Allowed["staff:access_admin"] = true
	perms.Allowed["staff:view_list"] = true
	perms.Allowed["staff:export"] = false
	recNoExpBtn := env.get("/staff/apps/content/section/")
	if env.parseHTML(recNoExpBtn).Find(`a[href*="_export=1"]`).Length() != 0 {
		t.Fatal("expected export link hidden when staff:export is denied")
	}
	recNoExp := env.get("/staff/apps/content/section/?_export=1")
	if strings.Contains(recNoExp.Header().Get("Content-Type"), "text/csv") {
		t.Fatal("did not expect text/csv export when staff:export is denied")
	}
}

func TestTreeNodeRootListViewGetQuerySetGetListAndPrefetch(t *testing.T) {
	var getQSCalled, getListCalled bool
	envHook := newTestTreeAdminEnvModels(
		t,
		"staff",
		"/staff",
		&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
		[]attrs.Definer{&AdminTreeAuthor{}, &AdminTreeDoc{}},
		[]admin.ModelConfigOrModel{
			treenode.TreeNodeModelOptions[*AdminTreeDoc]{
				ModelOptions: admin.ModelOptions[*AdminTreeDoc]{
					Model:        &AdminTreeDoc{},
					NameOverride: "doc",
				},
				List: treenode.TreeNodeListOptions[*AdminTreeDoc]{
					Prefetch: searches.Prefetch{SelectRelated: []string{"Author"}},
					GetQuerySet: func(_ *http.Request, _ *admin.Admin, _ admin.Model) *queries.QuerySet[*AdminTreeDoc] {
						getQSCalled = true
						return treenode.NewTreeQuerySet(&AdminTreeDoc{}).RootNodes().Base()
					},
					GetChildrenQuerySet: func(_ *http.Request, _ *admin.Admin, _ admin.Model, parent *AdminTreeDoc) *queries.QuerySet[*AdminTreeDoc] {
						getQSCalled = true
						return treenode.NewTreeQuerySet(&AdminTreeDoc{}).ChildrenOf(parent).Base()
					},
					GetList: func(_ *http.Request, _ *admin.Admin, _ admin.Model, results []*AdminTreeDoc) (list.StringRenderer, error) {
						getListCalled = true
						return &customStringListRenderer{html: fmt.Sprintf(`<div id="custom-tree-list">count=%d author=%s</div>`, len(results), results[0].Author.Name)}, nil
					},
				},
			},
		},
	)

	author := &AdminTreeAuthor{Name: "Alice"}
	if _, err := queries.GetQuerySetWithContext(t.Context(), &AdminTreeAuthor{}).Create(author); err != nil {
		t.Fatal(err)
	}
	docNode := &AdminTreeDoc{Title: "Spec", Author: author}
	if err := treenode.NewTreeQuerySet(&AdminTreeDoc{}).WithContext(t.Context()).AddRoot(docNode); err != nil {
		t.Fatal(err)
	}

	r := envHook.get("/staff/apps/content/doc/")
	if r.Code != http.StatusOK || !getQSCalled || !getListCalled {
		t.Fatalf("hooks not called: code=%d qs=%v list=%v (body=%s)", r.Code, getQSCalled, getListCalled, r.Body.String())
	}
	if !strings.Contains(r.Body.String(), `<div id="custom-tree-list">count=1 author=Alice</div>`) {
		t.Fatalf("expected custom GetList + SelectRelated output, got:\n%s", r.Body.String())
	}
}

type customStringListRenderer struct{ html string }

func (c *customStringListRenderer) Render() string     { return c.html }
func (c *customStringListRenderer) Media() media.Media { return media.NewMedia() }

func TestTreeNodeRootListViewTitleLinkAndRowActions(t *testing.T) {
	t.Run("FullModelParityWithPagesRootList", func(t *testing.T) {
		perms := newTestPermTester(false)
		perms.Allowed["staff:access_admin"] = true
		perms.Allowed["staff:view_list"] = true
		perms.Allowed["staff:add"] = true
		perms.Allowed["staff:edit"] = true
		perms.Allowed["staff:move"] = true
		perms.Allowed["staff:delete"] = true
		user := &testAdminUser{ID: 2, Username: "editor", LoggedIn: true, IsAdministrator: false}

		env := newTestTreeAdminEnv(
			t,
			"staff",
			"/staff",
			user,
			perms,
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
					Label:        trans.S("Section"),
					PluralLabel:  trans.S("Sections"),
				},
				BindModel: func(_ *admin.Admin, _ admin.App, base *treenode.TreeNodeModel[*AdminTreeSection]) (admin.Model, error) {
					return &testFullTreeModel[*AdminTreeSection]{TreeNodeModel: base}, nil
				},
				List: treenode.TreeNodeListOptions[*AdminTreeSection]{
					RowActions: func(_ *http.Request, next string) []*columns.ListAction[*AdminTreeSection] {
						return []*columns.ListAction[*AdminTreeSection]{
							{
								Show: func(*http.Request, attrs.Definitions, *AdminTreeSection) bool { return true },
								Text: func(*http.Request, attrs.Definitions, *AdminTreeSection) string { return "Preview Node" },
								URL: func(_ *http.Request, _ attrs.Definitions, row *AdminTreeSection) string {
									return fmt.Sprintf("/preview/%d/?_next=%s", row.ID, url.QueryEscape(next))
								},
							},
						}
					},
				},
			},
		)

		rootA, _, _, _, _, _ := seedAdminTreeSample(t)
		rec := env.get("/staff/apps/content/section/")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET root list -> %d", rec.Code)
		}
		doc := env.parseHTML(rec)

		// Title links to plain /edit/<id>/ (no ?_next= on root list, 1-1 with pages)
		titleLink := doc.Find(fmt.Sprintf(`td a[href="/staff/apps/content/section/edit/%d/"]`, rootA.ID))
		if titleLink.Length() == 0 {
			t.Fatalf("expected title link /staff/apps/content/section/edit/%d/ without ?_next= on root list", rootA.ID)
		}

		// Row actions include Edit, Add Child, Delete, and custom Preview Node with ?_next=..., NEVER Move on root rows
		nextEsc := url.QueryEscape("/staff/apps/content/section/")
		for _, wantHref := range []string{
			fmt.Sprintf("/staff/apps/content/section/edit/%d/?_next=%s", rootA.ID, nextEsc),
			fmt.Sprintf("/staff/apps/content/section/add/%d/?_next=%s", rootA.ID, nextEsc),
			fmt.Sprintf("/staff/apps/content/section/delete/%d/?_next=%s", rootA.ID, nextEsc),
			fmt.Sprintf("/preview/%d/?_next=%s", rootA.ID, nextEsc),
		} {
			if doc.Find(fmt.Sprintf(`a[href="%s"]`, wantHref)).Length() == 0 {
				t.Fatalf("expected row action %q in root list HTML", wantHref)
			}
		}
		if doc.Find(fmt.Sprintf(`a[href*="/staff/apps/content/section/move/%d/"]`, rootA.ID)).Length() != 0 {
			t.Fatalf("did not expect Move action on root node row %d", rootA.ID)
		}

		// Deny staff:edit -> Title column is NOT linked even though URL_CHILDREN exists (1-1 with pages!)
		perms.Allowed["staff:edit"] = false
		recNoEdit := env.get("/staff/apps/content/section/")
		docNoEdit := env.parseHTML(recNoEdit)
		if docNoEdit.Find(fmt.Sprintf(`a[href*="/edit/%d/"]`, rootA.ID)).Length() != 0 {
			t.Fatal("expected edit title & action links removed when staff:edit is denied")
		}
		if docNoEdit.Find(fmt.Sprintf(`td a[href="/staff/apps/content/section/%d/"]:not(.button)`, rootA.ID)).Length() != 0 {
			t.Fatal("when EditableModel is implemented but edit perm denied, Title must not fall back to children link (pages parity)")
		}
	})

	t.Run("ListOnlyModelFallsBackTitleLinkToChildren", func(t *testing.T) {
		env := newTestTreeAdminEnv(
			t,
			"staff",
			"/staff",
			&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
			newTestPermTester(true),
			treenode.TreeNodeModelOptions[*AdminTreeSection]{
				ModelOptions: admin.ModelOptions[*AdminTreeSection]{
					Model:        &AdminTreeSection{},
					NameOverride: "section",
				},
			},
		)
		rootA, _, _, _, _, _ := seedAdminTreeSample(t)
		rec := env.get("/staff/apps/content/section/")
		doc := env.parseHTML(rec)
		// List-only model links Title to children view
		if doc.Find(fmt.Sprintf(`td a[href="/staff/apps/content/section/%d/"]:not(.button)`, rootA.ID)).Length() == 0 {
			t.Fatalf("expected list-only model Title to link to children URL")
		}
	})
}

func TestTreeNodeRootListViewBulkActions(t *testing.T) {
	bulkAction := &testTreeDeactivateAction{}
	perms := newTestPermTester(true)
	user := &testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true}

	env := newTestTreeAdminEnv(
		t,
		"staff",
		"/staff",
		user,
		perms,
		treenode.TreeNodeModelOptions[*AdminTreeSection]{
			ModelOptions: admin.ModelOptions[*AdminTreeSection]{
				Model:        &AdminTreeSection{},
				NameOverride: "section",
			},
			List: treenode.TreeNodeListOptions[*AdminTreeSection]{
				BulkActions: []admin.BulkAction[*AdminTreeSection]{bulkAction},
			},
		},
	)

	rootA, rootB, _, _, _, _ := seedAdminTreeSample(t)

	// Form action points to root index
	rec := env.get("/staff/apps/content/section/")
	doc := env.parseHTML(rec)
	if action, _ := doc.Find(`form[data-controller="bulk-actions"]`).Attr("action"); action != "/staff/apps/content/section/" {
		t.Fatalf("bulk form action = %q, want /staff/apps/content/section/", action)
	}

	// Single row POST -> 303 redirect to root index
	post1 := env.postForm("/staff/apps/content/section/", url.Values{
		"list__row_select": {fmt.Sprint(rootA.ID)},
		"list_action":      {"deactivate"},
	})
	if post1.Code != http.StatusSeeOther || post1.Header().Get("Location") != "/staff/apps/content/section/" {
		t.Fatalf("single bulk POST = (%d, %q)", post1.Code, post1.Header().Get("Location"))
	}
	if len(bulkAction.executed) != 1 || bulkAction.executed[0] != rootA.ID {
		t.Fatalf("executed IDs = %v, want [%d]", bulkAction.executed, rootA.ID)
	}

	// Multi-row POST -> executes on both roots
	post2 := env.postForm("/staff/apps/content/section/", url.Values{
		"list__row_select": {fmt.Sprint(rootA.ID), fmt.Sprint(rootB.ID)},
		"list_action":      {"deactivate"},
	})
	if post2.Code != http.StatusSeeOther || len(bulkAction.executed) != 2 {
		t.Fatalf("multi bulk POST failed: code=%d executed=%v", post2.Code, bulkAction.executed)
	}
	rBReloaded, err := treenode.NewTreeQuerySet(&AdminTreeSection{}).WithContext(t.Context()).GetNodeByID(rootB.ID)
	if err != nil || rBReloaded.Active {
		t.Fatalf("expected rootB.Active=false, got %v (err=%v)", rBReloaded, err)
	}

	// Invalid bulk action -> 400 Bad Request
	badPost := env.postForm("/staff/apps/content/section/", url.Values{
		"list__row_select": {fmt.Sprint(rootA.ID)},
		"list_action":      {"does_not_exist"},
	})
	if badPost.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid bulk action, got %d", badPost.Code)
	}

	// Bulk actions permission denied hides checkboxes & action buttons
	env.user = &testAdminUser{ID: 2, Username: "viewer", LoggedIn: true, IsAdministrator: false}
	perms.DefaultAllow = false
	perms.Allowed["staff:access_admin"] = true
	perms.Allowed["staff:view_list"] = true
	recNoBulk := env.get("/staff/apps/content/section/")
	docNoBulk := env.parseHTML(recNoBulk)
	if docNoBulk.Find(`input[name="list__row_select"]`).Length() != 0 || docNoBulk.Find(`button[name="list_action"]`).Length() != 0 {
		t.Fatal("expected checkboxes and bulk action buttons hidden without staff:bulk_actions")
	}
}

func TestTreeNodeChildrenListViewTitlesAndDeepBreadcrumbs(t *testing.T) {
	env := newTestTreeAdminEnv(
		t,
		"staff",
		"/staff",
		&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
		treenode.TreeNodeModelOptions[*AdminTreeSection]{
			ModelOptions: admin.ModelOptions[*AdminTreeSection]{
				Model:        &AdminTreeSection{},
				NameOverride: "section",
				Label:        trans.S("Section"),
				PluralLabel:  trans.S("Sections"),
			},
		},
	)

	qs := treenode.NewTreeQuerySet(&AdminTreeSection{}).WithContext(t.Context())
	root := &AdminTreeSection{Title: "Level0"}
	if err := qs.AddRoot(root); err != nil {
		t.Fatal(err)
	}
	lvl1a := &AdminTreeSection{Title: "Level1A"}
	lvl1b := &AdminTreeSection{Title: "Level1B"}
	if err := qs.AddChildren(root, lvl1a, lvl1b); err != nil {
		t.Fatal(err)
	}
	lvl2 := &AdminTreeSection{Title: "Level2"}
	if err := qs.AddChildren(lvl1a, lvl2); err != nil {
		t.Fatal(err)
	}
	lvl3 := &AdminTreeSection{Title: "Level3"}
	if err := qs.AddChildren(lvl2, lvl3); err != nil {
		t.Fatal(err)
	}

	// Verify 2 children, 1 child, 0 children titles + breadcrumb trails at every depth (0, 1, 2, 3)
	cases := []struct {
		name       string
		node       *AdminTreeSection
		wantHeader string
		wantLinks  []string
		wantActive string
	}{
		{
			name:       "depth0_two_children",
			node:       root,
			wantHeader: `Section "Level0" (2 children)`,
			wantLinks:  []string{"Root Sections@/staff/apps/content/section/"},
			wantActive: "Level0",
		},
		{
			name:       "depth1_one_child",
			node:       lvl1a,
			wantHeader: `Section "Level1A" (1 child)`,
			wantLinks: []string{
				"Root Sections@/staff/apps/content/section/",
				fmt.Sprintf("Level0@/staff/apps/content/section/%d/", root.ID),
			},
			wantActive: "Level1A",
		},
		{
			name:       "depth2_one_child",
			node:       lvl2,
			wantHeader: `Section "Level2" (1 child)`,
			wantLinks: []string{
				"Root Sections@/staff/apps/content/section/",
				fmt.Sprintf("Level0@/staff/apps/content/section/%d/", root.ID),
				fmt.Sprintf("Level1A@/staff/apps/content/section/%d/", lvl1a.ID),
			},
			wantActive: "Level2",
		},
		{
			name:       "depth3_zero_children",
			node:       lvl3,
			wantHeader: `Section "Level3" (0 children)`,
			wantLinks: []string{
				"Root Sections@/staff/apps/content/section/",
				fmt.Sprintf("Level0@/staff/apps/content/section/%d/", root.ID),
				fmt.Sprintf("Level1A@/staff/apps/content/section/%d/", lvl1a.ID),
				fmt.Sprintf("Level2@/staff/apps/content/section/%d/", lvl2.ID),
			},
			wantActive: "Level3",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := env.get(fmt.Sprintf("/staff/apps/content/section/%d/", tc.node.ID))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET children list -> %d: %s", rec.Code, rec.Body.String())
			}
			doc := env.parseHTML(rec)
			if h := doc.Find("#content__header").Text(); !strings.Contains(h, tc.wantHeader) {
				t.Fatalf("header = %q, want %q", h, tc.wantHeader)
			}
			var gotLinks []string
			doc.Find(".breadcrumbs a.breadcrumb").Each(func(_ int, s *goquery.Selection) {
				href, _ := s.Attr("href")
				gotLinks = append(gotLinks, strings.TrimSpace(s.Text())+"@"+href)
			})
			if !slices.Equal(gotLinks, tc.wantLinks) {
				t.Fatalf("breadcrumb links = %v, want %v", gotLinks, tc.wantLinks)
			}
			if gotActive := strings.TrimSpace(doc.Find(".breadcrumbs span.breadcrumb.active").Text()); gotActive != tc.wantActive {
				t.Fatalf("active crumb = %q, want %q", gotActive, tc.wantActive)
			}
		})
	}
}

func TestTreeNodeChildrenListViewRowActionsAndHeaderActions(t *testing.T) {
	perms := newTestPermTester(false)
	perms.Allowed["staff:access_admin"] = true
	perms.Allowed["staff:view_list"] = true
	perms.Allowed["staff:add"] = true
	perms.Allowed["staff:edit"] = true
	perms.Allowed["staff:move"] = true
	perms.Allowed["staff:delete"] = true
	user := &testAdminUser{ID: 2, Username: "editor", LoggedIn: true, IsAdministrator: false}

	env := newTestTreeAdminEnv(
		t,
		"staff",
		"/staff",
		user,
		perms,
		treenode.TreeNodeModelOptions[*AdminTreeSection]{
			ModelOptions: admin.ModelOptions[*AdminTreeSection]{
				Model:        &AdminTreeSection{},
				NameOverride: "section",
				Label:        trans.S("Section"),
				PluralLabel:  trans.S("Sections"),
			},
			BindModel: func(_ *admin.Admin, _ admin.App, base *treenode.TreeNodeModel[*AdminTreeSection]) (admin.Model, error) {
				return &testFullTreeModel[*AdminTreeSection]{TreeNodeModel: base}, nil
			},
			List: treenode.TreeNodeListOptions[*AdminTreeSection]{
				NodeHeaderActions: func(_ *http.Request, node *AdminTreeSection) []menu.Action {
					return []menu.Action{
						&menu.BaseAction{
							Text: trans.S("Custom Inspect"),
							URL:  func(*http.Request) string { return fmt.Sprintf("/inspect/%d/", node.ID) },
						},
					}
				},
			},
		},
	)

	rootA, _, _, childA1, childA2, _ := seedAdminTreeSample(t)

	// Children list of rootA (Depth == 0 parent; rows are Depth == 1 children):
	// - Parent header dropdown (.page-actions) MUST have Edit, Add Child, Delete, Custom Inspect, NO Move (because rootA is root)
	// - Child rows (childA1, childA2) MUST have Edit, Add Child, Move, Delete (all with ?_next=...)
	rec := env.get(fmt.Sprintf("/staff/apps/content/section/%d/", rootA.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET rootA children -> %d", rec.Code)
	}
	doc := env.parseHTML(rec)
	nextEsc := url.QueryEscape(fmt.Sprintf("/staff/apps/content/section/%d/", rootA.ID))

	for _, wantHeaderHref := range []string{
		fmt.Sprintf("/staff/apps/content/section/edit/%d/", rootA.ID),
		fmt.Sprintf("/staff/apps/content/section/add/%d/", rootA.ID),
		fmt.Sprintf("/staff/apps/content/section/delete/%d/", rootA.ID),
		fmt.Sprintf("/inspect/%d/", rootA.ID),
	} {
		if doc.Find(fmt.Sprintf(`.page-actions a[href="%s"]`, wantHeaderHref)).Length() == 0 {
			t.Fatalf("expected header action %q on rootA", wantHeaderHref)
		}
	}
	if doc.Find(fmt.Sprintf(`.page-actions a[href="/staff/apps/content/section/move/%d/"]`, rootA.ID)).Length() != 0 {
		t.Fatalf("did not expect Move header action for root node %d", rootA.ID)
	}

	// Title link has ?_next= on children list (1-1 with pages) and row has Move action
	for _, wantRowHref := range []string{
		fmt.Sprintf("/staff/apps/content/section/edit/%d/?_next=%s", childA1.ID, nextEsc),
		fmt.Sprintf("/staff/apps/content/section/add/%d/?_next=%s", childA1.ID, nextEsc),
		fmt.Sprintf("/staff/apps/content/section/move/%d/?_next=%s", childA1.ID, nextEsc),
		fmt.Sprintf("/staff/apps/content/section/delete/%d/?_next=%s", childA1.ID, nextEsc),
	} {
		if doc.Find(fmt.Sprintf(`a[href="%s"]`, wantRowHref)).Length() == 0 {
			t.Fatalf("expected row action / link %q for childA1", wantRowHref)
		}
	}

	// Children list of childA1 (Depth == 1 parent -> Move header action MUST appear in .page-actions!)
	recChild := env.get(fmt.Sprintf("/staff/apps/content/section/%d/", childA1.ID))
	if recChild.Code != http.StatusOK {
		t.Fatalf("GET childA1 children -> %d", recChild.Code)
	}
	docChild := env.parseHTML(recChild)
	if docChild.Find(fmt.Sprintf(`.page-actions a[href="/staff/apps/content/section/move/%d/"]`, childA1.ID)).Length() == 0 {
		t.Fatalf("expected Move header action for non-root node %d", childA1.ID)
	}

	// Per-object permission gating: deny edit & move specifically on childA2
	perms.ObjectCheck = func(_ *http.Request, obj any, perm string) (bool, bool) {
		sec, ok := obj.(*AdminTreeSection)
		if !ok || sec.ID != childA2.ID {
			return false, false
		}
		if perm == "staff:edit" || perm == "staff:move" {
			return true, false
		}
		return false, false
	}
	recObj := env.get(fmt.Sprintf("/staff/apps/content/section/%d/", rootA.ID))
	docObj := env.parseHTML(recObj)
	// childA1 still has edit + move, childA2 does NOT, while childA2 still has delete
	if docObj.Find(fmt.Sprintf(`a[href*="/edit/%d/"]`, childA1.ID)).Length() == 0 {
		t.Fatal("expected childA1 edit link still visible")
	}
	if docObj.Find(fmt.Sprintf(`a[href*="/edit/%d/"]`, childA2.ID)).Length() != 0 {
		t.Fatal("expected childA2 edit link hidden by per-object perm check")
	}
	if docObj.Find(fmt.Sprintf(`a[href*="/move/%d/"]`, childA2.ID)).Length() != 0 {
		t.Fatal("expected childA2 move link hidden by per-object perm check")
	}
	if docObj.Find(fmt.Sprintf(`a[href*="/delete/%d/"]`, childA2.ID)).Length() == 0 {
		t.Fatal("expected childA2 delete link still visible")
	}
}

func TestTreeNodeChildrenListViewSortFilterPaginationBulkAndExport(t *testing.T) {
	categoryFilter := &filters.BaseFilterSpec[*queries.QuerySet[*AdminTreeSection]]{
		SpecName: "category",
		FormField: fields.CharField(
			fields.Label(trans.S("Category")),
			fields.Required(false),
		),
		Apply: func(_ *http.Request, v any, qs *queries.QuerySet[*AdminTreeSection]) (*queries.QuerySet[*AdminTreeSection], error) {
			s, _ := v.(string)
			if s == "" {
				return qs, nil
			}
			return qs.Filter("Category", s), nil
		},
	}
	bulkAction := &testTreeDeactivateAction{}

	env := newTestTreeAdminEnv(
		t,
		"staff",
		"/staff",
		&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
		treenode.TreeNodeModelOptions[*AdminTreeSection]{
			ModelOptions: admin.ModelOptions[*AdminTreeSection]{
				Model:        &AdminTreeSection{},
				NameOverride: "section",
				Label:        trans.S("Section"),
				PluralLabel:  trans.S("Sections"),
			},
			List: treenode.TreeNodeListOptions[*AdminTreeSection]{
				PerPage:     1,
				Filters:     []filters.FilterSpec[*AdminTreeSection]{categoryFilter},
				BulkActions: []admin.BulkAction[*AdminTreeSection]{bulkAction},
			},
		},
	)

	rootA, rootB, _, childA1, childA2, grandA1a := seedAdminTreeSample(t)
	childURL := fmt.Sprintf("/staff/apps/content/section/%d/", rootA.ID)

	// Page 1 (PerPage=1, default Path order -> childA1), page 2 -> childA2
	rec1 := env.get(childURL)
	if rec1.Code != http.StatusOK || !strings.Contains(rec1.Body.String(), childA1.Title) || strings.Contains(rec1.Body.String(), childA2.Title) {
		t.Fatalf("unexpected children page 1: code=%d body=%s", rec1.Code, rec1.Body.String())
	}
	doc1 := env.parseHTML(rec1)
	if action, _ := doc1.Find(`form[data-controller="bulk-actions"]`).Attr("action"); action != childURL {
		t.Fatalf("children bulk action form action = %q, want %q", action, childURL)
	}
	rec2 := env.get(childURL + "?page=2")
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), childA2.Title) {
		t.Fatalf("expected childA2 on children page 2")
	}

	// ?sort=Order -> childA2 (Order=1) appears first
	recSort := env.get(childURL + "?sort=Order")
	if !strings.Contains(env.parseHTML(recSort).Find("table tbody tr").First().Text(), childA2.Title) {
		t.Fatalf("expected childA2 first when sorted by Order")
	}

	// ?sort=-Numchild -> childA1 (Numchild=1) appears first
	recSortNum := env.get(childURL + "?sort=-Numchild")
	if !strings.Contains(env.parseHTML(recSortNum).Find("table tbody tr").First().Text(), childA1.Title) {
		t.Fatalf("expected childA1 first when sorted by -Numchild")
	}

	// Filter within children (?filters-category=api -> only childA2)
	recFilter := env.get(childURL + "?filters-category=api")
	if !strings.Contains(recFilter.Body.String(), childA2.Title) || strings.Contains(recFilter.Body.String(), childA1.Title) {
		t.Fatalf("expected filter scoped to direct children (only childA2)")
	}

	// Export ?_export=1 exports ONLY direct children of rootA (not rootA/rootB/grandA1a)
	recExp := env.get(childURL + "?_export=1")
	expBody := recExp.Body.String()
	if recExp.Code != http.StatusOK || !strings.Contains(expBody, childA1.Title) || !strings.Contains(expBody, childA2.Title) {
		t.Fatalf("expected both direct children in export, got:\n%s", expBody)
	}
	if strings.Contains(expBody, rootB.Title) || strings.Contains(expBody, grandA1a.Title) {
		t.Fatalf("did not expect non-child nodes in children export:\n%s", expBody)
	}

	// Bulk action POST to childURL updates childA2 and redirects 303 back to childURL (not index!)
	postRes := env.postForm(childURL, url.Values{
		"list__row_select": {fmt.Sprint(childA2.ID)},
		"list_action":      {"deactivate"},
	})
	if postRes.Code != http.StatusSeeOther || postRes.Header().Get("Location") != childURL {
		t.Fatalf("children bulk POST = (%d, %q), want (303, %q)", postRes.Code, postRes.Header().Get("Location"), childURL)
	}
	if len(bulkAction.executed) != 1 || bulkAction.executed[0] != childA2.ID {
		t.Fatalf("expected bulk action on childA2 (%d), got %v", childA2.ID, bulkAction.executed)
	}
}

func TestTreeNodeChildrenListViewStringPKAndMutations(t *testing.T) {
	env := newTestTreeAdminEnvModels(
		t,
		"staff",
		"/staff",
		&testAdminUser{ID: 1, Username: "admin", LoggedIn: true, IsAdministrator: true},
		newTestPermTester(true),
		[]attrs.Definer{&AdminTreeSlugNode{}},
		[]admin.ModelConfigOrModel{
			treenode.TreeNodeModelOptions[*AdminTreeSlugNode]{
				ModelOptions: admin.ModelOptions[*AdminTreeSlugNode]{
					Model:        &AdminTreeSlugNode{},
					NameOverride: "slugnode",
					Label:        trans.S("Slug Node"),
					PluralLabel:  trans.S("Slug Nodes"),
				},
			},
		},
	)

	qs := treenode.NewTreeQuerySet(&AdminTreeSlugNode{}).WithContext(t.Context())
	docs := &AdminTreeSlugNode{Key: "docs", Title: "Documentation", Priority: 1}
	other := &AdminTreeSlugNode{Key: "other", Title: "Other", Priority: 2}
	api := &AdminTreeSlugNode{Key: "api-ref", Title: "API Reference", Priority: 1}
	authGuide := &AdminTreeSlugNode{Key: "auth-guide", Title: "Auth Guide", Priority: 2}
	if err := qs.AddRoots(docs, other); err != nil {
		t.Fatal(err)
	}
	if err := qs.AddChildren(docs, api); err != nil {
		t.Fatal(err)
	}
	if err := qs.AddChildren(api, authGuide); err != nil {
		t.Fatal(err)
	}

	// Verify children list & deep breadcrumbs with string PKs
	rec := env.get("/staff/apps/content/slugnode/api-ref/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Auth Guide") {
		t.Fatalf("GET string-PK children list -> %d: %s", rec.Code, rec.Body.String())
	}
	doc := env.parseHTML(rec)
	if !strings.Contains(doc.Find(".breadcrumbs").Text(), "Root Slug Nodes") ||
		!strings.Contains(doc.Find(".breadcrumbs").Text(), "Documentation") ||
		doc.Find(`.breadcrumbs a[href="/staff/apps/content/slugnode/docs/"]`).Length() == 0 {
		t.Fatalf("unexpected string-PK breadcrumbs: %q", doc.Find(".breadcrumbs").Text())
	}

	// Live tree mutation: move api-ref under other -> root list Numchild badges and children breadcrumbs update immediately
	if err := qs.MoveNode(api, other); err != nil {
		t.Fatal(err)
	}
	recRoot := env.get("/staff/apps/content/slugnode/")
	docRoot := env.parseHTML(recRoot)
	if docRoot.Find(`a.button[href="/staff/apps/content/slugnode/docs/"]`).Length() != 0 {
		t.Fatal("expected docs to have 0 children badge after move")
	}
	if docRoot.Find(`a.button[href="/staff/apps/content/slugnode/other/"]`).Length() != 1 {
		t.Fatal("expected other to have 1 child badge after move")
	}

	recMoved := env.get("/staff/apps/content/slugnode/api-ref/")
	docMoved := env.parseHTML(recMoved)
	if docMoved.Find(`.breadcrumbs a[href="/staff/apps/content/slugnode/other/"]`).Length() == 0 ||
		docMoved.Find(`.breadcrumbs a[href="/staff/apps/content/slugnode/docs/"]`).Length() != 0 {
		t.Fatalf("breadcrumbs did not update after MoveNode: %q", docMoved.Find(".breadcrumbs").Text())
	}
}

func TestTreeNodeAuthAndPermissionsMatrix(t *testing.T) {
	user := &testAdminUser{ID: 1, Username: "anon", LoggedIn: false, IsAdministrator: false}
	perms := newTestPermTester(false)

	env := newTestTreeAdminEnv(
		t,
		"staff",
		"/staff",
		user,
		perms,
		treenode.TreeNodeModelOptions[*AdminTreeSection]{
			ModelOptions: admin.ModelOptions[*AdminTreeSection]{
				Model:        &AdminTreeSection{},
				NameOverride: "section",
				Label:        trans.S("Section"),
				PluralLabel:  trans.S("Sections"),
			},
		},
	)

	rootA, rootB, _, _, _, _ := seedAdminTreeSample(t)

	// 1. Unauthenticated -> /staff/login/?_next=...
	for _, path := range []string{
		"/staff/apps/content/section/",
		fmt.Sprintf("/staff/apps/content/section/%d/", rootA.ID),
		"/staff/apps/content/section/menu/",
	} {
		rec := env.get(path)
		if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/staff/login/") {
			t.Fatalf("unauth GET %s: expected 302 -> /staff/login/, got %d -> %q", path, rec.Code, rec.Header().Get("Location"))
		}
	}

	// 2. Authenticated without staff:access_admin -> /staff/relogin/
	env.user = &testAdminUser{ID: 2, Username: "regular", LoggedIn: true, IsAdministrator: false}
	rec := env.get("/staff/apps/content/section/")
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/staff/relogin/") {
		t.Fatalf("no access_admin: expected 303 -> /staff/relogin/, got %d -> %q", rec.Code, rec.Header().Get("Location"))
	}

	// 3. With staff:access_admin but without staff:view_list -> lists relogin (303), menu forbidden (403)
	perms.Allowed["staff:access_admin"] = true
	for _, path := range []string{
		"/staff/apps/content/section/",
		fmt.Sprintf("/staff/apps/content/section/%d/", rootA.ID),
	} {
		rec = env.get(path)
		if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/staff/relogin/") {
			t.Fatalf("GET %s without view_list: expected 303 -> /staff/relogin/, got %d -> %q", path, rec.Code, rec.Header().Get("Location"))
		}
	}
	if recMenu := env.get("/staff/apps/content/section/menu/"); recMenu.Code != http.StatusForbidden {
		t.Fatalf("GET menu without view_list: expected 403, got %d", recMenu.Code)
	}

	// 4. With global view_list, per-object denial on rootA blocks rootA children view while allowing rootB
	perms.Allowed["staff:view_list"] = true
	perms.ObjectCheck = func(_ *http.Request, obj any, perm string) (bool, bool) {
		if sec, ok := obj.(*AdminTreeSection); ok && sec.ID == rootA.ID && perm == "staff:view_list" {
			return true, false
		}
		return false, false
	}

	if recA := env.get(fmt.Sprintf("/staff/apps/content/section/%d/", rootA.ID)); recA.Code != http.StatusSeeOther || !strings.HasPrefix(recA.Header().Get("Location"), "/staff/relogin/") {
		t.Fatalf("expected per-object denial on rootA -> 303 relogin, got %d -> %q", recA.Code, recA.Header().Get("Location"))
	}
	if recB := env.get(fmt.Sprintf("/staff/apps/content/section/%d/", rootB.ID)); recB.Code != http.StatusOK {
		t.Fatalf("expected allowed rootB children -> 200, got %d", recB.Code)
	}

	// 5. Unknown treenode_id -> 404 Not Found
	if recNF := env.get("/staff/apps/content/section/999999/"); recNF.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown node, got %d", recNF.Code)
	}
}
