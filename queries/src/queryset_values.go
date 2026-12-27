package queries

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"

	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/versatile/scan"
)

type valueSlot interface {
	sql.Scanner
	value() any
}

type scalarSlot[T any] struct {
	v T
}

func (s *scalarSlot[T]) Scan(src any) error {
	if src == nil {
		var zero T
		s.v = zero
		return nil
	}
	_, err := scan.Scan(&s.v, src, scan.SF_DEFAULT|scan.SF_COPY)
	return err
}

func (s *scalarSlot[T]) value() any { return s.v }

type reflectSlot struct {
	typ       reflect.Type
	isScanner bool
	zero      any
	val       reflect.Value
	dst       any
	out       any
}

func (r *reflectSlot) Scan(src any) error {
	if src == nil {
		r.out = r.zero
		return nil
	}
	if r.isScanner {
		rv := reflect.New(r.typ)
		if err := rv.Interface().(sql.Scanner).Scan(src); err != nil {
			return err
		}
		r.out = rv.Elem().Interface()
		return nil
	}
	if _, err := scan.Scan(&r.dst, src, scan.SF_DEFAULT|scan.SF_COPY); err != nil {
		return err
	}
	r.out = r.val.Interface()
	return nil
}

func (r *reflectSlot) value() any { return r.out }

func directValueSlot(field attrs.FieldDefinition) valueSlot {
	if !canDirectScan(field) || field.Rel() != nil {
		return nil
	}
	ft := field.Type()
	if ft == nil || ft.Kind() == reflect.Pointer {
		return nil
	}
	isScanner := reflect.PointerTo(ft).Implements(sqlScannerType)
	if dt, ok := dbtype.For(ft); !ok || (dt == dbtype.JSON && !isScanner) {
		return nil
	}
	if !isScanner && ft.PkgPath() == "" {
		switch ft.Kind() {
		case reflect.Int:
			return &scalarSlot[int]{}
		case reflect.Int8:
			return &scalarSlot[int8]{}
		case reflect.Int16:
			return &scalarSlot[int16]{}
		case reflect.Int32:
			return &scalarSlot[int32]{}
		case reflect.Int64:
			return &scalarSlot[int64]{}
		case reflect.Uint:
			return &scalarSlot[uint]{}
		case reflect.Uint8:
			return &scalarSlot[uint8]{}
		case reflect.Uint16:
			return &scalarSlot[uint16]{}
		case reflect.Uint32:
			return &scalarSlot[uint32]{}
		case reflect.Uint64:
			return &scalarSlot[uint64]{}
		case reflect.Float32:
			return &scalarSlot[float32]{}
		case reflect.Float64:
			return &scalarSlot[float64]{}
		case reflect.String:
			return &scalarSlot[string]{}
		case reflect.Bool:
			return &scalarSlot[bool]{}
		case reflect.Slice:
			if ft.Elem().Kind() == reflect.Uint8 {
				return &scalarSlot[[]byte]{}
			}
		}
	}
	rv := reflect.New(ft)
	return &reflectSlot{
		typ:       ft,
		isScanner: isScanner,
		zero:      reflect.Zero(ft).Interface(),
		val:       rv.Elem(),
		dst:       rv.Interface(),
	}
}

type valueCol struct {
	key      string
	name     string
	slot     valueSlot
	virtual  attrs.Field
	isAlias  bool
	modelIdx int
}

type valuePlan struct {
	models   []attrs.Definer
	cols     []valueCol
	dest     []any
	rawBuf   []any
	slowDefs []attrs.Definitions
}

