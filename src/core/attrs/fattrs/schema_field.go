package fattrs

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"reflect"
	"unsafe"

	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/versatile/bitcheck"
	"github.com/Nigel2392/versatile/scan"
)

const (
	flagCanDirectDest fieldFlag = 1 << 62
	flagHasStructFld  fieldFlag = 1 << 63

	schemaDirectScanSkipFlags = flagIsPtrScanner | flagIsScanner | flagIsBinder | flagIsPtrBinder | flagIsModel
)

type schemaProto interface {
	attrs.Field
	attrs.StructFieldDefinition
	OnModelRegister(model attrs.Definer, outer attrs.FieldDefinition) error
	Embedded() bool
	ForSelectAll() bool
	CanMigrate() bool
	AllowDBEdit() bool
	IsReverse() bool
	Options(ctx context.Context) ([]attrs.Option, error)
}

type bindable[MODEL attrs.Definer] interface {
	bind(m MODEL, base unsafe.Pointer, defs attrs.Definitions) attrs.Field
	protoField() schemaProto
	canDirectDest() bool
	scanDest(base unsafe.Pointer) any
	scan(m MODEL, base unsafe.Pointer, d *schemaDefs[MODEL], v any) error
	getValue(m MODEL, base unsafe.Pointer, idx int, d *schemaDefs[MODEL]) any
	setValue(m MODEL, base unsafe.Pointer, d *schemaDefs[MODEL], v any, force bool) error
	value(m MODEL, base unsafe.Pointer) (driver.Value, error)
	validate(m MODEL, base unsafe.Pointer) error
}

type schemaField[MODEL attrs.Definer, VALUE any] struct {
	opts   *ptrFieldOpts[MODEL, VALUE]
	proto  *ptrField[MODEL, VALUE]
	schem  *schema[MODEL]
	offset uintptr
	flags  fieldFlag
}

func isDirectDestType[V any]() bool {
	rt := reflect.TypeFor[V]()
	if rt.PkgPath() != "" {
		return false
	}
	switch rt.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64,
		reflect.String, reflect.Bool:
		return true
	}
	return false
}

func newSchemaField[M attrs.Definer, V any](opts *ptrFieldOpts[M, V], proto *ptrField[M, V], schem *schema[M]) *schemaField[M, V] {
	flags := opts.flags
	var offset uintptr
	if opts.sfld != nil {
		offset = opts.sfld.Offset
		flags |= flagHasStructFld
		if !opts.AllowNull() && bitcheck.Isnt(flags, schemaDirectScanSkipFlags) && isDirectDestType[V]() {
			flags |= flagCanDirectDest
		}
	}
	return &schemaField[M, V]{
		opts:   opts,
		proto:  proto,
		schem:  schem,
		offset: offset,
		flags:  flags,
	}
}

func (f *schemaField[M, V]) bind(m M, base unsafe.Pointer, defs attrs.Definitions) attrs.Field {
	var ptr *V
	if bitcheck.Is(f.flags, flagHasStructFld) {
		ptr = (*V)(unsafe.Add(base, f.offset))
	}

	return &ptrField[M, V]{
		opts: f.opts,
		obj:  m,
		val:  ptr,
		defs: defs,
	}
}

func (f *schemaField[M, V]) protoField() schemaProto {
	return f.proto
}

func (f *schemaField[M, V]) canDirectDest() bool {
	return bitcheck.Is(f.flags, flagCanDirectDest)
}

func (f *schemaField[M, V]) scanDest(base unsafe.Pointer) any {
	if !bitcheck.Is(f.flags, flagCanDirectDest) {
		return nil
	}
	return (*V)(unsafe.Add(base, f.offset))
}

func (f *schemaField[M, V]) scan(m M, base unsafe.Pointer, d *schemaDefs[M], v any) error {
	if bitcheck.Is(f.flags, flagHasStructFld) {
		ptr := (*V)(unsafe.Add(base, f.offset))
		if bitcheck.Is(f.flags, flagIsPtrScanner) {
			return any(ptr).(sql.Scanner).Scan(v)
		}
		if bitcheck.Is(f.flags, flagIsScanner) {
			if f.opts.isNil(ptr) {
				*ptr = f.opts.newValue()
			}
			return any(*ptr).(sql.Scanner).Scan(v)
		}
		if bitcheck.Isnt(f.flags, schemaDirectScanSkipFlags) {
			wasSet, err := scan.Scan(ptr, v, scan.SF_DEFAULT|scan.SF_COPY)
			if err != nil {
				return err
			}
			if wasSet {
				return nil
			}
		}
	}
	if d == nil {
		d = f.schem.bindDefs(context.Background(), m, base)
	}
	return f.bind(m, base, d).Scan(v)
}

func (f *schemaField[M, V]) getValue(m M, base unsafe.Pointer, idx int, d *schemaDefs[M]) any {
	if bitcheck.Is(f.flags, flagHasStructFld) {
		ptr := (*V)(unsafe.Add(base, f.offset))
		if bitcheck.Isnt(f.flags, flagIsBinder|flagIsPtrBinder) {
			return *ptr
		}
		if f.opts.isNil(ptr) && bitcheck.Is(f.flags, flagSetupNilVal) {
			*ptr = f.opts.newValue()
		}
		if f.opts.isNil(ptr) {
			return *ptr
		}
		if d == nil {
			d = f.schem.bindDefs(context.Background(), m, base)
		}
		ref := d.fieldAt(idx)
		if bitcheck.Is(f.flags, flagIsPtrBinder) {
			if err := any(ptr).(attrs.Binder).BindToModel(m, ref); err != nil {
				f.opts.errorBound(err)
			}
		} else if bitcheck.Is(f.flags, flagIsBinder) {
			if err := any(*ptr).(attrs.Binder).BindToModel(m, ref); err != nil {
				f.opts.errorBound(err)
			}
		}
		return *ptr
	}
	if d == nil {
		d = f.schem.bindDefs(context.Background(), m, base)
	}
	return f.bind(m, base, d).GetValue()
}

func (f *schemaField[M, V]) setValue(m M, base unsafe.Pointer, d *schemaDefs[M], v any, force bool) error {
	if bitcheck.Is(f.flags, flagHasStructFld) && bitcheck.Isnt(f.flags, flagIsBinder|flagIsPtrBinder) {
		ptr := (*V)(unsafe.Add(base, f.offset))
		if bitcheck.Is(f.flags, flagIsModel) {
			if val, ok := v.(V); ok {
				*ptr = val
				return nil
			}
		} else {
			wasSet, err := scan.Scan(ptr, v, scan.SF_DEFAULT)
			if wasSet {
				return err
			}
		}
	}
	if d == nil {
		d = f.schem.bindDefs(context.Background(), m, base)
	}
	return f.bind(m, base, d).SetValue(v, force)
}

func (f *schemaField[M, V]) value(m M, base unsafe.Pointer) (driver.Value, error) {
	val := (*V)(unsafe.Add(base, f.offset))
	if !f.opts.AllowNull() && f.opts.Default != nil && (f.opts.isNil(val) || attrs.IsZero(*val)) {
		if def := f.opts.getDefault(m); def != nil {
			val = def
		}
	}
	return drivers.GetValue(*val)
}

func (f *schemaField[M, V]) validate(m M, base unsafe.Pointer) error {
	return f.opts.validateValue(m, *(*V)(unsafe.Add(base, f.offset)))
}
