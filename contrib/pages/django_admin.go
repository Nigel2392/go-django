package pages

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"strings"

	"github.com/Nigel2392/go-django/contrib/admin/components/columns"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/panels"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views/list"
)

const (
	AdminPagesAppName   = "pages"
	AdminPagesModelPath = "PageNode"
)

var pageAdminAppOptions = admin.AppOptions{
	Name:           AdminPagesAppName,
	AppLabel:       trans.S("Pages"),
	AppDescription: trans.S("Manage pages in a hierarchical structure."),
	MediaFn: func() media.Media {
		var m = media.NewMedia()
		m.AddCSS(
			media.CSS(django.Static("pages/admin/css/index.css")),
		)
		m.AddJS(
			media.JS(django.Static("pages/admin/js/index.js")),
		)
		return m
	},
}

var pageAdminModelOptions = admin.LegacyModelOptions[attrs.Definer]{
	Name:           AdminPagesModelPath,
	Model:          &PageNode{},
	DisallowList:   true,
	DisallowCreate: true,
	DisallowEdit:   true,
	DisallowDelete: true,
	Labels: map[string]func(ctx context.Context) string{
		"ID":          trans.S("ID"),
		"Title":       trans.S("Title"),
		"Path":        trans.S("Tree Path"),
		"Depth":       trans.S("Tree Depth"),
		"Numchild":    trans.S("Number of Children"),
		"UrlPath":     trans.S("URL Path"),
		"Slug":        trans.S("Slug"),
		"StatusFlags": trans.S("Status Flags"),
		"PageID":      trans.S("Page ID"),
		"ContentType": trans.S("Content Type"),
		"CreatedAt":   trans.S("Created At"),
		"UpdatedAt":   trans.S("Updated At"),
	},
	ListView: admin.ListViewOptions[attrs.Definer]{
		ViewOptions: admin.ViewOptions{
			Fields: []string{
				"Title",
				"Slug",
				"ContentType",
				"CreatedAt",
				"UpdatedAt",
				"Children",
			},
		},
		Search: &searches.SearchOptions{
			Searchable: func(req *http.Request) bool {
				return permissions.HasPermission(req, "pages:list")
			},
			GetEditLink: func(req *http.Request, id any) string {
				return admin.AdminSite.Reverse("pages:edit", id)
			},
			ListFields: []string{
				"Title",
				"Slug",
				"ContentType",
				"CreatedAt",
				"UpdatedAt",
			},
			SearchQuerySet: func(req *http.Request, qs *queries.QuerySet[attrs.Definer], query string) *queries.QuerySet[attrs.Definer] {
				var pageQs = wrapPageQuerySet(queries.ChangeObjectsType[attrs.Definer, *PageNode](qs))
				return queries.ChangeObjectsType[*PageNode, attrs.Definer](pageQs.Search(query).Base())
			},
		},
		Columns: map[string]list.ListColumn[attrs.Definer]{
			"Children": list.ProcessableFieldColumn(
				func(ctx context.Context) string { return "" },
				"Numchild",
				func(r *http.Request, _ attrs.Definitions, row attrs.Definer, children int64) any {
					var node = row.(*PageNode)
					if node.Numchild > 0 {
						var url = admin.AdminSite.Reverse(
							"pages:list",
							node.PK,
						)

						return template.HTML(fmt.Sprintf(
							`<a href="%s" class="button secondary hollow">%s</a>`,
							url, trans.P(
								r.Context(), "%d child", "%d children",
								int(node.Numchild), node.Numchild,
							),
						))
					}
					return template.HTML("")
				},
			),
			//	"ChooserChildren": list.ProcessableFieldColumn(
			//		func(ctx context.Context) string { return "" },
			//		"Numchild",
			//		func(r *http.Request, _ attrs.Definitions, row attrs.Definer, children int64) any {
			//			var node = row.(*PageNode)
			//			if node.Numchild > 0 {
			//				var chooserURL = admin.AdminSite.Reverse(
			//					"pages:api:choosers:all:chooser:list",
			//				)
			//
			//				var q = make(url.Values)
			//				q.Set("parent", fmt.Sprintf("%d", node.PK))
			//
			//				return template.HTML(fmt.Sprintf(
			//					`<a href="%s" class="button secondary hollow chooser-list-link">%s</a>`,
			//					fmt.Sprintf("%s?%s", chooserURL, q.Encode()), trans.P(
			//						r.Context(), "%d child", "%d children",
			//						int(node.Numchild), node.Numchild,
			//					),
			//				))
			//			}
			//			return template.HTML("")
			//		},
			//	),
			"Live": list.BooleanColumnFunc(
				trans.S("Live"),
				func(r *http.Request, _ attrs.Definitions, row attrs.Definer) bool {
					var node = row.(*PageNode)
					return node.IsPublished()
				},
			),
			"UpdatedAt": columns.TimeSinceColumn[attrs.Definer](
				trans.S("Time since last update"),
				"UpdatedAt",
			),
			"ContentType": list.ProcessableFieldColumn(
				trans.S("Content Type"),
				"ContentType",
				func(r *http.Request, _ attrs.Definitions, row attrs.Definer, cType string) any {
					var ctype = DefinitionForType(cType)
					var typStr = trans.T(r.Context(), "Unknown")
					if ctype != nil {
						typStr = ctype.Label(r.Context())
					}

					return template.HTML(fmt.Sprintf(
						`<span class="badge">%s</span>`,
						typStr,
					))
				},
			),
			"UrlPath": list.ProcessableFieldColumn[attrs.Definer, string](
				trans.S("URL Path"),
				"UrlPath",
				func(r *http.Request, _ attrs.Definitions, row attrs.Definer, urlPath string) any {
					var node = row.(*PageNode)

					if !node.IsPublished() {
						return template.HTML(fmt.Sprintf(
							`<span class="badge warning">%s</span>`,
							node.UrlPath,
						))
					}

					var _, site, err = SiteForRequest(r)
					if err != nil {
						return template.HTML(fmt.Sprintf(
							`<span class="badge warning">%s</span>`,
							node.UrlPath,
						))
					}

					if site.Root == nil || !strings.HasPrefix(node.Path, site.Root.Path) {
						return template.HTML(fmt.Sprintf(
							`<span class="badge warning">%s</span>`,
							node.UrlPath,
						))
					}

					return template.HTML(fmt.Sprintf(
						`<a href="%s">%s</a>`,
						URLPath(node), node.UrlPath,
					))
				},
			),
		},
		PerPage: 16,
	},
	AddView: admin.FormViewOptions[attrs.Definer]{
		SaveInstance: saveInstanceFunc,
		Panels: []panels.Panel{
			panels.TitlePanel(
				panels.FieldPanel("Title"),
			),
			panels.RowPanel(
				panels.FieldPanel("Path"),
				panels.FieldPanel("Depth"),
			),
			panels.FieldPanel("PageID"),
			panels.FieldPanel("Numchild"),
			panels.FieldPanel("UrlPath"),
			panels.FieldPanel("Slug"),
			panels.FieldPanel("StatusFlags"),
		},
		// Change form interaction
	},
	EditView: admin.FormViewOptions[attrs.Definer]{
		SaveInstance: saveInstanceFunc,
		// Change form interaction
		Panels: []panels.Panel{
			panels.TitlePanel(
				panels.FieldPanel("Title"),
			),
			panels.RowPanel(
				panels.FieldPanel("Path"),
				panels.FieldPanel("Depth"),
			),
			panels.FieldPanel("PageID"),
			panels.FieldPanel("Numchild"),
			panels.FieldPanel("UrlPath"),
			panels.FieldPanel("Slug"),
			panels.FieldPanel("StatusFlags"),
			panels.FieldPanel("CreatedAt"),
			panels.FieldPanel("UpdatedAt"),
		},
	},
}

