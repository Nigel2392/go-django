package benchmarks_test

import (
	"context"
	"fmt"
	"testing"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/fields"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
)

// EmbedderNameMixin supplies the Name field via FieldEmbedders and binds its owner via SetupEmbedded.
type EmbedderNameMixin[Owner attrs.Definer] struct {
	owner Owner
	Name  string
}

func (m *EmbedderNameMixin[Owner]) SetupEmbedded(ctx context.Context, owner Owner) error {
	m.owner = owner
	return nil
}

func (m *EmbedderNameMixin[Owner]) EmbedderNameMixinFields(ctx context.Context, owner Owner, fields attrs.FieldMap) error {
	fields.Set("Name", fattrs.NewField(owner, "Name", func() fattrs.FieldConfig[Owner] {
		return fattrs.FieldConfig[Owner]{
			Config:   attrs.Config{},
			GetValue: func(Owner) interface{} { return m.Name },
			SetValue: func(_ Owner, value any) error {
				switch v := value.(type) {
				case string:
					m.Name = v
				case []byte:
					m.Name = string(v)
				default:
					return fmt.Errorf("invalid Name type %T: %v", value, value)
				}
				return nil
			},
			Default: "",
		}
	}))
	return nil
}

// EmbedderBooksMixin supplies the Books reverse FK field via FieldEmbedders and binds its owner via SetupEmbedded.
type EmbedderBooksMixin[Owner attrs.Definer] struct {
	owner Owner
	Books *queries.RelRevFK[attrs.Definer]
}

func (m *EmbedderBooksMixin[Owner]) SetupEmbedded(ctx context.Context, owner Owner) error {
	m.owner = owner
	return nil
}

func (m *EmbedderBooksMixin[Owner]) EmbedderBooksMixinFields(ctx context.Context, owner Owner, fields attrs.FieldMap) error {
	fields.Set("Books", fattrs.Field(owner, "Books", &m.Books, func() fattrs.PtrFieldConfig[Owner, *queries.RelRevFK[attrs.Definer]] {
		return fattrs.PtrFieldConfig[Owner, *queries.RelRevFK[attrs.Definer]]{}
	}))
	return nil
}

// EmbedderTitleMixin supplies the Title field via FieldEmbedders and binds its owner via SetupEmbedded.
type EmbedderTitleMixin[Owner attrs.Definer] struct {
	owner Owner
	Title string
}

func (m *EmbedderTitleMixin[Owner]) SetupEmbedded(ctx context.Context, owner Owner) error {
	m.owner = owner
	return nil
}

func (m *EmbedderTitleMixin[Owner]) EmbedderTitleMixinFields(ctx context.Context, owner Owner, fields attrs.FieldMap) error {
	fields.Set("Title", fattrs.NewField(owner, "Title", func() fattrs.FieldConfig[Owner] {
		return fattrs.FieldConfig[Owner]{
			Config:   attrs.Config{},
			GetValue: func(Owner) interface{} { return m.Title },
			SetValue: func(_ Owner, value any) error {
				switch v := value.(type) {
				case string:
					m.Title = v
				case []byte:
					m.Title = string(v)
				default:
					return fmt.Errorf("invalid Title type %T: %v", value, value)
				}
				return nil
			},
			Default: "",
		}
	}))
	return nil
}

// FastAttrsEmbedderNoModelAuthor shadows FastAttrsNoModelBenchmarkAuthor using FieldEmbedders + SetupEmbedded mixins.
type FastAttrsEmbedderNoModelAuthor struct {
	EmbedderNameMixin[*FastAttrsEmbedderNoModelAuthor]
	EmbedderBooksMixin[*FastAttrsEmbedderNoModelAuthor]
	ID int
}

