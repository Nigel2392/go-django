package fattrs

import (
	"context"
	"unsafe"

	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

type schemaDefs[M attrs.Definer] struct {
	ctx       context.Context
	obj       M
	base      unsafe.Pointer
	schem     *schema[M]
	refs      []schemaFieldRef[M]
	overrides map[int]attrs.Field
	extra     []attrs.Field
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
		if d.overrides == nil {
			d.overrides = make(map[int]attrs.Field)
		}
		d.overrides[i] = f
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
	if d.overrides != nil {
		if f, ok := d.overrides[i]; ok {
			return f
		}
	}

	if d.refs == nil {
		d.refs = make([]schemaFieldRef[M], len(d.schem.fields))
	}

	ref := &d.refs[i]
	if ref.defs == nil {
		ref.defs = d
		ref.idx = i
	}
	return ref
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
	n := len(d.schem.fields)
	out := make([]attrs.Field, 0, n+len(d.extra))
	for i := range n {
		out = append(out, d.fieldAt(i))
	}
	out = append(out, d.extra...)
	return out
}

func (d *schemaDefs[M]) Len() int {
	return len(d.schem.fields) + len(d.extra)
}

func (d *schemaDefs[M]) Get(name string) interface{} {
	if i, ok := d.schem.idx[name]; ok {
		if d.overrides != nil {
			if f, ok := d.overrides[i]; ok {
				return f.GetValue()
			}
		}
		return d.schem.getValue(d.obj, d.base, i, d)
	}

	for _, f := range d.extra {
		if f.Name() == name {
			return f.GetValue()
		}
	}

	return assert.Fail("get (%T): field %q not found in %T", d.obj, name, d.obj)
}

func (d *schemaDefs[M]) Set(name string, value interface{}) error {
	if i, ok := d.schem.idx[name]; ok {
		if d.overrides != nil {
			if f, ok := d.overrides[i]; ok {
				return f.SetValue(value, false)
			}
		}
		return d.schem.setValue(d.obj, d.base, i, value, false, d)
	}

	for _, f := range d.extra {
		if f.Name() == name {
			return f.SetValue(value, false)
		}
	}

	return assert.Fail("set (%T): field %q not found in %T", d.obj, name, d.obj)
}

func (d *schemaDefs[M]) ForceSet(name string, value interface{}) error {
	if i, ok := d.schem.idx[name]; ok {
		if d.overrides != nil {
			if f, ok := d.overrides[i]; ok {
				return f.SetValue(value, true)
			}
		}
		return d.schem.setValue(d.obj, d.base, i, value, true, d)
	}

	for _, f := range d.extra {
		if f.Name() == name {
			return f.SetValue(value, true)
		}
	}

	return assert.Fail("set (%T): field %q not found in %T", d.obj, name, d.obj)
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
