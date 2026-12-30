package queries

import (
	"context"
	"fmt"
	"strings"

	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/logger"
)

type preloadSeen struct {
	pks     *orderedSet[any]
	objects map[any][]*rowNode
}

func (s *preloadSeen) add(pk any, rn *rowNode) {
	s.pks.set(pk)
	s.objects[pk] = append(s.objects[pk], rn)
}

func getOrAddSeen(seen map[string]*preloadSeen, path string) *preloadSeen {
	sm, ok := seen[path]
	if !ok {
		sm = &preloadSeen{
			pks:     newOrderedSet[any](0),
			objects: make(map[any][]*rowNode),
		}
		seen[path] = sm
	}
	return sm
}

// A preload selects one model and optionally its through model. Both keys
// belong to the through model when present, otherwise to the selected model.
type preloadScanner struct {
	*Scanner[attrs.Definer]
	fieldNames           []string // only for columns that need a bound attrs.Field
	sourceCol, targetCol int
}

func newPreloadScanner(model attrs.Definer, fields []*FieldInfo[attrs.FieldDefinition], source, target string) *preloadScanner {
	if len(fields) != 1 || fields[0].SourceField != nil || fields[0].Model == nil {
		return nil
	}
	info := fields[0]
	p := &preloadScanner{
		Scanner:   NewScanner(model, fields),
		sourceCol: -1,
		targetCol: -1,
	}
	if len(p.aliasCols) > 0 {
		return nil
	}
	keyNode := p.nodes[0].throughIdx
	if keyNode < 0 {
		keyNode = 0
	}
	for i := range p.nodes {
		node := &p.nodes[i]
		selected := info.Fields
		if i != 0 {
			selected = info.Through.Fields
		}
		for j, idx := range node.cols {
			name := selected[j].Name()
			if i == keyNode {
				if name == source {
					p.sourceCol = idx
				}
				if name == target {
					p.targetCol = idx
				}
			}
			if p.cols[idx].direct == nil {
				if p.fieldNames == nil {
					p.fieldNames = make([]string, len(p.cols))
				}
				p.fieldNames[idx] = name
			}
		}
	}
	if p.sourceCol < 0 || p.targetCol < 0 {
		return nil
	}
	return p
}

