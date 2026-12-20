//go:build test
// +build test

package queries_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/Nigel2392/go-django/djester/quest"
	queries "github.com/Nigel2392/go-django/queries/src"
	qerrors "github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-signals"
)

type actorEmbedderEventSink interface {
	RecordEvent(ev string)
}

// GenericActorMixin verifies generic type-parameter stripping (e.g. GenericActorMixin[E] -> BeforeGenericActorMixinSave)
// and concrete owner binding via Ascend[any](1).
type GenericActorMixin[E actorEmbedderEventSink] struct {
	beforeCreateErr error
	afterQueryErr   error
	validateErr     error
	skipBeforeSave  bool
}

func (m *GenericActorMixin[E]) ValidateGenericActorMixin(_ context.Context, owner E) error {
	owner.RecordEvent("generic:Validate")
	return m.validateErr
}

func (m *GenericActorMixin[E]) BeforeGenericActorMixinCreate(_ context.Context, owner E) error {
	owner.RecordEvent("generic:BeforeCreate")
	return m.beforeCreateErr
}
func (m *GenericActorMixin[E]) AfterGenericActorMixinCreate(_ context.Context, owner E) error {
	owner.RecordEvent("generic:AfterCreate")
	return nil
}
func (m *GenericActorMixin[E]) BeforeGenericActorMixinUpdate(_ context.Context, owner E) error {
	owner.RecordEvent("generic:BeforeUpdate")
	return nil
}
func (m *GenericActorMixin[E]) AfterGenericActorMixinUpdate(_ context.Context, owner E) error {
	owner.RecordEvent("generic:AfterUpdate")
	return nil
}
func (m *GenericActorMixin[E]) BeforeGenericActorMixinSave(_ context.Context, owner E) error {
	owner.RecordEvent("generic:BeforeSave")
	if m.skipBeforeSave {
		return qerrors.NotImplemented
	}
	return nil
}
func (m *GenericActorMixin[E]) AfterGenericActorMixinSave(_ context.Context, owner E) error {
	owner.RecordEvent("generic:AfterSave")
	return nil
}
func (m *GenericActorMixin[E]) BeforeGenericActorMixinDelete(_ context.Context, owner E) error {
	owner.RecordEvent("generic:BeforeDelete")
	return nil
}
func (m *GenericActorMixin[E]) AfterGenericActorMixinDelete(_ context.Context, owner E) error {
	owner.RecordEvent("generic:AfterDelete")
	return nil
}
func (m *GenericActorMixin[E]) AfterGenericActorMixinQuery(_ context.Context, owner E) error {
	owner.RecordEvent("generic:AfterQuery")
	return m.afterQueryErr
}

// SiblingActorMixin tests signature flexibility (void, ctx-only, attrs.Definer, reflect.StructField)
// and sibling composition alongside GenericActorMixin.
type SiblingActorMixin struct {
	lastFieldName string
	voidCalls     int
}

func (m *SiblingActorMixin) BeforeSiblingActorMixinCreate() {
	m.voidCalls++
}
func (m *SiblingActorMixin) BeforeSiblingActorMixinSave(_ context.Context, owner attrs.Definer, sf reflect.StructField) error {
	m.lastFieldName = sf.Name
	if sink, ok := owner.(actorEmbedderEventSink); ok {
		sink.RecordEvent("sibling:BeforeSave:" + sf.Name)
	}
	return nil
}
func (m *SiblingActorMixin) AfterSiblingActorMixinSave(_ context.Context, owner attrs.Definer) error {
	if sink, ok := owner.(actorEmbedderEventSink); ok {
		sink.RecordEvent("sibling:AfterSave")
	}
	return nil
}
func (m *SiblingActorMixin) AfterSiblingActorMixinQuery(_ context.Context, owner attrs.Definer) {
	if sink, ok := owner.(actorEmbedderEventSink); ok {
		sink.RecordEvent("sibling:AfterQuery")
	}
}

// LegacySaveEmbeddedMixin verifies legacy PreSaveEmbedded / PostSaveEmbedded hooks still fire
// (exactly once) both when the outer model implements ActsBeforeSave/ActsAfterSave and when it doesn't.
type LegacySaveEmbeddedMixin struct{}