func compileValuePlan(fields []*FieldInfo[attrs.FieldDefinition], root attrs.Definer) valuePlan {
	var plan valuePlan

	totalCols := 0
	for _, info := range fields {
		if info.Through != nil {
			totalCols += len(info.Through.Fields)
		}
		totalCols += len(info.Fields)
	}
	plan.cols = make([]valueCol, 0, totalCols)
	plan.dest = make([]any, 0, totalCols)

	colKey := func(f attrs.FieldDefinition, chainKey string) (string, bool) {
		if af, ok := any(f).(AliasField); ok {
			return af.Alias(), true
		}
		if chainKey != "" {
			return chainKey + "." + f.Name(), false
		}
		return f.Name(), false
	}

	addModel := func(m attrs.Definer) int {
		plan.models = append(plan.models, m)
		return len(plan.models) - 1
	}

	addFieldCol := func(f attrs.FieldDefinition, chainKey string, model attrs.Definer, modelIdx *int) {
		key, isAlias := colKey(f, chainKey)
		if slot := directValueSlot(f); slot != nil {
			plan.cols = append(plan.cols, valueCol{
				key:      key,
				name:     f.Name(),
				slot:     slot,
				isAlias:  isAlias,
				modelIdx: -1,
			})
			plan.dest = append(plan.dest, slot)
			return
		}
		if *modelIdx < 0 {
			*modelIdx = addModel(model)
		}
		plan.cols = append(plan.cols, valueCol{
			key:      key,
			name:     f.Name(),
			isAlias:  isAlias,
			modelIdx: *modelIdx,
		})
		plan.dest = append(plan.dest, nil) // bound to &rawBuf[j] below
	}

	rootIdx := -1
	for _, info := range fields {
		// Through fields come before target fields, matching [FieldInfo.WriteFields].
		if info.Through != nil {
			throughIdx := -1
			for _, f := range info.Through.Fields {
				addFieldCol(f, "", info.Through.Model, &throughIdx)
			}
		}

		if info.SourceField == nil {
			for _, f := range info.Fields {
				if virt, ok := any(f).(VirtualField); ok && info.Model == nil {
					attrField, ok := virt.(attrs.Field)
					if !ok {
						panic(fmt.Errorf("virtual field %q does not implement attrs.Field", f.Name()))
					}
					key, isAlias := colKey(f, "")
					plan.cols = append(plan.cols, valueCol{
						key:      key,
						name:     f.Name(),
						virtual:  attrField,
						isAlias:  isAlias,
						modelIdx: -1,
					})
					plan.dest = append(plan.dest, attrField)
					continue
				}
				addFieldCol(f, "", root, &rootIdx)
			}
			continue
		}

		chainKey := strings.Join(info.Chain, ".")
		modelIdx := -1
		for _, f := range info.Fields {
			addFieldCol(f, chainKey, info.Model, &modelIdx)
		}
	}

	if len(plan.models) > 0 {
		plan.rawBuf = make([]any, len(plan.cols))
		plan.slowDefs = make([]attrs.Definitions, len(plan.models))
		for j, col := range plan.cols {
			if col.modelIdx >= 0 {
				plan.dest[j] = &plan.rawBuf[j]
			}
		}
	}

	return plan
}

func (p *valuePlan) validateKeys() error {
	seen := make(map[string]struct{}, len(p.cols))
	for _, col := range p.cols {
		if col.key == "" {
			panic(fmt.Errorf("QuerySet.Values: empty key for field %q", col.name))
		}
		if _, ok := seen[col.key]; ok {
			return errors.ValueError.WithCause(fmt.Errorf(
				"QuerySet.Values: duplicate key %q for field %q",
				col.key, col.name,
			))
		}
		seen[col.key] = struct{}{}
	}
	return nil
}

func (p *valuePlan) allocSlowDefs(ctx context.Context) []attrs.Definitions {
	if len(p.models) == 0 {
		return nil
	}
	for i, m := range p.models {
		p.slowDefs[i] = attrs.Define(ctx, attrs.NewObject[attrs.Definer](ctx, m))
	}
	return p.slowDefs
}

func (p *valuePlan) readCol(j int, col *valueCol, defs []attrs.Definitions) (any, error) {
	var v any
	switch {
	case col.slot != nil:
		v = col.slot.value()
	case col.virtual != nil:
		v = col.virtual.GetValue()
	default:
		f, ok := defs[col.modelIdx].Field(col.name)
		if !ok {
			return nil, errors.FieldNotFound.Wrapf("field %q not found", col.name)
		}
		if err := f.Scan(p.rawBuf[j]); err != nil {
			return nil, errors.ValueError.WithCause(fmt.Errorf(
				"failed to scan field %q: %w",
				f.Name(), err,
			))
		}
		v = f.GetValue()
	}

	if col.isAlias {
		if bytes, ok := v.([]byte); ok {
			v = string(bytes)
		}
	}
	return v, nil
}

func (p *valuePlan) readRowSlice(ctx context.Context, out []any) error {
	defs := p.allocSlowDefs(ctx)
	for j := range p.cols {
		v, err := p.readCol(j, &p.cols[j], defs)
		if err != nil {
			return err
		}
		out[j] = v
	}
	return nil
}

func (p *valuePlan) readRowMap(ctx context.Context) (map[string]any, error) {
	defs := p.allocSlowDefs(ctx)
	out := make(map[string]any, len(p.cols))
	for j := range p.cols {
		col := &p.cols[j]
		v, err := p.readCol(j, col, defs)
		if err != nil {
			return nil, err
		}
		out[col.key] = v
	}
	return out, nil
}
