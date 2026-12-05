package compat

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/admin2"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/builder"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/mux/v2"
	"github.com/a-h/templ"
)

var (
	_ admin2.Model                          = (*compatModel)(nil)
	_ admin2.ListableModel[attrs.Definer]   = (*compatModel)(nil)
	_ admin2.CreateableModel                = (*compatModel)(nil)
	_ admin2.EditableModel[attrs.Definer]   = (*compatModel)(nil)
	_ admin2.DeleteableModel[attrs.Definer] = (*compatModel)(nil)
	_ admin2.BulkDeleteableModel            = (*compatModel)(nil)
	_ admin2.SearchableModel                = (*compatModel)(nil)
)

// AdaptModelOptions converts an admin (v1) ModelOptions into an admin2.ModelConfig.
func AdaptModelOptions(opts admin.ModelOptions) admin2.ModelConfig {
	return adaptModelConfig(admin.AdminSite, nil, nil, opts)
}

// AdaptModel converts an admin (v1) ModelDefinition into an admin2.ModelConfig.
func AdaptModel(v1Admin *admin.AdminApplication, v1App *admin.AppDefinition, v1Model *admin.ModelDefinition) admin2.ModelConfig {
	if v1Model == nil {
		return nil
	}
	return adaptModelConfig(v1Admin, v1App, v1Model, v1Model.ModelOptions)
}

type compatModelConfig struct {
	v1Admin *admin.AdminApplication
	v1App   *admin.AppDefinition
	v1Model *admin.ModelDefinition
	opts    admin.ModelOptions
}

func (c compatModelConfig) Bind(adminSite *admin2.Admin, app admin2.App) (admin2.Model, error) {
	if c.opts.Model == nil {
		return nil, errors.ValueError.Wrapf("compat: nil Model in admin.ModelOptions %q", c.opts.Name)
	}

	rt := reflect.TypeOf(c.opts.Model)
	if rt.Kind() == reflect.Ptr {
		rt = rt.Elem()
	}
	if rt.Kind() != reflect.Struct || rt.NumField() == 0 {
		return nil, errors.TypeMismatch.Wrap("Model must be a valid struct type with fields defined")
	}

	cType := contenttypes.DefinitionForObject(c.opts.Model)
	if cType == nil {
		return nil, errors.InvalidContentType.Wrapf(
			"Model %T must have a registered content type definition",
			c.opts.Model,
		)
	}

	ct := cType.ContentType()
	name := c.opts.Name
	if name == "" {
		name = attrs.ColumnName(ct.Model())
	}

	v1Admin := c.v1Admin
	if v1Admin == nil {
		v1Admin = admin.AdminSite
	}

	resolvedApp := c.v1App
	if resolvedApp == nil {
		resolvedApp = &admin.AppDefinition{
			Name: app.GetName(),
			Options: admin.AppOptions{
				AppLabel:       app.GetLabel,
				AppDescription: app.GetDescription,
			},
		}
	}

	resolvedModel := c.v1Model
	if resolvedModel == nil {
		resolvedModel = &admin.ModelDefinition{
			ModelOptions: c.opts,
		}
		if bound, err := c.opts.Bind(v1Admin, resolvedApp); err == nil && bound != nil {
			if md, ok := bound.(*admin.ModelDefinition); ok {
				resolvedModel = md
			}
		}
	}

	return &compatModel{
		name:        name,
		app:         app,
		adminSite:   adminSite,
		contentDef:  cType,
		contentType: ct,
		v1Admin:     v1Admin,
		v1App:       resolvedApp,
		v1Model:     resolvedModel,
		opts:        c.opts,
	}, nil
}

func adaptModelConfig(
	v1Admin *admin.AdminApplication,
	v1App *admin.AppDefinition,
	v1Model *admin.ModelDefinition,
	opts admin.ModelOptions,
) admin2.ModelConfig {
	return compatModelConfig{
		v1Admin: v1Admin,
		v1App:   v1App,
		v1Model: v1Model,
		opts:    opts,
	}
}

