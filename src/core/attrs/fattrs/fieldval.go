package fattrs

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"reflect"

	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/attrutils"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/versatile/bitcheck"
	"github.com/Nigel2392/versatile/scan"
)

type fieldFlag uint64

const (
	flagNone    fieldFlag = iota
	flagIsModel fieldFlag = 1 << iota
	flagIsValuer
	flagIsScanner
	flagIsPtrScanner
	flagIsLabeler
	flagIsPtrLabeler
	flagIsHelper
	flagIsPtrHelper
	flagIsBinder
	flagIsPtrBinder
	flagSetupNilVal

	// value types, anything that can be initialised with `var myVar [TYPE]`
	flagIsBasic
	flagHasColumn
	flagHasColumnName

	F_IS_REVERSE_FLD
)

type PtrFieldConfig[MODEL attrs.Definer, VALUE any] struct {
	attrs.Config
	Flags    fieldFlag
	Validate func(obj MODEL, value VALUE) error
	New      func() VALUE
}

type Config[MODEL attrs.Definer, VALUE any] = PtrFieldConfig[MODEL, VALUE]

type pendingFieldConf[MODEL attrs.Definer, VALUE any] struct {
	confFunc  func() PtrFieldConfig[MODEL, VALUE]
	fieldName string
	optsKey   []string
}

type ptrFieldOpts[MODEL attrs.Definer, VALUE any] struct {
	flags         fieldFlag                          //   8B [0..7]   hot (0-offset load)
	fieldName     string                             //  16B [8..23]  hot
	typ           reflect.Type                       //  16B [24..39] hot
	isNil         func(*VALUE) bool                  //   8B [40..47] hot
	getDefault    func(obj MODEL) *VALUE             //   8B [48..55] hot
	newValue      func() VALUE                       //   8B [56..63] fills CL0
	validateValue func(obj MODEL, value VALUE) error //   8B [64..71]
	bindError     func(error)                        //   8B [72..79]
	sfld          *reflect.StructField               //   8B optional cached struct field (set by Schema)
	attrs.Config                                     // 296B cold
}

func (p *ptrFieldOpts[MODEL, VALUE]) errorBound(err error) {
	if p.bindError != nil {
		p.bindError(err)
		return
	}

	panic(fmt.Errorf("error during binding of value: %w", err))
}

type ptrField[MODEL attrs.Definer, VALUE any] struct {
	opts    *ptrFieldOpts[MODEL, VALUE]     //  8B [0..7]   hot
	val     *VALUE                          //  8B [8..15]  hot
	obj     MODEL                           //  8B [16..23] hot
	defs    attrs.Definitions               // 16B [24..39] hot
	pending *pendingFieldConf[MODEL, VALUE] //  8B [40..47] nil at runtime
}

var (
	_DEFINER = reflect.TypeOf((*attrs.Definer)(nil)).Elem()
	_SCANNER = reflect.TypeOf((*sql.Scanner)(nil)).Elem()
	_VALUER  = reflect.TypeOf((*driver.Valuer)(nil)).Elem()
	_BINDER  = reflect.TypeOf((*attrs.Binder)(nil)).Elem()
	_LABELER = reflect.TypeFor[attrs.Labeler]()
	_HELPER  = reflect.TypeFor[attrs.Helper]()
)

func ptrConf_Value_CheckNil[VALUE any](v *VALUE) bool {
	val := reflect.ValueOf(*v)
	return !val.IsValid() || val.IsNil()
}

func ptrConf_Value_NeverNil[VALUE any](v *VALUE) bool {
	return false
}

func ptrConf_Validate_Nop[MODEL attrs.Definer, VALUE any](obj MODEL, value VALUE) error {
	return nil
}

func ptrConf_Default_Nil[MODEL attrs.Definer, VALUE any](obj MODEL) *VALUE {
	return nil
}

// only to be used on value types that can be initialized by just
// referencing the type in a var statement: `var myVar [TYPE]`
func ptrConf_newZeroVal[TYPE any]() (v TYPE) {
	return v
}

