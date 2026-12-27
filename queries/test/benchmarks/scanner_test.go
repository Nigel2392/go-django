package benchmarks_test

import (
	"context"
	"testing"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

func compileScanner[T attrs.Definer](qs *queries.QuerySet[T]) *queries.Scanner[T] {
	var fields []*queries.FieldInfo[attrs.FieldDefinition]
	qs.Scope(func(q *queries.QuerySet[T], internals *queries.QuerySetInternals) *queries.QuerySet[T] {
		fields = internals.Fields
		return q
	})

	var zero T
	return queries.NewScanner(zero, fields)
}

func scanBenchmarkRows[T attrs.Definer](b *testing.B, ctx context.Context, qs *queries.QuerySet[T], scanner *queries.Scanner[T], want int) []T {
	var rows []T
	if err := scanner.ScanRows(ctx, qs.QueryAll(), &rows); err != nil {
		b.Fatalf("error while scanning objects: %v", err)
	}
	if len(rows) != want {
		b.Fatalf("wanted %d rows, got %d", want, len(rows))
	}
	return rows
}

// Keep query construction and scanner compilation inside the timed loop.
func benchmarkScanner[T attrs.Definer](b *testing.B, want int, query func(context.Context) *queries.QuerySet[T], check func(T)) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	for b.Loop() {
		qs := query(ctx)
		rows := scanBenchmarkRows(b, ctx, qs, compileScanner(qs), want)
		if check != nil {
			check(rows[0])
		}
	}
}

func benchmarkPrecompiledScanner[T attrs.Definer](b *testing.B, want int, query func(context.Context) *queries.QuerySet[T]) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	qs := query(ctx)
	scanner := compileScanner(qs)
	for b.Loop() {
		scanBenchmarkRows(b, ctx, qs, scanner, want)
	}
}

// FastAttrs schema

func schemaAuthorsQuery(ctx context.Context) *queries.QuerySet[*FastAttrsSchemaBenchmarkAuthor] {
	return queries.GetQuerySet(&FastAttrsSchemaBenchmarkAuthor{}).WithContext(ctx).
		Select("*").Limit(COUNT * 2)
}

func BenchmarkFastAttrsSchemaScannerForeignKeys__NoPreload__Authors(b *testing.B) {
	benchmarkScanner(b, COUNT, schemaAuthorsQuery, nil)
}

func BenchmarkFastAttrsSchemaScannerForeignKeys__NoPreload__Authors__Precompiled(b *testing.B) {
	benchmarkPrecompiledScanner(b, COUNT, schemaAuthorsQuery)
}

func BenchmarkFastAttrsSchemaScannerForeignKeys__NoPreload__Books(b *testing.B) {
	benchmarkScanner(b, TOTAL_BOOKS, func(ctx context.Context) *queries.QuerySet[*FastAttrsSchemaBenchmarkBook] {
		return queries.GetQuerySet(&FastAttrsSchemaBenchmarkBook{}).WithContext(ctx).
			Select("*").Limit(TOTAL_BOOKS * 2)
	}, nil)
}

func BenchmarkFastAttrsSchemaScannerForeignKeys__Select__OneToOne(b *testing.B) {
	benchmarkScanner(b, TOTAL_BOOKS, func(ctx context.Context) *queries.QuerySet[*FastAttrsSchemaBenchmarkBook] {
		return queries.GetQuerySet(&FastAttrsSchemaBenchmarkBook{}).WithContext(ctx).
			Select("*", "Author.*").Limit(TOTAL_BOOKS * 2)
	}, func(row *FastAttrsSchemaBenchmarkBook) {
		if row.Author == nil {
			b.Fatal("expected Author on first row")
		}
	})
}

func BenchmarkFastAttrsSchemaScannerForeignKeys__Select__OneToX(b *testing.B) {
	benchmarkScanner(b, COUNT, func(ctx context.Context) *queries.QuerySet[*FastAttrsSchemaBenchmarkAuthor] {
		return queries.GetQuerySet(&FastAttrsSchemaBenchmarkAuthor{}).WithContext(ctx).
			Select("*", "Books.*").Limit(TOTAL_COUNT * 2)
	}, func(row *FastAttrsSchemaBenchmarkAuthor) {
		if relLen := len(row.Books.AsList()); relLen != BOOKS_PER_AUTHOR {
			b.Fatalf("wanted %d books, got %d", BOOKS_PER_AUTHOR, relLen)
		}
	})
}

func BenchmarkFastAttrsSchemaScannerO2ONoThrough__Select(b *testing.B) {
	benchmarkScanner(b, COUNT, func(ctx context.Context) *queries.QuerySet[*FastAttrsSchemaBenchmarkO2ONoThroughMain] {
		return queries.GetQuerySet(&FastAttrsSchemaBenchmarkO2ONoThroughMain{}).WithContext(ctx).
			Select("*", "Target.*").Limit(COUNT * 2)
	}, func(row *FastAttrsSchemaBenchmarkO2ONoThroughMain) {
		if row.Target == nil {
			b.Fatal("expected Target on first row")
		}
	})
}

func BenchmarkFastAttrsSchemaScannerO2ONoThrough__Select__Reverse(b *testing.B) {
	benchmarkScanner(b, COUNT, func(ctx context.Context) *queries.QuerySet[*FastAttrsSchemaBenchmarkO2ONoThroughTarget] {
		return queries.GetQuerySet(&FastAttrsSchemaBenchmarkO2ONoThroughTarget{}).WithContext(ctx).
			Select("*", "MainReverse.*").Limit(COUNT * 2)
	}, func(row *FastAttrsSchemaBenchmarkO2ONoThroughTarget) {
		if row.MainReverse == nil {
			b.Fatal("expected MainReverse on first row")
		}
	})
}

