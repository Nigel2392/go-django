package panels

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"slices"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/forms"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/formsets"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"github.com/Nigel2392/go-django/src/models"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/versatile"
	"github.com/elliotchance/orderedmap/v2"
)

var (
	_ forms.Form                          = (*PanelForm[modelforms.ModelForm[attrs.Definer], attrs.Definer])(nil)
	_ modelforms.ModelForm[attrs.Definer] = (*PanelForm[modelforms.ModelForm[attrs.Definer], attrs.Definer])(nil)
)

var _ modelforms.ModelForm[attrs.Definer] = (*PanelForm[modelforms.ModelForm[attrs.Definer], attrs.Definer])(nil)

type PanelForm[T1 modelforms.ModelForm[T2], T2 attrs.Definer] struct {
	Form    T1
	Panels  []Panel
	Request *http.Request

	forms   FormSetMap
	formset formsets.ListFormSet[formsets.BaseFormSetForm]
}

func NewPanelForm[T1 modelforms.ModelForm[T2], T2 attrs.Definer](r *http.Request, form T1, panels ...Panel) *PanelForm[T1, T2] {
	return &PanelForm[T1, T2]{
		Form:    form,
		Panels:  panels,
		Request: r,
	}
}

func (a *PanelForm[T1, T2]) Unwrap() []any {
	var fs = a.FormSet()
	if fs == nil {
		return []any{a}
	}

	return []any{a, fs}
}

func (a *PanelForm[T1, T2]) EditContext(key string, context ctx.Context) {
	context.Set(key, a.BoundForm())
}

func (a *PanelForm[T1, T2]) Context() context.Context {
	return a.Form.Context()
}

func (a *PanelForm[T1, T2]) WithContext(ctx context.Context) {
	a.Form.WithContext(ctx)
	var formset = a.FormSet()
	if formset != nil {
		formset.WithContext(ctx)
	}
}

func (a *PanelForm[T1, T2]) Media() media.Media {
	var m = a.Form.Media()
	if fs := a.FormSet(); fs != nil {
		m = m.Merge(fs.Media())
	}
	return m
}
func (a *PanelForm[T1, T2]) Prefix() string {
	return a.Form.Prefix()
}
func (a *PanelForm[T1, T2]) SetPrefix(prefix string) {
	a.Form.SetPrefix(prefix)

	if a.FormSet() != nil {
		a.FormSet().SetPrefix(prefix)
	}
}

// SetSaveInstance forwards a custom instance save callback to the underlying model form when supported.
func (a *PanelForm[T1, T2]) SetSaveInstance(fn func(context.Context, T2) error) {
	if setter, ok := any(a.Form).(modelforms.SaveInstanceSetter[T2]); ok {
		setter.SetSaveInstance(fn)
	}
}
func (a *PanelForm[T1, T2]) Renderer() forms.FormRenderer {
	return a.Form.Renderer()
}
func (a *PanelForm[T1, T2]) SetRenderer(renderer forms.FormRenderer) {
	a.Form.SetRenderer(renderer)
}
func (a *PanelForm[T1, T2]) SetInitial(initial map[string]interface{}) {
	a.Form.SetInitial(initial)
}
func (a *PanelForm[T1, T2]) SetValidators(validators ...func(forms.Form, map[string]interface{}) []error) {
	a.Form.SetValidators(validators...)
}
func (a *PanelForm[T1, T2]) Ordering(o []string) {
	a.Form.Ordering(o)
}
func (a *PanelForm[T1, T2]) FieldOrder() []string {
	return a.Form.FieldOrder()
}
func (a *PanelForm[T1, T2]) FormValue(name string) any {
	return a.Form.FormValue(name)
}
func (a *PanelForm[T1, T2]) Field(name string) (fields.Field, bool) {
	return a.Form.Field(name)
}
func (a *PanelForm[T1, T2]) Widget(name string) (widgets.Widget, bool) {
	return a.Form.Widget(name)
}
func (a *PanelForm[T1, T2]) Fields() []fields.Field {
	return a.Form.Fields()
}
func (a *PanelForm[T1, T2]) Widgets() []widgets.Widget {
	return a.Form.Widgets()
}
func (a *PanelForm[T1, T2]) AddField(name string, field fields.Field) {
	a.Form.AddField(name, field)
}
func (a *PanelForm[T1, T2]) DeleteField(name string) bool {
	return a.Form.DeleteField(name)
}
func (a *PanelForm[T1, T2]) AddWidget(name string, widget widgets.Widget) {
	a.Form.AddWidget(name, widget)
}

