package adminsite

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/shop/models/categories"
	"github.com/Nigel2392/go-django/contrib/treenode"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
)

var (
	_ admin.Model                                 = (*CategoryTreeModel)(nil)
	_ admin.ListableModel[*categories.Category]   = (*CategoryTreeModel)(nil)
	_ admin.CreateableModel                       = (*CategoryTreeModel)(nil)
	_ admin.EditableModel[*categories.Category]   = (*CategoryTreeModel)(nil)
	_ treenode.AddChildModel                      = (*CategoryTreeModel)(nil)
	_ treenode.MoveableModel                      = (*CategoryTreeModel)(nil)
	_ admin.DeleteableModel[*categories.Category] = (*CategoryTreeModel)(nil)
	_ admin.BulkDeleteableModel                   = (*CategoryTreeModel)(nil)

	_ admin.CreateView   = categoryAddChildView{}
	_ views.SetupView    = categoryAddChildView{}
	_ views.BindableView = categoryAddChildView{}
	_ views.MethodsView  = categoryAddChildView{}
	_ views.ErrorHandler = categoryAddChildView{}
)

var categoryFormPanels = []panels.Panel{
	panels.TitlePanel(
		panels.FieldPanel("Name"),
	).WithOutputFields("Slug"),
	panels.FieldPanel("Slug"),
}

var categoryEditPanels = []panels.Panel{
	panels.TitlePanel(
		panels.FieldPanel("Name"),
	).WithOutputFields("Slug"),
	panels.FieldPanel("Slug"),
	panels.FieldPanel("URLPath"),
}

// CategoryTreeAdmin configures the admin tree model admin for shop categories.
var CategoryTreeAdmin = treenode.TreeNodeModelOptions[*categories.Category]{
	Model:       &categories.Category{},
	Label:       trans.S("Category"),
	PluralLabel: trans.S("Categories"),
	Menu: admin.ModelMenuOptions{
		Label: trans.S("Categories"),
		Order: 100,
	},
	URLBuilders: []any{
		categories.CategoryChooser,
	},
	GetMenuTitle: func(ctx context.Context, model admin.Model, node *categories.Category, numChild int, isParent bool) string {
		if isParent {
			return trans.P(
				ctx,
				"%s %q (%d child)",
				"%s %q (%d children)",
				numChild,
				model.GetLabel(ctx),
				node.Name,
				numChild,
			)
		}
		return node.Name
	},
	List: treenode.TreeNodeListOptions[*categories.Category]{
		GetListTitle: func(ctx context.Context, model admin.Model, node *categories.Category, numChild int) string {
			if node == nil {
				return ""
			}

			return trans.P(
				ctx,
				"%s %q (%d child)",
				"%s %q (%d children)",
				numChild,
				model.GetLabel(ctx),
				node.Name,
				numChild,
			)
		},
		FieldsView: admin.FieldsView{
			Fields: []string{"Name", "Slug", "URLPath", "Children"},
		},
	},
	BindModel: func(_ *admin.Admin, _ admin.App, base *treenode.TreeNodeModel[*categories.Category]) (admin.Model, error) {
		return &CategoryTreeModel{TreeNodeModel: base}, nil
	},
}

// CategoryTreeModel wraps treenode.TreeNodeModel for shop categories with
// root creation, child creation, single deletion, and bulk deletion views.
type CategoryTreeModel struct {
	*treenode.TreeNodeModel[*categories.Category]
}

func (m *CategoryTreeModel) CreateView(adminSite *admin.Admin, model admin.Model) admin.CreateView {
	return admin.AdminCreateView[*categories.Category]{
		Admin:  adminSite,
		Model:  model.(admin.CreateableModel),
		Fields: []string{"Name", "Slug"},
		Panels: categoryFormPanels,
		SaveInstance: func(ctx context.Context, instance *categories.Category) error {
			return treenode.NewTreeQuerySet(&categories.Category{}).
				WithContext(ctx).
				AddRoot(instance)
		},
		ChangeContext: func(r *http.Request, _ *categories.Category, c ctx.Context) (ctx.Context, error) {
			if ps, ok := c.(interface{ SetPage(admin.PageOptions) }); ok {
				ps.SetPage(admin.PageOptions{
					TitleFn: trans.S("Add Root %s", model.GetLabel(r.Context())),
				})
			}
			return c, nil
		},
	}
}