type compatModel struct {
	name        string
	app         admin2.App
	adminSite   *admin2.Admin
	contentDef  *contenttypes.ContentTypeDefinition
	contentType contenttypes.ContentType
	v1Admin     *admin.AdminApplication
	v1App       *admin.AppDefinition
	v1Model     *admin.ModelDefinition
	opts        admin.ModelOptions
}

func (m *compatModel) App() admin2.App { return m.app }

func (m *compatModel) GetName() string { return m.name }

func (m *compatModel) GetObject() attrs.Definer { return m.opts.Model }

func (m *compatModel) GetLabel(ctx context.Context) string {
	return m.contentDef.Label(ctx)
}

func (m *compatModel) GetPluralLabel(ctx context.Context) string {
	return m.contentDef.PluralLabel(ctx)
}

func (m *compatModel) ContentType() contenttypes.ContentType { return m.contentType }

func (m *compatModel) GetInstance(ctx context.Context, identifier any) (attrs.Definer, error) {
	instance, err := m.contentDef.Instance(ctx, identifier)
	if err != nil {
		return nil, err
	}
	if instance == nil {
		return nil, nil
	}
	typed, ok := instance.(attrs.Definer)
	if !ok {
		return nil, errors.TypeMismatch.Wrapf(
			"expected instance implementing attrs.Definer, got %T", instance,
		)
	}
	return typed, nil
}

func (m *compatModel) CanBuildModelURL(_ any, viewName string) bool {
	switch viewName {
	case admin2.URL_INDEX:
		return !m.opts.DisallowList
	case admin2.URL_ADD:
		return !m.opts.DisallowCreate
	case admin2.URL_EDIT:
		return !m.opts.DisallowEdit
	case admin2.URL_DELETE:
		return !m.opts.DisallowDelete
	case admin2.URL_BULK_DELETE:
		return !m.opts.DisallowDelete
	}
	return false
}

func (m *compatModel) BuildModelURL(sb builder.Builder, model any, viewName string, args ...any) {
	if !m.CanBuildModelURL(model, viewName) {
		sb.AddError(errors.NotImplemented)
		return
	}

	sb.WriteString(m.GetName())

	switch viewName {
	case admin2.URL_INDEX:
	case admin2.URL_ADD:
		sb.WriteString(mux.NAME_SEPARATOR + admin2.URL_ADD)
	case admin2.URL_EDIT:
		sb.WriteString(mux.NAME_SEPARATOR + admin2.URL_EDIT)
		sb.AddVar(args...)
	case admin2.URL_DELETE:
		sb.WriteString(mux.NAME_SEPARATOR + admin2.URL_DELETE)
		sb.AddVar(args...)
	case admin2.URL_BULK_DELETE:
		sb.WriteString(mux.NAME_SEPARATOR + admin2.URL_BULK_DELETE)
	}
}

func (m *compatModel) BuildRouting(rt mux.Multiplexer) {
	var listHandler http.Handler
	if !m.opts.DisallowList {
		listHandler = views.Serve(m.ListView(m.adminSite, m))
	}

	modelRoute := rt.Handle(
		mux.ANY,
		fmt.Sprintf("/%s/", m.GetName()),
		listHandler,
		m.GetName(),
	)

	if !m.opts.DisallowCreate {
		modelRoute.Get("add/", views.Serve(m.CreateView(m.adminSite, m)), admin2.URL_ADD)
		modelRoute.Post("add/", views.Serve(m.CreateView(m.adminSite, m)))
	}

	if !m.opts.DisallowEdit {
		modelRoute.Get("edit/<<model_id>>/", views.Serve(m.EditView(m.adminSite, m)), admin2.URL_EDIT)
		modelRoute.Post("edit/<<model_id>>/", views.Serve(m.EditView(m.adminSite, m)))
	}

	if !m.opts.DisallowDelete {
		modelRoute.Get("delete/<<model_id>>/", views.Serve(m.DeleteView(m.adminSite, m)), admin2.URL_DELETE)
		modelRoute.Post("delete/<<model_id>>/", views.Serve(m.DeleteView(m.adminSite, m)))
		modelRoute.Get("delete/", views.Serve(m.BulkDeleteView(m.adminSite, m)), admin2.URL_BULK_DELETE)
		modelRoute.Post("delete/", views.Serve(m.BulkDeleteView(m.adminSite, m)))
	}

	if m.opts.Routing != nil {
		m.opts.Routing(modelRoute, m.v1Admin, m.v1App, m.v1Model)
	}

	if m.opts.URLBuilders != nil {
		if err := httputils.BuildRouting[mux.Multiplexer](modelRoute, m.opts.URLBuilders, m.opts); err != nil {
			panic(fmt.Errorf("failed to build routes for chooser of %T: %w", m.opts.Model, err))
		}
	}
}

