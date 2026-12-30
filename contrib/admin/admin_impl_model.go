package admin

import (
	"context"
	"fmt"
	"net/http"
	"reflect"

	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/builder"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/versatile/embedders"
	"github.com/a-h/templ"
)

// NOT IMPLEMENTED
//	func (o *ModelDefinition) GetColumn(ctx context.Context, opts ListViewOptions, field string) list.ListColumn[attrs.Definer] {
//		if opts.Columns != nil {
//			var col, ok = opts.Columns[field]
//			if ok {
//				return col
//			}
//		}
//		return list.Column[attrs.Definer](
//			o.GetLabel(opts.ViewOptions, field, field),
//			o.FormatColumn(field),
//		)
//	}

type ModelMenuOptions struct {
	Icon    func(context.Context) string
	Label   func(context.Context) string
	Order   int
	Exclude bool
}

type ModelOptions[T attrs.Definer] struct {
	Model        T
	NameOverride string
	Label        any
	PluralLabel  any
	Menu         ModelMenuOptions
	GetMenuItem  func(*http.Request, Model) menu.MenuItem
	URLBuilders  httputils.URLBuilders // See [httputils.URLBuilders] interface
	BindModel    func(admin *Admin, app App, base *OptionsModel[T]) (Model, error)
}

func (m ModelOptions[T]) Bind(admin *Admin, app App) (model Model, err error) {
	var rt = reflect.TypeFor[T]()
	if rt.Kind() == reflect.Ptr {
		rt = rt.Elem()
	}

	if rt.Kind() != reflect.Struct || rt.NumField() == 0 {
		return nil, errors.TypeMismatch.Wrap("Model must be a valid struct type with fields defined")
	}

	if attrs.IsZero(m.Model) {
		m.Model = reflect.New(rt).Interface().(T)
	}

	var cType = contenttypes.DefinitionForObject(
		m.Model,
	)

	if cType == nil {
		return nil, errors.InvalidContentType.Wrapf(
			"Model %T must have a registered content type definition",
			m.Model,
		)
	}

	var ct = cType.ContentType()
	var name = m.NameOverride
	if name == "" {
		name = attrs.ColumnName(ct.Model())
	}

	var base = &OptionsModel[T]{
		Options:     m,
		name:        name,
		app:         app,
		admin:       admin,
		contentDef:  cType,
		contentType: ct,
	}

	if m.BindModel != nil {
		model, err = m.BindModel(admin, app, base)
	} else {
		model = base
	}

	// ensure the base model can still reference any wrappers that contain it
	base.this = model

	if err != nil {
		return nil, errors.Wrapf(
			err, "error during bind of model %T in app %q",
			m.Model, app.GetName(),
		)
	}

	return model, nil
}

type OptionsModel[T attrs.Definer] struct {
	URLStore

	Options ModelOptions[T]

	name        string
	app         App
	admin       *Admin
	contentDef  *contenttypes.ContentTypeDefinition
	contentType contenttypes.ContentType
	this        Model
}

func (o *OptionsModel[T]) App() App { return o.app }

func (o *OptionsModel[T]) GetName() string { return o.name }

func (o *OptionsModel[T]) GetObject() attrs.Definer {
	return o.Options.Model
}

func (o *OptionsModel[T]) GetLabel(ctx context.Context) string {
	t, ok := trans.GetText(ctx, o.Options.Label)
	if ok {
		return t
	}
	return o.contentDef.Label(ctx)
}

func (o *OptionsModel[T]) GetPluralLabel(ctx context.Context) string {
	t, ok := trans.GetText(ctx, o.Options.PluralLabel)
	if ok {
		return t
	}
	return o.contentDef.PluralLabel(ctx)
}

func (o *OptionsModel[T]) GetMenuItem(r *http.Request) (item menu.MenuItem) {
	if o.Options.Menu.Exclude {
		return nil
	}

	if o.Options.GetMenuItem != nil {
		item = o.Options.GetMenuItem(r, o)
	}

	if item != nil {
		return item
	}

	var listUrl, impl, err = o.admin.ModelURL(o.this, URL_INDEX)
	if err != nil {
		logger.Errorf(r.Context(),

			"error during menu item retrieval of model %T in app %q: %v",
			o.Options.Model, o.app.GetName(), err,
		)
		return nil
	}

	if !impl {
		return nil
	}

	var menuLabel, ok = trans.GetText(
		r.Context(),
		o.Options.Menu.Label,
	)
	if !ok {
		menuLabel = o.GetLabel(r.Context())
	}

	var menuIcon templ.Component
	if o.Options.Menu.Icon != nil {
		menuIcon = templ.Raw(
			o.Options.Menu.Icon(r.Context()),
		)
	}

	return &menu.Item{
		Label:    menuLabel,
		Ordering: o.Options.Menu.Order,
		Logo:     menuIcon,
		// Check list visibility through the model's PermissionTester so custom ListView permissions are honored.
		Hidden: !o.PermissionTester().HasPermission(r, PERM_VIEW_LIST),
		Link: func() string {
			return listUrl
		},
	}
}

func (o *OptionsModel[T]) ContentType() contenttypes.ContentType {
	return o.contentType
}

