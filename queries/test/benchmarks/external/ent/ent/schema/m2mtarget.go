package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

type M2MTarget struct {
	ent.Schema
}

func (M2MTarget) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "m2m_target_bench"}}
}

func (M2MTarget) Fields() []ent.Field {
	return []ent.Field{
		field.Uint64("id").StorageKey("id"),
		field.String("name"),
	}
}

func (M2MTarget) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("sources", M2MSource.Type).
			Ref("targets"),
	}
}
