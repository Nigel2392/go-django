package models

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"unsafe"

	"github.com/Nigel2392/go-django/internal/sets"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/fields"
	"github.com/Nigel2392/go-django/queries/src/models/state"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/embedder"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/models"
	"github.com/Nigel2392/go-signals"
)

var (
	// Internal interfaces that the model should implement
	_ _ModelInterface  = &Model{}
	_ SaveableObject   = &Model{}
	_ DeleteableObject = &Model{}

	// Third party interfaces that the model should implement
	_ models.ContextSaver                  = &Model{}
	_ queries.CanSetup                     = &Model{}
	_ queries.DataModel                    = &Model{}
	_ queries.Annotator                    = &Model{}
	_ queries.ThroughModelSetter           = &Model{}
	_ queries.ActsAfterSave                = &Model{}
	_ queries.ActsAfterQuery               = &Model{}
	_ attrs.CanSignalChanged               = &Model{}
	_ attrs.CanCreateObject[attrs.Definer] = &Model{}
)

type proxyModel struct {
	proxy  *BaseModelProxy
	object *Model
}

// The `models` package provides a [Model] struct that is used to represent a model in the GO-Django ORM.
//
// To use the [Model] struct, simply embed it in your own [attrs.Definer] struct.
//
// This will give you access to all the extra functionality provided by the `Model` struct, such as reverse relations, annotations, and the [Model.GetQuerySet] method.
//
// To use the model directly in the code without having fetched it from the database it is recommended to use the [Setup] function on the [attrs.Definer] object,
// passing in the [attrs.Definer] object as an argument.
type Model struct {
	// internals stores the model's base information, object, definitions, and state inline to avoid per-row heap allocation.
	internals ModelOptions

	// changed is a signal which gets emitted when the
	// model is changed (e.g. fields are set, saved, etc.)
	//
	// it is a loose signal, not bound to any specific
	// signal pool. this means it is used only for this model.
	changed signals.Signal[ModelChangeSignal]

	// proxies is a map of proxy models that are bound to the current
	// model. this is used to handle proxy models that are
	// defined in the model's struct.
	proxies map[string]*proxyModel

	// data store for the model, used to store model data
	// like annotations, custom data, etc.
	data queries.ModelDataStore

	// ThroughModel is a model bound to the current
	// object, it will be set if the model is a
	// target of a ManyToMany or OneToMany relation
	// with a through model.
	ThroughModel attrs.Definer

	// annotations for the model, used to store
	// database annotation key value pairs
	Annotations map[string]any
}

// Setup sets up a [attrs.Definer] object so that it's model is properly initialized.
//
// This method is normally called automatically, but when manually defining a struct
// as a model, this method should be called to ensure the model is properly initialized.
//
// In short, this must be called if the model is not created using [attrs.NewObject].
func Setup[T attrs.Definer](ctx context.Context, def T) T {
	var model, err = ExtractModel(def)
	if err != nil {
		panic(fmt.Sprintf("failed to extract model from definer %T: %v", def, err))
	}

	if model == nil {
		panic(fmt.Sprintf("model is nil, cannot setup model for definer %T", def))
	}

	err = model.Setup(ctx, def)
	if err != nil {
		panic(fmt.Sprintf("failed to setup model %T: %v", def, err))
	}

	return def
}

func (m *Model) __Model() private { return private{} }

// checkValid checks if the model is valid and initialized.
func (m *Model) checkValid() {
	if m.internals.Base == nil {
		panic(fmt.Errorf("model base information is not set: %w", ErrModelInitialized))
	}
	if m.internals.object == nil {
		panic(fmt.Errorf("model object is not set: %w", ErrModelInitialized))
	}
}

func (m *Model) setupInitialState() {
	if m.internals.Defs == nil {
		// if the model definitions are not set, we cannot setup the state
		// a nil state assumes that the model is always changed.
		return
	}

	// Initialize the inlined ModelState in place to avoid a separate heap allocation per row.
	m.internals.state.Init(m.internals.Defs)
	m.internals.State = &m.internals.state
}

// ensureChangedSignal lazily initializes m.changed only when external listeners (such as proxies) subscribe.
func (m *Model) ensureChangedSignal(ctx context.Context) signals.Signal[ModelChangeSignal] {
	if m.changed == nil {
		m.changed = signals.New[ModelChangeSignal]("model.changed")
		m.changed.Listen(ctx, m.onChange)
	}
	return m.changed
}

// emitChange calls onChange directly when no external change listeners are registered.
func (m *Model) emitChange(ctx context.Context, ms ModelChangeSignal) {
	if m.changed == nil {
		_ = m.onChange(ctx, nil, ms)
		return
	}
	m.changed.Send(ctx, ms)
}

// onChange is a callback that is called when the model changes.
// It is used to handle changes in the model's fields to update the model's state
// when the signal is emitted.
func (m *Model) onChange(ctx context.Context, s signals.Signal[ModelChangeSignal], ms ModelChangeSignal) error {
	m.checkValid()

	if ms.Model != m {
		panic(fmt.Errorf(
			"model signal %T is not for model %T (%p != %p)",
			ms.Model, m, ms.Model, m,
		))
	}

	if m.internals.State == nil {
		m.setupInitialState()
	}

	// fmt.Printf(
	// "[onChange] Model %T received signal %s for field %s with flags %v (%v)\n",
	// m.internals.ReflectValue.Interface(),
	// s.Name(), ms.Field.Name(), ms.Flags, ms.Field.GetValue(),
	// )

	switch {
	case ms.Flags.True(FlagModelReset), ms.Flags.True(FlagModelSetup):
		// set the model's initial state
		m.setupInitialState()
		// fmt.Printf(
		// 	"Proxy model %T has been reset or setup, initial state is now set\n",
		// 	m.internals.ReflectValue.Interface(),
		// )

	case ms.Flags.True(FlagProxyChanged):
		m.internals.State.Mark(ms.StructField.Name)

		// fmt.Printf(
		// 	"Model %T proxy field %s changed to %v\n",
		// 	m.internals.ReflectValue.Interface(),
		// 	fieldName, ms.Model.internals.ReflectValue.Interface(),
		// )

	case ms.Flags.True(FlagFieldChanged):
		m.internals.State.Mark(ms.Field.Name())

	// fmt.Printf(
	// 	"Model %T field %s changed to %v\n",
	// 	m.internals.ReflectValue.Interface(),
	// 	ms.Field.Name(), ms.Field.GetValue(),
	// )

	case ms.Flags.True(FlagFieldReset):
		m.internals.State.ResetFieldState(ms.Field.Name())

	default:
		// if the signal is not for a field change, we can skip it
		panic(fmt.Errorf(
			"model signal %T is not for a field change, flags: %v",
			ms.Model, ms.Flags,
		))
	}

	return nil
}

