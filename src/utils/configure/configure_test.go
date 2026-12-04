package configure

import (
	"reflect"
	"sync"
	"testing"
)

type testModelA struct {
	Name string
}

type testModelB struct {
	ID int
}

type testModelUnregistered struct{}

func newTestRegistry() *registry {
	return &registry{
		_finders: make(map[ConfigKey]struct{}),
		libs:     make(map[string][]func() []any),
		found:    make(map[ConfigKey]map[reflect.Type]any),
	}
}

func assertPanics(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic, got none")
		}
	}()
	fn()
}

func TestNewKey_ConfigKey(t *testing.T) {
	reg := newTestRegistry()
	key := reg.NewKey[string]("model_name")

	if got := key.ConfigKey(); got != "model_name" {
		t.Fatalf("ConfigKey() = %q, want %q", got, "model_name")
	}
}

func TestFinder_Methods(t *testing.T) {
	f := finder[string]{
		cnfKey: "label",
		find: func(obj any) (string, bool) {
			if m, ok := obj.(testModelA); ok {
				return m.Name, true
			}
			return "", false
		},
	}

	if got := f.key(); got != "label" {
		t.Fatalf("key() = %q, want %q", got, "label")
	}

	if f.matches(nil) {
		t.Fatal("matches(nil) = true, want false")
	}
	if f.matches(123) {
		t.Fatal("matches(123) = true, want false")
	}
	if !f.matches("ok") {
		t.Fatal("matches(\"ok\") = false, want true")
	}

	val, ok := f.findForObj(testModelA{Name: "alpha"})
	if !ok || val != "alpha" {
		t.Fatalf("findForObj(testModelA) = (%v, %v), want (%q, true)", val, ok, "alpha")
	}

	val, ok = f.findForObj(testModelB{ID: 1})
	if ok || val != "" {
		t.Fatalf("findForObj(testModelB) = (%v, %v), want (\"\", false)", val, ok)
	}
}

func TestRegisterFinder(t *testing.T) {
	t.Run("registers finder on registry", func(t *testing.T) {
		reg := newTestRegistry()
		key := reg.NewKey[string]("k1")

		key.RegisterFinder(func(obj any) (string, bool) {
			return "v", true
		})

		if len(reg.finders) != 1 {
			t.Fatalf("len(reg.finders) = %d, want 1", len(reg.finders))
		}
		if reg.finders[0].key() != "k1" {
			t.Fatalf("finder key = %q, want %q", reg.finders[0].key(), "k1")
		}
	})

	t.Run("panics on duplicate key", func(t *testing.T) {
		reg := newTestRegistry()
		key := reg.NewKey[string]("dup")

		key.RegisterFinder(func(any) (string, bool) { return "", false })
		assertPanics(t, func() {
			key.RegisterFinder(func(any) (string, bool) { return "", false })
		})
	})

	t.Run("panics when registry is already ready", func(t *testing.T) {
		reg := newTestRegistry()
		reg.ready = true
		key := reg.NewKey[string]("late")

		assertPanics(t, func() {
			key.RegisterFinder(func(any) (string, bool) { return "", false })
		})
	})
}

func TestRegisterSearchLibrary(t *testing.T) {
	t.Run("registers library functions", func(t *testing.T) {
		reg := newTestRegistry()
		fn1 := func() []any { return []any{testModelA{Name: "a"}} }
		fn2 := func() []any { return []any{testModelB{ID: 1}} }

		reg.RegisterSearchLibrary("core", fn1, fn2)

		got, ok := reg.libs["core"]
		if !ok {
			t.Fatal("expected library \"core\" to be registered")
		}
		if len(got) != 2 {
			t.Fatalf("len(reg.libs[\"core\"]) = %d, want 2", len(got))
		}
	})

	t.Run("panics on duplicate library key", func(t *testing.T) {
		reg := newTestRegistry()
		reg.RegisterSearchLibrary("core", func() []any { return nil })

		assertPanics(t, func() {
			reg.RegisterSearchLibrary("core", func() []any { return nil })
		})
	})

	t.Run("panics when registry is already ready", func(t *testing.T) {
		reg := newTestRegistry()
		reg.ready = true

		assertPanics(t, func() {
			reg.RegisterSearchLibrary("late", func() []any { return nil })
		})
	})
}

