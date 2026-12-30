package admin

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"reflect"

	"github.com/Nigel2392/go-django/contrib/admin/compare"
	"github.com/Nigel2392/go-django/contrib/admin/panels"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/fields/formfields"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/formsets"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/forms/widgets/chooser"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/versatile"
)

var (
	_ panels.FormPanel                                       = (*ModelFormPanel[attrs.Definer, modelforms.ModelForm[attrs.Definer]])(nil)
	_ panels.BoundPanel                                      = (*BoundModelFormPanel[attrs.Definer, modelforms.ModelForm[attrs.Definer]])(nil)
	_ modelforms.ModelForm[attrs.Definer]                    = (*modelFormPanelForm[attrs.Definer, modelforms.ModelForm[attrs.Definer]])(nil)
	_ panels.ClusterOrderableForm                            = (*adminClusterForm[formsets.BaseFormSetForm, attrs.Definer])(nil)
	_ panels.ClusterOrderableFormT[formsets.BaseFormSetForm] = (*adminClusterForm[formsets.BaseFormSetForm, attrs.Definer])(nil)
	_ interface {
		FormField() string
		ParentField() string
	} = (*adminClusterForm[formsets.BaseFormSetForm, attrs.Definer])(nil)
)

type ModelFormPanel[TARGET attrs.Definer, FORM modelforms.ModelForm[TARGET]] struct {
	Admin          *Admin
	Form           func() FORM
	SaveInstance   func(ctx context.Context, form FORM, instance TARGET) error
	TargetType     TARGET
	MaxNum         int
	MinNum         int
	DisallowAdd    bool
	DisallowRemove bool
	Extra          int
	Classname      string
	SubClassname   string
	FieldName      string
	Panels         []panels.Panel
}

func ModelPanel[TARGET attrs.Definer, FORM modelforms.ModelForm[TARGET]](fieldName string, targetType TARGET, options ...func(*ModelFormPanel[TARGET, FORM])) *ModelFormPanel[TARGET, FORM] {
	var panel = &ModelFormPanel[TARGET, FORM]{
		TargetType: targetType,
		FieldName:  fieldName,
	}
	for _, option := range options {
		option(panel)
	}
	return panel
}

func (m *ModelFormPanel[TARGET, FORM]) Fields() []string {
	return []string{m.FieldName}
}

func (m *ModelFormPanel[TARGET, FORM]) ClassName() string {
	return m.Classname
}

func (m *ModelFormPanel[TARGET, FORM]) Class(classes string) panels.Panel {
	m.Classname = classes
	return m
}

func (f *ModelFormPanel[TARGET, FORM]) Comparison(ctx context.Context, oldInstance attrs.Definer, newInstance attrs.Definer) (compare.Comparison, error) {
	return nil, nil
}

func (p *ModelFormPanel[TARGET, FORM]) formPrefix(index any) string {
	return fmt.Sprintf("%s-%v", p.FieldName, index)
}

func (f *ModelFormPanel[TARGET, FORM]) getField(source attrs.Definer) (attrs.FieldDefinition, attrs.FieldDefinition) {
	var meta = attrs.GetModelMeta(source)
	var defs = meta.Definitions()
	var field, ok = defs.Field(f.FieldName)
	except.Assert(
		ok, http.StatusInternalServerError,
		"ModelFormPanel: field %q not found in model %T",
		f.FieldName, source,
	)
	return defs.Primary(), field
}

func (p *ModelFormPanel[TARGET, FORM]) resolveAdmin(ctx context.Context, r *http.Request) *Admin {
	if p.Admin != nil {
		return p.Admin
	}
	if r != nil {
		if a := AdminFromContext(r.Context()); a != nil {
			return a
		}
	}
	if ctx != nil {
		if a := AdminFromContext(ctx); a != nil {
			return a
		}
	}
	return nil
}

// hasChildPerm checks model-scoped admin permissions on inline child models so unauthorized users cannot view or modify related records.
func (p *ModelFormPanel[TARGET, FORM]) hasChildPerm(ctx context.Context, r *http.Request, obj any, action string) bool {
	if r == nil {
		return true
	}
	adminSite := p.resolveAdmin(ctx, r)
	if adminSite == nil {
		return true
	}
	if obj == nil {
		obj = p.TargetType
	}
	if modelDef := p.findModelDefinition(adminSite, p.TargetType); modelDef != nil {
		return modelDef.PermissionTester().HasObjectPermission(r, obj, action)
	}
	return permissions.HasObjectPermission(r, obj, adminSite.Permission(action))
}

func (p *ModelFormPanel[TARGET, FORM]) findModelDefinition(adminSite *Admin, target TARGET) Model {
	if adminSite == nil {
		return nil
	}
	if modelDef := adminSite.FindDefinition(p.TargetType); modelDef != nil {
		return modelDef
	}
	if !versatile.IsZero(target) {
		return adminSite.FindDefinition(target)
	}
	return nil
}

func (p *ModelFormPanel[TARGET, FORM]) resolveFormView(adminSite *Admin, modelDef Model, isNew bool) ModelFormView[TARGET] {
	if modelDef == nil {
		return nil
	}
	if isNew {
		if c, ok := modelDef.(CreateableModel); ok {
			if fv, ok := c.CreateView(adminSite, modelDef).(ModelFormView[TARGET]); ok {
				return fv
			}
		}
		return nil
	}
	if e, ok := modelDef.(EditableModel[TARGET]); ok {
		if fv, ok := e.EditView(adminSite, modelDef).(ModelFormView[TARGET]); ok {
			return fv
		}
	}
	return nil
}

func (m *ModelFormPanel[TARGET, FORM]) resolvePanels(ctx context.Context, r *http.Request, instance attrs.Definer) []panels.Panel {
	if len(m.Panels) > 0 {
		return m.Panels
	}
	var adminSite = m.resolveAdmin(ctx, r)
	if adminSite == nil {
		return nil
	}
	var sample = attrs.NewObject[TARGET](ctx, m.TargetType)
	var modelDef = m.findModelDefinition(adminSite, sample)
	if modelDef == nil {
		return nil
	}
	var isNew = attrs.IsZero(attrs.PrimaryKey(ctx, instance))
	if fv := m.resolveFormView(adminSite, modelDef, isNew); fv != nil {
		if p := fv.GetPanels(sample); len(p) > 0 {
			return p
		}
	}
	if fv := m.resolveFormView(adminSite, modelDef, !isNew); fv != nil {
		if p := fv.GetPanels(sample); len(p) > 0 {
			return p
		}
	}
	return nil
}

