package treenode

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/filters"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/pagination"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/mux/v2"
	"github.com/a-h/templ"
)

const CHILDREN_FIELDNAME = "Children"

type treeParentContextKey struct{}

func contextWithTreeParent[T Model](c context.Context, parent T) context.Context {
	return context.WithValue(c, treeParentContextKey{}, parent)
}

func treeParentFromContext[T Model](c context.Context) (T, bool) {
	p, ok := c.Value(treeParentContextKey{}).(T)
	return p, ok
}

type TreeNodeChildrenListView[T Model] struct {
	BaseTreeNodeView[T]
}

func (v TreeNodeChildrenListView[T]) ViewForServe() views.View {
	v.SetupForModel()
	return v
}

func (v TreeNodeChildrenListView[T]) ServeXXX(w http.ResponseWriter, req *http.Request) {}

func (v TreeNodeChildrenListView[T]) Setup(w http.ResponseWriter, req *http.Request) (http.ResponseWriter, *http.Request) {
	viewPerm := v.Admin.Permission(admin.PERM_VIEW_LIST)

	// Enforce model-level view_list permission before resolving the parent node to prevent unauthorized enumeration.
	if !permissions.HasObjectPermission(req, v.Model.GetObject(), viewPerm) {
		v.Admin.Redirects.Login(w, req, req.URL.Path)
		return nil, nil
	}

	parent, ok := v.resolveParent(w, req)
	if !ok {
		return nil, nil
	}

	if !permissions.HasObjectPermission(req, parent, viewPerm) {
		v.Admin.Redirects.Login(w, req, req.URL.Path)
		return nil, nil
	}

	req = req.WithContext(contextWithTreeParent(req.Context(), parent))

	if v.Admin.CanModelURL(v.Model.self(), admin.URL_EDIT) &&
		permissions.HasObjectPermission(req, v.Model.GetObject(), v.Admin.Permission(admin.PERM_EDIT)) {
		req = req.WithContext(list.SetAllowListEdit(req.Context(), true))
	}

	return w, req
}

func (v TreeNodeChildrenListView[T]) currentURL(req *http.Request, parent T) string {
	u, impl, err := v.Admin.ModelURL(v.Model.self(), URL_CHILDREN, parent.TreeNodeObject().ID())
	if impl && err == nil {
		return u
	}
	return req.URL.Path
}

func (v TreeNodeChildrenListView[T]) resolveParent(_ http.ResponseWriter, req *http.Request) (T, bool) {
	var zero T
	id := mux.Vars(req).Get(TreeNodeIDVariableName)
	if id == "" {
		except.Fail(http.StatusNotFound, trans.T(req.Context(), "node id is required"))
		return zero, false
	}

	parent, err := NewTreeQuerySet(v.Model.modelObj()).WithContext(req.Context()).GetNodeByID(id)
	if err != nil {
		except.Fail(http.StatusNotFound, trans.T(req.Context(), "node %q not found", id))
		return zero, false
	}

	return parent, true
}