func (m *LegacySaveEmbeddedMixin) PreSaveEmbedded(_ context.Context, owner attrs.Definer) error {
	if sink, ok := owner.(actorEmbedderEventSink); ok {
		sink.RecordEvent("legacy:PreSaveEmbedded")
	}
	return nil
}
func (m *LegacySaveEmbeddedMixin) PostSaveEmbedded(_ context.Context, owner attrs.Definer) error {
	if sink, ok := owner.(actorEmbedderEventSink); ok {
		sink.RecordEvent("legacy:PostSaveEmbedded")
	}
	return nil
}

// ConcreteOwnerMixin takes a concrete model pointer (*QSEmbedActorPlain) to verify Ascend preserves concrete types.
type ConcreteOwnerMixin struct {
	sawConcreteName string
}

func (m *ConcreteOwnerMixin) AfterConcreteOwnerMixinQuery(_ context.Context, owner *QSEmbedActorPlain) error {
	m.sawConcreteName = owner.Name
	owner.events = append(owner.events, "concrete:AfterQuery:"+owner.Name)
	return nil
}
func (m *ConcreteOwnerMixin) BeforeConcreteOwnerMixinCreate(_ context.Context, owner *QSEmbedActorPlain) error {
	owner.events = append(owner.events, "concrete:BeforeCreate:"+owner.Name)
	return nil
}
func (m *ConcreteOwnerMixin) AfterConcreteOwnerMixinCreate(_ context.Context, owner *QSEmbedActorPlain) error {
	owner.events = append(owner.events, "concrete:AfterCreate:"+owner.Name)
	return nil
}

// QSEmbedActorWithOuter implements all outer Acts* interfaces AND embeds all 3 mixins.
type QSEmbedActorWithOuter struct {
	models.Model `table:"qs_embed_actor_outer"`
	GenericActorMixin[*QSEmbedActorWithOuter]
	SiblingActorMixin
	LegacySaveEmbeddedMixin

	ID     int64
	Name   string
	events []string
}

func (m *QSEmbedActorWithOuter) RecordEvent(ev string) {
	m.events = append(m.events, ev)
}

func (m *QSEmbedActorWithOuter) FieldDefs(ctx context.Context) attrs.Definitions {
	return m.Model.Define(ctx, m,
		attrs.NewField(m, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(m, "Name", &attrs.Config{}),
	)
}

func (m *QSEmbedActorWithOuter) BeforeCreate(_ context.Context) error {
	m.RecordEvent("outer:BeforeCreate")
	return nil
}
func (m *QSEmbedActorWithOuter) AfterCreate(_ context.Context) error {
	m.RecordEvent("outer:AfterCreate")
	return nil
}
func (m *QSEmbedActorWithOuter) BeforeUpdate(_ context.Context) error {
	m.RecordEvent("outer:BeforeUpdate")
	return nil
}
func (m *QSEmbedActorWithOuter) AfterUpdate(_ context.Context) error {
	m.RecordEvent("outer:AfterUpdate")
	return nil
}
func (m *QSEmbedActorWithOuter) BeforeSave(_ context.Context) error {
	m.RecordEvent("outer:BeforeSave")
	return nil
}
func (m *QSEmbedActorWithOuter) AfterSave(ctx context.Context) error {
	m.RecordEvent("outer:AfterSave")
	return m.Model.AfterSave(ctx)
}
func (m *QSEmbedActorWithOuter) BeforeDelete(_ context.Context) error {
	m.RecordEvent("outer:BeforeDelete")
	return nil
}
func (m *QSEmbedActorWithOuter) AfterDelete(_ context.Context) error {
	m.RecordEvent("outer:AfterDelete")
	return nil
}
func (m *QSEmbedActorWithOuter) AfterQuery(ctx context.Context) error {
	m.RecordEvent("outer:AfterQuery")
	return m.Model.AfterQuery(ctx)
}
func (m *QSEmbedActorWithOuter) Validate(ctx context.Context) error {
	m.RecordEvent("outer:Validate")
	return m.Model.Validate(ctx)
}

// QSEmbedActorPlain implements NO Acts* interfaces at all (does not embed models.Model),
// verifying Actor(), Create/Update/Delete, and AfterQuery all work purely via embedded mixins
// and that legacy PreSaveEmbedded/PostSaveEmbedded fire exactly once (no double-firing via signal).
type QSEmbedActorPlain struct {
	ConcreteOwnerMixin
	LegacySaveEmbeddedMixin

	ID     int64
	Name   string
	events []string
}

func (m *QSEmbedActorPlain) RecordEvent(ev string) {
	m.events = append(m.events, ev)
}

func (m *QSEmbedActorPlain) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		attrs.NewField(m, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(m, "Name", &attrs.Config{}),
	).WithTableName("qs_embed_actor_plain")
}

