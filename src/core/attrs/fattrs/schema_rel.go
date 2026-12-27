package fattrs

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"unsafe"

	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/versatile/bitcheck"
)

// AnySchema is the non-generic view of a *Schema[MODEL] used for heterogeneous
// schema-to-schema relation graphs and walking.
type AnySchema interface {
	Table() string
	ModelType() reflect.Type
	ProtoObject() attrs.Definer
	NewInstanceAny() attrs.Definer
	BindAny(ctx context.Context, obj attrs.Definer) attrs.Definitions
	Relation(name string) (*SchemaRelation, bool)
	Relations() []*SchemaRelation
	Walk(path []string) ([]*SchemaRelation, error)
}

// SchemaThrough describes the join/through schema linking two schemas in a M2M or O2O relation.
type SchemaThrough struct {
	Schema      AnySchema
	SourceField string
	TargetField string
}

// SchemaRelation describes a direct forward or reverse link between two Schemas.
type SchemaRelation struct {
	Type            attrs.RelationType
	IsReverse       bool
	Name            string
	Source          AnySchema
	SourceFieldName string
	Target          AnySchema
	TargetFieldName string
	Through         *SchemaThrough
}

// schemaRelStore holds forward and reverse SchemaRelations per *Schema[M]
// without adding fields to Schema[M] / schema[M].
var schemaRelStore = struct {
	mu   sync.RWMutex
	rels map[AnySchema]map[string]*SchemaRelation
}{
	rels: make(map[AnySchema]map[string]*SchemaRelation),
}

func registerSchemaRelation(owner AnySchema, rel *SchemaRelation) {
	schemaRelStore.mu.Lock()
	defer schemaRelStore.mu.Unlock()

	m, ok := schemaRelStore.rels[owner]
	if !ok {
		m = make(map[string]*SchemaRelation)
		schemaRelStore.rels[owner] = m
	}
	// Forward relations take precedence over reverse relations with the same name.
	if existing, exists := m[rel.Name]; exists && !existing.IsReverse && rel.IsReverse {
		return
	}
	m[rel.Name] = rel
}

func (s *Schema[M]) Table() string {
	return s.boundSchema().tableName
}

func (s *Schema[M]) ModelType() reflect.Type {
	return reflect.TypeFor[M]()
}

// ProtoObject returns the prototype model instance without triggering boundSchema(),
// keeping mutually recursive schema definitions free of initialization cycles.
func (s *Schema[M]) ProtoObject() attrs.Definer {
	if any(s.Object) != nil && !reflect.ValueOf(s.Object).IsNil() {
		return s.Object
	}
	return reflect.New(reflect.TypeFor[M]().Elem()).Interface().(M)
}

func (s *Schema[M]) newInstance() M {
	return reflect.New(reflect.TypeFor[M]().Elem()).Interface().(M)
}

func (s *Schema[M]) NewInstanceAny() attrs.Definer {
	return s.newInstance()
}

func (s *Schema[M]) BindAny(ctx context.Context, obj attrs.Definer) attrs.Definitions {
	return s.Bind(ctx, obj.(M))
}

func (s *Schema[M]) Relation(name string) (*SchemaRelation, bool) {
	// Ensure this schema's Make has run so its own forward relations are registered.
	s.boundSchema()

	schemaRelStore.mu.RLock()
	m := schemaRelStore.rels[s]
	rel, ok := m[name]
	schemaRelStore.mu.RUnlock()
	return rel, ok
}

func (s *Schema[M]) Relations() []*SchemaRelation {
	s.boundSchema()

	schemaRelStore.mu.RLock()
	m := schemaRelStore.rels[s]
	out := make([]*SchemaRelation, 0, len(m))
	for _, rel := range m {
		out = append(out, rel)
	}
	schemaRelStore.mu.RUnlock()
	return out
}

// Walk traverses a dot-split relation path directly across linked Schemas
// without calling attrs.GetModelMeta or reflect.New.
func (s *Schema[M]) Walk(path []string) ([]*SchemaRelation, error) {
	if len(path) == 0 {
		return nil, fmt.Errorf("fattrs.Schema.Walk(%T): empty path", s.ProtoObject())
	}
	chain := make([]*SchemaRelation, 0, len(path))
	var cur AnySchema = s
	for _, part := range path {
		rel, ok := cur.Relation(part)
		if !ok {
			return nil, fmt.Errorf("fattrs.Schema.Walk: relation %q not found on %s", part, cur.ModelType())
		}
		chain = append(chain, rel)
		cur = rel.Target
	}
	return chain, nil
}

