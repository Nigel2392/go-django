package admin

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/columns"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	"github.com/Nigel2392/go-django/contrib/filters"
	"github.com/Nigel2392/go-django/contrib/messages"
	queries "github.com/Nigel2392/go-django/queries/src"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/pagination"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/goldcrest"
	"github.com/Nigel2392/mux/v2"
)

var (
	_ views.BindableView = (*AdminHomeView)(nil)
	_ views.BindableView = (*AdminLoginView)(nil)
	_ views.BindableView = (*AdminReloginView)(nil)
	_ views.BindableView = (*AdminLogoutView)(nil)
	_ views.BindableView = (*AdminAppIndexView)(nil)
	_ views.BindableView = (*AdminListView)(nil)
	_ views.BindableView = (*AdminAddView)(nil)
	_ views.BindableView = (*AdminEditView)(nil)
	_ views.BindableView = (*AdminModelDeleteView)(nil)
	_ views.BindableView = (*AdminBulkDeleteView)(nil)
)

type adminView struct{}

func (adminView) ServeXXX(http.ResponseWriter, *http.Request) {}

func (adminView) HandleError(_ http.ResponseWriter, _ *http.Request, err error, code int) {
	if serverErr := except.GetServerError(err); serverErr != nil {
		except.Fail(serverErr.StatusCode(), serverErr.UserMessage())
		return
	}
	except.Fail(code, err)
}

type AdminHomeView struct{ adminView }

func (*AdminHomeView) Bind(http.ResponseWriter, *http.Request) (views.View, error) {
	bound := *HomeHandler
	bound.AllowedMethods = slices.Clone(bound.AllowedMethods)
	return &bound, nil
}

type AdminLoginView struct{ adminView }

func (*AdminLoginView) Bind(http.ResponseWriter, *http.Request) (views.View, error) {
	return &adminAuthView{serve: loginHandler}, nil
}

type AdminReloginView struct{ adminView }

func (*AdminReloginView) Bind(http.ResponseWriter, *http.Request) (views.View, error) {
	return &adminAuthView{serve: reloginHandler}, nil
}

type AdminLogoutView struct{ adminView }

func (*AdminLogoutView) Bind(http.ResponseWriter, *http.Request) (views.View, error) {
	return &adminAuthView{serve: logoutHandler}, nil
}

type adminAuthView struct {
	adminView
	serve http.HandlerFunc
}

func (v *adminAuthView) ServeHTTP(w http.ResponseWriter, r *http.Request, _ ctx.Context) {
	v.serve(w, r)
}

// SearchView already binds to a request through searches.SearchView.

type AdminAppIndexView struct {
	adminView
	AdminSite *AdminApplication
	App       *AppDefinition
}

func (v *AdminAppIndexView) Bind(http.ResponseWriter, *http.Request) (views.View, error) {
	return &adminAppIndexView{
		BaseView: views.BaseView{
			BaseTemplateKey: BASE_KEY,
			TemplateName:    "admin/views/apps/index.tmpl",
		},
		adminSite: v.AdminSite,
		app:       v.App,
	}, nil
}

type adminAppIndexView struct {
	views.BaseView
	adminSite *AdminApplication
	app       *AppDefinition
}

func (v *adminAppIndexView) Setup(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
	if !v.app.Options.EnableIndexView {
		except.Fail(http.StatusNotFound, trans.T(r.Context(), "app %q does not have an index view"), v.app.Label(r.Context()))
		return nil, nil
	}
	if !permissions.HasPermission(r, fmt.Sprintf("admin:view_app:%s", v.app.Name)) {
		ReLogin(w, r, r.URL.Path)
		return nil, nil
	}
	if override := v.app.Options.IndexView; override != nil {
		invokeAdminView(override(v.adminSite, v.app), w, r)
		return nil, nil
	}
	return w, r
}