func (m *CategoryTreeModel) AddChildView(adminSite *admin.Admin, model admin.Model) admin.CreateView {
	return categoryAddChildView{
		Admin: adminSite,
		Model: model.(admin.CreateableModel),
	}
}

func (m *CategoryTreeModel) MoveView(adminSite *admin.Admin, model admin.Model) admin.AdminView {
	return treenode.TreeNodeMoveView[*categories.Category]{
		BaseAdminView: admin.BaseAdminView[admin.Model]{
			Admin: adminSite,
			Model: model,
		},
		Chooser: categories.CategoryChooser,
	}
}

func (m *CategoryTreeModel) EditView(adminSite *admin.Admin, model admin.Model) admin.EditView {
	return admin.AdminEditView[*categories.Category]{
		Admin:  adminSite,
		Model:  model.(admin.EditableModel[*categories.Category]),
		Fields: []string{"Name", "Slug", "URLPath"},
		Panels: categoryEditPanels,
		SaveInstance: func(ctx context.Context, instance *categories.Category) error {
			return treenode.NewTreeQuerySet(&categories.Category{}).
				WithContext(ctx).
				UpdateNode(instance)
		},
		ChangeContext: func(req *http.Request, instance *categories.Category, c ctx.Context) (ctx.Context, error) {
			req, params, err := httputils.RequestParametersForModel(req, instance)
			if err != nil {
				return nil, err
			}

			if req.URL.Query().Get("_next") == "" {
				if backURL := categoryReturnURL(req, adminSite, model, instance, params); backURL != "" {
					c.Set("BackURL", backURL)
				}
			}

			if ps, ok := c.(interface{ SetPage(admin.PageOptions) }); ok {
				breadcrumbs, err := categoryBreadcrumbs(req, adminSite, model, instance, false)
				if err != nil {
					return nil, err
				}
				ps.SetPage(admin.PageOptions{
					TitleFn:     trans.S("Edit %s %q", model.GetLabel(req.Context()), instance.Name),
					BreadCrumbs: breadcrumbs,
				})
			}

			return c, nil
		},
		OnSuccess: func(w http.ResponseWriter, req *http.Request, savedInstance *categories.Category, _ *panels.PanelForm[modelforms.ModelForm[*categories.Category], *categories.Category]) bool {
			if req.FormValue("_next") != "" {
				return false
			}
			req, params, _ := httputils.RequestParametersForModel(req, savedInstance)
			redirectURL := categoryReturnURL(req, adminSite, model, savedInstance, params)
			if redirectURL == "" {
				return false
			}
			messages.Success(req,
				trans.T(req.Context(),
					"Successfully saved %s (%v)",
					attrs.ToString(savedInstance),
					attrs.PrimaryKey(req.Context(), savedInstance),
				),
			)
			http.Redirect(w, req, redirectURL, http.StatusSeeOther)
			return true
		},
	}
}

func categoryReturnURL(r *http.Request, adminSite *admin.Admin, model admin.Model, node *categories.Category, params httputils.RequestParameters) string {
	if node != nil && node.Depth > 0 && node.Path != "" {
		if parent, err := treenode.NewTreeQuerySet(&categories.Category{}).
			WithContext(r.Context()).
			ParentNode(node.Path, int(node.Depth)); err == nil && parent != nil {
			if childrenURL, impl, err := adminSite.ModelURL(model, treenode.URL_CHILDREN, parent.ID); impl && err == nil {
				return params.EncodeForURL(childrenURL)
			}
		}
	}
	if rootURL, impl, err := adminSite.ModelURL(model, admin.URL_INDEX); impl && err == nil {
		return params.EncodeForURL(rootURL)
	}
	return ""
}

