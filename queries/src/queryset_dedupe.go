package queries

import (
	"context"
	"fmt"
	"iter"
	"strings"

	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/versatile"
)

func isZeroPK(v any) bool {
	switch k := v.(type) {
	case nil:
		return true
	case uint64:
		return k == 0
	case int64:
		return k == 0
	case int:
		return k == 0
	case uint:
		return k == 0
	case int32:
		return k == 0
	case uint32:
		return k == 0
	case string:
		return k == ""
	case bool:
		return !k
	case versatile.IsZeroer:
		return k.IsZero()
	default:
		return versatile.IsZero(v)
	}
}

const orderedMapHashThreshold = 16

type keyed interface {
	uniqueKey() any
}

// orderedMap is a lightweight ordered unique collection.
// It preserves insertion order via a slice and uses linear search over entries
// before promoting to a map once the entry count reaches orderedMapHashThreshold.
type orderedMap[V keyed] struct {
	entries   []V
	index     map[any]int
	overwrite bool
}

func (s *orderedMap[V]) get(key any) (V, bool) {
	if s.index != nil {
		idx, ok := s.index[key]
		if !ok {
			var zero V
			return zero, false
		}
		return s.entries[idx], true
	}
	for _, e := range s.entries {
		if e.uniqueKey() == key {
			return e, true
		}
	}
	var zero V
	return zero, false
}

func (s *orderedMap[V]) set(key any, value V) bool {
	if s.index != nil {
		if idx, ok := s.index[key]; ok {
			if s.overwrite {
				s.entries[idx] = value
				return true
			}
			return false
		}
		s.index[key] = len(s.entries)
		s.entries = append(s.entries, value)
		return true
	}

	for i, e := range s.entries {
		if e.uniqueKey() == key {
			if s.overwrite {
				s.entries[i] = value
				return true
			}
			return false
		}
	}

	if len(s.entries) >= orderedMapHashThreshold {
		s.index = make(map[any]int, len(s.entries)*2)
		for i, e := range s.entries {
			s.index[e.uniqueKey()] = i
		}
		s.index[key] = len(s.entries)
		s.entries = append(s.entries, value)
		return true
	}

	s.entries = append(s.entries, value)
	return true
}

func (s *orderedMap[V]) length() int {
	return len(s.entries)
}

type orderedSet[V comparable] struct {
	entries []V
	index   map[V]int
}

func newOrderedSet[V comparable](cap int) *orderedSet[V] {
	s := &orderedSet[V]{}
	if cap > 0 {
		s.entries = make([]V, 0, cap)
		if cap > orderedMapHashThreshold {
			s.index = make(map[V]int, cap)
		}
	}
	return s
}

func (s *orderedSet[V]) set(key V) bool {
	if s.index != nil {
		if _, ok := s.index[key]; ok {
			return false
		}
		s.index[key] = len(s.entries)
		s.entries = append(s.entries, key)
		return true
	}

	for _, e := range s.entries {
		if e == key {
			return false
		}
	}

	if len(s.entries) >= orderedMapHashThreshold {
		s.index = make(map[V]int, len(s.entries)*2)
		for i, e := range s.entries {
			s.index[e] = i
		}
		s.index[key] = len(s.entries)
		s.entries = append(s.entries, key)
		return true
	}

	s.entries = append(s.entries, key)
	return true
}

func (s *orderedSet[V]) length() int {
	return len(s.entries)
}

// objectRelation contains metadata about the list of related objects and
// the relation type itself.
type objectRelation struct {
	name    string
	relTyp  attrs.RelationType
	objects orderedMap[*object]
}

// An object is a representation of a model instance in the rows structure.
//
// It contains the primary key, the field definitions, and the relations of the object.
//
// Any relations stored on this object are directly related to the object itself,
// if a through model is used, it is stored in the `through` field.
type object struct {
	// through is a possible through model for the relation
	through     attrs.Definer
	throughDefs attrs.Definitions

	// the primary key of the object
	uniqueValue any

	// the field defs of the object
	fieldDefs attrs.Definitions

	// The object itself, which is a Definer
	obj attrs.Definer

	// the direct relations of the object (multiple)
	relations []objectRelation
}