// fkSchemaField extends schemaField[M, TARGET] with a direct typed pointer to *Schema[TARGET]
// so scanning a foreign-key scalar allocates TARGET and scans its primary/target key directly
// without binding ptrField or calling attrs.SetPrimaryKey.
type fkSchemaField[MODEL attrs.Definer, TARGET attrs.Definer] struct {
	*schemaField[MODEL, TARGET]
	target          *Schema[TARGET]
	targetFieldName string
	targetElemType  reflect.Type
	rel             *SchemaRelation
}

func (f *fkSchemaField[M, TARGET]) scan(m M, base unsafe.Pointer, d *schemaDefs[M], v any) error {
	if v == nil {
		return nil
	}
	if bitcheck.Is(f.flags, flagHasStructFld) {
		ptr := (*TARGET)(unsafe.Add(base, f.offset))
		if val, ok := v.(TARGET); ok {
			*ptr = val
			return nil
		}
		if f.opts.isNil(ptr) {
			if f.opts.newValue != nil {
				*ptr = f.opts.newValue()
			} else {
				*ptr = reflect.New(f.targetElemType).Interface().(TARGET)
			}
		}
		targetSchem := f.target.boundSchema()
		targetIdx := targetSchem.primaryIdx
		if f.targetFieldName != "" {
			if idx, ok := targetSchem.idx[f.targetFieldName]; ok {
				targetIdx = idx
			} else {
				targetIdx = -1
			}
		}
		if targetIdx >= 0 {
			return targetSchem.scan(*ptr, efaceData(*ptr), targetIdx, v, nil)
		}
	}
	return f.schemaField.scan(m, base, d, v)
}

func reverseAliasFor[M attrs.Definer, V any](sourceType reflect.Type, relType attrs.RelationType, c PtrFieldConfig[M, V]) string {
	if c.Attributes != nil {
		if alias, ok := c.Attributes[attrs.AttrReverseAliasKey].(string); ok && alias != "" {
			return alias
		}
	}
	name := sourceType.Elem().Name()
	switch relType {
	case attrs.RelOneToMany, attrs.RelManyToMany:
		return name + "Set"
	default:
		return name
	}
}

func reverseRelType(fwd attrs.RelationType) attrs.RelationType {
	switch fwd {
	case attrs.RelManyToOne:
		return attrs.RelOneToMany
	case attrs.RelOneToMany:
		return attrs.RelManyToOne
	case attrs.RelOneToOne:
		return attrs.RelOneToOne
	case attrs.RelManyToMany:
		return attrs.RelManyToMany
	default:
		return attrs.RelNone
	}
}

func registerForwardAndReverse[M attrs.Definer, V any](
	s *schema[M],
	fieldName string,
	relType attrs.RelationType,
	target AnySchema,
	targetFieldName string,
	through *SchemaThrough,
	c PtrFieldConfig[M, V],
) *SchemaRelation {
	fwd := &SchemaRelation{
		Type:            relType,
		IsReverse:       false,
		Name:            fieldName,
		Source:          s.schema,
		SourceFieldName: fieldName,
		Target:          target,
		TargetFieldName: targetFieldName,
		Through:         through,
	}
	registerSchemaRelation(s.schema, fwd)

	revType := reverseRelType(relType)
	revName := reverseAliasFor(reflect.TypeFor[M](), revType, c)
	var revThrough *SchemaThrough
	if through != nil {
		revThrough = &SchemaThrough{
			Schema:      through.Schema,
			SourceField: through.TargetField,
			TargetField: through.SourceField,
		}
	}
	rev := &SchemaRelation{
		Type:            revType,
		IsReverse:       true,
		Name:            revName,
		Source:          target,
		SourceFieldName: targetFieldName,
		Target:          s.schema,
		TargetFieldName: fieldName,
		Through:         revThrough,
	}
	registerSchemaRelation(target, rev)

	return fwd
}

