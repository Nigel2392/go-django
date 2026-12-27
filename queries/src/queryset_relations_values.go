package queries

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/versatile/clone"
	"github.com/elliotchance/orderedmap/v2"
)

var (
	_ canUniqueKey              = (*baseRelation)(nil)
	_ Relation                  = (*baseRelation)(nil)
	_ Relation                  = (*RelO2O[attrs.Definer, attrs.Definer])(nil)
	_ RelationValue             = (*RelFK[attrs.Definer])(nil)
	_ MultiRelationValue        = (*RelRevFK[attrs.Definer])(nil)
	_ ThroughRelationValue      = (*RelO2O[attrs.Definer, attrs.Definer])(nil)
	_ MultiThroughRelationValue = (*RelM2M[attrs.Definer, attrs.Definer])(nil)
	_ attrs.Binder              = (*RelFK[attrs.Definer])(nil)
	_ attrs.Binder              = (*RelRevFK[attrs.Definer])(nil)
	_ attrs.Binder              = (*RelO2O[attrs.Definer, attrs.Definer])(nil)
	_ attrs.Binder              = (*RelM2M[attrs.Definer, attrs.Definer])(nil)
)

// A base relation type that implements the Relation interface.
//
// It is used to set the related object and it's through object on a model.
type baseRelation struct {
	uniqueValue any
	object      attrs.Definer
	through     attrs.Definer
}

func (r *baseRelation) UniqueKey() any {
	return r.uniqueValue
}

func (r *baseRelation) Model() attrs.Definer {
	return r.object
}

func (r *baseRelation) Through() attrs.Definer {
	return r.through
}

type RelFK[ModelType attrs.Definer] struct {
	Parent *ParentInfo // The parent model instance
	Object ModelType
}

func (rl *RelFK[T]) EmbedderBoundary() {}

func (rl *RelFK[T]) ParentInfo() *ParentInfo {
	return rl.Parent
}

func (rl *RelFK[T]) BindToModel(parent attrs.Definer, parentField attrs.Field) error {
	rl.Parent = &ParentInfo{
		Object: parent,
		Field:  parentField,
	}
	return nil
}

func (rl *RelFK[T]) Model() attrs.Definer {
	if rl == nil {
		return nil
	}
	return rl.Object
}

// SetValue sets the related object on the relation.
func (rl *RelFK[T]) SetValue(instance attrs.Definer) {
	rl.Object = instance.(T)
}

// GetValue returns the related object on the relation.
func (rl *RelFK[T]) GetValue() attrs.Definer {
	if rl == nil {
		return nil
	}
	return rl.Object
}

type relEntry[V any] struct {
	key any
	val V
}

func (e relEntry[V]) uniqueKey() any { return e.key }

type RelRevFK[ModelType attrs.Definer] struct {
	Parent          *ParentInfo                        `json:"-"` // The parent model instance
	relations       orderedMap[relEntry[ModelType]]    `json:"-"` // The related objects
	relatedQuerySet *RelOneToManyQuerySet[ModelType]   `json:"-"` // The query set for this relation
}

func (rl *RelRevFK[T]) MarshalJSON() ([]byte, error) {
	return json.Marshal(rl.AsList())
}

func (rl *RelRevFK[T]) ParentInfo() *ParentInfo {
	return rl.Parent
}

func (rl *RelRevFK[T]) CCopy(ctx context.Context, state *clone.State, dst *RelRevFK[T], caller clone.StructCaller) error {
	if rl == nil {
		return nil
	}

	if rl.Parent != nil {
		model := caller.Val.Addr().Interface().(attrs.Definer)
		defs := attrs.Define(ctx, model)
		field, ok := defs.Field(rl.Parent.Field.Name())
		if !ok {
			return errors.FieldNotFound
		}

		dst.Parent = &ParentInfo{
			Object: model,
			Field:  field,
		}
	}

	if n := rl.relations.length(); n > 0 {
		dst.relations.reset(n, true)
		for i := range rl.relations.entries {
			var valCopy T
			if err := state.Copy(
				ctx, &valCopy, rl.relations.entries[i].val,
				clone.StateCopyCaller[*T, T, *RelRevFK[T]]{
					Dst:  &valCopy,
					Src:  rl.relations.entries[i].val,
					From: rl,
				},
			); err != nil {
				return err
			}
			dst.relations.set(rl.relations.entries[i].key, relEntry[T]{key: rl.relations.entries[i].key, val: valCopy})
		}
	}
	return nil
}