func (m *compatModel) GetMenuItem(r *http.Request) menu.MenuItem {
	switch v := m.opts.RegisterToAdminMenu.(type) {
	case nil:
		return nil
	case bool:
		if !v {
			return nil
		}
	}

	if m.opts.DisallowList {
		return nil
	}

	if m.opts.MenuItem != nil {
		return m.opts.MenuItem(r, m.v1Admin, m.v1App, m.v1Model)
	}

	listURL, impl, err := m.adminSite.ModelURL(m.GetObject(), admin2.URL_INDEX)
	if err != nil || !impl {
		return nil
	}

	var menuLabel string
	if m.opts.MenuLabel != nil {
		menuLabel = m.opts.MenuLabel(r.Context())
	} else {
		menuLabel = m.GetLabel(r.Context())
	}

	var menuIcon templ.Component
	if m.opts.MenuIcon != nil {
		menuIcon = templ.Raw(m.opts.MenuIcon(r.Context()))
	}

	return &menu.Item{
		Label:    menuLabel,
		Ordering: m.opts.MenuOrder,
		Logo:     menuIcon,
		Hidden: !permissions.HasObjectPermission(
			r, m.GetObject(), fmt.Sprintf("%s:view_list", m.adminSite.Name()),
		),
		Link: func() string {
			return listURL
		},
	}
}

func (m *compatModel) mergeLabels(viewLabels map[string]func(context.Context) string) map[string]func(context.Context) string {
	if len(m.opts.Labels) == 0 && len(viewLabels) == 0 {
		return nil
	}
	merged := make(map[string]func(context.Context) string, len(m.opts.Labels)+len(viewLabels))
	maps.Copy(merged, m.opts.Labels)
	maps.Copy(merged, viewLabels)
	return merged
}

func (m *compatModel) fieldLabelFn(viewLabels map[string]func(context.Context) string, field string) func(context.Context) string {
	if viewLabels != nil {
		if fn, ok := viewLabels[field]; ok && fn != nil {
			return fn
		}
	}
	if m.opts.Labels != nil {
		if fn, ok := m.opts.Labels[field]; ok && fn != nil {
			return fn
		}
	}
	return nil
}

func (m *compatModel) ListColumn(_ context.Context, field string) list.ListColumn[attrs.Definer] {
	if m.opts.ListView.Columns != nil {
		if col, ok := m.opts.ListView.Columns[field]; ok {
			return col
		}
	}

	labelFn := m.fieldLabelFn(m.opts.ListView.Labels, field)
	if labelFn == nil {
		if meta := attrs.GetModelMeta(m.GetObject()); meta != nil {
			if fd, ok := meta.Definitions().Field(field); ok {
				labelFn = fd.Label
			}
		}
	}
	if labelFn == nil {
		labelFn = func(context.Context) string { return field }
	}

	if m.opts.ListView.Format != nil {
		if formatFn, ok := m.opts.ListView.Format[field]; ok && formatFn != nil {
			return list.RenameColumn(list.Column[attrs.Definer](labelFn, func(_ *http.Request, defs attrs.Definitions, _ attrs.Definer) any {
				return formatFn(defs.Get(field))
			}), field)
		}
	}

	return list.Column[attrs.Definer](labelFn, field)
}

