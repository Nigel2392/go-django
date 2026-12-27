package queries

import (
	"context"
	"database/sql"
	"fmt"
	"iter"
	"reflect"
	"unsafe"

	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/versatile/scan"
)

/*

Whenever T is used as a generic type, it CAN also be an interface.
i.e. do not rely on the memory layout of T itself, but infer from the modelmeta.

*/

type eface struct {
	typ  uintptr
	data unsafe.Pointer
}

func efaceData(v any) unsafe.Pointer {
	return (*eface)(unsafe.Pointer(&v)).data
}

var sqlScannerType = reflect.TypeFor[sql.Scanner]()

type directDest struct {
	typ       reflect.Type
	offset    uintptr
	isScanner bool
	dst       any // typed (*T) eface created once; .data updated per row in bind()
}

func (d *directDest) bind(base unsafe.Pointer) {
	(*eface)(unsafe.Pointer(&d.dst)).data = unsafe.Add(base, d.offset)
}

func (d *directDest) Scan(src any) error {
	if d.isScanner {
		return d.dst.(sql.Scanner).Scan(src)
	}
	if src == nil {
		reflect.NewAt(d.typ, efaceData(d.dst)).Elem().SetZero()
		return nil
	}
	_, err := scan.Scan(&d.dst, src, scan.SF_DEFAULT|scan.SF_COPY)
	return err
}

// A direct column has an immutable destination template. Each scan binds its own
// copy. Other columns scan through a virtual field or a field on the new object.
type colPlan struct {
	direct    *directDest
	scanField func(attrs.Definer, attrs.Definitions, any) error
}

func namedColumn(name string) colPlan {
	return colPlan{scanField: func(obj attrs.Definer, defs attrs.Definitions, val any) error {
		field, ok := defs.Field(name)
		if !ok {
			return errors.FieldNotFound.Wrapf("field %q not found in %T", name, obj)
		}
		return field.Scan(val)
	}}
}

func virtualColumn(field attrs.Field) colPlan {
	return colPlan{scanField: func(_ attrs.Definer, _ attrs.Definitions, val any) error {
		return field.Scan(val)
	}}
}

func resolveStructFieldOffset(modelElem reflect.Type, sf *reflect.StructField) (uintptr, bool) {
	if sf == nil || len(sf.Index) == 0 {
		return 0, false
	}
	var total uintptr
	cur := modelElem
	for i, idx := range sf.Index {
		if cur.Kind() != reflect.Struct || idx < 0 || idx >= cur.NumField() {
			return 0, false
		}
		f := cur.Field(idx)
		total += f.Offset
		if i < len(sf.Index)-1 {
			if f.Type.Kind() != reflect.Struct {
				return 0, false
			}
			cur = f.Type
		} else if f.Name != sf.Name || f.Type != sf.Type {
			return 0, false
		}
	}
	return total, true
}

// Preserve custom Scan and GetValue methods, including model getters.
func canDirectScan(field attrs.FieldDefinition) bool {
	switch f := field.(type) {
	case interface{ CanDirectScan() bool }:
		return f.CanDirectScan()
	case *attrs.FieldDef:
		if attrs.ALLOW_METHOD_CHECKS {
			return false
		}
		t := f.Type()
		if t == nil || t.PkgPath() != "" {
			return false
		}
		switch t.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64, reflect.String, reflect.Bool:
			return true
		}
	}
	return false
}

func directDestination(elem reflect.Type, field attrs.FieldDefinition) *directDest {
	if !canDirectScan(field) {
		return nil
	}
	sfDef, ok := field.(attrs.StructFieldDefinition)
	if !ok || field.Rel() != nil {
		return nil
	}
	sf := sfDef.StructField()
	if sf == nil {
		return nil
	}
	ptrType := reflect.PointerTo(sf.Type)
	isScanner := ptrType.Implements(sqlScannerType)
	if dt, ok := dbtype.For(sf.Type); !ok || (dt == dbtype.JSON && !isScanner) {
		return nil
	}
	offset, ok := resolveStructFieldOffset(elem, sf)
	if !ok {
		return nil
	}
	return &directDest{
		typ:       sf.Type,
		offset:    offset,
		isScanner: isScanner,
		dst:       reflect.Zero(ptrType).Interface(),
	}
}

type aliasCol struct {
	alias     string
	field     attrs.Field // non-nil for virtual fields
	fieldName string      // non-empty for model fields implementing AliasField
}

type objectNode struct {
	elemType  reflect.Type
	cols      []int // indexes into Scanner.cols in SELECT order
	pkColIdx  int   // -1 when the primary key was not selected
	chainPath string

	relName    string
	relType    attrs.RelationType
	parentIdx  int // -1 for the root and through nodes
	childSlot  int // index into the parent's rowNode.children
	throughIdx int // -1 if none
	children   []int

	needsDefine        bool
	hasAfterQuery      bool
	defineOnAfterQuery bool
}

func modelActorFlags(model attrs.Definer) (hasAfterQuery, isDataModel bool) {
	_, hasAfterQuery = model.(ActsAfterQuery)
	hasAfterQuery = hasAfterQuery || hasActorEmbedder(AfterQueryEmbedders, model)
	_, isDataModel = model.(DataModel)
	return hasAfterQuery, isDataModel
}

func (n *objectNode) newObject[T attrs.Definer](ctx context.Context) T {
	obj := reflect.New(n.elemType).Interface().(T)
	setup(ctx, obj)
	return obj
}

type preloadRel struct {
	name                      string
	relTyp                    attrs.RelationType
	objects                   orderedMap[*rowNode]
	hasAfterQuery             bool
	defineOnAfterQuery        bool
	throughHasAfterQuery      bool
	throughDefineOnAfterQuery bool
}

// rowNode is a single deduplicated instance in the runtime row tree (Path C / Preload).
type rowNode struct {
	pk          any
	obj         attrs.Definer
	defs        attrs.Definitions
	through     attrs.Definer
	throughDefs attrs.Definitions
	annotations map[string]any
	children    []orderedMap[*rowNode]
	preloads    []preloadRel
}

func (n *rowNode) uniqueKey() any         { return n.pk }
func (n *rowNode) UniqueKey() any         { return n.pk }
func (n *rowNode) Model() attrs.Definer   { return n.obj }
func (n *rowNode) Through() attrs.Definer { return n.through }

func (n *rowNode) getOrAddPreload(
	name string, relTyp attrs.RelationType,
	hasAfterQuery, defineOnAfterQuery bool,
	throughHasAfterQuery, throughDefineOnAfterQuery bool,
) *preloadRel {
	for i := range n.preloads {
		if n.preloads[i].name == name {
			return &n.preloads[i]
		}
	}
	n.preloads = append(n.preloads, preloadRel{
		name:                      name,
		relTyp:                    relTyp,
		objects:                   orderedMap[*rowNode]{overwrite: true},
		hasAfterQuery:             hasAfterQuery,
		defineOnAfterQuery:        defineOnAfterQuery,
		throughHasAfterQuery:      throughHasAfterQuery,
		throughDefineOnAfterQuery: throughDefineOnAfterQuery,
	})
	return &n.preloads[len(n.preloads)-1]
}