func (v TreeNodeChildrenListView[T]) Bind(w http.ResponseWriter, req *http.Request) (http.ResponseWriter, *http.Request, views.View, error) {
	var opts = v.Model.Options.List
	var parent, hasPar = treeParentFromContext[T](req.Context())
	if !hasPar {
		var ok bool
		parent, ok = v.resolveParent(w, req)
		if !ok {
			return nil, nil, nil, except.RaiseNotFound("node not found")
		}
	}

	req, _, err := httputils.RequestParametersForModel(req, parent)
	if err != nil {
		logger.Errorf(req.Context(),

			"Failure during request parameter retrieval for model parent: %v", err)
		return nil, nil, nil, except.Fail(
			http.StatusInternalServerError,
			trans.T(req.Context(), "Failure during request parameter retrieval for model parent"),
		)
	}

	currentURL := v.currentURL(req, parent)
	// Preserve model request parameters (such as __loc) in row action _next links, title links, and bulk-action redirects.
	nextURL := v.mutateURL(req, currentURL)
	listCols, sortBuilder, err := v.getListColumns(req, nextURL)
	if err != nil {
		logger.Errorf(req.Context(),

			"Failed to retrieve treenode list columns: %v", err)
		return nil, nil, nil, except.Fail(
			http.StatusInternalServerError,
			trans.T(req.Context(), "Failed to retrieve list columns"),
		)
	}

	qs := v.getQuerySet(req, parent)

	var filterForm *filters.Filters[T]
	if len(opts.Filters) > 0 {
		filterForm = filters.NewFilters[T](req.Context(), "filters")
		for _, f := range opts.Filters {
			filterForm.Add(f)
		}

		qs, err = filterForm.Filter(req, req.URL.Query(), qs)
		if err != nil {
			return nil, nil, nil, errors.Wrapf(err, "%T.Bind/Filters", v)
		}
	}

	qs = sortBuilder.Sort(qs, req.URL.Query()["sort"])

	var amount = opts.PerPage
	if amount == 0 {
		amount = 25
	}

	var parentNode T
	var hasParentNode bool
	if !parent.TreeNodeObject().IsRoot() {
		tn := parent.TreeNodeObject()
		pn, err := NewTreeQuerySet(v.Model.modelObj()).WithContext(req.Context()).ParentNode(tn.Path, int(tn.Depth))
		if err == nil {
			parentNode = pn
			hasParentNode = true
		}
	}

	var view = &list.View[T]{
		Model:           v.Model.modelObj(),
		ListColumns:     listCols,
		DefaultAmount:   int(amount),
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: v.Admin.Name(),
		TemplateName:    "admin/views/models/list.tmpl",
		AmountParam:     "amount",
		PageParam:       "page",
		Mixins: func(r *http.Request, lv *list.View[T]) []views.View {
			return v.mixinsForView(r, lv, nextURL)
		},
		QuerySet: func(r *http.Request) *queries.QuerySet[T] {
			return qs
		},
		List: func(r *http.Request, po pagination.PageObject[T], lc []list.ListColumn[T], c ctx.Context) (list.StringRenderer, error) {
			if opts.GetList != nil {
				return opts.GetList(r, v.Admin, v.Model.self(), po.Results())
			}
			return nil, nil
		},
		TitleFieldColumn: func(lc list.ListColumn[T]) list.ListColumn[T] {
			return v.titleFieldColumn(lc, nextURL)
		},
		ChangeContextFn: func(r *http.Request, qs *queries.QuerySet[T], baseCtx ctx.Context) (ctx.Context, error) {
			var paginator = list.PaginatorFromContext[T](r.Context())
			var count, err = paginator.Count()
			if err != nil {
				return nil, err
			}

			buttons := v.headerButtons(r, parent, count, baseCtx)

			if v.HeaderActionsEmbedders != nil {
				err = v.HeaderActionsEmbedders.Call(
					parent,
					req,
					v.Admin,
					v.Model,
					parent,
					&buttons,
				)

				if err != nil {
					logger.Errorf(r.Context(),

						"failed to call header actions embedders: %v", err)
					except.Fail(
						http.StatusInternalServerError,
						trans.T(req.Context(), "Failed to call header actions embedders"),
					)
					return baseCtx, nil
				}
			}

			var actions = make([]admin.Action, 0)
			if currentURL != "" && permissions.HasObjectPermission(r, v.Model.GetObject(), v.Admin.Permission(admin.PERM_EXPORT)) {
				query := r.URL.Query()
				query.Set("_export", "1")
				actions = append(actions, admin.Action{
					Icon:  "icon-download",
					Title: trans.T(r.Context(), "Export %s", v.Model.GetPluralLabel(r.Context())),
					URL:   fmt.Sprintf("%s?%s", currentURL, query.Encode()),
				})
			}

			breadCrumbs, err := v.nodeBreadcrumbs(r, parent, false)
			if err != nil {
				return nil, err
			}

			var c = v.Admin.NewContext(r, baseCtx)
			c.SetPage(admin.PageOptions{
				TitleFn: func(ctx context.Context) string {
					if opts.GetListTitle != nil {
						var title = opts.GetListTitle(r.Context(), v.Model, parent, count)
						if title != "" {
							return title
						}
					}

					return trans.P(
						ctx,
						"%s %q (%d child)",
						"%s %q (%d children)",
						count,
						v.Model.GetLabel(r.Context()),
						attrs.ToString(parent),
						count,
					)
				},
				BreadCrumbs:   breadCrumbs,
				HeaderActions: buttons,
				Actions:       actions,
				SidePanels: &menu.SidePanels{
					Panels: []menu.SidePanel{
						admin.SidePanelFilters(
							r, filterForm, list.PageFromContext[T](r.Context()), func(p *menu.BaseSidePanel, r *http.Request) bool {
								return len(opts.Filters) == 0
							},
						),
					},
				},
			})

			c.Set("app", v.Model.App())
			c.Set("model", v.Model.self())
			c.Set("actions", actions)
			if nextURL != "" {
				c.Set("form_action", nextURL)
			}

			var boundBulkActions = admin.BulkActionsFromContext[T](r.Context())
			if boundBulkActions != nil && len(boundBulkActions.Actions) > 0 {
				c.Set("bulk_actions", boundBulkActions.Actions)
			}

			c.Set("node", parent)
			c.Set("model_name", v.Model.GetLabel(r.Context()))
			if hasParentNode {
				c.Set("parent_node", parentNode)
			}

			if filterForm != nil {
				c.Set("filter", filterForm)
			}

			return c, nil
		},
	}

	return w, req, view, nil
}

