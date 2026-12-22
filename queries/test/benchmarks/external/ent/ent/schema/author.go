package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

type Author struct {
	ent.Schema
}

func (Author) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "author_bench"}}
}

func (Author) Fields() []ent.Field {
	return []ent.Field{
		field.Uint64("id").StorageKey("id"),
		field.String("name"),
	}
}

func (Author) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("books", Book.Type),
	}
}
