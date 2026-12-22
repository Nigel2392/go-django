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
	fast_schema_m2mRel = attrs.Relate(
		&FastAttrsSchemaBenchmarkM2MTarget{},
		"", &attrs.ThroughModel{
			This:   &FastAttrsSchemaBenchmarkM2MThrough{},
			Source: "SourceModel",
			Target: "TargetModel",
		},
	)

	fastSchemaM2MSourceSchema = &fattrs.Schema[*FastAttrsSchemaBenchmarkM2MSource]{
		TableName: "fast_m2m_source_bench",
		Make: func(s *fattrs.Setup[*FastAttrsSchemaBenchmarkM2MSource], m *FastAttrsSchemaBenchmarkM2MSource) {
			s.Field(&m.ID, fattrs.Config[*FastAttrsSchemaBenchmarkM2MSource, uint64]{
				Primary: true,
				Default: uint64(0),
			})
			s.Field(&m.Title)
			s.Field(&m.Target, fattrs.Config[*FastAttrsSchemaBenchmarkM2MSource, *queries.RelM2M[*FastAttrsSchemaBenchmarkM2MTarget, *FastAttrsSchemaBenchmarkM2MThrough]]{
				RelManyToMany: fast_schema_m2mRel,
				Attributes: map[string]interface{}{
					attrs.AttrReverseAliasKey: "TargetReverse",
				},
			})
		},
	}

	fastSchemaM2MTargetSchema = &fattrs.Schema[*FastAttrsSchemaBenchmarkM2MTarget]{
		TableName: "fast_m2m_target_bench",
		Make: func(s *fattrs.Setup[*FastAttrsSchemaBenchmarkM2MTarget], m *FastAttrsSchemaBenchmarkM2MTarget) {
			s.Field(&m.ID, fattrs.Config[*FastAttrsSchemaBenchmarkM2MTarget, uint64]{
				Primary: true,
			})
			s.Field(&m.Name)
			s.Field(&m.TargetReverse)
		},
	}

	fastSchemaM2MThroughSchema = &fattrs.Schema[*FastAttrsSchemaBenchmarkM2MThrough]{
		TableName: "fast_m2m_through_bench",
		Make: func(s *fattrs.Setup[*FastAttrsSchemaBenchmarkM2MThrough], m *FastAttrsSchemaBenchmarkM2MThrough) {
			s.Field(&m.ID, fattrs.Config[*FastAttrsSchemaBenchmarkM2MThrough, uint64]{
				Primary: true,
			})
			s.Field(&m.SourceModel, fattrs.Config[*FastAttrsSchemaBenchmarkM2MThrough, uint64]{
				Column: "source_id",
			})
			s.Field(&m.TargetModel, fattrs.Config[*FastAttrsSchemaBenchmarkM2MThrough, uint64]{
				Column: "target_id",
			})
		},
	}
)

type FastAttrsSchemaBenchmarkM2MSource struct {
	ID     uint64
	Title  string
	Target *queries.RelM2M[*FastAttrsSchemaBenchmarkM2MTarget, *FastAttrsSchemaBenchmarkM2MThrough]
}

func (m *FastAttrsSchemaBenchmarkM2MSource) FieldDefs(ctx context.Context) attrs.Definitions {
	return fastSchemaM2MSourceSchema.Bind(ctx, m)
}

type FastAttrsSchemaBenchmarkM2MTarget struct {
	ID            uint64
	Name          string
	TargetReverse *queries.RelM2M[attrs.Definer, attrs.Definer]
}

func (m *FastAttrsSchemaBenchmarkM2MTarget) FieldDefs(ctx context.Context) attrs.Definitions {
	return fastSchemaM2MTargetSchema.Bind(ctx, m)
}

type FastAttrsSchemaBenchmarkM2MThrough struct {
	ID          uint64
	SourceModel uint64
	TargetModel uint64
}

func (m *FastAttrsSchemaBenchmarkM2MThrough) FieldDefs(ctx context.Context) attrs.Definitions {
	return fastSchemaM2MThroughSchema.Bind(ctx, m)
}

func BenchmarkFastAttrsSchemaQuerySetManyToMany__NoPreload(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
		WithContext(drivers.SetLogSQLContext(b.Context(), false)).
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

func BenchmarkFastAttrsSchemaQuerySetManyToMany__Select(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
		WithContext(drivers.SetLogSQLContext(b.Context(), false)).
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

		var chk *FastAttrsSchemaBenchmarkM2MSource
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

func BenchmarkFastAttrsSchemaQuerySetManyToMany__Select__Deep(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
		WithContext(drivers.SetLogSQLContext(b.Context(), false)).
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

func BenchmarkFastAttrsSchemaQuerySetManyToMany__Preload(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
		WithContext(drivers.SetLogSQLContext(b.Context(), false)).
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

		var chk *FastAttrsSchemaBenchmarkM2MSource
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

func BenchmarkFastAttrsSchemaQuerySetManyToMany__Preload__Deep(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
		WithContext(drivers.SetLogSQLContext(b.Context(), false)).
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

		var chk *FastAttrsSchemaBenchmarkM2MSource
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
			var chkDst *FastAttrsSchemaBenchmarkM2MTarget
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

func TestFastAttrsSchemaQuerySetManyToMany__NoPreload(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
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

func TestFastAttrsSchemaQuerySetManyToMany__Select(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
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
		if relLen := len(row.Object.Target.AsList()); relLen != M2M_TARGETS_PER_SOURCE {
			t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
		}
	}
}

func TestFastAttrsSchemaQuerySetManyToMany__Select__Deep(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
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
		if len(lst) != M2M_TARGETS_PER_SOURCE {
			t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, len(lst))
		}
		for _, target := range lst {
			if relLen := len(target.Object.TargetReverse.AsList()); relLen != M2M_TARGETS_PER_SOURCE {
				t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
			}
		}
	}
}

func TestFastAttrsSchemaQuerySetManyToMany__Preload(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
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
		if relLen := len(row.Object.Target.AsList()); relLen != M2M_TARGETS_PER_SOURCE {
			t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
		}
	}
}

func TestFastAttrsSchemaQuerySetManyToMany__Preload__Deep(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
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
		if len(lst) != M2M_TARGETS_PER_SOURCE {
			t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, len(lst))
		}
		for _, target := range lst {
			if relLen := len(target.Object.TargetReverse.AsList()); relLen != M2M_TARGETS_PER_SOURCE {
				t.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
			}
		}
	}
}