// SignalChanged sends a signal that the model has changed.
//
// This is used to allow the [attrs.Definitions] to callback to the model
// and notify it that the model has changed, so it can update its internal state
// and trigger any necessary updates.
func (m *Model) SignalChange(fa attrs.Field, value interface{}) {
	m.checkValid()

	//	fmt.Printf(
	//		"[SignalChange] Model %T field %s changed to %v\n",
	//		m.internals.ReflectValue.Interface(),
	//		fa.Name(), value,
	//	)

	if attrs.ContextHasFlag(m.internals.Defs.Context(), attrs.CtxFlagDeferSignals) {
		return
	}

	//	if !m.internals.Flags.Is(flagFromDB) {
	//		return
	//	}

	m.emitChange(m.Defs().Context(), ModelChangeSignal{
		Model:  m,
		Field:  fa,
		Flags:  FlagFieldChanged,
		Object: m.internals.object,
	})
}

// SignalReset is called when a field's changed status should be reset.
func (m *Model) SignalReset(fa attrs.Field) {
	m.checkValid()

	if attrs.ContextHasFlag(m.internals.Defs.Context(), attrs.CtxFlagDeferSignals) {
		return
	}

	m.emitChange(m.Defs().Context(), ModelChangeSignal{
		Model:  m,
		Field:  fa,
		Flags:  FlagFieldReset,
		Object: m.internals.object,
	})
}

// State returns the current state of the model.
//
// The state is initialized when the model is setup,
// and it contains the initial values of the model's fields
// as well as the changed fields.
func (m *Model) State() *state.ModelState {
	m.checkValid()
	if m.internals.State == nil {
		m.setupInitialState()
	}
	return m.internals.State
}

// CreateObject creates a new object of the model type
// and sets it up with the model's definitions.
//
// It returns nil if the object is not valid or if the model
// is not registered with the model system.
//
// This automatically sets up the model's fields
// and handles the proxy model if it exists.
//
// This method is automatically called by the
// [attrs.NewObject] function when a new object is created.
func (_ Model) CreateObject(ctx context.Context, object attrs.Definer) attrs.Definer {
	if !attrs.IsModelRegistered(object) {
		return nil
	}

	var obj = reflect.ValueOf(object)
	if !obj.IsValid() {
		return nil
	}

	if obj.IsNil() {
		obj = reflect.New(obj.Type().Elem())
		object = obj.Interface().(attrs.Definer)
	}

	var base = getModelChain(object)
	if base == nil {
		return nil
	}

	var newObj = reflect.New(obj.Type().Elem())
	var newDefiner = newObj.Interface().(attrs.Definer)

	// Extract the embedded Model by precomputed offset when value-embedded and pass base directly to avoid re-lookup.
	var model *Model
	if base.isDirect {
		model = (*Model)(unsafe.Add(newObj.UnsafePointer(), base.directOffset))
	} else {
		var _, modelVal = embedder.FieldByIndexNew(newObj.Elem(), base.base.Index)
		model = modelVal.Addr().Interface().(*Model)
	}
	if err := model.setup(ctx, newDefiner, base); err != nil {
		return nil
	}

	if len(base.base.Index) > 1 {
		for i := 0; i < len(base.base.Index)-1; i++ {
			if i == len(base.base.Index)-1 {
				// if we are at the last index - it is the [Model] itself.
				// we do not implement the [attrs.Embedded] interface.
				break
			}

			var field = newObj.Elem().FieldByIndex(base.base.Index[:i+1])
			if field.Addr().Type().Implements(reflect.TypeOf((*attrs.Embedded)(nil)).Elem()) {
				var setupObj = field.Addr().Interface().(attrs.Embedded)
				if err := setupObj.BindToEmbedder(newDefiner); err != nil {
					assert.Fail(
						"failed to bind embedded object %T to embedder %T: %v",
						setupObj, newDefiner, err,
					)
					return newDefiner
				}
			}
		}
	}

	return newDefiner
}

func (m *Model) Setup(ctx context.Context, def attrs.Definer) (err error) {
	if def == nil {
		return ErrObjectInvalid
	}

	// Retrieve the pre-compiled model chain
	var base = getModelChain(def)
	if base == nil {
		return fmt.Errorf(
			"object %T does not have an embedded Model field: %w",
			def, ErrModelEmbedded,
		)
	}

	return m.setup(ctx, def, base)
}

