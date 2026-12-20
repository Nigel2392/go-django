package embedder_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/Nigel2392/go-django/src/core/attrs/embedder"
	"github.com/Nigel2392/go-django/src/utils/bedmaking"
	"github.com/Nigel2392/versatile/embedders"
)

// benchSink prevents the compiler from eliminating benchmark side effects.
var benchSink int64

// -----------------------------------------------------------------------------
// Shared hook & model fixtures
// -----------------------------------------------------------------------------

type benchCtxKey struct{}

type benchOwnerIface interface {
	benchOwnerID() int64
}

type benchHookMarker interface {
	benchMark() int64
}

// Distinct marker types so a single struct can embed up to 8 independent mixins
// without Go method-promotion collisions on fixed-name methods.
type (
	bSlot1 struct{}
	bSlot2 struct{}
	bSlot3 struct{}
	bSlot4 struct{}
	bSlot5 struct{}
	bSlot6 struct{}
	bSlot7 struct{}
	bSlot8 struct{}
)

// Minimal void hook (no args, no error return).
type minHook[Slot any] struct {
	n int64
}

func (h *minHook[Slot]) Run() {
	h.n++
}

func (h *minHook[Slot]) benchMark() int64 { return h.n }

// Owner-only hook (takes enclosing parent via Ascend(1), no ctx, no error).
type ownerHook[Slot any] struct {
	owner any
	n     int64
}

func (h *ownerHook[Slot]) BindOwner(owner any) {
	h.owner = owner
	h.n++
}

// Full lifecycle hook matching embedder.Init's SetupEmbedded(ctx, owner) error.
type lifeHook[Slot any] struct {
	owner any
	n     int64
}

func (h *lifeHook[Slot]) SetupEmbedded(ctx context.Context, owner any) error {
	h.owner = owner
	h.n++
	return nil
}

// Full lifecycle hook that also requests ROOT_STRUCT_FIELD.
type lifeFieldHook[Slot any] struct {
	owner any
	depth int
	n     int64
}

func (h *lifeFieldHook[Slot]) SetupEmbedded(ctx context.Context, owner any, field reflect.StructField) error {
	h.owner = owner
	h.depth = len(field.Index)
	h.n++
	return nil
}

// Models with 0..8 minimal hooks.
type minModel0 struct{ ID int64 }
type minModel1 struct {
	ID int64
	h1 minHook[bSlot1]
}
type minModel2 struct {
	ID int64
	h1 minHook[bSlot1]
	h2 minHook[bSlot2]
}
type minModel3 struct {
	ID int64
	h1 minHook[bSlot1]
	h2 minHook[bSlot2]
	h3 minHook[bSlot3]
}
type minModel4 struct {
	ID int64
	h1 minHook[bSlot1]
	h2 minHook[bSlot2]
	h3 minHook[bSlot3]
	h4 minHook[bSlot4]
}
type minModel6 struct {
	ID int64
	h1 minHook[bSlot1]
	h2 minHook[bSlot2]
	h3 minHook[bSlot3]
	h4 minHook[bSlot4]
	h5 minHook[bSlot5]
	h6 minHook[bSlot6]
}
type minModel8 struct {
	ID int64
	h1 minHook[bSlot1]
	h2 minHook[bSlot2]
	h3 minHook[bSlot3]
	h4 minHook[bSlot4]
	h5 minHook[bSlot5]
	h6 minHook[bSlot6]
	h7 minHook[bSlot7]
	h8 minHook[bSlot8]
}

// Models with 1..8 owner-only hooks.
type ownerModel1 struct {
	ID int64
	h1 ownerHook[bSlot1]
}
type ownerModel3 struct {
	ID int64
	h1 ownerHook[bSlot1]
	h2 ownerHook[bSlot2]
	h3 ownerHook[bSlot3]
}
type ownerModel6 struct {
	ID int64
	h1 ownerHook[bSlot1]
	h2 ownerHook[bSlot2]
	h3 ownerHook[bSlot3]
	h4 ownerHook[bSlot4]
	h5 ownerHook[bSlot5]
	h6 ownerHook[bSlot6]
}
type ownerModel8 struct {
	ID int64
	h1 ownerHook[bSlot1]
	h2 ownerHook[bSlot2]
	h3 ownerHook[bSlot3]
	h4 ownerHook[bSlot4]
	h5 ownerHook[bSlot5]
	h6 ownerHook[bSlot6]
	h7 ownerHook[bSlot7]
	h8 ownerHook[bSlot8]
}

// Models with 1..8 lifecycle (ctx, owner) error hooks.
type lifeModel1 struct {
	ID int64
	h1 lifeHook[bSlot1]
}
type lifeModel2 struct {
	ID int64
	h1 lifeHook[bSlot1]
	h2 lifeHook[bSlot2]
}
type lifeModel3 struct {
	ID int64
	h1 lifeHook[bSlot1]
	h2 lifeHook[bSlot2]
	h3 lifeHook[bSlot3]
}
type lifeModel4 struct {
	ID int64
	h1 lifeHook[bSlot1]
	h2 lifeHook[bSlot2]
	h3 lifeHook[bSlot3]
	h4 lifeHook[bSlot4]
}
type lifeModel6 struct {
	ID int64
	h1 lifeHook[bSlot1]
	h2 lifeHook[bSlot2]
	h3 lifeHook[bSlot3]
	h4 lifeHook[bSlot4]
	h5 lifeHook[bSlot5]
	h6 lifeHook[bSlot6]
}
type lifeModel8 struct {
	ID int64
	h1 lifeHook[bSlot1]
	h2 lifeHook[bSlot2]
	h3 lifeHook[bSlot3]
	h4 lifeHook[bSlot4]
	h5 lifeHook[bSlot5]
	h6 lifeHook[bSlot6]
	h7 lifeHook[bSlot7]
	h8 lifeHook[bSlot8]
}

// Models with 1..6 lifecycle (ctx, owner, rootField) error hooks.
type lifeFieldModel1 struct {
	ID int64
	h1 lifeFieldHook[bSlot1]
}
type lifeFieldModel3 struct {
	ID int64
	h1 lifeFieldHook[bSlot1]
	h2 lifeFieldHook[bSlot2]
	h3 lifeFieldHook[bSlot3]
}
type lifeFieldModel6 struct {
	ID int64
	h1 lifeFieldHook[bSlot1]
	h2 lifeFieldHook[bSlot2]
	h3 lifeFieldHook[bSlot3]
	h4 lifeFieldHook[bSlot4]
	h5 lifeFieldHook[bSlot5]
	h6 lifeFieldHook[bSlot6]
}

// Direct interface implementations for baseline comparison.
type directSetupIface interface {
	DirectSetup(ctx context.Context, owner any) error
}