// Scanner[T] is a stateless, reusable SQL row/rows scanner compiled once from query fields.
type Scanner[T attrs.Definer] struct {
	nodes             []objectNode
	cols              []colPlan
	rootSlowCols      []int // indexes into cols for Path A (flat query) slow columns
	aliasCols         []aliasCol
	hasMultiRelations bool
	hasAfterQuery     bool
}

func (s *Scanner[T]) isFlat() bool {
	return len(s.nodes) == 1 || (len(s.nodes) == 2 && s.nodes[0].throughIdx == 1)
}

// NewScanner compiles a Scanner[T] from the root model and selected FieldInfos.
// If modelObject is nil, the first non-chained FieldInfo carrying Model is used.
func NewScanner[T attrs.Definer](modelObject T, fields []*FieldInfo[attrs.FieldDefinition]) *Scanner[T] {
	var rootModel attrs.Definer = modelObject
	if rootModel == nil || (reflect.ValueOf(rootModel).Kind() == reflect.Ptr && reflect.ValueOf(rootModel).IsNil()) {
		for _, info := range fields {
			if info.SourceField == nil && info.Model != nil {
				rootModel = info.Model
				break
			}
		}
	}

	// Identify a relation by its parent and field, without joining path strings.
	type relationKey struct {
		parent int
		name   string
	}
	relations := make(map[relationKey]int)
	var numCols int
	for _, info := range fields {
		numCols += len(info.Fields)
		if info.Through != nil {
			numCols += len(info.Through.Fields)
		}
	}

	s := &Scanner[T]{cols: make([]colPlan, 0, numCols)}
	rootMeta := attrs.GetModelMeta(rootModel)
	s.addNode(rootMeta)
	for _, info := range fields {
		// Through columns precede their target's columns in SELECT.
		throughIdx := -1
		if through := info.Through; through != nil {
			meta := attrs.GetModelMeta(through.Model)
			throughIdx = s.addNode(meta)
			s.addColumns(throughIdx, meta, through, false)
		}

		idx, meta := 0, rootMeta
		if info.SourceField != nil {
			for i, name := range info.Chain {
				key := relationKey{idx, name}
				if child, ok := relations[key]; ok {
					idx = child
					meta = attrs.GetModelMeta(s.nodes[idx].elemType)
					continue
				}

				field, ok := meta.Definitions().Field(name)
				if !ok {
					panic(fmt.Errorf("NewScanner: relation %q not found in %T", name, meta.Model()))
				}
				rel := field.Rel()
				target := rel.Model()
				if i == len(info.Chain)-1 && info.Model != nil {
					target = info.Model
				}
				meta = attrs.GetModelMeta(target)
				idx = s.addRelation(idx, name, rel.Type(), meta)
				relations[key] = idx
			}
		}

		if throughIdx >= 0 {
			s.nodes[idx].throughIdx = throughIdx
		}
		s.addColumns(idx, meta, info, info.SourceField == nil && info.Model == nil)
	}

	if s.isFlat() {
		for i := range s.cols {
			if s.cols[i].direct == nil {
				s.rootSlowCols = append(s.rootSlowCols, i)
			}
		}
	}
	return s
}

func (s *Scanner[T]) addNode(meta attrs.ModelMeta) int {
	model := meta.Model()
	afterQuery, dataModel := modelActorFlags(model)
	s.hasAfterQuery = s.hasAfterQuery || afterQuery
	s.nodes = append(s.nodes, objectNode{
		elemType:           reflect.TypeOf(model).Elem(),
		parentIdx:          -1,
		throughIdx:         -1,
		pkColIdx:           -1,
		hasAfterQuery:      afterQuery,
		defineOnAfterQuery: dataModel,
	})
	return len(s.nodes) - 1
}

func (s *Scanner[T]) addRelation(parentIdx int, name string, typ attrs.RelationType, meta attrs.ModelMeta) int {
	idx := s.addNode(meta)
	parent, child := &s.nodes[parentIdx], &s.nodes[idx]
	child.parentIdx = parentIdx
	child.childSlot = len(parent.children)
	child.relName = name
	child.relType = typ
	if parent.chainPath == "" {
		child.chainPath = name
	} else {
		child.chainPath = parent.chainPath + "." + name
	}
	parent.children = append(parent.children, idx)
	if typ == attrs.RelOneToMany || typ == attrs.RelManyToMany {
		s.hasMultiRelations = true
	}
	return idx
}

func (s *Scanner[T]) addColumns(idx int, meta attrs.ModelMeta, info *FieldInfo[attrs.FieldDefinition], allowVirtual bool) {
	node := &s.nodes[idx]
	defs := meta.Definitions()
	pk := meta.Primary()
	if node.cols == nil {
		node.cols = make([]int, 0, len(info.Fields))
	}
	for _, f := range info.Fields {
		colIdx := len(s.cols)
		node.cols = append(node.cols, colIdx)
		if virt, ok := f.(VirtualField); ok && allowVirtual {
			field, ok := virt.(attrs.Field)
			if !ok {
				panic(fmt.Errorf("NewScanner: virtual field %q does not implement attrs.Field", f.Name()))
			}
			s.cols = append(s.cols, virtualColumn(field))
			if vf, ok := field.(AliasField); ok {
				alias := vf.Alias()
				if alias == "" {
					alias = field.Name()
				}
				s.aliasCols = append(s.aliasCols, aliasCol{alias: alias, field: field})
			}
			continue
		}

		name := f.Name()
		field, ok := defs.Field(name)
		if !ok {
			if idx != 0 && node.parentIdx < 0 {
				panic(fmt.Errorf("NewScanner: through field %q not found in %T", name, meta.Model()))
			}
			panic(fmt.Errorf("NewScanner: field %q not found in %T", name, meta.Model()))
		}
		vf, fIsAlias := f.(AliasField)
		if !fIsAlias {
			vf, fIsAlias = field.(AliasField)
		}
		var col colPlan
		if !fIsAlias {
			col.direct = directDestination(node.elemType, field)
		}
		if col.direct == nil {
			col = namedColumn(field.Name())
			node.needsDefine = true
		}
		if fIsAlias {
			alias := vf.Alias()
			if alias == "" {
				alias = name
			}
			s.aliasCols = append(s.aliasCols, aliasCol{alias: alias, fieldName: name})
		}
		s.cols = append(s.cols, col)
		if node.pkColIdx < 0 && pk != nil && name == pk.Name() {
			node.pkColIdx = colIdx
		}
	}
}

