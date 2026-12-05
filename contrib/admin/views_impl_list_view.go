package admin

import (
	"fmt"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/columns"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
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
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/a-h/templ"
)

var _ views.ControlledView

type AdminListView[T attrs.Definer] struct {
	BaseAdminView[ListableModel[T]]
	FieldsView

	// PerPage is the number of items to show per page.
	//
	// This is used for pagination in the list view.
	PerPage uint64

	// BulkActions is a list of actions that can be performed in bulk.
	BulkActions []BulkAction[T]

	// GetQuerySet is a function that returns a queries.QuerySet to use for the list view.
	GetQuerySet func(r *http.Request, adminSite *Admin, model Model) *queries.QuerySet[T]

	// Ordering for the queryset
	Ordering []string

	// Prefetch is used to define the prefetching options for the list view.
	Prefetch searches.Prefetch

	// Columns are used to define the columns in the list view.
	//
	// This allows for custom rendering logic of the columns in the list view.
	Columns map[string]list.ListColumn[T]

	// Format is a map of field name to a function that formats the field value.
	//
	// I.E. map[string]func(v any) any{"Name": func(v any) any { return strings.ToUpper(v.(string)) }}
	// would uppercase the value of the "Name" field in the list view.
	Format map[string]func(v any) any

	// Filters are filters that can be used to filter the results of the ListView
	Filters []filters.FilterSpec[T]

	// GetHandler overrides the entire list view after permission checks succeed.
	GetHandler func(r *http.Request) views.View

	// GetList returns a new StringRenderer which can render the results of the list view.
	GetList func(r *http.Request, adminSite *Admin, model Model, results []T) (list.StringRenderer, error)
}

func (v AdminListView[T]) ServeXXX(w http.ResponseWriter, req *http.Request) {}

func (v AdminListView[T]) Setup(w http.ResponseWriter, req *http.Request) (http.ResponseWriter, *http.Request) {
	if !permissions.HasObjectPermission(req, v.Model.GetObject(), fmt.Sprintf("%s:view_list", v.Admin.name)) {
		v.Admin.Redirects.Login(w, req, req.URL.Path)
		return nil, nil
	}

	if v.Admin.CanModelURL(v.Model.GetObject(), URL_EDIT) &&
		permissions.HasObjectPermission(req, v.Model.GetObject(), fmt.Sprintf("%s:edit", v.Admin.name)) {
		req = req.WithContext(list.SetAllowListEdit(req.Context(), true))
	}

	return w, req
}