func collectFormSetBoundErrors(root any) (*orderedmap.OrderedMap[string, []error], map[string]forms.Field) {
	var (
		errMap      = orderedmap.NewOrderedMap[string, []error]()
		fieldLabels = make(map[string]forms.Field)
		seen        = make(map[uintptr]struct{})
	)

	var appendErrors = func(key string, errs []error) {
		if len(errs) == 0 {
			return
		}
		var existing, _ = errMap.Get(key)
		var next = make([]error, len(existing)+len(errs))
		copy(next, existing)
		copy(next[len(existing):], errs)
		errMap.Set(key, next)
	}

	var walk func(node any)
	walk = func(node any) {
		if node == nil {
			return
		}
		var rv = reflect.ValueOf(node)
		if rv.Kind() == reflect.Ptr || rv.Kind() == reflect.Interface {
			if rv.IsNil() {
				return
			}
			if rv.Kind() == reflect.Ptr {
				var ptr = rv.Pointer()
				if _, ok := seen[ptr]; ok {
					return
				}
				seen[ptr] = struct{}{}
			}
		}

		if cluster, ok := node.(ClusterOrderableFormT[formsets.BaseFormSetForm]); ok {
			walk(cluster.Form())
			return
		}
		if w, ok := node.(forms.FormWrapper[forms.Form]); ok {
			for _, child := range w.Unwrap() {
				walk(child)
			}
			return
		}
		if w, ok := node.(forms.FormWrapper[any]); ok {
			for _, child := range w.Unwrap() {
				walk(child)
			}
			return
		}
		if mgmtProvider, ok := node.(interface {
			ManagementForm() *formsets.ManagementForm
		}); ok {
			if mgmt := mgmtProvider.ManagementForm(); mgmt != nil {
				walk(mgmt)
			}
		}
		if formsMethod := rv.MethodByName("Forms"); formsMethod.IsValid() &&
			formsMethod.Type().NumIn() == 0 &&
			formsMethod.Type().NumOut() == 2 {
			var out = formsMethod.Call(nil)
			if out[1].IsNil() && out[0].Kind() == reflect.Slice {
				for i := 0; i < out[0].Len(); i++ {
					walk(out[0].Index(i).Interface())
				}
			}
			return
		}

		if leaf, ok := node.(interface {
			BoundErrors() *orderedmap.OrderedMap[string, []error]
			Field(string) (fields.Field, bool)
		}); ok {
			var errs = leaf.BoundErrors()
			if errs == nil || errs.Len() == 0 {
				return
			}
			var prefixer, hasPrefix = node.(interface{ PrefixName(string) string })
			for head := errs.Front(); head != nil; head = head.Next() {
				var key = head.Key
				if hasPrefix {
					key = prefixer.PrefixName(head.Key)
				}
				appendErrors(key, head.Value)
				if fld, ok := leaf.Field(head.Key); ok {
					fieldLabels[key] = fld
				}
			}
		}
	}

	walk(root)
	return errMap, fieldLabels
}

func (a *PanelForm[T1, T2]) UnpackErrors(bound forms.BoundForm, boundErrors *orderedmap.OrderedMap[string, []error]) []forms.FieldError {
	if a.formset == nil {
		return forms.UnpackErrors(bound, a.Form, boundErrors, func(s string) (forms.Field, bool) {
			return a.Form.Field(s)
		})
	}

	var fsErrs, fsLabels = collectFormSetBoundErrors(a.formset)
	var getField = func(s string) (forms.Field, bool) {
		if fld, ok := a.Form.Field(s); ok {
			return fld, true
		}
		if fld, ok := fsLabels[s]; ok {
			return fld, true
		}
		if mgmt := a.formset.ManagementForm(); mgmt != nil {
			if fld, ok := mgmt.Field(s); ok {
				return fld, true
			}
		}
		return nil, false
	}

	var errorsList = make([]forms.FieldError, 0)
	if boundErrors != nil && boundErrors.Len() > 0 {
		errorsList = append(errorsList, forms.UnpackErrors(bound, a.Form, boundErrors, getField)...)
	}

	if fsErrs != nil && fsErrs.Len() > 0 {
		var extraErrs = orderedmap.NewOrderedMap[string, []error]()
		for head := fsErrs.Front(); head != nil; head = head.Next() {
			if boundErrors != nil {
				if _, exists := boundErrors.Get(head.Key); exists {
					continue
				}
			}
			extraErrs.Set(head.Key, head.Value)
		}
		if extraErrs.Len() > 0 {
			errorsList = append(errorsList, forms.UnpackErrors(bound, a.Form, extraErrs, getField)...)
		}
	}
	return errorsList
}