// QSEmbedActorParent holds a pointer field to *QSEmbedActorZeroAlloc and *QSEmbedActorPlain
// to verify OnlyDirectEmbedders(true) prevents new actor embedders from walking into FK pointer fields.
type QSEmbedActorParent struct {
	ID    int64
	Child *QSEmbedActorZeroAlloc
}

func (m *QSEmbedActorParent) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		attrs.NewField(m, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
	).WithTableName("qs_embed_actor_parent")
}

// ZeroAllocActorMixin performs no heap allocations inside the hook so we can verify
// that AfterQueryEmbedders.Call + Ascend concrete/interface binding itself allocates 0 bytes.
type ZeroAllocActorMixin struct {
	hits int64
}

func (m *ZeroAllocActorMixin) AfterZeroAllocActorMixinQuery(_ context.Context, owner *QSEmbedActorZeroAlloc) error {
	m.hits += owner.ID
	return nil
}

type QSEmbedActorZeroAlloc struct {
	ZeroAllocActorMixin
	ID int64
}

func (m *QSEmbedActorZeroAlloc) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		attrs.NewField(m, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
	).WithTableName("qs_embed_actor_zeroalloc")
}

func init() {
	t1 := quest.Table[*testing.T](nil, &QSEmbedActorWithOuter{})
	t1.IfNotExists = true
	t1.Create()

	t2 := quest.Table[*testing.T](nil, &QSEmbedActorPlain{})
	t2.IfNotExists = true
	t2.Create()
}