type modelFormPanelForm[TARGET attrs.Definer, FORM modelforms.ModelForm[TARGET]] struct {
	modelforms.ModelForm[TARGET]
	panel *ModelFormPanel[TARGET, FORM]
	// Store the current request on the form wrapper so Save can enforce per-child add and edit permissions.
	req         *http.Request
	formset     *formsets.BaseFormSet[modelforms.ModelForm[TARGET]]
	seenTargets *map[any]struct{}
	source      attrs.Definer
	sourceField attrs.FieldDefinition
	relation    attrs.Relation
	isNew       bool
}

func (f *modelFormPanelForm[TARGET, FORM]) isThroughM2M() bool {
	return f.relation != nil &&
		f.relation.Type() == attrs.RelManyToMany &&
		f.relation.Through() != nil &&
		reflect.TypeOf(f.relation.Through().Model()) == reflect.TypeFor[TARGET]()
}

func targetPKKey(pk any) any {
	if pk == nil {
		return nil
	}
	if t := reflect.TypeOf(pk); t != nil && !t.Comparable() {
		return fmt.Sprint(pk)
	}
	return pk
}

func extractThroughTarget(ctx context.Context, model attrs.Definer, raw any) (attrs.Definer, any) {
	if versatile.IsZero(raw) {
		return nil, nil
	}
	var tgt attrs.Definer
	if d, ok := raw.(attrs.Definer); ok {
		tgt = d
	} else if !attrs.IsZero(raw) {
		tgt = attrs.NewObject[attrs.Definer](ctx, model)
		_ = attrs.Define(ctx, tgt).Primary().Scan(raw)
	}
	if tgt == nil {
		return nil, nil
	}
	var pk = attrs.PrimaryKey(ctx, tgt)
	if attrs.IsZero(pk) {
		return nil, nil
	}
	return tgt, pk
}

func throughActiveTargetPKs[TARGET attrs.Definer](ctx context.Context, formset *formsets.BaseFormSet[modelforms.ModelForm[TARGET]], rel attrs.Relation) map[any]struct{} {
	var pks = make(map[any]struct{})
	if formset == nil || rel == nil || rel.Through() == nil {
		return pks
	}
	var targetFieldName = rel.Through().TargetField()
	for _, af := range formset.FormList {
		var raw any
		if c := af.CleanedData(); c != nil {
			raw = c[targetFieldName]
		} else if inst := af.Instance(); !versatile.IsZero(inst) {
			if fld, ok := attrs.Define(ctx, inst).Field(targetFieldName); ok {
				raw = fld.GetValue()
			}
		}
		if _, pk := extractThroughTarget(ctx, rel.Model(), raw); !attrs.IsZero(pk) {
			pks[targetPKKey(pk)] = struct{}{}
		}
	}
	return pks
}

func (f *modelFormPanelForm[TARGET, FORM]) Clean(ctx context.Context, cleaned map[string]any) (map[string]any, []error) {
	var errs []error
	if cleaner, ok := f.ModelForm.(interface {
		Clean(context.Context, map[string]any) (map[string]any, []error)
	}); ok {
		cleaned, errs = cleaner.Clean(ctx, cleaned)
	}
	if f.isThroughM2M() && cleaned != nil {
		var targetFieldName = f.relation.Through().TargetField()
		if _, newPK := extractThroughTarget(ctx, f.relation.Model(), cleaned[targetFieldName]); !attrs.IsZero(newPK) && f.seenTargets != nil {
			var key = targetPKKey(newPK)
			if *f.seenTargets == nil {
				*f.seenTargets = make(map[any]struct{})
			}
			if _, exists := (*f.seenTargets)[key]; exists {
				f.ModelForm.AddError(
					targetFieldName,
					errors.ValueError.Wrapf(trans.T(ctx, "Duplicate %s is not allowed", targetFieldName)),
				)
			} else {
				(*f.seenTargets)[key] = struct{}{}
			}
		}
	}
	return cleaned, errs
}

func (f *modelFormPanelForm[TARGET, FORM]) IsValid(ctx context.Context) bool {
	if v, ok := f.ModelForm.(forms.IsValidDefiner); ok {
		return v.IsValid(ctx)
	}
	return true
}

func getM2MBackRef(ctx context.Context, source attrs.Definer, fieldName string) (queries.MultiThroughRelationValue, error) {
	var defs = attrs.Define(ctx, source)
	var srcField, ok = defs.Field(fieldName)
	if !ok {
		return nil, errors.FieldNotFound.Wrapf(
			"Field %q not found in instance of type %T", fieldName, source,
		)
	}
	var backRef, isBackRef = srcField.GetValue().(queries.MultiThroughRelationValue)
	if !isBackRef || versatile.IsZero(backRef) {
		return &queries.RelM2M[attrs.Definer, attrs.Definer]{
			Parent: &queries.ParentInfo{
				Object: source,
				Field:  srcField,
			},
		}, nil
	}
	_ = backRef.BindToModel(source, srcField)
	return backRef, nil
}

func getO2OThroughBackRef(ctx context.Context, source attrs.Definer, fieldName string) (queries.ThroughRelationValue, error) {
	var defs = attrs.Define(ctx, source)
	var srcField, ok = defs.Field(fieldName)
	if !ok {
		return nil, errors.FieldNotFound.Wrapf(
			"Field %q not found in instance of type %T", fieldName, source,
		)
	}
	var backRef, isBackRef = srcField.GetValue().(queries.ThroughRelationValue)
	if !isBackRef || versatile.IsZero(backRef) {
		return &queries.RelO2O[attrs.Definer, attrs.Definer]{
			Parent: &queries.ParentInfo{
				Object: source,
				Field:  srcField,
			},
		}, nil
	}
	_ = backRef.BindToModel(source, srcField)
	return backRef, nil
}