// Scan scans resultObj (drivers.SQLRows / *sql.Rows / drivers.SQLRow / *sql.Row) into dstObj.
func (s *Scanner[T]) Scan(resultObj any, dstObj any) error {
	return s.ScanContext(context.Background(), resultObj, dstObj)
}

// ScanContext scans resultObj into dstObj with the given context.
func (s *Scanner[T]) ScanContext(ctx context.Context, resultObj any, dstObj any) error {
	scanCtx := attrs.ContextWithFlags(ctx, attrs.CtxFlagDeferSignals, true)
	switch r := resultObj.(type) {
	case drivers.SQLRows:
		return s.scanRows(ctx, scanCtx, r, dstObj)
	case drivers.SQLRow:
		return s.scanRow(ctx, scanCtx, r, dstObj)
	}
	return errors.NotImplemented.Wrapf("cannot scan %T from unsupported type %T", dstObj, resultObj)
}

// ScanRows scans rows into a typed slice without reflection on append.
func (s *Scanner[T]) ScanRows(ctx context.Context, r drivers.SQLRows, dst *[]T) error {
	return s.scanRowsTyped(ctx, r, false, dst)
}

func (s *Scanner[T]) scanRowsTyped(actorCtx context.Context, r drivers.SQLRows, runAfterQuery bool, dst *[]T) error {
	if dst == nil {
		return errors.TypeMismatch.Wrapf("ScanRows: dst slice pointer must not be nil")
	}
	scanCtx := attrs.ContextWithFlags(actorCtx, attrs.CtxFlagDeferSignals, true)
	return s.scanRowsEmit(actorCtx, scanCtx, r, runAfterQuery && s.hasAfterQuery, func(obj T, _ any) error {
		*dst = append(*dst, obj)
		return nil
	})
}

func (s *Scanner[T]) scanRows(actorCtx, scanCtx context.Context, r drivers.SQLRows, dst any) error {
	if dst == nil {
		return errors.TypeMismatch.Wrapf("Scanner[T].Scan: dst must not be nil")
	}

	// Fast paths for *[]T and *[]attrs.Definer (zero reflection).
	switch slicePtr := dst.(type) {
	case *[]T:
		return s.scanRowsEmit(actorCtx, scanCtx, r, false, func(obj T, _ any) error {
			*slicePtr = append(*slicePtr, obj)
			return nil
		})
	case *[]attrs.Definer:
		return s.scanRowsEmit(actorCtx, scanCtx, r, false, func(obj attrs.Definer, _ any) error {
			*slicePtr = append(*slicePtr, obj)
			return nil
		})
	}

	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Ptr || rv.IsNil() {
		return errors.TypeMismatch.Wrapf("Scanner[T].Scan: dst must be a non-nil pointer, got %T", dst)
	}

	elem := rv.Elem()
	switch elem.Kind() {
	case reflect.Slice:
		elemType := elem.Type().Elem()
		isValElem := elemType.Kind() != reflect.Ptr && elemType.Kind() != reflect.Interface
		return s.scanRowsEmit(actorCtx, scanCtx, r, false, func(obj attrs.Definer, _ any) error {
			ov := reflect.ValueOf(obj)
			if isValElem {
				ov = ov.Elem()
			}
			elem.Set(reflect.Append(elem, ov))
			return nil
		})

	case reflect.Map:
		mapType := elem.Type()
		keyType := mapType.Key()
		valType := mapType.Elem()
		isValElem := valType.Kind() != reflect.Ptr && valType.Kind() != reflect.Interface
		if elem.IsNil() {
			elem.Set(reflect.MakeMap(mapType))
		}
		return s.scanRowsEmit(actorCtx, scanCtx, r, false, func(obj attrs.Definer, pk any) error {
			if pk == nil {
				pk = attrs.PrimaryKey(scanCtx, obj)
			}
			kv := reflect.ValueOf(pk)
			if kv.Type() != keyType {
				if kv.Type().ConvertibleTo(keyType) {
					kv = kv.Convert(keyType)
				} else {
					return errors.TypeMismatch.Wrapf("Scanner[T].Scan: map key type %s incompatible with PK %T", keyType, pk)
				}
			}
			ov := reflect.ValueOf(obj)
			if isValElem {
				ov = ov.Elem()
			}
			elem.SetMapIndex(kv, ov)
			return nil
		})
	}

	return errors.TypeMismatch.Wrapf("Scanner[T].Scan: unsupported dst type %T", dst)
}

func (s *Scanner[T]) scanRowsEmit[M attrs.Definer](actorCtx, scanCtx context.Context, r drivers.SQLRows, runAfterQuery bool, emit func(obj M, pk any) error) error {
	defer r.Close()

	switch {
	case len(s.nodes) == 1:
		return s.scanFlatRows(actorCtx, scanCtx, r, runAfterQuery, emit)
	case !s.hasMultiRelations:
		return s.scanSingleJoinRows(actorCtx, scanCtx, r, runAfterQuery, emit)
	default:
		return s.scanTreeRows(actorCtx, scanCtx, r, runAfterQuery, emit)
	}
}

func runAfterQueryWithFlags(actorCtx, scanCtx context.Context, hasAfterQuery, defineOnAfterQuery bool, obj attrs.Definer, defs attrs.Definitions) error {
	if obj == nil || !hasAfterQuery {
		return nil
	}
	if defs == nil && defineOnAfterQuery {
		attrs.Define(scanCtx, obj)
	}
	_, err := runActor(actorCtx, actsAfterQuery, obj)
	return err
}

func runNodeAfterQuery(actorCtx, scanCtx context.Context, node *objectNode, obj attrs.Definer, defs attrs.Definitions) error {
	return runAfterQueryWithFlags(actorCtx, scanCtx, node.hasAfterQuery, node.defineOnAfterQuery, obj, defs)
}

func (s *Scanner[T]) extractAnnotations(ctx context.Context, obj attrs.Definer, defs attrs.Definitions) map[string]any {
	if len(s.aliasCols) == 0 {
		return nil
	}
	annotations := make(map[string]any, len(s.aliasCols))
	var datastore ModelDataStore
	if dm, ok := obj.(DataModel); ok {
		datastore = dm.DataStore()
	}
	for _, ac := range s.aliasCols {
		f := ac.field
		if f == nil {
			if defs == nil {
				defs = attrs.Define(ctx, obj)
			}
			f, _ = defs.Field(ac.fieldName)
			if f == nil {
				continue
			}
		}
		val := normalizeAnnotation(f, f.GetValue())
		annotations[ac.alias] = val
		if datastore != nil {
			datastore.SetValue(ac.alias, val)
		}
	}
	return annotations
}

type scanResult[T attrs.Definer] struct {
	scanner        *Scanner[T]
	roots          []*rowNode
	objs           []T
	defs           []attrs.Definitions
	throughs       []attrs.Definer
	throughDefs    []attrs.Definitions
	annotations    []map[string]any
	preloadMapping map[string]struct{}
	seen           map[string]*preloadSeen
	ranAfterQuery  bool
}