func (m *Model) setup(ctx context.Context, def attrs.Definer, base *BaseModelInfo) (err error) {
	// Verify def owns this embedded Model using direct byte offset when available.
	var defValue = reflect.ValueOf(def)
	if base.isDirect {
		if selfPtr := (*Model)(unsafe.Add(defValue.UnsafePointer(), base.directOffset)); selfPtr != m {
			return fmt.Errorf(
				"object %T is not the same as the model %T, expected %p, got %p",
				def, m, selfPtr, m,
			)
		}
	} else {
		var defElem = defValue.Elem()
		var self = defElem.FieldByIndex(base.base.Index)
		if self.Addr().Pointer() != reflect.ValueOf(m).Pointer() {
			return fmt.Errorf(
				"object %T is not the same as the model %T, expected %d, got %d",
				def, m, self.Addr().Pointer(), reflect.ValueOf(m).Pointer(),
			)
		}
	}

	var (
		sigFlags    ModelSignalFlag
		oldResetObj attrs.Definer
		changedList []string
	)
	if len(base.proxies) > 0 {
		// Handle the model's proxy object if it exists.
		changedList, err = m.setupProxy(
			ctx,
			base,
			defValue,
		)
		if err != nil {
			return fmt.Errorf(
				"failed to setup proxy for model %T: %w",
				def, err,
			)
		}
	}

	// if the proxy was changed it needs
	// to be reset, we need to clear the internals
	// as some fields may be pointing to the old object
	if len(changedList) > 0 && m.internals.Base != nil {
		sigFlags.set(FlagProxySetup)
		m.internals.object = nil
		m.internals.ReflectValue = nil
		m.internals.Defs = nil
		m.changed = nil
	}

	// validate if it is the same object
	// if not, clear the defs so any old fields pointing to the old
	// object will be cleared
	if m.internals.Defs != nil && m.internals.object != nil && m.internals.object != def {
		sigFlags.set(FlagModelReset)
		oldResetObj = m.internals.Defs.Object
		m.internals.Defs = nil
		m.internals.object = nil
		m.internals.ReflectValue = nil
		m.changed = nil
	}

	// no changes were made, pointers equal according to above check
	if len(changedList) == 0 && m.internals.object != nil {
		return nil
	}

	// if the model is not setup, we need to initialize it inline without heap allocations
	if m.internals.object == nil {
		sigFlags.set(FlagModelSetup)
		m.internals = ModelOptions{
			Base:   base,
			object: def,
		}
	}

	// Skip ModelSignal and Data map allocation when no external setup/init listeners are registered.
	if sigFlags != ModelSignalFlagNone && hasModelSetupListeners() {
		var data map[string]any
		if sigFlags.True(FlagModelReset) {
			data = map[string]any{
				"old": oldResetObj,
				"new": def,
			}
		} else {
			data = make(map[string]any)
		}
		if err := SIGNAL_MODEL_SETUP.Send(ctx, ModelSignal{
			SignalInfo: ModelSignalInfo{
				Flags: sigFlags,
				Data:  data,
			},
			Model:  m,
			Object: def,
		}); err != nil {
			return fmt.Errorf(
				"failed to emit model setup signal for %T: %w",
				def, err,
			)
		}
	}

	return nil
}

// setupProxy sets up the proxy for the model if it exists.
// It checks if the proxy field is set, and if so, it extracts the
// embedded model from the proxy field and calls Setup on it with the
// provided definer proxy object.
func (m *Model) setupProxy(ctx context.Context, base *BaseModelInfo, parent reflect.Value) (changedList []string, err error) {
	if len(base.proxies) == 0 {
		return nil, nil
	}

	if parent.Kind() == reflect.Ptr {
		parent = parent.Elem()
	}

	if m.proxies == nil {
		m.proxies = make(map[string]*proxyModel)
	}

	changedList = make([]string, 0, len(base.proxies))
	for _, proxy := range base.proxies {
		var (
			rVal          = parent.FieldByIndex(proxy.rootField.Index)
			newValueIsNil = rVal.IsNil()
		)

		var currentProxy = m.proxies[proxy.rootField.Name]
		if currentProxy == nil {
			currentProxy = &proxyModel{
				proxy:  proxy,
				object: nil,
			}
			m.proxies[proxy.rootField.Name] = currentProxy
		}

		var (
			currentProxyIsNil = currentProxy.object == nil
			nilDiff           = !newValueIsNil && currentProxyIsNil
			ptrDiff           = !currentProxyIsNil && reflect.ValueOf(currentProxy.object.internals.object).Pointer() != rVal.Pointer()
			changed           = nilDiff || ptrDiff
		)

		// if the proxy is nil, we need to create a new one when specified
		if newValueIsNil && (proxy.directField.Tag.Get("auto") == "true" || proxy.rootField.Tag.Get("auto") == "true") {
			var newObj = attrs.NewObject[attrs.Definer](ctx, proxy.rootField.Type)
			rVal.Set(reflect.ValueOf(newObj))
			newValueIsNil = false
			changed = true
		}

		if !changed {
			// if the proxy is not changed, we can skip the setup
			// and return early
			continue
		}

		if rVal.IsNil() && changed && !currentProxyIsNil {
			changed = true
			currentProxy.object = nil
			m.internals.Defs = nil
			changedList = append(changedList, proxy.rootField.Name)
			continue
		}

		// if there is a difference in the pointer or one of
		// the pointers is nil, we need to reset the proxy
		if !rVal.IsNil() && changed {
			changed = true
			var proxyObj = rVal.Interface().(attrs.Definer)
			var modelValue = rVal.Elem().FieldByIndex(
				proxy.next.base.Index,
			)
			var modelPtr = modelValue.Addr().Interface()
			currentProxy.object = modelPtr.(*Model)

			// proxy object must not be nil
			if currentProxy.object == nil {
				return nil, fmt.Errorf(
					"failed to extract embedded model from proxy field %s: %w",
					proxy.rootField.Name, ErrObjectInvalid,
				)
			}

			// setup the proxy object
			err = currentProxy.object.Setup(ctx, proxyObj)
			if err != nil {
				return nil, fmt.Errorf(
					"failed to setup embedded model from proxy field %s: %w",
					proxy.rootField.Name, err,
				)
			}

			currentProxy.object.ensureChangedSignal(ctx).Listen(ctx, func(ctx context.Context, s signals.Signal[ModelChangeSignal], ms ModelChangeSignal) error {
				m.emitChange(ctx, ModelChangeSignal{
					Flags:       FlagProxyChanged,
					StructField: proxy.rootField,
					Next:        &ms,
					Model:       m,
				})
				return nil
			})
		}

		if changed {
			changedList = append(changedList, proxy.rootField.Name)
		}
	}

	return changedList, nil
}

