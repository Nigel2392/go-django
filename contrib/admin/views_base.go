package admin

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"github.com/Nigel2392/go-django/src/models"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/versatile/embedders"
)

type BaseAdminMixinView[T attrs.Definer, MODEL Model] struct {
	BaseAdminView[MODEL]
	FiltersEmbedders       *embedders.MethodRegistry[View_List_FiltersEmbeddersFunc[T]]
	BulkActionsEmbedders   *embedders.MethodRegistry[View_List_BulkActionsEmbeddersFunc[T]]
	MixinEmbedders         *embedders.MethodRegistry[View_List_MixinEmbeddersFunc[T]]
	HeaderActionsEmbedders *embedders.MethodRegistry[View_List_HeaderActionsEmbeddersFunc[T]]
}

func (v *BaseAdminMixinView[T, M]) SetupForModel() {
	v.FiltersEmbedders = View_List_FiltersURLEmbedders(v.Model.GetObject().(T))
	v.BulkActionsEmbedders = View_List_BulkActionsEmbedders(v.Model.GetObject().(T))
	v.MixinEmbedders = View_List_MixinEmbedders(v.Model.GetObject().(T))
	v.HeaderActionsEmbedders = View_List_HeaderActionsEmbedders(v.Model.GetObject().(T))
}

func (v *BaseAdminMixinView[T, M]) Call[VALUE any](reg *embedders.MethodRegistry[embeddersFuncType[T, VALUE]], r *http.Request, instance attrs.Definer, val VALUE) error {
	if reg == nil {
		return nil
	}
	return reg.Call(
		instance,
		r,
		v.Admin,
		v.Model,
		v.Model.GetObject(),
		val,
	)
}

type BaseAdminView[MODEL Model] struct {
	Admin       *Admin
	Model       MODEL
	Permissions []string
}

// ViewPermissions exposes configured view permissions so wrappers and handlers can inspect and enforce them.
func (b BaseAdminView[MODEL]) ViewPermissions() []string {
	return b.Permissions
}

// deniedRedirectView redirects unauthorized requests to the admin login page when permission checks fail during Bind.
type deniedRedirectView struct {
	admin *Admin
}

func (*deniedRedirectView) ServeXXX(http.ResponseWriter, *http.Request) {}

func (v *deniedRedirectView) Setup(w http.ResponseWriter, req *http.Request) (http.ResponseWriter, *http.Request) {
	v.admin.Redirects.Login(w, req, req.URL.Path)
	return nil, nil
}

func (BaseAdminView[MODEL]) HandleError(_ http.ResponseWriter, _ *http.Request, err error, code int) {
	if serverErr := except.GetServerError(err); serverErr != nil {
		except.Fail(serverErr.StatusCode(), serverErr.UserMessage())
		return
	}
	except.Fail(code, err)
}

type FieldsView struct {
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
}

func FieldsViewDefaults(o FieldsView, mdl any, check func(attrs.FieldDefinition, attrs.Definer) bool) FieldsView {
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
	return o
}

type adminFormSpec[T attrs.Definer] struct {
	admin         *Admin
	model         Model
	permissions   []string
	defaultPerm   string
	fieldsView    FieldsView
	templateName  string
	widgets       map[string]widgets.Widget
	panels        []panels.Panel
	panelMethod   string
	getForm       func(r *http.Request, instance T, fields []string) modelforms.ModelForm[T]
	getHandler    func(r *http.Request, instance T) views.View
	formInit      func(instance T, form modelforms.ModelForm[T])
	saveInstance  func(ctx context.Context, instance T) error
	defaults      func(r *http.Request, instance T, initial map[string]any)
	changeContext func(r *http.Request, instance T, context ctx.Context) (ctx.Context, error)
	onSuccess     func(w http.ResponseWriter, r *http.Request, instance T, form *panels.PanelForm[modelforms.ModelForm[T], T]) bool
	titleFn       func(ctx context.Context) string
	successHook   hook[HookModelAdd]
}