func (m *CategoryTreeModel) DeleteView(adminSite *admin.Admin, model admin.Model) admin.DeleteView {
	return treenode.TreeNodeDeleteView[*categories.Category]{
		BaseAdminView: admin.BaseAdminView[admin.DeleteableModel[*categories.Category]]{
			Admin: adminSite,
			Model: model.(admin.DeleteableModel[*categories.Category]),
		},
	}
}

func (m *CategoryTreeModel) BulkDeleteView(adminSite *admin.Admin, model admin.Model) admin.BulkDeleteView {
	return treenode.TreeNodeBulkDeleteView[*categories.Category]{
		BaseAdminView: admin.BaseAdminView[admin.BulkDeleteableModel]{
			Admin: adminSite,
			Model: model.(admin.BulkDeleteableModel),
		},
	}
}

type categoryParentContextKey struct{}

type categoryAddChildView struct {
	admin.BaseAdminView[admin.CreateableModel]
}

func (v categoryAddChildView) ServeXXX(http.ResponseWriter, *http.Request) {}

func (v categoryAddChildView) Methods() []string {
	return []string{http.MethodGet, http.MethodPost}
}

func (v categoryAddChildView) resolveParent(r *http.Request) (*categories.Category, error) {
	parentID := mux.Vars(r).Get(treenode.TreeNodeIDVariableName)
	if parentID == "" {
		return nil, except.RaiseBadRequest(trans.T(r.Context(), "Parent category ID is required"))
	}

	parent, err := treenode.NewTreeQuerySet(&categories.Category{}).
		WithContext(r.Context()).
		GetNodeByID(parentID)
	if err != nil {
		if except.GetServerError(err) != nil {
			return nil, err
		}
		if errors.Is(err, errors.NoRows) ||
			errors.Is(err, sql.ErrNoRows) ||
			errors.Is(err, errors.ValueError) ||
			errors.Is(err, errors.FieldNull) ||
			errors.Is(err, strconv.ErrSyntax) {
			return nil, except.RaiseNotFound(trans.T(r.Context(), "Parent %s not found", v.Model.GetLabel(r.Context())))
		}
		return nil, fmt.Errorf("failed to get parent category: %w", err)
	}
	if parent == nil {
		return nil, except.RaiseNotFound(trans.T(r.Context(), "Parent %s not found", v.Model.GetLabel(r.Context())))
	}
	return parent, nil
}

func (v categoryAddChildView) Setup(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
	adminSite := v.Admin
	if adminSite == nil {
		adminSite = admin.AdminFromContext(r.Context())
	}
	if adminSite == nil || v.Model == nil {
		except.Fail(http.StatusInternalServerError, "Add child view is missing Admin or Model")
		return nil, nil
	}

	// Check model-level add permissions before resolving the parent category to prevent unauthorized enumeration.
	perms := v.Permissions
	if len(perms) == 0 {
		perms = []string{fmt.Sprintf("%s:add", adminSite.Name())}
	}

	if !permissions.HasObjectPermission(r, v.Model.GetObject(), perms...) {
		adminSite.Redirects.Login(w, r, r.URL.Path)
		return nil, nil
	}

	parent, err := v.resolveParent(r)
	if err != nil {
		v.HandleError(w, r, err, http.StatusInternalServerError)
		return nil, nil
	}

	if !permissions.HasObjectPermission(r, parent, perms...) {
		adminSite.Redirects.Login(w, r, r.URL.Path)
		return nil, nil
	}

	return w, r.WithContext(context.WithValue(r.Context(), categoryParentContextKey{}, parent))
}