func (m *lifeModel1) DirectSetup(ctx context.Context, owner any) error {
	return m.h1.SetupEmbedded(ctx, owner)
}

func (m *lifeModel3) DirectSetup(ctx context.Context, owner any) error {
	if err := m.h1.SetupEmbedded(ctx, owner); err != nil {
		return err
	}
	if err := m.h2.SetupEmbedded(ctx, owner); err != nil {
		return err
	}
	return m.h3.SetupEmbedded(ctx, owner)
}

func (m *lifeModel6) DirectSetup(ctx context.Context, owner any) error {
	if err := m.h1.SetupEmbedded(ctx, owner); err != nil {
		return err
	}
	if err := m.h2.SetupEmbedded(ctx, owner); err != nil {
		return err
	}
	if err := m.h3.SetupEmbedded(ctx, owner); err != nil {
		return err
	}
	if err := m.h4.SetupEmbedded(ctx, owner); err != nil {
		return err
	}
	if err := m.h5.SetupEmbedded(ctx, owner); err != nil {
		return err
	}
	return m.h6.SetupEmbedded(ctx, owner)
}

// Feature-isolation hooks and models.
var errBenchSentinel = errors.New("bench hook error")

type featErrNilHook struct{ n int64 }

func (h *featErrNilHook) Handle() error {
	h.n++
	return nil
}

type featErrFailHook struct{ n int64 }

func (h *featErrFailHook) Handle() error {
	h.n++
	return errBenchSentinel
}

type featCtxUnusedHook struct{ n int64 }

func (h *featCtxUnusedHook) Handle() error {
	h.n++
	return nil
}

type featCtxUsedHook struct{ n int64 }

func (h *featCtxUsedHook) Handle(ctx context.Context) error {
	h.n++
	return nil
}

type featCtxReadRootHook struct {
	root any
	n    int64
}

func (h *featCtxReadRootHook) Handle(ctx context.Context) error {
	if rc := embedders.RootContext(ctx); rc != nil {
		h.root = rc.Root
	}
	h.n++
	return nil
}

type featArgs1Hook struct{ n int64 }

func (h *featArgs1Hook) Handle(a1 int64) { h.n += a1 }

type featArgs3Hook struct{ n int64 }

func (h *featArgs3Hook) Handle(a1, a2, a3 int64) { h.n += a1 + a2 + a3 }

type featArgs6Hook struct{ n int64 }

func (h *featArgs6Hook) Handle(a1, a2, a3, a4, a5, a6 int64) { h.n += a1 + a2 + a3 + a4 + a5 + a6 }

type featArgs10Hook struct{ n int64 }

func (h *featArgs10Hook) Handle(a1, a2, a3, a4, a5, a6, a7, a8, a9, a10 int64) {
	h.n += a1 + a2 + a3 + a4 + a5 + a6 + a7 + a8 + a9 + a10
}

type featAscendPtrHook struct {
	owner benchOwnerIface
	n     int64
}

func (h *featAscendPtrHook) Handle(owner benchOwnerIface) {
	h.owner = owner
	h.n += owner.benchOwnerID()
}

type featAscendValHook struct{ n int64 }

func (h *featAscendValHook) Handle(owner featAscendValModel) {
	h.n += owner.ID
}

type featAscendReflectHook struct{ n int64 }

func (h *featAscendReflectHook) Handle(owner reflect.Value) {
	h.n += int64(owner.Elem().NumField())
}

type featGrandparentHook struct {
	gp benchOwnerIface
	n  int64
}

func (h *featGrandparentHook) Handle(gp benchOwnerIface) {
	h.gp = gp
	h.n += gp.benchOwnerID()
}

type featStructFieldHook struct {
	last reflect.StructField
	n    int64
}

func (h *featStructFieldHook) Handle(f reflect.StructField) {
	h.last = f
	h.n += int64(len(f.Index))
}

type featValRecvHook struct{ n int64 }

func (h featValRecvHook) Handle() { benchSink += h.n }

type featDataHook[Slot any] struct{ add int64 }

func (h *featDataHook[Slot]) Compute(v int64) (int64, error) {
	return v + h.add, nil
}

type featErrNilModel struct{ h featErrNilHook }
type featErrFailModel struct{ h featErrFailHook }
type featCtxUnusedModel struct{ h featCtxUnusedHook }
type featCtxUsedModel struct{ h featCtxUsedHook }
type featCtxReadRootModel struct{ h featCtxReadRootHook }
type featArgs1Model struct{ h featArgs1Hook }
type featArgs3Model struct{ h featArgs3Hook }
type featArgs6Model struct{ h featArgs6Hook }
type featArgs10Model struct{ h featArgs10Hook }

type featAscendPtrModel struct {
	ID int64
	h  featAscendPtrHook
}

func (m *featAscendPtrModel) benchOwnerID() int64 { return m.ID }

type featAscendValModel struct {
	ID int64
	h  featAscendValHook
}

type featAscendReflectModel struct {
	ID int64
	h  featAscendReflectHook
}

type featGrandparentMid struct {
	h featGrandparentHook
}

type featGrandparentModel struct {
	ID  int64
	mid featGrandparentMid
}

func (m *featGrandparentModel) benchOwnerID() int64 { return m.ID }

type featStructFieldModel struct{ h featStructFieldHook }
type featValRecvModel struct{ h featValRecvHook }

type featDataModel1 struct {
	h1 featDataHook[bSlot1]
}
type featDataModel3 struct {
	h1 featDataHook[bSlot1]
	h2 featDataHook[bSlot2]
	h3 featDataHook[bSlot3]
}

// Nesting depth models (value embeds).
type depthVal1 struct{ h minHook[bSlot1] }
type depthVal2 struct{ c depthVal1 }
type depthVal3 struct{ c depthVal2 }
type depthVal4 struct{ c depthVal3 }
type depthVal5 struct{ c depthVal4 }

// Nesting depth models (pointer embeds).
type depthPtr1 struct{ h *minHook[bSlot1] }
type depthPtr2 struct{ c *depthPtr1 }
type depthPtr3 struct{ c *depthPtr2 }

// Wide struct models (20 & 50 non-hook fields + 1 hook).
type wideModel20 struct {
	F01, F02, F03, F04, F05 int64
	F06, F07, F08, F09, F10 string
	F11, F12, F13, F14, F15 bool
	F16, F17, F18, F19, F20 float64
	h                       minHook[bSlot1]
}

type wideModel50 struct {
	F01, F02, F03, F04, F05, F06, F07, F08, F09, F10 int64
	F11, F12, F13, F14, F15, F16, F17, F18, F19, F20 string
	F21, F22, F23, F24, F25, F26, F27, F28, F29, F30 bool
	F31, F32, F33, F34, F35, F36, F37, F38, F39, F40 float64
	F41, F42, F43, F44, F45, F46, F47, F48, F49, F50 int32
	h                                                minHook[bSlot1]
}

