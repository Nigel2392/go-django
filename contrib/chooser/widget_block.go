package chooser

import (
	"reflect"

	"github.com/Nigel2392/go-django/contrib/blocks"
	"github.com/Nigel2392/go-django/queries/src/fields/formfields"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/forms/fields"
)

var _ blocks.Block = (*ChooserBlock[attrs.Definer])(nil)

type ChooserBlock[T attrs.Definer] struct {
	*blocks.FieldBlock
	Definition *ChooserDefinition[T]
}

func (c *ChooserDefinition[T]) newBlockFormField() fields.Field {
	return &formfields.ForeignKeyFormField{
		BaseField: fields.NewField(fields.Widget(c.NewChooserWidget(nil))),
		Relation:  attrs.Relate(c.Model, "", nil),
	}
}

func (c *ChooserDefinition[T]) Block(opts ...func(*ChooserBlock[T])) *ChooserBlock[T] {

	if typ := reflect.TypeFor[T](); typ.Kind() == reflect.Interface {
		panic("cannot use an interface type for the chooserdefinition blocks")
	}

	meta := attrs.GetModelMeta(c.GetModel())
	primary := meta.Primary()
	primaryTyp := primary.Type()

	fieldBlock := blocks.NewFieldBlock()
	fieldBlock.DataType = reflect.New(primaryTyp).Elem().Interface()
	fieldBlock.SetField(c.newBlockFormField())

	block := &ChooserBlock[T]{
		FieldBlock: fieldBlock,
		Definition: c,
	}

	for _, opt := range opts {
		opt(block)
	}

	return block
}