func (m *compatModel) listFields() admin2.FieldsView {
	fv := admin2.FieldsView{
		Fields:  m.opts.ListView.Fields,
		Exclude: m.opts.ListView.Exclude,
		Labels:  m.mergeLabels(m.opts.ListView.Labels),
	}
	if len(fv.Fields) == 0 {
		fv = admin2.FieldsViewDefaults(fv, m.GetObject(), func(fd attrs.FieldDefinition, _ attrs.Definer) bool {
			rel := fd.Rel()
			if rel == nil {
				return true
			}
			relType := rel.Type()
			return relType == attrs.RelManyToOne || (relType == attrs.RelOneToOne && rel.Through() == nil)
		})
	}
	return fv
}

func (m *compatModel) adaptBulkActions() []admin2.BulkAction[attrs.Definer] {
	if len(m.opts.ListView.BulkActions) == 0 {
		return nil
	}
	adapted := make([]admin2.BulkAction[attrs.Definer], 0, len(m.opts.ListView.BulkActions))
	for _, action := range m.opts.ListView.BulkActions {
		if action == nil {
			continue
		}
		if action == admin.BulkActionDelete {
			adapted = append(adapted, &compatBulkDeleteAction{opts: m.opts})
			continue
		}
		adapted = append(adapted, &compatBulkAction{
			action:  action,
			v1Admin: m.v1Admin,
			v1Model: m.v1Model,
		})
	}
	return adapted
}

func (m *compatModel) ListView(adminSite *admin2.Admin, _ admin2.Model) admin2.ListView {
	if m.opts.ListView.GetHandler != nil {
		return compatCustomView{
			BaseAdminView: admin2.BaseAdminView[admin2.Model]{
				Admin:       adminSite,
				Model:       m,
				Permissions: []string{fmt.Sprintf("%s:view_list", adminSite.Name())},
			},
			load: func(r *http.Request) (views.View, error) {
				return m.opts.ListView.GetHandler(m.v1Admin, m.v1App, m.v1Model), nil
			},
		}
	}

	var getQS func(r *http.Request, adminSite *admin2.Admin, model admin2.Model) *queries.QuerySet[attrs.Definer]
	if m.opts.ListView.GetQuerySet != nil {
		v1GetQS := m.opts.ListView.GetQuerySet
		getQS = func(r *http.Request, _ *admin2.Admin, _ admin2.Model) *queries.QuerySet[attrs.Definer] {
			return v1GetQS(r, m.v1Admin, m.v1App, m.v1Model)
		}
	}

	var getList func(r *http.Request, adminSite *admin2.Admin, model admin2.Model, results []attrs.Definer) (list.StringRenderer, error)
	if m.opts.ListView.GetList != nil {
		v1GetList := m.opts.ListView.GetList
		getList = func(r *http.Request, _ *admin2.Admin, _ admin2.Model, results []attrs.Definer) (list.StringRenderer, error) {
			return v1GetList(r, m.v1Admin, m.v1App, m.v1Model, results)
		}
	}

	return &admin2.AdminListView[attrs.Definer]{
		BaseAdminView: admin2.BaseAdminView[admin2.ListableModel[attrs.Definer]]{
			Admin: adminSite,
			Model: m,
		},
		FieldsView:  m.listFields(),
		PerPage:     m.opts.ListView.PerPage,
		BulkActions: m.adaptBulkActions(),
		GetQuerySet: getQS,
		Ordering:    m.opts.ListView.Ordering,
		Prefetch:    m.opts.ListView.Prefetch,
		Columns:     m.opts.ListView.Columns,
		Format:      m.opts.ListView.Format,
		Filters:     m.opts.ListView.Filters,
		GetList:     getList,
	}
}