type wideEmptyModel50 struct {
	F01, F02, F03, F04, F05, F06, F07, F08, F09, F10 int64
	F11, F12, F13, F14, F15, F16, F17, F18, F19, F20 string
	F21, F22, F23, F24, F25, F26, F27, F28, F29, F30 bool
	F31, F32, F33, F34, F35, F36, F37, F38, F39, F40 float64
	F41, F42, F43, F44, F45, F46, F47, F48, F49, F50 int32
}

// Generic typed-owner mixins (similar to TreeNode[*M] / TranslatableMixin[*M]).
type GenericMixinA[Owner any] struct {
	owner Owner
	n     int64
}

func (g *GenericMixinA[Owner]) SetupEmbedded(ctx context.Context, owner Owner) error {
	g.owner = owner
	g.n++
	return nil
}

type GenericMixinB[Owner any] struct {
	owner Owner
	n     int64
}

func (g *GenericMixinB[Owner]) SetupEmbedded(ctx context.Context, owner Owner) error {
	g.owner = owner
	g.n++
	return nil
}

type GenericMixinC[Owner any] struct {
	owner Owner
	n     int64
}

func (g *GenericMixinC[Owner]) SetupEmbedded(ctx context.Context, owner Owner) error {
	g.owner = owner
	g.n++
	return nil
}

type genericModel1 struct {
	ID int64
	GenericMixinA[*genericModel1]
}

type genericModel3 struct {
	ID int64
	GenericMixinA[*genericModel3]
	GenericMixinB[*genericModel3]
	GenericMixinC[*genericModel3]
}

// Exported bedmaking mixins (type-scoped "<TypeName>Fields" methods).
type BedMixin1 struct{ n int64 }

func (m *BedMixin1) BedMixin1Fields(ctx context.Context, owner any, dst *int64) error {
	m.n++
	*dst += 1
	return nil
}

type BedMixin2 struct{ n int64 }

func (m *BedMixin2) BedMixin2Fields(ctx context.Context, owner any, dst *int64) error {
	m.n++
	*dst += 2
	return nil
}

type BedMixin3 struct{ n int64 }

func (m *BedMixin3) BedMixin3Fields(ctx context.Context, owner any, dst *int64) error {
	m.n++
	*dst += 3
	return nil
}

type BedMixin4 struct{ n int64 }

func (m *BedMixin4) BedMixin4Fields(ctx context.Context, owner any, dst *int64) error {
	m.n++
	*dst += 4
	return nil
}

type BedMixin5 struct{ n int64 }

func (m *BedMixin5) BedMixin5Fields(ctx context.Context, owner any, dst *int64) error {
	m.n++
	*dst += 5
	return nil
}

type BedMixin6 struct{ n int64 }

func (m *BedMixin6) BedMixin6Fields(ctx context.Context, owner any, dst *int64) error {
	m.n++
	*dst += 6
	return nil
}

type BedModel0 struct{ ID int64 }
type BedModel1 struct {
	ID int64
	BedMixin1
}
type BedModel3 struct {
	ID int64
	BedMixin1
	BedMixin2
	BedMixin3
}
type BedModel6 struct {
	ID int64
	BedMixin1
	BedMixin2
	BedMixin3
	BedMixin4
	BedMixin5
	BedMixin6
}

// Foreign-key pointer heavy model for OnlyDirectEmbedders & Boundary scan benchmarks.
type FKLeaf struct {
	ID   int64
	Name string
	Meta string
}

type FKBranch struct {
	A, B, C, D *FKLeaf
	Label      string
}

type FKHeavyModel struct {
	ID int64
	R1, R2, R3, R4, R5, R6, R7, R8, R9, R10 *FKBranch
	BedMixin1
}

type BoundaryNode struct {
	A, B, C, D *FKBranch
	h          minHook[bSlot1]
}

func (BoundaryNode) EmbedderBoundary() {}

type NonBoundaryNode struct {
	A, B, C, D *FKBranch
	h          minHook[bSlot1]
}

type BoundaryContainer struct {
	N1, N2, N3, N4 BoundaryNode
}

type NonBoundaryContainer struct {
	N1, N2, N3, N4 NonBoundaryNode
}

// Distinct generic dummy types used to populate large registries (10 / 50 entries).
type populatedHolder[N any] struct {
	h minHook[bSlot1]
}

func registerPopulatedTypes[F any](r *embedders.MethodRegistry[F], count int) {
	// Register distinct struct types so the plans map contains `count` live entries.
	types := []any{
		&populatedHolder[[1]byte]{}, &populatedHolder[[2]byte]{}, &populatedHolder[[3]byte]{}, &populatedHolder[[4]byte]{}, &populatedHolder[[5]byte]{},
		&populatedHolder[[6]byte]{}, &populatedHolder[[7]byte]{}, &populatedHolder[[8]byte]{}, &populatedHolder[[9]byte]{}, &populatedHolder[[10]byte]{},
		&populatedHolder[[11]byte]{}, &populatedHolder[[12]byte]{}, &populatedHolder[[13]byte]{}, &populatedHolder[[14]byte]{}, &populatedHolder[[15]byte]{},
		&populatedHolder[[16]byte]{}, &populatedHolder[[17]byte]{}, &populatedHolder[[18]byte]{}, &populatedHolder[[19]byte]{}, &populatedHolder[[20]byte]{},
		&populatedHolder[[21]byte]{}, &populatedHolder[[22]byte]{}, &populatedHolder[[23]byte]{}, &populatedHolder[[24]byte]{}, &populatedHolder[[25]byte]{},
		&populatedHolder[[26]byte]{}, &populatedHolder[[27]byte]{}, &populatedHolder[[28]byte]{}, &populatedHolder[[29]byte]{}, &populatedHolder[[30]byte]{},
		&populatedHolder[[31]byte]{}, &populatedHolder[[32]byte]{}, &populatedHolder[[33]byte]{}, &populatedHolder[[34]byte]{}, &populatedHolder[[35]byte]{},
		&populatedHolder[[36]byte]{}, &populatedHolder[[37]byte]{}, &populatedHolder[[38]byte]{}, &populatedHolder[[39]byte]{}, &populatedHolder[[40]byte]{},
		&populatedHolder[[41]byte]{}, &populatedHolder[[42]byte]{}, &populatedHolder[[43]byte]{}, &populatedHolder[[44]byte]{}, &populatedHolder[[45]byte]{},
		&populatedHolder[[46]byte]{}, &populatedHolder[[47]byte]{}, &populatedHolder[[48]byte]{}, &populatedHolder[[49]byte]{}, &populatedHolder[[50]byte]{},
	}
	for i := 0; i < count && i < len(types); i++ {
		r.Register(types[i])
	}
}

