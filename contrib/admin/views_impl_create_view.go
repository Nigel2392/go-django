package admin

import (
	"context"
	"net/http"
	"reflect"

	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/versatile/embedders"
)

const defaultCreateTemplateName = "admin/views/models/add.tmpl"

var (
	_ CreateView                   = AdminCreateView[attrs.Definer]{}
	_ CreateView                   = (*AdminCreateView[attrs.Definer])(nil)
	_ ModelFormView[attrs.Definer] = AdminCreateView[attrs.Definer]{}
	_ ModelFormView[attrs.Definer] = (*AdminCreateView[attrs.Definer])(nil)
	_ views.BindableView           = AdminCreateView[attrs.Definer]{}
	_ views.BindableView           = (*AdminCreateView[attrs.Definer])(nil)
	_ views.MethodsView            = AdminCreateView[attrs.Definer]{}
	_ views.ErrorHandler           = AdminCreateView[attrs.Definer]{}
)

type AdminCreateView[T attrs.Definer] struct {
	BaseAdminView[CreateableModel]
	FieldsView

	// TemplateName overrides the default "admin/views/models/add.tmpl" template.
	TemplateName string

	// Widgets defines custom form widgets keyed by field name.
	Widgets map[string]widgets.Widget

	// Panels configures the admin form layout panels.
	// When empty, falls back to the model's GetAddPanels() []panels.Panel method if defined.
	Panels []panels.Panel

	// NewInstance overrides how a fresh model instance is allocated for creation.
	NewInstance func(r *http.Request, adminSite *Admin, model CreateableModel) T

	// GetForm overrides how the underlying modelforms.ModelForm[T] is constructed.
	GetForm func(r *http.Request, instance T, fields []string) modelforms.ModelForm[T]

	// GetHandler overrides the entire create view after permission checks succeed.
	GetHandler func(r *http.Request, instance T) views.View

	// FormInit runs after the ModelForm is constructed to allow custom initialization.
	FormInit func(instance T, form modelforms.ModelForm[T])

	// SaveInstance overrides how the model instance is persisted on save.
	SaveInstance func(ctx context.Context, instance T) error

	// Defaults populates or modifies initial form values before rendering/binding.
	Defaults func(r *http.Request, instance T, initial map[string]any)

	// ChangeContext allows customizing the template context before rendering.
	ChangeContext func(r *http.Request, instance T, context ctx.Context) (ctx.Context, error)

	// OnSuccess runs after save and HOOK_MODEL_ADD.
	// Return true if the callback wrote the response (skipping the default message & redirect).
	OnSuccess func(w http.ResponseWriter, r *http.Request, instance T, form *panels.PanelForm[modelforms.ModelForm[T], T]) bool

	InitialDataEmbedders *embedders.MethodRegistry[View_Add_InitialDataEmbeddersFunc[T]]
}

func (v AdminCreateView[T]) ServeXXX(w http.ResponseWriter, req *http.Request) {}

func (v AdminCreateView[T]) ViewForServe() views.View {
	v.InitialDataEmbedders = View_Add_InitialDataEmbedders(v.Model.GetObject().(T))
	return v
}

func (v AdminCreateView[T]) Methods() []string {
	return []string{http.MethodGet, http.MethodPost}
}

func (v AdminCreateView[T]) formSpec(adminSite *Admin) adminFormSpec[T] {
	tplName := v.TemplateName
	if tplName == "" {
		tplName = defaultCreateTemplateName
	}
	return adminFormSpec[T]{
		admin:        adminSite,
		model:        v.Model,
		permissions:  v.Permissions,
		defaultPerm:  PERM_ADD,
		fieldsView:   v.FieldsView,
		templateName: tplName,
		widgets:      v.Widgets,
		panels:       v.Panels,
		panelMethod:  "GetAddPanels",
		getForm:      v.GetForm,
		getHandler:   v.GetHandler,
		formInit:     v.FormInit,
		saveInstance: v.SaveInstance,
		defaults: func(r *http.Request, instance T, initial map[string]any) {
			if v.InitialDataEmbedders != nil {
				err := v.InitialDataEmbedders.Call(
					instance,
					r,
					v.Admin,
					v.Model,
					instance,
					initial,
				)

				if err != nil {
					logger.Errorf("failed to call initial data embedders: %v", err)
					except.Fail(
						http.StatusInternalServerError,
						trans.T(r.Context(), "Failed to call initial data embedders"),
					)
					return
				}
			}

			if v.Defaults != nil {
				v.Defaults(r, instance, initial)
			}
		},
		changeContext: v.ChangeContext,
		onSuccess:     v.OnSuccess,
		titleFn: func(c context.Context) string {
			return trans.T(c, "Add %s", v.Model.GetLabel(c))
		},
		successHook: HOOK_MODEL_ADD,
	}
}

func (v AdminCreateView[T]) newInstance(req *http.Request, adminSite *Admin) T {
	if v.NewInstance != nil {
		return v.NewInstance(req, adminSite, v.Model)
	}
	reqCtx := context.Background()
	if req != nil {
		reqCtx = req.Context()
	}
	if ct := v.Model.ContentType(); ct != nil {
		return attrs.NewObject[T](reqCtx, ct)
	}
	return attrs.NewObject[T](reqCtx, reflect.TypeOf(v.Model.GetObject()))
}

func (v AdminCreateView[T]) ModelForm(r *http.Request, instance T, fields ...string) modelforms.ModelForm[T] {
	adminSite := v.Admin
	if adminSite == nil && r != nil {
		adminSite = AdminFromContext(r.Context())
	}
	return v.formSpec(adminSite).modelForm(r, instance, fields...)
}

func (v AdminCreateView[T]) GetPanels(instance T) []panels.Panel {
	return v.formSpec(v.Admin).getPanels(instance)
}

func (v AdminCreateView[T]) Bind(w http.ResponseWriter, req *http.Request) (views.View, error) {
	adminSite := v.Admin
	if adminSite == nil {
		adminSite = AdminFromContext(req.Context())
	}
	if adminSite == nil || isNilValue(v.Model) {
		return nil, except.RaiseInternalServerError("Create view is missing Admin or Model")
	}
	instance := v.newInstance(req, adminSite)
	return v.formSpec(adminSite).bind(instance), nil
}