func (m *compatModel) CreateView(adminSite *admin2.Admin, _ admin2.Model) admin2.CreateView {
	if m.opts.AddView.GetHandler != nil {
		return compatCustomView{
			BaseAdminView: admin2.BaseAdminView[admin2.Model]{
				Admin:       adminSite,
				Model:       m,
				Permissions: []string{fmt.Sprintf("%s:add", adminSite.Name())},
			},
			load: func(r *http.Request) (views.View, error) {
				reqCtx := context.Background()
				if r != nil {
					reqCtx = r.Context()
				}
				var inst attrs.Definer
				if ct := m.ContentType(); ct != nil {
					inst = attrs.NewObject[attrs.Definer](reqCtx, ct)
				} else {
					inst = attrs.NewObject[attrs.Definer](reqCtx, reflect.TypeOf(m.GetObject()))
				}
				return m.opts.AddView.GetHandler(m.v1Admin, m.v1App, m.v1Model, inst), nil
			},
		}
	}

	var defaultsFn func(r *http.Request, instance attrs.Definer, initial map[string]any)
	if m.opts.AddView.Defaults != nil {
		v1Defaults := m.opts.AddView.Defaults
		defaultsFn = func(r *http.Request, instance attrs.Definer, initial map[string]any) {
			v1Defaults(r, instance, m.opts.AddView, initial)
		}
	}

	return admin2.AdminCreateView[attrs.Definer]{
		BaseAdminView: admin2.BaseAdminView[admin2.CreateableModel]{
			Admin: adminSite,
			Model: m,
		},
		FieldsView: admin2.FieldsView{
			Fields:  m.opts.AddView.Fields,
			Exclude: m.opts.AddView.Exclude,
			Labels:  m.mergeLabels(m.opts.AddView.Labels),
		},
		Widgets:      m.opts.AddView.Widgets,
		Panels:       m.opts.AddView.Panels,
		GetForm:      m.opts.AddView.GetForm,
		FormInit:     m.opts.AddView.FormInit,
		SaveInstance: m.opts.AddView.SaveInstance,
		Defaults:     defaultsFn,
	}
}

func (m *compatModel) EditView(adminSite *admin2.Admin, _ admin2.Model) admin2.EditView {
	if m.opts.EditView.GetHandler != nil {
		return compatCustomView{
			BaseAdminView: admin2.BaseAdminView[admin2.Model]{
				Admin:       adminSite,
				Model:       m,
				Permissions: []string{fmt.Sprintf("%s:edit", adminSite.Name())},
			},
			loadInstance: func(r *http.Request) (attrs.Definer, error) {
				return m.loadInstanceForRequest(r)
			},
			loadWithInstance: func(r *http.Request, instance attrs.Definer) (views.View, error) {
				return m.opts.EditView.GetHandler(m.v1Admin, m.v1App, m.v1Model, instance), nil
			},
		}
	}

	var defaultsFn func(r *http.Request, instance attrs.Definer, initial map[string]any)
	if m.opts.EditView.Defaults != nil {
		v1Defaults := m.opts.EditView.Defaults
		defaultsFn = func(r *http.Request, instance attrs.Definer, initial map[string]any) {
			v1Defaults(r, instance, m.opts.EditView, initial)
		}
	}

	return admin2.AdminEditView[attrs.Definer]{
		BaseAdminView: admin2.BaseAdminView[admin2.EditableModel[attrs.Definer]]{
			Admin: adminSite,
			Model: m,
		},
		FieldsView: admin2.FieldsView{
			Fields:  m.opts.EditView.Fields,
			Exclude: m.opts.EditView.Exclude,
			Labels:  m.mergeLabels(m.opts.EditView.Labels),
		},
		Widgets:      m.opts.EditView.Widgets,
		Panels:       m.opts.EditView.Panels,
		GetForm:      m.opts.EditView.GetForm,
		FormInit:     m.opts.EditView.FormInit,
		SaveInstance: m.opts.EditView.SaveInstance,
		Defaults:     defaultsFn,
	}
}

func (m *compatModel) DeleteView(adminSite *admin2.Admin, _ admin2.Model) admin2.DeleteView {
	if m.opts.DeleteView.GetHandler != nil {
		return compatCustomView{
			BaseAdminView: admin2.BaseAdminView[admin2.Model]{
				Admin:       adminSite,
				Model:       m,
				Permissions: []string{fmt.Sprintf("%s:delete", adminSite.Name())},
			},
			loadInstance: func(r *http.Request) (attrs.Definer, error) {
				return m.loadInstanceForRequest(r)
			},
			loadWithInstance: func(r *http.Request, instance attrs.Definer) (views.View, error) {
				return m.opts.DeleteView.GetHandler(m.v1Admin, m.v1App, m.v1Model, []attrs.Definer{instance}), nil
			},
		}
	}

	return admin2.AdminDeleteView[attrs.Definer]{
		BaseAdminView: admin2.BaseAdminView[admin2.DeleteableModel[attrs.Definer]]{
			Admin: adminSite,
			Model: m,
		},
		DeleteInstances: m.opts.DeleteView.DeleteInstances,
	}
}