// PermissionTester returns a model-scoped permission tester that resolves bare capabilities and custom view permissions.
func (o *OptionsModel[T]) PermissionTester() permissions.PermissionTester {
	this := o.this
	if this == nil {
		this = o
	}
	return &modelPermissionTester{
		adminSite: o.admin,
		model:     this,
		resolveView: func(a *Admin, capability string) []string {
			if a == nil {
				return nil
			}
			switch capability {
			case PERM_VIEW_LIST:
				if listable, ok := this.(ListableModel[T]); ok {
					return viewPermissionsFrom(listable.ListView(a, this))
				}
			case PERM_ADD:
				if creatable, ok := this.(CreateableModel); ok {
					return viewPermissionsFrom(creatable.CreateView(a, this))
				}
			case PERM_EDIT:
				if editable, ok := this.(EditableModel[T]); ok {
					return viewPermissionsFrom(editable.EditView(a, this))
				}
			case PERM_DELETE:
				if deletable, ok := this.(DeleteableModel[T]); ok {
					return viewPermissionsFrom(deletable.DeleteView(a, this))
				}
			case PERM_BULK_DELETE:
				if bulkDeletable, ok := this.(BulkDeleteableModel); ok {
					return viewPermissionsFrom(bulkDeletable.BulkDeleteView(a, this))
				}
			}
			return nil
		},
	}
}

func (o *OptionsModel[T]) GetInstance(ctx context.Context, identifier any) (T, error) {
	var zero T
	var instance, err = o.contentDef.Instance(ctx, identifier)
	if err != nil {
		return zero, err
	}
	if instance == nil {
		return zero, nil
	}
	typed, ok := instance.(T)
	if !ok {
		return zero, errors.TypeMismatch.Wrapf(
			"expected instance of type %T, got %T", zero, instance,
		)
	}
	return typed, nil
}

func implements[T any](v any) bool {
	_, ok := v.(T)
	return ok
}

const (
	URL_INDEX       = "index"
	URL_ADD         = "add"
	URL_EDIT        = "edit"
	URL_DELETE      = "delete"
	URL_BULK_DELETE = "bulk_delete"
)

var modelViewEmbedders = embedders.Registry[func(*Admin, mux.Multiplexer) error](
	embedders.Names("RegisterAdminViews"),
	embedders.OnlyDirectEmbedders(true),
	embedders.Arg(false, reflect.TypeFor[*Admin]()),
	embedders.EmbedValue(false, embedders.Ascend[RoutableModel](1)),
	embedders.Arg(false, reflect.TypeFor[mux.Multiplexer]()),
)

func (o *OptionsModel[T]) CanBuildModelURL(model any, viewName string) bool {
	this := o.this
	if this == nil {
		this = o
	}
	switch {
	case viewName == URL_INDEX && implements[ListableModel[T]](this):
		return true
	case viewName == URL_ADD && implements[CreateableModel](this):
		return true
	case viewName == URL_EDIT && implements[EditableModel[T]](this):
		return true
	case viewName == URL_DELETE && implements[DeleteableModel[T]](this):
		return true
	case viewName == URL_BULK_DELETE && implements[BulkDeleteableModel](this):
		return true
	}
	return false
}

func (o *OptionsModel[T]) BuildModelURL(sb builder.Builder, model any, viewName string, args ...any) {
	if !o.CanBuildModelURL(model, viewName) {
		sb.AddError(errors.NotImplemented)
		return
	}

	sb.WriteString(o.name)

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

func (o *OptionsModel[T]) BuildRouting(rt mux.Multiplexer) {
	this := o.this
	if this == nil {
		this = o
	}

	var listHandler http.Handler
	if listable, ok := this.(ListableModel[T]); ok {
		listHandler = views.Serve(listable.ListView(o.admin, this))
	}

	modelRoute := rt.Handle(
		mux.ANY,
		fmt.Sprintf("/%s/", o.name),
		listHandler,
		o.name,
	)

	modelViewEmbedders.Call(this, o.admin, rt)

	if creatable, ok := this.(CreateableModel); ok {
		modelRoute.Get("add/", views.Serve(creatable.CreateView(o.admin, this)), URL_ADD)
		modelRoute.Post("add/", views.Serve(creatable.CreateView(o.admin, this)))
	}

	if editable, ok := this.(EditableModel[T]); ok {
		modelRoute.Get("edit/<<model_id>>/", views.Serve(editable.EditView(o.admin, this)), URL_EDIT)
		modelRoute.Post("edit/<<model_id>>/", views.Serve(editable.EditView(o.admin, this)))
	}

	if deletable, ok := this.(DeleteableModel[T]); ok {
		modelRoute.Get("delete/<<model_id>>/", views.Serve(deletable.DeleteView(o.admin, this)), URL_DELETE)
		modelRoute.Post("delete/<<model_id>>/", views.Serve(deletable.DeleteView(o.admin, this)))
	}

	if bulkDeletable, ok := this.(BulkDeleteableModel); ok {
		modelRoute.Get("delete/", views.Serve(bulkDeletable.BulkDeleteView(o.admin, this)), URL_BULK_DELETE)
		modelRoute.Post("delete/", views.Serve(bulkDeletable.BulkDeleteView(o.admin, this)))
	}

	if o.Options.URLBuilders != nil {
		// Use buildModelURLBuilders so mounted choosers inherit this admin site's and model's permission rules.
		if err := buildModelURLBuilders(o.admin, this, modelRoute, o.Options.URLBuilders, o); err != nil {
			panic(fmt.Errorf("failed to build routes for chooser of %T: %w", o.Options.Model, err))
		}
	}
}