// -----------------------------------------------------------------------------
// Group 1: Direct Go / Interface / Raw reflect.Call Baselines
// -----------------------------------------------------------------------------

func BenchmarkBaseline(b *testing.B) {
	ctx := context.Background()

	b.Run("DirectMethod/1Hook", func(b *testing.B) {
		m := &lifeModel1{}
		b.ReportAllocs()
		for b.Loop() {
			if err := m.DirectSetup(ctx, m); err != nil {
				b.Fatal(err)
			}
		}
		benchSink = m.h1.n
	})

	b.Run("DirectMethod/3Hooks", func(b *testing.B) {
		m := &lifeModel3{}
		b.ReportAllocs()
		for b.Loop() {
			if err := m.DirectSetup(ctx, m); err != nil {
				b.Fatal(err)
			}
		}
		benchSink = m.h1.n
	})

	b.Run("DirectMethod/6Hooks", func(b *testing.B) {
		m := &lifeModel6{}
		b.ReportAllocs()
		for b.Loop() {
			if err := m.DirectSetup(ctx, m); err != nil {
				b.Fatal(err)
			}
		}
		benchSink = m.h1.n
	})

	b.Run("InterfaceAssert/1Hook", func(b *testing.B) {
		var obj any = &lifeModel1{}
		b.ReportAllocs()
		for b.Loop() {
			if s, ok := obj.(directSetupIface); ok {
				if err := s.DirectSetup(ctx, obj); err != nil {
					b.Fatal(err)
				}
			}
		}
	})

	b.Run("InterfaceAssert/3Hooks", func(b *testing.B) {
		var obj any = &lifeModel3{}
		b.ReportAllocs()
		for b.Loop() {
			if s, ok := obj.(directSetupIface); ok {
				if err := s.DirectSetup(ctx, obj); err != nil {
					b.Fatal(err)
				}
			}
		}
	})

	b.Run("InterfaceAssert/6Hooks", func(b *testing.B) {
		var obj any = &lifeModel6{}
		b.ReportAllocs()
		for b.Loop() {
			if s, ok := obj.(directSetupIface); ok {
				if err := s.DirectSetup(ctx, obj); err != nil {
					b.Fatal(err)
				}
			}
		}
	})

	b.Run("InterfaceAssert/Miss", func(b *testing.B) {
		var obj any = &minModel0{}
		b.ReportAllocs()
		for b.Loop() {
			if s, ok := obj.(directSetupIface); ok {
				_ = s.DirectSetup(ctx, obj)
			}
		}
	})

	b.Run("RawReflectCall/MinimalVoid_1Hook", func(b *testing.B) {
		m := &minModel1{}
		method, _ := reflect.TypeFor[*minHook[bSlot1]]().MethodByName("Run")
		recv := reflect.ValueOf(&m.h1)
		args := []reflect.Value{recv}
		b.ReportAllocs()
		for b.Loop() {
			method.Func.Call(args)
		}
		benchSink = m.h1.n
	})

	b.Run("RawReflectCall/LifecycleErr_1Hook", func(b *testing.B) {
		m := &lifeModel1{}
		method, _ := reflect.TypeFor[*lifeHook[bSlot1]]().MethodByName("SetupEmbedded")
		args := []reflect.Value{reflect.ValueOf(&m.h1), reflect.ValueOf(ctx), reflect.ValueOf(m)}
		b.ReportAllocs()
		for b.Loop() {
			res := method.Func.Call(args)
			if !res[0].IsNil() {
				b.Fatal(res[0].Interface())
			}
		}
		benchSink = m.h1.n
	})
}

// -----------------------------------------------------------------------------
// Group 2: Registry Lookup, Cache Miss & Input-Kind Fast Paths
// -----------------------------------------------------------------------------

func BenchmarkLookup(b *testing.B) {
	missObj := &minModel0{}

	b.Run("EmptyRegistry/Call", func(b *testing.B) {
		r := embedders.Registry[func()](embedders.Names("Run"))
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(missObj); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("EmptyRegistry/Count", func(b *testing.B) {
		r := embedders.Registry[func()](embedders.Names("Run"))
		b.ReportAllocs()
		for b.Loop() {
			benchSink = int64(r.Count(missObj))
		}
	})

	b.Run("EmptyRegistry/Walk", func(b *testing.B) {
		r := embedders.Registry[func()](embedders.Names("Run"))
		b.ReportAllocs()
		for b.Loop() {
			r.Walk(missObj, func(depth int, field reflect.StructField) bool { return false })
		}
	})

	b.Run("EmptyRegistry/Embedders", func(b *testing.B) {
		r := embedders.Registry[func()](embedders.Names("Run"))
		b.ReportAllocs()
		for b.Loop() {
			_ = r.Embedders[benchHookMarker](missObj)
		}
	})

	b.Run("EmptyRegistry/Collect", func(b *testing.B) {
		r := embedders.Registry[func()](embedders.Names("Run"))
		b.ReportAllocs()
		for b.Loop() {
			_ = r.Collect(missObj)
		}
	})

	for _, popSize := range []struct {
		name  string
		count int
	}{
		{"Populated1", 1},
		{"Populated10", 10},
		{"Populated50", 50},
	} {
		r := embedders.Registry[func()](embedders.Names("Run"))
		registerPopulatedTypes(r, popSize.count)
		r.Register(missObj) // negative cache entry

		b.Run(popSize.name+"/Miss_Call", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := r.Call(missObj); err != nil {
					b.Fatal(err)
				}
			}
		})

		b.Run(popSize.name+"/Miss_Count", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				benchSink = int64(r.Count(missObj))
			}
		})
	}

	rHit := embedders.Registry[func()](embedders.Names("Run"))
	registerPopulatedTypes(rHit, 50)
	hit1 := &minModel1{}
	hit6 := &minModel6{}
	rHit.Register(hit1)
	rHit.Register(hit6)

	b.Run("Populated50/Hit_Count_Ptr", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			benchSink = int64(rHit.Count(hit1))
		}
	})

	b.Run("Populated50/Hit_Count_Any", func(b *testing.B) {
		var obj any = hit1
		b.ReportAllocs()
		for b.Loop() {
			benchSink = int64(rHit.Count(obj))
		}
	})

	b.Run("Populated50/Hit_Count_ReflectValue", func(b *testing.B) {
		rv := reflect.ValueOf(hit1)
		b.ReportAllocs()
		for b.Loop() {
			benchSink = int64(rHit.Count(rv))
		}
	})

	b.Run("Populated50/Hit_Count_6Hooks", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			benchSink = int64(rHit.Count(hit6))
		}
	})
}

