package migrator

import (
	"context"
	"crypto/sha1"
	"encoding/json/v2"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/queries/src/expr/constraints"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/deconstruct"
	"github.com/Nigel2392/go-django/src/utils/bedmaking"
	"github.com/Nigel2392/versatile/embedders"
	"github.com/elliotchance/orderedmap/v2"
)

var _ Table = (*ModelTable)(nil)

type Changed[T any] struct {
	Old T `json:"old,omitempty"`
	New T `json:"new,omitempty"`
}

func unchanged[T any](v T) *Changed[T] {
	var t T
	return &Changed[T]{
		Old: t,
		New: v,
	}
}

func changed[T any](old, new T) *Changed[T] {
	return &Changed[T]{
		Old: old,
		New: new,
	}
}

type Index struct {
	table      *ModelTable `json:"-"`
	Identifier string      `json:"name,omitempty"`
	Type       string      `json:"type,omitempty"`
	Fields     []string    `json:"columns"`
	Unique     bool        `json:"unique,omitempty"`
	Comment    string      `json:"comment,omitempty"`
}

func (i *Index) Name() string {
	if i.Identifier != "" {
		return i.Identifier
	}
	var sb strings.Builder
	sb.WriteString(i.table.TableName())
	sb.WriteString("_idx_")
	for i, col := range i.Fields {
		if i > 0 {
			sb.WriteString("_")
		}
		sb.WriteString(col)
	}
	i.Identifier = sb.String()
	return i.Identifier
}

