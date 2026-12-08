package admin

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/filters"
	"github.com/Nigel2392/go-django/internal/sets"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/builder"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/mux/v2"
	"github.com/a-h/templ"
)

var (
	_ ModelConfig                    = LegacyModelOptions[attrs.Definer]{}
	_ ModelConfig                    = (*LegacyModelOptions[attrs.Definer])(nil)
	_ ModelConfig                    = (*ModelDefinition[attrs.Definer])(nil)
	_ Model                          = (*ModelDefinition[attrs.Definer])(nil)
	_ RoutableModel                  = (*ModelDefinition[attrs.Definer])(nil)
	_ CheckableModel                 = (*ModelDefinition[attrs.Definer])(nil)
	_ OnRegisterModel                = (*ModelDefinition[attrs.Definer])(nil)
	_ SearchableModel                = (*ModelDefinition[attrs.Definer])(nil)
	_ CreateableModel                = (*ModelDefinition[attrs.Definer])(nil)
	_ BulkDeleteableModel            = (*ModelDefinition[attrs.Definer])(nil)
	_ CRUDModel[attrs.Definer]       = (*modelDefinitionCRUD[attrs.Definer])(nil)
	_ ListableModel[attrs.Definer]   = (*modelDefinitionCRUD[attrs.Definer])(nil)
	_ EditableModel[attrs.Definer]   = (*modelDefinitionCRUD[attrs.Definer])(nil)
	_ DeleteableModel[attrs.Definer] = (*modelDefinitionCRUD[attrs.Definer])(nil)
)

// Basic options for a model-based view which includes a form.
type ViewOptions struct {
	// Fields to include for the model in the view
	Fields []string

	// Fields to exclude from the model in the view
	Exclude []string

	// Labels for the fields in the view
	//
	// This is a map of field name to a function that returns the label for the field.
	//
	// Allowing for custom labels for fields in the view.
	Labels map[string]func(ctx context.Context) string

	// Permissions overrides the default permission(s) checked by this view.
	Permissions []string
}

// Options for a model-specific form view.
type FormViewOptions[T attrs.Definer] struct {
	ViewOptions

	// Widgets are used to define the widgets for the fields in the form.
	//
	// This allows for custom rendering logic of the fields in the form.
	Widgets map[string]widgets.Widget

	// GetForm is a function that returns a modelform.ModelForm for the model.
	GetForm func(req *http.Request, instance T, fields []string) modelforms.ModelForm[T]

	// FormInit is a function that can be used to initialize the form.
	//
	// This may be useful for providing custom form initialization logic.
	FormInit func(instance T, form modelforms.ModelForm[T])

	// GetHandler is a function that returns a views.View for the model.
	//
	// This allows you to have full control over the view used for saving the model.
	//
	// This does mean that any logic provided by the admin when saving the model should be implemented by the developer.
	GetHandler func(adminSite *Admin, app App, model *ModelDefinition[T], instance T) views.View

	// A custom function for saving the instance.
	//
	// This function will be called when the form is saved and allows for custom logic to be executed when saving the instance.
	SaveInstance func(context.Context, T) error

	// A function to provide default values to the admin form
	Defaults func(req *http.Request, instance T, opts FormViewOptions[T], initial map[string]any)

	// Panels are used to group fields in the form.
	//
	// This allows for a more simple, maintainable and organized form layout.
	Panels []panels.Panel
}

func (o *FormViewOptions[T]) SetupDefaults(mdl attrs.Definer, nameOfMethod string) {
	if len(o.Fields) > 0 && len(o.Exclude) > 0 {
		assert.Fail("Fields and Exclude cannot be used together")
	}
	if len(o.Panels) > 0 {
		return
	}
	if method, ok := attrs.Method[func() []panels.Panel](mdl, nameOfMethod); ok {
		o.Panels = method()
		return
	}
	if method, ok := attrs.Method[func() panels.Panel](mdl, nameOfMethod); ok {
		o.Panels = []panels.Panel{method()}
	}
}

type ListViewOptions[T attrs.Definer] struct {
	ViewOptions

	// PerPage is the number of items to show per page.
	//
	// This is used for pagination in the list view.
	PerPage uint64

	// Ordering is used to define the default ordering of the list view.
	Ordering []string

	// BulkActions is a list of actions that can be performed in bulk.
	BulkActions []BulkAction[T]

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

	// Search are options to configure the search functionality for the list view.
	Search *searches.SearchOptions

	// GetList returns a new StringRenderer which can render the results of the list view.
	GetList func(r *http.Request, adminSite *Admin, app App, model *ModelDefinition[T], results []T) (list.StringRenderer, error)

	// GetTemplate returns the required templates to render the view.
	GetTemplate func(r *http.Request, adminSite *Admin, app App, model *ModelDefinition[T]) []string

	// GetHandler is a function that returns a views.View for the model.
	//
	// This allows you to have full control over the view used for listing the models.
	//
	// This does mean that any logic provided by the admin when listing the models should be implemented by the developer.
	GetHandler func(adminSite *Admin, app App, model *ModelDefinition[T], v *AdminListView[T]) views.View

	// GetQuerySet is a function that returns a queries.QuerySet to use for the list view.
	GetQuerySet func(r *http.Request, adminSite *Admin, app App, model *ModelDefinition[T]) *queries.QuerySet[T]

	// Prefetch is used to define the prefetching options for the list view.
	Prefetch searches.Prefetch
}