func (o *object) uniqueKey() any         { return o.uniqueValue }
func (o *object) UniqueKey() any         { return o.uniqueValue }
func (o *object) Model() attrs.Definer   { return o.obj }
func (o *object) Through() attrs.Definer { return o.through }

func (o *object) getOrAddRelation(name string, relTyp attrs.RelationType) *objectRelation {
	for i := range o.relations {
		if o.relations[i].name == name {
			return &o.relations[i]
		}
	}
	o.relations = append(o.relations, objectRelation{
		name:    name,
		relTyp:  relTyp,
		objects: orderedMap[*object]{overwrite: true},
	})
	return &o.relations[len(o.relations)-1]
}

// the rootObject provides the top layer of the [rows] structure.
//
// It contains the object itself, and any annotations that are associated with it.
type rootObject struct {
	object      object
	annotations map[string]any // Annotations for the root object
}

func (r *rootObject) uniqueKey() any {
	return r.object.uniqueValue
}

// rows represents a collection of root objects.
//
// each of those root objects can have multiple relations to other objects,
// which are stored in the [object] struct.
//
// The rows structure is used to deduplicate relations and compile the final result set.
//
// for deduplication of multi- valued relations, the primary key of the parent and child objects
// have to be set, otherwise the relation cannot be deduplicated.
type rows[T attrs.Definer] struct {
	anyOfRootScannable *scannableField   // any scannable field that can be used to retrieve the root object
	possibleDuplicates []*scannableField // possible duplicate fields that can be added to the rows
	annotationFields   []string
	hasMultiRelations  bool // if the rows have multi-valued relations

	seen           map[string]*seenObject // seen is used to deduplicate relations
	objects        orderedMap[*rootObject]
	preloadMapping map[string]struct{}
	forEach        func(attrs.Definer) error
	qs             *QuerySet[T]
	chainBuf       map[int][]chainPart // reusable buffer for buildChainParts
}

type seenObject struct {
	pks     *orderedSet[any]
	objects map[any][]*object
}

// Initialize a new rows structure for the given model type.
// It will scan the fields of the model and build a list of scannable fields that can be used to retrieve the root object.
// It will also add possible duplicate fields to the list, which can be used to deduplicate relations later on.
// The forEach function is called for each object that is added to the rows structure,
func newRows[T attrs.Definer](qs *QuerySet[T], forEach func(attrs.Definer) error) (*rows[T], error) {
	var seen = make(map[string]struct{}, 0)
	var fields = qs.internals.Fields
	var model = attrs.NewObject[T](qs.context, qs.internals.Model.Object)
	var _, scannables = getScannableFields(
		qs.context, fields, model, nil, nil,
	)

	var r = &rows[T]{
		objects:            orderedMap[*rootObject]{overwrite: true},
		possibleDuplicates: make([]*scannableField, 0),
		annotationFields:   make([]string, 0),
		hasMultiRelations:  false,
		forEach:            forEach,
		preloadMapping:     make(map[string]struct{}),
		seen:               make(map[string]*seenObject, 0),
		qs:                 qs,
	}

	if qs.internals.Preload != nil {
		for _, preload := range qs.internals.Preload.Preloads {
			r.preloadMapping[preload.ParentPath] = struct{}{}
		}
	}

	var annotationFields = make([]string, 0)
	var meta = attrs.GetModelMeta(qs.internals.Model.Object)
	for _, annotation := range qs.internals.Annotations.Keys() {
		if _, ok := meta.Definitions().Field(annotation); ok {
			annotationFields = append(annotationFields, annotation)
		}
	}

	r.annotationFields = annotationFields

	// add possible duplicate fields to the list
	//
	// also add o2o relations, this will
	// make sure the through model gets set later on
	for _, scannable := range scannables {
		// check if field is a multi-valued relation
		if (scannable.relType == attrs.RelManyToMany ||
			scannable.relType == attrs.RelOneToMany ||
			scannable.relType == attrs.RelOneToOne) &&
			// check if primary and not through object
			!scannable.isThrough {

			if scannable.relType != attrs.RelOneToOne {
				r.hasMultiRelations = true
			}

			if _, ok := seen[scannable.chainKey]; ok {
				continue
			}

			r.possibleDuplicates = append(r.possibleDuplicates, scannable)
		}

		if scannable.relType == -1 && scannable.object != nil && scannable.field.IsPrimary() {
			r.anyOfRootScannable = scannable
		}

		if scannable.relType == -1 && scannable.object != nil && r.anyOfRootScannable == nil {
			r.anyOfRootScannable = scannable
		}
	}

	if r.hasMultiRelations && r.anyOfRootScannable == nil {
		return nil, fmt.Errorf(
			"no root scannable field found for model %T, cannot build relations", model,
		)
	}

	r.chainBuf = make(map[int][]chainPart, len(r.possibleDuplicates))
	for _, fld := range r.possibleDuplicates {
		var length int
		for cur := fld; cur != nil; cur = cur.srcField {
			length++
		}

		r.chainBuf[fld.idx] = make([]chainPart, length)
	}

	return r, nil
}