func (v TreeNodeChildrenListView[T]) getQuerySet(r *http.Request, parent T) *queries.QuerySet[T] {
	opts := v.Model.Options.List
	var qs *queries.QuerySet[T]
	if opts.GetChildrenQuerySet != nil {
		qs = opts.GetChildrenQuerySet(r, v.Admin, v.Model.self(), parent)
	} else {
		qs = NewTreeQuerySet(v.Model.modelObj()).
			WithContext(r.Context()).
			ChildrenOf(parent).
			Base()
	}

	if len(opts.Prefetch.SelectRelated) > 0 {
		qs = qs.SelectRelated(opts.Prefetch.SelectRelated...)
	}
	if len(opts.Prefetch.PrefetchRelated) > 0 {
		qs = qs.Preload(opts.Prefetch.PrefetchRelated...)
	}

	if len(opts.Ordering) > 0 {
		qs = qs.OrderBy(opts.Ordering...)
	} else {
		qs = qs.OrderBy("Path")
	}

	return qs
}

func (v TreeNodeChildrenListView[T]) headerButtons(r *http.Request, parent T, count int, baseCtx ctx.Context) []templ.Component {
	var buttons []templ.Component

	if nodeActions := v.nodeHeaderActions(r, parent); len(nodeActions) > 0 {
		buttons = append(buttons, &menu.Actions{
			Request:   r,
			ClassName: "page-actions lg",
			Actions:   nodeActions,
		})
	}

	boundBulkActions := admin.BulkActionsFromContext[T](r.Context())
	if count > 0 && boundBulkActions != nil &&
		baseCtx.Get("view_list_form") != nil &&
		v.Admin.CanModelURL(v.Model.self(), admin.URL_EDIT) &&
		permissions.HasObjectPermission(r, v.Model.GetObject(), v.Admin.Permission(admin.PERM_EDIT)) {
		buttons = append(buttons, admin.BulkActionButton(
			trans.S("Change"),
			components.ClassTypeWarning|components.ClassTypeHollow,
			"",
			len(boundBulkActions.Actions) > 0,
		))
	}

	if count > 0 && boundBulkActions != nil && len(boundBulkActions.Actions) > 0 {
		for _, action := range boundBulkActions.BulkActions.BulkActions {
			if !action.HasPermission(r, v.Model.self()) {
				continue
			}
			buttons = append(buttons, action.Button())
		}
	}

	return buttons
}

func (v TreeNodeChildrenListView[T]) nodeBreadcrumbs(r *http.Request, node T, urlForLast bool) ([]admin.BreadCrumb, error) {
	return NodeBreadcrumbs(r, v.Admin, v.Model, node, urlForLast)
}

// NodeBreadcrumbs builds admin breadcrumbs from the root list through node's ancestors to node.
func NodeBreadcrumbs[T Model](r *http.Request, adminSite *admin.Admin, model admin.Model, node T, urlForLast bool) ([]admin.BreadCrumb, error) {
	tn := node.TreeNodeObject()
	breadcrumbs := make([]admin.BreadCrumb, 0, tn.Depth+2)

	encodeURL := func(u string) string {
		if u == "" {
			return ""
		}
		if params, ok := httputils.RequestParametersFromContext(r.Context()); ok {
			return params.EncodeForURL(u)
		}
		return u
	}

	rootCrumb := admin.BreadCrumb{
		Title: trans.T(r.Context(), "Root %s", model.GetPluralLabel(r.Context())),
	}
	if rootURL, impl, err := adminSite.ModelURL(model, admin.URL_INDEX); err == nil && impl {
		rootCrumb.URL = encodeURL(rootURL)
	}
	breadcrumbs = append(breadcrumbs, rootCrumb)

	var getMenuTitle func(context.Context, admin.Model, T, int, bool) string
	if tm, ok := model.(*TreeNodeModel[T]); ok {
		getMenuTitle = tm.Options.GetMenuTitle
	}
	nodeTitle := func(anc T) string {
		if getMenuTitle != nil {
			n := anc.TreeNodeObject()
			return getMenuTitle(r.Context(), model, anc, int(n.Numchild), false)
		}
		return attrs.ToString(anc)
	}

	if tn.Depth > 0 {
		ancestors, err := NewTreeQuerySet(model.GetObject().(T)).
			WithContext(r.Context()).
			GetAncestors(tn.Path, tn.Depth)
		if err != nil {
			return nil, err
		}

		slices.SortStableFunc(ancestors, func(a, b T) int {
			da := a.TreeNodeObject().Depth
			db := b.TreeNodeObject().Depth
			if da < db {
				return -1
			}
			if da > db {
				return 1
			}
			return 0
		})

		for _, anc := range ancestors {
			ancURL, impl, err := adminSite.ModelURL(model, URL_CHILDREN, anc.TreeNodeObject().ID())
			if err != nil || !impl {
				ancURL = ""
			}
			breadcrumbs = append(breadcrumbs, admin.BreadCrumb{
				Title: nodeTitle(anc),
				URL:   encodeURL(ancURL),
			})
		}
	}

	last := admin.BreadCrumb{
		Title: nodeTitle(node),
	}
	if urlForLast && !attrs.IsZero(tn.ID()) {
		if nodeURL, impl, err := adminSite.ModelURL(model, URL_CHILDREN, tn.ID()); err == nil && impl {
			last.URL = encodeURL(nodeURL)
		}
	}
	breadcrumbs = append(breadcrumbs, last)

	return breadcrumbs, nil
}