type DeleteViewOptions[T attrs.Definer] struct {
	// Permissions overrides the default permission(s) checked by the delete view.
	Permissions []string

	// BulkPermissions overrides the default permission(s) checked by the bulk delete view.
	BulkPermissions []string

	// TemplateName overrides the default delete confirmation template.
	TemplateName string

	// GetHandler is a function that returns a views.View for the model.
	//
	// This allows you to have full control over the view used for deleting the model.
	//
	// This does mean that any logic provided by the admin when deleting the model should be implemented by the developer.
	GetHandler func(adminSite *Admin, app App, model *ModelDefinition[T], instances []T) views.View

	// DeleteInstance is a function that deletes the instance.
	//
	// This allows for custom logic to be executed when deleting the instance.
	DeleteInstances func(context.Context, []T) error
}

func viewDefaults(o *ViewOptions, mdl any, check func(attrs.FieldDefinition, attrs.Definer) bool) {
	if len(o.Fields) > 0 && len(o.Exclude) > 0 {
		assert.Fail("Fields and Exclude cannot be used together")
	}
	if len(o.Fields) == 0 {
		var exclMap = make(map[string]struct{}, len(o.Exclude))
		for _, field := range o.Exclude {
			exclMap[field] = struct{}{}
		}

		var meta = attrs.GetModelMeta(mdl)
		var defs = meta.Definitions()
		var fields = defs.Fields()
		o.Fields = make([]string, 0, len(fields))
		for _, field := range fields {
			if _, ok := exclMap[field.Name()]; ok {
				continue
			}

			if check != nil && !check(field, mdl.(attrs.Definer)) {
				continue
			}

			o.Fields = append(
				o.Fields,
				field.Name(),
			)
		}
	}
}

type LegacyModelOptions[T attrs.Definer] struct {
	// Name is the name of the model.
	//
	// This is used for the model's name in the admin.
	Name string

	// MenuIcon is a function that returns the icon for the model in the admin menu.
	//
	// This should return an HTML element, I.E. "<svg>...</svg>".
	MenuIcon func(ctx context.Context) string

	// MenuOrder is the order of the model in the admin menu.
	MenuOrder int

	// MenuLabel is the label for the model in the admin menu.
	//
	// This is used for the model's label in the admin.
	MenuLabel func(ctx context.Context) string

	// MenuItem is a function to retrieve a menu item for model options
	MenuItem func(r *http.Request, adminSite *Admin, app App, model *ModelDefinition[T]) menu.MenuItem

	// DisallowList is a flag that determines if the model should be disallowed from being listed.
	//
	// This is used to prevent the model from being listed in the admin.
	DisallowList bool

	// DisallowCreate is a flag that determines if the model should be disallowed from being created.
	//
	// This is used to prevent the model from being created in the admin.
	DisallowCreate bool

	// DisallowEdit is a flag that determines if the model should be disallowed from being edited.
	//
	// This is used to prevent the model from being edited in the admin.
	DisallowEdit bool

	// DisallowDelete is a flag that determines if the model should be disallowed from being deleted.
	//
	// This is used to prevent the model from being deleted in the admin.
	DisallowDelete bool

	// AddView is the options for the add view of the model.
	//
	// This allows for custom creation logic and formatting form fields / layout.
	AddView FormViewOptions[T]

	// EditView is the options for the edit view of the model.
	//
	// This allows for custom editing logic and formatting form fields / layout.
	EditView FormViewOptions[T]

	// ListView is the options for the list view of the model.
	//
	// This allows for custom listing logic and formatting list columns.
	ListView ListViewOptions[T]

	// DeleteView is the options for the delete view of the model.
	//
	// Any custom logic for deleting the model should be implemented here.
	DeleteView DeleteViewOptions[T]

	// RegisterToAdminMenu is a flag that determines if the model should be automatically registered to the admin menu.
	RegisterToAdminMenu any

	Routing func(mux.Multiplexer, *Admin, App, *ModelDefinition[T])

	// Labels for the fields in the model.
	//
	// This provides a simple top- level override for the labels of the fields in the model.
	//
	// Any custom labels for fields implemented in the AddView, EditView or ListView will take precedence over these labels.
	Labels map[string]func(ctx context.Context) string

	// Model is the object that the above- defined options are for.
	Model T

	URLBuilders httputils.URLBuilders
}

func (m LegacyModelOptions[T]) Bind(adminSite *Admin, app App) (Model, error) {
	return bindLegacyModel(adminSite, app, nil, m)
}

// A struct which is mainly used internally (but can be used by third parties)
// to easily work with models in admin views.
type ModelDefinition[T attrs.Definer] struct {
	LegacyModelOptions[T]
	_rModel  reflect.Type
	_cType   *contenttypes.ContentTypeDefinition
	admin    *Admin
	app      App
	urlStore URLStore
}

func (m *ModelDefinition[T]) Bind(adminSite *Admin, app App) (Model, error) {
	if m == nil {
		return nil, errors.ValueError.Wrap("nil *ModelDefinition")
	}
	return bindLegacyModel(adminSite, app, m, m.LegacyModelOptions)
}