func (s *Scanner[T]) scanQuerySet(actorCtx context.Context, r drivers.SQLRows, preloads *QuerySetPreloads, hasJoins, runAfterQuery bool) (*scanResult[T], error) {
	defer r.Close()

	scanCtx := attrs.ContextWithFlags(actorCtx, attrs.CtxFlagDeferSignals, true)
	res := &scanResult[T]{scanner: s}
	hasPreloads := preloads != nil && len(preloads.Preloads) > 0
	if hasPreloads {
		res.preloadMapping = make(map[string]struct{}, len(preloads.Preloads))
		for _, p := range preloads.Preloads {
			res.preloadMapping[p.ParentPath] = struct{}{}
		}
		res.seen = make(map[string]*preloadSeen, len(res.preloadMapping))
	}

	// A flat query with extra SQL JOINs (e.g. Filter/Preload on a M2M relation)
	// can emit duplicate root rows and needs PK deduplication via scanTreeResult.
	hasExtraJoins := hasJoins && s.isFlat() && s.nodes[0].throughIdx < 0

	switch {
	case s.isFlat() && !hasPreloads && !hasExtraJoins:
		if err := s.scanFlatResult(actorCtx, scanCtx, r, res); err != nil {
			return nil, err
		}
	case s.isFlat() && hasPreloads && !hasExtraJoins:
		if err := s.scanFlatPreloadResult(actorCtx, scanCtx, r, res); err != nil {
			return nil, err
		}
	case !s.hasMultiRelations && !hasPreloads && !hasExtraJoins:
		res.ranAfterQuery = runAfterQuery && s.hasAfterQuery
		if err := s.scanJoinResult(actorCtx, scanCtx, r, res.ranAfterQuery, res); err != nil {
			return nil, err
		}
	default:
		if err := s.scanTreeResult(actorCtx, scanCtx, r, res); err != nil {
			return nil, err
		}
	}

	return res, nil
}

func (s *Scanner[T]) bindFlatNode(_ context.Context, n *objectNode, obj attrs.Definer, dest []any) {
	base := efaceData(obj)
	for _, idx := range n.cols {
		if d, ok := dest[idx].(*directDest); ok {
			d.bind(base)
		}
	}
}

func (s *Scanner[T]) applyFlatNode(ctx context.Context, n *objectNode, obj attrs.Definer, dest []any) (attrs.Definitions, error) {
	var defs attrs.Definitions
	if n.needsDefine {
		defs = attrs.Define(ctx, obj)
	}
	for _, idx := range n.cols {
		if s.cols[idx].direct != nil {
			continue
		}
		val := *dest[idx].(*any)
		if err := s.cols[idx].scanField(obj, defs, val); err != nil {
			return nil, errors.ValueError.WithCause(err)
		}
	}
	return defs, nil
}

func (s *Scanner[T]) scanFlatResult(actorCtx, scanCtx context.Context, r drivers.SQLRows, res *scanResult[T]) error {
	root := &s.nodes[0]
	hasThrough := root.throughIdx >= 0
	var throughNode *objectNode
	if hasThrough {
		throughNode = &s.nodes[root.throughIdx]
	}

	dest, direct, scratch := s.flatDestinations()
	hasSlow := len(scratch) > 0
	hasAlias := len(s.aliasCols) > 0
	needDefs := root.needsDefine || root.defineOnAfterQuery || hasAlias

	for r.Next() {
		obj := root.newObject[T](actorCtx)
		var throughObj attrs.Definer
		if !hasThrough {
			base := efaceData(obj)
			for i := range direct {
				direct[i].bind(base)
			}
		} else {
			s.bindFlatNode(scanCtx, root, obj, dest)
			throughObj = throughNode.newObject[attrs.Definer](actorCtx)
			s.bindFlatNode(scanCtx, throughNode, throughObj, dest)
		}

		if err := r.Scan(dest...); err != nil {
			return errors.ValueError.WithCause(err)
		}

		var (
			defs        attrs.Definitions
			throughDefs attrs.Definitions
			err         error
		)
		if hasSlow {
			if !hasThrough {
				defs, err = s.applyFlatFields(scanCtx, obj, scratch)
				if err != nil {
					return err
				}
			} else {
				defs, err = s.applyFlatNode(scanCtx, root, obj, dest)
				if err != nil {
					return err
				}
				throughDefs, err = s.applyFlatNode(scanCtx, throughNode, throughObj, dest)
				if err != nil {
					return err
				}
			}
		}

		res.objs = append(res.objs, obj)
		if needDefs {
			res.defs = append(res.defs, defs)
		}
		if hasThrough {
			res.throughs = append(res.throughs, throughObj)
			res.throughDefs = append(res.throughDefs, throughDefs)
		}
		if hasAlias {
			res.annotations = append(res.annotations, s.extractAnnotations(scanCtx, obj, defs))
		}
	}
	return r.Err()
}

func (s *Scanner[T]) scanFlatPreloadResult(actorCtx, scanCtx context.Context, r drivers.SQLRows, res *scanResult[T]) error {
	root := &s.nodes[0]
	hasThrough := root.throughIdx >= 0
	var throughNode *objectNode
	if hasThrough {
		throughNode = &s.nodes[root.throughIdx]
	}

	dest, direct, scratch := s.flatDestinations()
	hasSlow := len(scratch) > 0
	hasAlias := len(s.aliasCols) > 0
	_, recordRoot := res.preloadMapping[""]
	var rootSeen *preloadSeen
	rowIdx := 0

	for r.Next() {
		obj := root.newObject[T](actorCtx)
		var throughObj attrs.Definer
		if !hasThrough {
			base := efaceData(obj)
			for i := range direct {
				direct[i].bind(base)
			}
		} else {
			s.bindFlatNode(scanCtx, root, obj, dest)
			throughObj = throughNode.newObject[attrs.Definer](actorCtx)
			s.bindFlatNode(scanCtx, throughNode, throughObj, dest)
		}

		if err := r.Scan(dest...); err != nil {
			return errors.ValueError.WithCause(err)
		}

		var (
			defs        attrs.Definitions
			throughDefs attrs.Definitions
			err         error
		)
		if hasSlow {
			if !hasThrough {
				defs, err = s.applyFlatFields(scanCtx, obj, scratch)
				if err != nil {
					return err
				}
			} else {
				defs, err = s.applyFlatNode(scanCtx, root, obj, dest)
				if err != nil {
					return err
				}
				throughDefs, err = s.applyFlatNode(scanCtx, throughNode, throughObj, dest)
				if err != nil {
					return err
				}
			}
		}

		var pk any
		switch {
		case hasThrough && throughNode.pkColIdx >= 0:
			if d, ok := dest[throughNode.pkColIdx].(*directDest); ok {
				pk = preloadKey(scanCtx, d)
			} else {
				if throughDefs == nil {
					throughDefs = attrs.Define(scanCtx, throughObj)
				}
				pk = attrs.PrimaryKey(scanCtx, throughDefs.Primary())
			}
		case root.pkColIdx >= 0:
			if d, ok := dest[root.pkColIdx].(*directDest); ok {
				pk = preloadKey(scanCtx, d)
			} else {
				if defs == nil {
					defs = attrs.Define(scanCtx, obj)
				}
				pk = attrs.PrimaryKey(scanCtx, defs.Primary())
			}
		default:
			var keyTarget any = obj
			if defs != nil {
				keyTarget = defs
			}
			if uq, uqErr := GetUniqueKey(scanCtx, keyTarget); uqErr == nil {
				pk = uq
			} else {
				pk = rowIdx + 1
			}
		}

		rn := &rowNode{
			pk:          pk,
			obj:         obj,
			defs:        defs,
			through:     throughObj,
			throughDefs: throughDefs,
		}
		if hasAlias {
			rn.annotations = s.extractAnnotations(scanCtx, obj, defs)
		}
		res.roots = append(res.roots, rn)
		if recordRoot {
			if rootSeen == nil {
				rootSeen = getOrAddSeen(res.seen, "")
			}
			rootSeen.add(pk, rn)
		}
		rowIdx++
	}
	return r.Err()
}

