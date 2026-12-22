package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
)

type Book struct {
	ent.Schema
}

func (Book) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "book_bench"}}
}

func (Book) Fields() []ent.Field {
	return []ent.Field{
		field.Uint64("id").StorageKey("id"),
		field.String("title"),
		field.Uint64("author_id").Optional(),
	}
}

func (Book) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("author", Author.Type).
			Ref("books").
			Field("author_id").
			Unique(),
	}
}