func (v *adminAppIndexView) GetContext(r *http.Request) (ctx.Context, error) {
	adminSite, app := v.adminSite, v.app
	var models = app.Models
	var modelNames = make([]string, models.Len())
	var i = 0
	for front := models.Front(); front != nil; front = front.Next() {
		modelNames[i] = front.Value.Label(r.Context())
		i++
	}

	var hookName = RegisterAdminPageComponentHook(app.Name)
	var hook = goldcrest.Get[RegisterAdminAppPageComponentHookFunc](hookName)
	var components = make([]AdminPageComponent, 0)
	for _, h := range hook {
		var component = h(r, adminSite, app)
		if component != nil {
			components = append(components, component)
		}
	}
	sortComponents(components)

	var context = NewContext(
		r, adminSite, nil,
	)

	context.SetPage(PageOptions{
		TitleFn:    app.Label,
		SubtitleFn: app.Description,
		MediaFn: func() media.Media {
			var appMedia media.Media = media.NewMedia()
			for _, component := range components {
				var m = component.Media()
				if m != nil {
					appMedia = appMedia.Merge(m)
				}
			}
			return appMedia
		},
	})
	context.Set("app", app)
	context.Set("models", modelNames)
	context.Set("components", components)
	return context, nil
}

// AdminModelView holds the registration-time configuration shared by the
// built-in model views. Each Bind returns a separate view for the request.
type AdminModelView struct {
	adminView
	AdminSite *AdminApplication
	App       *AppDefinition
	Model     *ModelDefinition
}

func (v *AdminModelView) getInstance(r *http.Request) (attrs.Definer, error) {
	id := mux.Vars(r).Get("model_id")
	if id == "" {
		return nil, except.RaiseBadRequest("Model ID is required")
	}
	instance, err := v.Model.GetInstance(r.Context(), id)
	if err != nil {
		return nil, fmt.Errorf("failed to get instance: %w", err)
	}
	return instance, nil
}

type AdminListView struct{ AdminModelView }

func (v *AdminListView) Bind(http.ResponseWriter, *http.Request) (views.View, error) {
	return &adminListView{AdminModelView: v.AdminModelView}, nil
}

type adminListView struct{ AdminModelView }

func (v *adminListView) Setup(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
	model := v.Model
	if !permissions.HasObjectPermission(r, model.NewInstance(), "admin:view_list") {
		ReLogin(w, r, r.URL.Path)
		return nil, nil
	}
	if model.DisallowList {
		message := trans.T(r.Context(), "This model does not allow listing")
		messages.Error(r, message)
		autherrors.Fail(http.StatusForbidden, message, django.Reverse("admin:home"))
		return nil, nil
	}
	if override := model.ListView.GetHandler; override != nil {
		invokeAdminView(override(v.AdminSite, v.App, model), w, r)
		return nil, nil
	}
	return w, r
}