func (s *Scanner[T]) scanJoinResult(actorCtx, scanCtx context.Context, r drivers.SQLRows, runAfterQuery bool, res *scanResult[T]) error {
	buf := s.joinDestinations()
	objects := make([]attrs.Definer, len(s.nodes))
	definitions := make([]attrs.Definitions, len(s.nodes))
	root := &s.nodes[0]
	hasThrough := root.throughIdx >= 0
	hasAlias := len(s.aliasCols) > 0
	needDefs := root.needsDefine || root.defineOnAfterQuery || hasAlias

	for r.Next() {
		if err := r.Scan(buf.dest...); err != nil {
			return errors.ValueError.WithCause(err)
		}

		clear(objects)
		clear(definitions)
		obj := root.newObject[T](actorCtx)
		var throughObj attrs.Definer
		var throughDefs attrs.Definitions
		if hasThrough {
			var err error
			throughObj, throughDefs, err = s.applyThrough(actorCtx, scanCtx, &buf, root.throughIdx, obj)
			if err != nil {
				return err
			}
			if runAfterQuery {
				if err := runNodeAfterQuery(actorCtx, scanCtx, &s.nodes[root.throughIdx], throughObj, throughDefs); err != nil {
					return err
				}
			}
		}
		if err := s.applyJoin(actorCtx, scanCtx, &buf, objects, definitions, obj, runAfterQuery); err != nil {
			return err
		}

		res.objs = append(res.objs, obj)
		if needDefs {
			res.defs = append(res.defs, definitions[0])
		}
		if hasThrough {
			res.throughs = append(res.throughs, throughObj)
			res.throughDefs = append(res.throughDefs, throughDefs)
		}
		if hasAlias {
			res.annotations = append(res.annotations, s.extractAnnotations(scanCtx, obj, definitions[0]))
		}
	}
	return r.Err()
}

func (s *Scanner[T]) scanTreeResult(actorCtx, scanCtx context.Context, r drivers.SQLRows, res *scanResult[T]) error {
	var roots orderedMap[*rowNode]
	buf := s.joinDestinations()
	curNodes := make([]*rowNode, len(s.nodes))
	hasAlias := len(s.aliasCols) > 0
	rowIdx := 0

	for r.Next() {
		if err := r.Scan(buf.dest...); err != nil {
			return errors.ValueError.WithCause(err)
		}

		for i := range s.nodes {
			node := &s.nodes[i]
			slot := &roots
			if i != 0 {
				if node.parentIdx < 0 {
					continue // Through node.
				}
				parent := curNodes[node.parentIdx]
				if parent == nil || s.nodeIsNil(node, buf.values) {
					curNodes[i] = nil
					continue
				}
				slot = &parent.children[node.childSlot]
			}

			var (
				pk          any
				obj         attrs.Definer
				defs        attrs.Definitions
				through     attrs.Definer
				throughDefs attrs.Definitions
				err         error
			)

			// Root with a through model deduplicates by the through model's key.
			if i == 0 && node.throughIdx >= 0 {
				tNode := &s.nodes[node.throughIdx]
				if tNode.pkColIdx >= 0 && buf.values[tNode.pkColIdx] != nil {
					pk = rowKey(buf.values[tNode.pkColIdx])
				} else {
					through = tNode.newObject[attrs.Definer](actorCtx)
					throughDefs, err = s.applyNode(scanCtx, tNode, through, &buf)
					if err != nil {
						return err
					}
					var keyTarget any = through
					if throughDefs != nil {
						keyTarget = throughDefs
					}
					pk, err = GetUniqueKey(scanCtx, keyTarget)
					if err != nil {
						return errors.Wrapf(err, "failed to get unique key from through object %T", through)
					}
				}
			} else if node.pkColIdx >= 0 && buf.values[node.pkColIdx] != nil {
				pk = rowKey(buf.values[node.pkColIdx])
			} else if node.relType == attrs.RelManyToOne || node.relType == attrs.RelOneToOne {
				pk = 0
			} else if i != 0 && len(node.cols) == 0 {
				pk = rowIdx + 1
			} else {
				obj = node.newObject[attrs.Definer](actorCtx)
				defs, err = s.applyNode(scanCtx, node, obj, &buf)
				if err != nil {
					return err
				}
				var keyTarget any = obj
				if defs != nil {
					keyTarget = defs
				}
				pk, err = GetUniqueKey(scanCtx, keyTarget)
				if err != nil {
					if i == 0 && s.hasMultiRelations {
						return errors.Wrapf(err, "failed to get unique key for %T, but has multi relations", obj)
					}
					pk = rowIdx + 1
				}
			}

			rn, ok := slot.get(pk)
			if !ok {
				if obj == nil {
					obj = node.newObject[attrs.Definer](actorCtx)
					defs, err = s.applyNode(scanCtx, node, obj, &buf)
					if err != nil {
						return err
					}
				}

				rn = &rowNode{
					pk:       pk,
					obj:      obj,
					defs:     defs,
					children: make([]orderedMap[*rowNode], len(node.children)),
				}
				if node.throughIdx >= 0 {
					if through != nil {
						rn.through, rn.throughDefs = through, throughDefs
						if setter, ok := obj.(ThroughModelSetter); ok {
							setter.SetThroughModel(through)
						}
					} else {
						rn.through, rn.throughDefs, err = s.applyThrough(actorCtx, scanCtx, &buf, node.throughIdx, obj)
						if err != nil {
							return err
						}
					}
				}
				if i == 0 && hasAlias {
					rn.annotations = s.extractAnnotations(scanCtx, obj, defs)
				}
				slot.set(pk, rn)

				if _, wantSeen := res.preloadMapping[node.chainPath]; wantSeen {
					seenPK := attrs.PrimaryKey(scanCtx, pk)
					getOrAddSeen(res.seen, node.chainPath).add(seenPK, rn)
				}
			}
			curNodes[i] = rn
		}

		rowIdx++
	}

	if err := r.Err(); err != nil {
		return err
	}

	res.roots = roots.entries
	return nil
}

