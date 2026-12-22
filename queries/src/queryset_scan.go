package queries

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/Nigel2392/go-django/src/core/attrs"
)

// scanPlanModelSlot describes a model instance to create when applying
// the scan plan to a new row.
type scanPlanModelSlot struct {
	// creator is the value to pass to attrs.NewObject.
	// nil for the root model (slot 0), which is provided externally.
	creator any

	// parentSlotIdx is the index of the parent model slot.
	// -1 for root or independent models (e.g. through models).
	parentSlotIdx int

	// fkFieldName is the relation field name in the parent model,
	// used for setRelatedObjects when setFK is true.
	fkFieldName string

	// fkRelType is the relation type for the FK setting.
	fkRelType attrs.RelationType

	// setFK indicates whether to call setRelatedObjects on the parent.
	setFK bool

	// pkRowIndex is the index in the row []any slice corresponding to the primary key, or -1 if unknown.
	pkRowIndex int

	// pkIsPrimitive is true when the slot's PK field has an exact predeclared primitive type
	// so its normalized key can be safely cached from row[pkRowIndex] before field scanning.
	pkIsPrimitive bool

	// rowIndexes tracks column indexes corresponding to fields in this slot.
	rowIndexes []int

	// tiedSlotIdx is the index of the slot that shares identity with this slot (e.g. ThroughModel is tied to Target)
	tiedSlotIdx int

	// cache maps ParentPK -> PK -> scanCachedObject to reuse models and avoid attrs.Define overhead
	cache map[any]map[any]scanCachedObject
}

// isPrimitivePKType reports whether t is an exact predeclared integer or string type whose
// normalized PrimaryKey matches the raw scanned column value without custom Valuer/Stringer logic.
func isPrimitivePKType(t reflect.Type) bool {
	if t == nil || t.PkgPath() != "" {
		return false
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.String:
		return true
	}
	return false
}

type scanCachedObject struct {
	obj  attrs.Definer
	defs attrs.Definitions
	// pk stores the normalized primary key so buildChainParts can reuse it without re-boxing GetValue().
	pk any
}

// scanPlanEntry describes a single field in the pre-compiled scan plan.
// Entries can be "phantom" (internal chain nodes not included in output)
// or regular (output fields).
type scanPlanEntry struct {
	// isPhantom is true for internal chain node entries that are not output fields.
	isPhantom bool

	// fieldName is used for defs.Field(name) lookup during apply.
	fieldName string

	// slotIdx indexes into scanPlan.modelSlots for the model this field belongs to.
	slotIdx int

	// Metadata copied directly to scannableField:
	relType   attrs.RelationType
	isThrough bool
	chainKey  string
	chainPart string

	// srcEntryIdx is the index in the entries array of the parent scannableField
	// used for srcField linkage. -1 if no parent.
	srcEntryIdx int

	// throughSlotIdx indexes into modelSlots for the associated through model.
	// -1 if no through model is associated.
	throughSlotIdx int

	// virtualField is non-nil for virtual fields that don't belong to any model.
	// Used directly as scannableField.field without model lookup.
	virtualField attrs.Field
}

type scannableField struct {
	idx         int
	object      attrs.Definer
	// defs and pk carry the slot's cached definitions and normalized PK so buildChainParts avoids redundant Define/PrimaryKey calls.
	defs        attrs.Definitions
	pk          any
	field       attrs.Field
	srcField    *scannableField
	relType     attrs.RelationType
	isThrough   bool              // is this a through model field (many-to-many or one-to-one)
	through     attrs.Definer     // the through field if this is a many-to-many or one-to-one relation
	throughDefs attrs.Definitions // the field definitions of the through model, if applicable
	chainPart   string            // name of the field in the chain
	chainKey    string            // the chain up to this point, joined by "."
}

// scanPlan captures the static structure of [getScannableFields] output.
// It is compiled once per query execution and applied per row to avoid
// repeated schema traversal, string joins, and type assertions.
type scanPlan struct {
	// totalFields is the number of output (non-phantom) entries.
	totalFields int

	// modelSlots describes models to create per row.
	// Slot 0 is always the root model (provided externally).
	modelSlots []scanPlanModelSlot

	// entries includes all plan entries (phantom + output), in order.
	entries []scanPlanEntry

	// rootPrimaryEntryIdx is the index of the first root primary key
	// entry in the entries slice. -1 if no primary key is found.
	rootPrimaryEntryIdx int

	// check if related fields are nil and yield nil models/fields as a result
	checkNil bool

	hasMultiRelations bool
	hasAliasFields    bool

	models []attrs.Definer
	defs   []attrs.Definitions
	// pks holds the normalized primary key per slot for the current row when pkIsPrimitive is true.
	pks    []any
	cached []bool
	buf    []scannableField
	out    []*scannableField
}

