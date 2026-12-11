package treenode

import (
	"context"
	"fmt"
	"html"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/chooser"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/expr"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/forms/media"
)

type TreeNodeChooserList[T attrs.Definer] struct {
	*chooser.WrappedModel[T]
	Models []*chooser.WrappedModel[T]
}

type TreeNodeChooserDefinition[T attrs.Definer] struct{}

func _DefaultTreeNodeChooserQuerySet[T Model](r *http.Request, model T) (*queries.QuerySet[T], error) {
	return queries.GetQuerySet(model), nil
}

func TreeNodeChooserQuerySet[T TypedModel[T]](getQs ...func(r *http.Request, model T) (*queries.QuerySet[T], error)) func(r *http.Request, model T) (*queries.QuerySet[T], error) {
	var getQuerySet func(r *http.Request, model T) (*queries.QuerySet[T], error)
	if len(getQs) > 0 && getQs[0] != nil {
		getQuerySet = getQs[0]
	} else {
		getQuerySet = _DefaultTreeNodeChooserQuerySet[T]
	}

	return func(r *http.Request, model T) (*queries.QuerySet[T], error) {
		var parent = r.URL.Query().Get("parent")
		var depth int64 = 0
		var exprs = make([]expr.Expression, 0, 2)
		var parentObj *T
		var meta = attrs.GetModelMeta(model)
		var primaryField = meta.Primary()
		var baseQs, err = getQuerySet(r, model)
		if err != nil {
			return nil, err
		}

		baseQs = baseQs.WithContext(r.Context())

		if parent != "" {
			var n, err = baseQs.Filter(primaryField.Name(), parent).Get()
			if err != nil {
				return nil, err
			}

			if r.URL.Query().Get("back") == "1" {
				if !n.Object.TreeNodeObject().IsRoot() {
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
				expr.Q(primaryField.Name(), n.Object),
			)

			depth = n.Object.TreeNodeObject().Depth + 1
			parentObj = &n.Object
		}

	addDepthExpr:
		var search = r.URL.Query().Get("search")
		if parentObj != nil {
			if search == "" {
				exprs = append(
					exprs,
					expr.And(
						expr.Q("Path__startswith", (*parentObj).TreeNodeObject().Path),
						expr.Q("Depth", (*parentObj).TreeNodeObject().Depth+1),
					),
				)
			} else {
				exprs = append(
					exprs,
					expr.And(
						expr.Q("Path__startswith", (*parentObj).TreeNodeObject().Path),
						expr.Q("Depth__gte", (*parentObj).TreeNodeObject().Depth),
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

		var qs = baseQs.
			Select("*").
			Filter(e).
			OrderBy("Depth").
			Annotate("IsParent", expr.Q("Depth", depth).Not(true))
		return qs, nil
	}
}

func TreeNodeChooser[T TypedModel[T]](c *chooser.ChooserDefinition[T]) *chooser.ChooserDefinition[T] {

	if c.ListPage == nil {
		panic(fmt.Sprintf("list page must be defined for chooser of %T", c.Model))
	}

	if c.PreviewString == nil {
		c.PreviewString = func(ctx context.Context, instance T) string {
			return html.EscapeString(attrs.ToString(instance))
		}
	}

	if c.MediaFn == nil {
		c.MediaFn = func() media.Media {
			var m = media.NewMedia()
			m.AddCSS(media.CSS(django.Static("treenode/admin/css/chooser.css")))
			return m
		}
	} else {
		mediaFn := c.MediaFn
		c.MediaFn = func() media.Media {
			var m = media.NewMedia()
			m.AddCSS(media.CSS(
				django.Static("treenode/admin/css/chooser.css"),
			))

			other := mediaFn()
			if other != nil {
				return m.Merge(other)
			}

			return m
		}
	}

	if c.ListPage.NewList == nil {
		c.ListPage.NewList = func(req *http.Request, results []T, def *chooser.ChooserDefinition[T]) any {
			var parentNode T
			if len(results) > 0 && !attrs.IsZero(results[0].TreeNodeObject().Annotations["IsParent"]) {
				parentNode = results[0]
				results = results[1:]
			}

			return &TreeNodeChooserList[T]{
				WrappedModel: chooser.WrapModel(req.Context(), def, parentNode),
				Models:       chooser.WrapModels(req.Context(), def, results),
			}
		}
	}

	if c.ListPage.Template == "" {
		c.ListPage.Template = "treenode/chooser/list.tmpl"
	}

	if c.ListPage.QuerySet == nil {
		c.ListPage.QuerySet = TreeNodeChooserQuerySet[T]()
	} else {
		c.ListPage.QuerySet = TreeNodeChooserQuerySet[T]()
	}

	return c
}
