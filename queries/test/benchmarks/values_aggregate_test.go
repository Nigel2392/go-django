package benchmarks_test

import (
	"context"
	"testing"

	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/jmoiron/sqlx"
)

func benchmarkValues[T attrs.Definer](b *testing.B, model T, want int, limit int, selectFields ...any) {
	b.Helper()
	b.StopTimer()

	var qs = queries.
		GetQuerySet(model).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select(selectFields...).
		Limit(limit)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		rows, err := qs.Values()
		if err != nil {
			b.Fatalf("Values failed: %v", err)
		}
		if len(rows) != want {
			b.Fatalf("Values returned incorrect number of rows, wanted: %d, got: %d", want, len(rows))
		}
	}
}

func benchmarkValuesList[T attrs.Definer](b *testing.B, model T, want int, limit int, selectFields ...any) {
	b.Helper()
	b.StopTimer()

	var qs = queries.
		GetQuerySet(model).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select(selectFields...).
		Limit(limit)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		rows, err := qs.ValuesList()
		if err != nil {
			b.Fatalf("ValuesList failed: %v", err)
		}
		if len(rows) != want {
			b.Fatalf("ValuesList returned incorrect number of rows, wanted: %d, got: %d", want, len(rows))
		}
	}
}

func benchmarkAggregate[T attrs.Definer](b *testing.B, model T, wantCount int64, countField string) {
	b.Helper()
	b.StopTimer()

	var base = queries.
		GetQuerySet(model).
		WithContext(drivers.SetLogSQLContext(context.Background(), false))

	var annotations = map[string]expr.Expression{
		"Total": expr.COUNT(countField),
		"MinID": expr.MIN(countField),
		"MaxID": expr.MAX(countField),
		"SumID": expr.SUM(countField),
	}

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		res, err := base.Clone().Aggregate(annotations)
		if err != nil {
			b.Fatalf("Aggregate failed: %v", err)
		}
		if got, ok := res["Total"].(int64); !ok || got != wantCount {
			b.Fatalf("Aggregate Total mismatch, wanted: %d, got: %v (%T)", wantCount, res["Total"], res["Total"])
		}
	}
}

// -------------------------------------------------------------------------
// RAW DRIVER BASELINES
// -------------------------------------------------------------------------

func BenchmarkBaseline_RawDriver__Values(b *testing.B) {
	which, db := testdb.Open()
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	query := sqlx.Rebind(sqlx.BindType(which), "SELECT id, name FROM author_bench LIMIT ?")

	b.ResetTimer()
	for b.Loop() {
		rows, err := db.QueryContext(ctx, query, COUNT*2)
		if err != nil {
			b.Fatal(err)
		}

		res := make([]map[string]any, 0, COUNT)
		for rows.Next() {
			var id uint64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				b.Fatal(err)
			}
			res = append(res, map[string]any{
				"ID":   id,
				"Name": name,
			})
		}
		rows.Close()

		if len(res) != COUNT {
			b.Fatalf("wanted %d, got %d", COUNT, len(res))
		}
	}
}

func BenchmarkBaseline_RawDriver__ValuesList(b *testing.B) {
	which, db := testdb.Open()
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	query := sqlx.Rebind(sqlx.BindType(which), "SELECT id, name FROM author_bench LIMIT ?")

	b.ResetTimer()
	for b.Loop() {
		rows, err := db.QueryContext(ctx, query, COUNT*2)
		if err != nil {
			b.Fatal(err)
		}

		res := make([][]any, 0, COUNT)
		for rows.Next() {
			var id uint64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				b.Fatal(err)
			}
			res = append(res, []any{id, name})
		}
		rows.Close()

		if len(res) != COUNT {
			b.Fatalf("wanted %d, got %d", COUNT, len(res))
		}
	}
}

func BenchmarkBaseline_RawDriver__Aggregate(b *testing.B) {
	_, db := testdb.Open()
	ctx := drivers.SetLogSQLContext(context.Background(), false)

	b.ResetTimer()
	for b.Loop() {
		row := db.QueryRowContext(ctx, "SELECT COUNT(id), MIN(id), MAX(id), SUM(id) FROM author_bench")
		var total, minID, maxID, sumID int64
		if err := row.Scan(&total, &minID, &maxID, &sumID); err != nil {
			b.Fatal(err)
		}
		res := map[string]any{
			"Total": total,
			"MinID": minID,
			"MaxID": maxID,
			"SumID": sumID,
		}
		if res["Total"].(int64) != COUNT {
			b.Fatalf("wanted %d, got %v", COUNT, res["Total"])
		}
	}
}

// -------------------------------------------------------------------------
// VALUES — ALL MODELS
// -------------------------------------------------------------------------

