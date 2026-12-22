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
	fast_inline_nomodel_m2mRel = attrs.Relate(
		&FastAttrsInlineNoModelBenchmarkM2MTarget{},
		"", &attrs.ThroughModel{
			This:   &FastAttrsInlineNoModelBenchmarkM2MThrough{},
			Source: "SourceModel",
			Target: "TargetModel",
		},
	)
)

// -------------------------------------------------------------------------
// MANY-TO-MANY MODELS (NO EMBEDDED models.Model)
// -------------------------------------------------------------------------

type FastAttrsInlineNoModelBenchmarkM2MSource struct {
	ID     uint64
	Title  string
	Target *queries.RelM2M[*FastAttrsInlineNoModelBenchmarkM2MTarget, *FastAttrsInlineNoModelBenchmarkM2MThrough]
}

func (m *FastAttrsInlineNoModelBenchmarkM2MSource) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*FastAttrsInlineNoModelBenchmarkM2MSource, attrs.Field](ctx, m,
		fattrs.Field(m, "ID", &m.ID, func() fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MSource, uint64] {
			return fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MSource, uint64]{
				Primary: true, Default: uint64(0),
			}
		}),
		fattrs.Field(m, "Title", &m.Title, func() fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MSource, string] {
			return fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MSource, string]{}
		}),
		fattrs.Field(m, "Target", &m.Target, func() fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MSource, *queries.RelM2M[*FastAttrsInlineNoModelBenchmarkM2MTarget, *FastAttrsInlineNoModelBenchmarkM2MThrough]] {
			return fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MSource, *queries.RelM2M[*FastAttrsInlineNoModelBenchmarkM2MTarget, *FastAttrsInlineNoModelBenchmarkM2MThrough]]{
				RelManyToMany: fast_inline_nomodel_m2mRel,
				Attributes: map[string]interface{}{
					attrs.AttrReverseAliasKey: "TargetReverse",
				},
			}
		}),
	).WithTableName("fast_m2m_source_bench")
}

type FastAttrsInlineNoModelBenchmarkM2MTarget struct {
	ID            uint64
	Name          string
	TargetReverse *queries.RelM2M[attrs.Definer, attrs.Definer]
}

func (m *FastAttrsInlineNoModelBenchmarkM2MTarget) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*FastAttrsInlineNoModelBenchmarkM2MTarget, attrs.Field](ctx, m,
		fattrs.Field(m, "ID", &m.ID, func() fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MTarget, uint64] {
			return fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MTarget, uint64]{
				Config: *fast_inline_fldCnfPrimary,
			}
		}),
		fattrs.Field(m, "Name", &m.Name, func() fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MTarget, string] {
			return fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MTarget, string]{}
		}),
		fattrs.Field(m, "TargetReverse", &m.TargetReverse, func() fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MTarget, *queries.RelM2M[attrs.Definer, attrs.Definer]] {
			return fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MTarget, *queries.RelM2M[attrs.Definer, attrs.Definer]]{}
		}),
	).WithTableName("fast_m2m_target_bench")
}

type FastAttrsInlineNoModelBenchmarkM2MThrough struct {
	ID          uint64
	SourceModel uint64
	TargetModel uint64
}

func (m *FastAttrsInlineNoModelBenchmarkM2MThrough) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*FastAttrsInlineNoModelBenchmarkM2MThrough, attrs.Field](ctx, m,
		fattrs.Field(m, "ID", &m.ID, func() fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MThrough, uint64] {
			return fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MThrough, uint64]{
				Config: *fast_inline_fldCnfPrimary,
			}
		}),
		fattrs.Field(m, "SourceModel", &m.SourceModel, func() fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MThrough, uint64] {
			return fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MThrough, uint64]{
				Column: "source_id",
			}
		}),
		fattrs.Field(m, "TargetModel", &m.TargetModel, func() fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MThrough, uint64] {
			return fattrs.PtrFieldConfig[*FastAttrsInlineNoModelBenchmarkM2MThrough, uint64]{
				Column: "target_id",
			}
		}),
	).WithTableName("fast_m2m_through_bench")
}

// -------------------------------------------------------------------------
// MANY-TO-MANY BENCHMARKS
// -------------------------------------------------------------------------

func BenchmarkFastAttrsInlineNoModelQuerySetManyToMany__NoPreload(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsInlineNoModelBenchmarkM2MSource{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Limit(M2M_SOURCES_COUNT * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var rowLen, _, err = qs.IterAll()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if rowLen != M2M_SOURCES_COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, rowLen)
		}
	}
}

func BenchmarkFastAttrsInlineNoModelQuerySetManyToMany__Select(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsInlineNoModelBenchmarkM2MSource{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*", "Target.*").
		Limit(TOTAL_M2M_THROUGHS)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var rowLen, rows, err = qs.IterAll()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if rowLen != M2M_SOURCES_COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, rowLen)
		}

		var chk *FastAttrsInlineNoModelBenchmarkM2MSource
		for row, err := range rows {
			if err != nil {
				b.Fatalf("error while querying objects: %v", err)
			}
			chk = row.Object
			break
		}

		relLen := len(chk.Target.AsList())
		if relLen != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
		}
	}
}

func BenchmarkFastAttrsInlineNoModelQuerySetManyToMany__Select__Deep(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsInlineNoModelBenchmarkM2MSource{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*", "Target.*", "Target.TargetReverse.*").
		Limit(TOTAL_M2M_THROUGHS * TOTAL_M2M_THROUGHS)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var rowLen, _, err = qs.IterAll()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if rowLen != M2M_SOURCES_COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, rowLen)
		}
	}
}

