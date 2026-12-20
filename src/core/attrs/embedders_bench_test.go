package attrs_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
)

func emptyCfg[M attrs.Definer, V any]() fattrs.PtrFieldConfig[M, V] {
	return fattrs.PtrFieldConfig[M, V]{}
}

func primaryCfg[M attrs.Definer, V any]() fattrs.PtrFieldConfig[M, V] {
	return fattrs.PtrFieldConfig[M, V]{Primary: true}
}

// -----------------------------------------------------------------------------
// End-to-end attrs + embedders fixtures (modeling split sub-models)
// -----------------------------------------------------------------------------

type InitSub1 struct{ owner attrs.Definer }

func (s *InitSub1) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	s.owner = owner
	return nil
}

type InitSub2 struct{ owner attrs.Definer }

func (s *InitSub2) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	s.owner = owner
	return nil
}

type InitSub3 struct{ owner attrs.Definer }

func (s *InitSub3) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	s.owner = owner
	return nil
}

type InitSub4 struct{ owner attrs.Definer }

func (s *InitSub4) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	s.owner = owner
	return nil
}

type InitSub5 struct{ owner attrs.Definer }

func (s *InitSub5) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	s.owner = owner
	return nil
}

type InitSub6 struct{ owner attrs.Definer }

func (s *InitSub6) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	s.owner = owner
	return nil
}

// Field-contributing sub-models wired via attrs.FieldEmbedders ("<TypeName>Fields").
type FieldSub1 struct {
	Extra1 string
}

func (s *FieldSub1) FieldSub1Fields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	fields.Set("Extra1", fattrs.Field(owner, "Extra1", &s.Extra1, emptyCfg[attrs.Definer, string]))
	return nil
}

type FieldSub2 struct {
	Extra2 string
}

func (s *FieldSub2) FieldSub2Fields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	fields.Set("Extra2", fattrs.Field(owner, "Extra2", &s.Extra2, emptyCfg[attrs.Definer, string]))
	return nil
}

type FieldSub3 struct {
	Extra3 string
}

func (s *FieldSub3) FieldSub3Fields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	fields.Set("Extra3", fattrs.Field(owner, "Extra3", &s.Extra3, emptyCfg[attrs.Definer, string]))
	return nil
}

type FieldSub4 struct {
	Extra4 string
}

func (s *FieldSub4) FieldSub4Fields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	fields.Set("Extra4", fattrs.Field(owner, "Extra4", &s.Extra4, emptyCfg[attrs.Definer, string]))
	return nil
}

type FieldSub5 struct {
	Extra5 string
}

func (s *FieldSub5) FieldSub5Fields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	fields.Set("Extra5", fattrs.Field(owner, "Extra5", &s.Extra5, emptyCfg[attrs.Definer, string]))
	return nil
}

type FieldSub6 struct {
	Extra6 string
}

func (s *FieldSub6) FieldSub6Fields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	fields.Set("Extra6", fattrs.Field(owner, "Extra6", &s.Extra6, emptyCfg[attrs.Definer, string]))
	return nil
}

// Combined sub-models (both SetupEmbedded and FieldEmbedders, like rich mixins).
type FullSub1 struct {
	owner  attrs.Definer
	Extra1 string
}

func (s *FullSub1) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	s.owner = owner
	return nil
}

func (s *FullSub1) FullSub1Fields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	fields.Set("Extra1", fattrs.Field(owner, "Extra1", &s.Extra1, emptyCfg[attrs.Definer, string]))
	return nil
}

type FullSub2 struct {
	owner  attrs.Definer
	Extra2 string
}

func (s *FullSub2) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	s.owner = owner
	return nil
}

func (s *FullSub2) FullSub2Fields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	fields.Set("Extra2", fattrs.Field(owner, "Extra2", &s.Extra2, emptyCfg[attrs.Definer, string]))
	return nil
}

type FullSub3 struct {
	owner  attrs.Definer
	Extra3 string
}

func (s *FullSub3) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	s.owner = owner
	return nil
}

func (s *FullSub3) FullSub3Fields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	fields.Set("Extra3", fattrs.Field(owner, "Extra3", &s.Extra3, emptyCfg[attrs.Definer, string]))
	return nil
}

type FullSub4 struct {
	owner  attrs.Definer
	Extra4 string
}

func (s *FullSub4) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	s.owner = owner
	return nil
}

func (s *FullSub4) FullSub4Fields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	fields.Set("Extra4", fattrs.Field(owner, "Extra4", &s.Extra4, emptyCfg[attrs.Definer, string]))
	return nil
}

type FullSub5 struct {
	owner  attrs.Definer
	Extra5 string
}

func (s *FullSub5) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	s.owner = owner
	return nil
}