func (m *compatModel) BulkDeleteView(adminSite *admin2.Admin, _ admin2.Model) admin2.BulkDeleteView {
	return admin2.AdminBulkDeleteView[attrs.Definer]{
		BaseAdminView: admin2.BaseAdminView[admin2.BulkDeleteableModel]{
			Admin: adminSite,
			Model: m,
		},
		DeleteInstances: m.opts.DeleteView.DeleteInstances,
	}
}

func (m *compatModel) SearchOptions(r *http.Request) *searches.SearchOptions {
	src := m.opts.ListView.Search
	if src == nil {
		return nil
	}

	clone := *src
	if clone.Model == nil {
		clone.Model = m.GetObject()
	}
	if clone.PerPage == 0 {
		clone.PerPage = int(m.opts.ListView.PerPage)
	}
	if len(clone.ListFields) == 0 {
		clone.ListFields = m.opts.ListView.Fields
	}
	if clone.Order == 0 && m.v1App != nil {
		clone.Order = m.v1App.Options.MenuOrder
	}
	if clone.PluralLabel == nil {
		clone.PluralLabel = m.GetPluralLabel
	}
	if clone.AllowEdit == nil {
		clone.AllowEdit = func(req *http.Request) bool {
			return m.adminSite != nil &&
				!m.opts.DisallowEdit &&
				permissions.HasObjectPermission(req, m.GetObject(), fmt.Sprintf("%s:edit", m.adminSite.Name()))
		}
	}
	if clone.GetEditLink == nil {
		clone.GetEditLink = func(_ *http.Request, id any) string {
			if m.adminSite == nil {
				return ""
			}
			u, impl, err := m.adminSite.ModelURL(m.GetObject(), admin2.URL_EDIT, id)
			if !impl || err != nil {
				return ""
			}
			return u
		}
	}
	if clone.GetColumn == nil {
		clone.GetColumn = func(c context.Context, _ *searches.SearchOptions, field string) list.ListColumn[attrs.Definer] {
			return m.ListColumn(c, field)
		}
	}
	return &clone
}

func (m *compatModel) loadInstanceForRequest(r *http.Request) (attrs.Definer, error) {
	id := mux.Vars(r).Get("model_id")
	if id == "" {
		return nil, except.RaiseBadRequest(trans.T(r.Context(), "Model ID is required"))
	}
	instance, err := m.GetInstance(r.Context(), id)
	if err != nil {
		if except.GetServerError(err) != nil {
			return nil, err
		}
		if errors.Is(err, errors.NoRows) || errors.Is(err, sql.ErrNoRows) {
			return nil, except.RaiseNotFound(trans.T(r.Context(), "%s not found", m.GetLabel(r.Context())))
		}
		if errors.Is(err, errors.ValueError) || errors.Is(err, errors.FieldNull) {
			return nil, except.RaiseBadRequest(trans.T(r.Context(), "Invalid model ID"))
		}
		return nil, fmt.Errorf("failed to get instance: %w", err)
	}
	if instance == nil {
		return nil, except.RaiseNotFound(trans.T(r.Context(), "%s not found", m.GetLabel(r.Context())))
	}
	return instance, nil
}

type compatBulkAction struct {
	action  admin.BulkAction
	v1Admin *admin.AdminApplication
	v1Model *admin.ModelDefinition
}

func (b *compatBulkAction) Order() int {
	return b.action.Order()
}

func (b *compatBulkAction) Name() string {
	return b.action.Name()
}

func (b *compatBulkAction) Button() templ.Component {
	return b.action.Button()
}

func (b *compatBulkAction) HasPermission(r *http.Request, _ admin2.Model) bool {
	return b.action.HasPermission(r, b.v1Model)
}