// hasRoot checks if the rows structure has a root object.
// it returns true if there is a scannable field that can be used to retrieve the root object,
// otherwise it returns false.
func (r *rows[T]) hasRoot() bool {
	// if the root scannable has no unique value, it is not a root object
	return r.anyOfRootScannable != nil
}

// rootRow returns the root row of the rows structure.
// it returns the scannable field (from the list provided)
// that can be used to retrieve the root object
func (r *rows[T]) rootRow(scannables []*scannableField) *scannableField {
	if r.anyOfRootScannable != nil {
		return scannables[r.anyOfRootScannable.idx]
	}
	return nil
}

func (r *rows[T]) useAutoKey(hasObj, hasThrough bool) bool {
	return !r.hasMultiRelations &&
		hasObj &&
		!hasThrough &&
		r.hasRoot() &&
		(r.qs.internals.Preload == nil || len(r.qs.internals.Preload.Preloads) == 0)
}

// addRoot adds a root object to the rows structure.
//
// this is used to add the top-level object to the rows,
// which can then have relations added to it.
//
// it has to be called before any relations are added - technically
// root objects can be added inside of the [addRelationChain] method,
// but this would lose any annotations that are associated with the root object.
func (r *rows[T]) addRoot(ctx context.Context, uniqueValue any, obj attrs.Definer, defs attrs.Definitions, through attrs.Definer, throughDefs attrs.Definitions, annotations map[string]any, usingAutoKey bool) *rootObject {
	var appendOnly = usingAutoKey && len(r.possibleDuplicates) == 0 && len(r.preloadMapping) == 0
	if !appendOnly && uniqueValue == nil {
		panic("cannot add root object with nil primary key")
	}

	if !usingAutoKey {
		if root, ok := r.objects.get(uniqueValue); ok {
			return root
		}
	}

	if defs == nil && obj != nil {
		defs = attrs.Define(ctx, obj)
	}

	var root = &rootObject{
		object: object{
			uniqueValue: uniqueValue,
			obj:         obj,
			fieldDefs:   defs,
			through:     through,
			throughDefs: throughDefs,
		},
		annotations: annotations,
	}

	if appendOnly {
		r.objects.entries = append(r.objects.entries, root)
	} else {
		r.objects.set(uniqueValue, root)
	}

	if len(r.preloadMapping) > 0 {
		if _, ok := r.preloadMapping[""]; ok {
			var seenM, ok = r.seen[""]
			if !ok {
				seenM = &seenObject{
					pks:     newOrderedSet[any](0),
					objects: make(map[any][]*object, 0),
				}
				r.seen[""] = seenM
			}

			if seenM.pks.set(uniqueValue) {
				seenM.objects[uniqueValue] = append(seenM.objects[uniqueValue], &root.object)
			}
		}
	}

	return root
}