func (s *FullSub5) FullSub5Fields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	fields.Set("Extra5", fattrs.Field(owner, "Extra5", &s.Extra5, emptyCfg[attrs.Definer, string]))
	return nil
}

type FullSub6 struct {
	owner  attrs.Definer
	Extra6 string
}

func (s *FullSub6) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	s.owner = owner
	return nil
}

func (s *FullSub6) FullSub6Fields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	fields.Set("Extra6", fattrs.Field(owner, "Extra6", &s.Extra6, emptyCfg[attrs.Definer, string]))
	return nil
}

// Plain model (0 embedders).
type BenchPlainModel struct {
	ID    uint64
	Title string
	Slug  string
	Views int64
}

func (m *BenchPlainModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*BenchPlainModel, attrs.Field](ctx, m,
		fattrs.Field(m, "ID", &m.ID, primaryCfg[*BenchPlainModel, uint64]),
		fattrs.Field(m, "Title", &m.Title, emptyCfg[*BenchPlainModel, string]),
		fattrs.Field(m, "Slug", &m.Slug, emptyCfg[*BenchPlainModel, string]),
		fattrs.Field(m, "Views", &m.Views, emptyCfg[*BenchPlainModel, int64]),
	)
}

// Model implementing attrs.CanSetup directly (no embedder hooks).
type BenchDirectSetupModel struct {
	owner attrs.Definer
	ID    uint64
	Title string
	Slug  string
	Views int64
}

func (m *BenchDirectSetupModel) Setup(ctx context.Context) {
	m.owner = m
}

func (m *BenchDirectSetupModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*BenchDirectSetupModel, attrs.Field](ctx, m,
		fattrs.Field(m, "ID", &m.ID, primaryCfg[*BenchDirectSetupModel, uint64]),
		fattrs.Field(m, "Title", &m.Title, emptyCfg[*BenchDirectSetupModel, string]),
		fattrs.Field(m, "Slug", &m.Slug, emptyCfg[*BenchDirectSetupModel, string]),
		fattrs.Field(m, "Views", &m.Views, emptyCfg[*BenchDirectSetupModel, int64]),
	)
}

// Models with 1, 3, 6 InitSub embedders.
type BenchInitModel1 struct {
	InitSub1
	ID    uint64
	Title string
	Slug  string
	Views int64
}

func (m *BenchInitModel1) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*BenchInitModel1, attrs.Field](ctx, m,
		fattrs.Field(m, "ID", &m.ID, primaryCfg[*BenchInitModel1, uint64]),
		fattrs.Field(m, "Title", &m.Title, emptyCfg[*BenchInitModel1, string]),
		fattrs.Field(m, "Slug", &m.Slug, emptyCfg[*BenchInitModel1, string]),
		fattrs.Field(m, "Views", &m.Views, emptyCfg[*BenchInitModel1, int64]),
	)
}

type BenchInitModel3 struct {
	InitSub1
	InitSub2
	InitSub3
	ID    uint64
	Title string
	Slug  string
	Views int64
}

func (m *BenchInitModel3) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*BenchInitModel3, attrs.Field](ctx, m,
		fattrs.Field(m, "ID", &m.ID, primaryCfg[*BenchInitModel3, uint64]),
		fattrs.Field(m, "Title", &m.Title, emptyCfg[*BenchInitModel3, string]),
		fattrs.Field(m, "Slug", &m.Slug, emptyCfg[*BenchInitModel3, string]),
		fattrs.Field(m, "Views", &m.Views, emptyCfg[*BenchInitModel3, int64]),
	)
}

type BenchInitModel6 struct {
	InitSub1
	InitSub2
	InitSub3
	InitSub4
	InitSub5
	InitSub6
	ID    uint64
	Title string
	Slug  string
	Views int64
}

func (m *BenchInitModel6) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*BenchInitModel6, attrs.Field](ctx, m,
		fattrs.Field(m, "ID", &m.ID, primaryCfg[*BenchInitModel6, uint64]),
		fattrs.Field(m, "Title", &m.Title, emptyCfg[*BenchInitModel6, string]),
		fattrs.Field(m, "Slug", &m.Slug, emptyCfg[*BenchInitModel6, string]),
		fattrs.Field(m, "Views", &m.Views, emptyCfg[*BenchInitModel6, int64]),
	)
}

// Models with 1, 3, 6 FieldSub embedders + inline equivalent for 3 sub-fields.
type BenchFieldModel1 struct {
	FieldSub1
	ID    uint64
	Title string
	Slug  string
	Views int64
}

