package benchmarks_test

import (
	"context"
	"testing"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
)

var (
	fastSchemaAuthorSchema = &fattrs.Schema[*FastAttrsSchemaBenchmarkAuthor]{
		TableName: "author_bench",
		Make: func(s *fattrs.Setup[*FastAttrsSchemaBenchmarkAuthor], m *FastAttrsSchemaBenchmarkAuthor) {
			s.Field(&m.ID, fattrs.Config[*FastAttrsSchemaBenchmarkAuthor, int]{
				Primary: true,
				Default: 0,
			})
			s.Field(&m.Name)
			s.Field(&m.Books)
		},
	}

	fastSchemaBookSchema = &fattrs.Schema[*FastAttrsSchemaBenchmarkBook]{
		TableName: "book_bench",
		Make: func(s *fattrs.Setup[*FastAttrsSchemaBenchmarkBook], m *FastAttrsSchemaBenchmarkBook) {
			s.Field(&m.ID, fattrs.Config[*FastAttrsSchemaBenchmarkBook, uint64]{
				Primary: true,
				Default: uint64(0),
			})
			s.Field(&m.Title)
			s.Field(&m.Author, fattrs.Config[*FastAttrsSchemaBenchmarkBook, *FastAttrsSchemaBenchmarkAuthor]{
				Column:        "author_id",
				RelForeignKey: attrs.Relate(&FastAttrsSchemaBenchmarkAuthor{}, "", nil),
				Attributes: map[string]interface{}{
					attrs.AttrReverseAliasKey: "Books",
				},
				Default: fattrs.NULL{},
			})
		},
	}
)

type FastAttrsSchemaBenchmarkAuthor struct {
	ID    int
	Name  string
	Books *queries.RelRevFK[attrs.Definer]
}

func (a *FastAttrsSchemaBenchmarkAuthor) FieldDefs(ctx context.Context) attrs.Definitions {
	return fastSchemaAuthorSchema.Bind(ctx, a)
}

type FastAttrsSchemaBenchmarkBook struct {
	ID     uint64
	Title  string
	Author *FastAttrsSchemaBenchmarkAuthor
}

func (b *FastAttrsSchemaBenchmarkBook) FieldDefs(ctx context.Context) attrs.Definitions {
	return fastSchemaBookSchema.Bind(ctx, b)
}

func BenchmarkFastAttrsSchemaQuerySetForeignKeys__NoPreload__Authors(b *testing.B) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		var rows, err = queries.
			GetQuerySet(&FastAttrsSchemaBenchmarkAuthor{}).
			WithContext(ctx).
			Select("*").
			Limit(COUNT * 2).
			All()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if len(rows) != COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, len(rows))
		}
	}
}

func BenchmarkFastAttrsSchemaQuerySetForeignKeys__NoPreload__Books(b *testing.B) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		var rows, err = queries.
			GetQuerySet(&FastAttrsSchemaBenchmarkBook{}).
			WithContext(ctx).
			Select("*").
			Limit(TOTAL_BOOKS * 2).
			All()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if len(rows) != TOTAL_BOOKS {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", TOTAL_BOOKS, len(rows))
		}
	}
}

func BenchmarkFastAttrsSchemaQuerySetForeignKeys__Select__OneToX(b *testing.B) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		var rows, err = queries.
			GetQuerySet(&FastAttrsSchemaBenchmarkAuthor{}).
			WithContext(ctx).
			Select("*", "Books.*").
			Limit(TOTAL_COUNT * 2).
			All()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if len(rows) != COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, len(rows))
		}
		if relLen := len(rows[0].Object.Books.AsList()); relLen != BOOKS_PER_AUTHOR {
			b.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", BOOKS_PER_AUTHOR, relLen)
		}
	}
}

func BenchmarkFastAttrsSchemaQuerySetForeignKeys__Select__OneToOne(b *testing.B) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		var rows, err = queries.
			GetQuerySet(&FastAttrsSchemaBenchmarkBook{}).
			WithContext(ctx).
			Select("*", "Author.*").
			Limit(TOTAL_BOOKS * 2).
			All()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if len(rows) != TOTAL_BOOKS || rows[0].Object.Author == nil {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", TOTAL_BOOKS, len(rows))
		}
	}
}

func BenchmarkFastAttrsSchemaQuerySetForeignKeys__Select__OneToX__InitInLoop(b *testing.B) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		var rows, err = queries.
			GetQuerySet(&FastAttrsSchemaBenchmarkAuthor{}).
			WithContext(ctx).
			Select("*", "Books.*").
			Limit(TOTAL_COUNT * 2).
			All()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if len(rows) != COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, len(rows))
		}
		if relLen := len(rows[0].Object.Books.AsList()); relLen != BOOKS_PER_AUTHOR {
			b.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", BOOKS_PER_AUTHOR, relLen)
		}
	}
}

