package benchmarks_test

import (
	"context"
	"fmt"
	"testing"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
)

var (
	fast_fldCnfRelAuthorNoModel = attrs.Config{
		Column:        "author_id",
		RelForeignKey: attrs.Relate(&FastAttrsNoModelBenchmarkAuthor{}, "", nil),
		Attributes: map[string]interface{}{
			attrs.AttrReverseAliasKey: "Books",
		},
	}
)

type FastAttrsNoModelBenchmarkAuthor struct {
	ID    int
	Name  string
	Books *queries.RelRevFK[attrs.Definer]
}

func (a *FastAttrsNoModelBenchmarkAuthor) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*FastAttrsNoModelBenchmarkAuthor, attrs.Field](ctx, a,
		fattrs.NewField(a, "ID", func() fattrs.FieldConfig[*FastAttrsNoModelBenchmarkAuthor] {
			return fattrs.FieldConfig[*FastAttrsNoModelBenchmarkAuthor]{
				Config:   *fast_fldCnfPrimary,
				GetValue: func(obj *FastAttrsNoModelBenchmarkAuthor) interface{} { return obj.ID },
				SetValue: func(obj *FastAttrsNoModelBenchmarkAuthor, value any) error {
					switch v := value.(type) {
					case uint64:
						obj.ID = int(v)
					case int64:
						obj.ID = int(v)
					case int:
						obj.ID = int(v)
					default:
						return fmt.Errorf("invalid ID type %T: %v", value, value)
					}
					return nil
				},
				Default: uint64(0),
			}
		}),
		fattrs.NewField(a, "Name", func() fattrs.FieldConfig[*FastAttrsNoModelBenchmarkAuthor] {
			return fattrs.FieldConfig[*FastAttrsNoModelBenchmarkAuthor]{
				Config:   attrs.Config{},
				GetValue: func(obj *FastAttrsNoModelBenchmarkAuthor) interface{} { return obj.Name },
				SetValue: func(obj *FastAttrsNoModelBenchmarkAuthor, value any) error {
					switch v := value.(type) {
					case string:
						obj.Name = v
					case []byte:
						obj.Name = string(v)
					default:
						return fmt.Errorf("invalid Name type %T: %v", value, value)
					}
					return nil
				},
				Default: "",
			}
		}),
		fattrs.Field(a, "Books", &a.Books, func() fattrs.PtrFieldConfig[*FastAttrsNoModelBenchmarkAuthor, *queries.RelRevFK[attrs.Definer]] {
			return fattrs.PtrFieldConfig[*FastAttrsNoModelBenchmarkAuthor, *queries.RelRevFK[attrs.Definer]]{}
		}),
	).WithTableName("author_bench")
}

type FastAttrsNoModelBenchmarkBook struct {
	ID     uint64
	Title  string
	Author *FastAttrsNoModelBenchmarkAuthor
}

func (b *FastAttrsNoModelBenchmarkBook) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*FastAttrsNoModelBenchmarkBook, attrs.Field](ctx, b,
		fattrs.NewField(b, "ID", func() fattrs.FieldConfig[*FastAttrsNoModelBenchmarkBook] {
			return fattrs.FieldConfig[*FastAttrsNoModelBenchmarkBook]{
				Config:   *fast_fldCnfPrimary,
				GetValue: func(obj *FastAttrsNoModelBenchmarkBook) interface{} { return obj.ID },
				SetValue: func(obj *FastAttrsNoModelBenchmarkBook, value any) error {
					switch v := value.(type) {
					case uint64:
						obj.ID = v
					case int64:
						obj.ID = uint64(v)
					case int:
						obj.ID = uint64(v)
					default:
						return fmt.Errorf("invalid ID type %T: %v", value, value)
					}
					return nil
				},
				Default: uint64(0),
			}
		}),
		fattrs.NewField(b, "Title", func() fattrs.FieldConfig[*FastAttrsNoModelBenchmarkBook] {
			return fattrs.FieldConfig[*FastAttrsNoModelBenchmarkBook]{
				Config:   attrs.Config{},
				GetValue: func(obj *FastAttrsNoModelBenchmarkBook) interface{} { return obj.Title },
				SetValue: func(obj *FastAttrsNoModelBenchmarkBook, value any) error {
					switch v := value.(type) {
					case string:
						obj.Title = v
					case []byte:
						obj.Title = string(v)
					default:
						return fmt.Errorf("invalid Title type %T: %v", value, value)
					}
					return nil
				},
				Default: "",
			}
		}),
		fattrs.NewField(b, "Author", func() fattrs.FieldConfig[*FastAttrsNoModelBenchmarkBook] {
			return fattrs.FieldConfig[*FastAttrsNoModelBenchmarkBook]{
				Config: fast_fldCnfRelAuthorNoModel,
				GetValue: func(obj *FastAttrsNoModelBenchmarkBook) interface{} {
					return obj.Author
				},
				SetValue: func(obj *FastAttrsNoModelBenchmarkBook, value any) error {
					switch v := value.(type) {
					case int64:
						obj.Author = &FastAttrsNoModelBenchmarkAuthor{
							ID: int(v),
						}
					case *FastAttrsNoModelBenchmarkAuthor:
						obj.Author = v
					default:
						return errors.TypeMismatch.Wrapf(
							"%T does not match expected author type",
							value,
						)
					}
					return nil
				},
				Default: fattrs.NULL{},
			}
		}),
	).WithTableName("book_bench")
}