func (m *BenchFieldModel1) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*BenchFieldModel1, attrs.Field](ctx, m,
		fattrs.Field(m, "ID", &m.ID, primaryCfg[*BenchFieldModel1, uint64]),
		fattrs.Field(m, "Title", &m.Title, emptyCfg[*BenchFieldModel1, string]),
		fattrs.Field(m, "Slug", &m.Slug, emptyCfg[*BenchFieldModel1, string]),
		fattrs.Field(m, "Views", &m.Views, emptyCfg[*BenchFieldModel1, int64]),
	)
}

type BenchFieldModel3 struct {
	FieldSub1
	FieldSub2
	FieldSub3
	ID    uint64
	Title string
	Slug  string
	Views int64
}

func (m *BenchFieldModel3) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*BenchFieldModel3, attrs.Field](ctx, m,
		fattrs.Field(m, "ID", &m.ID, primaryCfg[*BenchFieldModel3, uint64]),
		fattrs.Field(m, "Title", &m.Title, emptyCfg[*BenchFieldModel3, string]),
		fattrs.Field(m, "Slug", &m.Slug, emptyCfg[*BenchFieldModel3, string]),
		fattrs.Field(m, "Views", &m.Views, emptyCfg[*BenchFieldModel3, int64]),
	)
}

type BenchFieldModel6 struct {
	FieldSub1
	FieldSub2
	FieldSub3
	FieldSub4
	FieldSub5
	FieldSub6
	ID    uint64
	Title string
	Slug  string
	Views int64
}

func (m *BenchFieldModel6) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*BenchFieldModel6, attrs.Field](ctx, m,
		fattrs.Field(m, "ID", &m.ID, primaryCfg[*BenchFieldModel6, uint64]),
		fattrs.Field(m, "Title", &m.Title, emptyCfg[*BenchFieldModel6, string]),
		fattrs.Field(m, "Slug", &m.Slug, emptyCfg[*BenchFieldModel6, string]),
		fattrs.Field(m, "Views", &m.Views, emptyCfg[*BenchFieldModel6, int64]),
	)
}

// Inline equivalent of BenchFieldModel3 without FieldEmbedders hooks.
type BenchInlineFieldsModel3 struct {
	ID     uint64
	Title  string
	Slug   string
	Views  int64
	Extra1 string
	Extra2 string
	Extra3 string
}

func (m *BenchInlineFieldsModel3) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*BenchInlineFieldsModel3, attrs.Field](ctx, m,
		fattrs.Field(m, "ID", &m.ID, primaryCfg[*BenchInlineFieldsModel3, uint64]),
		fattrs.Field(m, "Title", &m.Title, emptyCfg[*BenchInlineFieldsModel3, string]),
		fattrs.Field(m, "Slug", &m.Slug, emptyCfg[*BenchInlineFieldsModel3, string]),
		fattrs.Field(m, "Views", &m.Views, emptyCfg[*BenchInlineFieldsModel3, int64]),
		fattrs.Field(m, "Extra1", &m.Extra1, emptyCfg[*BenchInlineFieldsModel3, string]),
		fattrs.Field(m, "Extra2", &m.Extra2, emptyCfg[*BenchInlineFieldsModel3, string]),
		fattrs.Field(m, "Extra3", &m.Extra3, emptyCfg[*BenchInlineFieldsModel3, string]),
	)
}

// Full sub-models (both SetupEmbedded + FieldEmbedders).
type BenchFullModel3 struct {
	FullSub1
	FullSub2
	FullSub3
	ID    uint64
	Title string
	Slug  string
	Views int64
}

func (m *BenchFullModel3) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*BenchFullModel3, attrs.Field](ctx, m,
		fattrs.Field(m, "ID", &m.ID, primaryCfg[*BenchFullModel3, uint64]),
		fattrs.Field(m, "Title", &m.Title, emptyCfg[*BenchFullModel3, string]),
		fattrs.Field(m, "Slug", &m.Slug, emptyCfg[*BenchFullModel3, string]),
		fattrs.Field(m, "Views", &m.Views, emptyCfg[*BenchFullModel3, int64]),
	)
}

type BenchFullModel6 struct {
	FullSub1
	FullSub2
	FullSub3
	FullSub4
	FullSub5
	FullSub6
	ID    uint64
	Title string
	Slug  string
	Views int64
}

func (m *BenchFullModel6) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*BenchFullModel6, attrs.Field](ctx, m,
		fattrs.Field(m, "ID", &m.ID, primaryCfg[*BenchFullModel6, uint64]),
		fattrs.Field(m, "Title", &m.Title, emptyCfg[*BenchFullModel6, string]),
		fattrs.Field(m, "Slug", &m.Slug, emptyCfg[*BenchFullModel6, string]),
		fattrs.Field(m, "Views", &m.Views, emptyCfg[*BenchFullModel6, int64]),
	)
}