// addRelationChain adds a relation chain to the rows structure.
//
// it is used to add relations to the root object, or any other object in the rows structure.
// the chain is a list of [chainPart] that contains the relation type, primary key, and the object itself.
//
// the root object has to be added with [addRoot] before this method is called,
// otherwise it will panic.
func (r *rows[T]) addRelationChain(chain []chainPart) {

	var root = chain[0]
	var obj, ok = r.objects.get(root.uniqueValue)
	if !ok {
		panic(fmt.Sprintf("root object with primary key %v %T not found in rows, root needs to be added with rows.addRoot", root.uniqueValue, root.uniqueValue))
	}
	var current = &obj.object
	var idx = 1
chainLoop:
	for idx < len(chain) {
		var part = chain[idx]

		// If the primary key is zero and the relation is not a ManyToOne or OneToOne,
		// we can stop traversing the chain, as there is no data for this relation
		//
		// This is to exclude empty rows in the result set when querying multiple- valued relations.
		//
		// ManyToOne and OneToOne relations are special cases where the primary key can be zero.
		//
		// This also means that any deeper relations cannot be traversed, I.E. we break the loop.
		if isZeroPK(part.uniqueValue) && !(part.relTyp == attrs.RelManyToOne || part.relTyp == attrs.RelOneToOne) {
			break chainLoop
		}

		var next = current.getOrAddRelation(part.chain, part.relTyp)

		child, ok := next.objects.get(part.uniqueValue)
		if !ok {
			// child does not exist, create and add it
			child = &object{
				uniqueValue: part.uniqueValue,
				obj:         part.object,
				fieldDefs:   part.defs,
			}

			if part.through != nil {
				// If there is a through object, we need to set it
				child.through = part.through
				child.throughDefs = part.throughDefs
			}

			next.objects.set(part.uniqueValue, child)

			// Store seen objects in map - this is later used for prefetching relations
			// and deduplicating relations.
			if len(r.preloadMapping) > 0 {
				if _, ok := r.preloadMapping[part.chain]; ok {
					var seenM, ok = r.seen[part.chain]
					if !ok {
						seenM = &seenObject{
							pks:     newOrderedSet[any](0),
							objects: make(map[any][]*object, 0),
						}
						r.seen[part.chain] = seenM
					}

					if seenM.pks.set(part.uniqueValue) {
						seenM.objects[part.uniqueValue] = append(seenM.objects[part.uniqueValue], child)
					}
				}
			}
		}

		current = child
		idx++
	}
}