func BenchmarkFastAttrsNoModelQuerySetForeignKeys__NoPreload__Authors(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkAuthor{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Limit(COUNT * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var rowLen, _, err = qs.IterAll()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if rowLen != COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, rowLen)
		}
	}
}

func BenchmarkFastAttrsNoModelQuerySetForeignKeys__NoPreload__Books(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkBook{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Limit(TOTAL_COUNT * 4)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var count, _, err = qs.IterAll()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if count != TOTAL_BOOKS {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", TOTAL_BOOKS, count)
		}
	}
}

func BenchmarkFastAttrsNoModelQuerySetForeignKeys__Select__OneToX(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkAuthor{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*", "Books.*").
		Limit(TOTAL_COUNT * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var rowLen, rows, err = qs.IterAll()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if rowLen != COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, rowLen)
		}

		var chk *FastAttrsNoModelBenchmarkAuthor
		for row, err := range rows {
			if err != nil {
				b.Fatalf("error while querying objects: %v", err)
			}
			chk = row.Object
			break
		}

		relLen := len(chk.Books.AsList())
		if relLen != BOOKS_PER_AUTHOR {
			b.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", BOOKS_PER_AUTHOR, relLen)
		}
	}
}

func BenchmarkFastAttrsNoModelQuerySetForeignKeys__Select__OneToOne(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkBook{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*", "Author.*").
		Limit(TOTAL_BOOKS * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var rows, err = qs.All()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if len(rows) != TOTAL_BOOKS {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", TOTAL_BOOKS, len(rows))
		}
	}
}

func BenchmarkFastAttrsNoModelQuerySetForeignKeys__Select__OneToX__InitInLoop(b *testing.B) {
	for b.Loop() {
		var qs = queries.
			GetQuerySet(&FastAttrsNoModelBenchmarkAuthor{}).
			WithContext(drivers.SetLogSQLContext(context.Background(), false)).
			Select("*", "Books.*").
			Limit(TOTAL_COUNT * 2)

		var rowLen, rows, err = qs.IterAll()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if rowLen != COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, rowLen)
		}

		var chk *FastAttrsNoModelBenchmarkAuthor
		for row, err := range rows {
			if err != nil {
				b.Fatalf("error while querying objects: %v", err)
			}
			chk = row.Object
			break
		}

		relLen := len(chk.Books.AsList())
		if relLen != BOOKS_PER_AUTHOR {
			b.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", BOOKS_PER_AUTHOR, relLen)
		}
	}
}

func BenchmarkFastAttrsNoModelQuerySetForeignKeys__Select__OneToOne__InitInLoop(b *testing.B) {
	for b.Loop() {
		var qs = queries.
			GetQuerySet(&FastAttrsNoModelBenchmarkBook{}).
			WithContext(drivers.SetLogSQLContext(context.Background(), false)).
			Select("*", "Author.*").
			Limit(TOTAL_BOOKS * 2)

		var rows, err = qs.All()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if len(rows) != TOTAL_BOOKS {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", TOTAL_BOOKS, len(rows))
		}
	}
}

func BenchmarkFastAttrsNoModelQuerySetForeignKeys__Preload__OneToX(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkAuthor{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Preload("Books").
		Limit(TOTAL_COUNT * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var rowLen, rows, err = qs.IterAll()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if rowLen != COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, rowLen)
		}

		var chk *FastAttrsNoModelBenchmarkAuthor
		for row, err := range rows {
			if err != nil {
				b.Fatalf("error while querying objects: %v", err)
			}
			chk = row.Object
			break
		}

		relLen := len(chk.Books.AsList())
		if relLen != BOOKS_PER_AUTHOR {
			b.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", BOOKS_PER_AUTHOR, relLen)
		}
	}
}

func BenchmarkFastAttrsNoModelQuerySetForeignKeys__Preload__OneToOne(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkBook{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		SelectRelated("Author").
		Limit(TOTAL_BOOKS * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var rows, err = qs.All()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if len(rows) != TOTAL_BOOKS {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", TOTAL_BOOKS, len(rows))
		}
	}
}

func TestFastAttrsNoModelQuerySetForeignKeys__NoPreload__Authors(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkAuthor{}).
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

func TestFastAttrsNoModelQuerySetForeignKeys__NoPreload__Books(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkBook{}).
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

func TestFastAttrsNoModelQuerySetForeignKeys__Select__OneToX(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkAuthor{}).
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

		relLen := len(row.Object.Books.AsList())
		if relLen != BOOKS_PER_AUTHOR {
			t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", BOOKS_PER_AUTHOR, relLen)
		}
	}
}

func TestFastAttrsNoModelQuerySetForeignKeys__Select__OneToOne(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkBook{}).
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

func TestFastAttrsNoModelQuerySetForeignKeys__Preload__OneToX(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkAuthor{}).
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

		relLen := len(row.Object.Books.AsList())
		if relLen != BOOKS_PER_AUTHOR {
			t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", BOOKS_PER_AUTHOR, relLen)
		}
	}
}

func TestFastAttrsNoModelQuerySetForeignKeys__Preload__OneToOne(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkBook{}).
		WithContext(drivers.SetLogSQLContext(t.Context(), false)).
		Select("*").
		SelectRelated("Author").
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