func (i Index) String() string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Index{Name: %s, Type: %s, Unique: %t, Columns: [", i.Name(), i.Type, i.Unique))
	for _, col := range i.Fields {
		sb.WriteString(fmt.Sprintf("%s, ", col))
	}
	sb.WriteString("], Comment: ")
	if i.Comment != "" {
		sb.WriteString(fmt.Sprintf("%q", i.Comment))
	} else {
		sb.WriteString("''")
	}
	sb.WriteString("}")
	return sb.String()
}

func (i Index) Columns() []Column {
	var cols = make([]Column, 0, len(i.Fields))
	for _, col := range i.Fields {
		var tableCol, ok = i.table.Fields.Get(col)
		if !ok {
			panic(fmt.Sprintf("column %s not found in table %s: %v", col, i.table.TableName(), i.table.Fields.Keys()))
		}

		cols = append(cols, tableCol)
	}

	return cols
}

type ModelTable struct {
	Object     attrs.Definer
	Table      string
	Desc       string
	Fields     *orderedmap.OrderedMap[string, Column]
	Index      []Index
	Constraint []constraints.Constraint
}

func (t *ModelTable) String() string {
	var sb strings.Builder
	sb.WriteString("ModelTable{\n")
	sb.WriteString(fmt.Sprintf("  Table: %s,\n", t.TableName()))
	sb.WriteString(fmt.Sprintf("  Model: %s,\n", t.ModelName()))
	sb.WriteString(fmt.Sprintf("  Comment: %s,\n", t.Comment()))
	sb.WriteString("  Fields: [\n")
	for head := t.Fields.Front(); head != nil; head = head.Next() {
		sb.WriteString(fmt.Sprintf("    %s,\n", head.Value.String()))
	}
	sb.WriteString("  ],\n")
	sb.WriteString("  Indexes: [\n")
	for _, idx := range t.Indexes() {
		sb.WriteString(fmt.Sprintf("    %s,\n", idx.String()))
	}
	sb.WriteString("  ],\n")
	sb.WriteString("}\n")
	return sb.String()
}

func uqTogetherKey(s []string) string {
	s = slices.Clone(s)
	slices.Sort(s)
	h := sha1.New()
	for _, w := range s {
		h.Write([]byte(w))
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func embeddedIndexNameFunc(t reflect.Type) []string {
	var name = t.Name()
	if name == "" {
		return nil
	}

	if strings.ToUpper(string(name[0])) != string(name[0]) {
		return nil
	}

	var parts = strings.SplitN(name, "[", 2)
	if len(parts) > 1 {
		name = parts[0]
	}

	return []string{fmt.Sprintf("%sMigratorIndex", name)}
}

var MigratorIndexEmbedders = embedders.Registry[func(attrs.Definer, *[]Index)](
	embedders.NamesFunc(embeddedIndexNameFunc),
	embedders.OnlyDirectEmbedders(true),
	embedders.Arg(false, reflect.TypeFor[attrs.Definer]()),
	embedders.Arg(false, reflect.TypeFor[*[]Index]()),
)

var MigratorConstraintEmbedders = bedmaking.Make[func(*[]constraints.Constraint) error](bedmaking.Config{
	NameFormat: "%sMigratorConstraints",
	Options: []embedders.Option{
		embedders.OnlyDirectEmbedders(true),
		embedders.EmbedValue(true, embedders.Ascend[any](1)),
		embedders.Arg(false, reflect.TypeFor[*[]constraints.Constraint]()),
	},
})

var MigratorUniqueTogetherEmbedders = bedmaking.Make[func(*[][]string) error](bedmaking.Config{
	NameFormat: "%sUniqueTogether",
	Options: []embedders.Option{
		embedders.OnlyDirectEmbedders(true),
		embedders.EmbedValue(true, embedders.Ascend[any](1)),
		embedders.Arg(false, reflect.TypeFor[*[][]string]()),
	},
})

func NewModelTable(obj attrs.Definer) *ModelTable {

	var (
		newObjV = reflect.ValueOf(attrs.NewObject[attrs.Definer](context.Background(), obj))
		object  = newObjV.Interface().(attrs.Definer)
		defs    = attrs.Define(context.Background(), object)
		fields  = defs.Fields()
	)

	var t = &ModelTable{
		Table:  defs.TableName(),
		Object: object,
		Fields: orderedmap.NewOrderedMap[string, Column](),
	}

	// Move primary fields to the front of the list
	slices.SortStableFunc(fields, func(a, b attrs.Field) int {
		if a.IsPrimary() && !b.IsPrimary() {
			return -1
		}
		if !a.IsPrimary() && b.IsPrimary() {
			return 1
		}
		return 0
	})

	var meta = attrs.GetModelMeta(obj)
	for _, field := range fields {
		if field.ColumnName() == "" {
			continue
		}

		var _, ok = meta.Reverse(field.Name())
		if ok {
			// fmt.Printf("SKIPPING REVERSE RELATION FOR %T %q\n", field.Instance(), field.Name())
			// This is a reverse relation, skip it.
			continue
		}

		var col = NewTableColumn(t, field)
		t.Fields.Set(field.Name(), col)
	}

	m := make(map[string]struct{})
	if idxDef, ok := obj.(IndexDefiner); ok {
		indexes := idxDef.DatabaseIndexes(obj)
		t.Index = make([]Index, 0, len(indexes))
		for _, idx := range indexes {
			k := uqTogetherKey(idx.Fields)
			if _, ok := m[k]; ok {
				panic(fmt.Sprintf("database index defined multiple times: %+v", idx))
			}

			m[k] = struct{}{}
			t.Index = append(t.Index, Index{
				table:      t,
				Identifier: idx.Identifier,
				Type:       idx.Type,
				Fields:     idx.Fields,
				Unique:     idx.Unique,
				Comment:    idx.Comment,
			})
		}
	}

	if cDef, ok := obj.(ConstraintDefiner); ok {
		t.Constraint = cDef.Constraints()
	}

	if err := MigratorConstraintEmbedders.Call(obj, &t.Constraint); err != nil {
		panic(fmt.Errorf("error during migrator constraint initialisation: %w", err))
	}

	for head := t.Fields.Front(); head != nil; head = head.Next() {

		if len(head.Value.Options) > 0 {
			var vals = make([]expr.Expression, 0, len(head.Value.Options))
			for _, opt := range head.Value.Options {
				vals = append(vals, expr.V(opt.Val, true))
			}

			t.Constraint = append(t.Constraint, constraints.CheckConstraint(
				fmt.Sprintf("constraint_%s_options", head.Value.Name),
				fmt.Sprintf("Value of field %q is not in options", head.Value.Name),
				expr.Q(fmt.Sprintf("%s__in", head.Value.Name), vals),
			))
		}

		//		if head.Value.MinLength > 0 {
		//			t.Constraint = append(t.Constraint, constraints.CheckConstraint(
		//				fmt.Sprintf("constraint_%s_min_length", head.Value.Column),
		//				fmt.Sprintf("Field %s must be longer than %d", head.Value.Name, head.Value.MinLength),
		//				expr.Logical(expr.LENGTH(head.Value.Name)).GTE(expr.Value(head.Value.MinLength, true)),
		//			))
		//		}
		//
		//		if head.Value.MaxLength > 0 {
		//			t.Constraint = append(t.Constraint, constraints.CheckConstraint(
		//				fmt.Sprintf("constraint_%s_max_length", head.Value.Column),
		//				fmt.Sprintf("Field %s must be shorter than %d", head.Value.Name, head.Value.MaxLength),
		//				expr.Logical(expr.LENGTH(head.Value.Name)).GTE(expr.Value(head.Value.MaxLength, true)),
		//			))
		//		}
	}

	var uqTogether [][]string
	if uqDef, ok := obj.(UniqueTogetherDefiner); ok {
		uqTogether = append(uqTogether, uqDef.UniqueTogether()...)
	}
	if err := MigratorUniqueTogetherEmbedders.Call(obj, &uqTogether); err != nil {
		panic(fmt.Errorf("error during migrator unique_together initialisation: %w", err))
	}
	for _, uq := range uqTogether {
		k := uqTogetherKey(uq)
		if _, ok := m[k]; ok {
			// literal index or earlier unique_together already defined
			continue
		}
		m[k] = struct{}{}

		t.Index = append(t.Index, Index{
			table:      t,
			Identifier: strings.Join(append(slices.Clone(uq), "unique_together_idx"), "_"),
			Fields:     uq,
			Unique:     true,
		})
	}

	err := MigratorIndexEmbedders.Call(obj, obj, &t.Index)
	if err != nil {
		panic(fmt.Errorf("error during migrator table initialisation: %w", err))
	}

	for i := range t.Index {
		if t.Index[i].table == nil {
			t.Index[i].table = t
		}
	}

	return t
}

type serializableTableColumn struct {
	Column
	DBType string `json:"db_type"`
}

type serializableModelTable struct {
	Table       string                                       `json:"table"`
	Model       *contenttypes.BaseContentType[attrs.Definer] `json:"model"`
	Fields      []serializableTableColumn                    `json:"fields"`
	Indexes     []Index                                      `json:"indexes"`
	Constraints []constraints.Constraint                     `json:"constraints"`
	Comment     string                                       `json:"comment"`
}

func (t *ModelTable) MarshalJSON() ([]byte, error) {
	var s = serializableModelTable{
		Table:       t.TableName(),
		Model:       contenttypes.NewContentType(t.Object),
		Indexes:     t.Indexes(),
		Comment:     t.Comment(),
		Constraints: t.Constraints(),
		Fields:      make([]serializableTableColumn, 0, t.Fields.Len()),
	}

	for head := t.Fields.Front(); head != nil; head = head.Next() {
		s.Fields = append(s.Fields, serializableTableColumn{
			Column: head.Value,
			DBType: head.Value.DBType().String(),
		})
	}

	return json.Marshal(s, deconstruct.Constructors.JSONOptions())
}

func (t *ModelTable) UnmarshalJSON(data []byte) error {
	var s serializableModelTable
	if err := json.Unmarshal(data, &s, deconstruct.Constructors.JSONOptions()); err != nil {
		return err
	}

	t.Table = s.Table
	t.Desc = s.Comment
	t.Object = s.Model.New()
	t.Fields = orderedmap.NewOrderedMap[string, Column]()
	t.Index = make([]Index, 0, len(s.Indexes))
	t.Constraint = s.Constraints
	for _, idx := range s.Indexes {
		idx.table = t
		t.Index = append(t.Index, idx)
	}

	var object = attrs.Setup[attrs.Definer](context.Background(), t.Object)
	var defs = attrs.Define(context.Background(), object)
	for _, col := range s.Fields {
		col.Table = t
		var f, ok = defs.Field(col.Name)
		if ok {
			col.Field = f
		}
		if dt, ok := dbtype.NewFromString(col.DBType); ok {
			col.Column.dbType = dt
		}

		if col.Field != nil && col.Column.Default.V != nil {
			if err := attrs.BindValueToModel(t.Object, col.Field, col.Column.Default.V); err != nil {
				return err
			}
		}

		t.Fields.Set(col.Name, col.Column)
	}

	return nil
}

func (t *ModelTable) ModelName() string {
	var rt = reflect.TypeOf(t.Object)
	if rt.Kind() == reflect.Ptr {
		rt = rt.Elem()
	}
	return rt.Name()
}

func (t *ModelTable) TableName() string {
	if t.Table != "" {
		return t.Table
	}

	var defs = attrs.Define(context.Background(), t.Object)
	return defs.TableName()
}

func (t *ModelTable) Model() attrs.Definer {
	return t.Object
}

func (t *ModelTable) Columns() []*Column {
	if t.Fields == nil {
		return nil
	}
	var cols = make([]*Column, 0, t.Fields.Len())
	for head := t.Fields.Front(); head != nil; head = head.Next() {
		cols = append(cols, &head.Value)
	}
	return cols
}

func (t *ModelTable) Comment() string {
	return t.Desc
}

func (t *ModelTable) Indexes() []Index {
	return t.Index
}

func (t *ModelTable) Constraints() []constraints.Constraint {
	return t.Constraint
}

func (t *ModelTable) Diff(old *ModelTable) (added, removed []Column, diffs []Changed[Column]) {
	if t == nil && old == nil {
		return nil, nil, nil
	}
	if t == nil || old == nil {
		return nil, nil, nil
	}

	for head := old.Fields.Front(); head != nil; head = head.Next() {
		var col = head.Value
		if !col.UseInDB {
			// really doesnt matter, continue
			continue
		}

		var newCol, ok = t.Fields.Get(col.Name)
		if !ok || !newCol.UseInDB {
			removed = append(removed, col)
			continue
		}
	}

	for head := t.Fields.Front(); head != nil; head = head.Next() {

		var col = head.Value
		var oldCol, ok = old.Fields.Get(col.Name)

		// only add columns that are used in db
		if (!ok || !oldCol.UseInDB) && col.UseInDB {
			added = append(added, col)
			continue
		}

		if !col.UseInDB {
			// really doesnt matter
			// continue so the below check doesnt trigger
			continue
		}

		if !col.Equals(&oldCol) {
			diffs = append(diffs, Changed[Column]{
				Old: oldCol,
				New: col,
			})
		}
	}

	return added, removed, diffs
}