func (a *PanelForm[T1, T2]) BoundForm() forms.BoundForm {
	var form = forms.NewBoundForm(a.Context(), a, nil)

	return NewPanelBoundForm(
		a.Context(), a.Request, a.Form.Instance(),
		a, form, a.Panels, a.forms,
	)
}

func (a *PanelForm[T1, T2]) BoundFields() *orderedmap.OrderedMap[string, forms.BoundField] {
	return a.Form.BoundFields()
}
func (a *PanelForm[T1, T2]) BoundErrors() *orderedmap.OrderedMap[string, []error] {
	var baseErrs = a.Form.BoundErrors()
	if a.formset == nil {
		return baseErrs
	}

	var fsErrs, _ = collectFormSetBoundErrors(a.formset)
	if fsErrs == nil || fsErrs.Len() == 0 {
		return baseErrs
	}

	var merged = orderedmap.NewOrderedMap[string, []error]()
	if baseErrs != nil {
		for head := baseErrs.Front(); head != nil; head = head.Next() {
			var copied = make([]error, len(head.Value))
			copy(copied, head.Value)
			merged.Set(head.Key, copied)
		}
	}
	for head := fsErrs.Front(); head != nil; head = head.Next() {
		var existing, _ = merged.Get(head.Key)
		var next = make([]error, len(existing)+len(head.Value))
		copy(next, existing)
		copy(next[len(existing):], head.Value)
		merged.Set(head.Key, next)
	}
	return merged
}
func (a *PanelForm[T1, T2]) ErrorList() []error {
	var errList = a.Form.ErrorList()
	if a.formset != nil {
		var mgmt = a.formset.ManagementForm()
		if mgmt != nil {
			errList = append(errList, mgmt.ErrorList()...)
		}
		errList = append(errList, a.formset.ErrorList()...)
	}
	return errList
}
func (a *PanelForm[T1, T2]) WithData(data url.Values, files map[string][]filesystem.FileHeader, r *http.Request) {
	a.Request = r
	a.Form.WithData(data, files, r)
	if a.formset != nil {
		a.formset.WithData(data, files, r)
	}
}
func (a *PanelForm[T1, T2]) InitialData() map[string]interface{} {
	return a.Form.InitialData()
}
func (a *PanelForm[T1, T2]) CleanedData() map[string]interface{} {
	return a.Form.CleanedData()
}
func (a *PanelForm[T1, T2]) HasChanged() bool {
	var (
		fields  = make([]string, 0)
		fieldsM = make(map[string]struct{})
		initial = a.InitialData()
		cleaned = a.CleanedData()
	)

	for _, panel := range a.Panels {
		for _, field := range panel.Fields() {
			if _, ok := fieldsM[field]; !ok {
				fields = append(fields, field)
				fieldsM[field] = struct{}{}
			}
		}
	}

	// logger.Warnf("PanelForm: Checking for changes in fields: %v", fields)

	for _, fieldName := range fields {
		var f, ok = a.Form.Field(fieldName)
		if !ok {
			continue
		}

		if f.ReadOnly() {
			continue
		}

		if f.IsEmpty(initial[fieldName]) && f.IsEmpty(cleaned[fieldName]) {
			continue
		}

		if f.HasChanged(initial[fieldName], cleaned[fieldName]) {
			// logger.Warnf("PanelForm: Field %s has changed (initial: %v, cleaned: %v)", fieldName, initial[fieldName], cleaned[fieldName])
			return true
		}
	}

	if a.formset != nil && a.formset.HasChanged() {
		// logger.Warnf("PanelForm: Formset has changed")
		return true
	}

	// logger.Warnf("PanelForm: No fields have changed")

	return false
}
func (a *PanelForm[T1, T2]) PrefixName(name string) (prefixedName string) {
	return a.Form.PrefixName(name)
}
func (a *PanelForm[T1, T2]) FieldMap() *orderedmap.OrderedMap[string, forms.Field] {
	return a.Form.FieldMap()
}

