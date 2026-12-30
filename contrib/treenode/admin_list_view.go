package treenode

import (
	"context"
	"fmt"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/filters"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/pagination"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/a-h/templ"
)

type TreeNodeListView[T Model] struct {
	BaseTreeNodeView[T]
}

func (v TreeNodeListView[T]) ViewForServe() views.View {
	v.SetupForModel()
	return v
}

func (v TreeNodeListView[T]) ServeXXX(w http.ResponseWriter, req *http.Request) {}

func (v TreeNodeListView[T]) Setup(w http.ResponseWriter, req *http.Request) (http.ResponseWriter, *http.Request) {
	viewPerm := v.Admin.Permission(admin.PERM_VIEW_LIST)

	if !permissions.HasObjectPermission(req, v.Model.GetObject(), viewPerm) {
		v.Admin.Redirects.Login(w, req, req.URL.Path)
		return nil, nil
	}

	if v.Admin.CanModelURL(v.Model.self(), admin.URL_EDIT) &&
		permissions.HasObjectPermission(req, v.Model.GetObject(), v.Admin.Permission(admin.PERM_EDIT)) {
		req = req.WithContext(list.SetAllowListEdit(req.Context(), true))
	}

	return w, req
}

func (v TreeNodeListView[T]) Bind(w http.ResponseWriter, req *http.Request) (http.ResponseWriter, *http.Request, views.View, error) {
	var (
		opts = v.Model.Options.List
	)

	req, _, err := httputils.RequestParametersForModel(req, v.Model.GetObject())
	if err != nil {
		logger.Errorf(req.Context(),

			"Failure during request parameter retrieval for model: %v", err)
		return nil, nil, v, except.Fail(
			http.StatusInternalServerError,
			trans.T(req.Context(), "Failure during request parameter retrieval for model"),
		)
	}

	currentURL := v.currentURL(req)
	// Preserve model request parameters (such as __loc) in row action _next links and bulk-action redirects.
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

	qs := v.getQuerySet(req)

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
			return v.mixinsForView(r, lv, nextURL, &list.ListExportMixin[T]{
				ChangeQuerySet: func(r *http.Request, qs *queries.QuerySet[T]) (*queries.QuerySet[T], error) {
					qs = qs.Scope(func(qs *queries.QuerySet[T], qsi *queries.QuerySetInternals) *queries.QuerySet[T] {
						var del int = -1
						for i, f := range qsi.Where {
							uw, ok := f.(interface{ Unwrap() []expr.Expression })
							if !ok {
								continue
							}

							unwrapped := uw.Unwrap()
							if len(unwrapped) != 1 {
								// this is NOT the root node filter (expr.Q("Depth", 0))
								continue
							}

							exp := unwrapped[0]
							named, ok := exp.(expr.NamedExpression)
							if !ok {
								continue
							}

							name := named.FieldName()
							if name == "Depth" {
								del = i
								break
							}
						}

						if del == -1 {
							return nil
						}

						where := make([]expr.ClauseExpression, 0, len(qsi.Where)-1)
						for i, e := range qsi.Where {
							if i == del {
								continue
							}
							where = append(where, e)
						}

						qsi.Where = where
						return qs
					})
					return qs, nil
				},
			})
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
			return v.titleFieldColumn(lc, "")
		},
		ChangeContextFn: func(r *http.Request, qs *queries.QuerySet[T], baseCtx ctx.Context) (ctx.Context, error) {
			var paginator = list.PaginatorFromContext[T](r.Context())
			var count, err = paginator.Count()
			if err != nil {
				return nil, err
			}

			buttons := v.headerButtons(r, count, baseCtx)

			if v.HeaderActionsEmbedders != nil {
				err = v.HeaderActionsEmbedders.Call(
					v.Model.GetObject(),
					req,
					v.Admin,
					v.Model,
					v.Model.GetObject(),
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

			var c = v.Admin.NewContext(r, baseCtx)
			c.SetPage(admin.PageOptions{
				TitleFn: func(ctx context.Context) string {
					if opts.GetListTitle != nil {
						var zero T
						var title = opts.GetListTitle(r.Context(), v.Model, zero, count)
						if title != "" {
							return title
						}
					}

					return trans.T(
						ctx, "Root %s (%d)",
						v.Model.GetPluralLabel(r.Context()),
						count,
					)
				},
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

			if filterForm != nil {
				c.Set("filter", filterForm)
			}

			return c, nil
		},
	}

	return w, req, view, nil
}

func (v TreeNodeListView[T]) getQuerySet(r *http.Request) *queries.QuerySet[T] {
	opts := v.Model.Options.List
	var qs *queries.QuerySet[T]
	if opts.GetQuerySet != nil {
		qs = opts.GetQuerySet(r, v.Admin, v.Model.self())
	} else {
		qs = NewTreeQuerySet(v.Model.modelObj()).
			WithContext(r.Context()).
			RootNodes().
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

func (v TreeNodeListView[T]) headerButtons(r *http.Request, count int, baseCtx ctx.Context) []templ.Component {
	var buttons []templ.Component

	if addURL, impl, err := v.Admin.ModelURL(v.Model.self(), admin.URL_ADD); impl && err == nil &&
		permissions.HasObjectPermission(r, v.Model.GetObject(), v.Admin.Permission(admin.PERM_ADD)) {
		newAddUrl := v.mutateURL(r, addURL)
		buttons = append(buttons, components.Link(components.ButtonConfig{
			Text: trans.S("Add Root %s", v.Model.GetLabel(r.Context())),
			Type: components.ClassTypeSecondary,
		}, func() string {
			return addNextURL(newAddUrl, r.URL.String())
		}))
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
