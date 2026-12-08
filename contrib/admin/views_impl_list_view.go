package admin

import (
	"fmt"
	"net/http"
	"net/url"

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
	"github.com/Nigel2392/versatile/embedders"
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
	GetHandler func(r *http.Request, v *AdminListView[T]) views.View

	// GetList returns a new StringRenderer which can render the results of the list view.
	GetList func(r *http.Request, adminSite *Admin, model Model, results []T) (list.StringRenderer, error)

	// GetTemplate returns the required templates to render the view.
	GetTemplate func(r *http.Request, adminSite *Admin, model Model) []string

	MutationURLEmbedders   *embedders.MethodRegistry[View_List_MutationURLEmbeddersFunc[T]]
	BulkActionsEmbedders   *embedders.MethodRegistry[View_List_BulkActionsEmbeddersFunc[T]]
	MixinEmbedders         *embedders.MethodRegistry[View_List_MixinEmbeddersFunc[T]]
	HeaderActionsEmbedders *embedders.MethodRegistry[View_List_HeaderActionsEmbeddersFunc[T]]
}

func (v AdminListView[T]) ServeXXX(w http.ResponseWriter, req *http.Request) {}

// Methods restricts the admin list view to GET and POST requests so unsupported HTTP methods are rejected.
func (v AdminListView[T]) Methods() []string {
	return []string{http.MethodGet, http.MethodPost}
}

func (v AdminListView[T]) ViewForServe() views.View {
	v.MutationURLEmbedders = View_List_MutationURLEmbedders(v.Model.GetObject().(T))
	v.BulkActionsEmbedders = View_List_BulkActionsEmbedders(v.Model.GetObject().(T))
	v.MixinEmbedders = View_List_MixinEmbedders(v.Model.GetObject().(T))
	v.HeaderActionsEmbedders = View_List_HeaderActionsEmbedders(v.Model.GetObject().(T))
	return v
}

func (v AdminListView[T]) Setup(w http.ResponseWriter, req *http.Request) (http.ResponseWriter, *http.Request) {
	// Enforce configured or model-scoped view_list permissions before serving the list view to prevent unauthorized access.
	var allowed bool
	if len(v.Permissions) > 0 {
		allowed = permissions.HasObjectPermission(req, v.Model.GetObject(), v.Permissions...)
	} else {
		allowed = v.Model.PermissionTester().HasPermission(req, PERM_VIEW_LIST)
	}
	if !allowed {
		v.Admin.Redirects.Login(w, req, req.URL.Path)
		return nil, nil
	}

	// Reject unsupported HTTP methods directly in Setup so handlers invoked outside the router still enforce method restrictions.
	if req.Method != http.MethodGet && req.Method != http.MethodPost {
		except.Fail(http.StatusMethodNotAllowed, "Method not allowed")
		return nil, nil
	}

	// Enable inline list editing only when the user passes model-scoped edit permission checks.
	if v.Admin.CanModelURL(v.Model.GetObject(), URL_EDIT) &&
		v.Model.PermissionTester().HasPermission(req, PERM_EDIT) {
		req = req.WithContext(list.SetAllowListEdit(req.Context(), true))
	}

	return w, req
}

func (v AdminListView[T]) Bind(w http.ResponseWriter, req *http.Request) (views.View, error) {
	if v.GetHandler != nil {
		return v.GetHandler(req, &v), nil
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

	var modelBulkActions = v.BulkActions

	if v.BulkActionsEmbedders != nil {
		err = v.BulkActionsEmbedders.Call(
			v.Model.GetObject(),
			req,
			v.Admin,
			v.Model,
			v.Model.GetObject(),
			&modelBulkActions,
		)

		if err != nil {
			logger.Errorf("failed to call bulk actions embedders: %v", err)
			return nil, except.Fail(
				http.StatusInternalServerError,
				trans.T(req.Context(), "Failed to call bulk actions embedders"),
			)
		}
	}

	var template = []string{"admin/views/models/list.tmpl"}
	if v.GetTemplate != nil {
		template = v.GetTemplate(req, v.Admin, v.Model)
	}

	var view = &list.View[T]{
		Model:           v.Model.GetObject().(T),
		ListColumns:     listCols,
		DefaultAmount:   int(amount),
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: v.Admin.name,
		TemplateName:    template,
		AmountParam:     "amount",
		PageParam:       "page",
		Mixins: func(r *http.Request, lv *list.View[T]) []views.View {
			var mixins = make([]views.View, 0)
			if len(modelBulkActions) > 0 {
				mixins = append(mixins, &BulkActionsMixin[T]{
					Admin:       v.Admin,
					BulkActions: modelBulkActions,
					Model:       v.Model,
				})
			}

			// Attach the list export mixin only when the user passes model-scoped export permission checks.
			if indexUrlImpl && v.Model.PermissionTester().HasPermission(r, PERM_EXPORT) {
				mixins = append(mixins, &list.ListExportMixin[T]{
					Model:  v.Model.GetObject().(T),
					Export: list.ExportText[T],
				})
			}

			if v.MixinEmbedders != nil {
				err = v.MixinEmbedders.Call(
					v.Model.GetObject(),
					req,
					v.Admin,
					v.Model,
					v.Model.GetObject(),
					&mixins,
				)

				if err != nil {
					logger.Errorf("failed to call mixins embedders: %v", err)
					except.Fail(
						http.StatusInternalServerError,
						trans.T(req.Context(), "Failed to call mixins embedders"),
					)
					return nil
				}
			}

			return mixins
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

			// Show the Add button only when the user passes model-scoped add permission checks.
			addUrl, impl, err := v.Admin.ModelURL(v.Model.GetObject(), URL_ADD)
			if impl && err == nil && v.Model.PermissionTester().HasPermission(r, PERM_ADD) {
				newAddUrl := url.URL{Path: addUrl, RawPath: addUrl}

				if v.MutationURLEmbedders != nil {
					err = v.MutationURLEmbedders.Call(
						v.Model.GetObject(),
						req,
						v.Admin,
						v.Model,
						v.Model.GetObject(),
						&newAddUrl,
					)

					if err != nil {
						logger.Errorf("failed to call mutation url embedders: %v", err)
						return ctx, except.Fail(
							http.StatusInternalServerError,
							trans.T(req.Context(), "Failed to call mutation url embedders"),
						)
					}
				}

				buttons = append(buttons, components.Link(components.ButtonConfig{
					Text: trans.S("Add"),
					Type: components.ClassTypeSecondary,
				}, func() string {
					return newAddUrl.String()
				}))
			}

			// Show the inline Change submit button only when the user passes model-scoped edit permission checks.
			var boundBulkActions = BulkActionsFromContext[T](r.Context())
			if count > 0 && boundBulkActions != nil &&
				ctx.Get("view_list_form") != nil && v.Admin.CanModelURL(v.Model.GetObject(), URL_EDIT) &&
				v.Model.PermissionTester().HasPermission(r, PERM_EDIT) {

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
					logger.Errorf("failed to call header actions embedders: %v", err)
					except.Fail(
						http.StatusInternalServerError,
						trans.T(req.Context(), "Failed to call header actions embedders"),
					)
					return ctx, nil
				}
			}

			// Show the Export header action only when the user passes model-scoped export permission checks.
			var actions = make([]Action, 0)
			if indexUrlImpl && v.Model.PermissionTester().HasPermission(r, PERM_EXPORT) {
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

		// Check object-level edit permission through the model's PermissionTester before linking a row title to its edit URL.
		if !v.Model.PermissionTester().HasObjectPermission(r, instance, PERM_EDIT) {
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