func (f *PanelForm[T1, T2]) Validators() []func(forms.Form, map[string]interface{}) []error {
	return f.Form.Validators()
}

func (f *PanelForm[T1, T2]) OnValid() signals.Signal[forms.Form] {
	return f.Form.OnValid()
}

func (f *PanelForm[T1, T2]) OnInvalid() signals.Signal[forms.Form] {
	return f.Form.OnInvalid()
}

func (f *PanelForm[T1, T2]) OnFinalize() signals.Signal[forms.Form] {
	return f.Form.OnFinalize()
}

func (f *PanelForm[T1, T2]) BindCleanedData(invalid, defaults, cleaned map[string]interface{}) {
	f.Form.BindCleanedData(invalid, defaults, cleaned)
}

func (f *PanelForm[T1, T2]) CleanedDataUnsafe() map[string]interface{} {
	return f.Form.CleanedDataUnsafe()
}

func (f *PanelForm[T1, T2]) Data() (url.Values, map[string][]filesystem.FileHeader) {
	return f.Form.Data()
}
func (f *PanelForm[T1, T2]) WasCleaned() bool {
	return f.Form.WasCleaned()
}
func (a *PanelForm[T1, T2]) AddFormError(errorList ...error) {
	a.Form.AddFormError(errorList...)
}
func (a *PanelForm[T1, T2]) AddError(name string, errorList ...error) {
	a.Form.AddError(name, errorList...)
}
func (a *PanelForm[T1, T2]) IsValid(ctx context.Context) (valid bool) {
	valid = true

	if validDef, ok := any(a.Form).(forms.IsValidDefiner); ok {
		valid = validDef.IsValid(ctx)
	}

	//	var fs = a.FormSet()
	//	if fs != nil {
	//		valid = valid && forms.IsValid(ctx, fs)
	//	}

	return valid
}

func (a *PanelForm[T1, T2]) SetOnLoad(fn func(model T2, initialData map[string]interface{})) {
	a.Form.SetOnLoad(fn)
}

func walkPanels(panel []Panel, walk func(Panel) (stop bool)) {
	var _walk func(list []Panel)
	_walk = func(list []Panel) {
		for _, p := range list {
			if p == nil {
				continue
			}

			if walk(p) {
				break
			}

			if multi, ok := p.(MultiPanel); ok {
				_walk(multi.Children())
				continue
			}
			if _, isFormPanel := p.(FormPanel); isFormPanel {
				continue
			}
		}
	}

	_walk(panel)
}

func collectParentFormFields(panel []Panel) map[string]struct{} {
	var fields = make(map[string]struct{})
	var walk func(list []Panel)
	walk = func(list []Panel) {
		for _, p := range list {
			if p == nil {
				continue
			}
			if multi, ok := p.(MultiPanel); ok {
				walk(multi.Children())
				continue
			}
			if _, isFormPanel := p.(FormPanel); isFormPanel {
				continue
			}
			for _, f := range p.Fields() {
				fields[f] = struct{}{}
			}
		}
	}
	walk(panel)
	return fields
}

func (a *PanelForm[T1, T2]) Load() {
	a.Form.Load()

	var fields = a.FieldMap()
	if len(a.Panels) == 0 {
		a.Panels = make([]Panel, 0, fields.Len())
		for _, key := range fields.Keys() {
			a.Panels = append(
				a.Panels,
				FieldPanel(key),
			)
		}
		return
	}

	var panelFields = collectParentFormFields(a.Panels)

	for _, key := range fields.Keys() {
		if _, ok := panelFields[key]; !ok {
			a.Form.DeleteField(key)
		}
	}

	walkPanels(a.Panels, func(panel Panel) bool {
		if v, ok := panel.(FormSetupPanel); ok {
			v.FormSetup(a.Request, a)
		}
		return false
	})

	var validatorPanels = make([]ValidatorPanel, 0, len(a.Panels))
	walkPanels(a.Panels, func(panel Panel) bool {
		if v, ok := panel.(ValidatorPanel); ok {
			validatorPanels = append(validatorPanels, v)
		}
		return false
	})

	if len(validatorPanels) > 0 {
		a.SetValidators(func(f forms.Form, m map[string]interface{}) []error {
			var errors = make([]error, 0)
			for _, v := range validatorPanels {
				errors = append(errors, v.Validate(a.Request, a.Context(), a, m)...)
			}
			return errors
		})
	}

	if a.FormSet() != nil {
		a.FormSet().Load()
	}
}