func ptrFieldConfigToOptions[MODEL attrs.Definer, VALUE any](fld *ptrField[MODEL, VALUE], conf PtrFieldConfig[MODEL, VALUE]) *ptrFieldOpts[MODEL, VALUE] {
	var fieldName = fld.Name()
	var opts = &ptrFieldOpts[MODEL, VALUE]{
		fieldName:     fieldName,
		typ:           reflect.TypeFor[VALUE](),
		validateValue: conf.Validate,
		newValue:      conf.New,
		flags:         conf.Flags,
	}

	var (
		rTPtr = reflect.TypeOf(new(VALUE))
		rT    = rTPtr.Elem()
	)

	// setup flags
	if rTPtr.Implements(_SCANNER) {
		opts.flags = bitcheck.Set(opts.flags, flagIsPtrScanner, true)
	}
	if rT.Implements(_SCANNER) {
		opts.flags = bitcheck.Set(opts.flags, flagIsScanner, true)
	}
	if rTPtr.Implements(_BINDER) {
		opts.flags = bitcheck.Set(opts.flags, flagIsPtrBinder, true)
	}
	if rT.Implements(_BINDER) {
		opts.flags = bitcheck.Set(opts.flags, flagIsBinder, true)
	}
	if rT.Implements(_VALUER) {
		opts.flags = bitcheck.Set(opts.flags, flagIsValuer, true)
	}

	if rTPtr.Implements(_LABELER) {
		opts.flags = bitcheck.Set(opts.flags, flagIsPtrLabeler, true)
	}

	if rT.Implements(_LABELER) {
		opts.flags = bitcheck.Set(opts.flags, flagIsLabeler, true)
	}

	if rTPtr.Implements(_HELPER) {
		opts.flags = bitcheck.Set(opts.flags, flagIsPtrHelper, true)
	}

	if rT.Implements(_HELPER) {
		opts.flags = bitcheck.Set(opts.flags, flagIsHelper, true)
	}

	if rT == _DEFINER || rT.Implements(_DEFINER) {
		opts.flags = bitcheck.Set(opts.flags, flagIsModel, true)
	}

	/*

		The following block is supposed to and should always adhere to
		the structure in [attrs.relFromConfig].

	*/
	var rel attrs.Relation
	switch {
	case conf.Config.RelForeignKey != nil:
		//	attrs.RelManyToOne
		rel = conf.Config.RelForeignKey
		opts.flags = bitcheck.Set(opts.flags, flagHasColumn, true)

	case conf.Config.RelManyToMany != nil:
		//	attrs.RelManyToMany
		rel = conf.Config.RelManyToMany
		opts.flags = bitcheck.Set(opts.flags, flagHasColumn, false)

	case conf.Config.RelOneToOne != nil:
		//	attrs.RelOneToOne
		rel = conf.Config.RelOneToOne
		opts.flags = bitcheck.Set(opts.flags, flagHasColumn, rel.Through() == nil)

	case conf.Config.RelForeignKeyReverse != nil:
		//	attrs.RelOneToMany
		rel = conf.Config.RelForeignKeyReverse
		opts.flags = bitcheck.Set(opts.flags, flagHasColumn, false)
		opts.flags = bitcheck.Set(opts.flags, F_IS_REVERSE_FLD, true)

	default:
		opts.flags = bitcheck.Set(opts.flags, flagHasColumn, true)
	}

	if conf.Config.Column != "" {
		opts.flags = bitcheck.Set(opts.flags, flagHasColumnName, true)
	}

	if rel != nil {
		var relThrough = rel.Through()
		if relThrough != nil {
			opts.flags = bitcheck.Set(opts.flags, flagHasColumn, false)
		}
	} else {
		var _rel, fwd, ok = attrs.GetRelationMeta(fld.obj, fieldName)
		if ok && !fwd {
			switch _rel.Type() {
			case attrs.RelManyToMany:
				conf.Config.RelManyToMany = _rel
			case attrs.RelManyToOne:
				conf.Config.RelForeignKey = _rel
			case attrs.RelOneToMany:
				conf.Config.RelForeignKeyReverse = _rel
			case attrs.RelOneToOne:
				conf.Config.RelOneToOne = _rel
			}

			rel = _rel

			opts.flags = bitcheck.Set(opts.flags, F_IS_REVERSE_FLD, true)
		}
	}

	if bitcheck.Is(opts.flags, flagIsBinder) || bitcheck.Is(opts.flags, flagIsPtrBinder) {
		opts.flags = bitcheck.Set(opts.flags, flagSetupNilVal, true)
	}

	// set up default value func
	switch _default := conf.Default.(type) {
	case func(MODEL) *VALUE:
		opts.getDefault = _default

	case func(attrs.Definer) *VALUE:
		opts.getDefault = func(obj MODEL) *VALUE {
			d := _default(obj)
			return d
		}

	case func(MODEL) VALUE:
		opts.getDefault = func(obj MODEL) *VALUE {
			d := _default(obj)
			return &d
		}

	case func(attrs.Definer) VALUE:
		opts.getDefault = func(obj MODEL) *VALUE {
			d := _default(obj)
			return &d
		}

	case func() *VALUE:
		opts.getDefault = func(_ MODEL) *VALUE {
			return _default()
		}

	case func() VALUE:
		opts.getDefault = func(_ MODEL) *VALUE {
			d := _default()
			return &d
		}
	case *VALUE:
		opts.getDefault = func(obj MODEL) *VALUE {
			if _default == nil {
				var z VALUE
				return &z
			}
			d := *_default
			return &d
		}

	case VALUE:
		opts.getDefault = func(obj MODEL) *VALUE {
			v := _default
			return &v
		}

	case nil, NULL:
		opts.getDefault = ptrConf_Default_Nil

	default:
		panic(fmt.Sprintf("Invalid default type %T", _default))

	}

	// setup nil check function
	switch rT.Kind() {
	case reflect.Pointer,
		reflect.Interface,
		reflect.Map,
		reflect.Slice,
		reflect.Chan,
		reflect.Func:

		// set nil check
		opts.isNil = ptrConf_Value_CheckNil

		if opts.newValue == nil {
			switch rT.Kind() {
			case reflect.Pointer:
				opts.newValue = func() (v VALUE) {
					return reflect.New(rT.Elem()).Interface().(VALUE)
				}
			case reflect.Map:
				opts.newValue = func() VALUE {
					return reflect.MakeMap(rT).Interface().(VALUE)
				}
			case reflect.Slice:
				opts.newValue = func() VALUE {
					return reflect.MakeSlice(rT, 0, 0).Interface().(VALUE)
				}
			case reflect.Interface, reflect.Chan, reflect.Func:
				opts.newValue = ptrConf_newZeroVal[VALUE] // typed nil by default
			}
		}

	default:
		// can never be nil
		opts.isNil = ptrConf_Value_NeverNil

		opts.flags = bitcheck.Set(opts.flags, flagIsBasic, true)

		if opts.newValue == nil {
			opts.newValue = ptrConf_newZeroVal[VALUE]
		}
	}

	if opts.validateValue == nil {
		opts.validateValue = ptrConf_Validate_Nop
	}

	if opts.newValue == nil {
		panic(fmt.Sprintf("opts.newValue should not be nil for %q", fieldName))
	}

	if conf.Label == nil && !bitcheck.Isnt(opts.flags, flagIsLabeler|flagIsPtrLabeler) {
		if rel != nil {
			var cTypeDef = contenttypes.DefinitionForObject(rel.Model())
			if cTypeDef != nil {
				conf.Label = cTypeDef.Label
			}
		}

		if conf.Label == nil {
			conf.Label = attrs.NiceName(fieldName)
		}
	}

	opts.Config = conf.Config

	return opts
}