func initSourceState(source attrs.Definer) {
	if versatile.IsZero(source) {
		return
	}
	var stateMethod = reflect.ValueOf(source).MethodByName("State")
	if stateMethod.IsValid() && stateMethod.Type().NumIn() == 0 {
		stateMethod.Call(nil)
	}
}

func (f *modelFormPanelForm[TARGET, FORM]) Save() (map[string]any, error) {
	var (
		ctx     = f.Context()
		relType = f.relation.Type()
	)

	if f.isThroughM2M() {
		var (
			cleaned         = f.ModelForm.CleanedData()
			targetFieldName = f.relation.Through().TargetField()
			newTarget       attrs.Definer
			newPK           any
			oldTarget       attrs.Definer
			oldPK           any
		)
		if cleaned != nil {
			newTarget, newPK = extractThroughTarget(ctx, f.relation.Model(), cleaned[targetFieldName])
		}
		if initial := f.ModelForm.InitialData(); initial != nil {
			oldTarget, oldPK = extractThroughTarget(ctx, f.relation.Model(), initial[targetFieldName])
		}

		if f.panel != nil && f.panel.SaveInstance != nil {
			var typedForm, _ = any(f.ModelForm).(FORM)
			if err := f.panel.SaveInstance(ctx, typedForm, f.ModelForm.Instance()); err != nil {
				return cleaned, err
			}
		}

		if !attrs.IsZero(oldPK) && !attrs.IsZero(newPK) && reflect.DeepEqual(targetPKKey(oldPK), targetPKKey(newPK)) {
			return cleaned, nil
		}

		var oldStillActive bool
		var newWasInitial bool
		if f.formset != nil {
			if !attrs.IsZero(oldPK) {
				var activeNewPKs = throughActiveTargetPKs(ctx, f.formset, f.relation)
				_, oldStillActive = activeNewPKs[targetPKKey(oldPK)]
			}
			if !attrs.IsZero(newPK) {
				var newKey = targetPKKey(newPK)
				for _, af := range f.formset.FormList {
					if init := af.InitialData(); init != nil {
						if _, initPK := extractThroughTarget(ctx, f.relation.Model(), init[targetFieldName]); !attrs.IsZero(initPK) && reflect.DeepEqual(targetPKKey(initPK), newKey) {
							newWasInitial = true
							break
						}
					}
				}
				if !newWasInitial {
					for _, af := range f.formset.DeletedFormsList {
						var initRaw any
						if init := af.InitialData(); init != nil {
							initRaw = init[targetFieldName]
						}
						if versatile.IsZero(initRaw) {
							if inst := af.Instance(); !versatile.IsZero(inst) {
								if fld, ok := attrs.Define(ctx, inst).Field(targetFieldName); ok {
									initRaw = fld.GetValue()
								}
							}
						}
						if _, initPK := extractThroughTarget(ctx, f.relation.Model(), initRaw); !attrs.IsZero(initPK) && reflect.DeepEqual(targetPKKey(initPK), newKey) {
							newWasInitial = true
							break
						}
					}
				}
			}
		}

		var backRef, err = getM2MBackRef(ctx, f.source, f.panel.FieldName)
		if err != nil {
			return cleaned, err
		}
		var qs = queries.ManyToManyQuerySet[attrs.Definer](backRef).WithContext(ctx)
		if !attrs.IsZero(oldPK) && !oldStillActive {
			if _, err := qs.RemoveTargets(oldTarget); err != nil && !errors.Is(err, errors.NoChanges) {
				return cleaned, err
			}
		}
		if !attrs.IsZero(newPK) && !newWasInitial {
			if _, err := qs.AddTargets(newTarget); err != nil {
				return cleaned, err
			}
		}
		return cleaned, nil
	}

	var wasNew = f.isNew || attrs.IsZero(attrs.PrimaryKey(ctx, f.ModelForm.Instance()))
	// Enforce child add and edit permissions on save so unauthorized inline additions fail and read-only edits are skipped.
	if f.panel != nil {
		if wasNew {
			if !f.panel.hasChildPerm(ctx, f.req, f.ModelForm.Instance(), PERM_ADD) {
				return nil, fmt.Errorf("permission denied to add %T", f.ModelForm.Instance())
			}
		} else if !f.panel.hasChildPerm(ctx, f.req, f.ModelForm.Instance(), PERM_EDIT) {
			return f.ModelForm.CleanedData(), nil
		}
	}

	if relType == attrs.RelOneToMany || (relType == attrs.RelOneToOne && f.relation.Through() == nil && f.relation.Field() != nil && !f.relation.Field().IsPrimary()) {
		if revField := f.relation.Field(); revField != nil {
			var srcVal any = f.source
			if cleaned := f.ModelForm.CleanedData(); cleaned != nil {
				if existing, ok := cleaned[revField.Name()]; ok && !attrs.IsZero(existing) {
					srcVal = existing
				} else {
					cleaned[revField.Name()] = f.source
				}
			}
			var targetDefs = attrs.Define(ctx, f.ModelForm.Instance())
			if instRevField, ok := targetDefs.Field(revField.Name()); ok {
				_ = instRevField.SetValue(srcVal, true)
			}
		}
	}

	var cleaned, err = f.ModelForm.Save()
	if err != nil {
		return cleaned, err
	}

	switch relType {
	case attrs.RelManyToMany:
		if wasNew {
			var backRef, err = getM2MBackRef(ctx, f.source, f.panel.FieldName)
			if err != nil {
				return cleaned, err
			}
			var qs = queries.ManyToManyQuerySet[TARGET](backRef)
			if _, err := qs.WithContext(ctx).AddTargets(f.ModelForm.Instance()); err != nil {
				return cleaned, err
			}
		}
	case attrs.RelManyToOne:
		initSourceState(f.source)
		var sourceDefs = attrs.Define(ctx, f.source)
		if srcField, ok := sourceDefs.Field(f.panel.FieldName); ok {
			_ = srcField.SetValue(f.ModelForm.Instance(), true)
		}
	case attrs.RelOneToOne:
		if f.relation.Through() != nil {
			var backRef, err = getO2OThroughBackRef(ctx, f.source, f.panel.FieldName)
			if err != nil {
				return cleaned, err
			}
			var qs = queries.OneToOneQuerySet[TARGET](backRef)
			if _, _, err := qs.WithContext(ctx).SetTarget(f.ModelForm.Instance()); err != nil {
				return cleaned, err
			}
		} else if f.relation.Field() == nil || f.relation.Field().IsPrimary() {
			initSourceState(f.source)
			var sourceDefs = attrs.Define(ctx, f.source)
			if srcField, ok := sourceDefs.Field(f.panel.FieldName); ok {
				_ = srcField.SetValue(f.ModelForm.Instance(), true)
			}
		}
	}

	return cleaned, nil
}