// Define defines the fields of the model based on the provided definer
//
// Normally this would be done with [attrs.Define], the current model method
// is a convenience method which also handles the setup of the model
// as well as reverse relation setup.
func (m *Model) Define(ctx context.Context, def attrs.Definer, flds ...any) *attrs.ObjectDefinitions {
	if err := m.Setup(ctx, def); err != nil {
		panic("failed to setup model: " + err.Error())
	}

	m.checkValid()

	if m.internals.Defs != nil {
		return m.internals.Defs
	}

	m.internals.Defs = attrs.Make[attrs.Definer, any](
		ctx, def, flds,
	)

	var tableName = m.internals.Base.base.Tag.Get("table")
	if tableName != "" && m.internals.Defs.Table == "" {
		m.internals.Defs.Table = tableName
	}

	var (
		meta   = attrs.GetModelMeta(def)
		revMap = meta.ReverseMap()
	)

	if revMap.Len()+len(m.internals.Base.proxies) == 0 {
		return m.internals.Defs
	}

	if revMap.Len() == 0 {
		goto addProxies // skip reverse field creation
	}

	for head := revMap.Front(); head != nil; head = head.Next() {
		// skip creating if a custom field was already provided.
		_, ok := m.internals.Defs.Field(head.Key)
		if ok {
			continue
		}

		var (
			field attrs.Field
			key   = head.Key
			value = head.Value
			typ   = value.Type()
			from  = value.From()
		)

		var fromModelField = from.Field()
		if fromModelField == nil {
			panic(fmt.Errorf(
				"reverse relation %q in model %T does not have a field defined",
				key, def,
			))
		}

		var conf = &fields.FieldConfig{
			ScanTo:      def,
			ReverseName: key,
			Nullable:    value.Field().AllowNull(), // copy so relationship join type is properly calculated
			ColumnName:  fromModelField.ColumnName(),
			IsReverse:   true,
			Rel:         value,
		}

		switch typ {
		case attrs.RelOneToOne: // OneToOne
			if head.Value.Through() == nil {
				field = fields.NewOneToOneReverseField[attrs.Definer](def, key, conf)
			} else {
				field = fields.NewOneToOneReverseField[queries.Relation](def, key, conf)
			}
		case attrs.RelManyToOne: // ManyToOne, ForeignKey
			field = fields.NewForeignKeyField[attrs.Definer](def, key, conf)
		case attrs.RelOneToMany: // OneToMany, ForeignKeyReverse
			field = fields.NewForeignKeyReverseField[*queries.RelRevFK[attrs.Definer]](def, key, conf)
		case attrs.RelManyToMany: // ManyToMany
			field = fields.NewManyToManyField[*queries.RelM2M[attrs.Definer, attrs.Definer]](def, key, conf)
		default:
			panic("unknown relation type: " + typ.String())
		}

		if field != nil {
			m.internals.Defs.ObjectFields.Set(key, field)
		}
	}

addProxies:
	for _, proxy := range m.internals.Base.proxies {
		var (
			// create a new plain proxy object to use as target in the relation
			field        attrs.Field
			fieldName    = proxy.rootField.Name
			rNewProxyObj = reflect.New(proxy.directField.Type.Elem())
			newProxyObj  = rNewProxyObj.Interface().(attrs.Definer)
		)

		switch {
		case proxy.cTypeFieldName == "":
			// assume target field is set, ctype is not set
			// use o2o with target field
			field = fields.NewOneToOneField[attrs.Definer](def, fieldName, &fields.FieldConfig{
				ScanTo:      def,
				IsProxy:     true,
				AllowEdit:   true,
				TargetField: proxy.targetFieldName,
				Rel:         attrs.Relate(newProxyObj, proxy.targetFieldName, nil),
				ResultType:  rNewProxyObj.Type(),
			})
		case proxy.cTypeFieldName != "" && proxy.targetFieldName != "" && !proxy.controlsSaving:
			field = newProxyField(def, fieldName, &ProxyFieldConfig{
				Proxy:            newProxyObj,
				ContentTypeField: proxy.cTypeFieldName,
				TargetField:      proxy.targetFieldName,
				AllowEdit:        true,
			}, attrsFieldFunc)

		case proxy.cTypeFieldName != "" && proxy.targetFieldName != "" && proxy.controlsSaving:
			field = newProxyField(def, fieldName, &ProxyFieldConfig{
				Proxy:            newProxyObj,
				ContentTypeField: proxy.cTypeFieldName,
				TargetField:      proxy.targetFieldName,
			}, attrsFieldFunc)
		default:
			panic(fmt.Errorf(
				"proxy %s in model %T does not have a content type field or target field defined",
				proxy.rootField.Name, def,
			))
		}

		// add the proxy field to the model definitions
		m.internals.Defs.ObjectFields.Set(fieldName, field)
	}

	return m.internals.Defs
}

// Defs returns the model's definitions.
//
// If the model is not properly initialized it will panic.
func (m *Model) Defs() *attrs.ObjectDefinitions {
	m.checkValid()
	return m.internals.Defs
}

// PK returns the primary key field of the model.
//
// If the model is not properly initialized it will panic.
//
// If the model does not have a primary key defined, it will return nil.
func (m *Model) PK() attrs.Field {
	m.checkValid()

	if m.internals.Defs == nil {
		return nil
	}

	return m.internals.Defs.Primary()
}

// Object returns the object of the model.
//
// It checks if the model is properly initialized and if the object is set up,
// if the model is not properly set up, it will panic.
func (m *Model) Object() attrs.Definer {
	m.checkValid()
	return m.internals.object
}

// Saved checks if the model is saved to the database.
// It checks if the model is properly initialized and if the model's definitions
// are set up. If the model is not initialized, it returns false.
// If the model is initialized, it checks if the model was loaded from the database
// or if the primary key field is set. If the primary key field is nil, it returns false.
// If the primary key field has a value, it returns true.
// Saved does NOT check if the model's *CURRENT* state has been saved to the database.
func (m *Model) Saved() bool {
	// if the model is not initialized, it is assumed
	// that it is not saved, so we return false
	if !m.internals.isInitialized() {
		return false
	}

	// if the model was loaded from the database, it is saved
	if m.internals.Flags.Is(flagFromDB) {
		return true
	}

	// if the model has a nil primary key field,
	// we assume it is not saved.
	var pk = m.PK()
	if pk == nil {
		return false
	}

	var value, err = pk.Value()
	if err != nil {
		// if we cannot get the value of the primary key,
		// we assume it is not saved
		return false
	}

	// TODO: this might not be the best way to determine if the model was saved.
	// 		 think of stuff like pre-generated IDs
	return !attrs.IsZero(value)
}

