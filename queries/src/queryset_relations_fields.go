package queries

import (
	"context"
	"fmt"
	"reflect"

	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

// newSettableRelation creates a new instance of a SettableRelation or SettableMultiThroughRelation.
//
// It checks if the type is a slice or a pointer, and returns a new instance of the appropriate type.
func newSettableRelation[T any](typ reflect.Type) T {
	var setterTyp = typ
	if setterTyp.Kind() == reflect.Ptr {
		setterTyp = setterTyp.Elem()
	}

	if setterTyp.Kind() == reflect.Slice {
		var n = reflect.MakeSlice(setterTyp, 0, 0)
		var sliceVal = n.Interface()
		if n.Type().Implements(reflect.TypeOf((*T)(nil)).Elem()) {
			return sliceVal.(T)
		}
		return n.Addr().Interface().(T)
	}

	var newVal = reflect.New(setterTyp)
	if newVal.Type().Implements(reflect.TypeOf((*T)(nil)).Elem()) {
		return newVal.Interface().(T)
	}

	return newVal.Addr().Interface().(T)
}

var (
	_TYP_DEFINER                = reflect.TypeOf((*attrs.Definer)(nil)).Elem()
	_TYP_REL                    = reflect.TypeOf((*Relation)(nil)).Elem()
	_TYP_RELVALUE               = reflect.TypeOf((*RelationValue)(nil)).Elem()
	_TYP_THROUGH_RELVALUE       = reflect.TypeOf((*ThroughRelationValue)(nil)).Elem()
	_TYP_MULTI_RELVALUE         = reflect.TypeOf((*MultiRelationValue)(nil)).Elem()
	_TYP_MULTI_THROUGH_RELVALUE = reflect.TypeOf((*MultiThroughRelationValue)(nil)).Elem()
)

// setRelatedObjects sets the related objects for the given relation name and type.
//
// it provides a uniform way to set related objects on a model instance,
// allowing to handle different relation types and through models.
//
// used in [rows.compile] to set the related objects on the parent object.
//
// through models will not be set using [ThroughModelSetter.SetThroughModel] here
// to avoid cluttered, complex and unreadable code in the switch statement.
func setRelatedObjects(ctx context.Context, relName string, relTyp attrs.RelationType, obj attrs.Definer, fieldDefs attrs.Definitions, relatedObjects []Relation) error {

	if fieldDefs == nil {
		fieldDefs = attrs.Define(ctx, obj)
	}
	var field, ok = fieldDefs.Field(relName)
	if !ok {
		return errors.FieldNotFound.WithCause(fmt.Errorf(
			"relation %s not found in object %T", relName, obj,
		))
	}

	var fieldValue = field.GetValue()

	switch relTyp {
	case attrs.RelManyToOne:
		// handle foreign keys
		//
		// no through model is expected
		if len(relatedObjects) > 1 {
			return errors.UnexpectedRowCount.WithCause(fmt.Errorf(
				"expected at most one related object for %s, got %d", relName, len(relatedObjects),
			))
		}

		var relatedObject attrs.Definer
		if len(relatedObjects) > 0 {
			relatedObject = relatedObjects[0].Model()
		}

		switch rel := fieldValue.(type) {
		case RelationValue:
			rel.SetValue(relatedObject)
			field.SetValue(rel, true)
		case attrs.Definer:
			field.SetValue(relatedObject, true)
		default:
			fieldType := field.Type()
			switch {
			case fieldType.Implements(_TYP_RELVALUE):
				var rel = fieldValue.(RelationValue)
				rel.SetValue(relatedObject)
				field.SetValue(rel, true)
			case fieldType.Implements(_TYP_DEFINER):
				field.SetValue(relatedObject, true)
			default:
				return errors.TypeMismatch.WithCause(fmt.Errorf(
					"expected field %s to be a RelationValue or Definer, got %s",
					relName, fieldType,
				))
			}
		}

	case attrs.RelOneToMany:
		// handle reverse foreign keys
		//
		// a through model is not expected
		var related = make([]attrs.Definer, len(relatedObjects))
		for i, relatedObj := range relatedObjects {
			related[i] = relatedObj.Model()
		}

		if dm, ok := obj.(DataModel); ok {
			dm.DataStore().SetValue(relName, related)
		}

		switch rel := fieldValue.(type) {
		case []attrs.Definer:
			field.SetValue(related, true)
		case MultiRelationValue:
			rel.SetValues(related)
			field.SetValue(rel, true)
		default:
			fieldType := field.Type()
			switch {
			case fieldType == reflect.TypeOf(related):
				field.SetValue(related, true)
			case fieldType.Implements(_TYP_MULTI_RELVALUE):
				var rel = fieldValue.(MultiRelationValue)
				rel.SetValues(related)
				field.SetValue(rel, true)
			case fieldType.Kind() == reflect.Slice:
				var slice = reflect.MakeSlice(fieldType, len(relatedObjects), len(relatedObjects))
				for i, relatedObj := range relatedObjects {
					slice.Index(i).Set(reflect.ValueOf(relatedObj.Model()))
				}
				field.SetValue(slice.Interface(), true)
			default:
				return errors.TypeMismatch.WithCause(fmt.Errorf(
					"expected field %s to be a MultiRelationValue, slice of Definer, or slice of Relation, got %s",
					relName, fieldType,
				))
			}
		}

	case attrs.RelOneToOne:
		// handle one-to-one relations
		//
		// a through model COULD BE expected, but it is not required
		if len(relatedObjects) > 1 {
			return errors.UnexpectedRowCount.WithCause(fmt.Errorf(
				"expected at most one related object for %s, got %d", relName, len(relatedObjects),
			))
		}

		var relatedObject Relation
		if len(relatedObjects) > 0 {
			relatedObject = relatedObjects[0]
		}

		switch rel := fieldValue.(type) {
		case RelationValue:
			rel.SetValue(relatedObject.Model())
			field.SetValue(rel, true)
		case ThroughRelationValue:
			rel.SetValue(relatedObject.Model(), relatedObject.Through())
			field.SetValue(rel, true)
		case Relation:
			field.SetValue(relatedObject, true)
		case attrs.Definer:
			field.SetValue(relatedObject.Model(), true)
		default:
			fieldType := field.Type()
			switch {
			case fieldType.Implements(_TYP_RELVALUE):
				var rel = fieldValue.(RelationValue)
				rel.SetValue(relatedObject.Model())
				field.SetValue(rel, true)
			case fieldType.Implements(_TYP_THROUGH_RELVALUE):
				var rel = fieldValue.(ThroughRelationValue)
				rel.SetValue(relatedObject.Model(), relatedObject.Through())
				field.SetValue(rel, true)
			case fieldType.Implements(_TYP_REL):
				field.SetValue(relatedObject, true)
			case fieldType.Implements(_TYP_DEFINER):
				field.SetValue(relatedObject.Model(), true)
			default:
				return errors.TypeMismatch.WithCause(fmt.Errorf(
					"expected field %s to be a RelationValue, ThroughRelationValue, Relation, or Definer, got %s",
					relName, fieldType,
				))
			}
		}

	case attrs.RelManyToMany:
		// handle many-to-many relations
		//
		// a through model is expected
		if dm, ok := obj.(DataModel); ok {
			dm.DataStore().SetValue(relName, relatedObjects)
		}

		switch rel := fieldValue.(type) {
		case MultiThroughRelationValue:
			rel.SetValues(relatedObjects)
			field.SetValue(rel, true)
		case MultiRelationValue:
			var definerList = make([]attrs.Definer, len(relatedObjects))
			for i, relatedObj := range relatedObjects {
				definerList[i] = relatedObj.Model()
			}
			rel.SetValues(definerList)
			field.SetValue(rel, true)
		default:
			fieldType := field.Type()
			switch {
			case fieldType.Implements(_TYP_MULTI_THROUGH_RELVALUE):
				var rel = fieldValue.(MultiThroughRelationValue)
				rel.SetValues(relatedObjects)
				field.SetValue(rel, true)
			case fieldType.Implements(_TYP_MULTI_RELVALUE):
				var rel = fieldValue.(MultiRelationValue)
				var definerList = make([]attrs.Definer, len(relatedObjects))
				for i, relatedObj := range relatedObjects {
					definerList[i] = relatedObj.Model()
				}
				rel.SetValues(definerList)
				field.SetValue(rel, true)
			case fieldType.Kind() == reflect.Slice && fieldType.Elem().Implements(_TYP_REL):
				var slice = reflect.MakeSlice(fieldType, len(relatedObjects), len(relatedObjects))
				for i, relatedObj := range relatedObjects {
					slice.Index(i).Set(reflect.ValueOf(relatedObj))
				}
				field.SetValue(slice.Interface(), true)
			case fieldType.Kind() == reflect.Slice && fieldType.Elem().Implements(_TYP_DEFINER):
				var slice = reflect.MakeSlice(fieldType, len(relatedObjects), len(relatedObjects))
				for i, relatedObj := range relatedObjects {
					var relatedDefiner = relatedObj.Model()
					slice.Index(i).Set(reflect.ValueOf(relatedDefiner))
				}
				field.SetValue(slice.Interface(), true)
			default:
				return errors.TypeMismatch.WithCause(fmt.Errorf(
					"expected field %s to be a SettableMultiRelation, SettableMultiThroughRelation, or a slice of Relation/Definer, got %s",
					relName, fieldType,
				))
			}
		}
	default:
		// panic(fmt.Sprintf("unknown relation type %s for field %s in %T", relTyp, relName, obj))
		return errors.TypeMismatch.WithCause(fmt.Errorf(
			"unknown relation type %s for field %s in %T", relTyp, relName, obj,
		))
	}

	// field.SetValue(fieldValue, true)
	return nil
}

type walkInfo struct {
	idx       int
	depth     int
	fieldDefs attrs.Definitions
	field     attrs.Field
	chain     []string
}

//  func (w walkInfo) path() string {
//  	var path = w.field.Name()
//  	if len(w.chain) > 1 {
//  		path = fmt.Sprintf("%s.%s", w.chain[:w.depth], path)
//  	}
//  	return path
//  }

func isNil(v reflect.Value) bool {
	if !v.IsValid() || v.Kind() == reflect.Pointer && v.IsNil() {
		return true
	}
	if v.Kind() == reflect.Ptr {
		return isNil(v.Elem())
	}
	return false
}

// walkFields traverses the fields of an object based on a chain of field names.
//
// It yields each field found at the last depth of the chain, allowing for
// custom processing of the field (e.g., collecting values).
func walkFieldValues(ctx context.Context, obj attrs.Definitions, chain []string, idx *int, depth int, yield func(walkInfo) bool) error {

	if depth > len(chain)-1 {
		return errors.FieldNotFound.WithCause(fmt.Errorf(
			"depth %d exceeds chain length %d", depth, len(chain),
		))
	}

	var fieldName = chain[depth]
	var field, ok = obj.Field(fieldName)
	if !ok {
		return errors.FieldNotFound.WithCause(fmt.Errorf(
			"field %s not found in object %T", fieldName, obj,
		))
	}

	if depth == len(chain)-1 {
		if !yield(walkInfo{
			idx:       *idx,
			depth:     depth,
			fieldDefs: obj,
			field:     field,
			chain:     chain,
		}) {
			return errStopIteration
		}
		*idx++     // Increment index for the next field found
		return nil // Found the field at the last depth
	}

	var fieldType = field.Type()
	var value = field.GetValue()
	var rVal = reflect.ValueOf(value)

	if isNil(rVal) && fieldType == nil {
		return errors.NilPointer.WithCause(fmt.Errorf(
			"field %s in object %T is nil", fieldName, obj,
		))
	}

	if isNil(rVal) && fieldType != nil && fieldType.Implements(reflect.TypeOf((*attrs.Binder)(nil)).Elem()) {
		value = newSettableRelation[attrs.Binder](fieldType)
		field.SetValue(value, true)
	}

	var rTyp = reflect.TypeOf(value)
	switch {
	case rTyp.Implements(reflect.TypeOf((*attrs.Definer)(nil)).Elem()):
		// If the field is a Definer, we can walk its fields
		var definer = attrs.Define(ctx, value.(attrs.Definer))
		if err := walkFieldValues(ctx, definer, chain, idx, depth+1, yield); err != nil {
			if errors.Is(err, errors.NilPointer) {
				return nil // Skip nil pointers
			}
			return fmt.Errorf("%s: %w", fieldName, err)
		}

	case rTyp.Implements(reflect.TypeOf((*RelationValue)(nil)).Elem()):
		// If the field is a RelationValue, we can walk its fields
		var relValue = value.(RelationValue)
		var model = relValue.GetValue()
		if model == nil {
			return nil
		}
		if err := walkFieldValues(ctx, attrs.Define(ctx, model), chain, idx, depth+1, yield); err != nil {
			if errors.Is(err, errors.NilPointer) {
				return nil // Skip nil pointers
			}
			return fmt.Errorf("%s: %w", fieldName, err)
		}

	case rTyp.Implements(reflect.TypeOf((*MultiRelationValue)(nil)).Elem()):
		// If the field is a MultiRelationValue, we can walk its fields
		var multiRelValue = value.(MultiRelationValue)
		var relatedObjects = multiRelValue.GetValues()
		if len(relatedObjects) == 0 {
			return nil // Skip empty relations
		}

		for _, rel := range relatedObjects {
			var modelDefs = attrs.Define(ctx, rel)
			if err := walkFieldValues(ctx, modelDefs, chain, idx, depth+1, yield); err != nil {
				if errors.Is(err, errors.NilPointer) {
					continue // Skip nil relations
				}
				return fmt.Errorf("%s: %w", fieldName, err)
			}
		}

	case rTyp.Implements(reflect.TypeOf((*ThroughRelationValue)(nil)).Elem()):
		var value = value.(ThroughRelationValue)
		var model, _ = value.GetValue()
		if model == nil {
			return errors.NilPointer
		}
		if err := walkFieldValues(ctx, attrs.Define(ctx, model), chain, idx, depth+1, yield); err != nil {
			if errors.Is(err, errors.NilPointer) {
				return nil // Skip nil pointers
			}
			return fmt.Errorf("%s: %w", fieldName, err)
		}

	case rTyp.Implements(reflect.TypeOf((*MultiThroughRelationValue)(nil)).Elem()):
		var value = value.(MultiThroughRelationValue)
		var relatedObjects = value.GetValues()
		if len(relatedObjects) == 0 {
			return nil // Skip empty relations
		}
		for _, rel := range relatedObjects {
			var modelDefs = attrs.Define(ctx, rel.Model())
			if err := walkFieldValues(ctx, modelDefs, chain, idx, depth+1, yield); err != nil {
				if errors.Is(err, errors.NilPointer) {
					continue // Skip nil relations
				}
				return fmt.Errorf("%s: %w", fieldName, err)
			}
		}

	case rTyp.Kind() == reflect.Slice && rTyp.Elem().Implements(reflect.TypeOf((*attrs.Definer)(nil)).Elem()):
		// If the field is a slice of Definer, we can walk its fields
		var slice = reflect.ValueOf(value)
		for i := 0; i < slice.Len(); i++ {
			var elem = slice.Index(i).Interface()
			if elem == nil {
				continue // Skip nil elements
			}
			if err := walkFieldValues(ctx, attrs.Define(ctx, elem.(attrs.Definer)), chain, idx, depth+1, yield); err != nil {
				if errors.Is(err, errors.NilPointer) {
					continue // Skip elements where the field is nil
				}
				return fmt.Errorf("%s[%d]: %w", fieldName, i, err)
			}
		}

	case rTyp.Kind() == reflect.Slice && rTyp.Elem().Implements(reflect.TypeOf((*Relation)(nil)).Elem()):
		// If the field is a slice of Relation, we can walk its fields
		var slice = reflect.ValueOf(value)
		for i := 0; i < slice.Len(); i++ {
			var elem = slice.Index(i).Interface()
			if elem == nil {
				continue // Skip nil elements
			}
			var rel = elem.(Relation)
			if rel.Model() == nil {
				continue // Skip relations with nil model
			}
			if err := walkFieldValues(ctx, attrs.Define(ctx, rel.Model()), chain, idx, depth+1, yield); err != nil {
				if errors.Is(err, errors.NilPointer) {
					continue // Skip elements where the field is nil
				}
				return fmt.Errorf("%s[%d]: %w", fieldName, i, err)
			}
		}

	default:
		return fmt.Errorf("expected field %s in object %T to be a Definer, slice of Definer, or slice of Relation, got %s", fieldName, obj.Instance(), rTyp)
	}
	return nil
}