func (a *PanelForm[T1, T2]) FormSet() formsets.ListFormSet[formsets.BaseFormSetForm] {
	if a.formset != nil {
		return a.formset
	}

	var formsList = make([]formsets.BaseFormSetForm, 0)
	if unwrapper, ok := any(a.Form).(forms.FormWrapper[forms.Form]); ok {
		var f = unwrapper.Unwrap()
		var nl = make([]formsets.BaseFormSetForm, len(f))
		for i, v := range f {
			nl[i] = v.(formsets.BaseFormSetForm)
		}
		formsList = append(formsList, nl...)
	}
	if unwrapper, ok := any(a.Form).(forms.FormWrapper[any]); ok {
		var f = unwrapper.Unwrap()
		var nl = make([]formsets.BaseFormSetForm, len(f))
		for i, v := range f {
			nl[i] = v.(formsets.BaseFormSetForm)
		}
		formsList = append(formsList, nl...)
	}
	if unwrapper, ok := any(a.Form).(forms.FormWrapper[T1]); ok {
		var f = unwrapper.Unwrap()
		var nl = make([]formsets.BaseFormSetForm, len(f))
		for i, v := range f {
			nl[i] = any(v).(formsets.BaseFormSetForm)
		}
		formsList = append(formsList, nl...)
	}

	// var errs = make([]error, 0)
	var formSets FormSetMap = make(map[string]FormSetObject)
	for i, panel := range a.Panels {
		if unwrapper, ok := panel.(FormPanel); ok {
			fMap, formList, err := unwrapper.Forms(a.Request, a.Context(), a.Instance())
			if err != nil {
				logger.Errorf(context.Background(),

					"could not get forms from panel %T: %v", unwrapper, err)
				continue
			}

			formSets[PathPart(panel, i)] = fMap
			formsList = append(formsList, formList...)
		}
	}

	slices.SortStableFunc(formsList, func(i, j formsets.BaseFormSetForm) int {
		var formA, okA = i.(ClusterOrderableForm)
		var formB, okB = j.(ClusterOrderableForm)
		if okA && okB {
			return int(formA.FormOrder()) - int(formB.FormOrder())
		} else if okA {
			return int(formA.FormOrder())
		} else if okB {
			return -int(formB.FormOrder())
		}
		return int(FORM_ORDERING_NONE)
	})

	if len(formsList) == 0 {
		return nil
	}

	a.forms = formSets
	a.formset = formsets.NewBaseFormSet(
		a.Context(),
		formsets.FormsetOptions[formsets.BaseFormSetForm]{
			MinNum:     len(formsList),
			MaxNum:     len(formsList),
			Extra:      0,
			CanDelete:  false,
			CanAdd:     false,
			CanOrder:   false,
			SkipPrefix: true,
		},
	)
	a.formset.SetForms(formsList)
	return a.formset

	//if len(errs) > 0 {
	//	return formsList //, errors.Join(errs...)
	//}
	//
	//return formsList //, nil
}

func (a *PanelForm[T1, T2]) startSaveTx(origCtx context.Context) (context.Context, drivers.DatabaseSpecificTransaction, error) {
	if django.Global == nil || django.Global.Settings == nil || djangoapps.CONFIG.Get[any](django.APPVAR_DATABASE) == nil {
		return origCtx, nil, nil
	}
	txCtx, tx, err := queries.StartTransaction(origCtx)
	if err != nil {
		return origCtx, nil, err
	}
	a.WithContext(txCtx)
	return txCtx, tx, nil
}