func (a *FastAttrsEmbedderNoModelAuthor) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*FastAttrsEmbedderNoModelAuthor, attrs.Field](ctx, a,
		fattrs.NewField(a, "ID", func() fattrs.FieldConfig[*FastAttrsEmbedderNoModelAuthor] {
			return fattrs.FieldConfig[*FastAttrsEmbedderNoModelAuthor]{
				Config:   *fast_fldCnfPrimary,
				GetValue: func(obj *FastAttrsEmbedderNoModelAuthor) interface{} { return obj.ID },
				SetValue: func(obj *FastAttrsEmbedderNoModelAuthor, value any) error {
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
	).WithTableName("author_bench")
}

var fast_fldCnfRelAuthorEmbedderNoModel = attrs.Config{
	Column:        "author_id",
	RelForeignKey: attrs.Relate(&FastAttrsEmbedderNoModelAuthor{}, "", nil),
	Attributes: map[string]interface{}{
		attrs.AttrReverseAliasKey: "Books",
	},
}

// FastAttrsEmbedderNoModelBook shadows FastAttrsNoModelBenchmarkBook using FieldEmbedders + SetupEmbedded mixins.
type FastAttrsEmbedderNoModelBook struct {
	EmbedderTitleMixin[*FastAttrsEmbedderNoModelBook]
	ID     uint64
	Author *FastAttrsEmbedderNoModelAuthor
}

func (b *FastAttrsEmbedderNoModelBook) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*FastAttrsEmbedderNoModelBook, attrs.Field](ctx, b,
		fattrs.NewField(b, "ID", func() fattrs.FieldConfig[*FastAttrsEmbedderNoModelBook] {
			return fattrs.FieldConfig[*FastAttrsEmbedderNoModelBook]{
				Config:   *fast_fldCnfPrimary,
				GetValue: func(obj *FastAttrsEmbedderNoModelBook) interface{} { return obj.ID },
				SetValue: func(obj *FastAttrsEmbedderNoModelBook, value any) error {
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
		fattrs.NewField(b, "Author", func() fattrs.FieldConfig[*FastAttrsEmbedderNoModelBook] {
			return fattrs.FieldConfig[*FastAttrsEmbedderNoModelBook]{
				Config:   fast_fldCnfRelAuthorEmbedderNoModel,
				GetValue: func(obj *FastAttrsEmbedderNoModelBook) interface{} { return obj.Author },
				SetValue: func(obj *FastAttrsEmbedderNoModelBook, value any) error {
					switch v := value.(type) {
					case int64:
						obj.Author = &FastAttrsEmbedderNoModelAuthor{ID: int(v)}
					case *FastAttrsEmbedderNoModelAuthor:
						obj.Author = v
					default:
						return errors.TypeMismatch.Wrapf("%T does not match expected author type", value)
					}
					return nil
				},
				Default: fattrs.NULL{},
			}
		}),
	).WithTableName("book_bench")
}

// FastAttrsEmbedderModelAuthor shadows FastAttrsBenchmarkAuthorModel with models.Model + FieldEmbedders + SetupEmbedded.
type FastAttrsEmbedderModelAuthor struct {
	models.Model
	EmbedderNameMixin[*FastAttrsEmbedderModelAuthor]
	ID    int
	Books *queries.RelRevFK[attrs.Definer]
}

func (a *FastAttrsEmbedderModelAuthor) FieldDefs(ctx context.Context) attrs.Definitions {
	return a.Model.Define(ctx, a,
		fattrs.NewField(a, "ID", func() fattrs.FieldConfig[*FastAttrsEmbedderModelAuthor] {
			return fattrs.FieldConfig[*FastAttrsEmbedderModelAuthor]{
				Config:   *fast_fldCnfPrimary,
				GetValue: func(obj *FastAttrsEmbedderModelAuthor) interface{} { return obj.ID },
				SetValue: func(obj *FastAttrsEmbedderModelAuthor, value any) error {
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
	).WithTableName("author_bench")
}

var fast_fldCnfRelAuthorEmbedderModel = attrs.Config{
	Column:        "author_id",
	RelForeignKey: attrs.Relate(&FastAttrsEmbedderModelAuthor{}, "", nil),
	Attributes: map[string]interface{}{
		attrs.AttrReverseAliasKey: "Books",
	},
}

// FastAttrsEmbedderModelBook shadows FastAttrsBenchmarkBookModel with models.Model + FieldEmbedders + SetupEmbedded.
type FastAttrsEmbedderModelBook struct {
	models.Model
	EmbedderTitleMixin[*FastAttrsEmbedderModelBook]
	ID     uint64
	Author *FastAttrsEmbedderModelAuthor
}

func (b *FastAttrsEmbedderModelBook) FieldDefs(ctx context.Context) attrs.Definitions {
	return b.Model.Define(ctx, b,
		fattrs.NewField(b, "ID", func() fattrs.FieldConfig[*FastAttrsEmbedderModelBook] {
			return fattrs.FieldConfig[*FastAttrsEmbedderModelBook]{
				Config:   *fast_fldCnfPrimary,
				GetValue: func(obj *FastAttrsEmbedderModelBook) interface{} { return obj.ID },
				SetValue: func(obj *FastAttrsEmbedderModelBook, value any) error {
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
		fattrs.NewField(b, "Author", func() fattrs.FieldConfig[*FastAttrsEmbedderModelBook] {
			return fattrs.FieldConfig[*FastAttrsEmbedderModelBook]{
				Config:   fast_fldCnfRelAuthorEmbedderModel,
				GetValue: func(obj *FastAttrsEmbedderModelBook) interface{} { return obj.Author },
				SetValue: func(obj *FastAttrsEmbedderModelBook, value any) error {
					switch v := value.(type) {
					case int64:
						obj.Author = &FastAttrsEmbedderModelAuthor{ID: int(v)}
					case *FastAttrsEmbedderModelAuthor:
						obj.Author = v
					default:
						return errors.TypeMismatch.Wrapf("%T does not match expected author type", value)
					}
					return nil
				},
				Default: fattrs.NULL{},
			}
		}),
	).WithTableName("book_bench")
}

func BenchmarkFastAttrsEmbedderNoModelForeignKeys__NoPreload__Authors(b *testing.B) {
	b.StopTimer()
	qs := queries.
		GetQuerySet(&FastAttrsEmbedderNoModelAuthor{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Limit(COUNT * 2)
	b.StartTimer()
	b.ResetTimer()
	for b.Loop() {
		rowLen, _, err := qs.IterAll()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if rowLen != COUNT {
			b.Fatalf("query returned %d rows, want %d", rowLen, COUNT)
		}
	}
}

func BenchmarkFastAttrsEmbedderNoModelForeignKeys__Select__OneToX(b *testing.B) {
	b.StopTimer()
	qs := queries.
		GetQuerySet(&FastAttrsEmbedderNoModelAuthor{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*", "Books.*").
		Limit(TOTAL_COUNT * 2)
	b.StartTimer()
	b.ResetTimer()
	for b.Loop() {
		rowLen, rows, err := qs.IterAll()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if rowLen != COUNT {
			b.Fatalf("query returned %d rows, want %d", rowLen, COUNT)
		}
		for row, err := range rows {
			if err != nil {
				b.Fatalf("error while querying objects: %v", err)
			}
			if len(row.Object.Books.AsList()) != BOOKS_PER_AUTHOR {
				b.Fatalf("unexpected related count: %d", len(row.Object.Books.AsList()))
			}
			break
		}
	}
}

func BenchmarkFastAttrsEmbedderNoModelForeignKeys__Preload__OneToX(b *testing.B) {
	b.StopTimer()
	qs := queries.
		GetQuerySet(&FastAttrsEmbedderNoModelAuthor{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Preload("Books").
		Limit(TOTAL_COUNT * 2)
	b.StartTimer()
	b.ResetTimer()
	for b.Loop() {
		rowLen, rows, err := qs.IterAll()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if rowLen != COUNT {
			b.Fatalf("query returned %d rows, want %d", rowLen, COUNT)
		}
		for row, err := range rows {
			if err != nil {
				b.Fatalf("error while querying objects: %v", err)
			}
			if len(row.Object.Books.AsList()) != BOOKS_PER_AUTHOR {
				b.Fatalf("unexpected related count: %d", len(row.Object.Books.AsList()))
			}
			break
		}
	}
}

func BenchmarkFastAttrsEmbedderModelForeignKeys__NoPreload__Authors(b *testing.B) {
	b.StopTimer()
	qs := queries.
		GetQuerySet(&FastAttrsEmbedderModelAuthor{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Limit(COUNT * 2)
	b.StartTimer()
	b.ResetTimer()
	for b.Loop() {
		rowLen, _, err := qs.IterAll()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if rowLen != COUNT {
			b.Fatalf("query returned %d rows, want %d", rowLen, COUNT)
		}
	}
}

func BenchmarkFastAttrsEmbedderModelForeignKeys__Select__OneToX(b *testing.B) {
	b.StopTimer()
	qs := queries.
		GetQuerySet(&FastAttrsEmbedderModelAuthor{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*", "Books.*").
		Limit(TOTAL_COUNT * 2)
	b.StartTimer()
	b.ResetTimer()
	for b.Loop() {
		rowLen, rows, err := qs.IterAll()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if rowLen != COUNT {
			b.Fatalf("query returned %d rows, want %d", rowLen, COUNT)
		}
		for row, err := range rows {
			if err != nil {
				b.Fatalf("error while querying objects: %v", err)
			}
			if len(row.Object.Books.AsList()) != BOOKS_PER_AUTHOR {
				b.Fatalf("unexpected related count: %d", len(row.Object.Books.AsList()))
			}
			break
		}
	}
}

func BenchmarkFastAttrsEmbedderModelForeignKeys__Preload__OneToX(b *testing.B) {
	b.StopTimer()
	qs := queries.
		GetQuerySet(&FastAttrsEmbedderModelAuthor{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Preload("Books").
		Limit(TOTAL_COUNT * 2)
	b.StartTimer()
	b.ResetTimer()
	for b.Loop() {
		rowLen, rows, err := qs.IterAll()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if rowLen != COUNT {
			b.Fatalf("query returned %d rows, want %d", rowLen, COUNT)
		}
		for row, err := range rows {
			if err != nil {
				b.Fatalf("error while querying objects: %v", err)
			}
			if len(row.Object.Books.AsList()) != BOOKS_PER_AUTHOR {
				b.Fatalf("unexpected related count: %d", len(row.Object.Books.AsList()))
			}
			break
		}
	}
}

// -------------------------------------------------------------------------
// EMBEDDER MANY-TO-MANY MODELS (shadows FastAttrsBenchmarkM2M*)
// -------------------------------------------------------------------------

var fast_embedderM2MRel = attrs.Relate(
	&FastAttrsEmbedderM2MTarget{},
	"", &attrs.ThroughModel{
		This:   &FastAttrsEmbedderM2MThrough{},
		Source: "SourceModel",
		Target: "TargetModel",
	},
)

type FastAttrsEmbedderM2MSource struct {
	models.Model
	EmbedderTitleMixin[*FastAttrsEmbedderM2MSource]
	ID     uint64
	Target *queries.RelM2M[*FastAttrsEmbedderM2MTarget, *FastAttrsEmbedderM2MThrough]
}

func (m *FastAttrsEmbedderM2MSource) FieldDefs(ctx context.Context) attrs.Definitions {
	return m.Model.Define(ctx, m,
		fattrs.NewField(m, "ID", func() fattrs.FieldConfig[*FastAttrsEmbedderM2MSource] {
			return fattrs.FieldConfig[*FastAttrsEmbedderM2MSource]{
				Config:   *fast_fldCnfPrimary,
				GetValue: func(obj *FastAttrsEmbedderM2MSource) interface{} { return obj.ID },
				SetValue: func(obj *FastAttrsEmbedderM2MSource, value any) error {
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
		fields.NewManyToManyField[*queries.RelM2M[*FastAttrsEmbedderM2MTarget, *FastAttrsEmbedderM2MThrough]](m, "Target", &fields.FieldConfig{
			ScanTo:      &m.Target,
			ReverseName: "TargetReverse",
			Rel:         fast_embedderM2MRel,
		}),
	).WithTableName("fast_m2m_source_bench")
}

type FastAttrsEmbedderM2MTarget struct {
	models.Model
	EmbedderNameMixin[*FastAttrsEmbedderM2MTarget]
	ID            uint64
	TargetReverse *queries.RelM2M[attrs.Definer, attrs.Definer]
}

func (m *FastAttrsEmbedderM2MTarget) FieldDefs(ctx context.Context) attrs.Definitions {
	return m.Model.Define(ctx, m,
		fattrs.NewField(m, "ID", func() fattrs.FieldConfig[*FastAttrsEmbedderM2MTarget] {
			return fattrs.FieldConfig[*FastAttrsEmbedderM2MTarget]{
				Config:   *fast_fldCnfPrimary,
				GetValue: func(obj *FastAttrsEmbedderM2MTarget) interface{} { return obj.ID },
				SetValue: func(obj *FastAttrsEmbedderM2MTarget, value any) error {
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
	).WithTableName("fast_m2m_target_bench")
}

type FastAttrsEmbedderM2MThrough struct {
	ID          uint64
	SourceModel uint64
	TargetModel uint64
}

func (m *FastAttrsEmbedderM2MThrough) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		fattrs.NewField(m, "ID", func() fattrs.FieldConfig[*FastAttrsEmbedderM2MThrough] {
			return fattrs.FieldConfig[*FastAttrsEmbedderM2MThrough]{
				Config:   *fast_fldCnfPrimary,
				GetValue: func(obj *FastAttrsEmbedderM2MThrough) interface{} { return obj.ID },
				SetValue: func(obj *FastAttrsEmbedderM2MThrough, value any) error {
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
			}
		}),
		fattrs.NewField(m, "SourceModel", func() fattrs.FieldConfig[*FastAttrsEmbedderM2MThrough] {
			return fattrs.FieldConfig[*FastAttrsEmbedderM2MThrough]{
				Config:   *fast_fldCnfSrcId,
				GetValue: func(obj *FastAttrsEmbedderM2MThrough) interface{} { return obj.SourceModel },
				SetValue: func(obj *FastAttrsEmbedderM2MThrough, value any) error {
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
			}
		}),
		fattrs.NewField(m, "TargetModel", func() fattrs.FieldConfig[*FastAttrsEmbedderM2MThrough] {
			return fattrs.FieldConfig[*FastAttrsEmbedderM2MThrough]{
				Config:   *fast_fldCnfTargetId,
				GetValue: func(obj *FastAttrsEmbedderM2MThrough) interface{} { return obj.TargetModel },
				SetValue: func(obj *FastAttrsEmbedderM2MThrough, value any) error {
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
			}
		}),
	).WithTableName("fast_m2m_through_bench")
}

func BenchmarkFastAttrsEmbedderQuerySetManyToMany__Select__Deep(b *testing.B) {
	b.StopTimer()
	qs := queries.
		GetQuerySet(&FastAttrsEmbedderM2MSource{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*", "Target.*", "Target.TargetReverse.*").
		Limit(TOTAL_M2M_THROUGHS * TOTAL_M2M_THROUGHS)
	b.StartTimer()
	b.ResetTimer()
	for b.Loop() {
		rowLen, _, err := qs.IterAll()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if rowLen != M2M_SOURCES_COUNT {
			b.Fatalf("query returned %d rows, want %d", rowLen, M2M_SOURCES_COUNT)
		}
	}
}

func BenchmarkFastAttrsEmbedderQuerySetManyToMany__Preload__Deep(b *testing.B) {
	b.StopTimer()
	qs := queries.
		GetQuerySet(&FastAttrsEmbedderM2MSource{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Preload("Target", "Target.TargetReverse").
		Limit(M2M_SOURCES_COUNT * 2)
	b.StartTimer()
	b.ResetTimer()
	for b.Loop() {
		rowLen, rows, err := qs.IterAll()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}
		if rowLen != M2M_SOURCES_COUNT {
			b.Fatalf("query returned %d rows, want %d", rowLen, M2M_SOURCES_COUNT)
		}
		var chk *FastAttrsEmbedderM2MSource
		for row, err := range rows {
			if err != nil {
				b.Fatalf("error while querying objects: %v", err)
			}
			chk = row.Object
			break
		}
		if relLen := len(chk.Target.AsList()); relLen != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("unexpected related count: %d, want %d", relLen, M2M_TARGETS_PER_SOURCE)
		}
	}
}