func (p *ModelFormPanel[TARGET, FORM]) GetForms(ctx context.Context, r *http.Request, source attrs.Definer, minNumForms int, targetFields []string, targetList []TARGET) []modelforms.ModelForm[TARGET] {
	var formList = make([]modelforms.ModelForm[TARGET], 0, minNumForms)
	var _, field = p.getField(source)
	var rel = field.Rel()
	var revField = rel.Field()
	for i := 0; i < max(minNumForms, len(targetList)); i++ {
		var target TARGET
		var isNew = i >= len(targetList)
		if !isNew {
			target = targetList[i]
		} else {
			target = attrs.NewObject[TARGET](ctx, p.TargetType)
		}

		if revField != nil && isNew && !revField.IsPrimary() {
			var fieldName = revField.Name()

			targetDefs := attrs.Define(ctx, target)
			instRevField, _ := targetDefs.Field(fieldName)

			if err := instRevField.SetValue(source, true); err != nil {
				logger.Warnf(ctx,

					"failed to set source %T on target %T.%s: %v", source, target, fieldName, err)
			}
		}

		var form modelforms.ModelForm[TARGET]
		if p.Form != nil {
			form = p.Form()
		} else {
			var adminSite = p.resolveAdmin(ctx, r)
			var modelDef = p.findModelDefinition(adminSite, target)
			if fv := p.resolveFormView(adminSite, modelDef, isNew); fv != nil {
				form = fv.ModelForm(r, target, targetFields...)
			}
			if form == nil {
				if fd, ok := any(target).(FormDefiner[TARGET]); ok && r != nil {
					form = fd.AdminForm(r, adminSite, modelDef)
				}
			}
			if form == nil {
				form = modelforms.NewBaseModelForm(ctx, target)
			}
		}

		if p.SaveInstance != nil {
			if baseMF, ok := any(form).(*modelforms.BaseModelForm[TARGET]); ok {
				var typedForm, _ = any(form).(FORM)
				baseMF.SaveInstance = func(ctx context.Context, inst TARGET) error {
					return p.SaveInstance(ctx, typedForm, inst)
				}
			}
		}

		if len(targetFields) > 0 {
			form.SetFields(targetFields...)
		}

		var initialData = make(map[string]any)
		var relType = field.Rel().Type()
		switch {
		case relType == attrs.RelOneToMany,
			relType == attrs.RelOneToOne && rel.Through() == nil && revField != nil && !revField.IsPrimary():
			if revField != nil {
				var fieldName = revField.Name()
				var pk = attrs.PrimaryKey(ctx, source)
				if !attrs.IsZero(pk) {
					initialData[fieldName] = pk
				}

				form.AddField(fieldName, &formfields.ForeignKeyFormField{
					BaseField: fields.NewField(
						fields.Widget(formfields.ModelSelectWidget(
							false, "", chooser.BaseChooserOptions{
								TargetObject: source,
								GetPrimaryKey: func(ctx context.Context, i interface{}) interface{} {
									return attrs.PrimaryKey(ctx, i.(attrs.Definer))
								},
								Queryset: func(ctx context.Context) ([]interface{}, error) {
									return []interface{}{source}, nil
								},
							},
							nil,
						)),
						fields.Hide(true),
					),
					Field:    revField,
					Relation: revField.Rel(),
				})
			} else {
				assert.Fail(
					"ModelFormPanel: reverse field not found for one-to-many relation on field %s",
					field.Name(),
				)
			}
		case relType == attrs.RelManyToOne, relType == attrs.RelManyToMany, relType == attrs.RelOneToOne:
		default:
			assert.Fail(
				"ModelFormPanel: relation type %s not implemented",
				field.Rel().Type(),
			)
		}

		form.SetInstance(target)
		form.Load()

		// Mark existing child form fields read-only when the user lacks edit permission so values cannot be altered.
		if !isNew && !p.hasChildPerm(ctx, r, target, PERM_EDIT) {
			for _, fld := range form.Fields() {
				fld.SetReadOnly(true)
			}
		}

		var init = maps.Clone(form.InitialData())
		maps.Copy(init, initialData)
		form.SetInitial(init)

		formList = append(formList, &modelFormPanelForm[TARGET, FORM]{
			ModelForm:   form,
			panel:       p,
			req:         r,
			source:      source,
			sourceField: field,
			relation:    rel,
			isNew:       isNew,
		})
	}
	return formList
}

type adminClusterForm[FORM formsets.BaseFormSetForm, T1 attrs.Definer] struct {
	formsets.BaseFormSetForm
	FieldFromParent string
	FieldForChild   string
	FormOrdering    panels.FORM_ORDERING
}

func (c *adminClusterForm[F, T1]) FormOrder() panels.FORM_ORDERING {
	return c.FormOrdering
}

func (c *adminClusterForm[F, T1]) FormField() string {
	return c.FieldForChild
}

func (c *adminClusterForm[F, T1]) Media() media.Media {
	if m, ok := c.BaseFormSetForm.(media.MediaDefiner); ok {
		return m.Media()
	}
	return nil
}

func (c *adminClusterForm[F, T1]) ParentField() string {
	return c.FieldFromParent
}

