package admin

import (
	"context"
	"database/sql"
	stderrors "errors"
	"fmt"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
)

const defaultEditTemplateName = "admin/views/models/edit.tmpl"

var (
	_ EditView                     = AdminEditView[attrs.Definer]{}
	_ EditView                     = (*AdminEditView[attrs.Definer])(nil)
	_ ModelFormView[attrs.Definer] = AdminEditView[attrs.Definer]{}
	_ ModelFormView[attrs.Definer] = (*AdminEditView[attrs.Definer])(nil)
	_ views.BindableView           = AdminEditView[attrs.Definer]{}
	_ views.BindableView           = (*AdminEditView[attrs.Definer])(nil)
	_ views.MethodsView            = AdminEditView[attrs.Definer]{}
	_ views.ErrorHandler           = AdminEditView[attrs.Definer]{}
)

type AdminEditView[T attrs.Definer] struct {
	BaseAdminView[EditableModel[T]]
	FieldsView

	// TemplateName overrides the default "admin/views/models/edit.tmpl" template.
	TemplateName string

	// Widgets defines custom form widgets keyed by field name.
	Widgets map[string]widgets.Widget

	// Panels configures the admin form layout panels.
	// When empty, falls back to the model's GetEditPanels() []panels.Panel method if defined.
	Panels []panels.Panel

	// GetInstance overrides how the model instance is loaded from the route's model_id.
	GetInstance func(r *http.Request, adminSite *Admin, model EditableModel[T], id string) (T, error)

	// GetForm overrides how the underlying modelforms.ModelForm[T] is constructed.
	GetForm func(r *http.Request, instance T, fields []string) modelforms.ModelForm[T]

	// GetHandler overrides the entire edit view after permission checks succeed.
	GetHandler func(r *http.Request, instance T) views.View

	// FormInit runs after the ModelForm is constructed to allow custom initialization.
	FormInit func(instance T, form modelforms.ModelForm[T])

	// SaveInstance overrides how the model instance is persisted on save.
	SaveInstance func(ctx context.Context, instance T) error

	// Defaults populates or modifies initial form values before rendering/binding.
	Defaults func(r *http.Request, instance T, initial map[string]any)

	// ChangeContext allows customizing the template context before rendering.
	ChangeContext func(r *http.Request, instance T, context ctx.Context) (ctx.Context, error)

	// OnSuccess runs after save and HOOK_MODEL_EDIT.
	// Return true if the callback wrote the response (skipping the default message & redirect).
	OnSuccess func(w http.ResponseWriter, r *http.Request, instance T, form *panels.PanelForm[modelforms.ModelForm[T], T]) bool
}

func (v AdminEditView[T]) ServeXXX(w http.ResponseWriter, req *http.Request) {}

func (v AdminEditView[T]) Methods() []string {
	return []string{http.MethodGet, http.MethodPost}
}

func (v AdminEditView[T]) formSpec(adminSite *Admin) adminFormSpec[T] {
	tplName := v.TemplateName
	if tplName == "" {
		tplName = defaultEditTemplateName
	}
	return adminFormSpec[T]{
		admin:         adminSite,
		model:         v.Model,
		permissions:   v.Permissions,
		defaultPerm:   "edit",
		fieldsView:    v.FieldsView,
		templateName:  tplName,
		widgets:       v.Widgets,
		panels:        v.Panels,
		panelMethod:   "GetEditPanels",
		getForm:       v.GetForm,
		getHandler:    v.GetHandler,
		formInit:      v.FormInit,
		saveInstance:  v.SaveInstance,
		defaults:      v.Defaults,
		changeContext: v.ChangeContext,
		onSuccess:     v.OnSuccess,
		titleFn: func(c context.Context) string {
			return trans.T(c, "Edit %s", v.Model.GetLabel(c))
		},
		successHook: HOOK_MODEL_EDIT,
	}
}

func (v AdminEditView[T]) loadInstance(req *http.Request, adminSite *Admin) (T, error) {
	var zero T
	id := mux.Vars(req).Get("model_id")
	if id == "" {
		return zero, except.RaiseBadRequest(trans.T(req.Context(), "Model ID is required"))
	}

	var (
		instance T
		err      error
	)
	if v.GetInstance != nil {
		instance, err = v.GetInstance(req, adminSite, v.Model, id)
	} else {
		instance, err = v.Model.GetInstance(req.Context(), id)
	}
	if err != nil {
		if except.GetServerError(err) != nil {
			return zero, err
		}
		if stderrors.Is(err, errors.NoRows) || stderrors.Is(err, sql.ErrNoRows) {
			return zero, except.RaiseNotFound(trans.T(req.Context(), "%s not found", v.Model.GetLabel(req.Context())))
		}
		if stderrors.Is(err, errors.ValueError) || stderrors.Is(err, errors.FieldNull) {
			return zero, except.RaiseBadRequest(trans.T(req.Context(), "Invalid model ID"))
		}
		return zero, fmt.Errorf("failed to get instance: %w", err)
	}
	if isNilValue(instance) {
		return zero, except.RaiseNotFound(trans.T(req.Context(), "%s not found", v.Model.GetLabel(req.Context())))
	}
	return instance, nil
}

func (v AdminEditView[T]) ModelForm(r *http.Request, instance T, fields ...string) modelforms.ModelForm[T] {
	adminSite := v.Admin
	if adminSite == nil && r != nil {
		adminSite = AdminFromContext(r.Context())
	}
	return v.formSpec(adminSite).modelForm(r, instance, fields...)
}

func (v AdminEditView[T]) GetPanels(instance T) []panels.Panel {
	return v.formSpec(v.Admin).getPanels(instance)
}

func (v AdminEditView[T]) Bind(w http.ResponseWriter, req *http.Request) (views.View, error) {
	adminSite := v.Admin
	if adminSite == nil {
		adminSite = AdminFromContext(req.Context())
	}
	if adminSite == nil || isNilValue(v.Model) {
		return nil, except.RaiseInternalServerError("Edit view is missing Admin or Model")
	}
	instance, err := v.loadInstance(req, adminSite)
	if err != nil {
		// Redirect unauthorized callers to login when instance loading fails so unprivileged users cannot probe record existence.
		perms := v.Permissions
		if len(perms) == 0 {
			perms = []string{fmt.Sprintf("%s:edit", adminSite.name)}
		}
		if !permissions.HasObjectPermission(req, v.Model.GetObject(), perms...) {
			return &deniedRedirectView{admin: adminSite}, nil
		}
		return nil, err
	}
	return v.formSpec(adminSite).bind(instance), nil
}