func ConfPrimary[MODEL attrs.Definer, VALUE any]() PtrFieldConfig[MODEL, VALUE] {
	return PtrFieldConfig[MODEL, VALUE]{
		Primary: true,
	}
}

func ConfZero[MODEL attrs.Definer, VALUE any]() PtrFieldConfig[MODEL, VALUE] {
	return PtrFieldConfig[MODEL, VALUE]{}
}

func ConfNullBlank[MODEL attrs.Definer, VALUE any]() PtrFieldConfig[MODEL, VALUE] {
	return PtrFieldConfig[MODEL, VALUE]{
		Null:  true,
		Blank: true,
	}
}

func Field[MODEL attrs.Definer, VALUE any](obj MODEL, name string, ptr *VALUE, cnf func() PtrFieldConfig[MODEL, VALUE], optionsKey ...string) attrs.Field {
	var opts, ok = GetOptions[*ptrFieldOpts[MODEL, VALUE]](reflect.TypeOf(obj), name, optionsKey...)
	if !ok && cnf == nil {
		panic(fmt.Sprintf("options were not configured for field %q in type %T", name, obj))
	}

	var f = &ptrField[MODEL, VALUE]{
		obj:  obj,
		val:  ptr,
		opts: opts,
	}

	if !ok {
		f.pending = &pendingFieldConf[MODEL, VALUE]{
			confFunc:  cnf,
			fieldName: name,
			optsKey:   optionsKey,
		}
	}

	return f
}