func (rl *RelRevFK[T]) BindToModel(parent attrs.Definer, parentField attrs.Field) error {
	rl.Parent = &ParentInfo{
		Object: parent,
		Field:  parentField,
	}
	return nil
}

func (rl *RelRevFK[T]) Objects() *RelOneToManyQuerySet[T] {
	if rl.relatedQuerySet == nil {
		rl.relatedQuerySet = OneToManyQuerySet[T](rl)
	}
	return rl.relatedQuerySet
}

func (rl *RelRevFK[T]) Cache() *orderedmap.OrderedMap[any, T] {
	m := orderedmap.NewOrderedMap[any, T]()
	for i := range rl.relations.entries {
		m.Set(rl.relations.entries[i].key, rl.relations.entries[i].val)
	}
	return m
}

// SetValues sets the related objects on the relation.
func (rl *RelRevFK[T]) SetValues(objects []attrs.Definer) {
	rl.relations.overwrite = true
	if rl.relations.entries == nil && len(objects) > 0 {
		rl.relations.entries = make([]relEntry[T], 0, len(objects))
	}

	for _, obj := range objects {
		if obj == nil {
			continue
		}

		var uniqueKey any
		if canPk, ok := obj.(canUniqueKey); ok {
			uniqueKey = canPk.UniqueKey()
		}

		if uniqueKey == nil {
			var err error
			uniqueKey, err = GetUniqueKey(context.Background(), obj)

			if err != nil {
				panic(fmt.Errorf("cannot set related object %T without a generated unique key: %w", obj, err))
			}
		}

		rl.relations.set(uniqueKey, relEntry[T]{key: uniqueKey, val: obj.(T)})
	}
}

// GetValues returns the related objects on the relation.
func (rl *RelRevFK[T]) GetValues() []attrs.Definer {
	if rl == nil || rl.relations.length() == 0 {
		return nil
	}

	var relatedObjects = make([]attrs.Definer, len(rl.relations.entries))
	for i := range rl.relations.entries {
		relatedObjects[i] = rl.relations.entries[i].val
	}
	return relatedObjects
}

func (rl *RelRevFK[T]) EmbedderBoundary() {}

// Objects returns the related objects as a slice of ModelType.
func (rl *RelRevFK[T]) AsList() []T {
	if rl == nil || rl.relations.length() == 0 {
		return nil
	}
	var relatedObjects = make([]T, len(rl.relations.entries))
	for i := range rl.relations.entries {
		relatedObjects[i] = rl.relations.entries[i].val
	}
	return relatedObjects
}

// A value which can be used on models to represent a One-to-One relation
// with a through model.
//
// This implements the [SettableThroughRelation] interface, which allows setting
// the related object and its through object.
type RelO2O[ModelType, ThroughModelType attrs.Definer] struct {
	Parent          *ParentInfo // The parent model instance
	Object          ModelType
	ThroughObject   ThroughModelType
	relatedQuerySet *RelOneToOneQuerySet[ModelType]
}

func (rl *RelO2O[T1, T2]) EmbedderBoundary() {}

func (rl *RelO2O[T1, T2]) MarshalJSON() ([]byte, error) {
	return json.Marshal(rl.Object)
}