func (v *adminListView) ServeHTTP(w http.ResponseWriter, r *http.Request, _ ctx.Context) {
	var adminSite, app, model = v.AdminSite, v.App, v.Model
	var listCols = make([]list.ListColumn[attrs.Definer], len(model.ListView.Fields))
	var sortBuilder = columns.NewSortableColumnBuilder(model.Model)
	for i, field := range model.ListView.Fields {
		listCols[i] = sortBuilder.AddColumn(model.GetColumn(
			r.Context(), model.ListView, field,
		))
	}

	var amount = model.ListView.PerPage
	if amount == 0 {
		amount = 25
	}

	var qs *queries.QuerySet[attrs.Definer]
	if model.ListView.GetQuerySet != nil {
		qs = model.ListView.GetQuerySet(r, adminSite, app, model)
	} else {
		qs = queries.GetQuerySet(model.NewInstance())
	}
	if len(model.ListView.Prefetch.SelectRelated) > 0 {
		qs = qs.SelectRelated(model.ListView.Prefetch.SelectRelated...)
	}
	if len(model.ListView.Prefetch.PrefetchRelated) > 0 {
		qs = qs.Preload(model.ListView.Prefetch.PrefetchRelated...)
	}
	if len(model.ListView.Ordering) > 0 {
		qs = qs.OrderBy(model.ListView.Ordering...)
	}

	if !model.DisallowEdit && permissions.HasPermission(r, "admin:edit") {
		r = r.WithContext(list.SetAllowListEdit(r.Context(), true))
	}

	var actions = make(map[string]BulkAction)
	var hasBulkActionsPerm = permissions.HasPermission(r, "admin:bulk_actions")
	if hasBulkActionsPerm {
		for _, action := range model.ListView.BulkActions {
			if !action.HasPermission(r, model) {
				continue
			}

			actions[action.Name()] = action
		}

		for _, hook := range goldcrest.Get[AdminModelBulkActionsFunc](AdminModelHookBulkActions) {
			for _, action := range hook(r, adminSite, model, qs) {
				if !action.HasPermission(r, model) {
					continue
				}

				actions[action.Name()] = action
			}
		}
	}

	if len(actions) > 0 {
		r = r.WithContext(list.SetAllowListRowSelect(r.Context(), true))

		if r.Method == http.MethodPost {
			r.ParseForm()

			var listSelected = r.PostForm["list__row_select"]
			var actionName = r.PostFormValue("list_action")

			if len(listSelected) > 0 {
				var meta = attrs.GetModelMeta(model.Model)
				var defs = meta.Definitions()
				var primaryField = defs.Primary()

				qs = qs.Filter(
					fmt.Sprintf("%s__in", primaryField.Name()),
					listSelected,
				)
			}

			// if there is no action passed; we assume update view
			if actionName == "" {
				goto continueView
			}

			var action, ok = actions[actionName]
			if !ok {
				except.Fail(
					http.StatusBadRequest,
					trans.T(r.Context(), "Invalid list action"),
				)
				return
			}

			var changed, err = action.Execute(w, r, model, qs)
			if err != nil {
				logger.Errorf(
					"Failed to execute bulk action %s: %v",
					action.Name(), err,
				)
				except.Fail(
					http.StatusInternalServerError,
					trans.T(r.Context(), "Failed to apply list action"),
				)
				return
			}

			switch {
			case changed == 1:
				messages.Success(r, trans.T(r.Context(), "List action applied successfully to one object"))
				http.Redirect(w, r, django.Reverse("admin:apps:model", app.Name, model.GetName()), http.StatusSeeOther)
			case changed > 1:
				messages.Success(r, trans.T(r.Context(), "List action applied successfully to multiple objects"))
				http.Redirect(w, r, django.Reverse("admin:apps:model", app.Name, model.GetName()), http.StatusSeeOther)
			}

			return
		}
	}

continueView:
	var filterForm *filters.Filters[attrs.Definer]
	if len(model.ListView.Filters) > 0 {
		filterForm = filters.NewFilters[attrs.Definer](r.Context(), "filters")
		for _, f := range model.ListView.Filters {
			filterForm.Add(f)
		}

		var err error
		qs, err = filterForm.Filter(r, r.URL.Query(), qs)
		if err != nil {
			except.AssertNil(err, 500, err)
			return
		}
	}

	qs = sortBuilder.Sort(qs, r.URL.Query()["sort"])

	var view = &list.View[attrs.Definer]{
		Model:           model.NewInstance(),
		ListColumns:     listCols,
		DefaultAmount:   int(amount),
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: BASE_KEY,
		TemplateName:    "admin/views/models/list.tmpl",
		AmountParam:     "amount",
		PageParam:       "page",
		Mixins: func(r *http.Request, v *list.View[attrs.Definer]) []views.View {
			if !permissions.HasObjectPermission(r, model.NewInstance(), "admin:export") {
				return nil
			}

			return []views.View{
				&list.ListExportMixin[attrs.Definer]{
					Model:  model.NewInstance(),
					Export: list.ExportText[attrs.Definer],
				},
			}
		},
		List: func(r *http.Request, po pagination.PageObject[attrs.Definer], lc []list.ListColumn[attrs.Definer], ctx ctx.Context) (list.StringRenderer, error) {
			if model.ListView.GetList != nil {
				return model.ListView.GetList(r, adminSite, app, model, po.Results())
			}
			return nil, nil

		},
		ChangeContextFn: func(req *http.Request, qs *queries.QuerySet[attrs.Definer], baseCtx ctx.Context) (ctx.Context, error) {
			var paginator = list.PaginatorFromContext[attrs.Definer](req.Context())
			var count, err = paginator.Count()
			if err != nil {
				return nil, err
			}

			var buttons = []components.ShowableComponent{
				components.NewShowableComponent(
					req, func(r *http.Request) bool {
						return count > 0 && baseCtx.Get("view_list_form") != nil && !model.DisallowEdit && permissions.HasObjectPermission(r, model.NewInstance(), "admin:edit")
					},
					BulkActionButton(
						trans.S("Change"),
						components.ClassTypeWarning|components.ClassTypeHollow,
						"",
						len(actions) > 0,
					),
				),
			}

			if count > 0 && len(model.ListView.BulkActions) > 0 && hasBulkActionsPerm {
				for _, action := range model.ListView.BulkActions {
					if !action.HasPermission(r, model) {
						continue
					}

					buttons = append(buttons, components.NewShowableComponent(
						r,
						func(r *http.Request) bool { return action.HasPermission(r, model) },
						action.Button(),
					))
				}
			}

			var actions = make([]Action, 0)
			if permissions.HasObjectPermission(req, model.NewInstance(), "admin:export") {
				var query = req.URL.Query()
				query.Set("_export", "1")
				var downloadURL = fmt.Sprintf("%s?%s",
					django.Reverse("admin:apps:model", app.Name, model.GetName()),
					query.Encode(),
				)
				actions = append(actions, Action{
					Icon:  "icon-download",
					Title: trans.T(r.Context(), "Export %s", model.PluralLabel(r.Context())),
					URL:   downloadURL,
				})
			}

			var context = NewContext(req, adminSite, baseCtx)
			context.SetPage(PageOptions{
				TitleFn: trans.S(
					"%s List (%d)",
					model.Label(r.Context()),
					count,
				),
				HeaderActions: append(
					[]components.ShowableComponent{
						components.NewShowableComponent(
							req, func(r *http.Request) bool {
								return !model.DisallowCreate && permissions.HasObjectPermission(r, model.NewInstance(), "admin:add")
							},
							components.Link(components.ButtonConfig{
								Text: trans.S("Add"),
								Type: components.ClassTypeSecondary,
							}, func() string {
								return django.Reverse("admin:apps:model:add", app.Name, model.GetName())
							}),
						),
					},
					buttons...,
				),
				Actions: actions,
				SidePanels: &menu.SidePanels{
					Panels: []menu.SidePanel{
						SidePanelFilters(
							r, filterForm, list.PageFromContext[attrs.Definer](req.Context()), func(p *menu.BaseSidePanel, r *http.Request) bool {
								return len(model.ListView.Filters) == 0
							},
						),
					},
				},
			})
			context.Set("app", app)
			context.Set("model", model)
			context.Set("actions", actions)
			if filterForm != nil {
				context.Set("filter", filterForm)
			}
			return context, nil
		},
		QuerySet: func(r *http.Request) *queries.QuerySet[attrs.Definer] {
			return qs
		},
		TitleFieldColumn: func(lc list.ListColumn[attrs.Definer]) list.ListColumn[attrs.Definer] {
			var col = list.TitleFieldColumn(lc, func(r *http.Request, defs attrs.Definitions, instance attrs.Definer) string {
				var primaryField = defs.Primary()
				if primaryField == nil {
					return ""
				}

				if !permissions.HasObjectPermission(r, instance, "admin:edit") || model.DisallowEdit {
					return ""
				}

				return django.Reverse("admin:apps:model:edit", app.Name, model.GetName(), primaryField.GetValue())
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
		},
	}

	views.Invoke(view, w, r)
}

type AdminAddView struct{ AdminModelView }

func (v *AdminAddView) Bind(http.ResponseWriter, *http.Request) (views.View, error) {
	return &adminFormView{
		AdminModelView:  v.AdminModelView,
		instance:        v.Model.NewInstance(),
		options:         v.Model.AddView,
		action:          "add",
		disallowed:      v.Model.DisallowCreate,
		disallowMessage: trans.S("This model does not allow creation"),
		title: func(ctx context.Context) string {
			return trans.T(ctx, "Add %s", v.Model.Label(ctx))
		},
	}, nil
}

type AdminEditView struct{ AdminModelView }

func (v *AdminEditView) Bind(_ http.ResponseWriter, r *http.Request) (views.View, error) {
	instance, err := v.getInstance(r)
	if err != nil {
		return nil, err
	}
	return &adminFormView{
		AdminModelView:  v.AdminModelView,
		instance:        instance,
		options:         v.Model.EditView,
		action:          "edit",
		disallowed:      v.Model.DisallowEdit,
		disallowMessage: trans.S("This model does not allow editing"),
		title: func(ctx context.Context) string {
			return trans.T(ctx, "Edit %s", v.Model.Label(ctx))
		},
	}, nil
}

type adminFormView struct {
	AdminModelView
	instance        attrs.Definer
	options         FormViewOptions
	action          string
	disallowed      bool
	disallowMessage func(context.Context) string
	title           func(context.Context) string
}

func (v *adminFormView) Setup(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
	if !permissions.HasObjectPermission(r, v.instance, "admin:"+v.action) {
		ReLogin(w, r, r.URL.Path)
		return nil, nil
	}
	if v.disallowed {
		message := v.disallowMessage(r.Context())
		messages.Error(r, message)
		autherrors.Fail(http.StatusForbidden, message, django.Reverse("admin:apps:model", v.App.Name, v.Model.GetName()))
		return nil, nil
	}
	return w, r
}

func (v *adminFormView) ServeHTTP(w http.ResponseWriter, r *http.Request, _ ctx.Context) {
	if override := v.options.GetHandler; override != nil {
		invokeAdminView(override(v.AdminSite, v.App, v.Model, v.instance), w, r)
		return
	}
	form := newInstanceView(v.action, v.instance, v.options, v.App, v.Model, r, &PageOptions{TitleFn: v.title})
	views.Invoke(form, w, r)
}

type AdminModelDeleteView struct{ AdminModelView }

func (v *AdminModelDeleteView) Bind(_ http.ResponseWriter, r *http.Request) (views.View, error) {
	instance, err := v.getInstance(r)
	if err != nil {
		return nil, err
	}
	return v.deleteView([]attrs.Definer{instance}), nil
}

type AdminBulkDeleteView struct{ AdminModelView }

func (v *AdminBulkDeleteView) Bind(_ http.ResponseWriter, r *http.Request) (views.View, error) {
	pkList := r.URL.Query()["pk_list"]
	if len(pkList) == 0 {
		return nil, except.RaiseBadRequest(trans.T(r.Context(), "No primary keys provided for bulk delete"))
	}

	model := v.Model
	primary := attrs.GetModelMeta(model.Model).Definitions().Primary()
	rows, err := queries.GetQuerySetWithContext(r.Context(), model.NewInstance()).
		Filter(fmt.Sprintf("%s__in", primary.Name()), pkList).
		SelectRelated(model.ListView.Prefetch.SelectRelated...).
		Preload(model.ListView.Prefetch.PrefetchRelated...).
		All()
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve instances for bulk delete: %w", err)
	}

	return v.deleteView(slices.Collect(rows.Objects())), nil
}

func (v *AdminModelView) deleteView(instances []attrs.Definer) views.View {
	if override := v.Model.DeleteView.GetHandler; override != nil {
		return &adminViewOverride{view: override(v.AdminSite, v.App, v.Model, instances)}
	}
	return &AdminDeleteView{
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: BASE_KEY,
		TemplateName:    "admin/views/models/delete.tmpl",
		Permissions:     []string{"admin:delete"},
		AdminSite:       v.AdminSite,
		App:             v.App,
		Model:           v.Model,
		Instances:       instances,
	}
}

// Invoke an override as its own root view so that a ControlledView receives
// control after its Bind runs.
type adminViewOverride struct {
	adminView
	view views.View
}

func (v *adminViewOverride) ServeHTTP(w http.ResponseWriter, r *http.Request, _ ctx.Context) {
	invokeAdminView(v.view, w, r)
}

func invokeAdminView(view views.View, w http.ResponseWriter, r *http.Request) {
	err := views.Invoke(view, w, r)
	except.AssertNil(err, http.StatusInternalServerError, err)
}