func BenchmarkValues(b *testing.B) {
	// Standard attrs
	b.Run("BenchmarkAuthor", func(b *testing.B) { benchmarkValues(b, &BenchmarkAuthor{}, COUNT, COUNT*2, "*") })
	b.Run("BenchmarkBook", func(b *testing.B) { benchmarkValues(b, &BenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*") })
	b.Run("BenchmarkAuthorModel", func(b *testing.B) { benchmarkValues(b, &BenchmarkAuthorModel{}, COUNT, COUNT*2, "*") })
	b.Run("BenchmarkBookModel", func(b *testing.B) { benchmarkValues(b, &BenchmarkBookModel{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*") })
	b.Run("BenchmarkM2MSource", func(b *testing.B) {
		benchmarkValues(b, &BenchmarkM2MSource{}, M2M_SOURCES_COUNT, M2M_SOURCES_COUNT*2, "*")
	})
	b.Run("BenchmarkM2MTarget", func(b *testing.B) {
		benchmarkValues(b, &BenchmarkM2MTarget{}, M2M_TARGETS_COUNT, M2M_TARGETS_COUNT*2, "*")
	})
	b.Run("BenchmarkM2MThrough", func(b *testing.B) {
		benchmarkValues(b, &BenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*")
	})
	b.Run("BenchmarkO2OMain", func(b *testing.B) { benchmarkValues(b, &BenchmarkO2OMain{}, COUNT, COUNT*2, "*") })
	b.Run("BenchmarkO2OTarget", func(b *testing.B) { benchmarkValues(b, &BenchmarkO2OTarget{}, COUNT, COUNT*2, "*") })
	b.Run("BenchmarkO2OThrough", func(b *testing.B) { benchmarkValues(b, &BenchmarkO2OThrough{}, COUNT, COUNT*2, "*") })
	b.Run("BenchmarkO2ONoThroughMain", func(b *testing.B) { benchmarkValues(b, &BenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*") })
	b.Run("BenchmarkO2ONoThroughTarget", func(b *testing.B) { benchmarkValues(b, &BenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*") })

	// FastAttrs (legacy definitions)
	b.Run("FastAttrsBenchmarkAuthor", func(b *testing.B) { benchmarkValues(b, &FastAttrsBenchmarkAuthor{}, COUNT, COUNT*2, "*") })
	b.Run("FastAttrsBenchmarkBook", func(b *testing.B) { benchmarkValues(b, &FastAttrsBenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*") })
	b.Run("FastAttrsBenchmarkAuthorModel", func(b *testing.B) { benchmarkValues(b, &FastAttrsBenchmarkAuthorModel{}, COUNT, COUNT*2, "*") })
	b.Run("FastAttrsBenchmarkBookModel", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsBenchmarkBookModel{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*")
	})
	b.Run("FastAttrsNoModelBenchmarkAuthor", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsNoModelBenchmarkAuthor{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsNoModelBenchmarkBook", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsNoModelBenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*")
	})
	b.Run("FastAttrsBenchmarkM2MSource", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsBenchmarkM2MSource{}, M2M_SOURCES_COUNT, M2M_SOURCES_COUNT*2, "*")
	})
	b.Run("FastAttrsBenchmarkM2MTarget", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, M2M_TARGETS_COUNT*2, "*")
	})
	b.Run("FastAttrsBenchmarkM2MThrough", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*")
	})
	b.Run("FastAttrsNoModelBenchmarkM2MSource", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsNoModelBenchmarkM2MSource{}, M2M_SOURCES_COUNT, M2M_SOURCES_COUNT*2, "*")
	})
	b.Run("FastAttrsNoModelBenchmarkM2MTarget", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsNoModelBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, M2M_TARGETS_COUNT*2, "*")
	})
	b.Run("FastAttrsNoModelBenchmarkM2MThrough", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsNoModelBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*")
	})
	b.Run("FastAttrsInlineBenchmarkM2MSource", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsInlineBenchmarkM2MSource{}, M2M_SOURCES_COUNT, M2M_SOURCES_COUNT*2, "*")
	})
	b.Run("FastAttrsInlineBenchmarkM2MTarget", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsInlineBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, M2M_TARGETS_COUNT*2, "*")
	})
	b.Run("FastAttrsInlineBenchmarkM2MThrough", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsInlineBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*")
	})
	b.Run("FastAttrsInlineNoModelBenchmarkM2MSource", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsInlineNoModelBenchmarkM2MSource{}, M2M_SOURCES_COUNT, M2M_SOURCES_COUNT*2, "*")
	})
	b.Run("FastAttrsInlineNoModelBenchmarkM2MTarget", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsInlineNoModelBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, M2M_TARGETS_COUNT*2, "*")
	})
	b.Run("FastAttrsInlineNoModelBenchmarkM2MThrough", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsInlineNoModelBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*")
	})
	b.Run("FastAttrsBenchmarkO2ONoThroughMain", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsBenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsBenchmarkO2ONoThroughTarget", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsBenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsNoModelBenchmarkO2ONoThroughMain", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsNoModelBenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsNoModelBenchmarkO2ONoThroughTarget", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsNoModelBenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*")
	})

	// FastAttrs embedders
	b.Run("FastAttrsEmbedderNoModelAuthor", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsEmbedderNoModelAuthor{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsEmbedderNoModelBook", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsEmbedderNoModelBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*")
	})
	b.Run("FastAttrsEmbedderModelAuthor", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsEmbedderModelAuthor{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsEmbedderModelBook", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsEmbedderModelBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*")
	})
	b.Run("FastAttrsEmbedderM2MSource", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsEmbedderM2MSource{}, M2M_SOURCES_COUNT, M2M_SOURCES_COUNT*2, "*")
	})
	b.Run("FastAttrsEmbedderM2MTarget", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsEmbedderM2MTarget{}, M2M_TARGETS_COUNT, M2M_TARGETS_COUNT*2, "*")
	})
	b.Run("FastAttrsEmbedderM2MThrough", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsEmbedderM2MThrough{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*")
	})

	// FastAttrs schema
	b.Run("FastAttrsSchemaBenchmarkAuthor", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsSchemaBenchmarkAuthor{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsSchemaBenchmarkBook", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsSchemaBenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*")
	})
	b.Run("FastAttrsSchemaBenchmarkM2MSource", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsSchemaBenchmarkM2MSource{}, M2M_SOURCES_COUNT, M2M_SOURCES_COUNT*2, "*")
	})
	b.Run("FastAttrsSchemaBenchmarkM2MTarget", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsSchemaBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, M2M_TARGETS_COUNT*2, "*")
	})
	b.Run("FastAttrsSchemaBenchmarkM2MThrough", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsSchemaBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*")
	})
	b.Run("FastAttrsSchemaBenchmarkO2ONoThroughMain", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsSchemaBenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsSchemaBenchmarkO2ONoThroughTarget", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsSchemaBenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*")
	})
}