func (rl *RelO2O[T1, T2]) CCopy(ctx context.Context, state *clone.State, dst *RelO2O[T1, T2], caller clone.StructCaller) error {
	if rl == nil {
		return nil
	}

	if rl.Parent != nil {
		model := caller.Val.Addr().Interface().(attrs.Definer)
		defs := attrs.Define(ctx, model)
		field, ok := defs.Field(rl.Parent.Field.Name())
		if !ok {
			return errors.FieldNotFound
		}

		dst.Parent = &ParentInfo{
			Object: model,
			Field:  field,
		}
	}

	err := state.Copy(ctx, &dst.Object, rl.Object, clone.StateCopyCaller[*T1, T1, *RelO2O[T1, T2]]{
		Dst:  &dst.Object,
		Src:  rl.Object,
		From: rl,
	})
	if err != nil {
		return err
	}

	return state.Copy(ctx, &dst.ThroughObject, rl.ThroughObject, clone.StateCopyCaller[*T2, T2, *RelO2O[T1, T2]]{
		Dst:  &dst.ThroughObject,
		Src:  rl.ThroughObject,
		From: rl,
	})
}

func (rl *RelO2O[T1, T2]) ParentInfo() *ParentInfo {
	return rl.Parent
}

func (rl *RelO2O[T1, T2]) BindToModel(parent attrs.Definer, parentField attrs.Field) error {
	rl.Parent = &ParentInfo{
		Object: parent,
		Field:  parentField,
	}
	return nil
}

func (rl *RelO2O[T1, T2]) Model() attrs.Definer {
	if rl == nil {
		return nil
	}
	return rl.Object
}

func (rl *RelO2O[T1, T2]) Through() attrs.Definer {
	if rl == nil {
		return nil
	}
	return rl.ThroughObject
}

func (rl *RelO2O[T1, T2]) Objects() *RelOneToOneQuerySet[T1] {
	if rl.relatedQuerySet == nil {
		rl.relatedQuerySet = OneToOneQuerySet[T1](rl)
	}
	return rl.relatedQuerySet
}

func (rl *RelO2O[T1, T2]) SetValue(instance attrs.Definer, through attrs.Definer) {
	if instance != nil {
		rl.Object = instance.(T1)
	} else {
		var zero T1
		rl.Object = zero
	}
	if through != nil {
		rl.ThroughObject = through.(T2)
	} else {
		var zero T2
		rl.ThroughObject = zero
	}
}

func (rl *RelO2O[T1, T2]) GetValue() (obj attrs.Definer, through attrs.Definer) {
	if rl == nil {
		return nil, nil
	}
	return rl.Object, rl.ThroughObject
}

// A value which can be used on models to represent a Many-to-Many relation
// with a through model.
//
// This implements the [SettableMultiThroughRelation] interface, which allows setting
// the related objects and their through objects.
type RelM2M[ModelType, ThroughModelType attrs.Definer] struct {
	Parent          *ParentInfo                                             // The parent model instance
	relations       orderedMap[relEntry[RelO2O[ModelType, ThroughModelType]]] // The related objects
	relatedQuerySet *RelManyToManyQuerySet[ModelType]                       // The query set for this relation
}

func (_ *RelM2M[T1, T2]) EmbedderBoundary() {}

func (rl *RelM2M[T1, T2]) MarshalJSON() ([]byte, error) {
	return json.Marshal(rl.AsList())
}

func (rl *RelM2M[T1, T2]) CCopy(ctx context.Context, state *clone.State, dst *RelM2M[T1, T2], caller clone.StructCaller) error {
	if rl == nil {
		return nil
	}

	if rl.Parent != nil {
		model := caller.Val.Addr().Interface().(attrs.Definer)
		defs := attrs.Define(ctx, model)
		field, ok := defs.Field(rl.Parent.Field.Name())
		if !ok {
			return errors.FieldNotFound
		}

		dst.Parent = &ParentInfo{
			Object: model,
			Field:  field,
		}
	}

	if n := rl.relations.length(); n > 0 {
		dst.relations.reset(n, true)
		for i := range rl.relations.entries {
			var valCopy RelO2O[T1, T2]
			if err := state.Copy(
				ctx, &valCopy, rl.relations.entries[i].val,
				clone.StateCopyCaller[*RelO2O[T1, T2], RelO2O[T1, T2], *RelM2M[T1, T2]]{
					Dst:  &valCopy,
					Src:  rl.relations.entries[i].val,
					From: rl,
				},
			); err != nil {
				return err
			}
			dst.relations.set(rl.relations.entries[i].key, relEntry[RelO2O[T1, T2]]{key: rl.relations.entries[i].key, val: valCopy})
		}
	}
	return nil
}

