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
	fastSchemaM2MSourceSchema = &fattrs.Schema[*FastAttrsSchemaBenchmarkM2MSource]{
		TableName: "fast_m2m_source_bench",
		Make: func(s *fattrs.Setup[*FastAttrsSchemaBenchmarkM2MSource], m *FastAttrsSchemaBenchmarkM2MSource) {
			s.Field(&m.ID, fattrs.Config[*FastAttrsSchemaBenchmarkM2MSource, uint64]{
				Primary: true,
				Default: uint64(0),
			})
			s.Field(&m.Title)
			s.ManyToMany(&m.Target, fastSchemaM2MTargetSchema, fastSchemaM2MThroughSchema, "SourceModel", "TargetModel", fattrs.Config[*FastAttrsSchemaBenchmarkM2MSource, *queries.RelM2M[*FastAttrsSchemaBenchmarkM2MTarget, *FastAttrsSchemaBenchmarkM2MThrough]]{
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
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		var rows, err = queries.
			GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
			WithContext(ctx).
			Select("*").
			Limit(M2M_SOURCES_COUNT * 2).
			All()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if len(rows) != M2M_SOURCES_COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, len(rows))
		}
	}
}

// Repeated targets have distinct forward links but share the results of the
// reverse preload. Match by ID so this also tests unordered query results.
func TestSchemaPreloadSharedTarget(t *testing.T) {
	rows, err := queries.GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
		Select("*").
		Preload("Target", "Target.TargetReverse").
		All()
	if err != nil {
		t.Fatal(err)
	}

	seen := make(map[uint64]*FastAttrsSchemaBenchmarkM2MTarget)
	for _, row := range rows {
		for _, link := range row.Object.Target.AsList() {
			target, through := link.Object, link.ThroughObject
			if through == nil || through.SourceModel != row.Object.ID || through.TargetModel != target.ID {
				t.Fatalf("incorrect through model for %d -> %d: %+v", row.Object.ID, target.ID, through)
			}
			first := seen[target.ID]
			if first == nil {
				seen[target.ID] = target
				continue
			}
			if first == target {
				t.Fatalf("target %d was shared across different forward links", target.ID)
			}
			a, b := first.TargetReverse.AsList(), target.TargetReverse.AsList()
			if len(a) != M2M_TARGETS_PER_SOURCE || len(b) != len(a) {
				t.Fatalf("unexpected reverse counts %d and %d", len(a), len(b))
			}
			for i := range a {
				if a[i].Object != b[i].Object || a[i].ThroughObject != b[i].ThroughObject {
					t.Fatalf("reverse link %d of target %d was scanned twice", i, target.ID)
				}
			}
			return
		}
	}
	t.Fatal("expected at least one target shared by two sources")
}

func BenchmarkFastAttrsSchemaQuerySetManyToMany__Select(b *testing.B) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		var rows, err = queries.
			GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
			WithContext(ctx).
			Select("*", "Target.*").
			Limit(TOTAL_M2M_THROUGHS).
			All()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if len(rows) != M2M_SOURCES_COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, len(rows))
		}
		relLen := len(rows[0].Object.Target.AsList())
		if relLen != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
		}
	}
}

func BenchmarkFastAttrsSchemaQuerySetManyToMany__Select__Deep(b *testing.B) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		var rows, err = queries.
			GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
			WithContext(ctx).
			Select("*", "Target.*", "Target.TargetReverse.*").
			Limit(TOTAL_M2M_THROUGHS * TOTAL_M2M_THROUGHS).
			All()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if len(rows) != M2M_SOURCES_COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, len(rows))
		}
	}
}

func BenchmarkFastAttrsSchemaQuerySetManyToMany__Preload(b *testing.B) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		var rows, err = queries.
			GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
			WithContext(ctx).
			Select("*").
			Preload("Target").
			Limit(M2M_SOURCES_COUNT * 2).
			All()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if len(rows) != M2M_SOURCES_COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, len(rows))
		}
		relLen := len(rows[0].Object.Target.AsList())
		if relLen != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, relLen)
		}
	}
}

func BenchmarkFastAttrsSchemaQuerySetManyToMany__Preload__Deep(b *testing.B) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		var rows, err = queries.
			GetQuerySet(&FastAttrsSchemaBenchmarkM2MSource{}).
			WithContext(ctx).
			Select("*").
			Preload("Target", "Target.TargetReverse").
			Limit(M2M_SOURCES_COUNT * 2).
			All()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if len(rows) != M2M_SOURCES_COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", M2M_SOURCES_COUNT, len(rows))
		}

		lst := rows[0].Object.Target.AsList()
		if len(lst) != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("query returned incorrect number of related rows, wanted: %d, got: %d", M2M_TARGETS_PER_SOURCE, len(lst))
		}

		if M2M_TARGETS_COUNT > 0 && M2M_TARGETS_PER_SOURCE > 0 {
			relLen := len(lst[0].Object.TargetReverse.AsList())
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