func TestQuerySet_ActorEmbedders_OrderAndComposition(t *testing.T) {
	ctx, tx, err := queries.StartTransaction(t.Context())
	if err != nil {
		t.Fatalf("StartTransaction failed: %v", err)
	}
	defer tx.Rollback(ctx)

	// Attach per-model listeners to all 8 signals to verify they ALWAYS fire even when Acts* interfaces are implemented.
	var sigEvents []string
	recordSig := func(label string) func(context.Context, signals.Signal[queries.ModelSignal], queries.ModelSignal) error {
		return func(_ context.Context, _ signals.Signal[queries.ModelSignal], _ queries.ModelSignal) error {
			sigEvents = append(sigEvents, label)
			return nil
		}
	}
	cancels := []func(context.Context){
		queries.Listen(&QSEmbedActorWithOuter{}, queries.SignalPreModelCreate, recordSig("sig:PreCreate")),
		queries.Listen(&QSEmbedActorWithOuter{}, queries.SignalPostModelCreate, recordSig("sig:PostCreate")),
		queries.Listen(&QSEmbedActorWithOuter{}, queries.SignalPreModelUpdate, recordSig("sig:PreUpdate")),
		queries.Listen(&QSEmbedActorWithOuter{}, queries.SignalPostModelUpdate, recordSig("sig:PostUpdate")),
		queries.Listen(&QSEmbedActorWithOuter{}, queries.SignalPreModelSave, recordSig("sig:PreSave")),
		queries.Listen(&QSEmbedActorWithOuter{}, queries.SignalPostModelSave, recordSig("sig:PostSave")),
		queries.Listen(&QSEmbedActorWithOuter{}, queries.SignalPreModelDelete, recordSig("sig:PreDelete")),
		queries.Listen(&QSEmbedActorWithOuter{}, queries.SignalPostModelDelete, recordSig("sig:PostDelete")),
	}
	defer func() {
		for _, cancel := range cancels {
			cancel(ctx)
		}
	}()

	qs := queries.GetQuerySet(&QSEmbedActorWithOuter{}).WithContext(ctx)

	obj := &QSEmbedActorWithOuter{Name: "alpha"}
	created, err := qs.ExplicitSave().Create(obj)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	// Before*: embedders -> outer -> signal (incl. legacy PreSaveEmbedded).
	// After*:  outer -> embedders -> signal (incl. legacy PostSaveEmbedded).
	wantCreate := []string{
		"generic:BeforeCreate",
		"outer:BeforeCreate",
		"generic:BeforeSave",
		"sibling:BeforeSave:SiblingActorMixin",
		"outer:BeforeSave",
		"legacy:PreSaveEmbedded",
		"generic:Validate",
		"outer:Validate",
		"outer:AfterCreate",
		"generic:AfterCreate",
		"outer:AfterSave",
		"generic:AfterSave",
		"sibling:AfterSave",
		"legacy:PostSaveEmbedded",
	}
	if !slices.Equal(created.events, wantCreate) {
		t.Errorf("Create events mismatch:\n got: %v\nwant: %v", created.events, wantCreate)
	}
	wantCreateSigs := []string{"sig:PreCreate", "sig:PreSave", "sig:PostCreate", "sig:PostSave"}
	if !slices.Equal(sigEvents, wantCreateSigs) {
		t.Errorf("Create signals mismatch:\n got: %v\nwant: %v", sigEvents, wantCreateSigs)
	}
	if created.SiblingActorMixin.voidCalls != 1 {
		t.Errorf("expected void BeforeSiblingActorMixinCreate to run once, got %d", created.SiblingActorMixin.voidCalls)
	}
	if created.SiblingActorMixin.lastFieldName != "SiblingActorMixin" {
		t.Errorf("expected StructField name SiblingActorMixin, got %q", created.SiblingActorMixin.lastFieldName)
	}

	// Query back via Get() -> AfterQuery fires outer then embedders.
	row, err := qs.Filter("ID", created.ID).Get()
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	wantQuery := []string{
		"outer:AfterQuery",
		"generic:AfterQuery",
		"sibling:AfterQuery",
	}
	if !slices.Equal(row.Object.events, wantQuery) {
		t.Errorf("Get AfterQuery events mismatch:\n got: %v\nwant: %v", row.Object.events, wantQuery)
	}

	// Update -> BeforeUpdate -> BeforeSave, then AfterUpdate -> AfterSave (including PreUpdate/PostUpdate signals).
	created.events = nil
	sigEvents = nil
	created.Name = "beta"
	if _, err := qs.ExplicitSave().Filter("ID", created.ID).Update(created); err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	wantUpdate := []string{
		"generic:BeforeUpdate",
		"outer:BeforeUpdate",
		"generic:BeforeSave",
		"sibling:BeforeSave:SiblingActorMixin",
		"outer:BeforeSave",
		"legacy:PreSaveEmbedded",
		"generic:Validate",
		"outer:Validate",
		"outer:AfterUpdate",
		"generic:AfterUpdate",
		"outer:AfterSave",
		"generic:AfterSave",
		"sibling:AfterSave",
		"legacy:PostSaveEmbedded",
	}
	if !slices.Equal(created.events, wantUpdate) {
		t.Errorf("Update events mismatch:\n got: %v\nwant: %v", created.events, wantUpdate)
	}
	wantUpdateSigs := []string{"sig:PreUpdate", "sig:PreSave", "sig:PostUpdate", "sig:PostSave"}
	if !slices.Equal(sigEvents, wantUpdateSigs) {
		t.Errorf("Update signals mismatch:\n got: %v\nwant: %v", sigEvents, wantUpdateSigs)
	}

	// Delete -> BeforeDelete (embedder -> outer -> signal), then AfterDelete (outer -> embedder -> signal).
	created.events = nil
	sigEvents = nil
	if _, err := qs.Delete(created); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	wantDelete := []string{
		"generic:BeforeDelete",
		"outer:BeforeDelete",
		"outer:AfterDelete",
		"generic:AfterDelete",
	}
	if !slices.Equal(created.events, wantDelete) {
		t.Errorf("Delete events mismatch:\n got: %v\nwant: %v", created.events, wantDelete)
	}
	wantDeleteSigs := []string{"sig:PreDelete", "sig:PostDelete"}
	if !slices.Equal(sigEvents, wantDeleteSigs) {
		t.Errorf("Delete signals mismatch:\n got: %v\nwant: %v", sigEvents, wantDeleteSigs)
	}
}