func saveInstanceFunc(ctx context.Context, d attrs.Definer) error {
	var n = d.(*PageNode)
	var err error
	var qs = NewPageQuerySet().WithContext(ctx)
	if n.PK == 0 {
		_, err = qs.ExplicitSave().Create(n)
	} else {
		err = qs.UpdateNode(n)
	}

	if err != nil {
		return err
	}

	//django.Task("[TRANSACTION] Fixing tree structure upon manual page node save", func(app *django.Application) error {
	//	return FixTree(pageApp.QuerySet(), ctx)
	//})

	return nil
}

// Fixtree fixes the tree structure of the page nodes.
//
// It scans for errors in the tree structure in the database and fixes them.
func FixTree(ctx context.Context) error {
	var qs = NewPageQuerySet().WithContext(ctx)
	var transaction, err = qs.GetOrCreateTransaction()
	if err != nil {
		return errors.Wrap(err, "failed to start transaction")
	}
	defer transaction.Rollback(ctx)

	allNodesCount, err := qs.Count()
	if err != nil {
		return errors.Wrap(err, "failed to count nodes")
	}

	if allNodesCount == 0 {
		return transaction.Rollback(ctx)
	}

	allNodes, err := qs.
		Offset(0).
		Limit(int(allNodesCount)).
		AllNodes()
	if err != nil {
		return errors.Wrap(err, "failed to get all nodes")
	}

	// This will temporarily prefix all paths with a ~ to avoid unique constraint issues
	// when fixing the tree structure.
	// No path should start with ~ so this is safe.
	// We queried all nodes before this so we have the original paths in memory.
	_, err = qs.Base().BulkUpdate(expr.As(
		"Path",
		expr.CONCAT(expr.V("~"), expr.Field("Path")),
	))
	if err != nil {
		return errors.Wrap(err, "failed to prefix paths")
	}

	var tree = NewNodeTree(allNodes)
	var changed = tree.FixTree()
	if len(changed) == 0 {
		return errors.NoChanges.Wrapf(
			"no changes found in tree structure for %d nodes",
			allNodesCount,
		)
	}

	_, err = qs.
		Base().
		ExplicitSave().
		Select("Path", "Depth", "Numchild", "UrlPath").
		BulkUpdate(allNodes)
	if err != nil {
		return errors.Wrap(err, "failed to update nodes")
	}

	return transaction.Commit(ctx)
}