func (s *schema[M]) addTypedRelationField[TARGET attrs.Definer](
	ptr *TARGET,
	target *Schema[TARGET],
	relType attrs.RelationType,
	targetFieldName string,
	conf ...PtrFieldConfig[M, TARGET],
) {
	var c PtrFieldConfig[M, TARGET]
	if len(conf) > 0 {
		c = conf[0]
	}

	switch relType {
	case attrs.RelManyToOne:
		if c.RelForeignKey == nil {
			c.RelForeignKey = attrs.Relate(target.ProtoObject(), targetFieldName, nil)
		}
	case attrs.RelOneToOne:
		if c.RelOneToOne == nil {
			c.RelOneToOne = attrs.Relate(target.ProtoObject(), targetFieldName, nil)
		}
	}

	var sf, err = attrs.DefaultFieldRegistry.Field(s.obj, ptr)
	if err != nil {
		panic(fmt.Errorf("fattrs.Schema relation field: %w", err))
	}

	var name = sf.Name
	if c.NameOverride == "" {
		c.NameOverride = name
	}

	proto := &ptrField[M, TARGET]{
		obj:     s.obj,
		val:     ptr,
		pending: &pendingFieldConf[M, TARGET]{fieldName: name},
	}

	opts := ptrFieldConfigToOptions(proto, c)
	opts.sfld = &sf
	proto.opts = opts
	proto.pending = nil

	rel := registerForwardAndReverse(s, name, relType, target, targetFieldName, nil, c)

	schemIdx := len(s.fields)
	s.fields = append(s.fields, &fkSchemaField[M, TARGET]{
		schemaField:     newSchemaField(opts, proto, s),
		target:          target,
		targetFieldName: targetFieldName,
		targetElemType:  reflect.TypeFor[TARGET]().Elem(),
		rel:             rel,
	})
	s.idx[name] = schemIdx

	if opts.IsPrimary() && s.primaryIdx < 0 {
		s.primaryIdx = schemIdx
	}
}

// ForeignKey registers a typed many-to-one field pointing directly to target's *Schema[TARGET],
// automatically linking the forward relation on this schema and the reverse one-to-many relation on target.
func (s *schema[M]) ForeignKey[TARGET attrs.Definer](
	ptr *TARGET,
	target *Schema[TARGET],
	conf ...PtrFieldConfig[M, TARGET],
) {
	s.addTypedRelationField(ptr, target, attrs.RelManyToOne, "", conf...)
}

// OneToOne registers a typed one-to-one field pointing directly to target's *Schema[TARGET],
// automatically linking the forward and reverse one-to-one relations between the two schemas.
func (s *schema[M]) OneToOne[TARGET attrs.Definer](
	ptr *TARGET,
	target *Schema[TARGET],
	conf ...PtrFieldConfig[M, TARGET],
) {
	s.addTypedRelationField(ptr, target, attrs.RelOneToOne, "", conf...)
}

// ManyToMany registers a many-to-many field pointing directly to target's *Schema[TARGET]
// through *Schema[THROUGH], automatically linking both forward and reverse M2M relations.
func (s *schema[M]) ManyToMany[VALUE any, TARGET, THROUGH attrs.Definer](
	ptr *VALUE,
	target *Schema[TARGET],
	through *Schema[THROUGH],
	sourceField, targetField string,
	conf ...PtrFieldConfig[M, VALUE],
) {
	var c PtrFieldConfig[M, VALUE]
	if len(conf) > 0 {
		c = conf[0]
	}

	if c.RelManyToMany == nil {
		c.RelManyToMany = attrs.Relate(
			target.ProtoObject(),
			"",
			&attrs.ThroughModel{
				This:   through.ProtoObject(),
				Source: sourceField,
				Target: targetField,
			},
		)
	}

	var sf, err = attrs.DefaultFieldRegistry.Field(s.obj, ptr)
	if err != nil {
		panic(fmt.Errorf("fattrs.Schema.ManyToMany: %w", err))
	}

	var name = sf.Name
	if c.NameOverride == "" {
		c.NameOverride = name
	}

	registerForwardAndReverse(
		s, name, attrs.RelManyToMany, target, "",
		&SchemaThrough{
			Schema:      through,
			SourceField: sourceField,
			TargetField: targetField,
		},
		c,
	)

	s.Field(ptr, c)
}
