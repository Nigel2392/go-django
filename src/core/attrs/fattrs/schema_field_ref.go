package fattrs

import (
	"context"
	"database/sql/driver"
	"reflect"

	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/forms/fields"
)

type schemaFieldRef[M attrs.Definer] struct {
	defs *schemaDefs[M]
	idx  int
}

func (r *schemaFieldRef[M]) proto() schemaProto {
	return r.defs.schem.fields[r.idx].protoField()
}

func (r *schemaFieldRef[M]) bind() attrs.Field {
	return r.defs.schem.fields[r.idx].bind(r.defs.obj, r.defs.base, r.defs)
}

func (r *schemaFieldRef[M]) OnModelRegister(model attrs.Definer, outer attrs.FieldDefinition) error {
	return r.proto().OnModelRegister(model, outer)
}
func (r *schemaFieldRef[M]) Embedded() bool                      { return r.proto().Embedded() }
func (r *schemaFieldRef[M]) ForSelectAll() bool                  { return r.proto().ForSelectAll() }
func (r *schemaFieldRef[M]) CanMigrate() bool                    { return r.proto().CanMigrate() }
func (r *schemaFieldRef[M]) AllowDBEdit() bool                   { return r.proto().AllowDBEdit() }
func (r *schemaFieldRef[M]) IsReverse() bool                     { return r.proto().IsReverse() }
func (r *schemaFieldRef[M]) StructField() *reflect.StructField   { return r.proto().StructField() }
func (r *schemaFieldRef[M]) Name() string                        { return r.proto().Name() }
func (r *schemaFieldRef[M]) ColumnName() string                  { return r.proto().ColumnName() }
func (r *schemaFieldRef[M]) Type() reflect.Type                  { return r.proto().Type() }
func (r *schemaFieldRef[M]) Attrs() map[string]any               { return r.proto().Attrs() }
func (r *schemaFieldRef[M]) Rel() attrs.Relation                 { return r.proto().Rel() }
func (r *schemaFieldRef[M]) IsPrimary() bool                     { return r.proto().IsPrimary() }
func (r *schemaFieldRef[M]) AllowNull() bool                     { return r.proto().AllowNull() }
func (r *schemaFieldRef[M]) AllowBlank() bool                    { return r.proto().AllowBlank() }
func (r *schemaFieldRef[M]) AllowEdit() bool                     { return r.proto().AllowEdit() }
func (r *schemaFieldRef[M]) Instance() attrs.Definer             { return r.defs.obj }
func (r *schemaFieldRef[M]) FieldDefinitions() attrs.Definitions { return r.defs }
func (r *schemaFieldRef[M]) BindToDefinitions(defs attrs.Definitions) {
	if d, ok := defs.(*schemaDefs[M]); ok {
		r.defs = d
	}
}
func (r *schemaFieldRef[M]) Label(ctx context.Context) string    { return r.bind().Label(ctx) }
func (r *schemaFieldRef[M]) HelpText(ctx context.Context) string { return r.bind().HelpText(ctx) }
func (r *schemaFieldRef[M]) FormField() fields.Field             { return r.bind().FormField() }
func (r *schemaFieldRef[M]) GetDefault() interface{}             { return r.bind().GetDefault() }
func (r *schemaFieldRef[M]) Options(ctx context.Context) ([]attrs.Option, error) {
	return r.bind().(schemaProto).Options(ctx)
}
func (r *schemaFieldRef[M]) ToString() string { return attrs.ToString(r.GetValue()) }
func (r *schemaFieldRef[M]) CanDirectScan() bool {
	return r.defs.schem.fields[r.idx].canDirectDest()
}
func (r *schemaFieldRef[M]) Scan(v any) error {
	return r.defs.schem.scan(r.defs.obj, r.defs.base, r.idx, v, r.defs)
}
func (r *schemaFieldRef[M]) GetValue() interface{} {
	return r.defs.schem.getValue(r.defs.obj, r.defs.base, r.idx, r.defs)
}
func (r *schemaFieldRef[M]) SetValue(v interface{}, force bool) error {
	return r.defs.schem.setValue(r.defs.obj, r.defs.base, r.idx, v, force, r.defs)
}
func (r *schemaFieldRef[M]) Value() (driver.Value, error) {
	return r.defs.schem.value(r.defs.obj, r.defs.base, r.idx)
}
func (r *schemaFieldRef[M]) Validate() error {
	return r.defs.schem.validate(r.defs.obj, r.defs.base, r.idx)
}