func BenchmarkFastAttrsSchemaQuerySetForeignKeys__Select__OneToOne__InitInLoop(b *testing.B) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		var rows, err = queries.
			GetQuerySet(&FastAttrsSchemaBenchmarkBook{}).
			WithContext(ctx).
			Select("*", "Author.*").
			Limit(TOTAL_BOOKS * 2).
			All()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if len(rows) != TOTAL_BOOKS || rows[0].Object.Author == nil {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", TOTAL_BOOKS, len(rows))
		}
	}
}

func BenchmarkFastAttrsSchemaQuerySetForeignKeys__Preload__OneToX(b *testing.B) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		var rows, err = queries.
			GetQuerySet(&FastAttrsSchemaBenchmarkAuthor{}).
			WithContext(ctx).
			Select("*").
			Preload("Books").
			Limit(COUNT * 2).
			All()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if len(rows) != COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, len(rows))
		}
		if relLen := len(rows[0].Object.Books.AsList()); relLen != BOOKS_PER_AUTHOR {
			b.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", BOOKS_PER_AUTHOR, relLen)
		}
	}
}

func BenchmarkFastAttrsSchemaQuerySetForeignKeys__Preload__OneToOne(b *testing.B) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		var rows, err = queries.
			GetQuerySet(&FastAttrsSchemaBenchmarkBook{}).
			WithContext(ctx).
			Select("*").
			Preload("Author").
			Limit(TOTAL_BOOKS * 2).
			All()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if len(rows) != TOTAL_BOOKS || rows[0].Object.Author == nil {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", TOTAL_BOOKS, len(rows))
		}
	}
}

func TestFastAttrsSchemaQuerySetForeignKeys__NoPreload__Authors(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkAuthor{}).
		WithContext(drivers.SetLogSQLContext(t.Context(), false)).
		Select("*").
		Limit(COUNT * 2)

	var rowLen, _, err = qs.IterAll()
	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}
	if rowLen != COUNT {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, rowLen)
	}
}

func TestFastAttrsSchemaQuerySetForeignKeys__NoPreload__Books(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkBook{}).
		WithContext(drivers.SetLogSQLContext(t.Context(), false)).
		Select("*").
		Limit(TOTAL_COUNT * 4)

	var count, _, err = qs.IterAll()
	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}
	if count != TOTAL_BOOKS {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", TOTAL_BOOKS, count)
	}
}

func TestFastAttrsSchemaQuerySetForeignKeys__Select__OneToX(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkAuthor{}).
		WithContext(drivers.SetLogSQLContext(t.Context(), false)).
		Select("*", "Books.*").
		Limit(TOTAL_COUNT * 2)

	var rowLen, rows, err = qs.IterAll()
	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}
	if rowLen != COUNT {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, rowLen)
	}

	for row, err := range rows {
		if err != nil {
			t.Fatalf("error while querying objects: %v", err)
		}
		if relLen := len(row.Object.Books.AsList()); relLen != BOOKS_PER_AUTHOR {
			t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", BOOKS_PER_AUTHOR, relLen)
		}
	}
}

func TestFastAttrsSchemaQuerySetForeignKeys__Select__OneToOne(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkBook{}).
		WithContext(drivers.SetLogSQLContext(t.Context(), false)).
		Select("*", "Author.*").
		Limit(TOTAL_BOOKS * 2)

	var rows, err = qs.All()
	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}
	if len(rows) != TOTAL_BOOKS {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", TOTAL_BOOKS, len(rows))
	}
	for _, row := range rows {
		if row.Object.Author == nil {
			t.Fatalf("query returned nil related row")
		}
	}
}

func TestFastAttrsSchemaQuerySetForeignKeys__Preload__OneToX(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkAuthor{}).
		WithContext(drivers.SetLogSQLContext(t.Context(), false)).
		Select("*").
		Preload("Books").
		Limit(TOTAL_COUNT * 2)

	var rowLen, rows, err = qs.IterAll()
	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}
	if rowLen != COUNT {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, rowLen)
	}

	for row, err := range rows {
		if err != nil {
			t.Fatalf("error while querying objects: %v", err)
		}
		if relLen := len(row.Object.Books.AsList()); relLen != BOOKS_PER_AUTHOR {
			t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", BOOKS_PER_AUTHOR, relLen)
		}
	}
}

func TestFastAttrsSchemaQuerySetForeignKeys__Preload__OneToOne(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkBook{}).
		WithContext(drivers.SetLogSQLContext(t.Context(), false)).
		Select("*").
		Preload("Author").
		Limit(TOTAL_BOOKS * 2)

	var rows, err = qs.All()
	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}
	if len(rows) != TOTAL_BOOKS {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", TOTAL_BOOKS, len(rows))
	}
	for _, row := range rows {
		if row.Object.Author == nil || row.Object.Author.Name == "" {
			t.Fatalf("query returned nil or unloaded related row")
		}
	}
}