// Path D binds a target and, for an inner join, its through model directly.
// The caller owns relation membership, nested preloads and AfterQuery hooks.
func (p *preloadScanner) scanPreloadRows(ctx context.Context, rows drivers.SQLRows, emit func(any, *rowNode) error) error {
	defer rows.Close()
	scanCtx := attrs.ContextWithFlags(ctx, attrs.CtxFlagDeferSignals, true)
	dest := make([]any, len(p.cols))
	direct := make([]directDest, len(p.cols))
	for i := range p.cols {
		if p.cols[i].direct != nil && (p.fieldNames == nil || p.fieldNames[i] == "") {
			direct[i] = *p.cols[i].direct
			dest[i] = &direct[i]
		}
	}

	root := &p.nodes[0]
	for rows.Next() {
		rn := &rowNode{obj: root.newObject[attrs.Definer](ctx)}
		var err error
		rn.defs, err = p.bindPreload(scanCtx, root, rn.obj, dest)
		if err != nil {
			return err
		}
		if root.throughIdx >= 0 {
			through := &p.nodes[root.throughIdx]
			rn.through = through.newObject[attrs.Definer](ctx)
			rn.throughDefs, err = p.bindPreload(scanCtx, through, rn.through, dest)
			if err != nil {
				return err
			}
		}

		if err := rows.Scan(dest...); err != nil {
			return errors.ValueError.WithCause(err)
		}

		source := preloadKey(scanCtx, dest[p.sourceCol])
		rn.pk = preloadKey(scanCtx, dest[p.targetCol])
		if err := emit(source, rn); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (p *preloadScanner) bindPreload(ctx context.Context, n *objectNode, obj attrs.Definer, dest []any) (attrs.Definitions, error) {
	var defs attrs.Definitions
	if n.defineOnAfterQuery {
		defs = attrs.Define(ctx, obj)
	}
	base := efaceData(obj)
	for _, i := range n.cols {
		if d, ok := dest[i].(*directDest); ok {
			d.bind(base)
			continue
		}
		if defs == nil {
			defs = attrs.Define(ctx, obj)
		}
		name := p.fieldNames[i]
		field, ok := defs.Field(name)
		if !ok {
			return nil, errors.FieldNotFound.Wrapf("field %q not found in %T", name, obj)
		}
		dest[i] = field
	}
	return defs, nil
}

// Use the converted Go value so, for example, a uint64 read from []byte
// matches the parent's uint64 key.
func preloadKey(ctx context.Context, dest any) any {
	if d, ok := dest.(*directDest); ok {
		return attrs.PrimaryKey(ctx, d.dst)
	}
	return attrs.PrimaryKey(ctx, dest)
}

func runPreloads[T attrs.Definer](ctx context.Context, qs *QuerySet[T], preloadMapping map[string]struct{}, seen map[string]*preloadSeen) error {
	if qs.internals.Preload == nil {
		return nil
	}
	for _, preload := range qs.internals.Preload.Preloads {
		if err := queryPreload(ctx, qs, preload, preloadMapping, seen); err != nil {
			return fmt.Errorf("failed to query preload %q: %w", preload.FieldName, err)
		}
	}
	return nil
}

func queryPreload[T attrs.Definer](ctx context.Context, qs *QuerySet[T], preload *Preload, preloadMapping map[string]struct{}, seen map[string]*preloadSeen) error {
	if len(seen) == 0 {
		return nil
	}

	seenObj := seen[preload.ParentPath]
	if seenObj == nil {
		return errors.ValueError.WithCause(fmt.Errorf(
			"QuerySet.All: no primary key map for preload %q / %q in %v", preload.FieldName, preload.ParentPath, seen,
		))
	}

	if seenObj.pks.length() == 0 {
		return nil
	}

	var (
		relThrough             = preload.Rel.Through()
		parentObjects          = seenObj.objects
		sourceName, targetName string
	)

	subQueryset := preload.QuerySet
	if subQueryset == nil {
		subQueryset = GetQuerySet(preload.Model)
	}
	subQueryset = subQueryset.WithContext(qs.Context())

	targetFieldInfo := &FieldInfo[attrs.FieldDefinition]{
		Model: subQueryset.internals.Model.Object,
		Table: Table{
			Name: subQueryset.internals.Model.Table,
		},
		Fields: ForSelectAllFields[attrs.FieldDefinition](
			subQueryset.internals.Model.Fields,
		),
	}

	var throughModelObj attrs.Definer
	if relThrough != nil {
		throughObject := newThroughProxy(relThrough)
		throughModelObj = throughObject.object
		sourceName, targetName = relThrough.SourceField(), relThrough.TargetField()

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

		targetField := preload.Rel.Field()
		if targetField == nil || (targetField.Rel() != nil && targetField.Rel().Through() != nil) {
			targetField = subQueryset.internals.Model.Primary
		}

		condition := &JoinDefCondition{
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

		subQueryset.internals.AddJoin(JoinDef{
			TypeJoin: expr.TypeJoinInner,
			Table: Table{
				Name: throughObject.defs.TableName(),
				Alias: fmt.Sprintf(
					"%s_through",
					subQueryset.internals.Model.Table,
				),
			},
			JoinDefCondition: condition,
		})
	} else {
		pks := seenObj.pks
		targetField := preload.Rel.Field()
		if targetField == nil {
			targetField = subQueryset.internals.Model.Primary
		}

		sourceName = targetField.Name()
		if pk := subQueryset.internals.Model.Primary; pk != nil {
			targetName = pk.Name()
		}

		relType := preload.Rel.Type()
		if relType == attrs.RelManyToOne || (relType == attrs.RelOneToOne && !preload.isReverse) {
			// Forward relations are queried and attached using the parent's foreign key.
			pks = newOrderedSet[any](0)
			parentObjects = make(map[any][]*rowNode, len(seenObj.objects))

			var zeroCount int
			for _, objs := range seenObj.objects {
				for _, rn := range objs {
					if rn == nil {
						panic("object may not be nil for preloading.")
					}
					if rn.defs == nil {
						rn.defs = attrs.Define(ctx, rn.obj)
					}
					field, ok := rn.defs.Field(preload.FieldName)
					if !ok {
						return errors.FieldNotFound.Wrapf(
							"QuerySet.All: preload %q has no field %q in model %T (%#v)",
							preload.FieldName, preload.Field.Name(), qs.internals.Model.Object, preload,
						)
					}
					val := attrs.PrimaryKey(ctx, field)
					if isZeroPK(val) {
						zeroCount++
						continue
					}
					pks.set(val)
					parentObjects[val] = append(parentObjects[val], rn)
				}
			}

			if zeroCount > 0 {
				logger.Warnf(ctx,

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

	if field, ok := subQueryset.internals.fieldsMap["*"]; ok {
		field.Through = targetFieldInfo.Through
	} else {
		subQueryset.internals.Fields = append(
			[]*FieldInfo[attrs.FieldDefinition]{targetFieldInfo},
			subQueryset.internals.Fields...,
		)
	}

	subQueryset.internals.Limit = 0
	subQueryset.internals.Offset = 0
	runSubActors := subQueryset.forEachRow != nil ||
		len(subQueryset.internals.Fields) > 1 ||
		(subQueryset.internals.Preload != nil && len(subQueryset.internals.Preload.Preloads) > 0)

	var seenM *preloadSeen
	if _, ok := preloadMapping[preload.Path]; ok {
		seenM = getOrAddSeen(seen, preload.Path)
	}

	targetAfterQuery, targetDataModel := modelActorFlags(subQueryset.internals.Model.Object)
	var throughAfterQuery, throughDataModel bool
	if throughModelObj != nil {
		throughAfterQuery, throughDataModel = modelActorFlags(throughModelObj)
	}

	attach := func(sourceVal any, rn *rowNode) error {
		parentObjs, parentOk := parentObjects[sourceVal]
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

		primaryVal := rn.pk
		if seenM != nil {
			seenM.add(primaryVal, rn)
		}

		for _, parentRN := range parentObjs {
			rel := parentRN.getOrAddPreload(
				preload.FieldName, preload.Rel.Type(),
				targetAfterQuery, targetDataModel,
				throughAfterQuery, throughDataModel,
			)
			rel.objects.set(primaryVal, rn)
		}
		return nil
	}

	if !runSubActors && subQueryset.internals.Annotations.Len() == 0 {
		scanner := newPreloadScanner(subQueryset.internals.Model.Object, subQueryset.internals.Fields, sourceName, targetName)
		if scanner != nil {
			if err := scanner.scanPreloadRows(subQueryset.Context(), subQueryset.QueryAll(), attach); err != nil {
				return errors.Wrapf(err, "failed to preload %s for %T", preload.Path, qs.internals.Model.Object)
			}
			return nil
		}
	}

	_, preloadObjects, err := subQueryset.iterAll(runSubActors)
	if err != nil {
		return errors.Wrapf(
			err, "failed to preload %s for %T", preload.Path, qs.internals.Model.Object,
		)
	}

	for row, err := range preloadObjects {
		if err != nil {
			return err
		}
		rn := &rowNode{
			obj:         row.Object,
			defs:        row.ObjectFieldDefs,
			through:     row.Through,
			throughDefs: row.ThroughFieldDefs,
		}
		if rn.defs == nil {
			rn.defs = attrs.Define(ctx, rn.obj)
		}
		defs := rn.defs
		if relThrough != nil {
			if rn.throughDefs == nil {
				rn.throughDefs = attrs.Define(ctx, rn.through)
			}
			defs = rn.throughDefs
		}
		source, ok := defs.Field(sourceName)
		if !ok {
			return errors.FieldNotFound.Wrapf("preload %q has no field %q in %T", preload.Path, sourceName, defs.Instance())
		}
		target := defs.Primary()
		if relThrough != nil {
			target, ok = defs.Field(targetName)
			if !ok {
				return errors.FieldNotFound.Wrapf("preload %q has no field %q in %T", preload.Path, targetName, defs.Instance())
			}
		}
		rn.pk = attrs.PrimaryKey(ctx, target)
		if err := attach(attrs.PrimaryKey(ctx, source), rn); err != nil {
			return err
		}
	}

	return nil
}