func (s adminFormSpec[T]) resolveFieldNames(instance T, overrideFields ...string) []string {
	if len(overrideFields) > 0 {
		return overrideFields
	}
	if len(s.fieldsView.Fields) > 0 && len(s.fieldsView.Exclude) > 0 {
		assert.Fail("Fields and Exclude cannot be used together")
	}
	if len(s.fieldsView.Fields) > 0 {
		return s.fieldsView.Fields
	}
	return attrs.FieldNames(instance, s.fieldsView.Exclude)
}

func (s adminFormSpec[T]) fieldLabel(name string, field attrs.Field) func(context.Context) string {
	if s.fieldsView.Labels != nil {
		if labelFn, ok := s.fieldsView.Labels[name]; ok && labelFn != nil {
			return labelFn
		}
	}
	return field.Label
}

func (s adminFormSpec[T]) getPanels(instance T) []panels.Panel {
	if len(s.panels) > 0 {
		return s.panels
	}
	if s.panelMethod == "" {
		return nil
	}
	var target any = instance
	if isNilValue(instance) && !isNilValue(s.model) {
		target = s.model.GetObject()
	}
	if target == nil {
		return nil
	}
	if method, ok := attrs.Method[func() []panels.Panel](target, s.panelMethod); ok {
		return method()
	}
	return nil
}

func (s adminFormSpec[T]) modelForm(r *http.Request, instance T, overrideFields ...string) modelforms.ModelForm[T] {
	reqCtx := context.Background()
	if r != nil {
		reqCtx = r.Context()
	}
	adminSite := s.admin
	if adminSite == nil {
		adminSite = AdminFromContext(reqCtx)
	}
	if AdminFromContext(reqCtx) == nil && adminSite != nil {
		reqCtx = contextWith(reqCtx, contextKeyAdmin, adminSite)
	}

	fieldNames := s.resolveFieldNames(instance, overrideFields...)

	var form modelforms.ModelForm[T]
	if s.getForm != nil {
		form = s.getForm(r, instance, fieldNames)
		if len(overrideFields) > 0 {
			form.SetFields(overrideFields...)
		}
	} else if fd, ok := any(instance).(FormDefiner[T]); ok {
		form = fd.AdminForm(r, adminSite, s.model)
		switch {
		case len(overrideFields) > 0:
			form.SetFields(overrideFields...)
		case len(s.fieldsView.Fields) > 0:
			form.SetFields(s.fieldsView.Fields...)
		case len(s.fieldsView.Exclude) > 0:
			form.SetExclude(s.fieldsView.Exclude...)
		}
	} else {
		modelForm := modelforms.NewBaseModelForm(reqCtx, instance)
		defs := attrs.Define(reqCtx, instance)
		for _, name := range fieldNames {
			field, ok := defs.Field(name)
			if !ok {
				continue
			}
			formField := field.FormField()
			if formField == nil {
				continue
			}
			formField.SetLabel(s.fieldLabel(name, field))
			modelForm.AddField(name, formField)
		}
		modelForm.SetFields(fieldNames...)

		if s.saveInstance != nil {
			modelForm.SaveInstance = s.saveInstance
		} else {
			modelForm.SaveInstance = func(saveCtx context.Context, inst T) error {
				saved, err := models.SaveModel(saveCtx, inst)
				if err != nil {
					return err
				}
				if !saved {
					return errors.New(
						trans.T(saveCtx,
							"model %T not saved, model does not implement models.Saver interface",
							inst,
						),
					)
				}
				return nil
			}
		}
		form = modelForm
	}

	if s.formInit != nil {
		s.formInit(instance, form)
	}

	form.SetInstance(instance)

	for name, widget := range s.widgets {
		form.AddWidget(name, widget)
	}

	return form
}

type boundAdminFormView[T attrs.Definer] struct {
	*views.FormView[*panels.PanelForm[modelforms.ModelForm[T], T]]
	admin       *Admin
	instance    T
	permissions []string
	getHandler  func(r *http.Request, instance T) views.View
}

