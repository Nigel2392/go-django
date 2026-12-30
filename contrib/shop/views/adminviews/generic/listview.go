package generic

import (
	"context"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components/columns"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/filters"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/a-h/templ"
)

type ListViewConfig[T attrs.Definer] struct {
	Model           T
	UsePanelFilters bool
	Permissions     []string
	// EditPermissions specifies the permissions required to render row edit links in the generic admin list view.
	EditPermissions    []string
	ListTitle          func(context.Context) string
	ListSubtitle       func(context.Context) string
	Filters            []filters.FilterSpec[T]
	GetEditLink        func(r *http.Request, v T) string
	GetColumns         func(r *http.Request) ([]list.ListColumn[T], error)
	GetListActions     func(r *http.Request) ([]*columns.ListAction[T], error)
	GetQuerySet        func(r *http.Request) *queries.QuerySet[T]
	GetPageBreadCrumbs func(r *http.Request) []admin.BreadCrumb
	GetPageActions     func(r *http.Request) []admin.Action
	GetHeaderActions   func(r *http.Request) []templ.Component
	GetPageSidePanels  func(r *http.Request) *menu.SidePanels

	AdminView *admin.AdminListView[T]
}

func (l ListViewConfig[T]) getPageBreadCrumbs(r *http.Request) []admin.BreadCrumb {
	if l.GetPageBreadCrumbs != nil {
		return l.GetPageBreadCrumbs(r)
	}
	return []admin.BreadCrumb{}
}

func (l ListViewConfig[T]) getPageActions(r *http.Request) []admin.Action {
	if l.GetPageActions != nil {
		return l.GetPageActions(r)
	}
	return []admin.Action{}
}

func (l ListViewConfig[T]) getHeaderActions(r *http.Request) []templ.Component {
	if l.GetHeaderActions != nil {
		return l.GetHeaderActions(r)
	}
	return []templ.Component{}
}

func (l ListViewConfig[T]) getPageSidePanels(r *http.Request) *menu.SidePanels {
	if l.GetPageSidePanels != nil {
		return l.GetPageSidePanels(r)
	}
	return nil
}

func (l ListViewConfig[T]) ServeXXX(w http.ResponseWriter, r *http.Request) {}

