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

type FastAttrsNoModelBenchmarkO2ONoThroughTarget struct {
	ID          uint64
	Name        string
	MainReverse *FastAttrsNoModelBenchmarkO2ONoThroughMain
}

func (t *FastAttrsNoModelBenchmarkO2ONoThroughTarget) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*FastAttrsNoModelBenchmarkO2ONoThroughTarget, attrs.Field](ctx, t,
		fattrs.NewField(t, "ID", func() fattrs.FieldConfig[*FastAttrsNoModelBenchmarkO2ONoThroughTarget] {
			return fattrs.FieldConfig[*FastAttrsNoModelBenchmarkO2ONoThroughTarget]{
				Config:   *fast_fldCnfPrimary,
				GetValue: func(obj *FastAttrsNoModelBenchmarkO2ONoThroughTarget) interface{} { return obj.ID },
				SetValue: func(obj *FastAttrsNoModelBenchmarkO2ONoThroughTarget, value any) error {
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
		fattrs.NewField(t, "Name", func() fattrs.FieldConfig[*FastAttrsNoModelBenchmarkO2ONoThroughTarget] {
			return fattrs.FieldConfig[*FastAttrsNoModelBenchmarkO2ONoThroughTarget]{
				Config:   attrs.Config{},
				GetValue: func(obj *FastAttrsNoModelBenchmarkO2ONoThroughTarget) interface{} { return obj.Name },
				SetValue: func(obj *FastAttrsNoModelBenchmarkO2ONoThroughTarget, value any) error {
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
		fattrs.Field(t, "MainReverse", &t.MainReverse, func() fattrs.PtrFieldConfig[*FastAttrsNoModelBenchmarkO2ONoThroughTarget, *FastAttrsNoModelBenchmarkO2ONoThroughMain] {
			return fattrs.PtrFieldConfig[*FastAttrsNoModelBenchmarkO2ONoThroughTarget, *FastAttrsNoModelBenchmarkO2ONoThroughMain]{
				New: func() *FastAttrsNoModelBenchmarkO2ONoThroughMain {
					return &FastAttrsNoModelBenchmarkO2ONoThroughMain{}
				},
			}
		}),
	).WithTableName("o2o_nt_target_bench")
}

type FastAttrsNoModelBenchmarkO2ONoThroughMain struct {
	ID     int32
	Title  string
	Target *FastAttrsNoModelBenchmarkO2ONoThroughTarget
}

func (t *FastAttrsNoModelBenchmarkO2ONoThroughMain) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*FastAttrsNoModelBenchmarkO2ONoThroughMain, attrs.Field](ctx, t,
		fattrs.NewField(t, "ID", func() fattrs.FieldConfig[*FastAttrsNoModelBenchmarkO2ONoThroughMain] {
			return fattrs.FieldConfig[*FastAttrsNoModelBenchmarkO2ONoThroughMain]{
				Config:   *fast_fldCnfPrimary,
				GetValue: func(obj *FastAttrsNoModelBenchmarkO2ONoThroughMain) interface{} { return obj.ID },
				SetValue: func(obj *FastAttrsNoModelBenchmarkO2ONoThroughMain, value any) error {
					switch v := value.(type) {
					case uint64:
						obj.ID = int32(v)
					case int64:
						obj.ID = int32(v)
					case int:
						obj.ID = int32(v)
					default:
						return fmt.Errorf("invalid ID type %T: %v", value, value)
					}
					return nil
				},
				Default: uint64(0),
			}
		}),
		fattrs.NewField(t, "Title", func() fattrs.FieldConfig[*FastAttrsNoModelBenchmarkO2ONoThroughMain] {
			return fattrs.FieldConfig[*FastAttrsNoModelBenchmarkO2ONoThroughMain]{
				Config:   attrs.Config{},
				GetValue: func(obj *FastAttrsNoModelBenchmarkO2ONoThroughMain) interface{} { return obj.Title },
				SetValue: func(obj *FastAttrsNoModelBenchmarkO2ONoThroughMain, value any) error {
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
		fattrs.NewField(t, "Target", func() fattrs.FieldConfig[*FastAttrsNoModelBenchmarkO2ONoThroughMain] {
			return fattrs.FieldConfig[*FastAttrsNoModelBenchmarkO2ONoThroughMain]{
				Config: attrs.Config{
					Column:      "target_id",
					RelOneToOne: attrs.Relate(&FastAttrsNoModelBenchmarkO2ONoThroughTarget{}, "", nil),
					Attributes: map[string]interface{}{
						attrs.AttrReverseAliasKey: "MainReverse",
					},
				},
				GetValue: func(obj *FastAttrsNoModelBenchmarkO2ONoThroughMain) interface{} {
					return obj.Target
				},
				SetValue: func(obj *FastAttrsNoModelBenchmarkO2ONoThroughMain, value any) error {
					switch v := value.(type) {
					case int64:
						obj.Target = &FastAttrsNoModelBenchmarkO2ONoThroughTarget{
							ID: uint64(v),
						}
					case *FastAttrsNoModelBenchmarkO2ONoThroughTarget:
						obj.Target = v
					default:
						return errors.TypeMismatch.Wrapf(
							"%T does not match expected target type",
							value,
						)
					}
					return nil
				},
				Default: fattrs.NULL{},
			}
		}),
	).WithTableName("o2o_nt_main_bench")
}

// BENCHMARKS

func BenchmarkFastAttrsNoModelQuerySetO2ONoThrough__Select(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkO2ONoThroughMain{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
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

func BenchmarkFastAttrsNoModelQuerySetO2ONoThrough__Preload(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkO2ONoThroughMain{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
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

func BenchmarkFastAttrsNoModelQuerySetO2ONoThrough__Select__Reverse(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkO2ONoThroughTarget{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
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

func BenchmarkFastAttrsNoModelQuerySetO2ONoThrough__Preload__Reverse(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkO2ONoThroughTarget{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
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

// TESTS

func TestFastAttrsNoModelQuerySetO2ONoThrough__Select(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkO2ONoThroughMain{}).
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

func TestFastAttrsNoModelQuerySetO2ONoThrough__Preload(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkO2ONoThroughMain{}).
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

func TestFastAttrsNoModelQuerySetO2ONoThrough__Select__Reverse(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkO2ONoThroughTarget{}).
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

func TestFastAttrsNoModelQuerySetO2ONoThrough__Preload__Reverse(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkO2ONoThroughTarget{}).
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

func TestFastAttrsNoModelQuerySetO2ONoThrough__Preload__Reverse__Deep(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkO2ONoThroughTarget{}).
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
