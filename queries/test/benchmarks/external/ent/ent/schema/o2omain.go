package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

type O2OMain struct {
	ent.Schema
}

func (O2OMain) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "o2o_nt_main_bench"}}
}

func (O2OMain) Fields() []ent.Field {
	return []ent.Field{
		field.Uint64("id").StorageKey("id"),
		field.String("title"),
		field.Uint64("target_id"),
	}
}

func (O2OMain) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("target", O2OTarget.Type).
			Ref("main").
			Field("target_id").
			Unique().
			Required(),
	}
}
