package fattrs

import (
	"context"
	"database/sql/driver"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"unsafe"

	"github.com/Nigel2392/go-django/internal/once"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/go-signals"
)

var definitionsReady atomic.Bool

func init() {
	_, _ = attrs.InitModelRegister.Listen(context.Background(), func(ctx context.Context, _ signals.Signal[attrs.SignalInitMeta], _ attrs.SignalInitMeta) error {
		definitionsReady.Store(false)
		return nil
	})
	_, _ = attrs.PostResetDefinitions.Listen(context.Background(), func(ctx context.Context, _ signals.Signal[any], _ any) error {
		definitionsReady.Store(true)
		return nil
	})
}

type eface struct {
	typ  uintptr
	data unsafe.Pointer
}

func efaceData(v any) unsafe.Pointer {
	return (*eface)(unsafe.Pointer(&v)).data
}

type schema[MODEL attrs.Definer] struct {
	schema       *Schema[MODEL]
	obj          MODEL
	tableName    string
	fields       []bindable[MODEL]
	idx          map[string]int
	primaryIdx   int
	hasEmbedders bool
}

func (s *schema[M]) Field[VALUE any](ptr *VALUE, conf ...PtrFieldConfig[M, VALUE]) {
	var c PtrFieldConfig[M, VALUE]
	if len(conf) > 0 {
		c = conf[0]
	}

	var sf, err = attrs.DefaultFieldRegistry.Field(s.obj, ptr)
	if err != nil {
		panic(fmt.Errorf("fattrs.Schema.Field: %w", err))
	}

	var name = sf.Name
	if c.NameOverride == "" {
		c.NameOverride = name
	}

	proto := &ptrField[M, VALUE]{
		obj:     s.obj,
		val:     ptr,
		pending: &pendingFieldConf[M, VALUE]{fieldName: name},
	}

	opts := ptrFieldConfigToOptions(proto, c)
	opts.sfld = &sf
	proto.opts = opts
	proto.pending = nil

	schemIdx := len(s.fields)
	s.fields = append(s.fields, newSchemaField(opts, proto, s))

	s.idx[name] = schemIdx

	if opts.IsPrimary() && s.primaryIdx < 0 {
		s.primaryIdx = schemIdx
	}
}

func (s *schema[M]) bindDefs(ctx context.Context, m M, base unsafe.Pointer) *schemaDefs[M] {
	d := &schemaDefs[M]{
		ctx:   ctx,
		obj:   m,
		base:  base,
		schem: s,
	}

	if s.hasEmbedders {
		if err := attrs.FieldEmbedders.Call(d.obj, d.ctx, (*schemaFieldMap[M])(d)); err != nil {
			panic(fmt.Errorf("[fattrs.Schema.Bind/%T]: embedder returned error: %w", d.obj, err))
		}
	}

	return d
}

func (s *schema[M]) scan(m M, base unsafe.Pointer, idx int, v any, d *schemaDefs[M]) error {
	return s.fields[idx].scan(m, base, d, v)
}

func (s *schema[M]) getValue(m M, base unsafe.Pointer, idx int, d *schemaDefs[M]) any {
	return s.fields[idx].getValue(m, base, idx, d)
}

func (s *schema[M]) setValue(m M, base unsafe.Pointer, idx int, v any, force bool, d *schemaDefs[M]) error {
	return s.fields[idx].setValue(m, base, d, v, force)
}

func (s *schema[M]) value(m M, base unsafe.Pointer, idx int) (driver.Value, error) {
	return s.fields[idx].value(m, base)
}

func (s *schema[M]) validate(m M, base unsafe.Pointer, idx int) error {
	return s.fields[idx].validate(m, base)
}

func (s *schema[M]) GetValue(m M, name string) (any, bool) {
	i, ok := s.idx[name]
	if !ok {
		return nil, false
	}
	return s.getValue(m, efaceData(m), i, nil), true
}

func (s *schema[M]) SetValue(m M, name string, v any, force bool) error {
	i, ok := s.idx[name]
	if !ok {
		return fmt.Errorf("fattrs.schema.SetValue(%T): field %q not found", m, name)
	}
	return s.setValue(m, efaceData(m), i, v, force, nil)
}

func (s *schema[M]) Scan(m M, name string, v any) error {
	i, ok := s.idx[name]
	if !ok {
		return fmt.Errorf("fattrs.schema.Scan(%T): field %q not found", m, name)
	}
	return s.scan(m, efaceData(m), i, v, nil)
}

type Setup[MODEL attrs.Definer] = schema[MODEL]

type Schema[MODEL attrs.Definer] struct {
	TableName string
	Object    MODEL
	Make      func(s *Setup[MODEL], m MODEL)

	schem once.OnceValue[*schema[MODEL]]
}

func (s *Schema[M]) __bindSchema() *schema[M] {
	obj := s.Object
	rt := reflect.TypeFor[M]().Elem()

	if any(obj) == nil || reflect.ValueOf(obj).IsNil() {
		obj = reflect.New(rt).Interface().(M)
	}

	// check if obj implements tablename method
	tableName := s.TableName
	if tableName == "" {
		if tnd, ok := any(obj).(attrs.TableNameDefiner); ok {
			tableName = tnd.TableName()
		}
	}

	// build tablename from app name and model anme
	if tableName == "" {
		var sb strings.Builder
		if app, ok := djangoapps.GetAppForModel(obj); ok {
			sb.WriteString(app.Name())
			sb.WriteRune('_')
		}
		sb.WriteString(attrs.ColumnName(rt.Name()))
		tableName = sb.String()
	}

	schem := &schema[M]{
		schema:       s,
		obj:          obj,
		tableName:    tableName,
		idx:          make(map[string]int),
		primaryIdx:   -1,
		hasEmbedders: attrs.FieldEmbedders.Count(obj) > 0,
	}

	if s.Make != nil {
		s.Make(schem, obj)
	}

	var anyObj any = obj
	protoDefs := &schemaDefs[M]{
		ctx:   context.Background(),
		obj:   obj,
		base:  (*eface)(unsafe.Pointer(&anyObj)).data,
		schem: schem,
	}
	for _, f := range schem.fields {
		f.protoField().BindToDefinitions(protoDefs)
	}

	return schem
}

func (s *Schema[M]) boundSchema() *schema[M] {
	if !definitionsReady.Load() { // rebind until models are actually ready
		return s.__bindSchema()
	}

	// when models are actually ready, use the once func.
	return s.schem.Do(s.__bindSchema)
}

func (s *Schema[M]) Bind(ctx context.Context, m M) attrs.Definitions {
	var schem = s.boundSchema()
	return schem.bindDefs(ctx, m, efaceData(m))
}
