package treenode

import (
	"context"
	"database/sql"
	"fmt"
	"html"
	"net/http"
	"strconv"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/chooser"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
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
		switch {
		case parentObj == nil && search == "":
			exprs = append(exprs, expr.Q("Depth", depth))

		case parentObj != nil && search != "":
			exprs = append(
				exprs,
				expr.And(
					expr.Q("Path__startswith", (*parentObj).TreeNodeObject().Path),
					expr.Q("Depth__gte", (*parentObj).TreeNodeObject().Depth),
				),
			)

		case parentObj != nil && search == "":
			exprs = append(
				exprs,
				expr.And(
					expr.Q("Path__startswith", (*parentObj).TreeNodeObject().Path),
					expr.Q("Depth", (*parentObj).TreeNodeObject().Depth+1),
				),
			)

		}

		qs := baseQs.Select("*")

		if len(exprs) > 1 {
			qs = qs.Filter(expr.Or(exprs...))
		} else if len(exprs) == 1 {
			qs = qs.Filter(exprs[0])
		}

		qs = qs.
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
			m.AddCSS(media.CSS(django.Static("treenode/css/chooser.css")))
			return m
		}
	} else {
		mediaFn := c.MediaFn
		c.MediaFn = func() media.Media {
			var m = media.NewMedia()
			m.AddCSS(media.CSS(
				django.Static("treenode/css/chooser.css"),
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

	if c.CreatePage != nil && c.CreatePage.CreateView != nil {
		c.CreatePage.CreateView = wrapTreeNodeChooserCreateView(c.CreatePage.CreateView)
	}

	return c
}

// wrapTreeNodeChooserCreateView handles ?parent=<id> in chooser create requests so child nodes save via parent.AddChild without altering root CreateView.
func wrapTreeNodeChooserCreateView[T TypedModel[T]](
	orig func(r *http.Request, d *chooser.ChooserDefinition[T]) *views.FormView[modelforms.ModelForm[T]],
) func(r *http.Request, d *chooser.ChooserDefinition[T]) *views.FormView[modelforms.ModelForm[T]] {
	return func(r *http.Request, d *chooser.ChooserDefinition[T]) *views.FormView[modelforms.ModelForm[T]] {
		fv := orig(r, d)
		if fv == nil {
			return nil
		}

		parentID := r.URL.Query().Get("parent")
		if parentID == "" {
			return fv
		}

		parent, err := NewTreeQuerySet(d.Model).WithContext(r.Context()).GetNodeByID(parentID)
		if err != nil {
			if errors.Is(err, errors.NoRows) ||
				errors.Is(err, sql.ErrNoRows) ||
				errors.Is(err, errors.ValueError) ||
				errors.Is(err, errors.FieldNull) ||
				errors.Is(err, strconv.ErrSyntax) {
				except.Fail(http.StatusNotFound, trans.T(r.Context(), "parent node %q not found", parentID))
				return nil
			}
			except.Fail(http.StatusInternalServerError, err)
			return nil
		}

		if adminSite := admin.AdminFromContext(r.Context()); adminSite != nil {
			if adminModel := adminSite.FindDefinition(d.Model); adminModel != nil {
				if !adminSite.CanModelURL(adminModel.GetObject(), URL_ADD_CHILD) {
					except.Fail(http.StatusForbidden, "Adding child nodes is not allowed for this model")
					return nil
				}
			}
			if !permissions.HasObjectPermission(r, parent, adminSite.Permission(admin.PERM_ADD)) {
				except.Fail(http.StatusForbidden, "User does not have permission to add under this parent")
				return nil
			}
		}

		origGetForm := fv.GetFormFn
		fv.GetFormFn = func(req *http.Request) modelforms.ModelForm[T] {
			form := origGetForm(req)
			if setter, ok := any(form).(modelforms.SaveInstanceSetter[T]); ok {
				setter.SetSaveInstance(func(ctx context.Context, instance T) error {
					return parent.AddChild(ctx, instance)
				})
			}
			return form
		}

		return fv
	}
}