func (b *compatBulkAction) Execute(w http.ResponseWriter, r *http.Request, _ admin2.Model, qs *queries.QuerySet[attrs.Definer]) (int, error) {
	return b.action.Execute(w, r, b.v1Model, qs)
}

type compatBulkDeleteAction struct {
	opts admin.ModelOptions
}

func (b *compatBulkDeleteAction) Order() int {
	return admin.BulkActionDelete.Order()
}

func (b *compatBulkDeleteAction) Name() string {
	return admin.BulkActionDelete.Name()
}

func (b *compatBulkDeleteAction) Button() templ.Component {
	return admin.BulkActionDelete.Button()
}

func (b *compatBulkDeleteAction) HasPermission(r *http.Request, model admin2.Model) bool {
	if b.opts.DisallowDelete {
		return false
	}
	adminSite := admin2.AdminFromContext(r.Context())
	if adminSite == nil {
		return false
	}
	return permissions.HasPermission(r, fmt.Sprintf("%s:delete", adminSite.Name()))
}

func (b *compatBulkDeleteAction) Execute(w http.ResponseWriter, r *http.Request, model admin2.Model, qs *queries.QuerySet[attrs.Definer]) (int, error) {
	adminSite := admin2.AdminFromContext(r.Context())
	if adminSite == nil {
		return 0, fmt.Errorf("compat: missing admin2 site in context")
	}

	bulkDeleteURL, impl, err := adminSite.ModelURL(model.GetObject(), admin2.URL_BULK_DELETE)
	if !impl || err != nil {
		return 0, fmt.Errorf("compat: failed to reverse bulk_delete URL for %s: %w", model.GetName(), err)
	}

	primary := attrs.GetModelMeta(model.GetObject()).Definitions().Primary()
	rowCnt, rowIter, err := qs.Select(primary.Name()).IterAll()
	if err != nil {
		return 0, err
	}

	values := make([]string, 0, rowCnt)
	for row, err := range rowIter {
		if err != nil {
			return 0, err
		}
		val, err := attrs.Define(qs.Context(), row.Object).Primary().Value()
		if err != nil {
			return 0, err
		}
		values = append(values, attrs.ToString(val))
	}

	q := url.Values{
		"pk_list": values,
		"next":    []string{r.URL.RequestURI()},
	}
	http.Redirect(w, r, fmt.Sprintf("%s?%s", bulkDeleteURL, q.Encode()), http.StatusSeeOther)
	return 0, nil
}

type compatInstanceContextKey struct{}

type compatCustomView struct {
	admin2.BaseAdminView[admin2.Model]
	load             func(r *http.Request) (views.View, error)
	loadInstance     func(r *http.Request) (attrs.Definer, error)
	loadWithInstance func(r *http.Request, instance attrs.Definer) (views.View, error)
}

func (v compatCustomView) ServeXXX(http.ResponseWriter, *http.Request) {}

func (v compatCustomView) Setup(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
	if v.loadInstance != nil {
		instance, err := v.loadInstance(r)
		if err != nil {
			v.HandleError(w, r, err, http.StatusInternalServerError)
			return nil, nil
		}
		if len(v.Permissions) > 0 && !permissions.HasObjectPermission(r, instance, v.Permissions...) {
			v.Admin.Redirects.Login(w, r, r.URL.Path)
			return nil, nil
		}
		return w, r.WithContext(context.WithValue(r.Context(), compatInstanceContextKey{}, instance))
	}

	var obj attrs.Definer
	if v.Model != nil {
		obj = v.Model.GetObject()
	}
	if len(v.Permissions) > 0 && !permissions.HasObjectPermission(r, obj, v.Permissions...) {
		v.Admin.Redirects.Login(w, r, r.URL.Path)
		return nil, nil
	}
	return w, r
}

func (v compatCustomView) Bind(_ http.ResponseWriter, r *http.Request) (views.View, error) {
	if v.loadWithInstance != nil {
		instance, _ := r.Context().Value(compatInstanceContextKey{}).(attrs.Definer)
		return v.loadWithInstance(r, instance)
	}
	return v.load(r)
}