func init() {
	attrs.RegisterModel(&BenchPlainModel{})
	attrs.RegisterModel(&BenchDirectSetupModel{})
	attrs.RegisterModel(&BenchInitModel1{})
	attrs.RegisterModel(&BenchInitModel3{})
	attrs.RegisterModel(&BenchInitModel6{})
	attrs.RegisterModel(&BenchFieldModel1{})
	attrs.RegisterModel(&BenchFieldModel3{})
	attrs.RegisterModel(&BenchFieldModel6{})
	attrs.RegisterModel(&BenchInlineFieldsModel3{})
	attrs.RegisterModel(&BenchFullModel3{})
	attrs.RegisterModel(&BenchFullModel6{})
}

// -----------------------------------------------------------------------------
// Benchmarks: attrs.Setup, attrs.NewObject, attrs.Make, and 1,000-row scan sim
// -----------------------------------------------------------------------------

func BenchmarkAttrs_Setup(b *testing.B) {
	ctx := context.Background()

	cases := []struct {
		name string
		obj  attrs.Definer
	}{
		{"Plain_0Hooks", &BenchPlainModel{}},
		{"Direct_CanSetup", &BenchDirectSetupModel{}},
		{"Embedder_1InitHook", &BenchInitModel1{}},
		{"Embedder_3InitHooks", &BenchInitModel3{}},
		{"Embedder_6InitHooks", &BenchInitModel6{}},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = attrs.Setup[attrs.Definer](ctx, tc.obj)
			}
		})
	}
}

func BenchmarkAttrs_NewObject(b *testing.B) {
	ctx := context.Background()

	protoCases := []struct {
		name  string
		proto attrs.Definer
	}{
		{"Proto/Plain_0Hooks", &BenchPlainModel{}},
		{"Proto/Direct_CanSetup", &BenchDirectSetupModel{}},
		{"Proto/Embedder_1InitHook", &BenchInitModel1{}},
		{"Proto/Embedder_3InitHooks", &BenchInitModel3{}},
		{"Proto/Embedder_6InitHooks", &BenchInitModel6{}},
	}
	for _, tc := range protoCases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				obj := attrs.NewObject[attrs.Definer](ctx, tc.proto)
				if obj == nil {
					b.Fatal("nil object")
				}
			}
		})
	}

	typeCases := []struct {
		name string
		typ  reflect.Type
	}{
		{"ReflectType/Plain_0Hooks", reflect.TypeFor[*BenchPlainModel]()},
		{"ReflectType/Embedder_1InitHook", reflect.TypeFor[*BenchInitModel1]()},
		{"ReflectType/Embedder_3InitHooks", reflect.TypeFor[*BenchInitModel3]()},
	}
	for _, tc := range typeCases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				obj := attrs.NewObject[attrs.Definer](ctx, tc.typ)
				if obj == nil {
					b.Fatal("nil object")
				}
			}
		})
	}
}

func BenchmarkAttrs_Make(b *testing.B) {
	cases := []struct {
		name string
		obj  attrs.Definer
	}{
		{"Plain_4Fields_0Embedders", &BenchPlainModel{}},
		{"Inline_7Fields_0Embedders", &BenchInlineFieldsModel3{}},
		{"FieldEmbedder_1SubModel", &BenchFieldModel1{}},
		{"FieldEmbedder_3SubModels", &BenchFieldModel3{}},
		{"FieldEmbedder_6SubModels", &BenchFieldModel6{}},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			ctx, _ := attrs.AttributeContext(context.Background())
			b.ReportAllocs()
			for b.Loop() {
				defs := tc.obj.FieldDefs(ctx)
				if defs == nil {
					b.Fatal("nil defs")
				}
			}
		})
	}
}

// Simulates scanning 1,000 rows (NewObject + Define with fattrs) across model layouts.
func BenchmarkAttrs_RowLifecycle_1000(b *testing.B) {
	cases := []struct {
		name  string
		proto attrs.Definer
	}{
		{"Plain_0Hooks", &BenchPlainModel{}},
		{"Direct_CanSetup", &BenchDirectSetupModel{}},
		{"Inline_7Fields_0Hooks", &BenchInlineFieldsModel3{}},
		{"InitOnly_1SubModel", &BenchInitModel1{}},
		{"InitOnly_3SubModels", &BenchInitModel3{}},
		{"InitOnly_6SubModels", &BenchInitModel6{}},
		{"InitAndFields_3SubModels", &BenchFullModel3{}},
		{"InitAndFields_6SubModels", &BenchFullModel6{}},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				ctx, _ := attrs.AttributeContext(context.Background())
				for i := 0; i < 1000; i++ {
					obj := attrs.NewObject[attrs.Definer](ctx, tc.proto)
					defs := attrs.Define(ctx, obj)
					if defs == nil {
						b.Fatal("nil defs")
					}
				}
			}
		})
	}
}