func BenchmarkValues__Related(b *testing.B) {
	// Foreign key forward (Book -> Author.*)
	b.Run("BenchmarkBook__Author", func(b *testing.B) {
		benchmarkValues(b, &BenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})
	b.Run("BenchmarkBookModel__Author", func(b *testing.B) {
		benchmarkValues(b, &BenchmarkBookModel{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})
	b.Run("FastAttrsBenchmarkBook__Author", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsBenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})
	b.Run("FastAttrsBenchmarkBookModel__Author", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsBenchmarkBookModel{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})
	b.Run("FastAttrsNoModelBenchmarkBook__Author", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsNoModelBenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})
	b.Run("FastAttrsEmbedderNoModelBook__Author", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsEmbedderNoModelBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})
	b.Run("FastAttrsEmbedderModelBook__Author", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsEmbedderModelBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})
	b.Run("FastAttrsSchemaBenchmarkBook__Author", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsSchemaBenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})

	// Foreign key reverse (Author -> Books.*)
	b.Run("BenchmarkAuthorModel__Books", func(b *testing.B) {
		benchmarkValues(b, &BenchmarkAuthorModel{}, TOTAL_BOOKS, TOTAL_COUNT*2, "*", "Books.*")
	})
	b.Run("FastAttrsBenchmarkAuthor__Books", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsBenchmarkAuthor{}, TOTAL_BOOKS, TOTAL_COUNT*2, "*", "Books.*")
	})
	b.Run("FastAttrsBenchmarkAuthorModel__Books", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsBenchmarkAuthorModel{}, TOTAL_BOOKS, TOTAL_COUNT*2, "*", "Books.*")
	})
	b.Run("FastAttrsNoModelBenchmarkAuthor__Books", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsNoModelBenchmarkAuthor{}, TOTAL_BOOKS, TOTAL_COUNT*2, "*", "Books.*")
	})
	b.Run("FastAttrsEmbedderNoModelAuthor__Books", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsEmbedderNoModelAuthor{}, TOTAL_BOOKS, TOTAL_COUNT*2, "*", "Books.*")
	})
	b.Run("FastAttrsEmbedderModelAuthor__Books", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsEmbedderModelAuthor{}, TOTAL_BOOKS, TOTAL_COUNT*2, "*", "Books.*")
	})
	b.Run("FastAttrsSchemaBenchmarkAuthor__Books", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsSchemaBenchmarkAuthor{}, TOTAL_BOOKS, TOTAL_COUNT*2, "*", "Books.*")
	})

	// O2O no-through forward & reverse
	b.Run("BenchmarkO2ONoThroughMain__Target", func(b *testing.B) {
		benchmarkValues(b, &BenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*", "Target.*")
	})
	b.Run("BenchmarkO2ONoThroughTarget__MainReverse", func(b *testing.B) {
		benchmarkValues(b, &BenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*", "MainReverse.*")
	})
	b.Run("FastAttrsBenchmarkO2ONoThroughMain__Target", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsBenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*", "Target.*")
	})
	b.Run("FastAttrsBenchmarkO2ONoThroughTarget__MainReverse", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsBenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*", "MainReverse.*")
	})
	b.Run("FastAttrsNoModelBenchmarkO2ONoThroughMain__Target", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsNoModelBenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*", "Target.*")
	})
	b.Run("FastAttrsNoModelBenchmarkO2ONoThroughTarget__MainReverse", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsNoModelBenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*", "MainReverse.*")
	})
	b.Run("FastAttrsSchemaBenchmarkO2ONoThroughMain__Target", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsSchemaBenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*", "Target.*")
	})
	b.Run("FastAttrsSchemaBenchmarkO2ONoThroughTarget__MainReverse", func(b *testing.B) {
		benchmarkValues(b, &FastAttrsSchemaBenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*", "MainReverse.*")
	})
}

