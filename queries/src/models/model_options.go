package models

import (
	"reflect"

	"github.com/Nigel2392/go-django/queries/src/models/state"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/versatile/bitcheck"
)

const (
	flagNone   bitcheck.Flag = 0
	flagFromDB bitcheck.Flag = 1 << (iota - 1)
	flagStateDisabled
)

type ModelOptions struct {
	// base model information, used to  extract the model / proxy chain
	Base         *BaseModelInfo
	ReflectValue *reflect.Value
	Defs         *attrs.ObjectDefinitions
	State        *state.ModelState
	Flags        bitcheck.Flag

	// object stores the owning Definer directly and state is inlined to avoid separate per-row heap allocations.
	object attrs.Definer
	state  state.ModelState
}

func (o *ModelOptions) isInitialized() bool {
	return o.Base != nil && o.object != nil
}

func OptionsFromModel(modelObject any) (options *ModelOptions, err error) {
	var modelObj *Model
	if m, ok := modelObject.(*Model); ok {
		modelObj = m
	}

	if modelObj == nil {
		modelObj, err = ExtractModel(modelObject.(attrs.Definer))
		if err != nil {
			return nil, err
		}
	}

	if !modelObj.internals.isInitialized() {
		return nil, ErrModelInitialized
	}

	// Lazily populate ReflectValue for callers inspecting ModelOptions directly.
	if modelObj.internals.ReflectValue == nil {
		rv := reflect.ValueOf(modelObj.internals.object)
		modelObj.internals.ReflectValue = &rv
	}

	return &modelObj.internals, nil
}