func (a *PanelForm[T1, T2]) SaveFunc(fn func(context.Context, T1) (map[string]interface{}, error)) (map[string]interface{}, error) {
	if len(a.forms) == 0 {
		a.FormSet()
	}

	var origCtx = a.Context()
	_, tx, txErr := a.startSaveTx(origCtx)
	if txErr != nil {
		return nil, txErr
	}
	var committed bool
	if tx != nil {
		defer func() {
			a.WithContext(origCtx)
			if !committed {
				_ = tx.Rollback(origCtx)
			}
		}()
	}

	if a.formset == nil {
		data, err := a.Form.Save()
		if err != nil {
			return data, err
		}
		if forms.HasErrors(a) {
			return data, errors.Join(a.ErrorList()...)
		}
		if tx != nil {
			if commitErr := tx.Commit(origCtx); commitErr != nil {
				return data, commitErr
			}
			committed = true
		}
		return data, nil
	}

	var (
		preSaveForms  = make([]formsets.BaseFormSetForm, 0)
		postSaveForms = make([]ClusterOrderableFormT[formsets.BaseFormSetForm], 0)
		fList, err    = a.FormSet().Forms()
	)
	if err != nil {
		return nil, err
	}

	for _, form := range fList {
		switch f := form.(type) {
		case ClusterOrderableFormT[formsets.BaseFormSetForm]:
			if f.FormOrder() == FORM_ORDERING_POST {
				postSaveForms = append(postSaveForms, f)
			} else {
				preSaveForms = append(preSaveForms, f.Form())
			}
		default:
			preSaveForms = append(preSaveForms, form)
		}
	}

	for i, form := range preSaveForms {
		if !form.HasChanged() {
			logger.Debugf(context.Background(),

				"preSaveForms form[%d] has not changed, skipping save: %T", i, form)
			continue
		}

		a.saveFormSetForm(form)
	}

	data, err := fn(a.Context(), a.Form)
	if err != nil {
		return data, err
	}

outer:
	for i, clusterable := range postSaveForms {
		form := clusterable.Form()

		if !form.HasChanged() {
			logger.Debugf(context.Background(),

				"postSaveForms form[%d] has not changed, skipping save: %T", i, form)
			continue
		}

		if p, ok := clusterable.(PostSaveForm); ok && p.ParentField() != "" && p.FormField() != "" {
			v, ok := data[p.ParentField()]
			if !ok || attrs.IsZero(v) {
				if inst := a.Form.Instance(); !versatile.IsZero(inst) {
					var defs = attrs.Define(a.Context(), inst)
					if fld, fldOk := defs.Field(p.ParentField()); fldOk {
						if fld.IsPrimary() {
							v = inst
						} else {
							v = fld.GetValue()
						}
						ok = !attrs.IsZero(v)
					}
				}
			}
			if !ok {
				// parent field not found in cleaned data or instance
				// try save and continue
				a.saveFormSetForm(form)
				continue outer
			}

			if cleaned := form.CleanedData(); cleaned != nil {
				cleaned[p.FormField()] = v
			} else if formsMethod := reflect.ValueOf(form).MethodByName("Forms"); formsMethod.IsValid() &&
				formsMethod.Type().NumIn() == 0 &&
				formsMethod.Type().NumOut() == 2 {
				var out = formsMethod.Call(nil)
				if !out[1].IsNil() {
					return data, out[1].Interface().(error)
				}
				var sliceVal = out[0]
				if sliceVal.Kind() == reflect.Slice {
					for j := 0; j < sliceVal.Len(); j++ {
						if child, ok := sliceVal.Index(j).Interface().(forms.Minimum); ok {
							if childCleaned := child.CleanedData(); childCleaned != nil {
								childCleaned[p.FormField()] = v
							}
						}
					}
				}
			}

			a.saveFormSetForm(form)
			continue outer
		}

		a.saveFormSetForm(form)
	}

	if forms.HasErrors(a) {
		return data, errors.Join(a.ErrorList()...)
	}

	if tx != nil {
		if commitErr := tx.Commit(origCtx); commitErr != nil {
			return data, commitErr
		}
		committed = true
	}

	return data, nil
}

// Forms() ([]formsets.BaseFormSetForm, error)

func (a *PanelForm[T1, T2]) Save() (map[string]interface{}, error) {
	return a.SaveFunc(func(ctx context.Context, t T1) (map[string]interface{}, error) {
		return a.Form.Save()
	})
}

