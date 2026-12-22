package benchmarks_test

import (
	"context"
	"fmt"
	"testing"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/fields"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
)

var (
	fast_nomodel_m2mRel = attrs.Relate(
		&FastAttrsNoModelBenchmarkM2MTarget{},
		"", &attrs.ThroughModel{
			This:   &FastAttrsNoModelBenchmarkM2MThrough{},
			Source: "SourceModel",
			Target: "TargetModel",
		},
	)
)

func init() {
	fattrs.RegisterModel(func(addField func(string, fattrs.FieldConfig[*FastAttrsNoModelBenchmarkM2MSource])) {
		addField("ID", fattrs.FieldConfig[*FastAttrsNoModelBenchmarkM2MSource]{
			Config:   *fast_fldCnfPrimary,
			GetValue: func(obj *FastAttrsNoModelBenchmarkM2MSource) interface{} { return obj.ID },
			SetValue: func(obj *FastAttrsNoModelBenchmarkM2MSource, value any) error {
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
		})
		addField("Title", fattrs.FieldConfig[*FastAttrsNoModelBenchmarkM2MSource]{
			GetValue: func(obj *FastAttrsNoModelBenchmarkM2MSource) interface{} { return obj.Title },
			SetValue: func(obj *FastAttrsNoModelBenchmarkM2MSource, value any) error {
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
		})
	})

	fattrs.RegisterModel(func(addField func(string, fattrs.FieldConfig[*FastAttrsNoModelBenchmarkM2MTarget])) {
		addField("ID", fattrs.FieldConfig[*FastAttrsNoModelBenchmarkM2MTarget]{
			Config:   *fast_fldCnfPrimary,
			GetValue: func(obj *FastAttrsNoModelBenchmarkM2MTarget) interface{} { return obj.ID },
			SetValue: func(obj *FastAttrsNoModelBenchmarkM2MTarget, value any) error {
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
		})
		addField("Name", fattrs.FieldConfig[*FastAttrsNoModelBenchmarkM2MTarget]{
			GetValue: func(obj *FastAttrsNoModelBenchmarkM2MTarget) interface{} { return obj.Name },
			SetValue: func(obj *FastAttrsNoModelBenchmarkM2MTarget, value any) error {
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
		})
	})

	fattrs.RegisterModel(func(addField func(string, fattrs.FieldConfig[*FastAttrsNoModelBenchmarkM2MThrough])) {
		addField("ID", fattrs.FieldConfig[*FastAttrsNoModelBenchmarkM2MThrough]{
			Config:   *fast_fldCnfPrimary,
			GetValue: func(obj *FastAttrsNoModelBenchmarkM2MThrough) interface{} { return obj.ID },
			SetValue: func(obj *FastAttrsNoModelBenchmarkM2MThrough, value any) error {
				switch v := value.(type) {
				case uint64:
					obj.ID = v
				case int64:
					obj.ID = uint64(v)
				case int:
					obj.ID = uint64(v)
				}
				return nil
			},
			Default: uint64(0),
		})
		addField("SourceModel", fattrs.FieldConfig[*FastAttrsNoModelBenchmarkM2MThrough]{
			Config:   *fast_fldCnfSrcId,
			GetValue: func(obj *FastAttrsNoModelBenchmarkM2MThrough) interface{} { return obj.SourceModel },
			SetValue: func(obj *FastAttrsNoModelBenchmarkM2MThrough, value any) error {
				switch v := value.(type) {
				case uint64:
					obj.SourceModel = v
				case int64:
					obj.SourceModel = uint64(v)
				case int:
					obj.SourceModel = uint64(v)
				}
				return nil
			},
			Default: uint64(0),
		})
		addField("TargetModel", fattrs.FieldConfig[*FastAttrsNoModelBenchmarkM2MThrough]{
			Config:   *fast_fldCnfTargetId,
			GetValue: func(obj *FastAttrsNoModelBenchmarkM2MThrough) interface{} { return obj.TargetModel },
			SetValue: func(obj *FastAttrsNoModelBenchmarkM2MThrough, value any) error {
				switch v := value.(type) {
				case uint64:
					obj.TargetModel = v
				case int64:
					obj.TargetModel = uint64(v)
				case int:
					obj.TargetModel = uint64(v)
				}
				return nil
			},
			Default: uint64(0),
		})
	})
}

// -------------------------------------------------------------------------
// MANY-TO-MANY MODELS (NO EMBEDDED models.Model)
// -------------------------------------------------------------------------

type FastAttrsNoModelBenchmarkM2MSource struct {
	ID     uint64
	Title  string
	Target *queries.RelM2M[*FastAttrsNoModelBenchmarkM2MTarget, *FastAttrsNoModelBenchmarkM2MThrough]
}

func (m *FastAttrsNoModelBenchmarkM2MSource) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*FastAttrsNoModelBenchmarkM2MSource, attrs.Field](ctx, m,
		fattrs.NewField(m, "ID", nil),
		fattrs.NewField(m, "Title", nil),
		fields.NewManyToManyField[*queries.RelM2M[*FastAttrsNoModelBenchmarkM2MTarget, *FastAttrsNoModelBenchmarkM2MThrough]](m, "Target", &fields.FieldConfig{
			ScanTo:      &m.Target,
			ReverseName: "TargetReverse",
			Rel:         fast_nomodel_m2mRel,
		}),
	).WithTableName("fast_m2m_source_bench")
}

type FastAttrsNoModelBenchmarkM2MTarget struct {
	ID            uint64
	Name          string
	TargetReverse *queries.RelM2M[attrs.Definer, attrs.Definer]
}

func (m *FastAttrsNoModelBenchmarkM2MTarget) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*FastAttrsNoModelBenchmarkM2MTarget, attrs.Field](ctx, m,
		fattrs.NewField(m, "ID", nil),
		fattrs.NewField(m, "Name", nil),
		fattrs.Field(m, "TargetReverse", &m.TargetReverse, func() fattrs.PtrFieldConfig[*FastAttrsNoModelBenchmarkM2MTarget, *queries.RelM2M[attrs.Definer, attrs.Definer]] {
			return fattrs.PtrFieldConfig[*FastAttrsNoModelBenchmarkM2MTarget, *queries.RelM2M[attrs.Definer, attrs.Definer]]{}
		}),
	).WithTableName("fast_m2m_target_bench")
}