func (c *adminClusterForm[F, T1]) Form() F {
	return c.BaseFormSetForm.(F)
}

func (c *adminClusterForm[F, T1]) Unwrap() []any {
	if unwrapper, ok := c.BaseFormSetForm.(forms.FormWrapper[any]); ok {
		return unwrapper.Unwrap()
	}
	if unwrapper, ok := c.BaseFormSetForm.(forms.FormWrapper[T1]); ok {
		var unwrapped = unwrapper.Unwrap()
		var list = make([]any, len(unwrapped))
		for i, item := range unwrapped {
			list[i] = item
		}
		return list
	}
	return []any{c.BaseFormSetForm}
}

func (m *ModelFormPanel[TARGET, FORM]) clampLimits(rel attrs.Relation) {
	if m.MaxNum == 0 {
		m.MaxNum = 100
	}

	switch rel.Type() {
	case attrs.RelManyToOne, attrs.RelOneToOne:
		if m.MinNum > 1 || m.MinNum < 0 {
			m.MinNum = 1
			logger.Warnf(context.Background(),

				"ModelFormPanel.Bind: m.MinNum > 1 || m.MinNum < 0 for ManyToOne or OneToOne relation; setting MinNum to 1")
		}

		if m.MaxNum > 1 || m.MaxNum < 0 {
			m.MaxNum = 1
			logger.Warnf(context.Background(),

				"ModelFormPanel.Bind: m.MaxNum > 1 || m.MaxNum < 0 for ManyToOne or OneToOne relation; setting MaxNum to 1")
		}

		if m.Extra > 1 || (m.MinNum == 1 && m.Extra > 0) {
			m.Extra = 0
			logger.Warnf(context.Background(),

				"ModelFormPanel.Bind: Extra > 0 for ManyToOne or OneToOne relation; setting Extra to 0")
		}
	}
}

func matchesDeletedPK[TARGET attrs.Definer](ctx context.Context, candidate attrs.Definer, deleted []TARGET) bool {
	if versatile.IsZero(candidate) {
		return false
	}
	var candPK = attrs.PrimaryKey(ctx, candidate)
	if attrs.IsZero(candPK) {
		return false
	}
	for _, inst := range deleted {
		if reflect.DeepEqual(candPK, attrs.PrimaryKey(ctx, inst)) {
			return true
		}
	}
	return false
}

func (m *ModelFormPanel[TARGET, FORM]) Forms(r *http.Request, ctx context.Context, instance attrs.Definer) (panels.FormSetObject, []formsets.BaseFormSetForm, error) {
	// Omit the inline formset when the user can neither view nor add child records so unauthorized forms are not processed.
	if !m.hasChildPerm(ctx, r, m.TargetType, PERM_VIEW_LIST) && !m.hasChildPerm(ctx, r, m.TargetType, PERM_ADD) {
		return nil, nil, nil
	}
	var f formsets.BaseFormSetForm = m.FormSet(r, ctx, instance)

	var prim, field = m.getField(instance)
	var rel = field.Rel()
	switch rel.Type() {
	case attrs.RelManyToOne:
		f = &adminClusterForm[formsets.BaseFormSetForm, attrs.Definer]{
			BaseFormSetForm: f,
			FormOrdering:    panels.FORM_ORDERING_PRE,
		}
	case attrs.RelOneToMany:
		f = &adminClusterForm[formsets.BaseFormSetForm, attrs.Definer]{
			BaseFormSetForm: f,
			FieldFromParent: prim.Name(),
			FieldForChild:   rel.Field().Name(),
			FormOrdering:    panels.FORM_ORDERING_POST,
		}
	case attrs.RelManyToMany:
		f = &adminClusterForm[formsets.BaseFormSetForm, attrs.Definer]{
			BaseFormSetForm: f,
			FieldFromParent: prim.Name(),
			FormOrdering:    panels.FORM_ORDERING_POST,
		}
	case attrs.RelOneToOne:
		var (
			o2oOrder      = panels.FORM_ORDERING_PRE
			fieldForChild string
		)
		if rel.Through() != nil {
			o2oOrder = panels.FORM_ORDERING_POST
		} else if rel.Field() != nil && !rel.Field().IsPrimary() {
			o2oOrder = panels.FORM_ORDERING_POST
			fieldForChild = rel.Field().Name()
		}
		f = &adminClusterForm[formsets.BaseFormSetForm, attrs.Definer]{
			BaseFormSetForm: f,
			FieldFromParent: prim.Name(),
			FieldForChild:   fieldForChild,
			FormOrdering:    o2oOrder,
		}
	}

	return f, []formsets.BaseFormSetForm{f}, nil
}

