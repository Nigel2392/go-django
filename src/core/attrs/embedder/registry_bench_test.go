package embedder

import (
	"context"
	"reflect"
	"testing"

	"github.com/Nigel2392/versatile/embedders"
)

func BenchmarkRegistryNoHooks(b *testing.B) {
	obj := &testNoEmbedded{}
	for _, mode := range []string{"Unregistered", "RegisteredEmpty", "RegisteredMixed"} {
		r := embedders.Registry[func(context.Context) error](
			embedders.Names("SetupEmbedded"),
			embedders.ContextArg(true),
			embedders.EmbedValue(false, embedders.Ascend[any](1)),
		)
		if mode != "Unregistered" {
			r.Register(obj)
		}
		if mode == "RegisteredMixed" {
			r.Register(&testSetupEmbedded1{})
		}
		b.Run(mode+"/Call", func(b *testing.B) {
			ctx := b.Context()
			b.ReportAllocs()
			for b.Loop() {
				if err := r.Call(obj, ctx); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(mode+"/Count", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if count := r.Count(obj); count != 0 {
					b.Fatal(count)
				}
			}
		})
	}
}

type benchmarkContextKey struct{}

type benchmarkOwner interface {
	benchmarkSeed() int64
}

type benchmarkLifecycleHook[Role any] struct {
	calls int64
	total int64
}

func (h *benchmarkLifecycleHook[Role]) SetupEmbedded(ctx context.Context, owner benchmarkOwner, field reflect.StructField) {
	h.calls++
	h.total += ctx.Value(benchmarkContextKey{}).(int64) + owner.benchmarkSeed() + int64(len(field.Index))
}

type benchmarkFirstRole struct{}
type benchmarkMiddleRole struct{}
type benchmarkLastRole struct{}

type benchmarkLifecycleModel struct {
	first  benchmarkLifecycleHook[benchmarkFirstRole]
	branch *benchmarkLifecycleBranch
}

func (*benchmarkLifecycleModel) benchmarkSeed() int64 { return 3 }

type benchmarkLifecycleBranch struct {
	middle benchmarkLifecycleHook[benchmarkMiddleRole]
	last   *benchmarkLifecycleHook[benchmarkLastRole]
}

func (*benchmarkLifecycleBranch) benchmarkSeed() int64 { return 5 }

func (m *benchmarkLifecycleModel) checkCalls(b *testing.B, calls int64) {
	b.Helper()
	if m.branch == nil || m.branch.last == nil {
		b.Fatal("binding did not allocate the nested hooks")
	}
	if m.first.calls != calls || m.branch.middle.calls != calls || m.branch.last.calls != calls {
		b.Fatalf("hook calls = %d/%d/%d, want %d each", m.first.calls, m.branch.middle.calls, m.branch.last.calls, calls)
	}
	if m.first.total != calls*15 || m.branch.middle.total != calls*18 || m.branch.last.total != calls*18 {
		b.Fatalf("hook totals = %d/%d/%d, want %d/%d/%d", m.first.total, m.branch.middle.total, m.branch.last.total, calls*15, calls*18, calls*18)
	}
}