func (rl *RelM2M[T1, T2]) ParentInfo() *ParentInfo {
	return rl.Parent
}

func (rl *RelM2M[T1, T2]) BindToModel(parent attrs.Definer, parentField attrs.Field) error {
	rl.Parent = &ParentInfo{
		Object: parent,
		Field:  parentField,
	}
	return nil
}

func (rl *RelM2M[T1, T2]) Cache() *orderedmap.OrderedMap[any, RelO2O[T1, T2]] {
	m := orderedmap.NewOrderedMap[any, RelO2O[T1, T2]]()
	for i := range rl.relations.entries {
		m.Set(rl.relations.entries[i].key, rl.relations.entries[i].val)
	}
	return m
}

func (rl *RelM2M[T1, T2]) Objects() *RelManyToManyQuerySet[T1] {
	if rl.relatedQuerySet == nil {
		rl.relatedQuerySet = ManyToManyQuerySet[T1](rl)
	}
	return rl.relatedQuerySet
}

//	func (rl *RelM2M[T1, T2]) ScanAttribute(src any) error {
//		switch v := src.(type) {
//		case *RelM2M[T1, T2]:
//			rl.relations = v.relations
//			rl.relatedQuerySet = v.relatedQuerySet
//			rl.Parent = v.Parent
//			return nil
//		case RelM2M[attrs.Definer, attrs.Definer]:
//			rl.Parent = v.ParentInfo()
//			rl.SetValues(v.GetValues())
//			rl.relatedQuerySet = nil
//		case []attrs.Definer:
//
//
//		}
//	}

func (rl *RelM2M[T1, T2]) SetValues(rel []Relation) {
	if rl == nil {
		panic("cannot set values on nil RelM2M")
	}

	if len(rel) == 0 {
		rl.relations.reset(0, true)
		return
	}

	rl.relations.reset(len(rel), true)
	for _, r := range rel {
		if r == nil {
			continue
		}

		var o2o = RelO2O[T1, T2]{
			Parent:        rl.Parent,
			Object:        r.Model().(T1),
			ThroughObject: r.Through().(T2),
		}

		var uniqueKey any
		if canPk, ok := r.(canUniqueKey); ok {
			uniqueKey = canPk.UniqueKey()
		}

		// First nil check we can get the primary key
		// from the relation's definitions.
		if uniqueKey == nil {
			var err error
			uniqueKey, err = GetUniqueKey(context.Background(), r.Model())
			if err != nil {
				panic(fmt.Errorf("cannot set related object %T without a generated unique key: %w", r.Model(), err))
			}
		}

		rl.relations.set(uniqueKey, relEntry[RelO2O[T1, T2]]{key: uniqueKey, val: o2o})
	}
}

// GetValues returns the related objects and their through objects.
func (rl *RelM2M[T1, T2]) GetValues() []Relation {
	if rl == nil || rl.relations.length() == 0 {
		return nil
	}
	var relatedObjects = make([]Relation, len(rl.relations.entries))
	for i := range rl.relations.entries {
		relatedObjects[i] = &rl.relations.entries[i].val
	}
	return relatedObjects
}

func (rl *RelM2M[T1, T2]) AsList() []RelO2O[T1, T2] {
	if rl == nil || rl.relations.length() == 0 {
		return nil
	}

	var relatedObjects = make([]RelO2O[T1, T2], len(rl.relations.entries))
	for i := range rl.relations.entries {
		relatedObjects[i] = rl.relations.entries[i].val
	}
	return relatedObjects
}

func (rl *RelM2M[T1, T2]) Len() int {
	if rl == nil {
		return 0
	}
	return rl.relations.length()
}