func (m *ModelFormPanel[TARGET, FORM]) FormSet(r *http.Request, ctx context.Context, instance attrs.Definer) formsets.ListFormSet[modelforms.ModelForm[TARGET]] {
	var _, fld = m.getField(instance)
	m.clampLimits(fld.Rel())

	var resolvedPanels = m.resolvePanels(ctx, r, instance)
	var relFld = fld.Rel().Field()
	var relFnd bool
	var targetFields = make([]string, 0, len(resolvedPanels))
	for _, panel := range resolvedPanels {
		var panelFields = panel.Fields()
		for _, fieldName := range panelFields {
			if fieldName == formsets.DELETION_FIELD_NAME || fieldName == formsets.ORDERING_FIELD_NAME {
				continue
			}
			if !relFnd && relFld != nil && !relFld.IsPrimary() && fieldName == relFld.Name() {
				relFnd = true
			}
			targetFields = append(targetFields, fieldName)
		}
	}

	if len(targetFields) > 0 && relFld != nil && !relFld.IsPrimary() && !relFnd {
		targetFields = append(targetFields, relFld.Name())
	}

	// Derive inline view, add, and delete flags from child model permissions and suppress extra rows when additions are forbidden.
	var canView = m.hasChildPerm(ctx, r, m.TargetType, PERM_VIEW_LIST)
	var canAdd = !m.DisallowAdd && m.hasChildPerm(ctx, r, m.TargetType, PERM_ADD)
	var canDelete = !m.DisallowRemove && m.hasChildPerm(ctx, r, m.TargetType, PERM_DELETE)
	var minNum = m.MinNum
	var extra = m.Extra
	if !canAdd {
		minNum = 0
		extra = 0
	}

	var seenTargets = make(map[any]struct{})
	var f *formsets.BaseFormSet[modelforms.ModelForm[TARGET]]
	f = formsets.NewBaseFormSet(
		ctx, formsets.FormsetOptions[modelforms.ModelForm[TARGET]]{
			MinNum:     minNum,
			MaxNum:     m.MaxNum,
			Extra:      extra,
			CanDelete:  canDelete,
			CanAdd:     canAdd,
			CanOrder:   true,
			HideDelete: true,
			BeforeCheckValid: func(ctx context.Context, formObj any) error {
				clear(seenTargets)
				return nil
			},
			NewForm: func(c context.Context) modelforms.ModelForm[TARGET] {
				var forms = m.GetForms(ctx, r, instance, 1, targetFields, nil)
				if pf, ok := forms[0].(*modelFormPanelForm[TARGET, FORM]); ok {
					pf.formset = f
					pf.seenTargets = &seenTargets
				}
				return forms[0]
			},
			DefaultForms: func(ctx context.Context, max, min int) ([]modelforms.ModelForm[TARGET], error) {
				var targetList []TARGET
				// Only load and include related child instances the user has view_list permission for so restricted records are not exposed.
				if canView {
					var err error
					_, targetList, err = getRelatedList[TARGET](ctx, instance, m.FieldName)
					if err != nil {
						return nil, err
					}
					var filtered = make([]TARGET, 0, len(targetList))
					for _, item := range targetList {
						if m.hasChildPerm(ctx, r, item, PERM_VIEW_LIST) {
							filtered = append(filtered, item)
						}
					}
					targetList = filtered
				}
				if (fld.Rel().Type() == attrs.RelManyToOne || fld.Rel().Type() == attrs.RelOneToOne) && len(targetList) > 1 {
					targetList = targetList[:1]
				}

				var forms = m.GetForms(ctx, r, instance, min, targetFields, targetList)
				for _, form := range forms {
					if pf, ok := form.(*modelFormPanelForm[TARGET, FORM]); ok {
						pf.formset = f
						pf.seenTargets = &seenTargets
					}
				}
				return forms, nil
			},
			DeleteForms: func(ctx context.Context, forms []modelforms.ModelForm[TARGET]) error {
				// Restrict inline deletions to child instances the user has delete permission for so unauthorized removals are ignored.
				if !canDelete {
					return nil
				}
				var permittedForms = make([]modelforms.ModelForm[TARGET], 0, len(forms))
				for _, form := range forms {
					if m.hasChildPerm(ctx, r, form.Instance(), PERM_DELETE) {
						permittedForms = append(permittedForms, form)
					}
				}
				forms = permittedForms
				if len(forms) == 0 {
					return nil
				}
				var rel = fld.Rel()
				if rel.Type() == attrs.RelManyToMany && rel.Through() != nil && reflect.TypeOf(rel.Through().Model()) == reflect.TypeOf(m.TargetType) {
					var targetFieldName = rel.Through().TargetField()
					var activeNewPKs = throughActiveTargetPKs(ctx, f, rel)
					var anyTargets = make([]any, 0, len(forms))
					for _, form := range forms {
						var tgt any
						if init := form.InitialData(); init != nil {
							tgt = init[targetFieldName]
						}
						if versatile.IsZero(tgt) {
							if inst := form.Instance(); !versatile.IsZero(inst) {
								if fld, ok := attrs.Define(ctx, inst).Field(targetFieldName); ok {
									tgt = fld.GetValue()
								}
							}
						}
						if def, pk := extractThroughTarget(ctx, rel.Model(), tgt); !attrs.IsZero(pk) {
							if _, stillActive := activeNewPKs[targetPKKey(pk)]; !stillActive {
								anyTargets = append(anyTargets, def)
							}
						}
					}
					if len(anyTargets) == 0 {
						return nil
					}
					var backRef, err = getM2MBackRef(ctx, instance, m.FieldName)
					if err != nil {
						return err
					}
					_, err = queries.ManyToManyQuerySet[attrs.Definer](backRef).
						WithContext(ctx).
						RemoveTargets(anyTargets...)
					if err != nil && !errors.Is(err, errors.NoChanges) {
						return err
					}
					return nil
				}

				var instances = make([]TARGET, 0, len(forms))
				for _, form := range forms {
					var inst = form.Instance()
					if attrs.IsZero(attrs.PrimaryKey(ctx, inst)) {
						continue
					}
					instances = append(instances, inst)
				}
				if len(instances) == 0 {
					return nil
				}
				var relType = rel.Type()
				switch {
				case relType == attrs.RelManyToMany:
					var backRef, err = getM2MBackRef(ctx, instance, m.FieldName)
					if err != nil {
						return err
					}
					var anyTargets = make([]any, len(instances))
					for i, inst := range instances {
						anyTargets[i] = inst
					}
					_, err = queries.ManyToManyQuerySet[TARGET](backRef).
						WithContext(ctx).
						RemoveTargets(anyTargets...)
					if err != nil && !errors.Is(err, errors.NoChanges) {
						return err
					}
					return nil
				case relType == attrs.RelOneToOne && rel.Through() != nil:
					var backRef, err = getO2OThroughBackRef(ctx, instance, m.FieldName)
					if err != nil {
						return err
					}
					rows, err := queries.OneToOneQuerySet[TARGET](backRef).
						WithContext(ctx).
						All()
					if err != nil {
						return err
					}
					for _, row := range rows {
						if matchesDeletedPK(ctx, row.Object, instances) {
							if _, err := queries.OneToOneQuerySet[TARGET](backRef).WithContext(ctx).Clear(ctx); err != nil {
								return err
							}
							break
						}
					}
				case relType == attrs.RelManyToOne,
					relType == attrs.RelOneToOne && rel.Through() == nil && (relFld == nil || relFld.IsPrimary()):
					initSourceState(instance)
					var defs = attrs.Define(ctx, instance)
					if srcField, ok := defs.Field(m.FieldName); ok {
						var curVal, _ = srcField.GetValue().(attrs.Definer)
						if matchesDeletedPK(ctx, curVal, instances) {
							_ = srcField.SetValue(nil, true)
							if !attrs.IsZero(attrs.PrimaryKey(ctx, instance)) && srcField.AllowNull() {
								_, err := queries.GetQuerySet(instance).
									WithContext(ctx).
									Select(m.FieldName).
									ExplicitSave().
									Update(instance)
								if err != nil && !errors.Is(err, errors.NoChanges) {
									return err
								}
							}
						}
					}
				}
				_, err := queries.GetQuerySet(m.TargetType).
					WithContext(ctx).
					Delete(instances...)
				return err
			},
		},
	)
	f.SetPrefix(m.FieldName)
	return f
}