// AfterQuery is called after a query is executed on the model.
//
// This is useful for setup after the model has been loaded from the database,
// such as setting the initial state of the model and marking it as loaded from the database.
func (m *Model) AfterQuery(ctx context.Context) error {
	m.checkValid()
	m.setupInitialState()
	m.internals.Flags = m.internals.Flags.Set(flagFromDB, true)
	return nil
}

// AfterSave is called after the model is saved to the database.
//
// This is useful for setup after the model has been saved to the database,
// such as setting the initial state of the model and marking it as loaded from the database.
func (m *Model) AfterSave(ctx context.Context) error {
	m.checkValid()
	m.internals.Flags = m.internals.Flags.Set(flagFromDB, true)
	return nil
}

// If this model was the target end of a through relation,
// this method will set the through model for this model.
func (m *Model) SetThroughModel(throughModel attrs.Definer) {
	m.ThroughModel = throughModel
}

// Annotate adds annotations to the model.
// Annotations are key-value pairs that can be used to store additional
// information about the model, such as database annotations or custom data.
func (m *Model) Annotate(annotations map[string]any) {
	if m.Annotations == nil {
		m.Annotations = make(map[string]any)
	}

	for fieldName, value := range annotations {
		f, ok := m.Defs().Field(fieldName)
		if !ok {
			continue
		}

		f.SetValue(value, true)
	}

	maps.Copy(m.Annotations, annotations)
}

// DataStore returns the data store for the model.
//
// The data store is used to store model data like annotations, custom data, etc.
// If the data store is not initialized, it will be created.
func (m *Model) DataStore() queries.ModelDataStore {
	if m.data == nil {
		m.data = make(MapDataStore)
	}
	return m.data
}

// Validate checks if the model is valid.
func (m *Model) Validate(ctx context.Context) error {
	return nil
}

type ModelLoadConfig struct {
	object         *Model
	ExcludedFields []string
	Setter         func(attrs.Definer) error // wont override the pointer value if Setter exists
	QuerySet       *queries.QuerySet[attrs.Definer]
}

func LoadSetter(setter func(attrs.Definer) error) func(*ModelLoadConfig) {
	return func(mlc *ModelLoadConfig) {
		mlc.Setter = setter
	}
}

func LoadQS(load func(qs *queries.QuerySet[attrs.Definer]) *queries.QuerySet[attrs.Definer]) func(*ModelLoadConfig) {
	return func(mlc *ModelLoadConfig) {
		mlc.QuerySet = load(queries.QS(
			mlc.object.internals.object,
		))
	}
}

func LoadExcl(fields ...string) func(*ModelLoadConfig) {
	return func(mlc *ModelLoadConfig) {
		mlc.ExcludedFields = append(mlc.ExcludedFields, fields...)
	}
}

// Load fetches the model from the database.
//
// It will override any related model if they are not explicitly
// excluded, or if they are not explicitly included in the custom queryset.
//
// This function overwrites the pointer to the original model with an object from the DB,
// the internal state of the [*Model] will be resynchronised automatically after the pointer override.
func (m *Model) Load(ctx context.Context, loadOptions ...func(*ModelLoadConfig)) error {
	if !m.internals.isInitialized() {
		return errors.NotImplemented.WithCause(fmt.Errorf(
			"cannot load model %w (base==nil: %t, object==nil: %t)",
			ErrModelInitialized, m.internals.Base == nil, m.internals.object == nil,
		))
	}

	var cnf = new(ModelLoadConfig{
		object: m,
	})
	for _, fn := range loadOptions {
		fn(cnf)
	}

	// auto generate unique filter for bound model
	var model = m.internals.object
	var uqFilter, err = queries.GenerateObjectsWhereClause(model)
	if err != nil {
		return errors.Wrapf(err, "Error generating unique filter for model %v", model)
	}

	if cnf.QuerySet == nil {
		cnf.QuerySet =
			queries.QS(model)
	}

	// load from DB
	cnf.QuerySet = cnf.
		QuerySet.
		WithContext(ctx).
		Filter(uqFilter)

	row, err := cnf.QuerySet.Get()
	if err != nil {
		return errors.Wrapf(err, "Error loading model %v", model)
	}

	// prepare for state desync
	var (
		oldInternals   = m.internals
		oldChanged     = m.changed
		oldProxies     = m.proxies
		oldThrough     = m.ThroughModel
		oldAnnotations = m.Annotations
		oldMap         = make(map[string]any, len(cnf.ExcludedFields))
	)

	// allow for excluding any fields that should remain
	// unchanged after loading from DB
	for _, fieldName := range cnf.ExcludedFields {
		f, ok := m.internals.Defs.Field(fieldName)
		if !ok {
			return errors.FieldNotFound.Wrapf(
				"Field %q not found in model %T definitions",
				fieldName, m.internals.object,
			)
		}

		oldMap[fieldName] = f.GetValue()
	}

	// pointer/state desync
	if cnf.Setter != nil {
		err = cnf.Setter(row.Object)
		if err != nil {
			return errors.Wrapf(err, "Error setting model %T to dest (%v)", model, model)
		}
	} else {
		rv := reflect.ValueOf(row.Object)
		reflect.ValueOf(m.internals.object).Elem().Set(rv.Elem())
	}

	// restore internal state after it gets copied from
	// the row because model is embedded in the reflectvalue
	// and was overwritten above
	m.internals = oldInternals
	if m.internals.State != nil {
		m.internals.State = &m.internals.state
	}
	m.changed = oldChanged
	m.proxies = oldProxies
	m.ThroughModel = oldThrough

	// merge annotations, any new ones should overwrite old ones
	if oldAnnotations != nil {
		maps.Copy(oldAnnotations, m.Annotations)
		m.Annotations = oldAnnotations
	}

	// restore values that wished to remain unchanged
	for name, val := range oldMap {
		if err := m.internals.Defs.Set(name, val); err != nil {
			return err
		}
	}

	// restore current reference
	model = m.internals.object

	base := getModelChain(model)
	if base == nil {
		// ok this really shouldn't happen...
		return fmt.Errorf(
			"object %T does not have an embedded Model field: %w",
			model, ErrModelEmbedded,
		)
	}

	// check state resynchronised successfully
	var self = reflect.ValueOf(m)
	var objVal = reflect.ValueOf(model)
	var defElem = objVal.Elem()
	var defModel = defElem.FieldByIndex(base.base.Index)
	if defModel.Addr().Pointer() != self.Pointer() {
		// this also really shouldn't happen
		return fmt.Errorf(
			"failed to load object %s model (%s) is not the same as the model %T, expected %d, got %d",
			objVal.Type(), defModel.Type(), m, defModel.Addr().Pointer(), self.Pointer(),
		)
	}

	// update any internal state that requires it (think of proxies)
	if err := m.Setup(ctx, model); err != nil {
		return errors.Wrapf(err, "Failed to re-sync model internal state after load for %T", model)
	}

	m.internals.Flags = m.internals.Flags.Set(flagFromDB, true)
	return nil
}