func (res *scanResult[T]) iter(qs *QuerySet[T], runAfterQuery bool) (int, iter.Seq2[*Row[T], error]) {
	var annotationFields []string
	if qs.internals.Annotations != nil && qs.internals.Annotations.Len() > 0 {
		meta := attrs.GetModelMeta(qs.internals.Model.Object)
		for _, annotation := range qs.internals.Annotations.Keys() {
			if _, ok := meta.Definitions().Field(annotation); ok {
				annotationFields = append(annotationFields, annotation)
			}
		}
	}

	actorCtx := qs.context
	scanCtx := attrs.ContextWithFlags(qs.Context(), attrs.CtxFlagDeferSignals, true)
	s := res.scanner
	rootNode := &s.nodes[0]

	applyAnnotations := func(obj attrs.Definer, defs attrs.Definitions, ann map[string]any) (attrs.Definitions, error) {
		if len(ann) > 0 {
			if annotator, ok := obj.(Annotator); ok {
				annotator.Annotate(ann)
			}
		}
		for _, fldName := range annotationFields {
			if defs == nil {
				defs = attrs.Define(scanCtx, obj)
			}
			fld, _ := defs.Field(fldName)
			if err := fld.Scan(ann[fldName]); err != nil {
				return defs, fmt.Errorf("failed to scan annotation %q for object: %w", fldName, err)
			}
		}
		return defs, nil
	}

	if res.roots != nil {
		count := len(res.roots)
		return count, func(yield func(*Row[T], error) bool) {
			rowSlab := make([]Row[T], count)
			for i, root := range res.roots {
				if root == nil {
					continue
				}
				if err := s.hydrateNode(actorCtx, scanCtx, 0, root, runAfterQuery); err != nil {
					yield(nil, errors.Wrapf(err, "failed to iterate rows for QuerySet.All: %s", err))
					return
				}
				if root.obj == nil {
					continue
				}
				defs, err := applyAnnotations(root.obj, root.defs, root.annotations)
				if err != nil {
					yield(nil, errors.Wrapf(err, "failed to iterate rows for QuerySet.All: %s", err))
					return
				}
				if throughSetter, ok := root.obj.(ThroughModelSetter); ok && root.through != nil {
					throughSetter.SetThroughModel(root.through)
				}
				row := &rowSlab[i]
				row.Object = root.obj.(T)
				row.ObjectFieldDefs = defs
				row.Through = root.through
				row.ThroughFieldDefs = root.throughDefs
				row.Annotations = root.annotations

				if qs.forEachRow != nil {
					if err := qs.forEachRow(qs, row); err != nil {
						yield(nil, errors.Wrapf(err, "failed to execute forEachRow for QuerySet.All: %s", err))
						return
					}
				}
				if !yield(row, nil) {
					return
				}
			}
		}
	}

	count := len(res.objs)
	return count, func(yield func(*Row[T], error) bool) {
		rowSlab := make([]Row[T], count)
		for i, obj := range res.objs {
			var (
				defs        attrs.Definitions
				through     attrs.Definer
				throughDefs attrs.Definitions
				ann         map[string]any
			)
			if i < len(res.defs) {
				defs = res.defs[i]
			}
			if i < len(res.throughs) {
				through = res.throughs[i]
				throughDefs = res.throughDefs[i]
			}
			if i < len(res.annotations) {
				ann = res.annotations[i]
			}

			if runAfterQuery && !res.ranAfterQuery {
				if rootNode.throughIdx >= 0 && through != nil {
					if err := runNodeAfterQuery(actorCtx, scanCtx, &s.nodes[rootNode.throughIdx], through, throughDefs); err != nil {
						yield(nil, errors.Wrapf(err, "failed to iterate rows for QuerySet.All: %s", err))
						return
					}
				}
				if err := runNodeAfterQuery(actorCtx, scanCtx, rootNode, obj, defs); err != nil {
					yield(nil, errors.Wrapf(err, "failed to iterate rows for QuerySet.All: %s", err))
					return
				}
			}

			var err error
			defs, err = applyAnnotations(obj, defs, ann)
			if err != nil {
				yield(nil, errors.Wrapf(err, "failed to iterate rows for QuerySet.All: %s", err))
				return
			}

			if throughSetter, ok := any(obj).(ThroughModelSetter); ok && through != nil {
				throughSetter.SetThroughModel(through)
			}

			row := &rowSlab[i]
			row.Object = obj
			row.ObjectFieldDefs = defs
			row.Through = through
			row.ThroughFieldDefs = throughDefs
			row.Annotations = ann

			if qs.forEachRow != nil {
				if err := qs.forEachRow(qs, row); err != nil {
					yield(nil, errors.Wrapf(err, "failed to execute forEachRow for QuerySet.All: %s", err))
					return
				}
			}
			if !yield(row, nil) {
				return
			}
		}
	}
}

// Flat queries bind direct destinations to each object before scanning. Only
// fallback and virtual fields need scratch space and a second pass.
func (s *Scanner[T]) flatDestinations() (dest []any, direct []directDest, scratch []any) {
	dest = make([]any, len(s.cols))
	direct = make([]directDest, 0, len(s.cols)-len(s.rootSlowCols))
	scratch = make([]any, len(s.rootSlowCols))
	for i := range s.cols {
		if template := s.cols[i].direct; template != nil {
			direct = append(direct, *template)
			dest[i] = &direct[len(direct)-1]
		}
	}
	for i, idx := range s.rootSlowCols {
		dest[idx] = &scratch[i]
	}
	return dest, direct, scratch
}

func (s *Scanner[T]) applyFlatFields(ctx context.Context, obj attrs.Definer, scratch []any) (attrs.Definitions, error) {
	var defs attrs.Definitions
	if s.nodes[0].needsDefine {
		defs = attrs.Define(ctx, obj)
	}
	for i, idx := range s.rootSlowCols {
		if err := s.cols[idx].scanField(obj, defs, scratch[i]); err != nil {
			return nil, errors.ValueError.WithCause(err)
		}
	}
	return defs, nil
}