func (v *boundAdminFormView[T]) Setup(w http.ResponseWriter, req *http.Request) (http.ResponseWriter, *http.Request) {
	if AdminFromContext(req.Context()) == nil && v.admin != nil {
		req = req.WithContext(contextWith(req.Context(), contextKeyAdmin, v.admin))
	}
	if !permissions.HasObjectPermission(req, v.instance, v.permissions...) {
		v.admin.Redirects.Login(w, req, req.URL.Path)
		return nil, nil
	}
	if v.getHandler != nil {
		views.Serve(v.getHandler(req, v.instance)).ServeHTTP(w, req)
		return nil, nil
	}
	return w, req
}

func (s adminFormSpec[T]) bind(instance T) *boundAdminFormView[T] {
	perms := s.permissions
	if len(perms) == 0 {
		perms = []string{s.admin.Permission(s.defaultPerm)}
	}

	formView := &views.FormView[*panels.PanelForm[modelforms.ModelForm[T], T]]{
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: s.admin.name,
		TemplateName:    s.templateName,
		GetContextFn: func(req *http.Request) (ctx.Context, error) {
			var primary attrs.Field
			if !isNilValue(instance) {
				primary = attrs.Define(req.Context(), instance).Primary()
			}

			context := s.admin.NewContext(req, nil)
			context.Set("app", s.model.App())
			context.Set("model", s.model)
			context.Set("instance", instance)
			context.Set("primaryField", primary)

			if s.titleFn != nil {
				context.SetPage(PageOptions{
					TitleFn: s.titleFn,
				})
			}

			if next := req.URL.Query().Get("_next"); next != "" {
				context.Set("BackURL", next)
			}

			if s.changeContext != nil {
				return s.changeContext(req, instance, context)
			}

			return context, nil
		},
		GetFormFn: func(req *http.Request) *panels.PanelForm[modelforms.ModelForm[T], T] {
			form := s.modelForm(req, instance)
			adminForm := &panels.PanelForm[modelforms.ModelForm[T], T]{
				Form:    form,
				Panels:  slices.Clone(s.getPanels(instance)),
				Request: req,
			}
			adminForm.Load()
			return adminForm
		},
		GetInitialFn: func(req *http.Request) map[string]any {
			initial := make(map[string]any)
			if isNilValue(instance) {
				return initial
			}
			defs := attrs.Define(req.Context(), instance)
			for _, name := range s.resolveFieldNames(instance) {
				def, ok := defs.Field(name)
				if !ok {
					continue
				}
				val := def.GetValue()
				if attrs.IsZero(val) {
					initial[name] = def.GetDefault()
				} else {
					initial[name] = val
				}
			}
			if s.defaults != nil {
				s.defaults(req, instance, initial)
			}
			return initial
		},
		SuccessFn: func(w http.ResponseWriter, req *http.Request, form *panels.PanelForm[modelforms.ModelForm[T], T]) {
			savedInstance := form.Instance()
			except.Assert(
				!isNilValue(savedInstance),
				http.StatusInternalServerError,
				trans.T(req.Context(), "instance is nil after form submission"),
			)

			for hookFn := range s.successHook.Iter {
				hookFn(s.admin, req, s.model, savedInstance)
			}

			if s.onSuccess != nil && s.onSuccess(w, req, savedInstance, form) {
				return
			}

			messages.Success(req,
				trans.T(req.Context(),
					"Successfully saved %s (%v)",
					attrs.ToString(savedInstance),
					attrs.PrimaryKey(req.Context(), savedInstance),
				),
			)

			if nextURL := req.FormValue("_next"); nextURL != "" {
				http.Redirect(w, req, nextURL, http.StatusSeeOther)
				return
			}

			if listURL, impl, err := s.admin.ModelURL(s.model.GetObject(), URL_INDEX); impl && err == nil {
				http.Redirect(w, req, listURL, http.StatusSeeOther)
				return
			}

			http.Redirect(w, req, s.admin.Reverse("home"), http.StatusSeeOther)
		},
	}

	return &boundAdminFormView[T]{
		FormView:    formView,
		admin:       s.admin,
		instance:    instance,
		permissions: perms,
		getHandler:  s.getHandler,
	}
}