func (r *rows[T]) queryPreloads(ctx context.Context, preload *Preload) error {
	if len(r.seen) == 0 {
		return nil
	}

	var seenObj = r.seen[preload.ParentPath]
	if seenObj == nil {
		return errors.ValueError.WithCause(fmt.Errorf(
			"QuerySet.All: no primary key map for preload %q / %q in %v", preload.FieldName, preload.ParentPath, r.seen,
		))
	}

	if seenObj.pks.length() == 0 {
		// cannot query this preload, no primary keys found
		// return to avoid unnecessary queries
		return nil
	}

	var (
		relThrough    = preload.Rel.Through()
		parentObjects = seenObj.objects
	)

	var subQueryset = preload.QuerySet
	if subQueryset == nil {
		subQueryset = GetQuerySet(preload.Model)
	}

	subQueryset = subQueryset.WithContext(r.qs.Context())

	var targetFieldInfo = &FieldInfo[attrs.FieldDefinition]{
		Model: subQueryset.internals.Model.Object,
		Table: Table{
			Name: subQueryset.internals.Model.Table,
		},
		Fields: ForSelectAllFields[attrs.FieldDefinition](
			subQueryset.internals.Model.Fields,
		),
	}

	if relThrough != nil {
		var throughObject = newThroughProxy(relThrough)

		targetFieldInfo.Through = &FieldInfo[attrs.FieldDefinition]{
			Model: throughObject.object,
			Table: Table{
				Name: throughObject.defs.TableName(),
				Alias: fmt.Sprintf(
					"%s_through",
					subQueryset.internals.Model.Table,
				),
			},
			Fields: ForSelectAllFields[attrs.FieldDefinition](throughObject.defs),
		}

		var targetField = preload.Rel.Field()
		if targetField == nil || (targetField.Rel() != nil && targetField.Rel().Through() != nil) {
			targetField = subQueryset.internals.Model.Primary
		}

		var condition = &JoinDefCondition{
			Operator: expr.EQ,
			ConditionA: expr.TableColumn{
				TableOrAlias: targetFieldInfo.Table.Name,
				FieldColumn:  targetField,
			},
			ConditionB: expr.TableColumn{
				TableOrAlias: targetFieldInfo.Through.Table.Alias,
				FieldColumn:  throughObject.targetField,
			},
		}

		condition.Next = &JoinDefCondition{
			Operator: expr.IN,
			ConditionA: expr.TableColumn{
				TableOrAlias: targetFieldInfo.Through.Table.Alias,
				FieldColumn:  throughObject.sourceField,
			},
			ConditionB: expr.TableColumn{
				Values: []any{seenObj.pks.entries},
			},
		}

		var join = JoinDef{
			TypeJoin: expr.TypeJoinInner,
			Table: Table{
				Name: throughObject.defs.TableName(),
				Alias: fmt.Sprintf(
					"%s_through",
					subQueryset.internals.Model.Table,
				),
			},
			JoinDefCondition: condition,
		}

		subQueryset.internals.AddJoin(join)
	} else {
		var pks = seenObj.pks
		var targetField = preload.Rel.Field()
		if targetField == nil {
			targetField = subQueryset.internals.Model.Primary
		}

		relType := preload.Rel.Type()
		if relType == attrs.RelManyToOne || (relType == attrs.RelOneToOne && !preload.isReverse) {
			// Forward relations are queried and attached using the parent's foreign key.
			pks = newOrderedSet[any](0)
			parentObjects = make(map[any][]*object, len(seenObj.objects))

			var zeroCount int
			for _, objs := range seenObj.objects {
				for _, obj := range objs {

					if obj == nil {
						panic("object may not be nil for preloading.")
					}

					if obj.fieldDefs == nil {
						obj.fieldDefs = attrs.Define(ctx, obj.obj)
					}

					var field, ok = obj.fieldDefs.Field(preload.FieldName)
					if !ok {
						return errors.FieldNotFound.Wrapf(
							"QuerySet.All: preload %q has no field %q in model %T (%#v)",
							preload.FieldName, preload.Field.Name(), r.qs.internals.Model.Object, preload,
						)
					}

					var val = attrs.PrimaryKey(ctx, field)
					// fmt.Printf("TARGETFIELD: %s %T %T\n", targetField.Name(), val, targetField.Instance())
					if isZeroPK(val) {
						zeroCount++
						continue
					}

					pks.set(val)
					parentObjects[val] = append(parentObjects[val], obj)
				}
			}

			if zeroCount > 0 {
				logger.Warnf(
					"could not retrieve PK of field %T.%q for %d times during preload.",
					preload.Model, preload.FieldName, zeroCount,
				)
			}
		}

		assert.True(
			pks.length() > 0,
			"failed to build preload for preload %v", preload.Chain,
		)

		subQueryset.internals.Where = append(subQueryset.internals.Where, expr.Expr(
			targetField.Name(),
			expr.LOOKUP_IN,
			pks.entries,
		))
	}

	// If the root object was already selected, it is OK
	// to use the existing field info.
	// set the through model for later deduping.
	if field, ok := subQueryset.internals.fieldsMap["*"]; ok {
		// can also do *field = *targetFieldInfo
		field.Through = targetFieldInfo.Through
	} else {
		subQueryset.internals.Fields = append(
			[]*FieldInfo[attrs.FieldDefinition]{targetFieldInfo},
			subQueryset.internals.Fields...,
		)
	}

	subQueryset.internals.Limit = 0 // preload all objects
	subQueryset.internals.Offset = 0
	var runSubActors = subQueryset.forEachRow != nil ||
		len(subQueryset.internals.Fields) > 1 ||
		(subQueryset.internals.Preload != nil && len(subQueryset.internals.Preload.Preloads) > 0)
	var _, preloadObjects, err = subQueryset.iterAll(runSubActors)
	if err != nil {
		return errors.Wrapf(
			err, "failed to preload %s for %T", preload.Path, r.qs.internals.Model.Object,
		)
	}

	var seenM *seenObject
	if _, ok := r.preloadMapping[preload.Path]; ok {
		seenM, ok = r.seen[preload.Path]
		if !ok {
			seenM = &seenObject{
				pks:     newOrderedSet[any](0),
				objects: make(map[any][]*object, 0),
			}
			r.seen[preload.Path] = seenM
		}
	}

	for row, err := range preloadObjects {
		if err != nil {
			return err
		}

		var (
			rowDefs    = row.ObjectFieldDefs
			parentObjs []*object
			parentOk   bool
			primaryVal any
			sourceVal  any
		)
		if rowDefs == nil {
			rowDefs = attrs.Define(ctx, row.Object)
		}

		switch {
		case relThrough == nil:
			var sourceField, ok = rowDefs.Field(preload.Rel.Field().Name())
			if !ok {
				return errors.FieldNotFound.Wrapf(
					"QuerySet.All: preload %q has no field %q in model %T (%#v)",
					preload.FieldName, preload.Field.Name(), r.qs.internals.Model.Object, preload,
				)
			}

			//	fmt.Printf("rowdefs.Instance: %T.%s.%s: %v %v %T %T: %v\n\n",
			//		rowDefs.Instance(), preload.Rel.Field().Name(), preload.Field.Name(),
			//		sourceField.GetValue(), rowDefs.Primary().GetValue(),
			//		sourceField.GetValue(), rowDefs.Primary().GetValue(),
			//		seenObj.objects)

			sourceVal = attrs.PrimaryKey(ctx, sourceField)
			primaryVal = attrs.PrimaryKey(ctx, rowDefs.Primary())
			parentObjs, parentOk = parentObjects[sourceVal]

		default:
			var defs = row.ThroughFieldDefs
			if defs == nil {
				defs = attrs.Define(ctx, row.Through)
			}
			var sourceField, _ = defs.Field(relThrough.SourceField())
			sourceVal = attrs.PrimaryKey(ctx, sourceField)

			var targetField, _ = defs.Field(relThrough.TargetField())
			primaryVal = attrs.PrimaryKey(ctx, targetField)
			parentObjs, parentOk = parentObjects[sourceVal]
		}

		if !parentOk {
			var pkList strings.Builder
			var idx int
			for k := range parentObjects {
				if idx != 0 {
					pkList.WriteString(", ")
				}
				fmt.Fprintf(&pkList, "(%T) %v", k, k)
				idx++
			}

			return errors.ValueError.WithCause(fmt.Errorf(
				"QuerySet.All: no parent object found for preload %q with primary key %v (%T) in [%s]",
				preload.FieldName, sourceVal, sourceVal, pkList.String(),
			))
		}

		var obj = &object{
			uniqueValue: primaryVal,
			through:     row.Through,
			throughDefs: row.ThroughFieldDefs,
			fieldDefs:   rowDefs,
			obj:         row.Object,
		}

		if seenM != nil {
			seenM.pks.set(primaryVal)
			seenM.objects[primaryVal] = append(seenM.objects[primaryVal], obj)
		}

		for _, parentObj := range parentObjs {
			relationMap := parentObj.getOrAddRelation(preload.FieldName, preload.Rel.Type())
			relationMap.objects.set(primaryVal, obj)
		}
	}

	return nil
}