func getRelatedList[TARGET attrs.Definer](ctx context.Context, source attrs.Definer, fieldName string) (attrs.Field, []TARGET, error) {
	var defs = attrs.Define(ctx, source)
	field, ok := defs.Field(fieldName)
	if !ok {
		return nil, nil, errors.FieldNotFound.Wrapf(
			"Field %q not found in instance of type %T", fieldName, source,
		)
	}

	var rel = field.Rel()
	var relType = rel.Type()
	if attrs.IsZero(attrs.PrimaryKey(ctx, source)) {
		goto createDefaultList
	}

	switch {
	case relType == attrs.RelManyToOne,
		relType == attrs.RelOneToOne &&
			(rel.Field() == nil || rel.Field().IsPrimary()) &&
			rel.Through() == nil:

		var v = field.GetValue()
		if !versatile.IsZero(v) {
			if target, ok := v.(TARGET); ok && !versatile.IsZero(target) {
				var targetPK = attrs.PrimaryKey(ctx, target)
				if !attrs.IsZero(targetPK) {
					var targetMeta = attrs.GetModelMeta(target)
					var primField = targetMeta.Definitions().Primary()
					if row, err := queries.GetQuerySet[TARGET](target).
						WithContext(ctx).
						Filter(primField.Name(), targetPK).
						Get(); err == nil && row != nil && !versatile.IsZero(row.Object) {
						target = row.Object
						_ = field.SetValue(target, true)
					}
				}
				var list = make([]TARGET, 1)
				list[0] = target
				return field, list, nil
			}
		}

	case relType == attrs.RelOneToOne && rel.Through() != nil:
		var backRef, err = getO2OThroughBackRef(ctx, source, fieldName)
		if err != nil {
			return nil, nil, err
		}

		rows, err := queries.OneToOneQuerySet[TARGET](backRef).
			WithContext(ctx).
			OrderBy().
			All()
		if err != nil {
			return nil, nil, errors.Wrapf(
				err, "Error fetching related objects for field %q", fieldName,
			)
		}

		if len(rows) == 0 {
			goto createDefaultList
		}

		var list = make([]TARGET, len(rows))
		for i, row := range rows {
			list[i] = row.Object
		}

		return field, list, nil

	case relType == attrs.RelOneToMany,
		relType == attrs.RelOneToOne && rel.Through() == nil && rel.Field() != nil && !rel.Field().IsPrimary():
		var qs = queries.OneToManyQuerySet[TARGET](&queries.RelRevFK[attrs.Definer]{
			Parent: &queries.ParentInfo{
				Object: source,
				Field:  field,
			},
		})

		rows, err := qs.WithContext(ctx).OrderBy().All()
		if err != nil {
			return nil, nil, errors.Wrapf(
				err, "Error fetching related objects for field %q", fieldName,
			)
		}

		var list = make([]TARGET, len(rows))
		for i, row := range rows {
			list[i] = row.Object
		}

		return field, list, nil

	case relType == attrs.RelManyToMany:
		if rel.Through() != nil && reflect.TypeOf(rel.Through().Model()) == reflect.TypeFor[TARGET]() {
			var qs = queries.ManyToManyQuerySet[attrs.Definer](&queries.RelM2M[attrs.Definer, attrs.Definer]{
				Parent: &queries.ParentInfo{
					Object: source,
					Field:  field,
				},
			})

			rows, err := qs.WithContext(ctx).OrderBy().All()
			if err != nil {
				return nil, nil, errors.Wrapf(
					err, "Error fetching related objects for field %q", fieldName,
				)
			}

			if len(rows) == 0 {
				goto createDefaultList
			}

			var (
				list            = make([]TARGET, len(rows))
				targetFieldName = rel.Through().TargetField()
				sourceFieldName = rel.Through().SourceField()
			)
			for i, row := range rows {
				var th = row.Through.(TARGET)
				var thDefs = attrs.Define(ctx, th)
				if f, ok := thDefs.Field(targetFieldName); ok {
					_ = f.SetValue(row.Object, true)
				}
				if f, ok := thDefs.Field(sourceFieldName); ok {
					_ = f.SetValue(source, true)
				}
				list[i] = th
			}

			return field, list, nil
		}

		var qs = queries.ManyToManyQuerySet[TARGET](&queries.RelM2M[attrs.Definer, attrs.Definer]{
			Parent: &queries.ParentInfo{
				Object: source,
				Field:  field,
			},
		})

		rows, err := qs.WithContext(ctx).OrderBy().All()
		if err != nil {
			return nil, nil, errors.Wrapf(
				err, "Error fetching related objects for field %q", fieldName,
			)
		}

		if len(rows) == 0 {
			goto createDefaultList
		}

		var list = make([]TARGET, len(rows))
		for i, row := range rows {
			list[i] = row.Object
		}

		return field, list, nil
	}

createDefaultList:
	var _null TARGET
	var value = field.GetValue()
	var targetList = make([]TARGET, 0)
	switch v := value.(type) {
	case TARGET:
		if !versatile.IsZero(v) {
			targetList = []TARGET{v}
		}
	case []TARGET:
		targetList = v
	case []attrs.Definer:
		for _, item := range v {
			t, ok := item.(TARGET)
			if !ok {
				return nil, nil, errors.TypeMismatch.Wrapf(
					"Item of type %T in field %q is not of expected type %T",
					item, fieldName, _null,
				)
			}
			targetList = append(targetList, t)
		}
	case queries.RelationValue:
		if !versatile.IsZero(v) {
			if obj := v.GetValue(); !versatile.IsZero(obj) {
				targetList = []TARGET{obj.(TARGET)}
			}
		}
	case queries.ThroughRelationValue:
		if !versatile.IsZero(v) {
			if t, _ := v.GetValue(); !versatile.IsZero(t) {
				targetList = []TARGET{t.(TARGET)}
			}
		}
	case queries.MultiRelationValue:
		if !versatile.IsZero(v) {
			for _, item := range v.GetValues() {
				t, ok := item.(TARGET)
				if !ok {
					return nil, nil, errors.TypeMismatch.Wrapf(
						"Item of type %T in field %q is not of expected type %T",
						item, fieldName, _null,
					)
				}
				targetList = append(targetList, t)
			}
		}
	case queries.MultiThroughRelationValue:
		if !versatile.IsZero(v) {
			for _, item := range v.GetValues() {
				if t, ok := item.Model().(TARGET); ok {
					targetList = append(targetList, t)
				} else if th, ok := item.Through().(TARGET); ok {
					targetList = append(targetList, th)
				}
			}
		}
	}
	return field, targetList, nil
}

