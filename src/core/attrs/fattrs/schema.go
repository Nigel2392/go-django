package fattrs

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"unsafe"

	"github.com/Nigel2392/go-django/internal/once"
	"github.com/Nigel2392/go-django/src/core/assert"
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

type bindable[MODEL attrs.Definer] interface {
	bind(m MODEL, base unsafe.Pointer, defs attrs.Definitions) attrs.Field
}

type schemaField[MODEL attrs.Definer, VALUE any] struct {
	opts  *ptrFieldOpts[MODEL, VALUE]
	schem *schema[MODEL]
}

func (f *schemaField[M, V]) bind(m M, base unsafe.Pointer, defs attrs.Definitions) attrs.Field {
	var ptr *V
	if f.opts.sfld != nil {
		ptr = (*V)(unsafe.Add(base, f.opts.sfld.Offset))
	}

	return &ptrField[M, V]{
		opts: f.opts,
		obj:  m,
		val:  ptr,
		defs: defs,
	}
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

	schemIdx := len(s.fields)
	s.fields = append(s.fields, &schemaField[M, VALUE]{
		opts:  opts,
		schem: s,
	})

	s.idx[name] = schemIdx

	if opts.IsPrimary() && s.primaryIdx < 0 {
		s.primaryIdx = schemIdx
	}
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
	var anyM any = m
	var d = &schemaDefs[M]{
		ctx:    ctx,
		obj:    m,
		base:   (*eface)(unsafe.Pointer(&anyM)).data,
		schem:  schem,
		fields: make([]attrs.Field, len(schem.fields)),
	}

	if schem.hasEmbedders {
		if err := attrs.FieldEmbedders.Call(d.obj, d.ctx, (*schemaFieldMap[M])(d)); err != nil {
			panic(fmt.Errorf("[fattrs.Schema.Bind/%T]: embedder returned error: %w", d.obj, err))
		}
	}

	return d
}

type schemaDefs[M attrs.Definer] struct {
	ctx    context.Context
	obj    M
	base   unsafe.Pointer
	schem  *schema[M]
	fields []attrs.Field
	extra  []attrs.Field
}

type schemaFieldMap[M attrs.Definer] schemaDefs[M]

func (m *schemaFieldMap[M]) Get(name string) (attrs.Field, bool) {
	return (*schemaDefs[M])(m).Field(name)
}

func (m *schemaFieldMap[M]) Set(name string, f attrs.Field) (replaced bool) {
	d := (*schemaDefs[M])(m)

	if ub, ok := f.(attrs.UnboundField); ok {
		var err error
		f, err = ub.BindField(d.ctx, d.obj)
		if err != nil {
			assert.Fail("bind (%T): %v", d.obj, err)
		}
	}

	f.BindToDefinitions(d)

	if i, ok := d.schem.idx[name]; ok {
		d.fields[i] = f
		return true
	}

	for i, ef := range d.extra {
		if ef.Name() == name {
			d.extra[i] = f
			return true
		}
	}

	d.extra = append(d.extra, f)
	return false
}

func (m *schemaFieldMap[M]) Len() int {
	return (*schemaDefs[M])(m).Len()
}

func (d *schemaDefs[M]) fieldAt(i int) attrs.Field {
	if f := d.fields[i]; f != nil {
		return f
	}

	f := d.schem.fields[i].bind(d.obj, d.base, d)
	d.fields[i] = f
	return f
}

func (d *schemaDefs[M]) Context() context.Context {
	return d.ctx
}

func (d *schemaDefs[M]) TableName() string {
	return d.schem.tableName
}

func (d *schemaDefs[M]) Instance() attrs.Definer {
	return d.obj
}

func (d *schemaDefs[M]) Field(name string) (attrs.Field, bool) {
	if i, ok := d.schem.idx[name]; ok {
		return d.fieldAt(i), true
	}

	for _, f := range d.extra {
		if f.Name() == name {
			return f, true
		}
	}

	return nil, false
}

func (d *schemaDefs[M]) Primary() attrs.Field {
	if d.schem.primaryIdx >= 0 {
		return d.fieldAt(d.schem.primaryIdx)
	}

	for _, f := range d.extra {
		if f.IsPrimary() {
			return f
		}
	}

	return nil
}

func (d *schemaDefs[M]) Fields() []attrs.Field {
	for i := range d.fields {
		d.fieldAt(i)
	}

	if len(d.extra) == 0 {
		return d.fields
	}

	out := make([]attrs.Field, 0, len(d.fields)+len(d.extra))
	out = append(out, d.fields...)
	out = append(out, d.extra...)
	return out
}

func (d *schemaDefs[M]) Len() int {
	return len(d.fields) + len(d.extra)
}

func (d *schemaDefs[M]) Get(name string) interface{} {
	f, ok := d.Field(name)
	if !ok {
		return assert.Fail("get (%T): field %q not found in %T", d.obj, name, d.obj)
	}

	return f.GetValue()
}

func (d *schemaDefs[M]) Set(name string, value interface{}) error {
	f, ok := d.Field(name)
	if !ok {
		return assert.Fail("set (%T): field %q not found in %T", d.obj, name, d.obj)
	}

	return f.SetValue(value, false)
}

func (d *schemaDefs[M]) ForceSet(name string, value interface{}) error {
	f, ok := d.Field(name)
	if !ok {
		return assert.Fail("set (%T): field %q not found in %T", d.obj, name, d.obj)
	}

	return f.SetValue(value, true)
}

func (d *schemaDefs[M]) SignalChange(f attrs.Field, value interface{}) {
	if attrs.ContextHasFlag(d.ctx, attrs.CtxFlagDeferSignals) {
		return
	}

	if m, ok := any(d.obj).(attrs.CanSignalChanged); ok {
		m.SignalChange(f, value)
	}
}

func (d *schemaDefs[M]) SignalReset(f attrs.Field) {
	if attrs.ContextHasFlag(d.ctx, attrs.CtxFlagDeferSignals) {
		return
	}

	if m, ok := any(d.obj).(attrs.CanSignalChanged); ok {
		m.SignalReset(f)
	}
}