// Path A — Flat query (len(s.nodes) == 1).
func (s *Scanner[T]) scanFlatRows[M attrs.Definer](actorCtx, scanCtx context.Context, r drivers.SQLRows, runAfterQuery bool, emit func(obj M, pk any) error) error {
	node := &s.nodes[0]
	dest, direct, scratch := s.flatDestinations()
	for r.Next() {
		obj := node.newObject[M](actorCtx)
		base := efaceData(obj)
		for i := range direct {
			direct[i].bind(base)
		}

		if err := r.Scan(dest...); err != nil {
			return errors.ValueError.WithCause(err)
		}

		var defs attrs.Definitions
		if len(scratch) > 0 {
			var err error
			defs, err = s.applyFlatFields(scanCtx, obj, scratch)
			if err != nil {
				return err
			}
		}

		if runAfterQuery {
			if err := runNodeAfterQuery(actorCtx, scanCtx, node, obj, defs); err != nil {
				return err
			}
		}

		if err := emit(obj, nil); err != nil {
			return err
		}
	}

	return r.Err()
}

// Path B — 1:1 / M:1 JOIN query (!s.hasMultiRelations): no dedupe tree, attach directly per row.
func (s *Scanner[T]) scanSingleJoinRows[M attrs.Definer](actorCtx, scanCtx context.Context, r drivers.SQLRows, runAfterQuery bool, emit func(obj M, pk any) error) error {
	buf := s.joinDestinations()
	objects := make([]attrs.Definer, len(s.nodes))
	definitions := make([]attrs.Definitions, len(s.nodes))
	root := &s.nodes[0]
	for r.Next() {
		if err := r.Scan(buf.dest...); err != nil {
			return errors.ValueError.WithCause(err)
		}

		clear(objects)
		clear(definitions)
		obj := root.newObject[M](actorCtx)
		if err := s.applyJoin(actorCtx, scanCtx, &buf, objects, definitions, obj, runAfterQuery); err != nil {
			return err
		}

		var pk any
		if root.pkColIdx >= 0 {
			pk = attrs.PrimaryKey(scanCtx, buf.values[root.pkColIdx])
		}
		if err := emit(obj, pk); err != nil {
			return err
		}
	}

	return r.Err()
}