func (r *ptrField[M, V]) useOpts() *ptrFieldOpts[M, V] {
	if r.opts != nil {
		return r.opts
	}

	if r.pending != nil {
		r.opts = ptrFieldConfigToOptions(r, r.pending.confFunc())
	}

	return r.opts
}

func (f *ptrField[M, V]) Check(ctx context.Context) []checks.Message {
	return f.useOpts().ConfigCheck(ctx, f, f.obj)
}

func (r *ptrField[M, V]) OnModelRegister(model attrs.Definer, outer attrs.FieldDefinition) error {
	if r.pending != nil {
		r.opts = ptrFieldConfigToOptions(r, r.pending.confFunc())
		AddOptions(
			reflect.TypeOf(r.obj),
			r.pending.fieldName,
			r.opts,
			r.pending.optsKey...,
		)
		r.pending = nil
	}
	return nil
}

func (r *ptrField[M, V]) Embedded() bool {
	return r.useOpts().Config.Embedded()
}

func (r *ptrField[M, V]) ForSelectAll() bool {
	if bitcheck.Is(r.opts.flags, F_IS_REVERSE_FLD) {
		return false
	}
	return bitcheck.Is(r.opts.flags, flagHasColumn)
}

func (r *ptrField[M, V]) CanMigrate() bool {
	return bitcheck.Is(r.opts.flags, flagHasColumn)
}

func (r *ptrField[M, V]) AllowDBEdit() bool {
	return bitcheck.Is(r.opts.flags, flagHasColumn) && !bitcheck.Is(r.opts.flags, F_IS_REVERSE_FLD)
}

func (r *ptrField[M, V]) IsReverse() bool {
	return bitcheck.Is(r.opts.flags, F_IS_REVERSE_FLD)
}

//	func (r *ptrField[M, V]) AllowReverseRelation() bool {
//		return bitcheck.Is(r.opts.flags, flagHasColumn)
//	}

func (r *ptrField[M, V]) StructField() *reflect.StructField {
	if r.opts != nil && r.opts.sfld != nil {
		return r.opts.sfld
	}

	var rv = reflect.TypeOf(r.obj)
	if rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}

	var fld, _ = attrutils.GetStructField(rv, r.Name())
	return fld
}

func (r *ptrField[M, V]) CanDirectScan() bool {
	if r.defs != nil && reflect.TypeOf(r.obj) != reflect.TypeOf(r.defs.Instance()) {
		return false
	}
	opts := r.useOpts()
	return bitcheck.Isnt(opts.flags, schemaDirectScanSkipFlags) && isDirectDestType[V]() && r.Rel() == nil && r.StructField() != nil
}

func (r *ptrField[M, V]) Name() string {
	if r.opts != nil {
		return r.opts.fieldName
	}
	return r.pending.fieldName
}