func TestMakeReadyAndFindConfig(t *testing.T) {
	reg := newTestRegistry()

	type myAny any

	nameKey := reg.NewKey[string]("name")
	fnKey := reg.NewKey[func() int]("id_fn")
	nilResultKey := reg.NewKey[myAny]("nil_opt")

	nameKey.RegisterFinder(func(obj any) (string, bool) {
		switch v := obj.(type) {
		case testModelA:
			return v.Name, true
		case *testModelA:
			return "ptr:" + v.Name, true
		default:
			return "", false
		}
	})

	fnKey.RegisterFinder(func(obj any) (func() int, bool) {
		if v, ok := obj.(testModelB); ok {
			id := v.ID
			return func() int { return id }, true
		}
		return nil, false
	})

	nilResultKey.RegisterFinder(func(obj any) (myAny, bool) {
		if _, ok := obj.(testModelA); ok {
			return nil, true
		}
		return nil, false
	})

	reg.RegisterSearchLibrary("models", func() []any {
		return []any{
			testModelA{Name: "alpha"},
			&testModelA{Name: "alpha_ptr"},
			testModelB{ID: 42},
		}
	})

	reg.makeReady()

	if !reg.ready {
		t.Fatal("reg.ready = false after makeReady(), want true")
	}

	t.Run("finds value type config", func(t *testing.T) {
		got, ok := nameKey.FindConfig(testModelA{})
		if !ok || got != "alpha" {
			t.Fatalf("FindConfig(testModelA) = (%q, %v), want (%q, true)", got, ok, "alpha")
		}
	})

	t.Run("finds pointer type config separately from value type", func(t *testing.T) {
		got, ok := nameKey.FindConfig(&testModelA{})
		if !ok || got != "ptr:alpha_ptr" {
			t.Fatalf("FindConfig(*testModelA) = (%q, %v), want (%q, true)", got, ok, "ptr:alpha_ptr")
		}
	})

	t.Run("finds function config", func(t *testing.T) {
		fn, ok := fnKey.FindConfig(testModelB{})
		if !ok || fn == nil || fn() != 42 {
			t.Fatalf("FindConfig(testModelB) = (%T, %v), want func returning 42", fn, ok)
		}
	})

	t.Run("direct registry FindConfig lookup", func(t *testing.T) {
		got, ok := reg.FindConfig[string]("name", testModelA{})
		if !ok || got != "alpha" {
			t.Fatalf("reg.FindConfig(name, testModelA) = (%q, %v), want (%q, true)", got, ok, "alpha")
		}
	})

	t.Run("returns false for unregistered model type", func(t *testing.T) {
		got, ok := nameKey.FindConfig(testModelUnregistered{})
		if ok || got != "" {
			t.Fatalf("FindConfig(testModelUnregistered) = (%q, %v), want (\"\", false)", got, ok)
		}
	})

	t.Run("returns false for unregistered key", func(t *testing.T) {
		missing := reg.NewKey[string]("does_not_exist")
		got, ok := missing.FindConfig(testModelA{})
		if ok || got != "" {
			t.Fatalf("missing.FindConfig(testModelA) = (%q, %v), want (\"\", false)", got, ok)
		}
	})

	t.Run("returns false when stored config type mismatches requested T", func(t *testing.T) {
		wrongTypeKey := reg.NewKey[int]("name")
		got, ok := wrongTypeKey.FindConfig(testModelA{})
		if ok || got != 0 {
			t.Fatalf("wrongTypeKey.FindConfig(testModelA) = (%d, %v), want (0, false)", got, ok)
		}
	})

	t.Run("rejects nil return value via matches", func(t *testing.T) {
		got, ok := nilResultKey.FindConfig(testModelA{})
		if ok || got != nil {
			t.Fatalf("nilResultKey.FindConfig(testModelA) = (%v, %v), want (nil, false)", got, ok)
		}
	})
}

func TestMakeReady_DeduplicatesTypesAcrossLibraries(t *testing.T) {
	reg := newTestRegistry()
	key := reg.NewKey[string]("source")

	calls := 0
	key.RegisterFinder(func(obj any) (string, bool) {
		if m, ok := obj.(testModelA); ok {
			calls++
			return m.Name, true
		}
		return "", false
	})

	reg.RegisterSearchLibrary("lib1", func() []any {
		return []any{testModelA{Name: "first"}}
	})
	reg.RegisterSearchLibrary("lib2", func() []any {
		return []any{testModelA{Name: "second"}}
	})

	reg.makeReady()

	got, ok := key.FindConfig(testModelA{})
	if !ok || got != "first" {
		t.Fatalf("FindConfig(testModelA) = (%q, %v), want (%q, true)", got, ok, "first")
	}
	if calls != 1 {
		t.Fatalf("finder called %d times for duplicate type, want 1", calls)
	}
}

func TestFindConfig_ConcurrentReads(t *testing.T) {
	reg := newTestRegistry()
	key := reg.NewKey[string]("concurrent")

	key.RegisterFinder(func(obj any) (string, bool) {
		if m, ok := obj.(testModelA); ok {
			return m.Name, true
		}
		return "", false
	})
	reg.RegisterSearchLibrary("lib", func() []any {
		return []any{testModelA{Name: "ok"}}
	})

	reg.makeReady()

	const goroutines = 32
	const iterations = 100

	var wg sync.WaitGroup
	wg.Add(goroutines)

	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				got, ok := key.FindConfig(testModelA{})
				if !ok || got != "ok" {
					t.Errorf("FindConfig(testModelA) = (%q, %v), want (%q, true)", got, ok, "ok")
					return
				}
			}
		}()
	}

	wg.Wait()
}