// -------------------------------------------------------------------------
// VALUESLIST — ALL MODELS
// -------------------------------------------------------------------------

func BenchmarkValuesList(b *testing.B) {
	// Standard attrs
	b.Run("BenchmarkAuthor", func(b *testing.B) { benchmarkValuesList(b, &BenchmarkAuthor{}, COUNT, COUNT*2, "*") })
	b.Run("BenchmarkBook", func(b *testing.B) { benchmarkValuesList(b, &BenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*") })
	b.Run("BenchmarkAuthorModel", func(b *testing.B) { benchmarkValuesList(b, &BenchmarkAuthorModel{}, COUNT, COUNT*2, "*") })
	b.Run("BenchmarkBookModel", func(b *testing.B) { benchmarkValuesList(b, &BenchmarkBookModel{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*") })
	b.Run("BenchmarkM2MSource", func(b *testing.B) {
		benchmarkValuesList(b, &BenchmarkM2MSource{}, M2M_SOURCES_COUNT, M2M_SOURCES_COUNT*2, "*")
	})
	b.Run("BenchmarkM2MTarget", func(b *testing.B) {
		benchmarkValuesList(b, &BenchmarkM2MTarget{}, M2M_TARGETS_COUNT, M2M_TARGETS_COUNT*2, "*")
	})
	b.Run("BenchmarkM2MThrough", func(b *testing.B) {
		benchmarkValuesList(b, &BenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*")
	})
	b.Run("BenchmarkO2OMain", func(b *testing.B) { benchmarkValuesList(b, &BenchmarkO2OMain{}, COUNT, COUNT*2, "*") })
	b.Run("BenchmarkO2OTarget", func(b *testing.B) { benchmarkValuesList(b, &BenchmarkO2OTarget{}, COUNT, COUNT*2, "*") })
	b.Run("BenchmarkO2OThrough", func(b *testing.B) { benchmarkValuesList(b, &BenchmarkO2OThrough{}, COUNT, COUNT*2, "*") })
	b.Run("BenchmarkO2ONoThroughMain", func(b *testing.B) { benchmarkValuesList(b, &BenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*") })
	b.Run("BenchmarkO2ONoThroughTarget", func(b *testing.B) { benchmarkValuesList(b, &BenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*") })

	// FastAttrs (legacy definitions)
	b.Run("FastAttrsBenchmarkAuthor", func(b *testing.B) { benchmarkValuesList(b, &FastAttrsBenchmarkAuthor{}, COUNT, COUNT*2, "*") })
	b.Run("FastAttrsBenchmarkBook", func(b *testing.B) { benchmarkValuesList(b, &FastAttrsBenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*") })
	b.Run("FastAttrsBenchmarkAuthorModel", func(b *testing.B) { benchmarkValuesList(b, &FastAttrsBenchmarkAuthorModel{}, COUNT, COUNT*2, "*") })
	b.Run("FastAttrsBenchmarkBookModel", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsBenchmarkBookModel{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*")
	})
	b.Run("FastAttrsNoModelBenchmarkAuthor", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsNoModelBenchmarkAuthor{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsNoModelBenchmarkBook", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsNoModelBenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*")
	})
	b.Run("FastAttrsBenchmarkM2MSource", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsBenchmarkM2MSource{}, M2M_SOURCES_COUNT, M2M_SOURCES_COUNT*2, "*")
	})
	b.Run("FastAttrsBenchmarkM2MTarget", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, M2M_TARGETS_COUNT*2, "*")
	})
	b.Run("FastAttrsBenchmarkM2MThrough", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*")
	})
	b.Run("FastAttrsNoModelBenchmarkM2MSource", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsNoModelBenchmarkM2MSource{}, M2M_SOURCES_COUNT, M2M_SOURCES_COUNT*2, "*")
	})
	b.Run("FastAttrsNoModelBenchmarkM2MTarget", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsNoModelBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, M2M_TARGETS_COUNT*2, "*")
	})
	b.Run("FastAttrsNoModelBenchmarkM2MThrough", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsNoModelBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*")
	})
	b.Run("FastAttrsInlineBenchmarkM2MSource", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsInlineBenchmarkM2MSource{}, M2M_SOURCES_COUNT, M2M_SOURCES_COUNT*2, "*")
	})
	b.Run("FastAttrsInlineBenchmarkM2MTarget", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsInlineBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, M2M_TARGETS_COUNT*2, "*")
	})
	b.Run("FastAttrsInlineBenchmarkM2MThrough", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsInlineBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*")
	})
	b.Run("FastAttrsInlineNoModelBenchmarkM2MSource", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsInlineNoModelBenchmarkM2MSource{}, M2M_SOURCES_COUNT, M2M_SOURCES_COUNT*2, "*")
	})
	b.Run("FastAttrsInlineNoModelBenchmarkM2MTarget", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsInlineNoModelBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, M2M_TARGETS_COUNT*2, "*")
	})
	b.Run("FastAttrsInlineNoModelBenchmarkM2MThrough", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsInlineNoModelBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*")
	})
	b.Run("FastAttrsBenchmarkO2ONoThroughMain", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsBenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsBenchmarkO2ONoThroughTarget", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsBenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsNoModelBenchmarkO2ONoThroughMain", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsNoModelBenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsNoModelBenchmarkO2ONoThroughTarget", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsNoModelBenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*")
	})

	// FastAttrs embedders
	b.Run("FastAttrsEmbedderNoModelAuthor", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsEmbedderNoModelAuthor{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsEmbedderNoModelBook", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsEmbedderNoModelBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*")
	})
	b.Run("FastAttrsEmbedderModelAuthor", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsEmbedderModelAuthor{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsEmbedderModelBook", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsEmbedderModelBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*")
	})
	b.Run("FastAttrsEmbedderM2MSource", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsEmbedderM2MSource{}, M2M_SOURCES_COUNT, M2M_SOURCES_COUNT*2, "*")
	})
	b.Run("FastAttrsEmbedderM2MTarget", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsEmbedderM2MTarget{}, M2M_TARGETS_COUNT, M2M_TARGETS_COUNT*2, "*")
	})
	b.Run("FastAttrsEmbedderM2MThrough", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsEmbedderM2MThrough{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*")
	})

	// FastAttrs schema
	b.Run("FastAttrsSchemaBenchmarkAuthor", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsSchemaBenchmarkAuthor{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsSchemaBenchmarkBook", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsSchemaBenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*")
	})
	b.Run("FastAttrsSchemaBenchmarkM2MSource", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsSchemaBenchmarkM2MSource{}, M2M_SOURCES_COUNT, M2M_SOURCES_COUNT*2, "*")
	})
	b.Run("FastAttrsSchemaBenchmarkM2MTarget", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsSchemaBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, M2M_TARGETS_COUNT*2, "*")
	})
	b.Run("FastAttrsSchemaBenchmarkM2MThrough", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsSchemaBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*")
	})
	b.Run("FastAttrsSchemaBenchmarkO2ONoThroughMain", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsSchemaBenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*")
	})
	b.Run("FastAttrsSchemaBenchmarkO2ONoThroughTarget", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsSchemaBenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*")
	})
}