func BenchmarkFastAttrsSchemaScannerManyToMany__NoPreload(b *testing.B) {
	benchmarkScanner(b, M2M_SOURCES_COUNT, func(ctx context.Context) *queries.QuerySet[*FastAttrsSchemaBenchmarkM2MSource] {
		return queries.GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).WithContext(ctx).
			Select("*").Limit(M2M_SOURCES_COUNT * 2)
	}, nil)
}

func BenchmarkFastAttrsSchemaScannerManyToMany__Select(b *testing.B) {
	benchmarkScanner(b, M2M_SOURCES_COUNT, func(ctx context.Context) *queries.QuerySet[*FastAttrsSchemaBenchmarkM2MSource] {
		return queries.GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).WithContext(ctx).
			Select("*", "Target.*").Limit(TOTAL_M2M_THROUGHS)
	}, func(row *FastAttrsSchemaBenchmarkM2MSource) {
		if relLen := len(row.Target.AsList()); relLen != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("wanted %d targets, got %d", M2M_TARGETS_PER_SOURCE, relLen)
		}
	})
}

func schemaDeepM2MQuery(ctx context.Context) *queries.QuerySet[*FastAttrsSchemaBenchmarkM2MSource] {
	return queries.GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).WithContext(ctx).
		Select("*", "Target.*", "Target.TargetReverse.*").Limit(TOTAL_M2M_THROUGHS * TOTAL_M2M_THROUGHS)
}

func BenchmarkFastAttrsSchemaScannerManyToMany__Select__Deep(b *testing.B) {
	benchmarkScanner(b, M2M_SOURCES_COUNT, schemaDeepM2MQuery, nil)
}

func BenchmarkFastAttrsSchemaScannerManyToMany__Select__Deep__Precompiled(b *testing.B) {
	benchmarkPrecompiledScanner(b, M2M_SOURCES_COUNT, schemaDeepM2MQuery)
}

// Standard attrs

func BenchmarkScannerForeignKeys__NoPreload__Authors(b *testing.B) {
	benchmarkScanner(b, COUNT, func(ctx context.Context) *queries.QuerySet[*BenchmarkAuthorModel] {
		return queries.GetQuerySet(&BenchmarkAuthorModel{}).WithContext(ctx).
			Select("*").Limit(COUNT * 2)
	}, nil)
}

func BenchmarkScannerForeignKeys__NoPreload__Books(b *testing.B) {
	benchmarkScanner(b, TOTAL_BOOKS, func(ctx context.Context) *queries.QuerySet[*BenchmarkBookModel] {
		return queries.GetQuerySet(&BenchmarkBookModel{}).WithContext(ctx).
			Select("*").Limit(TOTAL_BOOKS * 2)
	}, nil)
}

func BenchmarkScannerForeignKeys__Select__OneToOne(b *testing.B) {
	benchmarkScanner(b, TOTAL_BOOKS, func(ctx context.Context) *queries.QuerySet[*BenchmarkBookModel] {
		return queries.GetQuerySet(&BenchmarkBookModel{}).WithContext(ctx).
			Select("*", "Author.*").Limit(TOTAL_BOOKS * 2)
	}, func(row *BenchmarkBookModel) {
		if row.Author == nil {
			b.Fatal("expected Author on first row")
		}
	})
}

func BenchmarkScannerForeignKeys__Select__OneToX(b *testing.B) {
	benchmarkScanner(b, COUNT, func(ctx context.Context) *queries.QuerySet[*BenchmarkAuthorModel] {
		return queries.GetQuerySet(&BenchmarkAuthorModel{}).WithContext(ctx).
			Select("*", "Books.*").Limit(TOTAL_COUNT * 2)
	}, func(row *BenchmarkAuthorModel) {
		if relLen := len(row.Books.AsList()); relLen != BOOKS_PER_AUTHOR {
			b.Fatalf("wanted %d books, got %d", BOOKS_PER_AUTHOR, relLen)
		}
	})
}

func BenchmarkScannerManyToMany__NoPreload(b *testing.B) {
	benchmarkScanner(b, M2M_SOURCES_COUNT, func(ctx context.Context) *queries.QuerySet[*BenchmarkM2MSource] {
		return queries.GetQuerySet(&BenchmarkM2MSource{}).WithContext(ctx).
			Select("*").Limit(M2M_SOURCES_COUNT * 2)
	}, nil)
}

func BenchmarkScannerManyToMany__Select(b *testing.B) {
	benchmarkScanner(b, M2M_SOURCES_COUNT, func(ctx context.Context) *queries.QuerySet[*BenchmarkM2MSource] {
		return queries.GetQuerySet(&BenchmarkM2MSource{}).WithContext(ctx).
			Select("*", "Target.*").Limit(TOTAL_M2M_THROUGHS)
	}, func(row *BenchmarkM2MSource) {
		if relLen := len(row.Target.AsList()); relLen != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("wanted %d targets, got %d", M2M_TARGETS_PER_SOURCE, relLen)
		}
	})
}

func BenchmarkScannerManyToMany__Select__Deep(b *testing.B) {
	benchmarkScanner(b, M2M_SOURCES_COUNT, func(ctx context.Context) *queries.QuerySet[*BenchmarkM2MSource] {
		return queries.GetQuerySet(&BenchmarkM2MSource{}).WithContext(ctx).
			Select("*", "Target.*", "Target.TargetReverse.*").Limit(TOTAL_M2M_THROUGHS * TOTAL_M2M_THROUGHS)
	}, nil)
}