func (a *PanelForm[T1, T2]) SaveForms(formList ...forms.Form) (err error) {
	if len(formList) == 0 && len(a.forms) == 0 {
		a.FormSet()
	}

	var origCtx = a.Context()
	txCtx, tx, txErr := a.startSaveTx(origCtx)
	if txErr != nil {
		return txErr
	}
	var committed bool
	if tx != nil {
		defer func() {
			a.WithContext(origCtx)
			if !committed {
				_ = tx.Rollback(origCtx)
			}
		}()
	}

	var flist = make([]formsets.BaseFormSetForm, 0, len(formList))
	if len(formList) == 0 {
		flist, err = a.FormSet().Forms()
		if err != nil {
			return err
		}
	} else {
		for _, f := range formList {
			if tx != nil {
				f.WithContext(txCtx)
				defer f.WithContext(origCtx)
			}
			flist = append(flist, f)
		}
	}

	for _, form := range flist {
		a.saveFormSetForm(form)
	}

	if forms.HasErrors(a) {
		return errors.Join(a.ErrorList()...)
	}

	if tx != nil {
		if commitErr := tx.Commit(origCtx); commitErr != nil {
			return commitErr
		}
		committed = true
	}

	return nil
}

func (a *PanelForm[T1, T2]) saveFormSetForm(form formsets.BaseFormSetForm) {
	var rV = reflect.ValueOf(form)
	var cleaned = form.CleanedData()
	var deleted, _ = cleaned["__DELETED__"].(string)
	if deleted == "true" {
		var instanceMethod = rV.MethodByName("Instance")
		if !instanceMethod.IsValid() {
			// ? maybe do something here, not sure..
			logger.Warnf(context.Background(),

				"could not delete form, no Instance method found on %T", form)
			return
		}

		if instanceMethod.Type().NumIn() != 0 {
			// ? maybe do something here, not sure..
			logger.Warnf(context.Background(),

				"could not delete form, Instance method on %T has %d inputs, expected 0", form, instanceMethod.Type().NumIn())
			return
		}

		if instanceMethod.Type().NumOut() < 1 {
			// ? maybe do something here, not sure..
			logger.Warnf(context.Background(),

				"could not delete form, Instance method on %T has %d outputs, expected at least 1", form, instanceMethod.Type().NumOut())
			return
		}

		if !instanceMethod.Type().Out(0).ConvertibleTo(reflect.TypeOf((*attrs.Definer)(nil)).Elem()) {
			// ? maybe do something here, not sure..
			logger.Warnf(context.Background(),

				"could not delete form, Instance method on %T does not return an attrs.Definer, got %v", form, instanceMethod.Type().Out(0))
			return
		}

		var vals = instanceMethod.Call([]reflect.Value{})
		var instanceVal = vals[0].Interface()
		if instanceVal == nil {
			// ? maybe do something here, not sure..
			logger.Warnf(context.Background(),

				"could not delete form, Instance method on %T returned nil", form)
			return
		}

		logger.Debugf(context.Background(),

			"PanelForm: deleting form %T, instance: %v", form, instanceVal)
		deleted, err := models.DeleteModel(a.Context(), instanceVal.(attrs.Definer))
		if err != nil {
			logger.Errorf(context.Background(),

				"could not delete model %T: %v", instanceVal, err)
			a.Form.AddFormError(err)
			return
		}
		if !deleted {
			logger.Warnf(context.Background(),

				"could not delete model %T: unknown error", instanceVal)
			a.Form.AddFormError(errors.New("could not delete model"))
		}
		return
	}

	if !form.HasChanged() {
		return
	}

	saveFn, err := versatile.Method[func() error](form, "Save", versatile.WithContext(
		a.Context(),
	))
	if err != nil {
		logger.Warnf(context.Background(),

			"form %T does not have Save method: %v", form, err)
		return
	}

	err = saveFn()
	if err != nil {
		a.Form.AddFormError(err)
	}
}

func (a *PanelForm[T1, T2]) SetFields(fields ...string) {
	a.Form.SetFields(fields...)
}
func (a *PanelForm[T1, T2]) SetExclude(exclude ...string) {
	a.Form.SetExclude(exclude...)
}
func (a *PanelForm[T1, T2]) Instance() T2 {
	return a.Form.Instance()
}
func (a *PanelForm[T1, T2]) SetInstance(model T2) {
	a.Form.SetInstance(model)
}