func BenchmarkValuesList__Related(b *testing.B) {
	// Foreign key forward (Book -> Author.*)
	b.Run("BenchmarkBook__Author", func(b *testing.B) {
		benchmarkValuesList(b, &BenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})
	b.Run("BenchmarkBookModel__Author", func(b *testing.B) {
		benchmarkValuesList(b, &BenchmarkBookModel{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})
	b.Run("FastAttrsBenchmarkBook__Author", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsBenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})
	b.Run("FastAttrsBenchmarkBookModel__Author", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsBenchmarkBookModel{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})
	b.Run("FastAttrsNoModelBenchmarkBook__Author", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsNoModelBenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})
	b.Run("FastAttrsEmbedderNoModelBook__Author", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsEmbedderNoModelBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})
	b.Run("FastAttrsEmbedderModelBook__Author", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsEmbedderModelBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})
	b.Run("FastAttrsSchemaBenchmarkBook__Author", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsSchemaBenchmarkBook{}, TOTAL_BOOKS, TOTAL_BOOKS*2, "*", "Author.*")
	})

	// Foreign key reverse (Author -> Books.*)
	b.Run("BenchmarkAuthorModel__Books", func(b *testing.B) {
		benchmarkValuesList(b, &BenchmarkAuthorModel{}, TOTAL_BOOKS, TOTAL_COUNT*2, "*", "Books.*")
	})
	b.Run("FastAttrsBenchmarkAuthor__Books", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsBenchmarkAuthor{}, TOTAL_BOOKS, TOTAL_COUNT*2, "*", "Books.*")
	})
	b.Run("FastAttrsBenchmarkAuthorModel__Books", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsBenchmarkAuthorModel{}, TOTAL_BOOKS, TOTAL_COUNT*2, "*", "Books.*")
	})
	b.Run("FastAttrsNoModelBenchmarkAuthor__Books", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsNoModelBenchmarkAuthor{}, TOTAL_BOOKS, TOTAL_COUNT*2, "*", "Books.*")
	})
	b.Run("FastAttrsEmbedderNoModelAuthor__Books", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsEmbedderNoModelAuthor{}, TOTAL_BOOKS, TOTAL_COUNT*2, "*", "Books.*")
	})
	b.Run("FastAttrsEmbedderModelAuthor__Books", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsEmbedderModelAuthor{}, TOTAL_BOOKS, TOTAL_COUNT*2, "*", "Books.*")
	})
	b.Run("FastAttrsSchemaBenchmarkAuthor__Books", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsSchemaBenchmarkAuthor{}, TOTAL_BOOKS, TOTAL_COUNT*2, "*", "Books.*")
	})

	// O2O with through
	b.Run("BenchmarkO2OMain__Through", func(b *testing.B) {
		benchmarkValuesList(b, &BenchmarkO2OMain{}, COUNT, COUNT*2, "*", "Through.*")
	})
	b.Run("BenchmarkO2OTarget__TargetReverse", func(b *testing.B) {
		benchmarkValuesList(b, &BenchmarkO2OTarget{}, COUNT, COUNT*2, "*", "TargetReverse.*")
	})

	// O2O no-through forward & reverse
	b.Run("BenchmarkO2ONoThroughMain__Target", func(b *testing.B) {
		benchmarkValuesList(b, &BenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*", "Target.*")
	})
	b.Run("BenchmarkO2ONoThroughTarget__MainReverse", func(b *testing.B) {
		benchmarkValuesList(b, &BenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*", "MainReverse.*")
	})
	b.Run("FastAttrsBenchmarkO2ONoThroughMain__Target", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsBenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*", "Target.*")
	})
	b.Run("FastAttrsBenchmarkO2ONoThroughTarget__MainReverse", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsBenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*", "MainReverse.*")
	})
	b.Run("FastAttrsNoModelBenchmarkO2ONoThroughMain__Target", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsNoModelBenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*", "Target.*")
	})
	b.Run("FastAttrsNoModelBenchmarkO2ONoThroughTarget__MainReverse", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsNoModelBenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*", "MainReverse.*")
	})
	b.Run("FastAttrsSchemaBenchmarkO2ONoThroughMain__Target", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsSchemaBenchmarkO2ONoThroughMain{}, COUNT, COUNT*2, "*", "Target.*")
	})
	b.Run("FastAttrsSchemaBenchmarkO2ONoThroughTarget__MainReverse", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsSchemaBenchmarkO2ONoThroughTarget{}, COUNT, COUNT*2, "*", "MainReverse.*")
	})

	// Many-to-many (Source -> Target.*)
	b.Run("BenchmarkM2MSource__Target", func(b *testing.B) {
		benchmarkValuesList(b, &BenchmarkM2MSource{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*", "Target.*")
	})
	b.Run("FastAttrsBenchmarkM2MSource__Target", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsBenchmarkM2MSource{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*", "Target.*")
	})
	b.Run("FastAttrsNoModelBenchmarkM2MSource__Target", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsNoModelBenchmarkM2MSource{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*", "Target.*")
	})
	b.Run("FastAttrsInlineBenchmarkM2MSource__Target", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsInlineBenchmarkM2MSource{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*", "Target.*")
	})
	b.Run("FastAttrsInlineNoModelBenchmarkM2MSource__Target", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsInlineNoModelBenchmarkM2MSource{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*", "Target.*")
	})
	b.Run("FastAttrsEmbedderM2MSource__Target", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsEmbedderM2MSource{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*", "Target.*")
	})
	b.Run("FastAttrsSchemaBenchmarkM2MSource__Target", func(b *testing.B) {
		benchmarkValuesList(b, &FastAttrsSchemaBenchmarkM2MSource{}, TOTAL_M2M_THROUGHS, TOTAL_M2M_THROUGHS*2, "*", "Target.*")
	})
}

// -------------------------------------------------------------------------
// AGGREGATE — ALL MODELS
// -------------------------------------------------------------------------

func BenchmarkAggregate(b *testing.B) {
	// Standard attrs
	b.Run("BenchmarkAuthor", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkAuthor{}, COUNT, "ID") })
	b.Run("BenchmarkBook", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkBook{}, TOTAL_BOOKS, "ID") })
	b.Run("BenchmarkAuthorModel", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkAuthorModel{}, COUNT, "ID") })
	b.Run("BenchmarkBookModel", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkBookModel{}, TOTAL_BOOKS, "ID") })
	b.Run("BenchmarkM2MSource", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkM2MSource{}, M2M_SOURCES_COUNT, "ID") })
	b.Run("BenchmarkM2MTarget", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkM2MTarget{}, M2M_TARGETS_COUNT, "ID") })
	b.Run("BenchmarkM2MThrough", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, "ID") })
	b.Run("BenchmarkO2OMain", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkO2OMain{}, COUNT, "ID") })
	b.Run("BenchmarkO2OTarget", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkO2OTarget{}, COUNT, "ID") })
	b.Run("BenchmarkO2OThrough", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkO2OThrough{}, COUNT, "ID") })
	b.Run("BenchmarkO2ONoThroughMain", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkO2ONoThroughMain{}, COUNT, "ID") })
	b.Run("BenchmarkO2ONoThroughTarget", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkO2ONoThroughTarget{}, COUNT, "ID") })

	// FastAttrs (legacy definitions)
	b.Run("FastAttrsBenchmarkAuthor", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsBenchmarkAuthor{}, COUNT, "ID") })
	b.Run("FastAttrsBenchmarkBook", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsBenchmarkBook{}, TOTAL_BOOKS, "ID") })
	b.Run("FastAttrsBenchmarkAuthorModel", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsBenchmarkAuthorModel{}, COUNT, "ID") })
	b.Run("FastAttrsBenchmarkBookModel", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsBenchmarkBookModel{}, TOTAL_BOOKS, "ID") })
	b.Run("FastAttrsNoModelBenchmarkAuthor", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsNoModelBenchmarkAuthor{}, COUNT, "ID") })
	b.Run("FastAttrsNoModelBenchmarkBook", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsNoModelBenchmarkBook{}, TOTAL_BOOKS, "ID") })
	b.Run("FastAttrsBenchmarkM2MSource", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsBenchmarkM2MSource{}, M2M_SOURCES_COUNT, "ID") })
	b.Run("FastAttrsBenchmarkM2MTarget", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, "ID") })
	b.Run("FastAttrsBenchmarkM2MThrough", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, "ID") })
	b.Run("FastAttrsNoModelBenchmarkM2MSource", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsNoModelBenchmarkM2MSource{}, M2M_SOURCES_COUNT, "ID") })
	b.Run("FastAttrsNoModelBenchmarkM2MTarget", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsNoModelBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, "ID") })
	b.Run("FastAttrsNoModelBenchmarkM2MThrough", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsNoModelBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, "ID") })
	b.Run("FastAttrsInlineBenchmarkM2MSource", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsInlineBenchmarkM2MSource{}, M2M_SOURCES_COUNT, "ID") })
	b.Run("FastAttrsInlineBenchmarkM2MTarget", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsInlineBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, "ID") })
	b.Run("FastAttrsInlineBenchmarkM2MThrough", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsInlineBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, "ID") })
	b.Run("FastAttrsInlineNoModelBenchmarkM2MSource", func(b *testing.B) {
		benchmarkAggregate(b, &FastAttrsInlineNoModelBenchmarkM2MSource{}, M2M_SOURCES_COUNT, "ID")
	})
	b.Run("FastAttrsInlineNoModelBenchmarkM2MTarget", func(b *testing.B) {
		benchmarkAggregate(b, &FastAttrsInlineNoModelBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, "ID")
	})
	b.Run("FastAttrsInlineNoModelBenchmarkM2MThrough", func(b *testing.B) {
		benchmarkAggregate(b, &FastAttrsInlineNoModelBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, "ID")
	})
	b.Run("FastAttrsBenchmarkO2ONoThroughMain", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsBenchmarkO2ONoThroughMain{}, COUNT, "ID") })
	b.Run("FastAttrsBenchmarkO2ONoThroughTarget", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsBenchmarkO2ONoThroughTarget{}, COUNT, "ID") })
	b.Run("FastAttrsNoModelBenchmarkO2ONoThroughMain", func(b *testing.B) {
		benchmarkAggregate(b, &FastAttrsNoModelBenchmarkO2ONoThroughMain{}, COUNT, "ID")
	})
	b.Run("FastAttrsNoModelBenchmarkO2ONoThroughTarget", func(b *testing.B) {
		benchmarkAggregate(b, &FastAttrsNoModelBenchmarkO2ONoThroughTarget{}, COUNT, "ID")
	})

	// FastAttrs embedders
	b.Run("FastAttrsEmbedderNoModelAuthor", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsEmbedderNoModelAuthor{}, COUNT, "ID") })
	b.Run("FastAttrsEmbedderNoModelBook", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsEmbedderNoModelBook{}, TOTAL_BOOKS, "ID") })
	b.Run("FastAttrsEmbedderModelAuthor", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsEmbedderModelAuthor{}, COUNT, "ID") })
	b.Run("FastAttrsEmbedderModelBook", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsEmbedderModelBook{}, TOTAL_BOOKS, "ID") })
	b.Run("FastAttrsEmbedderM2MSource", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsEmbedderM2MSource{}, M2M_SOURCES_COUNT, "ID") })
	b.Run("FastAttrsEmbedderM2MTarget", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsEmbedderM2MTarget{}, M2M_TARGETS_COUNT, "ID") })
	b.Run("FastAttrsEmbedderM2MThrough", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsEmbedderM2MThrough{}, TOTAL_M2M_THROUGHS, "ID") })

	// FastAttrs schema
	b.Run("FastAttrsSchemaBenchmarkAuthor", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsSchemaBenchmarkAuthor{}, COUNT, "ID") })
	b.Run("FastAttrsSchemaBenchmarkBook", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsSchemaBenchmarkBook{}, TOTAL_BOOKS, "ID") })
	b.Run("FastAttrsSchemaBenchmarkM2MSource", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsSchemaBenchmarkM2MSource{}, M2M_SOURCES_COUNT, "ID") })
	b.Run("FastAttrsSchemaBenchmarkM2MTarget", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsSchemaBenchmarkM2MTarget{}, M2M_TARGETS_COUNT, "ID") })
	b.Run("FastAttrsSchemaBenchmarkM2MThrough", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsSchemaBenchmarkM2MThrough{}, TOTAL_M2M_THROUGHS, "ID") })
	b.Run("FastAttrsSchemaBenchmarkO2ONoThroughMain", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsSchemaBenchmarkO2ONoThroughMain{}, COUNT, "ID") })
	b.Run("FastAttrsSchemaBenchmarkO2ONoThroughTarget", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsSchemaBenchmarkO2ONoThroughTarget{}, COUNT, "ID") })
}