func (r *ptrField[M, V]) FieldDefinitions() attrs.Definitions             { return r.defs }
func (r *ptrField[M, V]) BindToDefinitions(definitions attrs.Definitions) { r.defs = definitions }

func (r *ptrField[M, V]) Label(ctx context.Context) string {
	f := r.useOpts()

	if f.Config.Label != nil {
		var text, ok = trans.GetText(ctx, f.Config.Label)
		if ok {
			return text
		}
	}

	if !bitcheck.Isnt(f.flags, flagIsLabeler|flagIsPtrLabeler) && !f.isNil(r.val) {
		var val any
		if bitcheck.Is(f.flags, flagIsLabeler) {
			val = *r.val
		} else {
			val = r.val
		}

		labeler := val.(attrs.Labeler)
		label := labeler.Label(ctx)
		if label != "" {
			return label
		}
	}

	return trans.T(ctx, attrs.NiceName(r.Name()))
}

func (r *ptrField[M, V]) HelpText(ctx context.Context) string {
	f := r.useOpts()

	if f.Config.HelpText != nil {
		t, ok := trans.GetText(ctx, f.Config.HelpText)
		if !ok {
			panic(fmt.Sprintf(
				"HelpText for field %q (%T) is not a `string` or `function(context) string`, got %T",
				r.Name(), r.val, f.Config.HelpText,
			))
		}
		return t
	}

	if !bitcheck.Isnt(f.flags, flagIsHelper|flagIsPtrHelper) && !f.isNil(r.val) {
		var val any
		if bitcheck.Is(f.flags, flagIsHelper) {
			val = *r.val
		} else {
			val = r.val
		}

		labeler := val.(attrs.Helper)
		label := labeler.HelpText(ctx)
		if label != "" {
			return label
		}
	}

	return ""
}

func (r *ptrField[M, V]) Instance() attrs.Definer { return r.obj }

func (r *ptrField[M, V]) Rel() (rel attrs.Relation) {
	f := r.useOpts()

	if f.Config.RelForeignKey == nil &&
		f.Config.RelManyToMany == nil &&
		f.Config.RelOneToOne == nil &&
		f.Config.RelForeignKeyReverse == nil {
		return nil
	}

	if r.defs == nil || attrs.ContextHasFlag(r.defs.Context(), attrs.CtxFlagRegistering) {
		rel = f.Config.RelFromConfig(nil, r)
	} else {
		rel = f.Config.RelFromConfig(reflect.TypeOf(r.obj), r)
	}

	return rel
}

func (r *ptrField[M, V]) ColumnName() string {

	if bitcheck.Is(r.useOpts().flags, flagHasColumnName) {
		if r.useOpts().Config.Column != "" {
			return r.useOpts().Config.Column
		}
	}

	var rel = r.Rel()
	if rel == nil {
		return attrs.ColumnName(r.Name())
	}

	var from = rel.From()
	if from != nil && from.Field() != r {
		return from.Field().ColumnName()
	}

	switch rel.Type() {
	case attrs.RelOneToOne, attrs.RelOneToMany, attrs.RelManyToMany:
		var primary = r.defs.Primary()
		return primary.ColumnName()
	}

	return attrs.ColumnName(r.Name())
}
func (r *ptrField[M, V]) Type() reflect.Type { return reflect.TypeFor[V]() }
func (r *ptrField[M, V]) Attrs() map[string]any {
	atts := r.useOpts().Attrs()
	atts[attrs.AttrNameKey] = r.Name()
	return atts
}
func (r *ptrField[M, V]) IsPrimary() bool  { return r.useOpts().IsPrimary() }
func (r *ptrField[M, V]) AllowNull() bool  { return r.useOpts().AllowNull() }
func (r *ptrField[M, V]) AllowBlank() bool { return r.useOpts().AllowBlank() }
func (r *ptrField[M, V]) AllowEdit() bool  { return r.useOpts().AllowEdit() }
func (r *ptrField[M, V]) Options(ctx context.Context) ([]attrs.Option, error) {
	opts, _, err := attrs.TryOptions(ctx, r.useOpts().Config.Options, r.obj)
	return opts, err
}