func (l ListViewConfig[T]) TakeControl(w http.ResponseWriter, r *http.Request, _ views.View) {
	if !permissions.HasObjectPermission(r, l.Model, l.Permissions...) {
		admin.AdminSite.Redirects.Login(w, r, r.URL.Path)
		return
	}

	r, params, err := httputils.RequestParametersForModel(r, l.Model)
	if err != nil {
		logger.Ctx(r.Context()).
			NameSpace("shop").
			NameSpace("admin").
			With("err", err).
			Error(r.Context(), "failure during request parameter retrieval for model")
		except.Fail(
			http.StatusInternalServerError,
			trans.T(r.Context(), "Failure during request parameter retrieval for model"),
		)
		return
	}

	_columns, err := l.GetColumns(r)
	if err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"could not retrieve columns: %v", err,
		)
	}

	sortBuilder := columns.NewSortableColumnBuilder(l.Model)
	for i := range _columns {
		_columns[i] = sortBuilder.AddColumn(_columns[i])
	}

	var cols []list.ListColumn[T]
	if l.GetListActions == nil {
		cols = _columns
	} else {
		cols = make([]list.ListColumn[T], 0, len(_columns)+1)

		copy(cols[1:], _columns)

		listActions, err := l.GetListActions(r)
		if err != nil {
			except.Fail(
				http.StatusInternalServerError,
				"could not retrieve columns: %v", err,
			)
		}

		cols[0] = cols[1]
		cols[1] = &columns.ListActionsColumn[T]{
			Actions: listActions,
		}
	}

	if l.GetEditLink != nil {
		cols[0] = list.TitleFieldColumn(
			cols[0], func(r *http.Request, defs attrs.Definitions, row T) string {
				// Omit row edit links when the caller lacks the configured or default object-level edit permissions.
				editPerms := l.EditPermissions
				if len(editPerms) == 0 && l.AdminView != nil && l.AdminView.Admin != nil {
					editPerms = []string{l.AdminView.Admin.Name() + ":edit"}
				}
				if len(editPerms) > 0 && !permissions.HasObjectPermission(r, row, editPerms...) {
					return ""
				}
				return params.EncodeForURL(l.GetEditLink(r, row))
			},
		)
	}

	var qs *queries.QuerySet[T]
	if l.GetQuerySet != nil {
		qs = l.GetQuerySet(r)
	}

	if qs == nil {
		qs = queries.GetQuerySet(l.Model)
	}

	qs = qs.WithContext(r.Context())
	qs = sortBuilder.Sort(qs, r.URL.Query()["sort"])

	var filterForm *filters.Filters[T]
	if len(l.Filters) > 0 {
		filterForm = filters.NewFilters[T](r.Context(), "filters")
		for _, f := range l.Filters {
			filterForm.Add(f)
		}

		var err error
		qs, err = filterForm.Filter(r, r.URL.Query(), qs)
		if err != nil {
			except.AssertNil(err, http.StatusInternalServerError, err)
			return
		}
	}

	var view = &list.View[T]{
		ListColumns:     cols,
		AmountParam:     "amount",
		PageParam:       "page",
		DefaultAmount:   AMOUNT_OPTIONS[0],
		MaxAmount:       AMOUNT_OPTIONS[len(AMOUNT_OPTIONS)-1],
		Model:           l.Model,
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: "shop",
		TemplateName:    "shop/admin/models/list.tmpl",
		Mixins: func(r *http.Request, v *list.View[T]) []views.View {

			var mixins = []views.View{}

			if l.AdminView.MixinEmbedders != nil {
				err = l.AdminView.MixinEmbedders.Call(
					l.AdminView.Model.GetObject(),
					r,
					l.AdminView.Admin,
					l.AdminView.Model,
					l.AdminView.Model.GetObject(),
					&mixins,
				)

				if err != nil {
					logger.Ctx(r.Context()).
						NameSpace("shop").
						NameSpace("admin").
						With("err", err).
						Error(r.Context(), "failed to call mixins embedders")
					except.Fail(
						http.StatusInternalServerError,
						trans.T(r.Context(), "Failed to call mixins embedders"),
					)
					return nil
				}

			}

			return mixins
		},
		ChangeContextFn: func(req *http.Request, qs *queries.QuerySet[T], viewCtx ctx.Context) (ctx.Context, error) {
			var context = admin.AdminSite.NewContext(req, viewCtx)

			var panel = l.getPageSidePanels(r)
			if l.UsePanelFilters && len(l.Filters) > 0 {
				if panel == nil {
					panel = &menu.SidePanels{
						Panels: []menu.SidePanel{},
					}
				}

				panel.Panels = append(panel.Panels,
					admin.SidePanelFilters(
						r, filterForm, list.PageFromContext[T](req.Context()),
					),
				)
			}

			var (
				pageBreadCrumbs   = l.getPageBreadCrumbs(r)
				pageActions       = l.getPageActions(r)
				pageHeaderActions = l.getHeaderActions(r)
			)

			if filterForm != nil {
				context.Set("filter", filterForm)
			}

			if l.AdminView.HeaderActionsEmbedders != nil {
				err = l.AdminView.HeaderActionsEmbedders.Call(
					l.AdminView.Model.GetObject(),
					req,
					l.AdminView.Admin,
					l.AdminView.Model,
					l.AdminView.Model.GetObject(),
					&pageHeaderActions,
				)

				if err != nil {
					logger.Ctx(req.Context()).
						NameSpace("shop").
						NameSpace("admin").
						With("err", err).
						Error(req.Context(), "failed to call header actions embedders")
					except.Fail(
						http.StatusInternalServerError,
						trans.T(req.Context(), "Failed to call header actions embedders"),
					)
					return context, nil
				}
			}

			context.SetPage(admin.PageOptions{
				TitleFn:       l.ListTitle,
				SubtitleFn:    l.ListSubtitle,
				BreadCrumbs:   pageBreadCrumbs,
				Actions:       pageActions,
				HeaderActions: pageHeaderActions,
				SidePanels:    panel,
			})

			return context, nil
		},

		QuerySet: func(r *http.Request) *queries.QuerySet[T] {

			return qs
		},
	}

	views.Invoke(view, w, r)
}