func bindLegacyModel[T attrs.Definer](adminSite *Admin, app App, existing *ModelDefinition[T], opts LegacyModelOptions[T]) (Model, error) {
	var rt = reflect.TypeOf(opts.Model)
	if rt == nil {
		rt = reflect.TypeFor[T]()
	}
	if rt == nil {
		return nil, errors.ValueError.Wrapf("nil Model in ModelOptions %q", opts.Name)
	}
	if rt.Kind() == reflect.Ptr {
		rt = rt.Elem()
	}
	if rt.Kind() != reflect.Struct || rt.NumField() == 0 {
		return nil, errors.TypeMismatch.Wrap("Model must be a valid struct type with fields defined")
	}

	if attrs.IsZero(opts.Model) {
		opts.Model = reflect.New(rt).Interface().(T)
	}

	var cType = contenttypes.DefinitionForObject(opts.Model)
	if cType == nil {
		return nil, errors.InvalidContentType.Wrapf(
			"Model %T must have a registered content type definition",
			opts.Model,
		)
	}

	def := existing
	if def == nil {
		def = &ModelDefinition[T]{LegacyModelOptions: opts}
	} else {
		def.Model = opts.Model
	}
	def._rModel = rt
	def._cType = cType
	def.admin = adminSite
	def.app = app
	return &modelDefinitionCRUD[T]{ModelDefinition: def}, nil
}

func unwrapModelDefinition(model Model) *ModelDefinition[attrs.Definer] {
	switch m := model.(type) {
	case *ModelDefinition[attrs.Definer]:
		return m
	case *modelDefinitionCRUD[attrs.Definer]:
		return m.ModelDefinition
	default:
		return nil
	}
}

func (o *ModelDefinition[T]) SetV1Metadata(app App, rModel reflect.Type, cType *contenttypes.ContentTypeDefinition) {
	o._rModel = rModel
	o._cType = cType
	if app != nil && o.app == nil {
		o.app = app
	}
}

func (o *ModelDefinition[T]) AppDef() *AppDefinition {
	ad, _ := o.app.(*AppDefinition)
	return ad
}

func (o *ModelDefinition[T]) EditContext(key string, c ctx.Context) {
	var rq = c.(ctx.ContextWithRequest)
	c.Set(key, &WrappedModelDefinition[T]{
		Wrapped: o,
		Context: rq.Request().Context(),
	})
}

func (o *ModelDefinition[T]) rModel() reflect.Type {
	if o._rModel == nil {
		o._rModel = reflect.TypeOf(o.Model)
	}
	return o._rModel
}

func (o *ModelDefinition[T]) cType() *contenttypes.ContentTypeDefinition {
	if o._cType == nil && !attrs.IsZero(o.Model) {
		o._cType = contenttypes.DefinitionForObject(o.Model)
	}
	return o._cType
}

func (o *ModelDefinition[T]) App() App {
	if o.app != nil {
		return o.app
	}
	return nil
}

// Returns a new instance of the model.
//
// This works the same as calling `reflect.New` on the model type.
func (o *ModelDefinition[T]) NewInstance() T {
	return attrs.NewObject[T](context.Background(), o.rModel())
}

func (o *ModelDefinition[T]) GetName() string {
	if o.Name == "" {
		return attrs.ColumnName(o.cType().Name())
	}
	return o.Name
}

func (m *ModelDefinition[T]) GetObject() attrs.Definer {
	return m.Model
}

func (o *ModelDefinition[T]) Label(ctx context.Context) string {
	return o.cType().Label(ctx)
}

func (o *ModelDefinition[T]) GetLabel(ctx context.Context) string {
	return o.Label(ctx)
}

func (o *ModelDefinition[T]) PluralLabel(ctx context.Context) string {
	return o.cType().PluralLabel(ctx)
}

func (o *ModelDefinition[T]) GetPluralLabel(ctx context.Context) string {
	return o.PluralLabel(ctx)
}

func (o *ModelDefinition[T]) TypeName() string {
	return o.cType().ContentType().ShortTypeName()
}

func (o *ModelDefinition[T]) ContentType() contenttypes.ContentType {
	return o.cType().ContentType()
}

// PermissionTester returns a model-scoped permission tester that resolves bare capabilities and configured view permissions.
func (m *ModelDefinition[T]) PermissionTester() permissions.PermissionTester {
	return &modelPermissionTester{
		adminSite: m.admin,
		model:     m,
		resolveView: func(a *Admin, capability string) []string {
			switch capability {
			case PERM_VIEW_LIST:
				return m.ListView.Permissions
			case PERM_ADD:
				return m.AddView.Permissions
			case PERM_EDIT:
				return m.EditView.Permissions
			case PERM_DELETE:
				return m.DeleteView.Permissions
			case PERM_BULK_DELETE:
				if len(m.DeleteView.BulkPermissions) > 0 {
					return m.DeleteView.BulkPermissions
				}
				if len(m.DeleteView.Permissions) > 0 && a != nil {
					return append(slices.Clone(m.DeleteView.Permissions), a.Permission(PERM_BULK_ACTIONS))
				}
			}
			return nil
		},
	}
}

func (o *ModelDefinition[T]) GetMenuLabel(ctx context.Context) string {
	if o.MenuLabel != nil {
		return o.MenuLabel(ctx)
	}
	return o.Label(ctx)
}

