package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

type O2OTarget struct {
	ent.Schema
}

func (O2OTarget) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "o2o_nt_target_bench"}}
}

func (O2OTarget) Fields() []ent.Field {
	return []ent.Field{
		field.Uint64("id").StorageKey("id"),
		field.String("name"),
	}
}

func (O2OTarget) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("main", O2OMain.Type).Unique(),
	}
}