// -----------------------------------------------------------------------------
// Group 3: Call Scaling by Hook Count (0, 1, 2, 3, 4, 6, 8 Hooks)
// -----------------------------------------------------------------------------

func BenchmarkCall_HookCount(b *testing.B) {
	ctx := context.Background()

	// 3A: Minimal void hooks: func()
	rMin := embedders.Registry[func()](embedders.Names("Run"))
	minCases := []struct {
		name string
		obj  any
	}{
		{"0Hooks", &minModel0{}},
		{"1Hook", &minModel1{}},
		{"2Hooks", &minModel2{}},
		{"3Hooks", &minModel3{}},
		{"4Hooks", &minModel4{}},
		{"6Hooks", &minModel6{}},
		{"8Hooks", &minModel8{}},
	}
	for _, tc := range minCases {
		rMin.Register(tc.obj)
		b.Run("Minimal/"+tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := rMin.Call(tc.obj); err != nil {
					b.Fatal(err)
				}
			}
		})
	}

	// 3B: Owner-only hooks: func(owner any)
	rOwner := embedders.Registry[func()](
		embedders.Names("BindOwner"),
		embedders.EmbedValue(false, embedders.Ascend[any](1)),
	)
	ownerCases := []struct {
		name string
		obj  any
	}{
		{"1Hook", &ownerModel1{}},
		{"3Hooks", &ownerModel3{}},
		{"6Hooks", &ownerModel6{}},
		{"8Hooks", &ownerModel8{}},
	}
	for _, tc := range ownerCases {
		rOwner.Register(tc.obj)
		b.Run("OwnerOnly/"+tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := rOwner.Call(tc.obj); err != nil {
					b.Fatal(err)
				}
			}
		})
	}

	// 3C: Full lifecycle hooks matching embedder.Init: func(ctx, owner) error
	rLife := embedders.Registry[func(context.Context) error](
		embedders.Names("SetupEmbedded"),
		embedders.ContextArg(true),
		embedders.EmbedValue(false, embedders.Ascend[any](1)),
		embedders.EmbedValue(true, embedders.ROOT_STRUCT_FIELD),
	)
	lifeCases := []struct {
		name string
		obj  any
	}{
		{"0Hooks", &minModel0{}},
		{"1Hook", &lifeModel1{}},
		{"2Hooks", &lifeModel2{}},
		{"3Hooks", &lifeModel3{}},
		{"4Hooks", &lifeModel4{}},
		{"6Hooks", &lifeModel6{}},
		{"8Hooks", &lifeModel8{}},
	}
	for _, tc := range lifeCases {
		rLife.Register(tc.obj)
		b.Run("Lifecycle_CtxOwnerErr/"+tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := rLife.Call(tc.obj, ctx); err != nil {
					b.Fatal(err)
				}
			}
		})
	}

	// 3D: Full lifecycle + ROOT_STRUCT_FIELD: func(ctx, owner, field) error
	fieldCases := []struct {
		name string
		obj  any
	}{
		{"1Hook", &lifeFieldModel1{}},
		{"3Hooks", &lifeFieldModel3{}},
		{"6Hooks", &lifeFieldModel6{}},
	}
	for _, tc := range fieldCases {
		rLife.Register(tc.obj)
		b.Run("Lifecycle_WithRootField/"+tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := rLife.Call(tc.obj, ctx); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// -----------------------------------------------------------------------------
// Group 4: Feature Isolation (1 Hook, Changing One Feature at a Time)
// -----------------------------------------------------------------------------

func BenchmarkCall_Features(b *testing.B) {
	ctx := context.WithValue(context.Background(), benchCtxKey{}, int64(42))

	b.Run("NoArgs_Void", func(b *testing.B) {
		r := embedders.Registry[func()](embedders.Names("Run"))
		m := &minModel1{}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("NoArgs_ErrorReturn_Nil", func(b *testing.B) {
		r := embedders.Registry[func() error](embedders.Names("Handle"))
		m := &featErrNilModel{}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("NoArgs_ErrorReturn_NonNil", func(b *testing.B) {
		r := embedders.Registry[func() error](embedders.Names("Handle"))
		m := &featErrFailModel{}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m); err == nil {
				b.Fatal("expected error")
			}
		}
	})

	b.Run("ContextArg_UnusedByHook", func(b *testing.B) {
		r := embedders.Registry[func(context.Context) error](
			embedders.Names("Handle"),
			embedders.ContextArg(true),
		)
		m := &featCtxUnusedModel{}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m, ctx); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("ContextArg_UsedByHook", func(b *testing.B) {
		r := embedders.Registry[func(context.Context) error](
			embedders.Names("Handle"),
			embedders.ContextArg(true),
		)
		m := &featCtxUsedModel{}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m, ctx); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("ContextArg_ReadRootContext", func(b *testing.B) {
		r := embedders.Registry[func(context.Context) error](
			embedders.Names("Handle"),
			embedders.ContextArg(true),
		)
		m := &featCtxReadRootModel{}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m, ctx); err != nil {
				b.Fatal(err)
			}
		}
	})

	int64T := reflect.TypeFor[int64]()

	b.Run("CallerArgs_1", func(b *testing.B) {
		r := embedders.Registry[func(int64)](
			embedders.Names("Handle"),
			embedders.Arg(false, int64T),
		)
		m := &featArgs1Model{}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m, int64(1)); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("CallerArgs_3", func(b *testing.B) {
		r := embedders.Registry[func(int64, int64, int64)](
			embedders.Names("Handle"),
			embedders.Arg(false, int64T),
			embedders.Arg(false, int64T),
			embedders.Arg(false, int64T),
		)
		m := &featArgs3Model{}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m, int64(1), int64(2), int64(3)); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("CallerArgs_6", func(b *testing.B) {
		r := embedders.Registry[func(int64, int64, int64, int64, int64, int64)](
			embedders.Names("Handle"),
			embedders.Arg(false, int64T), embedders.Arg(false, int64T), embedders.Arg(false, int64T),
			embedders.Arg(false, int64T), embedders.Arg(false, int64T), embedders.Arg(false, int64T),
		)
		m := &featArgs6Model{}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m, int64(1), int64(2), int64(3), int64(4), int64(5), int64(6)); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("CallerArgs_10_ExceedsStackBuf", func(b *testing.B) {
		r := embedders.Registry[func(int64, int64, int64, int64, int64, int64, int64, int64, int64, int64)](
			embedders.Names("Handle"),
			embedders.Arg(false, int64T), embedders.Arg(false, int64T), embedders.Arg(false, int64T),
			embedders.Arg(false, int64T), embedders.Arg(false, int64T), embedders.Arg(false, int64T),
			embedders.Arg(false, int64T), embedders.Arg(false, int64T), embedders.Arg(false, int64T),
			embedders.Arg(false, int64T),
		)
		m := &featArgs10Model{}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m,
				int64(1), int64(2), int64(3), int64(4), int64(5),
				int64(6), int64(7), int64(8), int64(9), int64(10),
			); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Ascend1_ParentPtrIface", func(b *testing.B) {
		r := embedders.Registry[func()](
			embedders.Names("Handle"),
			embedders.EmbedValue(false, embedders.Ascend[benchOwnerIface](1)),
		)
		m := &featAscendPtrModel{ID: 7}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Ascend1_ParentByValue", func(b *testing.B) {
		r := embedders.Registry[func()](
			embedders.Names("Handle"),
			embedders.EmbedValue(false, embedders.Ascend[any](1)),
		)
		m := &featAscendValModel{ID: 7}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Ascend1_ParentReflectValue", func(b *testing.B) {
		r := embedders.Registry[func()](
			embedders.Names("Handle"),
			embedders.EmbedValue(false, embedders.Ascend[any](1)),
		)
		m := &featAscendReflectModel{ID: 7}
		r.Register(m)
		if r.Count(m) != 1 {
			b.Fatalf("expected 1 hook, got %d", r.Count(m))
		}
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Ascend2_Grandparent", func(b *testing.B) {
		r := embedders.Registry[func()](
			embedders.Names("Handle"),
			embedders.EmbedValue(false, embedders.Ascend[benchOwnerIface](2)),
		)
		m := &featGrandparentModel{ID: 9}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("EmbedValue_StructField", func(b *testing.B) {
		r := embedders.Registry[func()](
			embedders.Names("Handle"),
			embedders.EmbedValue(false, embedders.STRUCT_FIELD),
		)
		m := &featStructFieldModel{}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("EmbedValue_RootStructField", func(b *testing.B) {
		r := embedders.Registry[func()](
			embedders.Names("Handle"),
			embedders.EmbedValue(false, embedders.ROOT_STRUCT_FIELD),
		)
		m := &featStructFieldModel{}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Receiver_Value", func(b *testing.B) {
		r := embedders.Registry[func()](embedders.Names("Handle"))
		m := &featValRecvModel{h: featValRecvHook{n: 1}}
		r.Register(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := r.Call(m); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// -----------------------------------------------------------------------------
// Group 5: Struct Topology, Nesting Depth, Pointer Alloc & Wide Structs
// -----------------------------------------------------------------------------

func BenchmarkCall_Topology(b *testing.B) {
	ctx := context.Background()
	rMin := embedders.Registry[func()](embedders.Names("Run"))

	valDepths := []struct {
		name string
		obj  any
	}{
		{"ValueDepth1", &depthVal1{}},
		{"ValueDepth2", &depthVal2{}},
		{"ValueDepth3", &depthVal3{}},
		{"ValueDepth5", &depthVal5{}},
	}
	for _, tc := range valDepths {
		rMin.Register(tc.obj)
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := rMin.Call(tc.obj); err != nil {
					b.Fatal(err)
				}
			}
		})
	}

	p1 := &depthPtr1{h: &minHook[bSlot1]{}}
	p2 := &depthPtr2{c: &depthPtr1{h: &minHook[bSlot1]{}}}
	p3 := &depthPtr3{c: &depthPtr2{c: &depthPtr1{h: &minHook[bSlot1]{}}}}
	rMin.Register(p1)
	rMin.Register(p2)
	rMin.Register(p3)

	b.Run("PtrDepth1_Preallocated", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := rMin.Call(p1); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("PtrDepth2_Preallocated", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := rMin.Call(p2); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("PtrDepth3_Preallocated", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := rMin.Call(p3); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("PtrDepth1_NilAlloc", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			obj := &depthPtr1{}
			if err := rMin.Call(obj); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("PtrDepth2_NilAlloc", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			obj := &depthPtr2{}
			if err := rMin.Call(obj); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("PtrDepth3_NilAlloc", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			obj := &depthPtr3{}
			if err := rMin.Call(obj); err != nil {
				b.Fatal(err)
			}
		}
	})

	w20 := &wideModel20{}
	w50 := &wideModel50{}
	rMin.Register(w20)
	rMin.Register(w50)

	b.Run("Wide20Fields_1Hook", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := rMin.Call(w20); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Wide50Fields_1Hook", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := rMin.Call(w50); err != nil {
				b.Fatal(err)
			}
		}
	})

	rGen := embedders.Registry[func(context.Context) error](
		embedders.Names("SetupEmbedded"),
		embedders.ContextArg(true),
		embedders.EmbedValue(false, embedders.Ascend[any](1)),
	)
	g1 := &genericModel1{}
	g3 := &genericModel3{}
	rGen.Register(g1)
	rGen.Register(g3)

	b.Run("GenericMixin_1Hook", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := rGen.Call(g1, ctx); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("GenericMixin_3Hooks", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := rGen.Call(g3, ctx); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("RootAs_ReflectValue", func(b *testing.B) {
		m := &minModel1{}
		rMin.Register(m)
		rv := reflect.ValueOf(m)
		b.ReportAllocs()
		for b.Loop() {
			if err := rMin.Call(rv); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// -----------------------------------------------------------------------------
// Group 6: Invocation API Comparison (Call vs ReflectCall vs Func vs Collect vs Embedders vs Walk)
// -----------------------------------------------------------------------------

func BenchmarkAPI(b *testing.B) {
	ctx := context.Background()

	rLife := embedders.Registry[func(context.Context) error](
		embedders.Names("SetupEmbedded"),
		embedders.ContextArg(true),
		embedders.EmbedValue(false, embedders.Ascend[any](1)),
	)
	m1 := &lifeModel1{}
	m3 := &lifeModel3{}
	rLife.Register(m1)
	rLife.Register(m3)

	ctxArg := []reflect.Value{reflect.ValueOf(ctx)}

	b.Run("Call/1Hook", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := rLife.Call(m1, ctx); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Call/3Hooks", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := rLife.Call(m3, ctx); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("ReflectCall/1Hook", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := rLife.ReflectCall(m1, ctxArg); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("ReflectCall/3Hooks", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := rLife.ReflectCall(m3, ctxArg); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Func_CreateOnly/1Hook", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			fn := rLife.Func(m1)
			if fn == nil {
				b.Fatal("nil func")
			}
		}
	})

	b.Run("Func_ReuseCall/1Hook", func(b *testing.B) {
		fn := rLife.Func(m1)
		b.ReportAllocs()
		for b.Loop() {
			if err := fn(ctx); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Func_ReuseCall/3Hooks", func(b *testing.B) {
		fn := rLife.Func(m3)
		b.ReportAllocs()
		for b.Loop() {
			if err := fn(ctx); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Func_CreateAndCall/1Hook", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := rLife.Func(m1)(ctx); err != nil {
				b.Fatal(err)
			}
		}
	})

	rData := embedders.Registry[func(int64) (int64, error)](
		embedders.Names("Compute"),
		embedders.Arg(false, reflect.TypeFor[int64]()),
	)
	dm1 := &featDataModel1{h1: featDataHook[bSlot1]{add: 10}}
	dm3 := &featDataModel3{
		h1: featDataHook[bSlot1]{add: 1},
		h2: featDataHook[bSlot2]{add: 2},
		h3: featDataHook[bSlot3]{add: 3},
	}
	rData.Register(dm1)
	rData.Register(dm3)

	b.Run("Func_DataReturn_ReuseCall/1Hook", func(b *testing.B) {
		fn := rData.Func(dm1)
		b.ReportAllocs()
		for b.Loop() {
			v, err := fn(5)
			if err != nil {
				b.Fatal(err)
			}
			benchSink = v
		}
	})

	b.Run("Func_DataReturn_ReuseCall/3Hooks", func(b *testing.B) {
		fn := rData.Func(dm3)
		b.ReportAllocs()
		for b.Loop() {
			v, err := fn(5)
			if err != nil {
				b.Fatal(err)
			}
			benchSink = v
		}
	})

	b.Run("Collect_CreateOnly/1Hook", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			fns := rLife.Collect(m1)
			benchSink = int64(len(fns))
		}
	})

	b.Run("Collect_CreateOnly/3Hooks", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			fns := rLife.Collect(m3)
			benchSink = int64(len(fns))
		}
	})

	b.Run("Collect_ReuseCall/3Hooks", func(b *testing.B) {
		fns := rLife.Collect(m3)
		b.ReportAllocs()
		for b.Loop() {
			for _, fn := range fns {
				if err := fn(ctx); err != nil {
					b.Fatal(err)
				}
			}
		}
	})

	rMin := embedders.Registry[func()](embedders.Names("Run"))
	mm1 := &minModel1{}
	mm3 := &minModel3{}
	mm6 := &minModel6{}
	d5 := &depthVal5{}
	rMin.Register(mm1)
	rMin.Register(mm3)
	rMin.Register(mm6)
	rMin.Register(d5)

	b.Run("Embedders_Extract/1Hook", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			got := rMin.Embedders[benchHookMarker](mm1)
			benchSink = int64(len(got))
		}
	})

	b.Run("Embedders_Extract/3Hooks", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			got := rMin.Embedders[benchHookMarker](mm3)
			benchSink = int64(len(got))
		}
	})

	b.Run("Embedders_Extract/6Hooks", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			got := rMin.Embedders[benchHookMarker](mm6)
			benchSink = int64(len(got))
		}
	})

	b.Run("Walk/1Hook", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			rMin.Walk(mm1, func(depth int, field reflect.StructField) bool {
				benchSink = int64(depth)
				return false
			})
		}
	})

	b.Run("Walk/6Hooks", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			rMin.Walk(mm6, func(depth int, field reflect.StructField) bool {
				benchSink = int64(depth)
				return false
			})
		}
	})

	b.Run("Walk/Depth5", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			rMin.Walk(d5, func(depth int, field reflect.StructField) bool {
				benchSink = int64(depth)
				return false
			})
		}
	})
}