func (m *ModelFormPanel[TARGET, FORM]) validate(rel attrs.Relation, base int, list []TARGET) (total int, canAdd bool, targets []TARGET) {
	m.clampLimits(rel)

	switch rel.Type() {
	case attrs.RelManyToOne, attrs.RelOneToOne:
		if len(list) > 1 {
			logger.Warnf(context.Background(),

				"ModelFormPanel.Bind: more than one related object found for ManyToOne or OneToOne relation; only the first will be used")
			list = list[:1]
		}
	}

	var minNumForms = m.MinNum
	var maxNumForms = m.MaxNum
	var totalForms = min(base+m.Extra, maxNumForms)
	if minNumForms > 0 && totalForms < minNumForms {
		totalForms = minNumForms
	}

	var canAddMore = maxNumForms == 0 || totalForms < maxNumForms
	return totalForms, canAddMore, list
}

func (m *ModelFormPanel[TARGET, FORM]) Bind(r *http.Request, panelCount map[string]int, form forms.Form, ctx context.Context, instance attrs.Definer, boundFields map[string]forms.BoundField, formSets panels.FormSetObject) panels.BoundPanel {
	if m.MaxNum == 0 {
		m.MaxNum = 100
	}

	// Evaluate child permissions during bind and return an empty bound panel when the user can neither view nor add child records.
	var canView = m.hasChildPerm(ctx, r, m.TargetType, PERM_VIEW_LIST)
	var canAdd = !m.DisallowAdd && m.hasChildPerm(ctx, r, m.TargetType, PERM_ADD)
	var canDelete = !m.DisallowRemove && m.hasChildPerm(ctx, r, m.TargetType, PERM_DELETE)

	if !canView && !canAdd {
		var defs = attrs.Define(ctx, instance)
		var fld, _ = defs.Field(m.FieldName)
		return &BoundModelFormPanel[TARGET, FORM]{
			Panel:       nil,
			SourceModel: instance,
			SourceField: fld,
			Context:     ctx,
			Request:     r,
		}
	}

	var field, targetList, err = getRelatedList[TARGET](ctx, instance, m.FieldName)
	if err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"ModelFormPanel.Bind: %T / %v", instance, err,
		)
	}

	_, _, targetList = m.validate(
		field.Rel(),
		len(targetList),
		targetList,
	)

	var resolvedPanels = m.resolvePanels(ctx, r, instance)
	var _panels []panels.Panel
	if len(resolvedPanels) > 0 {
		_panels = make([]panels.Panel, 0, len(resolvedPanels)+3)
		var seen = make(map[string]struct{})
		for _, panel := range resolvedPanels {
			var flds = panel.Fields()
			for _, fname := range flds {
				seen[fname] = struct{}{}
			}
			_panels = append(_panels, panel)
		}

		var _, fld = m.getField(instance)
		var relFld = fld.Rel().Field()
		if relFld != nil && !relFld.IsPrimary() && !attrs.IsZero(attrs.PrimaryKey(ctx, instance)) {
			if _, ok := seen[relFld.Name()]; !ok {
				_panels = append(_panels, panels.FieldPanel(relFld.Name()))
				seen[relFld.Name()] = struct{}{}
			}
		}

		// Only include the inline deletion field when the user has permission to delete child records.
		if _, ok := seen[formsets.DELETION_FIELD_NAME]; !ok && canDelete {
			_panels = append(_panels, panels.FieldPanel(formsets.DELETION_FIELD_NAME))
			seen[formsets.DELETION_FIELD_NAME] = struct{}{}
		}

		// Only include the inline ordering field when the user has permission to add child records.
		if _, ok := seen[formsets.ORDERING_FIELD_NAME]; !ok && canAdd {
			_panels = append(_panels, panels.FieldPanel(formsets.ORDERING_FIELD_NAME))
			seen[formsets.ORDERING_FIELD_NAME] = struct{}{}
		}
	}

	if cluster, ok := formSets.(panels.ClusterOrderableFormT[formsets.BaseFormSetForm]); ok {
		formSets = cluster.Form()
	}

	var formset formsets.ListFormSet[modelforms.ModelForm[TARGET]]
	if typ, ok := formSets.(formsets.ListFormSet[modelforms.ModelForm[TARGET]]); ok {
		formset = typ
	} else {
		formset = m.FormSet(r, ctx, instance)
	}

	return &BoundModelFormPanel[TARGET, FORM]{
		Panel:       m,
		Panels:      _panels,
		FormSet:     formset,
		SourceModel: instance,
		SourceField: field,
		Context:     ctx,
		Request:     r,
	}
}