// applyJoin populates a single root and attaches its relations in parent-first order.
func (s *Scanner[T]) applyJoin(actorCtx, scanCtx context.Context, buf *joinBuffer, objects []attrs.Definer, definitions []attrs.Definitions, root attrs.Definer, runAfterQuery bool) error {
	defs, err := s.applyNode(scanCtx, &s.nodes[0], root, buf)
	if err != nil {
		return err
	}
	objects[0], definitions[0] = root, defs
	for i := 1; i < len(s.nodes); i++ {
		node := &s.nodes[i]
		if node.parentIdx < 0 {
			continue // Through nodes are populated with their target.
		}
		parent := objects[node.parentIdx]
		if parent == nil || s.nodeIsNil(node, buf.values) {
			continue
		}

		obj := node.newObject[attrs.Definer](actorCtx)
		defs, err := s.applyNode(scanCtx, node, obj, buf)
		if err != nil {
			return err
		}
		objects[i], definitions[i] = obj, defs

		var through attrs.Definer
		if idx := node.throughIdx; idx >= 0 {
			var throughDefs attrs.Definitions
			through, throughDefs, err = s.applyThrough(actorCtx, scanCtx, buf, idx, obj)
			if err != nil {
				return err
			}
			if runAfterQuery {
				if err := runNodeAfterQuery(actorCtx, scanCtx, &s.nodes[idx], through, throughDefs); err != nil {
					return err
				}
			}
		}
		rel := baseRelation{object: obj, through: through}
		if err := setRelatedObjects(scanCtx, node.relName, node.relType, parent, definitions[node.parentIdx], []Relation{&rel}); err != nil {
			return err
		}
	}

	if runAfterQuery {
		for i := len(objects) - 1; i >= 0; i-- {
			if err := runNodeAfterQuery(actorCtx, scanCtx, &s.nodes[i], objects[i], definitions[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

// Path C — 1:N / M:N JOIN query (s.hasMultiRelations): unified topological rowNode dedupe tree.
func (s *Scanner[T]) scanTreeRows[M attrs.Definer](actorCtx, scanCtx context.Context, r drivers.SQLRows, runAfterQuery bool, emit func(obj M, pk any) error) error {
	var roots orderedMap[*rowNode]
	buf := s.joinDestinations()
	curNodes := make([]*rowNode, len(s.nodes))
	rowIdx := 0
	for r.Next() {
		if err := r.Scan(buf.dest...); err != nil {
			return errors.ValueError.WithCause(err)
		}

		for i := range s.nodes {
			node := &s.nodes[i]
			slot := &roots
			if i != 0 {
				if node.parentIdx < 0 {
					continue // Through node.
				}
				parent := curNodes[node.parentIdx]
				if parent == nil || s.nodeIsNil(node, buf.values) {
					curNodes[i] = nil
					continue
				}
				slot = &parent.children[node.childSlot]
			}

			var (
				pk   any
				obj  attrs.Definer
				defs attrs.Definitions
				err  error
			)
			if node.pkColIdx >= 0 && buf.values[node.pkColIdx] != nil {
				pk = rowKey(buf.values[node.pkColIdx])
			} else if node.relType == attrs.RelManyToOne || node.relType == attrs.RelOneToOne {
				pk = 0
			} else if i != 0 && len(node.cols) == 0 {
				pk = rowIdx + 1
			} else {
				obj = node.newObject[attrs.Definer](actorCtx)
				defs, err = s.applyNode(scanCtx, node, obj, &buf)
				if err != nil {
					return err
				}
				var keyTarget any = obj
				if defs != nil {
					keyTarget = defs
				}
				pk, err = GetUniqueKey(scanCtx, keyTarget)
				if err != nil {
					if i == 0 {
						return errors.Wrapf(err, "failed to get unique key for %T, but has multi relations", obj)
					}
					pk = rowIdx + 1
				}
			}

			rn, ok := slot.get(pk)
			if !ok {
				if obj == nil {
					obj = node.newObject[attrs.Definer](actorCtx)
					defs, err = s.applyNode(scanCtx, node, obj, &buf)
					if err != nil {
						return err
					}
				}

				rn = &rowNode{
					pk:       pk,
					obj:      obj,
					defs:     defs,
					children: make([]orderedMap[*rowNode], len(node.children)),
				}
				if i != 0 && node.throughIdx >= 0 {
					rn.through, rn.throughDefs, err = s.applyThrough(actorCtx, scanCtx, &buf, node.throughIdx, obj)
					if err != nil {
						return err
					}
				}
				slot.set(pk, rn)
			}
			curNodes[i] = rn
		}

		rowIdx++
	}

	if err := r.Err(); err != nil {
		return err
	}

	for _, root := range roots.entries {
		if err := s.hydrateNode(actorCtx, scanCtx, 0, root, runAfterQuery); err != nil {
			return err
		}
		if err := emit(root.obj.(M), root.pk); err != nil {
			return err
		}
	}

	return nil
}

func hydratePreloads(actorCtx, scanCtx context.Context, rn *rowNode, runAfterQuery bool) error {
	for i := range rn.preloads {
		prel := &rn.preloads[i]
		entries := prel.objects.entries
		if len(entries) == 0 {
			continue
		}
		rels := make([]Relation, len(entries))
		for j, child := range entries {
			if len(child.preloads) > 0 {
				if err := hydratePreloads(actorCtx, scanCtx, child, runAfterQuery); err != nil {
					return err
				}
			}
			if child.through != nil {
				if def, ok := child.obj.(ThroughModelSetter); ok {
					def.SetThroughModel(child.through)
				}
			}
			if runAfterQuery {
				if child.through != nil {
					if err := runAfterQueryWithFlags(actorCtx, scanCtx, prel.throughHasAfterQuery, prel.throughDefineOnAfterQuery, child.through, child.throughDefs); err != nil {
						return err
					}
				}
				if err := runAfterQueryWithFlags(actorCtx, scanCtx, prel.hasAfterQuery, prel.defineOnAfterQuery, child.obj, child.defs); err != nil {
					return err
				}
			}
			rels[j] = child
		}
		if err := setRelatedObjects(scanCtx, prel.name, prel.relTyp, rn.obj, rn.defs, rels); err != nil {
			return err
		}
	}
	return nil
}

func (s *Scanner[T]) hydrateNode(actorCtx, scanCtx context.Context, nodeIdx int, rn *rowNode, runAfterQuery bool) error {
	node := &s.nodes[nodeIdx]
	for slotIdx, childNodeIdx := range node.children {
		entries := rn.children[slotIdx].entries
		if len(entries) == 0 {
			continue
		}

		childNode := &s.nodes[childNodeIdx]
		rels := make([]Relation, len(entries))
		for i, child := range entries {
			if len(childNode.children) > 0 || len(child.preloads) > 0 || runAfterQuery {
				if err := s.hydrateNode(actorCtx, scanCtx, childNodeIdx, child, runAfterQuery); err != nil {
					return err
				}
			}
			rels[i] = child
		}

		if err := setRelatedObjects(scanCtx, childNode.relName, childNode.relType, rn.obj, rn.defs, rels); err != nil {
			return err
		}
	}

	if len(rn.preloads) > 0 {
		if err := hydratePreloads(actorCtx, scanCtx, rn, runAfterQuery); err != nil {
			return err
		}
	}

	if runAfterQuery {
		if node.throughIdx >= 0 && rn.through != nil {
			if err := runNodeAfterQuery(actorCtx, scanCtx, &s.nodes[node.throughIdx], rn.through, rn.throughDefs); err != nil {
				return err
			}
		}
		if err := runNodeAfterQuery(actorCtx, scanCtx, node, rn.obj, rn.defs); err != nil {
			return err
		}
	}
	return nil
}

func (s *Scanner[T]) scanRow(actorCtx, scanCtx context.Context, r drivers.SQLRow, dst any) error {
	if s.hasMultiRelations {
		return errors.NotImplemented.Wrapf("Scanner[T].ScanRow: cannot scan multi-relation query from single SQLRow")
	}

	target, ok := dst.(attrs.Definer)
	if !ok {
		return errors.TypeMismatch.Wrapf("Scanner[T].ScanRow: dst must implement attrs.Definer, got %T", dst)
	}
	if rv := reflect.ValueOf(target); rv.Kind() == reflect.Ptr && rv.IsNil() {
		return errors.TypeMismatch.Wrapf("Scanner[T].ScanRow: dst %T must not be nil", dst)
	}

	if len(s.nodes) == 1 {
		dest, direct, scratch := s.flatDestinations()
		base := efaceData(target)
		for i := range direct {
			direct[i].bind(base)
		}
		if err := r.Scan(dest...); err != nil {
			return err
		}
		if _, err := s.applyFlatFields(scanCtx, target, scratch); err != nil {
			return err
		}
		return r.Err()
	}

	buf := s.joinDestinations()
	if err := r.Scan(buf.dest...); err != nil {
		return err
	}
	objects := make([]attrs.Definer, len(s.nodes))
	definitions := make([]attrs.Definitions, len(s.nodes))
	if err := s.applyJoin(actorCtx, scanCtx, &buf, objects, definitions, target, false); err != nil {
		return err
	}
	return r.Err()
}

// Joined rows must be checked for NULL relations and duplicate keys before
// binding columns to objects. Reuse these buffers for the entire result set.
type joinBuffer struct {
	dest   []any
	values []any
	direct *directDest
}

func (s *Scanner[T]) joinDestinations() joinBuffer {
	buf := joinBuffer{
		dest:   make([]any, len(s.cols)),
		values: make([]any, len(s.cols)),
	}
	for i := range s.cols {
		buf.dest[i] = &buf.values[i]
		if buf.direct == nil && s.cols[i].direct != nil {
			buf.direct = new(directDest)
		}
	}
	return buf
}

func (s *Scanner[T]) applyNode(ctx context.Context, node *objectNode, obj attrs.Definer, buf *joinBuffer) (attrs.Definitions, error) {
	var defs attrs.Definitions
	if node.needsDefine {
		defs = attrs.Define(ctx, obj)
	}
	base := efaceData(obj)
	for _, idx := range node.cols {
		var err error
		if template := s.cols[idx].direct; template != nil {
			// Joined fields are applied sequentially, so one destination suffices.
			*buf.direct = *template
			buf.direct.bind(base)
			err = buf.direct.Scan(buf.values[idx])
		} else {
			err = s.cols[idx].scanField(obj, defs, buf.values[idx])
		}
		if err != nil {
			return nil, errors.ValueError.WithCause(err)
		}
	}
	return defs, nil
}

func (s *Scanner[T]) applyThrough(actorCtx, scanCtx context.Context, buf *joinBuffer, idx int, obj attrs.Definer) (attrs.Definer, attrs.Definitions, error) {
	node := &s.nodes[idx]
	if s.nodeIsNil(node, buf.values) {
		return nil, nil, nil
	}
	through := node.newObject[attrs.Definer](actorCtx)
	defs, err := s.applyNode(scanCtx, node, through, buf)
	if err != nil {
		return nil, nil, err
	}
	if setter, ok := obj.(ThroughModelSetter); ok {
		setter.SetThroughModel(through)
	}
	return through, defs, nil
}

func (s *Scanner[T]) nodeIsNil(node *objectNode, scratch []any) bool {
	if len(node.cols) > 0 {
		for _, colIdx := range node.cols {
			if scratch[colIdx] != nil {
				return false
			}
		}
		return true
	}
	for _, childIdx := range node.children {
		if !s.nodeIsNil(&s.nodes[childIdx], scratch) {
			return false
		}
	}
	return true
}

func rowKey(val any) any {
	if b, ok := val.([]byte); ok {
		return string(b)
	}
	return val
}