func (m *ModelDefinition[T]) StoreURLTypeForConstant(adminConstant, urlRouteName string) {
	m.urlStore.StoreURLTypeForConstant(adminConstant, urlRouteName)
}

func (m *ModelDefinition[T]) URLTypeForConstant(adminConstant string) (urlRouteName string, found bool) {
	return m.urlStore.URLTypeForConstant(adminConstant)
}

func (m *ModelDefinition[T]) CanBuildModelURL(_ any, viewName string) bool {
	switch viewName {
	case URL_INDEX:
		return !m.DisallowList
	case URL_ADD:
		return !m.DisallowCreate
	case URL_EDIT:
		return !m.DisallowEdit
	case URL_DELETE, URL_BULK_DELETE:
		return !m.DisallowDelete
	}
	return false
}

func (m *ModelDefinition[T]) BuildModelURL(sb builder.Builder, model any, viewName string, args ...any) {
	if !m.CanBuildModelURL(model, viewName) {
		sb.AddError(errors.NotImplemented)
		return
	}

	sb.WriteString(m.GetName())
	switch viewName {
	case URL_INDEX:
	case URL_ADD:
		sb.WriteString(mux.NAME_SEPARATOR + URL_ADD)
	case URL_EDIT:
		sb.WriteString(mux.NAME_SEPARATOR + URL_EDIT)
		sb.AddVar(args...)
	case URL_DELETE:
		sb.WriteString(mux.NAME_SEPARATOR + URL_DELETE)
		sb.AddVar(args...)
	case URL_BULK_DELETE:
		sb.WriteString(mux.NAME_SEPARATOR + URL_BULK_DELETE)
	}
}

func (m *ModelDefinition[T]) GetMenuItem(r *http.Request) menu.MenuItem {
	switch v := m.RegisterToAdminMenu.(type) {
	case nil:
		return nil
	case bool:
		if !v {
			return nil
		}
	}

	if m.MenuItem != nil {
		return m.MenuItem(r, m.admin, m.app, m)
	}

	if m.admin == nil || m.DisallowList {
		return nil
	}

	listURL, impl, err := m.admin.ModelURL(m, URL_INDEX)
	if err != nil || !impl {
		return nil
	}

	var menuIcon templ.Component
	if m.MenuIcon != nil {
		menuIcon = templ.Raw(m.MenuIcon(r.Context()))
	}

	return &menu.Item{
		Label:    m.GetMenuLabel(r.Context()),
		Ordering: m.MenuOrder,
		Logo:     menuIcon,
		// Check list visibility through the model's PermissionTester so custom ListView permissions are honored.
		Hidden: !m.PermissionTester().HasPermission(r, PERM_VIEW_LIST),
		Link: func() string {
			return listURL
		},
	}
}

func (m *ModelDefinition[T]) BuildRouting(rt mux.Multiplexer) {
	crud := &modelDefinitionCRUD[T]{ModelDefinition: m}

	var listHandler http.Handler
	if !m.DisallowList {
		listHandler = views.Serve(crud.ListView(m.admin, crud))
	}

	modelRoute := rt.Handle(
		mux.ANY,
		fmt.Sprintf("/%s/", m.GetName()),
		listHandler,
		m.GetName(),
	)

	modelViewEmbedders.Call(crud, m.admin, rt)

	if !m.DisallowCreate {
		modelRoute.Get("add/", views.Serve(m.CreateView(m.admin, crud)), URL_ADD)
		modelRoute.Post("add/", views.Serve(m.CreateView(m.admin, crud)))
	}
	if !m.DisallowEdit {
		modelRoute.Get("edit/<<model_id>>/", views.Serve(crud.EditView(m.admin, crud)), URL_EDIT)
		modelRoute.Post("edit/<<model_id>>/", views.Serve(crud.EditView(m.admin, crud)))
	}
	if !m.DisallowDelete {
		modelRoute.Get("delete/<<model_id>>/", views.Serve(crud.DeleteView(m.admin, crud)), URL_DELETE)
		modelRoute.Post("delete/<<model_id>>/", views.Serve(crud.DeleteView(m.admin, crud)))
		modelRoute.Get("delete/", views.Serve(m.BulkDeleteView(m.admin, crud)), URL_BULK_DELETE)
		modelRoute.Post("delete/", views.Serve(m.BulkDeleteView(m.admin, crud)))
	}

	if m.Routing != nil {
		m.Routing(modelRoute, m.admin, m.app, m)
	}

	if m.URLBuilders != nil {
		// Use buildModelURLBuilders so mounted choosers inherit this admin site's and model's permission rules.
		if err := buildModelURLBuilders(m.admin, crud, modelRoute, m.URLBuilders, m); err != nil {
			panic(fmt.Errorf("failed to build routes for chooser of %T: %w", m.Model, err))
		}
	}
}

func (o *ModelDefinition[T]) GetColumn(ctx context.Context, opts ListViewOptions[T], field string) list.ListColumn[T] {
	if opts.Columns != nil {
		if col, ok := opts.Columns[field]; ok {
			return col
		}
	}
	return list.Column[T](
		o.FieldLabel(opts.ViewOptions, field, field),
		o.FormatColumn(field),
	)
}