// func (r *ptrField[M, V]) FormField() fields.Field { return r.useOpts().FormField() }

// impact of this is negligible, but utility is great for spaghetti code, allowing
// for deep dependencies on instance values to determine which formfield to use
func (r *ptrField[M, V]) FormField() fields.Field {
	conf := r.useOpts().Config
	opts := conf.FormOptions(r)
	return conf.GetFormField(r, reflect.ValueOf(r.val), opts...)
}

func (r *ptrField[M, V]) ToString() string { return attrs.ToString(r.GetValue()) }

func (r *ptrField[M, V]) SetValue(v interface{}, force bool) error {
	if bitcheck.Is(r.useOpts().flags, flagIsModel) {
		var rt reflect.Type
		d, ok := v.(attrs.Definer)
		if !ok {
			goto scanNow
		}

		rt = reflect.TypeOf(d)
		if rt == nil {
			goto scanNow
		}

		if rt == r.opts.typ {
			*r.val = d.(V)
			return r.wasSet(nil)
		}

		if rt.AssignableTo(r.opts.typ) {
			*r.val = d.(V)
			return r.wasSet(nil)
		}

		if rt.ConvertibleTo(r.opts.typ) {
			rv := reflect.ValueOf(v).Convert(r.opts.typ)
			*r.val = rv.Interface().(V)
			return r.wasSet(nil)
		}
	}

scanNow:
	wasSet, err := scan.Scan(r.val, v, scan.SF_DEFAULT)
	if wasSet {
		return r.wasSet(err)
	}

	var (
		src = reflect.ValueOf(v)
		typ = src.Type()
	)

	if typ == nil || !src.IsValid() {
		return nil
	}

	if typ.ConvertibleTo(r.opts.typ) {
		src = src.Convert(r.opts.typ)
		typ = src.Type()
	}

	if typ.AssignableTo(r.opts.typ) {
		return r.set(src)
	}

	// if is model we can create new value of type V
	// and set the scanned v as it's primary key.
	// this wont work if the field type itself is an interface.
	if bitcheck.Is(r.opts.flags, flagIsModel) && r.opts.typ != _DEFINER {
		var newModel = reflect.New(r.opts.typ.Elem())
		var newModelV = newModel.Interface().(attrs.Definer)
		if err := attrs.SetPrimaryKey(r.defs.Context(), newModelV, v); err != nil {
			return err
		}
		return r.set(newModel)
	}

	return errors.TypeMismatch.Wrapf(
		"%s is not assignable nor convertible to %s",
		typ, r.opts.typ,
	)
}

func (r *ptrField[M, V]) Scan(v any) error {
	if bitcheck.Is(r.useOpts().flags, flagIsPtrScanner) {
		this := r.val
		return r.wasSet(any(this).(sql.Scanner).Scan(v))
	}

	if bitcheck.Is(r.opts.flags, flagIsScanner) {
		if r.opts.isNil(r.val) {
			*r.val = r.newValue()
		}
		return r.wasSet(any(*r.val).(sql.Scanner).Scan(v))
	}

	wasSet, err := scan.Scan(r.val, v, scan.SF_DEFAULT|scan.SF_COPY)
	if err != nil {
		return err
	}
	if wasSet {
		return r.wasSet(nil)
	}

	var (
		src = reflect.ValueOf(v)
		typ = src.Type()
	)

	if typ == nil || !src.IsValid() {
		return nil
	}

	// if is model we can create new value of type V
	// and set the scanned v as it's primary key.
	// this wont work if the field type itself is an interface.
	if bitcheck.Is(r.opts.flags, flagIsModel) {

		var newModelV any
		if r.opts.isNil(r.val) {
			newModelV = r.opts.newValue()
		} else {
			newModelV = any(*r.val).(attrs.Definer)
		}

		var newModel = reflect.ValueOf(newModelV)
		if (!newModel.IsValid() || newModel.IsNil()) && r.opts.typ.Kind() == reflect.Interface {
			rel := r.Rel()
			if rel != nil && (rel.Type() != attrs.RelManyToOne && rel.Type() != attrs.RelOneToOne) {
				return fmt.Errorf("%s is not valid for field %q", newModel, r.Name())
			}

			newModel = reflect.New(reflect.TypeOf(rel.Model()).Elem())
			newModelV = newModel.Interface()
		}

		if !newModel.IsValid() || newModel.IsNil() {
			return fmt.Errorf("%s is not valid for field %q", newModel, r.Name())
		}

		if err := attrs.SetPrimaryKey(r.defs.Context(), newModelV.(attrs.Definer), v); err != nil {
			return err
		}

		return r.set(newModel)
	}

	if typ.ConvertibleTo(r.opts.typ) {
		src = src.Convert(r.opts.typ)
		typ = src.Type()
	}

	if typ.AssignableTo(r.opts.typ) {
		return r.set(src)
	}

	return errors.TypeMismatch.Wrapf(
		"%s is not assignable nor convertible to %s",
		typ, r.opts.typ,
	)
}