type FastAttrsNoModelBenchmarkM2MThrough struct {
	ID          uint64
	SourceModel uint64
	TargetModel uint64
}

func (m *FastAttrsNoModelBenchmarkM2MThrough) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*FastAttrsNoModelBenchmarkM2MThrough, attrs.Field](ctx, m,
		fattrs.NewField(m, "ID", nil),
		fattrs.NewField(m, "SourceModel", nil),
		fattrs.NewField(m, "TargetModel", nil),
	).WithTableName("fast_m2m_through_bench")
}

// -------------------------------------------------------------------------
// MANY-TO-MANY BENCHMARKS
// -------------------------------------------------------------------------

func BenchmarkFastAttrsNoModelQuerySetManyToMany__NoPreload(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkM2MSource{}).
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

func BenchmarkFastAttrsNoModelQuerySetManyToMany__Select(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkM2MSource{}).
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

		var chk *FastAttrsNoModelBenchmarkM2MSource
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

func BenchmarkFastAttrsNoModelQuerySetManyToMany__Select__Deep(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkM2MSource{}).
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

func BenchmarkFastAttrsNoModelQuerySetManyToMany__Preload(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkM2MSource{}).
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

		var chk *FastAttrsNoModelBenchmarkM2MSource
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

func BenchmarkFastAttrsNoModelQuerySetManyToMany__Preload__Deep(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkM2MSource{}).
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

		var chk *FastAttrsNoModelBenchmarkM2MSource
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
			var chkDst *FastAttrsNoModelBenchmarkM2MTarget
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

func TestFastAttrsNoModelManyToMany__Preload(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkM2MSource{}).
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

func TestFastAttrsNoModelQuerySetManyToMany__NoPreload(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkM2MSource{}).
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

func TestFastAttrsNoModelQuerySetManyToMany__Select(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkM2MSource{}).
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

func TestFastAttrsNoModelQuerySetManyToMany__Select__Deep(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkM2MSource{}).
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

func TestFastAttrsNoModelQuerySetManyToMany__Preload__Deep(t *testing.T) {
	var qs = queries.
		GetQuerySet(&FastAttrsNoModelBenchmarkM2MSource{}).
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