func BenchmarkAggregate__Related(b *testing.B) {
	// Foreign key forward & reverse
	b.Run("BenchmarkBook__Author", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkBook{}, TOTAL_BOOKS, "Author.ID") })
	b.Run("BenchmarkAuthorModel__Books", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkAuthorModel{}, TOTAL_BOOKS, "Books.ID") })
	b.Run("FastAttrsBenchmarkAuthor__Books", func(b *testing.B) { benchmarkAggregate(b, &FastAttrsBenchmarkAuthor{}, TOTAL_BOOKS, "Books.ID") })
	b.Run("FastAttrsEmbedderNoModelAuthor__Books", func(b *testing.B) {
		benchmarkAggregate(b, &FastAttrsEmbedderNoModelAuthor{}, TOTAL_BOOKS, "Books.ID")
	})
	b.Run("FastAttrsSchemaBenchmarkAuthor__Books", func(b *testing.B) {
		benchmarkAggregate(b, &FastAttrsSchemaBenchmarkAuthor{}, TOTAL_BOOKS, "Books.ID")
	})

	// O2O with through & without through
	b.Run("BenchmarkO2OMain__Through", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkO2OMain{}, COUNT, "Through.ID") })
	b.Run("BenchmarkO2ONoThroughMain__Target", func(b *testing.B) { benchmarkAggregate(b, &BenchmarkO2ONoThroughMain{}, COUNT, "Target.ID") })
	b.Run("FastAttrsSchemaBenchmarkO2ONoThroughMain__Target", func(b *testing.B) {
		benchmarkAggregate(b, &FastAttrsSchemaBenchmarkO2ONoThroughMain{}, COUNT, "Target.ID")
	})

	// Many-to-many
	b.Run("BenchmarkM2MSource__Target", func(b *testing.B) {
		benchmarkAggregate(b, &BenchmarkM2MSource{}, TOTAL_M2M_THROUGHS, "Target.ID")
	})
	b.Run("FastAttrsBenchmarkM2MSource__Target", func(b *testing.B) {
		benchmarkAggregate(b, &FastAttrsBenchmarkM2MSource{}, TOTAL_M2M_THROUGHS, "Target.ID")
	})
	b.Run("FastAttrsInlineNoModelBenchmarkM2MSource__Target", func(b *testing.B) {
		benchmarkAggregate(b, &FastAttrsInlineNoModelBenchmarkM2MSource{}, TOTAL_M2M_THROUGHS, "Target.ID")
	})
	b.Run("FastAttrsEmbedderM2MSource__Target", func(b *testing.B) {
		benchmarkAggregate(b, &FastAttrsEmbedderM2MSource{}, TOTAL_M2M_THROUGHS, "Target.ID")
	})
	b.Run("FastAttrsSchemaBenchmarkM2MSource__Target", func(b *testing.B) {
		benchmarkAggregate(b, &FastAttrsSchemaBenchmarkM2MSource{}, TOTAL_M2M_THROUGHS, "Target.ID")
	})
}