// Save saves the model to the database.
//
// It checks if the model is properly initialized and if the model's definitions
// are set up. If the model is not initialized, it returns an error.
//
// If the model is initialized, it calls the SaveObject method on the model's
// object, passing the current context and a SaveConfig struct that contains
// the model's object, query set, fields to save, and a force flag.
//
// The object embedding the model can choose to implement the
// [canSaveObject] interface to provide a custom save implementation.
func (m *Model) Save(ctx context.Context) error {
	if !m.internals.isInitialized() {
		return errors.NotImplemented.WithCause(fmt.Errorf(
			"cannot save model %w (base==nil: %t, object==nil: %t)",
			ErrModelInitialized, m.internals.Base == nil, m.internals.object == nil,
		))
	}

	var config SaveConfig
	if cnf, ok := saveConfigFromContext(ctx); ok {
		config = cnf
	}

	var this = m.internals.object
	config.this = this

	// This should be true, mostly - UNLESS a model
	// embeds another model that implements the
	// SaveableObject interface, in which case
	// this will turn into an ambiguous method call,
	// thus it cannot be done - this also means the object likely
	// does not override the SaveObject method, meaning it is safe
	// to call the default [Model.SaveObject] method.
	if saveAble, ok := this.(SaveableObject); ok {
		return saveAble.SaveObject(ctx, config)
	}

	logger.Debugf(
		"Model %T does not implement the `SaveableObject` interface, using default save method",
		this,
	)

	return m.SaveObject(ctx, config)
}

// Create saves the model to the database as a new object.
//
// It checks if the model is properly initialized and if the model's definitions
// are set up. If the model is not initialized, it returns an error.
func (m *Model) Create(ctx context.Context) error {
	if !m.internals.isInitialized() {
		return errors.NotImplemented.WithCause(fmt.Errorf(
			"cannot save model %w", ErrModelInitialized,
		))
	}

	var config SaveConfig
	if cnf, ok := saveConfigFromContext(ctx); ok {
		config = cnf
	}

	var this = m.internals.object
	config.this = this
	config.ForceCreate = true

	// See the comment in [Model.Save] for more information
	// about a possibly ambiguous method call.
	if saveAble, ok := this.(SaveableObject); ok {
		return saveAble.SaveObject(ctx, config)
	}

	logger.Debugf(
		"Model %T does not implement the `SaveableObject` interface, using default save method",
		this,
	)
	return m.SaveObject(ctx, config)
}

// Update saves the model to the database as an update operation.
//
// It checks if the model is properly initialized and if the model's definitions
// are set up. If the model is not initialized, it returns an error.
func (m *Model) Update(ctx context.Context) error {
	if !m.internals.isInitialized() {
		return errors.NotImplemented.WithCause(fmt.Errorf(
			"cannot save model %w", ErrModelInitialized,
		))
	}

	var config SaveConfig
	if cnf, ok := saveConfigFromContext(ctx); ok {
		config = cnf
	}

	var this = m.internals.object
	config.this = this
	config.ForceUpdate = true

	// See the comment in [Model.Save] for more information
	// about a possibly ambiguous method call.
	if saveAble, ok := this.(SaveableObject); ok {
		return saveAble.SaveObject(ctx, config)
	}

	logger.Debugf(
		"Model %T does not implement the `SaveableObject` interface, using default save method",
		this,
	)
	return m.SaveObject(ctx, config)
}

// Delete deletes the model from the database.
func (m *Model) Delete(ctx context.Context) error {
	if !m.internals.isInitialized() {
		return errors.NotImplemented.WithCause(fmt.Errorf(
			"cannot delete model %w", ErrModelInitialized,
		))
	}

	var this = m.internals.object

	// See the comment in [Model.Save] for more information
	// about a possibly ambiguous method call.
	if deleteAble, ok := this.(DeleteableObject); ok {
		return deleteAble.DeleteObject(ctx)
	}

	logger.Debugf(
		"Model %T does not implement the `DeleteableObject` interface, using default delete method",
		this,
	)
	return m.DeleteObject(ctx)
}

type saveConfigContextKey struct{}

func NewSaveConfigContext(SaveConfig SaveConfig) context.Context {
	return SaveConfigContext(context.Background(), SaveConfig)
}

func SaveConfigContext(ctx context.Context, cnf SaveConfig) context.Context {
	return context.WithValue(ctx, saveConfigContextKey{}, cnf)
}

func saveConfigFromContext(ctx context.Context) (SaveConfig, bool) {
	var cnf, ok = ctx.Value(saveConfigContextKey{}).(SaveConfig)
	if !ok {
		return SaveConfig{}, false
	}

	return cnf, true
}

