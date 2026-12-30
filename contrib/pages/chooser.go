package pages

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"

	"github.com/Nigel2392/go-django/contrib/admin/searches"
	chooser "github.com/Nigel2392/go-django/contrib/chooser"
	"github.com/Nigel2392/go-django/contrib/revisions"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/expr"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/views/list"
)

var ChooseAllPageNodes = chooser.ChooserDefinition[*PageNode]{
	Title: trans.S("Page Chooser"),
	Model: &PageNode{},
	MediaFn: func() media.Media {
		var m = media.NewMedia()
		m.AddCSS(media.CSS(django.Static("pages/admin/css/chooser.css")))
		return m
	},
	PreviewString: func(ctx context.Context, instance *PageNode) string {
		if !instance.IsPublished() {
			return html.EscapeString(instance.Title)
		}

		var _, site, err = SiteForRequest(ctx)
		if err != nil {
			return html.EscapeString(instance.Title)
		}

		if site.Root == nil || !strings.HasPrefix(instance.Path, site.Root.Path) {
			return html.EscapeString(instance.Title)
		}

		return fmt.Sprintf(
			"<a href=\"%s\" target=\"_blank\">%s</a>",
			URLPath(instance),
			html.EscapeString(instance.Title),
		)
	},
	ListPage: &chooser.ChooserListPage[*PageNode]{
		PerPage:  20,
		Template: "pages/chooser/list.tmpl",
		Fields: []string{
			"Title",
			"Slug",
			"ContentType",
			"CreatedAt",
			"UpdatedAt",
			// "ChooserChildren",
		},
		QuerySet: func(r *http.Request, model *PageNode) (*queries.QuerySet[*PageNode], error) {
			var parent = r.URL.Query().Get("parent")
			var depth int64 = 0
			var exprs = make([]expr.Expression, 0, 2)
			var parentObj *PageNode
			if parent != "" {
				var n, err = NewPageQuerySet().
					WithContext(r.Context()).
					Filter("PK", parent).
					Get()
				if err != nil {
					return nil, err
				}

				if r.URL.Query().Get("back") == "1" {
					if !n.Object.IsRoot() {
						n.Object, err = n.Object.Parent(r.Context())
						if err != nil {
							return nil, err
						}
					} else {
						parentObj = nil
						goto addDepthExpr
					}
				}

				exprs = append(
					exprs,
					expr.Q("PK", n.Object.PK),
				)

				depth = n.Object.Depth + 1
				parentObj = n.Object
			}

		addDepthExpr:
			var search = r.URL.Query().Get("search")
			if parentObj != nil {
				if search == "" {
					exprs = append(
						exprs,
						expr.And(
							expr.Q("Path__startswith", parentObj.Path),
							expr.Q("Depth", parentObj.Depth+1),
						),
					)
				} else {
					exprs = append(
						exprs,
						expr.And(
							expr.Q("Path__startswith", parentObj.Path),
							expr.Q("Depth__gte", parentObj.Depth),
						),
					)
				}
			} else {
				if search == "" {
					exprs = append(
						exprs,
						expr.Q("Depth", depth),
					)
				} else {
					exprs = append(
						exprs,
						expr.Q("Depth__gte", search),
					)
				}
			}

			var e expr.Expression
			if len(exprs) > 1 {
				e = expr.Or(exprs...)
			} else {
				e = exprs[0]
			}

			var qs = NewPageQuerySet().
				WithContext(r.Context()).
				Select("*").
				Filter(e).
				OrderBy("Depth").
				Annotate("IsParent", expr.Q("Depth", depth).Not(true)).
				Base()
			return qs, nil
		},
		NewList: func(req *http.Request, results []*PageNode, def *chooser.ChooserDefinition[*PageNode]) any {
			var parentNode *PageNode
			if len(results) > 0 && !attrs.IsZero(results[0].Annotations["IsParent"]) {
				parentNode = results[0]
				results = results[1:]
			}
			return &PageChooserList{
				WrappedModel: chooser.WrapModel(req.Context(), def, parentNode),
				Models:       chooser.WrapModels(req.Context(), def, results),
			}
		},
		SearchFields: []searches.SearchField{
			{
				Name:   "Title",
				Lookup: expr.LOOKUP_ICONTANS,
			},
			{
				Name:   "Slug",
				Lookup: expr.LOOKUP_ICONTANS,
			},
			{
				Name:   "UrlPath",
				Lookup: expr.LOOKUP_ICONTANS,
			},
			{
				Name:   "ContentType",
				Lookup: expr.LOOKUP_ICONTANS,
			},
		},
	},
}

var ChooseRootNodes = chooser.ChooserDefinition[*PageNode]{
	Title:         ChooseAllPageNodes.Title,
	Model:         ChooseAllPageNodes.Model,
	MediaFn:       ChooseAllPageNodes.MediaFn,
	PreviewString: ChooseAllPageNodes.PreviewString,
	ListPage: &chooser.ChooserListPage[*PageNode]{
		PerPage: ChooseAllPageNodes.ListPage.PerPage,
		Fields: []string{
			"Title",
			"Slug",
			"ContentType",
			"CreatedAt",
			"UpdatedAt",
		},
		QuerySet: func(r *http.Request, model *PageNode) (*queries.QuerySet[*PageNode], error) {
			return NewPageQuerySet().RootPages().Base(), nil
		},
		SearchFields: ChooseAllPageNodes.ListPage.SearchFields,
	},
}

var ChoosePageRevisions = chooser.ChooserDefinition[*revisions.Revision]{
	Model: &revisions.Revision{},
	Title: trans.S("Page Revisions"),
	ListPage: &chooser.ChooserListPage[*revisions.Revision]{
		PerPage: 20,
		Fields:  []string{"ID", "Model", "CreatedAt"},
		Labels: map[string]func(ctx context.Context) string{
			"ID":        trans.S("ID"),
			"Model":     trans.S("Model"),
			"CreatedAt": trans.S("Created At"),
		},
		QuerySet: func(r *http.Request, model *revisions.Revision) (*queries.QuerySet[*revisions.Revision], error) {
			var pks = r.URL.Query().Get("page-id")
			if pks == "" {
				return nil, fmt.Errorf("missing page-id parameter")
			}

			var pk, err = strconv.ParseInt(pks, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid page-id parameter: %w", err)
			}

			p, err := NewPageQuerySet().
				WithContext(r.Context()).
				Filter("PK", pk).
				Get()
			if err != nil {
				return nil, fmt.Errorf("failed to get page for revision chooser queryset: %w", err)
			}

			return revisions.NewRevisionQuerySet().
				WithContext(r.Context()).
				ForObjects(p.Object).
				Base(), nil

		},
		Columns: map[string]list.ListColumn[*revisions.Revision]{
			"Model": list.FuncColumn(
				trans.S("Model"),
				func(r *http.Request, defs attrs.Definitions, row *revisions.Revision) interface{} {
					var obj, err = row.AsObject(r.Context())
					if err != nil {
						logger.Errorf(r.Context(),

							"failed to get revision object: %v", err)
						return ""
					}
					return attrs.ToString(obj)
				},
			),
		},
	},
}