func (v AdminListView[T]) Bind(w http.ResponseWriter, req *http.Request) (views.View, error) {
	if v.GetHandler != nil {
		return v.GetHandler(req), nil
	}

	var listCols, err = v.GetListColumns(req, v.Model)
	if err != nil {
		logger.Errorf("Failed to retrieve listcolumns: %v", err)
		return nil, except.Fail(
			http.StatusInternalServerError,
			trans.T(req.Context(), "Failed to retrieve list columns"),
		)
	}

	var sortBuilder = columns.NewSortableColumnBuilder(v.Model.GetObject().(T))
	for i, col := range listCols {
		listCols[i] = sortBuilder.AddColumn(col)
	}

	var qs = v.getQuerySet(req)

	var filterForm *filters.Filters[T]
	if len(v.Filters) > 0 {
		filterForm = filters.NewFilters[T](req.Context(), "filters")
		for _, f := range v.Filters {
			filterForm.Add(f)
		}

		var err error
		qs, err = filterForm.Filter(req, req.URL.Query(), qs)
		if err != nil {
			return nil, errors.Wrapf(err, "%T.Bind/Filters", v)
		}
	}

	qs = sortBuilder.Sort(qs, req.URL.Query()["sort"])

	indexUrl, indexUrlImpl, err := v.Admin.ModelURL(v.Model.GetObject(), URL_INDEX)
	indexUrlImpl = indexUrlImpl && err == nil

	var amount = v.PerPage
	if amount == 0 {
		amount = 25
	}

	var view = &list.View[T]{
		Model:           v.Model.GetObject().(T),
		ListColumns:     listCols,
		DefaultAmount:   int(amount),
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: v.Admin.name,
		TemplateName:    "admin/views/models/list.tmpl",
		AmountParam:     "amount",
		PageParam:       "page",
		Mixins: func(r *http.Request, lv *list.View[T]) []views.View {
			var bulkActions = make([]views.View, 0)
			if len(v.BulkActions) > 0 {
				bulkActions = append(bulkActions, &BulkActionsMixin[T]{
					Admin:       v.Admin,
					BulkActions: v.BulkActions,
					Model:       v.Model,
				})
			}

			if indexUrlImpl && permissions.HasObjectPermission(r, v.Model.GetObject(), fmt.Sprintf("%s:export", v.Admin.name)) {
				bulkActions = append(bulkActions, &list.ListExportMixin[T]{
					Model:  v.Model.GetObject().(T),
					Export: list.ExportText[T],
				})
			}

			return bulkActions
		},
		QuerySet: func(r *http.Request) *queries.QuerySet[T] {
			return qs
		},
		List: func(r *http.Request, po pagination.PageObject[T], lc []list.ListColumn[T], ctx ctx.Context) (list.StringRenderer, error) {
			if v.GetList != nil {
				return v.GetList(r, v.Admin, v.Model, po.Results())
			}
			return nil, nil
		},
		TitleFieldColumn: v.listTitle,
		ChangeContextFn: func(r *http.Request, qs *queries.QuerySet[T], ctx ctx.Context) (ctx.Context, error) {
			var paginator = list.PaginatorFromContext[T](r.Context())
			var count, err = paginator.Count()
			if err != nil {
				return nil, err
			}

			var buttons = []templ.Component{}

			addUrl, impl, err := v.Admin.ModelURL(v.Model.GetObject(), URL_ADD)
			if impl && err == nil && permissions.HasObjectPermission(r, v.Model.GetObject(), fmt.Sprintf("%s:add", v.Admin.name)) {
				buttons = append(buttons, components.Link(components.ButtonConfig{
					Text: trans.S("Add"),
					Type: components.ClassTypeSecondary,
				}, func() string {
					return addUrl
				}))
			}

			var boundBulkActions = BulkActionsFromContext[T](r.Context())
			if count > 0 && boundBulkActions != nil &&
				ctx.Get("view_list_form") != nil && v.Admin.CanModelURL(v.Model.GetObject(), URL_EDIT) &&
				permissions.HasObjectPermission(r, v.Model.GetObject(), fmt.Sprintf("%s:edit", v.Admin.name)) {

				buttons = append(buttons, BulkActionButton(
					trans.S("Change"),
					components.ClassTypeWarning|components.ClassTypeHollow,
					"",
					len(boundBulkActions.Actions) > 0,
				))
			}

			var hasBulkActions = boundBulkActions != nil && len(boundBulkActions.Actions) > 0
			if count > 0 && hasBulkActions {
				for _, action := range boundBulkActions.BulkActions.BulkActions {
					if !action.HasPermission(r, v.Model) {
						continue
					}

					buttons = append(buttons, action.Button())
				}
			}

			var actions = make([]Action, 0)
			if indexUrlImpl && permissions.HasObjectPermission(r, v.Model.GetObject(), fmt.Sprintf("%s:export", v.Admin.name)) {
				query := r.URL.Query()
				query.Set("_export", "1")

				actions = append(actions, Action{
					Icon:  "icon-download",
					Title: trans.T(r.Context(), "Export %s", v.Model.GetPluralLabel(r.Context())),
					URL:   fmt.Sprintf("%s?%s", indexUrl, query.Encode()),
				})
			}

			var context = v.Admin.NewContext(r, ctx)
			context.SetPage(PageOptions{
				TitleFn: trans.S(
					"%s List (%d)",
					v.Model.GetLabel(r.Context()),
					count,
				),
				HeaderActions: buttons,
				Actions:       actions,
				SidePanels: &menu.SidePanels{
					Panels: []menu.SidePanel{
						SidePanelFilters(
							r, filterForm, list.PageFromContext[T](r.Context()), func(p *menu.BaseSidePanel, r *http.Request) bool {
								return len(v.Filters) == 0
							},
						),
					},
				},
			})

			context.Set("app", v.Model.App())
			context.Set("model", v.Model)
			context.Set("actions", actions)
			if hasBulkActions {
				context.Set("bulk_actions", boundBulkActions.Actions)
			}

			if filterForm != nil {
				context.Set("filter", filterForm)
			}

			return context, nil
		},
	}

	return view, nil
}

func (v *AdminListView[T]) GetListColumns(r *http.Request, model ListableModel[T]) ([]list.ListColumn[T], error) {
	if len(v.Fields) == 0 {
		v.FieldsView = FieldsViewDefaults(v.FieldsView, model.GetObject(), nil)
	}

	var listCols = make([]list.ListColumn[T], len(v.Fields))
	for i, field := range v.Fields {
		if v.Columns != nil {
			if col, ok := v.Columns[field]; ok {
				listCols[i] = col
				continue
			}
		}
		listCols[i] = v.Model.ListColumn(
			r.Context(), field,
		)
	}

	return listCols, nil
}

func (v AdminListView[T]) listTitle(lc list.ListColumn[T]) list.ListColumn[T] {
	var col = list.TitleFieldColumn(lc, func(r *http.Request, defs attrs.Definitions, instance T) string {
		var primaryField = defs.Primary()
		if primaryField == nil {
			return ""
		}

		if !permissions.HasObjectPermission(r, instance, fmt.Sprintf("%s:edit", v.Admin.name)) {
			return ""
		}

		editUrl, impl, err := v.Admin.ModelURL(v.Model.GetObject(), URL_EDIT, primaryField.GetValue())
		if !impl || err != nil {
			return ""
		}

		return editUrl
	})

	col = list.RowSelectColumn(
		"list__row_select",
		nil,
		nil,
		col,
		map[string]any{
			"data-bulk-actions-target": "selectAll",
		},
		map[string]any{
			"data-bulk-actions-target": "checkbox",
		},
	)

	return col
}

func (v AdminListView[T]) getQuerySet(r *http.Request) *queries.QuerySet[T] {
	var qs *queries.QuerySet[T]
	if v.GetQuerySet != nil {
		qs = v.GetQuerySet(r, v.Admin, v.Model)
	} else {
		qs = queries.GetQuerySet(v.Model.GetObject().(T))
	}
	if len(v.Prefetch.SelectRelated) > 0 {
		qs = qs.SelectRelated(v.Prefetch.SelectRelated...)
	}
	if len(v.Prefetch.PrefetchRelated) > 0 {
		qs = qs.Preload(v.Prefetch.PrefetchRelated...)
	}
	if len(v.Ordering) > 0 {
		qs = qs.OrderBy(v.Ordering...)
	}
	return qs
}