type SaveConfig struct {
	// this should not be nil, it is the object itself.
	//
	// If not provided, it will be set to the model's object inside of [Model.SaveObject].
	this attrs.Definer

	// A custom queryset to use for creating or updating the model.
	QuerySet *queries.QuerySet[attrs.Definer]

	// Fields to save, if empty, all fields will be saved.
	// If the model is not loaded from the database, all fields will be saved.
	Fields []string

	// IncludeFields are fields which must be saved, even if they have not changed
	// according to the model's state.
	// This is used to force the save operation to include fields
	// that are not changed, but must be saved for some reason.
	IncludeFields []string

	ForceCreate bool
	ForceUpdate bool
}

func (cnf SaveConfig) Force() bool {
	// if ForceCreate or ForceUpdate is set, we force the save operation
	return cnf.ForceCreate || cnf.ForceUpdate
}

func (cnf SaveConfig) fields() []string {
	// if the fields are not set, we return all fields
	if len(cnf.Fields) == 0 && len(cnf.IncludeFields) == 0 {
		return nil
	}

	// if the fields are set, we return them
	var fields = make([]string, 0, len(cnf.Fields)+len(cnf.IncludeFields))
	fields = append(fields, cnf.Fields...)
	fields = append(fields, cnf.IncludeFields...)
	return fields
}

// SaveObject saves the model's object to the database.
//
// It checks if the model is properly initialized and if the model's definitions
// are set up. If the model is not initialized, it returns an error.
//
// If the model is initialized, it iterates over the model's fields and checks
// if any of the fields have changed. If any field has changed, it adds the field
// to the list of changed fields and prepares a queryset to save the model.
//
// A config struct [SaveConfig] is used to pass the model's object, queryset, fields to save,
// and a force flag to indicate whether to force the save operation.
func (m *Model) SaveObject(ctx context.Context, cnf SaveConfig) (err error) {
	if !m.internals.isInitialized() {
		return fmt.Errorf(
			"cannot save fields for %T: %w",
			m.internals.object,
			ErrModelInitialized,
		)
	}

	if m.internals.Defs == nil {
		attrs.Define(ctx, m.internals.object)
	}

	// Setup the "this" object if not provided.
	if cnf.this == nil {
		cnf.this = m.internals.object
	}

	// check if anything has changed,
	var fields = sets.NewSet(cnf.fields()...)
	if m.internals.State == nil && m.internals.Flags.Is(flagFromDB) && !cnf.Force() && len(fields) == 0 {
		// if the model was loaded from the database and no fields have changed and the state is nil,
		// we can skip saving
		return nil
	}

	if !m.internals.State.Changed(true) && m.internals.Flags.Is(flagFromDB) && !cnf.Force() && len(fields) == 0 {
		// if nothing has changed, we can skip saving
		return nil
	}

	if m.internals.Defs == nil || m.internals.Defs.ObjectFields == nil {
		assert.Fail(
			"Model %T is not properly initialized (%t %t)",
			m.internals.object,
			m.internals.Defs == nil,
			m.internals.Defs != nil && m.internals.Defs.ObjectFields == nil,
		)
	}

	// Start transaction, if one was already started this is a no-op.
	var transaction drivers.Transaction
	if queries.QUERYSET_CREATE_IMPLICIT_TRANSACTION {
		ctx, transaction, err = queries.StartTransaction(ctx)
		if err != nil {
			return fmt.Errorf(
				"failed to start transaction for model %T: %w",
				m.internals.object, err,
			)
		}
	} else {
		transaction = queries.NullTransaction()
	}
	defer transaction.Rollback(ctx)

	// Create an actor for the model,
	// if the model does not implement the
	// actor interfaces, this is a no-op.
	var actor = queries.Actor(cnf.this)
	var (
		preFn, postFn func(ctx context.Context) (context.Context, error)
		actorStr      string
	)
	switch {
	case cnf.ForceCreate || !m.internals.Flags.Is(flagFromDB):
		preFn, postFn = actor.BeforeCreate, actor.AfterCreate
		actorStr = "Create"
	case cnf.ForceUpdate || m.internals.Flags.Is(flagFromDB):
		preFn, postFn = actor.BeforeUpdate, actor.AfterUpdate
		actorStr = "Update"
	default:
		preFn, postFn = actor.BeforeSave, actor.AfterSave
		actorStr = "Save"
	}

	ctx, err = preFn(ctx)
	if err != nil {
		return fmt.Errorf(
			"failed to run Before%s for model %T: %w",
			actorStr, cnf.this, err,
		)
	}

	var (
		// if the model was not loaded from the database,
		// we automatically assume all changes are to be saved
		anyChanges = !m.internals.Flags.Is(flagFromDB)

		// Setup to save fields / select relevant fields to update.
		selectFields   = make([]interface{}, 0)
		saveBeforeSelf = make([]queries.SaveableField, 0, m.internals.Defs.ObjectFields.Len())
		saveAfterSelf  = make([]queries.SaveableDependantField, 0, m.internals.Defs.ObjectFields.Len())
	)
	for name, field := range m.internals.Defs.ObjectFields.Iter() {

		// if there was a list of fields provided and if
		// the field is not in the list of fields to save, we skip it
		var mustInclField bool
		if len(fields) > 0 {
			if !fields.Contains(name) && !cnf.Force() && m.internals.Flags.Is(flagFromDB) {
				continue
			}
			mustInclField = true
		}

		// No changes were made to the field, we can skip it.
		var hasChanged = m.internals.State.FieldChanged(name)
		if !hasChanged && !mustInclField && !cnf.Force() && m.internals.Flags.Is(flagFromDB) {
			continue
		}

		if attrs.IsEmbeddedField(field) {
			// if the field is an embedded field, we skip it
			// as it is not a field that can be saved directly
			// and it will be handled by the parent model.
			continue
		}

		if err := field.Validate(); err != nil {
			return fmt.Errorf(
				"failed to validate field %s in model %T: %w",
				name, cnf.this, err,
			)
		}

		//	fmt.Printf(
		//		"[SaveObject] Model %T field %s changed: %v, must include: %v, force: %v, value: %#v\n",
		//		cnf.this, head.Value.Name(), hasChanged, mustInclField, cnf.Force, head.Value.GetValue(),
		//	)

		// Check if the field is a Saver or a SaveableField.
		// If it is a Saver, we need to panic and inform the user
		// that they need to use a ContextSaver to maintain transaction integrity.
		switch fld := field.(type) {
		case models.Saver:
			panic(fmt.Errorf(
				"model %T field %s is a Saver, which is not supported in Save(), a ContextSaver is required to maintain transaction integrity",
				cnf.this, name,
			))
		case queries.SaveableField:
			saveBeforeSelf = append(saveBeforeSelf, fld)
		case queries.SaveableDependantField:
			saveAfterSelf = append(saveAfterSelf, fld)
		}

		// Add the field name to the list of changed fields.
		// This is used to determine which fields to save in the query set.
		selectFields = append(selectFields, name)
		anyChanges = true
	}

	validator, ok := m.internals.object.(queries.ContextValidator)
	if ok {
		if err := validator.Validate(ctx); err != nil {
			return fmt.Errorf(
				"failed to validate model %T: %w",
				cnf.this, err,
			)
		}
	}

	// if no changes were made and the force flag is not set,
	// we can skip saving the model
	if !anyChanges && !cnf.Force() && len(cnf.Fields) == 0 && m.internals.Flags.Is(flagFromDB) {
		return nil
	}

	// Save fields which do not depend on the model itself,
	// these are fields that can be / should be saved before the model itself is saved.
	// If returned error is NoChanges, all is ok.
	for _, field := range saveBeforeSelf {
		if err := saveField(ctx, "before", &cnf, field, saveRegularField); err != nil && !errors.Is(err, errors.NoChanges) {
			return err
		}
	}

	// Setup the query set if not provided.
	var querySet = cnf.QuerySet
	if querySet == nil {
		querySet = queries.
			GetQuerySet(cnf.this).
			Select(selectFields...).
			ExplicitSave()
	}

	// Add the context to the query set.
	querySet = querySet.
		WithContext(actor.Fake(ctx,
			queries.FlagActsAfterCreate,
			queries.FlagActsAfterUpdate,
		))

	// Perform the save operation on the model.
	// If the model is already saved, it will update the model,
	var updated int64
	var saved = m.Saved()
	if saved && !cnf.ForceCreate || cnf.ForceUpdate {
		updated, err = querySet.Update(cnf.this)
	} else {
		_, err = querySet.Create(cnf.this)
	}
	if err != nil {
		return errors.SaveFailed.WithCause(fmt.Errorf(
			"failed to %s model %T: %w",
			strings.ToLower(actorStr), m.internals.object, err,
		))
	}

	// If no changes were made and the model was saved,
	// we return an error indicating that no rows were affected.
	if queries.IsCommitContext(ctx) && (saved || cnf.ForceUpdate) && updated == 0 && !cnf.ForceCreate {
		// sql.ErrNoRows
		return errors.NoChanges.WithCause(fmt.Errorf(
			"model %T was not saved: %w",
			m.internals.object, sql.ErrNoRows,
		))
	}

	// Save all fields that depend on the model itself,
	// these are fields that should be saved after the model itself is saved.
	// This is useful for fields that depend on the model's primary key or other fields.
	// If returned error is NoChanges, all is ok.
	for _, field := range saveAfterSelf {
		if err := saveField(ctx, "after", &cnf, field, saveDependantField); err != nil && !errors.Is(err, errors.NoChanges) {
			return err
		}
	}

	// reset the state after saving
	m.internals.State.Reset()
	m.internals.Flags = m.internals.Flags.Set(flagFromDB, true)

	ctx, err = postFn(ctx)
	if err != nil {
		return fmt.Errorf(
			"failed to run After%s for model %T: %w",
			actorStr, cnf.this, err,
		)
	}

	return transaction.Commit(ctx)
}