func (r *rows[T]) compile(ctx context.Context) (count int, rowIter iter.Seq2[*Row[T], error], err error) {

	if r.qs.internals.Preload != nil {
		for _, preload := range r.qs.internals.Preload.Preloads {
			if err := r.queryPreloads(ctx, preload); err != nil {
				return 0, nil, fmt.Errorf("failed to query preload %q: %w", preload.FieldName, err)
			}
		}
	}

	var addRelations func(*object, uint64) error
	// addRelations is a recursive function that traverses the object and its relations,
	// and sets the related objects on the provided parent object.
	addRelations = func(obj *object, depth uint64) error {

		if len(obj.relations) > 0 && obj.uniqueValue == nil {
			// panic(fmt.Sprintf("object %T has no primary key, cannot deduplicate relations", obj.obj))
			return fmt.Errorf(
				"object %T has no primary key, cannot deduplicate relations", obj.obj,
			)
		}

		for i := range obj.relations {
			rel := &obj.relations[i]
			relName := rel.name
			var relatedObjects = make([]Relation, 0, rel.objects.length())
			for _, relatedObj := range rel.objects.entries {
				if relatedObj == nil {
					continue
				}

				if err := addRelations(relatedObj, depth+1); err != nil {
					return fmt.Errorf("object %T: %w", obj, err)
				}

				if relatedObj.through != nil {
					// If the related object implements ThroughModelSetter, we set the through model
					// directly on the object here as opposed to in the [setRelatedObjects] function.
					// This is to avoid complex and unreadable code in the [setRelatedObjects] switch case.
					if def, ok := relatedObj.obj.(ThroughModelSetter); ok {
						def.SetThroughModel(relatedObj.through)
					}
				}

				relatedObjects = append(relatedObjects, relatedObj)
			}

			// aways set the related objects on the parent object
			if err := setRelatedObjects(ctx, relName, rel.relTyp, obj.obj, obj.fieldDefs, relatedObjects); err != nil {
				return fmt.Errorf("failed to set related objects for relation %q on object %T: %w", relName, obj.obj, err)
			}
		}

		if r.forEach != nil {
			if obj.through != nil {
				// Call the forEach function with the through object if it exists
				if err := r.forEach(obj.through); err != nil {
					return fmt.Errorf("error in forEach[%d] for through object %T: %w", depth, obj.through, err)
				}
			}

			// If a forEach function is set, we call it for each object
			if err := r.forEach(obj.obj); err != nil {
				return fmt.Errorf("error in forEach[%d] for object %T: %w", depth, obj.obj, err)
			}
		}

		return nil
	}

	return r.objects.length(), iter.Seq2[*Row[T], error](func(yield func(*Row[T], error) bool) {

		for _, obj := range r.objects.entries {
			if obj == nil {
				continue
			}

			if len(obj.object.relations) > 0 || r.forEach != nil {
				if err := addRelations(&obj.object, 0); err != nil {
					yield(nil, fmt.Errorf("failed to add relations for object with primary key %v: %w", obj.object.uniqueValue, err))
					return
				}
			}

			if obj.object.obj == nil {
				continue
			}

			// Annotate the object if it implements the Annotator interface
			if len(obj.annotations) > 0 {
				if annotator, ok := obj.object.obj.(Annotator); ok {
					annotator.Annotate(obj.annotations)
				}
			}

			for _, fldName := range r.annotationFields {
				fld, _ := obj.object.fieldDefs.Field(fldName)
				if err := fld.Scan(obj.annotations[fldName]); err != nil {
					yield(nil, fmt.Errorf("failed to scan annotation %q for object: %w", fldName, err))
					return
				}
			}

			// If the definer implements ThroughModelSetter, we set the through model directly on the object.
			// This is not done inside the [setRelatedObjects] function to avoid
			// unreadable and complex code.
			if throughSetter, ok := obj.object.obj.(ThroughModelSetter); ok && obj.object.through != nil {
				throughSetter.SetThroughModel(obj.object.through)
			}

			var row = &Row[T]{
				Object:           obj.object.obj.(T),
				ObjectFieldDefs:  obj.object.fieldDefs,
				Annotations:      obj.annotations,
				Through:          obj.object.through,
				ThroughFieldDefs: obj.object.throughDefs,
			}

			if !yield(row, nil) {
				return
			}
		}
	}), nil

}