func BenchmarkFastAttrsInlineNoModelQuerySetManyToMany__Preload(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsInlineNoModelBenchmarkM2MSource{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Preload("Target").
		Limit(M2M_SOURCES_COUNT * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var rowLen, rows, err = qs.IterAll()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if rowLen != M2M_SOURCES_COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, rowLen)
		}

		var chk *FastAttrsInlineNoModelBenchmarkM2MSource
		for row, err := range rows {
			if err != nil {
				b.Fatalf("error while querying objects: %v", err)
			}
			chk = row.Object
			break
		}

		relLen := len(chk.Target.AsList())
		if relLen != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
		}
	}
}

func BenchmarkFastAttrsInlineNoModelQuerySetManyToMany__Preload__Deep(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsInlineNoModelBenchmarkM2MSource{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Preload("Target", "Target.TargetReverse").
		Limit(M2M_SOURCES_COUNT * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var rowLen, rows, err = qs.IterAll()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if rowLen != M2M_SOURCES_COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, rowLen)
		}

		var chk *FastAttrsInlineNoModelBenchmarkM2MSource
		for row, err := range rows {
			if err != nil {
				b.Fatalf("error while querying objects: %v", err)
			}
			chk = row.Object
			break
		}

		lst := chk.Target.AsList()
		relLen := len(lst)
		if relLen != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
		}

		if M2M_TARGETS_COUNT > 0 && M2M_TARGETS_PER_SOURCE > 0 {
			var chkDst *FastAttrsInlineNoModelBenchmarkM2MTarget
			for _, target := range lst {
				chkDst = target.Object
				break
			}

			relLen = len(chkDst.TargetReverse.AsList())
			if relLen != M2M_TARGETS_PER_SOURCE {
				b.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
			}
		}
	}
}

func TestFastAttrsInlineNoModelManyToMany__Preload(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsInlineNoModelBenchmarkM2MSource{}).
		Select("*").
		Preload(queries.NoJoins("Target")).
		Limit(M2M_SOURCES_COUNT * 2)

	var rowLen, rows, err = qs.IterAll()

	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}

	if rowLen != M2M_SOURCES_COUNT {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, rowLen)
	}

	for row, err := range rows {
		if err != nil {
			t.Fatalf("error while querying objects: %v", err)
		}
		relLen := len(row.Object.Target.AsList())
		if relLen != M2M_TARGETS_PER_SOURCE {
			t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
		}
	}
}

func TestFastAttrsInlineNoModelQuerySetManyToMany__NoPreload(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsInlineNoModelBenchmarkM2MSource{}).
		Select("*").
		Limit(M2M_SOURCES_COUNT * 2)

	var rowLen, _, err = qs.IterAll()

	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}

	if rowLen != M2M_SOURCES_COUNT {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, rowLen)
	}
}

func TestFastAttrsInlineNoModelQuerySetManyToMany__Select(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsInlineNoModelBenchmarkM2MSource{}).
		Select("*", "Target.*").
		Limit(TOTAL_M2M_THROUGHS)

	var rowLen, rows, err = qs.IterAll()

	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}

	if rowLen != M2M_SOURCES_COUNT {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, rowLen)
	}

	for row, err := range rows {
		if err != nil {
			t.Fatalf("error while querying objects: %v", err)
		}

		relLen := len(row.Object.Target.AsList())
		if relLen != M2M_TARGETS_PER_SOURCE {
			t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
		}
	}
}

func TestFastAttrsInlineNoModelQuerySetManyToMany__Select__Deep(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsInlineNoModelBenchmarkM2MSource{}).
		Select("*", "Target.*", "Target.TargetReverse.*").
		Limit(TOTAL_M2M_THROUGHS * TOTAL_M2M_THROUGHS)

	var rowLen, rows, err = qs.IterAll()

	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}

	if rowLen != M2M_SOURCES_COUNT {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, rowLen)
	}

	for row, err := range rows {
		if err != nil {
			t.Fatalf("error while querying objects: %v", err)
		}

		lst := row.Object.Target.AsList()
		relLen := len(lst)
		if relLen != M2M_TARGETS_PER_SOURCE {
			t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
		}

		for _, target := range lst {
			relLen = len(target.Object.TargetReverse.AsList())
			if relLen != M2M_TARGETS_PER_SOURCE {
				t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
			}
		}
	}
}

func TestFastAttrsInlineNoModelQuerySetManyToMany__Preload__Deep(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsInlineNoModelBenchmarkM2MSource{}).
		Select("*").
		Preload(queries.NoJoins("Target")).
		Preload(queries.NoJoins("Target.TargetReverse")).
		Limit(TOTAL_M2M_THROUGHS * 2)

	var rowLen, rows, err = qs.IterAll()

	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}

	if rowLen != M2M_SOURCES_COUNT {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, rowLen)
	}

	for row, err := range rows {
		if err != nil {
			t.Fatalf("error while querying objects: %v", err)
		}

		lst := row.Object.Target.AsList()
		relLen := len(lst)
		if relLen != M2M_TARGETS_PER_SOURCE {
			t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
		}

		for _, target := range lst {
			relLen = len(target.Object.TargetReverse.AsList())
			if relLen != M2M_TARGETS_PER_SOURCE {
				t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
			}
		}
	}
}