func (m *Model) DeleteObject(ctx context.Context) error {
	var this = m.internals.object
	var defs = attrs.Define(ctx, this)
	var prim = defs.Primary()
	if prim == nil {
		return fmt.Errorf(
			"cannot delete model %T: no primary key defined",
			this,
		)
	}

	where, err := queries.GenerateObjectsWhereClause(this)
	if err != nil {
		return fmt.Errorf(
			"failed to generate where clause for model %T: %w",
			this, err,
		)
	}

	actor := queries.Actor(this)
	ctx, err = actor.BeforeDelete(ctx)
	if err != nil {
		return fmt.Errorf(
			"failed to run BeforeDelete for model %T: %w",
			this, err,
		)
	}

	_, err = queries.GetQuerySetWithContext(actor.Fake(ctx, queries.FlagActsAfterDelete), this).
		Filter(where).
		Delete()
	if err != nil {
		return fmt.Errorf(
			"failed to delete model %T: %w",
			this, err,
		)
	}

	// After the delete operation, we can reset the model's state
	m.internals.Flags = m.internals.Flags.Set(flagFromDB, false)

	if m.internals.State != nil {
		m.internals.State.Reset()
	}

	_, err = actor.AfterDelete(ctx)
	if err != nil {
		return fmt.Errorf(
			"failed to run AfterDelete for model %T: %w",
			this, err,
		)
	}

	return nil
}

func saveRegularField(ctx context.Context, cnf *SaveConfig, field queries.SaveableField) error {
	return field.Save(ctx)
}

func saveDependantField(ctx context.Context, cnf *SaveConfig, field queries.SaveableDependantField) error {
	return field.Save(ctx, cnf.this)
}

func saveField[T attrs.FieldDefinition](ctx context.Context, action string, cnf *SaveConfig, field T, save func(ctx context.Context, cnf *SaveConfig, field T) error) error {
	var err error

	if saver, ok := any(field).(T); ok {
		err = save(ctx, cnf, saver)
	}

	if err != nil {
		if !errors.Is(err, errors.NotImplemented) {
			return fmt.Errorf(
				"%ssave failed field %T(%q) in model %T: %w",
				action, field, field.Name(), cnf.this, err,
			)
		}

		logger.Warnf(
			"(%s) field %T(%q) in model %T is not saveable, skipping: %v",
			action, field, field.Name(), cnf.this, err,
		)
	}

	return nil
}
