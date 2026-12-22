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
	fastSchemaO2OTargetSchema = &fattrs.Schema[*FastAttrsSchemaBenchmarkO2ONoThroughTarget]{
		TableName: "o2o_nt_target_bench",
		Make: func(s *fattrs.Setup[*FastAttrsSchemaBenchmarkO2ONoThroughTarget], m *FastAttrsSchemaBenchmarkO2ONoThroughTarget) {
			s.Field(&m.ID, fattrs.Config[*FastAttrsSchemaBenchmarkO2ONoThroughTarget, uint64]{
				Primary: true,
				Default: uint64(0),
			})
			s.Field(&m.Name)
			s.Field(&m.MainReverse, fattrs.Config[*FastAttrsSchemaBenchmarkO2ONoThroughTarget, *FastAttrsSchemaBenchmarkO2ONoThroughMain]{
				New: func() *FastAttrsSchemaBenchmarkO2ONoThroughMain {
					return &FastAttrsSchemaBenchmarkO2ONoThroughMain{}
				},
			})
		},
	}

	fastSchemaO2OMainSchema = &fattrs.Schema[*FastAttrsSchemaBenchmarkO2ONoThroughMain]{
		TableName: "o2o_nt_main_bench",
		Make: func(s *fattrs.Setup[*FastAttrsSchemaBenchmarkO2ONoThroughMain], m *FastAttrsSchemaBenchmarkO2ONoThroughMain) {
			s.Field(&m.ID, fattrs.Config[*FastAttrsSchemaBenchmarkO2ONoThroughMain, int32]{
				Primary: true,
				Default: int32(0),
			})
			s.Field(&m.Title)
			s.Field(&m.Target, fattrs.Config[*FastAttrsSchemaBenchmarkO2ONoThroughMain, *FastAttrsSchemaBenchmarkO2ONoThroughTarget]{
				Config: attrs.Config{
					Column:      "target_id",
					RelOneToOne: attrs.Relate(&FastAttrsSchemaBenchmarkO2ONoThroughTarget{}, "", nil),
					Attributes: map[string]interface{}{
						attrs.AttrReverseAliasKey: "MainReverse",
					},
					Default: fattrs.NULL{},
				},
			})
		},
	}
)

type FastAttrsSchemaBenchmarkO2ONoThroughTarget struct {
	ID          uint64
	Name        string
	MainReverse *FastAttrsSchemaBenchmarkO2ONoThroughMain
}

func (t *FastAttrsSchemaBenchmarkO2ONoThroughTarget) FieldDefs(ctx context.Context) attrs.Definitions {
	return fastSchemaO2OTargetSchema.Bind(ctx, t)
}

type FastAttrsSchemaBenchmarkO2ONoThroughMain struct {
	ID     int32
	Title  string
	Target *FastAttrsSchemaBenchmarkO2ONoThroughTarget
}

func (t *FastAttrsSchemaBenchmarkO2ONoThroughMain) FieldDefs(ctx context.Context) attrs.Definitions {
	return fastSchemaO2OMainSchema.Bind(ctx, t)
}

func BenchmarkFastAttrsSchemaQuerySetO2ONoThrough__Select(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkO2ONoThroughMain{}).
		WithContext(drivers.SetLogSQLContext(b.Context(), false)).
		Select("*", "Target.*").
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

func BenchmarkFastAttrsSchemaQuerySetO2ONoThrough__Preload(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkO2ONoThroughMain{}).
		WithContext(drivers.SetLogSQLContext(b.Context(), false)).
		Select("*").
		SelectRelated("Target").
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

func BenchmarkFastAttrsSchemaQuerySetO2ONoThrough__Select__Reverse(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkO2ONoThroughTarget{}).
		WithContext(drivers.SetLogSQLContext(b.Context(), false)).
		Select("*", "MainReverse.*").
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

func BenchmarkFastAttrsSchemaQuerySetO2ONoThrough__Preload__Reverse(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkO2ONoThroughTarget{}).
		WithContext(drivers.SetLogSQLContext(b.Context(), false)).
		Select("*").
		SelectRelated("MainReverse").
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

func TestFastAttrsSchemaQuerySetO2ONoThrough__Select(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkO2ONoThroughMain{}).
		WithContext(fast_o2oTestContext).
		Select("*", "Target.*").
		Limit(COUNT * 2)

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
		if row.Object.Target == nil {
			t.Fatalf("query returned nil related row")
		}
	}
}

func TestFastAttrsSchemaQuerySetO2ONoThrough__Preload(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkO2ONoThroughMain{}).
		WithContext(fast_o2oTestContext).
		Select("*").
		SelectRelated("Target").
		Limit(COUNT * 2)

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
		if row.Object.Target == nil {
			t.Fatalf("query returned nil related row")
		}
	}
}

func TestFastAttrsSchemaQuerySetO2ONoThrough__Select__Reverse(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkO2ONoThroughTarget{}).
		WithContext(fast_o2oTestContext).
		Select("*", "MainReverse.*").
		Limit(COUNT * 2)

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
		if row.Object.MainReverse == nil {
			t.Fatalf("query returned nil or empty related row")
		}
	}
}

func TestFastAttrsSchemaQuerySetO2ONoThrough__Preload__Reverse(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkO2ONoThroughTarget{}).
		WithContext(fast_o2oTestContext).
		Select("*").
		SelectRelated("MainReverse").
		Limit(COUNT * 2)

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
		if row.Object.MainReverse == nil {
			t.Fatalf("query returned nil or empty related row")
		}
	}
}

func TestFastAttrsSchemaQuerySetO2ONoThrough__Preload__Reverse__Deep(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsSchemaBenchmarkO2ONoThroughTarget{}).
		WithContext(fast_o2oTestContext).
		Select("*").
		SelectRelated("MainReverse", "MainReverse.Target").
		Limit(COUNT * 2)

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
		if row.Object.MainReverse == nil {
			t.Fatalf("query returned nil or empty related row")
		}
	}
}
