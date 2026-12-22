package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

type M2MSource struct {
	ent.Schema
}

func (M2MSource) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "m2m_source_bench"}}
}

func (M2MSource) Fields() []ent.Field {
	return []ent.Field{
		field.Uint64("id").StorageKey("id"),
		field.String("title"),
	}
}

func (M2MSource) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("targets", M2MTarget.Type).
			StorageKey(edge.Table("m2m_through_bench"), edge.Columns("source_id", "target_id")),
	}
}
