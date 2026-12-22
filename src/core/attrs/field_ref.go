package attrs

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
)

var (
	ErrInvalidStructPointer = errors.New("expected a non-nil pointer to a struct")
	ErrInvalidFieldPointer  = errors.New("expected a non-nil pointer to a struct field")
	ErrFieldNotInStruct     = errors.New("pointer does not reference a field of the struct")
)

type structFieldKey struct {
	offset uintptr
	typ    reflect.Type
}

type structOffsetTable struct {
	size   uintptr
	fields map[structFieldKey]reflect.StructField
}

type FieldRegistry struct {
	tables map[reflect.Type]*structOffsetTable
}

var DefaultFieldRegistry = NewFieldRegistry()

func NewFieldRegistry() *FieldRegistry {
	return &FieldRegistry{
		tables: make(map[reflect.Type]*structOffsetTable),
	}
}

func (r *FieldRegistry) Field(obj any, fieldPtr any) (reflect.StructField, error) {
	objVal, err := checkStructPtr(obj)
	if err != nil {
		return reflect.StructField{}, err
	}
	fpVal, err := checkFieldPtr(fieldPtr)
	if err != nil {
		return reflect.StructField{}, err
	}

	if r.tables == nil {
		r.tables = make(map[reflect.Type]*structOffsetTable)
	}
	t := objVal.Type().Elem()
	tbl, ok := r.tables[t]
	if !ok {
		tbl = &structOffsetTable{
			size:   t.Size(),
			fields: make(map[structFieldKey]reflect.StructField, t.NumField()),
		}
		indexStructOffsets(t, 0, "", nil, tbl.fields)
		r.tables[t] = tbl
	}

	base := objVal.Pointer()
	ptr := fpVal.Pointer()
	if tbl.size == 0 {
		if ptr != base {
			return reflect.StructField{}, fmt.Errorf("%w: %T in %T", ErrFieldNotInStruct, fieldPtr, obj)
		}
	} else if ptr < base || ptr >= base+tbl.size {
		return reflect.StructField{}, fmt.Errorf("%w: %T in %T", ErrFieldNotInStruct, fieldPtr, obj)
	}

	sf, ok := tbl.fields[structFieldKey{
		offset: ptr - base,
		typ:    fpVal.Type().Elem(),
	}]
	if !ok {
		return reflect.StructField{}, fmt.Errorf("%w: %T in %T", ErrFieldNotInStruct, fieldPtr, obj)
	}
	return sf, nil
}

func indexStructOffsets(t reflect.Type, baseOffset uintptr, prefix string, baseIndex []int, out map[structFieldKey]reflect.StructField) {
	type nested struct {
		typ    reflect.Type
		offset uintptr
		prefix string
		index  []int
	}
	var children []nested

	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		off := baseOffset + sf.Offset

		name := sf.Name
		if prefix != "" {
			name = prefix + "." + sf.Name
		}

		idx := make([]int, len(baseIndex)+1)
		copy(idx, baseIndex)
		idx[len(baseIndex)] = i

		key := structFieldKey{offset: off, typ: sf.Type}
		if _, exists := out[key]; !exists {
			entry := sf
			entry.Name = name
			entry.Offset = off
			entry.Index = idx
			out[key] = entry
		}

		if sf.Type.Kind() == reflect.Struct {
			childPrefix := name
			if sf.Anonymous {
				childPrefix = prefix
			}
			children = append(children, nested{
				typ:    sf.Type,
				offset: off,
				prefix: childPrefix,
				index:  slices.Clone(idx),
			})
		}
	}

	for _, c := range children {
		indexStructOffsets(c.typ, c.offset, c.prefix, c.index, out)
	}
}

func checkStructPtr(obj any) (reflect.Value, error) {
	if obj == nil {
		return reflect.Value{}, ErrInvalidStructPointer
	}
	rv := reflect.ValueOf(obj)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return reflect.Value{}, fmt.Errorf("%w: got %T", ErrInvalidStructPointer, obj)
	}
	return rv, nil
}

func checkFieldPtr(fieldPtr any) (reflect.Value, error) {
	if fieldPtr == nil {
		return reflect.Value{}, ErrInvalidFieldPointer
	}
	rv := reflect.ValueOf(fieldPtr)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return reflect.Value{}, fmt.Errorf("%w: got %T", ErrInvalidFieldPointer, fieldPtr)
	}
	return rv, nil
}