func TestQuerySet_ActorEmbedders_PlainModelAndConcreteOwner(t *testing.T) {
	ctx, tx, err := queries.StartTransaction(t.Context())
	if err != nil {
		t.Fatalf("StartTransaction failed: %v", err)
	}
	defer tx.Rollback(ctx)

	qs := queries.GetQuerySet(&QSEmbedActorPlain{}).WithContext(ctx)

	obj := &QSEmbedActorPlain{Name: "plain-one"}
	created, err := qs.Create(obj)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	// Verify concrete owner pointer binding AND that legacy PreSaveEmbedded/PostSaveEmbedded fire exactly once.
	wantCreate := []string{
		"concrete:BeforeCreate:plain-one",
		"legacy:PreSaveEmbedded",
		"concrete:AfterCreate:plain-one",
		"legacy:PostSaveEmbedded",
	}
	if !slices.Equal(created.events, wantCreate) {
		t.Errorf("plain Create events mismatch:\n got: %v\nwant: %v", created.events, wantCreate)
	}

	// Verify AfterQuery runs on a model that does NOT implement ActsAfterQuery.
	row, err := qs.Filter("ID", created.ID).Get()
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	wantQuery := []string{"concrete:AfterQuery:plain-one"}
	if !slices.Equal(row.Object.events, wantQuery) {
		t.Errorf("plain Get AfterQuery events mismatch:\n got: %v\nwant: %v", row.Object.events, wantQuery)
	}
	if row.Object.ConcreteOwnerMixin.sawConcreteName != "plain-one" {
		t.Errorf("expected concrete owner Name=%q, got %q", "plain-one", row.Object.ConcreteOwnerMixin.sawConcreteName)
	}

	// Verify Actor(obj) directly activates when only embedded mixins exist (no outer Acts* interfaces).
	manual := &QSEmbedActorPlain{Name: "manual"}
	actCtx, err := queries.Actor(manual).BeforeCreate(ctx)
	if err != nil {
		t.Fatalf("Actor.BeforeCreate failed: %v", err)
	}
	if !slices.Equal(manual.events, []string{"concrete:BeforeCreate:manual", "legacy:PreSaveEmbedded"}) {
		t.Errorf("manual Actor.BeforeCreate events = %v", manual.events)
	}
	// Context dedup prevents re-execution on the same context.
	if _, err := queries.Actor(manual).BeforeCreate(actCtx); err != nil {
		t.Fatalf("Actor.BeforeCreate dedup failed: %v", err)
	}
	if len(manual.events) != 2 {
		t.Errorf("expected dedup to keep 2 events, got %v", manual.events)
	}
}