func (o *ModelDefinition[T]) FieldLabel(opts ViewOptions, field string, default_ string) func(ctx context.Context) string {
	if opts.Labels != nil {
		if label, ok := opts.Labels[field]; ok {
			return label
		}
	}
	if o.Labels != nil {
		if label, ok := o.Labels[field]; ok {
			return label
		}
	}
	return func(ctx context.Context) string {
		return default_
	}
}

func (o *ModelDefinition[T]) FormatColumn(field string) any {
	if o.ListView.Format == nil {
		return field
	}
	format, ok := o.ListView.Format[field]
	if !ok {
		return field
	}
	return func(_ *http.Request, defs attrs.Definitions, _ T) interface{} {
		return format(defs.Get(field))
	}
}

func (m *ModelDefinition[T]) ListColumn(_ context.Context, field string) list.ListColumn[T] {
	if m.ListView.Columns != nil {
		if col, ok := m.ListView.Columns[field]; ok {
			return col
		}
	}

	var labelFn func(context.Context) string
	if m.ListView.Labels != nil {
		labelFn = m.ListView.Labels[field]
	}
	if labelFn == nil && m.Labels != nil {
		labelFn = m.Labels[field]
	}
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

	if m.ListView.Format != nil {
		if formatFn, ok := m.ListView.Format[field]; ok && formatFn != nil {
			return list.RenameColumn(list.Column[T](labelFn, func(_ *http.Request, defs attrs.Definitions, _ T) any {
				return formatFn(defs.Get(field))
			}), field)
		}
	}

	return list.Column[T](labelFn, field)
}

func (m *ModelDefinition[T]) ModelFields(opts ViewOptions, instance attrs.Definer) []attrs.Field {
	var defs = attrs.Define(context.Background(), instance)
	if len(opts.Fields) == 0 {
		return defs.Fields()
	}

	var (
		fields = make([]attrs.Field, len(opts.Fields))
		ok     bool
	)

	for i, name := range opts.Fields {
		fields[i], ok = defs.Field(name)
		assert.True(ok, "Field %s not found in model %s", name, m.GetName())
	}

	return fields
}

func (m *ModelDefinition[T]) GetInstance(ctx context.Context, identifier any) (T, error) {
	var zero T
	var instance, err = m.cType().Instance(ctx, identifier)
	if err != nil {
		return zero, err
	}
	if instance == nil {
		return zero, nil
	}
	typed, ok := instance.(T)
	if !ok {
		return zero, errors.TypeMismatch.Wrapf("expected instance of type %T, got %T", zero, instance)
	}
	return typed, nil
}

func (m *ModelDefinition[T]) OnRegister(_ App) {
	m.AddView.SetupDefaults(m.Model, "GetAddPanels")
	m.EditView.SetupDefaults(m.Model, "GetEditPanels")
	viewDefaults(&m.ListView.ViewOptions, m.Model, func(fd attrs.FieldDefinition, _ attrs.Definer) bool {
		var rel = fd.Rel()
		if rel == nil {
			return true
		}
		var relType = rel.Type()
		var relThrough = rel.Through()
		return relType == attrs.RelManyToOne || (relType == attrs.RelOneToOne && relThrough == nil)
	})
}

func (m *ModelDefinition[T]) Check(ctx context.Context) []checks.Message {
	var messages = make([]checks.Message, 0, 2)

	if !m.DisallowCreate && m.AddView.GetHandler == nil && len(m.AddView.Fields) == 0 && len(m.AddView.Exclude) == 0 && len(m.AddView.Panels) == 0 {
		messages = append(messages, checks.Warning(
			"admin.models.add_view.panels",
			"Model has no fields or panels defined for AddView",
			m.GetName(),
		))
	}

	if !m.DisallowEdit && m.EditView.GetHandler == nil && len(m.EditView.Fields) == 0 && len(m.EditView.Exclude) == 0 && len(m.EditView.Panels) == 0 {
		messages = append(messages, checks.Warning(
			"admin.models.edit_view.panels",
			"Model has no fields or panels defined for EditView",
			m.GetName(),
		))
	}

	if m.ListView.GetHandler == nil && len(m.ListView.Columns) == 0 && len(m.ListView.Fields) == 0 && len(m.ListView.Exclude) == 0 {
		messages = append(messages, checks.Warning(
			"admin.models.list_view.panels",
			"Model has no fields or panels defined for ListView",
			m.GetName(),
		))
	}

	var noFormFieldCheck = func(optName string, opt ViewOptions) {
		var noFormFields = sets.NewOrderedSet[string]()
		for _, field := range m.ModelFields(opt, attrs.NewObject[attrs.Definer](ctx, m.Model)) {
			if field.FormField() == nil {
				noFormFields.Add(field.Name())
			}
		}
		if noFormFields.Len() > 0 {
			messages = append(messages, checks.Warningf(
				fmt.Sprintf("admin.models.formfields.%s", optName),
				"Model has fields without formfields: %s",
				m.GetName(),
				fmt.Sprintf("Provide a list of fields to the '%s' form options that exclude the named fields.", optName),
				strings.Join(noFormFields.Values(), ", "),
			))
		}
	}

	if !m.DisallowCreate {
		noFormFieldCheck("add", m.AddView.ViewOptions)
	}
	if !m.DisallowEdit {
		noFormFieldCheck("edit", m.AddView.ViewOptions)
	}

	return messages
}