// compileScanPlan pre-compiles a scan plan from query field info.
// This should be called once per query execution, before the row loop.
// The modelObject parameter is the model prototype (e.g., qs.internals.Model.Object).
func compileScanPlan[T attrs.FieldDefinition](
	fields []*FieldInfo[T],
	modelObject any,
	checkNil bool,
) *scanPlan {
	sampleRoot := attrs.GetModelMeta(modelObject)

	var rootPKName string
	var rootPKIsPrimitive bool
	if pk := sampleRoot.Primary(); pk != nil {
		rootPKName = pk.Name()
		rootPKIsPrimitive = isPrimitivePKType(pk.Type())
	}
	pkNames := []string{rootPKName}

	plan := &scanPlan{
		checkNil:            checkNil,
		rootPrimaryEntryIdx: -1,
		modelSlots: []scanPlanModelSlot{{
			parentSlotIdx: -1,
			pkRowIndex:    -1,
			pkIsPrimitive: rootPKIsPrimitive,
			tiedSlotIdx:   -1,
		}},
	}

	chainKeyToSlotIdx := make(map[string]int)
	chainKeyToPhantomIdx := make(map[string]int)

	for _, info := range fields {
		// --- Through model ---
		var throughSlotIdx = -1
		if info.Through != nil {
			throughSlotIdx = len(plan.modelSlots)
			plan.modelSlots = append(plan.modelSlots, scanPlanModelSlot{
				creator:       info.Through.Model,
				parentSlotIdx: -1,
				pkRowIndex:    -1,
				tiedSlotIdx:   -1,
			})
			throughObj := attrs.GetModelMeta(info.Through.Model)
			var throughPKName string
			if pk := throughObj.Primary(); pk != nil {
				throughPKName = pk.Name()
			}
			pkNames = append(pkNames, throughPKName)
			for _, f := range info.Through.Fields {
				if _, ok := any(f).(AliasField); ok {
					plan.hasAliasFields = true
				}
				plan.entries = append(plan.entries, scanPlanEntry{
					fieldName:      f.Name(),
					slotIdx:        throughSlotIdx,
					relType:        info.RelType,
					isThrough:      true,
					srcEntryIdx:    -1,
					throughSlotIdx: -1,
				})
			}
		}

		// --- Root fields (SourceField is zero value) ---
		if any(info.SourceField) == any(*(new(T))) {
			rootDefs := sampleRoot.Definitions()
			for _, f := range info.Fields {
				// Virtual field check
				if virt, ok := any(f).(VirtualField); ok && info.Model == nil {
					attrField, ok := virt.(attrs.Field)
					if !ok {
						panic(fmt.Errorf("virtual field %q does not implement attrs.Field", f.Name()))
					}
					if _, ok := attrField.(AliasField); ok {
						plan.hasAliasFields = true
					}
					plan.entries = append(plan.entries, scanPlanEntry{
						slotIdx:        0,
						relType:        -1,
						srcEntryIdx:    -1,
						throughSlotIdx: throughSlotIdx,
						virtualField:   attrField,
					})
					continue
				}

				field, ok := rootDefs.Field(f.Name())
				if !ok {
					panic(fmt.Errorf("field %q not found in %T", f.Name(), sampleRoot))
				}

				if _, ok := field.(AliasField); ok {
					plan.hasAliasFields = true
				} else if _, ok := any(f).(AliasField); ok {
					plan.hasAliasFields = true
				}

				if plan.rootPrimaryEntryIdx == -1 && field.IsPrimary() {
					plan.rootPrimaryEntryIdx = len(plan.entries)
				}

				plan.entries = append(plan.entries, scanPlanEntry{
					fieldName:      f.Name(),
					slotIdx:        0,
					relType:        -1,
					srcEntryIdx:    -1,
					throughSlotIdx: throughSlotIdx,
				})
			}
			continue
		}

		// --- Chained fields ---

		// Walk chain to create model slots and phantom entries
		for i, name := range info.Chain {
			key := strings.Join(info.Chain[:i+1], ".")
			if _, exists := chainKeyToSlotIdx[key]; exists {
				continue
			}

			var parentSlotIdx = 0
			var parentKey string
			if i > 0 {
				parentKey = strings.Join(info.Chain[:i], ".")
				parentSlotIdx = chainKeyToSlotIdx[parentKey]
			}

			// Inspect parent model for relation info
			var parentModel any
			if parentSlotIdx == 0 {
				parentModel = modelObject
			} else {
				parentModel = plan.modelSlots[parentSlotIdx].creator
			}

			modelObj := attrs.GetModelMeta(parentModel)
			parentDefs := modelObj.Definitions()
			relField, ok := parentDefs.Field(name)
			if !ok {
				panic(fmt.Errorf("field %q not found in %T", name, parentModel))
			}

			rel := relField.Rel()
			relType := rel.Type()

			var modelCreator any
			if i == len(info.Chain)-1 {
				modelCreator = info.Model
			} else {
				modelCreator = rel.Model()
			}

			slotIdx := len(plan.modelSlots)
			plan.modelSlots = append(plan.modelSlots, scanPlanModelSlot{
				creator:       modelCreator,
				parentSlotIdx: parentSlotIdx,
				fkFieldName:   name,
				fkRelType:     relType,
				setFK:         relType == attrs.RelManyToOne,
				pkRowIndex:    -1,
				tiedSlotIdx:   -1,
			})

			modelObj = attrs.GetModelMeta(modelCreator)
			var modelPKName string
			if pk := modelObj.Primary(); pk != nil {
				modelPKName = pk.Name()
				plan.modelSlots[slotIdx].pkIsPrimitive = isPrimitivePKType(pk.Type())
			}

			pkNames = append(pkNames, modelPKName)
			if throughSlotIdx != -1 {
				plan.modelSlots[throughSlotIdx].tiedSlotIdx = slotIdx
			}
			chainKeyToSlotIdx[key] = slotIdx

			// Determine srcEntryIdx for this chain node
			srcEntryIdx := -1
			if parentKey == "" {
				srcEntryIdx = plan.rootPrimaryEntryIdx
			} else {
				srcEntryIdx = chainKeyToPhantomIdx[parentKey]
			}

			chainKeyToPhantomIdx[key] = len(plan.entries)
			plan.entries = append(plan.entries, scanPlanEntry{
				isPhantom:      true,
				slotIdx:        slotIdx,
				relType:        relType,
				chainKey:       key,
				chainPart:      name,
				srcEntryIdx:    srcEntryIdx,
				throughSlotIdx: -1,
			})
		}

		// Add leaf field entries
		lastKey := strings.Join(info.Chain, ".")
		chainSlotIdx := chainKeyToSlotIdx[lastKey]
		phantom := &plan.entries[chainKeyToPhantomIdx[lastKey]]

		for _, f := range info.Fields {
			if _, ok := any(f).(AliasField); ok {
				plan.hasAliasFields = true
			}
			plan.entries = append(plan.entries, scanPlanEntry{
				fieldName:      f.Name(),
				slotIdx:        chainSlotIdx,
				relType:        phantom.relType,
				chainKey:       phantom.chainKey,
				chainPart:      phantom.chainPart,
				srcEntryIdx:    phantom.srcEntryIdx,
				throughSlotIdx: throughSlotIdx,
			})
		}
	}

	// Count output fields and assign pkRowIndex
	outputIdx := 0
	for _, e := range plan.entries {
		if !e.isPhantom {
			if e.fieldName != "" && e.fieldName == pkNames[e.slotIdx] {
				plan.modelSlots[e.slotIdx].pkRowIndex = outputIdx
			}
			if plan.checkNil {
				plan.modelSlots[e.slotIdx].rowIndexes = append(plan.modelSlots[e.slotIdx].rowIndexes, outputIdx)
			}
			plan.totalFields++
			outputIdx++
		}

		if e.relType == attrs.RelManyToMany || e.relType == attrs.RelOneToMany {
			plan.hasMultiRelations = true
		}
	}

	plan.models = make([]attrs.Definer, len(plan.modelSlots))
	plan.defs = make([]attrs.Definitions, len(plan.modelSlots))
	plan.pks = make([]any, len(plan.modelSlots))
	plan.cached = make([]bool, len(plan.modelSlots))
	plan.buf = make([]scannableField, len(plan.entries))
	plan.out = make([]*scannableField, plan.totalFields)

	return plan
}