func TestQuerySet_ActorEmbedders_ErrorsSkipAndDirectBoundary(t *testing.T) {
	ctx, tx, err := queries.StartTransaction(t.Context())
	if err != nil {
		t.Fatalf("StartTransaction failed: %v", err)
	}
	defer tx.Rollback(ctx)

	qs := queries.GetQuerySet(&QSEmbedActorWithOuter{}).WithContext(ctx)

	t.Run("BeforeCreateErrorAbortsWrite", func(t *testing.T) {
		boom := errors.New("mixin rejected create")
		obj := &QSEmbedActorWithOuter{Name: "rejected"}
		obj.GenericActorMixin.beforeCreateErr = boom

		if _, err := qs.ExplicitSave().Create(obj); !errors.Is(err, boom) {
			t.Fatalf("expected error %v, got %v", boom, err)
		}
		// Outer BeforeCreate must NOT have run after embedder errored.
		if slices.Contains(obj.events, "outer:BeforeCreate") {
			t.Errorf("outer:BeforeCreate should not run after embedder error: %v", obj.events)
		}
		cnt, err := qs.Filter("Name", "rejected").Count()
		if err != nil {
			t.Fatalf("Count failed: %v", err)
		}
		if cnt != 0 {
			t.Errorf("expected 0 persisted rows after BeforeCreate abort, got %d", cnt)
		}
	})

	t.Run("NotImplementedSkippedGracefully", func(t *testing.T) {
		obj := &QSEmbedActorWithOuter{Name: "skipped-before-save"}
		obj.GenericActorMixin.skipBeforeSave = true

		created, err := qs.ExplicitSave().Create(obj)
		if err != nil {
			t.Fatalf("expected NotImplemented to skip gracefully, got %v", err)
		}
		if !slices.Contains(created.events, "outer:BeforeSave") {
			t.Errorf("expected outer:BeforeSave to still run after NotImplemented skip: %v", created.events)
		}
	})

	t.Run("ValidateEmbedderAbortsBeforeOuterAndWrite", func(t *testing.T) {
		boom := errors.New("mixin validation failed")
		obj := &QSEmbedActorWithOuter{Name: "invalid-row"}
		obj.GenericActorMixin.validateErr = boom

		if _, err := qs.ExplicitSave().Create(obj); !errors.Is(err, boom) {
			t.Fatalf("expected validation error %v, got %v", boom, err)
		}
		if !slices.Contains(obj.events, "generic:Validate") {
			t.Errorf("expected generic:Validate to run: %v", obj.events)
		}
		if slices.Contains(obj.events, "outer:Validate") {
			t.Errorf("outer:Validate should not run after embedder validation failure: %v", obj.events)
		}
		cnt, err := qs.Filter("Name", "invalid-row").Count()
		if err != nil {
			t.Fatalf("Count failed: %v", err)
		}
		if cnt != 0 {
			t.Errorf("expected 0 rows persisted after validation error, got %d", cnt)
		}
	})

	t.Run("OnlyDirectEmbeddersSkipsPointerFields", func(t *testing.T) {
		child := &QSEmbedActorZeroAlloc{ID: 42}
		parent := &QSEmbedActorParent{ID: 1, Child: child}
		if _, err := queries.Actor(parent).AfterQuery(ctx); err != nil {
			t.Fatalf("Actor(parent).AfterQuery failed: %v", err)
		}
		if child.ZeroAllocActorMixin.hits != 0 {
			t.Errorf("pointer field Child should not receive parent actor embedder hooks: hits=%d", child.ZeroAllocActorMixin.hits)
		}
	})
}

func TestQuerySet_ActorEmbedders_ZeroAllocHotPath(t *testing.T) {
	ctx := t.Context()
	zero := &QSEmbedActorZeroAlloc{ID: 7}
	// Warm up registry & itab caches.
	if err := queries.AfterQueryEmbedders.Call(zero, ctx); err != nil {
		t.Fatalf("warmup Call failed: %v", err)
	}
	if zero.ZeroAllocActorMixin.hits != 7 {
		t.Fatalf("expected hits=7 after warmup, got %d", zero.ZeroAllocActorMixin.hits)
	}

	allocs := testing.AllocsPerRun(200, func() {
		if err := queries.AfterQueryEmbedders.Call(zero, ctx); err != nil {
			t.Fatalf("Call failed: %v", err)
		}
	})
	if allocs != 0 {
		t.Errorf("expected 0 allocs for AfterQueryEmbedders.Call (no RootContext, concrete Ascend), got %.1f allocs/op", allocs)
	}

	// Verify model with 0 actor embedders pays 0 allocs on AfterQueryEmbedders.Call.
	noHooks := &QSEmbedActorParent{ID: 1}
	if err := queries.AfterQueryEmbedders.Call(noHooks, ctx); err != nil {
		t.Fatalf("warmup empty Call failed: %v", err)
	}
	emptyAllocs := testing.AllocsPerRun(200, func() {
		if err := queries.AfterQueryEmbedders.Call(noHooks, ctx); err != nil {
			t.Fatalf("empty Call failed: %v", err)
		}
	})
	if emptyAllocs != 0 {
		t.Errorf("expected 0 allocs for model without AfterQuery embedders, got %.1f allocs/op", emptyAllocs)
	}
}