func (v categoryAddChildView) Bind(_ http.ResponseWriter, r *http.Request) (views.View, error) {
	adminSite := v.Admin
	if adminSite == nil {
		adminSite = admin.AdminFromContext(r.Context())
	}
	if adminSite == nil || v.Model == nil {
		return nil, except.RaiseInternalServerError("Add child view is missing Admin or Model")
	}

	parent, ok := r.Context().Value(categoryParentContextKey{}).(*categories.Category)
	if !ok || parent == nil {
		var err error
		parent, err = v.resolveParent(r)
		if err != nil {
			return nil, err
		}
	}

	return admin.AdminCreateView[*categories.Category]{
		Admin:       adminSite,
		Model:       v.Model,
		Permissions: v.Permissions,
		Fields:      []string{"Name", "Slug"},
		Panels:      categoryFormPanels,
		SaveInstance: func(ctx context.Context, instance *categories.Category) error {
			return parent.AddChild(ctx, instance)
		},
		ChangeContext: func(req *http.Request, _ *categories.Category, c ctx.Context) (ctx.Context, error) {
			c.Set("parent_node", parent)
			if req.URL.Query().Get("_next") == "" {
				if childrenURL, impl, err := adminSite.ModelURL(v.Model, treenode.URL_CHILDREN, parent.ID); impl && err == nil {
					params, _ := httputils.RequestParametersFromContext(r.Context())
					c.Set("BackURL", params.EncodeForURL(childrenURL))
				}
			}

			if ps, ok := c.(interface{ SetPage(admin.PageOptions) }); ok {
				breadcrumbs, err := categoryBreadcrumbs(req, adminSite, v.Model, parent, true)
				if err != nil {
					return nil, err
				}

				ps.SetPage(admin.PageOptions{
					TitleFn:     trans.S("Add Child %s to %q", v.Model.GetLabel(req.Context()), parent.Name),
					BreadCrumbs: breadcrumbs,
				})
			}
			return c, nil
		},
		OnSuccess: func(w http.ResponseWriter, req *http.Request, savedInstance *categories.Category, _ *panels.PanelForm[modelforms.ModelForm[*categories.Category], *categories.Category]) bool {
			if req.FormValue("_next") != "" {
				return false
			}
			childrenURL, impl, err := adminSite.ModelURL(v.Model, treenode.URL_CHILDREN, parent.ID)
			if !impl || err != nil {
				return false
			}
			messages.Success(req,
				trans.T(req.Context(),
					"Successfully saved %s (%v)",
					attrs.ToString(savedInstance),
					attrs.PrimaryKey(req.Context(), savedInstance),
				),
			)
			http.Redirect(w, req, childrenURL, http.StatusSeeOther)
			return true
		},
	}, nil
}

func categoryBreadcrumbs(r *http.Request, adminSite *admin.Admin, model admin.Model, parent *categories.Category, urlForLast bool) ([]admin.BreadCrumb, error) {
	breadcrumbs := make([]admin.BreadCrumb, 0, parent.Depth+2)

	rootCrumb := admin.BreadCrumb{
		Title: trans.T(r.Context(), "Root %s", model.GetPluralLabel(r.Context())),
	}

	params, _ := httputils.RequestParametersFromContext(r.Context())
	if rootURL, impl, err := adminSite.ModelURL(model, admin.URL_INDEX); err == nil && impl {
		rootCrumb.URL = params.EncodeForURL(rootURL)
	}
	breadcrumbs = append(breadcrumbs, rootCrumb)

	if parent.Depth > 0 {
		ancestors, err := treenode.NewTreeQuerySet(&categories.Category{}).
			WithContext(r.Context()).
			GetAncestors(parent.Path, parent.Depth)
		if err != nil {
			return nil, err
		}

		slices.SortStableFunc(ancestors, func(a, b *categories.Category) int {
			if a.Depth < b.Depth {
				return -1
			}
			if a.Depth > b.Depth {
				return 1
			}
			return 0
		})

		for _, anc := range ancestors {
			ancURL, impl, err := adminSite.ModelURL(model, treenode.URL_CHILDREN, anc.ID)
			if err != nil || !impl {
				ancURL = ""
			}
			breadcrumbs = append(breadcrumbs, admin.BreadCrumb{
				Title: anc.Name,
				URL:   params.EncodeForURL(ancURL),
			})
		}
	}

	last := admin.BreadCrumb{
		Title: parent.Name,
	}
	if urlForLast && parent.ID != 0 {
		if nodeURL, impl, err := adminSite.ModelURL(model, treenode.URL_CHILDREN, parent.ID); err == nil && impl {
			last.URL = params.EncodeForURL(nodeURL)
		}
	}
	breadcrumbs = append(breadcrumbs, last)

	return breadcrumbs, nil
}