// apply executes the scan plan for a single row, creating model instances,
// resolving fields, and returning the scannableField slice ready for
// value scanning. The root model is provided externally.
func (plan *scanPlan) apply(
	ctx context.Context,
	row []any,
	root attrs.Definer,
	rootDefs attrs.Definitions,
	rootPK any,
) []*scannableField {
	// Reuse caller-provided root definitions and PK when available so cached roots survive attrs.Context cache clears.
	clear(plan.cached)
	plan.models[0] = root
	if rootDefs != nil {
		plan.defs[0] = rootDefs
		plan.cached[0] = true
	} else {
		plan.defs[0] = attrs.Define(ctx, root)
	}
	if plan.modelSlots[0].pkIsPrimitive {
		plan.pks[0] = rootPK
	} else {
		plan.pks[0] = nil
	}

	for i := 1; i < len(plan.modelSlots); i++ {
		slot := &plan.modelSlots[i]

		if plan.checkNil {
			var allNil = true
			for _, idx := range slot.rowIndexes {
				if row[idx] != nil {
					allNil = false
					break
				}
			}

			if allNil {
				plan.models[i] = nil
				plan.defs[i] = nil
				plan.pks[i] = nil
				continue
			}
		}

		if !plan.hasMultiRelations {
			plan.models[i] = reflect.New(reflect.TypeOf(slot.creator).Elem()).Interface().(attrs.Definer)
			plan.defs[i] = attrs.Define(ctx, plan.models[i])
			plan.pks[i] = nil

			if slot.setFK {
				setRelatedObjects(
					ctx, slot.fkFieldName, slot.fkRelType,
					plan.models[slot.parentSlotIdx],
					plan.defs[slot.parentSlotIdx],
					[]Relation{&baseRelation{object: plan.models[i]}},
				)
			}
			continue
		}

		var parentPK any
		if slot.parentSlotIdx == -1 {
			parentPK = 0 // Root slot has no parent
		} else {
			pSlot := &plan.modelSlots[slot.parentSlotIdx]
			if pSlot.pkRowIndex != -1 {
				parentPK = row[pSlot.pkRowIndex]
			}
		}

		var myPK any
		if slot.pkRowIndex != -1 {
			myPK = row[slot.pkRowIndex]
		}

		if bytes, ok := parentPK.([]byte); ok {
			parentPK = string(bytes)
		}

		if bytes, ok := myPK.([]byte); ok {
			myPK = string(bytes)
		}

		var cached scanCachedObject
		var found bool

		if parentPK != nil && myPK != nil {
			if slot.cache == nil {
				slot.cache = make(map[any]map[any]scanCachedObject)
			}
			if _, ok := slot.cache[parentPK]; !ok {
				slot.cache[parentPK] = make(map[any]scanCachedObject)
			}
			cached, found = slot.cache[parentPK][myPK]
		}

		if found {
			plan.models[i] = cached.obj
			plan.defs[i] = cached.defs
			plan.pks[i] = cached.pk
			plan.cached[i] = true
			continue
		}

		plan.models[i] = reflect.New(reflect.TypeOf(slot.creator).Elem()).Interface().(attrs.Definer)
		plan.defs[i] = attrs.Define(ctx, plan.models[i])

		// Normalize and cache the slot's PK once on cache miss so buildChainParts reuses it without re-boxing.
		var normPK any
		if slot.pkIsPrimitive && myPK != nil {
			normPK = attrs.PrimaryKey(ctx, myPK)
		}
		plan.pks[i] = normPK

		if parentPK != nil && myPK != nil {
			slot.cache[parentPK][myPK] = scanCachedObject{
				obj:  plan.models[i],
				defs: plan.defs[i],
				pk:   normPK,
			}
		}

		if slot.setFK {
			setRelatedObjects(
				ctx, slot.fkFieldName, slot.fkRelType,
				plan.models[slot.parentSlotIdx],
				plan.defs[slot.parentSlotIdx],
				[]Relation{&baseRelation{object: plan.models[i]}},
			)
		}
	}

	// Build scannableField entries using a contiguous backing array
	outputIdx := 0

	for i := range plan.entries {
		e := &plan.entries[i]
		sf := &plan.buf[i]

		sf.relType = e.relType
		sf.isThrough = e.isThrough
		sf.chainKey = e.chainKey
		sf.chainPart = e.chainPart

		if e.srcEntryIdx >= 0 {
			sf.srcField = &plan.buf[e.srcEntryIdx]
		}

		if e.throughSlotIdx >= 0 {
			sf.through = plan.models[e.throughSlotIdx]
			sf.throughDefs = plan.defs[e.throughSlotIdx]
		}

		// Virtual field: use directly, no model object
		if e.virtualField != nil {
			sf.field = e.virtualField
			sf.idx = outputIdx
			plan.out[outputIdx] = sf
			outputIdx++
			continue
		}

		// Set object, definitions, and cached PK for non-virtual entries.
		sf.object = plan.models[e.slotIdx]
		sf.defs = plan.defs[e.slotIdx]
		sf.pk = plan.pks[e.slotIdx]

		// Phantom entry: use primary field, not part of output
		if e.isPhantom {
			if plan.defs[e.slotIdx] != nil {
				sf.field = plan.defs[e.slotIdx].Primary()
			} else {
				sf.field = nil
			}
			sf.idx = -1
			continue
		}

		// Regular field: look up by name (skip already-cached slots when checkNil is enabled)
		if plan.defs[e.slotIdx] == nil || (plan.checkNil && plan.cached[e.slotIdx]) {
			sf.field = nil
			sf.idx = outputIdx
			plan.out[outputIdx] = sf
			outputIdx++
			continue
		}

		field, ok := plan.defs[e.slotIdx].Field(e.fieldName)
		if !ok {
			panic(fmt.Errorf("field %q not found in %T", e.fieldName, plan.models[e.slotIdx]))
		}
		sf.field = field
		sf.idx = outputIdx
		plan.out[outputIdx] = sf
		outputIdx++
	}

	return plan.out
}