// -----------------------------------------------------------------------------
// Group 7: Go-Django Wrappers (embedder.NewRegistry, bedmaking.Make, FieldByIndexNew)
// -----------------------------------------------------------------------------

func BenchmarkWrappers(b *testing.B) {
	ctx := context.Background()

	// 7A: embedder.NewRegistry (same config as embedder.Init / PreSave / PostSave)
	reg := embedder.NewRegistry("SetupEmbedded")
	reg.Register(&minModel0{})
	reg.Register(&lifeModel1{})
	reg.Register(&lifeModel3{})
	reg.Register(&lifeModel6{})

	b.Run("embedder_Bind/0Hooks", func(b *testing.B) {
		m := &minModel0{}
		b.ReportAllocs()
		for b.Loop() {
			if err := reg.Bind(ctx, m); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("embedder_Bind/1Hook", func(b *testing.B) {
		m := &lifeModel1{}
		b.ReportAllocs()
		for b.Loop() {
			if err := reg.Bind(ctx, m); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("embedder_Bind/3Hooks", func(b *testing.B) {
		m := &lifeModel3{}
		b.ReportAllocs()
		for b.Loop() {
			if err := reg.Bind(ctx, m); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("embedder_Bind/6Hooks", func(b *testing.B) {
		m := &lifeModel6{}
		b.ReportAllocs()
		for b.Loop() {
			if err := reg.Bind(ctx, m); err != nil {
				b.Fatal(err)
			}
		}
	})

	// 7B: bedmaking.Make (same config as attrs.FieldEmbedders)
	bedReg := bedmaking.Make[func(context.Context, *int64) error](bedmaking.Config{
		NameFormat: "%sFields",
		Options: []embedders.Option{
			embedders.OnlyDirectEmbedders(true),
			embedders.ContextArg(true),
			embedders.EmbedValue(false, embedders.Ascend[any](1)),
			embedders.Arg(false, reflect.TypeFor[*int64]()),
		},
	})
	bedReg.Register(&BedModel0{})
	bedReg.Register(&BedModel1{})
	bedReg.Register(&BedModel3{})
	bedReg.Register(&BedModel6{})

	var dst int64
	b.Run("bedmaking_Call/0Hooks", func(b *testing.B) {
		m := &BedModel0{}
		b.ReportAllocs()
		for b.Loop() {
			if err := bedReg.Call(m, ctx, &dst); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("bedmaking_Call/1Hook", func(b *testing.B) {
		m := &BedModel1{}
		b.ReportAllocs()
		for b.Loop() {
			if err := bedReg.Call(m, ctx, &dst); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("bedmaking_Call/3Hooks", func(b *testing.B) {
		m := &BedModel3{}
		b.ReportAllocs()
		for b.Loop() {
			if err := bedReg.Call(m, ctx, &dst); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("bedmaking_Call/6Hooks", func(b *testing.B) {
		m := &BedModel6{}
		b.ReportAllocs()
		for b.Loop() {
			if err := bedReg.Call(m, ctx, &dst); err != nil {
				b.Fatal(err)
			}
		}
	})

	// 7C: embedder.FieldByIndexNew
	b.Run("FieldByIndexNew/Depth1_Prealloc", func(b *testing.B) {
		m := &depthPtr1{h: &minHook[bSlot1]{}}
		rv := reflect.ValueOf(m).Elem()
		idx := []int{0}
		b.ReportAllocs()
		for b.Loop() {
			_, f := embedder.FieldByIndexNew(rv, idx)
			if !f.IsValid() {
				b.Fatal("invalid field")
			}
		}
	})

	b.Run("FieldByIndexNew/Depth3_Prealloc", func(b *testing.B) {
		m := &depthPtr3{c: &depthPtr2{c: &depthPtr1{h: &minHook[bSlot1]{}}}}
		rv := reflect.ValueOf(m).Elem()
		idx := []int{0, 0, 0}
		b.ReportAllocs()
		for b.Loop() {
			_, f := embedder.FieldByIndexNew(rv, idx)
			if !f.IsValid() {
				b.Fatal("invalid field")
			}
		}
	})

	b.Run("FieldByIndexNew/Depth3_NilAlloc", func(b *testing.B) {
		idx := []int{0, 0, 0}
		b.ReportAllocs()
		for b.Loop() {
			m := &depthPtr3{}
			_, f := embedder.FieldByIndexNew(reflect.ValueOf(m).Elem(), idx)
			if !f.IsValid() {
				b.Fatal("invalid field")
			}
		}
	})
}

// -----------------------------------------------------------------------------
// Group 8: Registration & Discovery Cost (Startup / Cold Path)
// -----------------------------------------------------------------------------

func BenchmarkRegister(b *testing.B) {
	b.Run("FirstScan/EmptySmall", func(b *testing.B) {
		obj := &minModel0{}
		b.ReportAllocs()
		for b.Loop() {
			r := embedders.Registry[func()](embedders.Names("Run"))
			r.Register(obj)
		}
	})

	b.Run("FirstScan/EmptyWide50Fields", func(b *testing.B) {
		obj := &wideEmptyModel50{}
		b.ReportAllocs()
		for b.Loop() {
			r := embedders.Registry[func()](embedders.Names("Run"))
			r.Register(obj)
		}
	})

	b.Run("FirstScan/3Hooks_Flat", func(b *testing.B) {
		obj := &lifeModel3{}
		b.ReportAllocs()
		for b.Loop() {
			r := embedders.Registry[func(context.Context) error](
				embedders.Names("SetupEmbedded"),
				embedders.ContextArg(true),
				embedders.EmbedValue(false, embedders.Ascend[any](1)),
			)
			r.Register(obj)
		}
	})

	b.Run("FirstScan/Depth5", func(b *testing.B) {
		obj := &depthVal5{}
		b.ReportAllocs()
		for b.Loop() {
			r := embedders.Registry[func()](embedders.Names("Run"))
			r.Register(obj)
		}
	})

	b.Run("FirstScan/Bedmaking_3Hooks", func(b *testing.B) {
		obj := &BedModel3{}
		b.ReportAllocs()
		for b.Loop() {
			r := bedmaking.Make[func(context.Context, *int64) error](bedmaking.Config{
				NameFormat: "%sFields",
				Options: []embedders.Option{
					embedders.OnlyDirectEmbedders(true),
					embedders.ContextArg(true),
					embedders.EmbedValue(false, embedders.Ascend[any](1)),
					embedders.Arg(false, reflect.TypeFor[*int64]()),
				},
			})
			r.Register(obj)
		}
	})

	b.Run("FirstScan/10FKPtrs_OnlyDirectTrue", func(b *testing.B) {
		obj := &FKHeavyModel{}
		b.ReportAllocs()
		for b.Loop() {
			r := bedmaking.Make[func(context.Context, *int64) error](bedmaking.Config{
				NameFormat: "%sFields",
				Options: []embedders.Option{
					embedders.OnlyDirectEmbedders(true),
					embedders.ContextArg(true),
					embedders.EmbedValue(false, embedders.Ascend[any](1)),
					embedders.Arg(false, reflect.TypeFor[*int64]()),
				},
			})
			r.Register(obj)
		}
	})

	b.Run("FirstScan/10FKPtrs_OnlyDirectFalse", func(b *testing.B) {
		obj := &FKHeavyModel{}
		b.ReportAllocs()
		for b.Loop() {
			r := bedmaking.Make[func(context.Context, *int64) error](bedmaking.Config{
				NameFormat: "%sFields",
				Options: []embedders.Option{
					embedders.OnlyDirectEmbedders(false),
					embedders.ContextArg(true),
					embedders.EmbedValue(false, embedders.Ascend[any](1)),
					embedders.Arg(false, reflect.TypeFor[*int64]()),
				},
			})
			r.Register(obj)
		}
	})

	b.Run("FirstScan/WithBoundary", func(b *testing.B) {
		obj := &BoundaryContainer{}
		b.ReportAllocs()
		for b.Loop() {
			r := embedders.Registry[func()](embedders.Names("Run"))
			r.Register(obj)
		}
	})

	b.Run("FirstScan/WithoutBoundary", func(b *testing.B) {
		obj := &NonBoundaryContainer{}
		b.ReportAllocs()
		for b.Loop() {
			r := embedders.Registry[func()](embedders.Names("Run"))
			r.Register(obj)
		}
	})

	b.Run("RepeatRegister_CachedHit", func(b *testing.B) {
		r := embedders.Registry[func()](embedders.Names("Run"))
		obj := &minModel3{}
		r.Register(obj)
		b.ReportAllocs()
		for b.Loop() {
			r.Register(obj)
		}
	})
}

// -----------------------------------------------------------------------------
// Group 9: Concurrent Read Scaling (atomic snapshot map)
// -----------------------------------------------------------------------------

func BenchmarkParallel(b *testing.B) {
	ctx := context.Background()

	r := embedders.Registry[func(context.Context) error](
		embedders.Names("SetupEmbedded"),
		embedders.ContextArg(true),
		embedders.EmbedValue(false, embedders.Ascend[any](1)),
	)
	registerPopulatedTypes(r, 50)
	r.Register(&minModel0{})
	r.Register(&lifeModel1{})
	r.Register(&lifeModel3{})

	b.Run("Call_Miss", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			m := &minModel0{}
			for pb.Next() {
				if err := r.Call(m, ctx); err != nil {
					b.Error(err)
				}
			}
		})
	})

	b.Run("Call_1Hook", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			m := &lifeModel1{}
			for pb.Next() {
				if err := r.Call(m, ctx); err != nil {
					b.Error(err)
				}
			}
		})
	})

	b.Run("Call_3Hooks", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			m := &lifeModel3{}
			for pb.Next() {
				if err := r.Call(m, ctx); err != nil {
					b.Error(err)
				}
			}
		})
	})

	b.Run("Count_Hit", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			m := &lifeModel3{}
			for pb.Next() {
				_ = r.Count(m)
			}
		})
	})
}