// no op for now
func (r *ptrField[M, V]) wasSet(err error) error {
	if err != nil || (!bitcheck.Is(r.opts.flags, flagIsBinder) && !bitcheck.Is(r.opts.flags, flagIsPtrBinder)) {
		return err
	}

	if bitcheck.Is(r.opts.flags, flagIsPtrBinder) {
		binder := any(r.val).(attrs.Binder)
		return binder.BindToModel(r.obj, r)
	}

	if bitcheck.Is(r.opts.flags, flagIsBinder) && !r.opts.isNil(r.val) {
		binder := any(*r.val).(attrs.Binder)
		return binder.BindToModel(r.obj, r)
	}

	return nil
}

func (r *ptrField[K, V]) newValue() (v V) {
	if r.opts.newValue != nil {
		return r.opts.newValue()
	}

	// panic(fmt.Sprintf("should not be reachable: %s", r.opts.typ.Kind()))
	return v
}

func (r *ptrField[M, V]) set(rv reflect.Value) error {
	reflect.ValueOf(r.val).Elem().Set(rv)
	return r.wasSet(nil)
}

func (r *ptrField[M, V]) get(val *V) V {

	if !bitcheck.Is(r.useOpts().flags, flagIsBinder) && !bitcheck.Is(r.opts.flags, flagIsPtrBinder) {
		return *val
	}

	isNil := r.opts.isNil(val)
	if isNil && bitcheck.Is(r.opts.flags, flagSetupNilVal) {
		*r.val = r.newValue()
		isNil = false
	}

	if isNil {
		return *val
	}

	if bitcheck.Is(r.opts.flags, flagIsPtrBinder) {
		if err := any(val).(attrs.Binder).BindToModel(r.obj, r); err != nil {
			r.opts.errorBound(err)
		}
	}

	if bitcheck.Is(r.opts.flags, flagIsBinder) && !r.opts.isNil(r.val) {
		if err := any(*val).(attrs.Binder).BindToModel(r.obj, r); err != nil {
			r.opts.errorBound(err)
		}
	}

	return *val
}

func (r *ptrField[M, V]) Value() (driver.Value, error) {
	val := r.val
	if !r.AllowNull() && r.useOpts().Default != nil && (r.opts.isNil(val) || attrs.IsZero(*val)) {
		if def := r.opts.getDefault(r.obj); def != nil {
			val = def
		}
	}
	return drivers.GetValue(*val)
}

func (r *ptrField[M, V]) GetValue() interface{} {
	return r.get(r.val)
}

func (r *ptrField[M, V]) GetDefault() interface{} {
	def := r.useOpts().getDefault(r.obj)

	if def == nil {
		return nil
	}

	if r.opts.isNil(def) && (bitcheck.Is(r.useOpts().flags, flagIsBinder) || bitcheck.Is(r.opts.flags, flagIsPtrBinder)) {
		d := r.opts.newValue()
		def = &d
	}

	return r.get(def)
}

func (r *ptrField[M, V]) Validate() error {
	return r.useOpts().validateValue(r.obj, *r.val)
}