func (m *ModelDefinition[T]) mergeLabels(viewLabels map[string]func(context.Context) string) map[string]func(context.Context) string {
	if len(m.Labels) == 0 && len(viewLabels) == 0 {
		return nil
	}
	merged := make(map[string]func(context.Context) string, len(m.Labels)+len(viewLabels))
	maps.Copy(merged, m.Labels)
	maps.Copy(merged, viewLabels)
	return merged
}

func (m *ModelDefinition[T]) listFields() FieldsView {
	fv := FieldsView{
		Fields:  m.ListView.Fields,
		Exclude: m.ListView.Exclude,
		Labels:  m.mergeLabels(m.ListView.Labels),
	}
	if len(fv.Fields) == 0 {
		fv = FieldsViewDefaults(fv, m.GetObject(), func(fd attrs.FieldDefinition, _ attrs.Definer) bool {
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

func (m *ModelDefinition[T]) CreateView(adminSite *Admin, mdl Model) CreateView {
	var getHandler func(r *http.Request, instance T) views.View
	if m.AddView.GetHandler != nil {
		v1GetHandler := m.AddView.GetHandler
		getHandler = func(_ *http.Request, instance T) views.View {
			return v1GetHandler(m.admin, m.app, m, instance)
		}
	}

	var defaultsFn func(r *http.Request, instance T, initial map[string]any)
	if m.AddView.Defaults != nil {
		v1Defaults := m.AddView.Defaults
		defaultsFn = func(r *http.Request, instance T, initial map[string]any) {
			v1Defaults(r, instance, m.AddView, initial)
		}
	}

	return AdminCreateView[T]{
		BaseAdminView: BaseAdminView[CreateableModel]{
			Admin:       adminSite,
			Model:       m,
			Permissions: m.AddView.Permissions,
		},
		FieldsView: FieldsView{
			Fields:  m.AddView.Fields,
			Exclude: m.AddView.Exclude,
			Labels:  m.mergeLabels(m.AddView.Labels),
		},
		Widgets:      m.AddView.Widgets,
		Panels:       m.AddView.Panels,
		GetForm:      m.AddView.GetForm,
		GetHandler:   getHandler,
		FormInit:     m.AddView.FormInit,
		SaveInstance: m.AddView.SaveInstance,
		Defaults:     defaultsFn,
	}
}

func (m *ModelDefinition[T]) BulkDeleteView(adminSite *Admin, mdl Model) BulkDeleteView {
	var getHandler func(r *http.Request, instances []T) views.View
	if m.DeleteView.GetHandler != nil {
		v1GetHandler := m.DeleteView.GetHandler
		getHandler = func(_ *http.Request, instances []T) views.View {
			return v1GetHandler(m.admin, m.app, m, instances)
		}
	}

	var getQS func(r *http.Request, adminSite *Admin, model Model) *queries.QuerySet[T]
	if m.ListView.GetQuerySet != nil {
		v1GetQS := m.ListView.GetQuerySet
		getQS = func(r *http.Request, _ *Admin, _ Model) *queries.QuerySet[T] {
			return v1GetQS(r, m.admin, m.app, m)
		}
	}

	// Derive bulk delete permissions from custom delete permissions when BulkPermissions is not explicitly overridden.
	bulkPerms := m.DeleteView.BulkPermissions
	if len(bulkPerms) == 0 && len(m.DeleteView.Permissions) > 0 {
		bulkPerms = append(slices.Clone(m.DeleteView.Permissions), adminSite.Permission(PERM_BULK_ACTIONS))
	}

	return AdminBulkDeleteView[T]{
		BaseAdminView: BaseAdminView[BulkDeleteableModel]{
			Admin:       adminSite,
			Model:       m,
			Permissions: bulkPerms,
		},
		GetQuerySet:     getQS,
		TemplateName:    m.DeleteView.TemplateName,
		Prefetch:        m.ListView.Prefetch,
		GetHandler:      getHandler,
		DeleteInstances: m.DeleteView.DeleteInstances,
	}
}

func (m *ModelDefinition[T]) SearchOptions(_ *http.Request) *searches.SearchOptions {
	src := m.ListView.Search
	if src == nil {
		return nil
	}

	clone := *src
	if clone.Model == nil {
		clone.Model = m.GetObject()
	}
	if clone.PerPage == 0 {
		clone.PerPage = int(m.ListView.PerPage)
	}
	if len(clone.ListFields) == 0 {
		clone.ListFields = m.listFields().Fields
	}
	if clone.Order == 0 {
		if ad := m.AppDef(); ad != nil {
			clone.Order = ad.Options.MenuOrder
		}
	}
	if clone.PluralLabel == nil {
		clone.PluralLabel = m.GetPluralLabel
	}
	if len(clone.Prefetch.SelectRelated) == 0 {
		clone.Prefetch.SelectRelated = m.ListView.Prefetch.SelectRelated
	}
	if len(clone.Prefetch.PrefetchRelated) == 0 {
		clone.Prefetch.PrefetchRelated = m.ListView.Prefetch.PrefetchRelated
	}
	if clone.QuerySet == nil && m.ListView.GetQuerySet != nil {
		v1GetQS := m.ListView.GetQuerySet
		clone.QuerySet = func(req *http.Request) *queries.QuerySet[attrs.Definer] {
			qs := v1GetQS(req, m.admin, m.app, m)
			if defQS, ok := any(qs).(*queries.QuerySet[attrs.Definer]); ok {
				return defQS
			}
			return queries.ChangeObjectsType[T, attrs.Definer](qs)
		}
	}
	if clone.GetList == nil && m.ListView.GetList != nil {
		v1GetList := m.ListView.GetList
		clone.GetList = func(b *searches.BoundSearchView, list []attrs.Definer, columns []list.ListColumn[attrs.Definer]) (list.StringRenderer, error) {
			typed := make([]T, len(list))
			for i, r := range list {
				typed[i] = r.(T)
			}
			return v1GetList(b.R, m.admin, m.app, m, typed)
		}
	}
	if clone.AllowEdit == nil {
		clone.AllowEdit = func(req *http.Request) bool {
			// Gate search edit links through the model's PermissionTester so custom EditView permissions are honored.
			return m.admin != nil &&
				!m.DisallowEdit &&
				m.PermissionTester().HasPermission(req, PERM_EDIT)
		}
	}
	if clone.GetEditLink == nil {
		clone.GetEditLink = func(_ *http.Request, id any) string {
			if m.admin == nil {
				return ""
			}
			u, impl, err := m.admin.ModelURL(m.GetObject(), URL_EDIT, id)
			if !impl || err != nil {
				return ""
			}
			return u
		}
	}
	if clone.GetColumn == nil {
		clone.GetColumn = func(c context.Context, _ *searches.SearchOptions, field string) list.ListColumn[attrs.Definer] {
			col := m.ListColumn(c, field)
			if defCol, ok := any(col).(list.ListColumn[attrs.Definer]); ok {
				return defCol
			}
			return list.Column[attrs.Definer](m.FieldLabel(m.ListView.ViewOptions, field, field), field)
		}
	}
	// Gate model search visibility by custom ListView permissions via the model's PermissionTester when configured.
	if len(m.ListView.Permissions) > 0 {
		origSearchable := clone.Searchable
		clone.Searchable = func(req *http.Request) bool {
			if !m.PermissionTester().HasPermission(req, PERM_VIEW_LIST) {
				return false
			}
			if origSearchable != nil {
				return origSearchable(req)
			}
			return true
		}
	}
	return &clone
}

// modelDefinitionCRUD provides the ListView, EditView, and DeleteView methods
// required by ListableModel[T], EditableModel[T], and DeleteableModel[T]
// without colliding with ModelDefinition's exported ListView/EditView/DeleteView fields.
type modelDefinitionCRUD[T attrs.Definer] struct {
	*ModelDefinition[T]
}

func (m *modelDefinitionCRUD[T]) ListView(adminSite *Admin, _ Model) ListView {
	def := m.ModelDefinition
	var getHandler func(r *http.Request, v *AdminListView[T]) views.View
	if def.ListView.GetHandler != nil {
		v1GetHandler := def.ListView.GetHandler
		getHandler = func(_ *http.Request, v *AdminListView[T]) views.View {
			return v1GetHandler(def.admin, def.app, def, v)
		}
	}

	var getQS func(r *http.Request, adminSite *Admin, model Model) *queries.QuerySet[T]
	if def.ListView.GetQuerySet != nil {
		v1GetQS := def.ListView.GetQuerySet
		getQS = func(r *http.Request, _ *Admin, _ Model) *queries.QuerySet[T] {
			return v1GetQS(r, def.admin, def.app, def)
		}
	}

	var getList func(r *http.Request, adminSite *Admin, model Model, results []T) (list.StringRenderer, error)
	if def.ListView.GetList != nil {
		v1GetList := def.ListView.GetList
		getList = func(r *http.Request, _ *Admin, _ Model, results []T) (list.StringRenderer, error) {
			return v1GetList(r, def.admin, def.app, def, results)
		}
	}

	var getTemplate func(r *http.Request, adminSite *Admin, model Model) []string
	if def.ListView.GetTemplate != nil {
		v1GetTpl := def.ListView.GetTemplate
		getTemplate = func(r *http.Request, _ *Admin, _ Model) []string {
			return v1GetTpl(r, def.admin, def.app, def)
		}
	}

	return &AdminListView[T]{
		BaseAdminView: BaseAdminView[ListableModel[T]]{
			Admin:       adminSite,
			Model:       m,
			Permissions: def.ListView.Permissions,
		},
		FieldsView:  def.listFields(),
		PerPage:     def.ListView.PerPage,
		BulkActions: def.ListView.BulkActions,
		GetQuerySet: getQS,
		Ordering:    def.ListView.Ordering,
		Prefetch:    def.ListView.Prefetch,
		Columns:     def.ListView.Columns,
		Format:      def.ListView.Format,
		Filters:     def.ListView.Filters,
		GetHandler:  getHandler,
		GetList:     getList,
		GetTemplate: getTemplate,
	}
}

func (m *modelDefinitionCRUD[T]) EditView(adminSite *Admin, _ Model) EditView {
	def := m.ModelDefinition
	var getHandler func(r *http.Request, instance T) views.View
	if def.EditView.GetHandler != nil {
		v1GetHandler := def.EditView.GetHandler
		getHandler = func(_ *http.Request, instance T) views.View {
			return v1GetHandler(def.admin, def.app, def, instance)
		}
	}

	var defaultsFn func(r *http.Request, instance T, initial map[string]any)
	if def.EditView.Defaults != nil {
		v1Defaults := def.EditView.Defaults
		defaultsFn = func(r *http.Request, instance T, initial map[string]any) {
			v1Defaults(r, instance, def.EditView, initial)
		}
	}

	return AdminEditView[T]{
		BaseAdminView: BaseAdminView[EditableModel[T]]{
			Admin:       adminSite,
			Model:       m,
			Permissions: def.EditView.Permissions,
		},
		FieldsView: FieldsView{
			Fields:  def.EditView.Fields,
			Exclude: def.EditView.Exclude,
			Labels:  def.mergeLabels(def.EditView.Labels),
		},
		Widgets:      def.EditView.Widgets,
		Panels:       def.EditView.Panels,
		GetForm:      def.EditView.GetForm,
		GetHandler:   getHandler,
		FormInit:     def.EditView.FormInit,
		SaveInstance: def.EditView.SaveInstance,
		Defaults:     defaultsFn,
	}
}

func (m *modelDefinitionCRUD[T]) DeleteView(adminSite *Admin, _ Model) DeleteView {
	def := m.ModelDefinition
	var getHandler func(r *http.Request, instances []T) views.View
	if def.DeleteView.GetHandler != nil {
		v1GetHandler := def.DeleteView.GetHandler
		getHandler = func(_ *http.Request, instances []T) views.View {
			return v1GetHandler(def.admin, def.app, def, instances)
		}
	}

	return AdminDeleteView[T]{
		BaseAdminView: BaseAdminView[DeleteableModel[T]]{
			Admin:       adminSite,
			Model:       m,
			Permissions: def.DeleteView.Permissions,
		},
		TemplateName:    def.DeleteView.TemplateName,
		GetHandler:      getHandler,
		DeleteInstances: def.DeleteView.DeleteInstances,
	}
}

type WrappedModelDefinition[T attrs.Definer] struct {
	Wrapped *ModelDefinition[T]
	Context context.Context
}

func (o *WrappedModelDefinition[T]) GetName() string {
	return o.Wrapped.GetName()
}

func (o *WrappedModelDefinition[T]) App() App {
	return o.Wrapped.App()
}

func (o *WrappedModelDefinition[T]) GetLabel(c context.Context) string {
	return o.Wrapped.GetLabel(c)
}

func (o *WrappedModelDefinition[T]) GetPluralLabel(c context.Context) string {
	return o.Wrapped.GetPluralLabel(c)
}

func (o *WrappedModelDefinition[T]) GetObject() attrs.Definer {
	return o.Wrapped.GetObject()
}

func (o *WrappedModelDefinition[T]) GetMenuItem(r *http.Request) menu.MenuItem {
	return o.Wrapped.GetMenuItem(r)
}

func (o *WrappedModelDefinition[T]) ContentType() contenttypes.ContentType {
	return o.Wrapped.ContentType()
}

// PermissionTester delegates permission checks to the wrapped ModelDefinition so model-scoped rules remain consistent.
func (o *WrappedModelDefinition[T]) PermissionTester() permissions.PermissionTester {
	return o.Wrapped.PermissionTester()
}

func (o *WrappedModelDefinition[T]) CanBuildModelURL(model any, viewName string) bool {
	return o.Wrapped.CanBuildModelURL(model, viewName)
}

func (o *WrappedModelDefinition[T]) BuildModelURL(sb builder.Builder, model any, viewName string, args ...any) {
	o.Wrapped.BuildModelURL(sb, model, viewName, args...)
}

func (o *WrappedModelDefinition[T]) BuildRouting(rt mux.Multiplexer) {
	o.Wrapped.BuildRouting(rt)
}

func (o *WrappedModelDefinition[T]) TypeName() string {
	return o.Wrapped.TypeName()
}

func (o *WrappedModelDefinition[T]) NewInstance() T {
	return o.Wrapped.NewInstance()
}

func (o *WrappedModelDefinition[T]) Label() string {
	return o.Wrapped.Label(o.Context)
}

func (o *WrappedModelDefinition[T]) PluralLabel() string {
	return o.Wrapped.PluralLabel(o.Context)
}

func (o *WrappedModelDefinition[T]) DisallowCreate() bool {
	return o.Wrapped.DisallowCreate
}

func (o *WrappedModelDefinition[T]) DisallowEdit() bool {
	return o.Wrapped.DisallowEdit
}

func (o *WrappedModelDefinition[T]) DisallowDelete() bool {
	return o.Wrapped.DisallowDelete
}

func (o *WrappedModelDefinition[T]) DisallowList() bool {
	return o.Wrapped.DisallowList
}

func (o *WrappedModelDefinition[T]) AllowBulkActions() bool {
	return len(o.Wrapped.ListView.BulkActions) > 0
}

func (o *WrappedModelDefinition[T]) BulkActions() []BulkAction[T] {
	return o.Wrapped.ListView.BulkActions
}

func (o *WrappedModelDefinition[T]) MenuLabel() string {
	return o.Wrapped.MenuLabel(o.Context)
}

func (o *WrappedModelDefinition[T]) MenuIcon() string {
	return o.Wrapped.MenuIcon(o.Context)
}