// a chainPart represents a part of a relation chain.
// it contains information about the relation and object.
type chainPart struct {
	// preload     *Preload
	relTyp      attrs.RelationType
	chain       string
	uniqueValue any
	object      attrs.Definer
	defs        attrs.Definitions
	through     attrs.Definer
	throughDefs attrs.Definitions
}

// buildChainParts builds a chain of parts from the actual field to the parent field.
//
// It traverses the scannableField structure and collects the relation type, primary key,
// object, and through model for each part of the chain.
//
// The [getScannableFields] function builds this chain of *scannableField objects,
// which represent the fields that can be scanned from the database.
func (r *rows[T]) buildChainParts(ctx context.Context, actualField *scannableField) []chainPart {
	// Reuse the pre-allocated chain buffer
	var chainBuf, ok = r.chainBuf[actualField.idx]
	if !ok {
		panic("expected chainbuf to be pre-allocated")
	}

	var idx = 0
	for cur := actualField; cur != nil; cur = cur.srcField {
		var (
			inst = cur.object
		)

		if inst == nil {
			continue
		}

		// Reuse the scan plan's cached definitions and normalized PK when available to avoid redundant Define and GetValue boxing.
		var (
			defs = cur.defs
			pk   = cur.pk
		)
		if pk == nil {
			if defs == nil {
				defs = attrs.Define(ctx, inst)
			}
			pk = attrs.PrimaryKey(ctx, defs.Primary())
		}
		var primaryVal = pk

		if primaryVal == nil || isZeroPK(primaryVal) {
			if defs == nil {
				defs = attrs.Define(ctx, inst)
			}
			var err error
			pk, err = GetUniqueKey(ctx, defs)
			if err != nil && !errors.Is(err, errors.NoUniqueKey) {
				panic(fmt.Sprintf("error getting unique key for field %s: %v", cur.chainKey, err))
			}
		}

		if pk == nil && primaryVal != nil {
			pk = primaryVal
		}

		// var preload *Preload
		if (cur.relType == attrs.RelManyToMany || cur.relType == attrs.RelOneToMany) && isZeroPK(pk) {

			/*
				the commented out code might be useful in the future
				it is a check to see if the current chain part is being preloaded
				and if it is, we could POSSIBLY, MAYBE properly handle the relation??

				```go
					var preloads = &QuerySetPreloads{}
					if r.qs.internals.Preload != nil {
						preloads = r.qs.internals.Preload
					}

					var hasPreload bool
					preload, hasPreload = preloads.mapping[cur.chainKey]
					if !hasPreload {
						panic(fmt.Sprintf(
							"cannot build chain part for field %s with zero primary key in ManyToMany or OneToMany relation", cur.chainKey,
						))
					}
				```
			*/

			/*
				!!!!!!!!!!!!!!
				this relation is not present. we can safely continue.
				!!!!!!!!!!!!!!
			*/
			// panic(fmt.Sprintf(
			// "cannot build chain part for field %s with zero primary key in ManyToMany or OneToMany relation", cur.chainKey,
			// ))

			// continue
		}

		chainBuf[idx] = chainPart{
			// preload:     preload,
			relTyp:      cur.relType,
			chain:       cur.chainPart,
			uniqueValue: pk,
			object:      inst,
			defs:        defs,
			through:     cur.through,
			throughDefs: cur.throughDefs,
		}

		idx++
	}

	// Reverse the stack to get the fields in the correct order
	// i.e. parent to target
	var validChain = chainBuf[:idx]
	for i, j := 0, len(validChain)-1; i < j; i, j = i+1, j-1 {
		validChain[i], validChain[j] = validChain[j], validChain[i]
	}

	// If the root object has a through model, we need to set the unique value
	// based on said through model.
	//
	// this logic is kept in line in [QuerySet.All] before generating the root row.
	if len(validChain) > 0 && validChain[0].through != nil {
		var throughKeyTarget any = validChain[0].through
		if validChain[0].throughDefs != nil {
			throughKeyTarget = validChain[0].throughDefs
		}
		var uq, err = GetUniqueKey(ctx, throughKeyTarget)
		if err != nil {
			panic(fmt.Sprintf("error getting unique key for through model %T: %v", validChain[0].through, err))
		}
		validChain[0].uniqueValue = uq
	}

	return validChain
}
