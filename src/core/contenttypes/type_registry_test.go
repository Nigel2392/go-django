package contenttypes_test

import (
	"encoding/json"
	"reflect"
	"sync"
	"testing"
	"unsafe"

	"github.com/Nigel2392/go-django/src/core/contenttypes"
)

type cachedModelA struct {
	ID int
}

type cachedModelB struct {
	Name string
}

// TestTypeRegistryCachesAndCastsVariants verifies standalone and global registries reuse cached metadata across generic variants.
func TestTypeRegistryCachesAndCastsVariants(t *testing.T) {
	reg := contenttypes.NewTypeRegistry()

	a1 := reg.NewContentType(&cachedModelA{})
	a2 := reg.NewContentType(&cachedModelA{})
	aAny := reg.NewContentType[any](&cachedModelA{})
	aReflect := reg.NewRContentType[*cachedModelA](reflect.TypeFor[*cachedModelA]())
	aChanged := contenttypes.ChangeBaseType[*cachedModelA, any](a1)
	aGet := reg.Get(&cachedModelA{})
	aForType := reg.ForType(reflect.TypeFor[*cachedModelA]())

	basePtr := unsafe.Pointer(a1)
	for name, ptr := range map[string]unsafe.Pointer{
		"repeat":      unsafe.Pointer(a2),
		"any":         unsafe.Pointer(aAny),
		"reflect":     unsafe.Pointer(aReflect),
		"changeBase":  unsafe.Pointer(aChanged),
		"get":         unsafe.Pointer(aGet.(*contenttypes.BaseContentType[any])),
		"forType":     unsafe.Pointer(aForType.(*contenttypes.BaseContentType[any])),
	} {
		if ptr != basePtr {
			t.Fatalf("%s returned a different cached instance: %p != %p", name, ptr, basePtr)
		}
	}

	// Ensure standalone TypeRegistry entries are isolated from the global registry.
	globalA := contenttypes.NewContentType(&cachedModelA{})
	if unsafe.Pointer(globalA) == basePtr {
		t.Fatal("standalone TypeRegistry shared pointer with global registry")
	}
	if globalA.TypeName() != a1.TypeName() || globalA.ShortTypeName() != a1.ShortTypeName() || globalA.AppLabel() != a1.AppLabel() {
		t.Fatalf("metadata mismatch: global=%q/%q/%q local=%q/%q/%q",
			globalA.TypeName(), globalA.ShortTypeName(), globalA.AppLabel(),
			a1.TypeName(), a1.ShortTypeName(), a1.AppLabel(),
		)
	}
	if globalA.String() != globalA.TypeName() {
		t.Fatalf("String() = %q, want %q", globalA.String(), globalA.TypeName())
	}
}

// TestCachedContentTypeZeroAllocs verifies hot lookups and string accessors do not allocate after warm-up.
func TestCachedContentTypeZeroAllocs(t *testing.T) {
	reg := contenttypes.NewContentTypeRegistry()
	def := &contenttypes.ContentTypeDefinition{
		ContentObject: &cachedModelA{},
	}
	reg.Register(def)

	obj := &cachedModelA{}
	objType := reflect.TypeFor[*cachedModelA]()

	// Warm caches once.
	ct := contenttypes.NewContentType(obj)
	_ = reg.DefinitionForObject(obj)
	_ = reg.DefinitionForObject(objType)

	if allocs := testing.AllocsPerRun(100, func() {
		c := contenttypes.NewContentType(obj)
		_ = c.TypeName()
		_ = c.ShortTypeName()
		_ = c.AppLabel()
		_ = c.String()
	}); allocs != 0 {
		t.Fatalf("NewContentType + accessors allocated %.1f times, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		_ = contenttypes.NewRContentType[*cachedModelA](objType)
	}); allocs != 0 {
		t.Fatalf("NewRContentType allocated %.1f times, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		_ = contenttypes.ChangeBaseType[*cachedModelA, any](ct)
	}); allocs != 0 {
		t.Fatalf("ChangeBaseType allocated %.1f times, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		if got := reg.DefinitionForObject(obj); got != def {
			t.Fatalf("DefinitionForObject(obj) = %v, want %v", got, def)
		}
		if got := reg.DefinitionForObject(objType); got != def {
			t.Fatalf("DefinitionForObject(reflect.Type) = %v, want %v", got, def)
		}
	}); allocs != 0 {
		t.Fatalf("DefinitionForObject allocated %.1f times, want 0", allocs)
	}
}

// TestDefinitionForObjectSupportsReflectTypeAndNil verifies DefinitionForObject handles all object forms and nil.
func TestDefinitionForObjectSupportsReflectTypeAndNil(t *testing.T) {
	reg := contenttypes.NewContentTypeRegistry()
	def := &contenttypes.ContentTypeDefinition{ContentObject: &cachedModelB{}}
	reg.Register(def)

	for _, input := range []any{
		&cachedModelB{},
		cachedModelB{},
		(*cachedModelB)(nil),
		reflect.TypeFor[*cachedModelB](),
		reflect.TypeFor[cachedModelB](),
	} {
		if got := reg.DefinitionForObject(input); got != def {
			t.Fatalf("DefinitionForObject(%T) = %v, want %v", input, got, def)
		}
	}
	if got := reg.DefinitionForObject(nil); got != nil {
		t.Fatalf("DefinitionForObject(nil) = %v, want nil", got)
	}
}

// TestCachedContentTypeProtectsAgainstScanMutation ensures Scan/UnmarshalJSON cannot corrupt shared cache entries.
func TestCachedContentTypeProtectsAgainstScanMutation(t *testing.T) {
	contenttypes.Register(&contenttypes.ContentTypeDefinition{ContentObject: &cachedModelA{}})
	contenttypes.Register(&contenttypes.ContentTypeDefinition{ContentObject: &cachedModelB{}})

	cachedA := contenttypes.NewContentType[any](&cachedModelA{})
	typeNameA := cachedA.TypeName()
	typeNameB := contenttypes.NewContentType[any](&cachedModelB{}).TypeName()

	// Scanning the same type into a cached instance is a safe no-op.
	if err := cachedA.Scan(typeNameA); err != nil {
		t.Fatalf("same-type Scan into cached BaseContentType failed: %v", err)
	}
	// Scanning a different type into a cached pointer must fail rather than mutating the global cache.
	if err := cachedA.Scan(typeNameB); err == nil {
		t.Fatal("expected error when scanning a different type into a cached BaseContentType")
	}
	if cachedA.TypeName() != typeNameA {
		t.Fatalf("cached entry mutated: got %q, want %q", cachedA.TypeName(), typeNameA)
	}

	rawB, _ := json.Marshal(typeNameB)
	if err := json.Unmarshal(rawB, cachedA); err == nil {
		t.Fatal("expected error when unmarshaling a different type into a cached BaseContentType")
	}

	// Caller-owned BaseContentType values remain freely mutable across repeated Scan and UnmarshalJSON calls.
	var owned contenttypes.BaseContentType[any]
	if err := owned.Scan(typeNameA); err != nil || owned.TypeName() != typeNameA {
		t.Fatalf("owned Scan(A) = (%q, %v), want (%q, nil)", owned.TypeName(), err, typeNameA)
	}
	if err := owned.Scan(typeNameB); err != nil || owned.TypeName() != typeNameB {
		t.Fatalf("owned Scan(B) = (%q, %v), want (%q, nil)", owned.TypeName(), err, typeNameB)
	}
	rawA, _ := json.Marshal(typeNameA)
	if err := json.Unmarshal(rawA, &owned); err != nil || owned.TypeName() != typeNameA {
		t.Fatalf("owned UnmarshalJSON(A) = (%q, %v), want (%q, nil)", owned.TypeName(), err, typeNameA)
	}
}

// TestTypeRegistryConcurrentAccess verifies lock-free reads and concurrent cold insertions pass under -race.
func TestTypeRegistryConcurrentAccess(t *testing.T) {
	reg := contenttypes.NewTypeRegistry()
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 64 {
				a := reg.NewContentType(&cachedModelA{})
				b := reg.NewContentType(&cachedModelB{})
				if a.Model() != "cachedModelA" || b.Model() != "cachedModelB" {
					t.Errorf("unexpected models: %q, %q", a.Model(), b.Model())
				}
			}
		}()
	}
	wg.Wait()
}

func BenchmarkNewContentType(b *testing.B) {
	obj := &cachedModelA{}
	_ = contenttypes.NewContentType(obj)
	b.ReportAllocs()
	for b.Loop() {
		ct := contenttypes.NewContentType(obj)
		_ = ct.TypeName()
	}
}

func BenchmarkDefinitionForObject(b *testing.B) {
	reg := contenttypes.NewContentTypeRegistry()
	reg.Register(&contenttypes.ContentTypeDefinition{ContentObject: &cachedModelA{}})
	obj := &cachedModelA{}
	objType := reflect.TypeFor[*cachedModelA]()

	b.Run("Object", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if reg.DefinitionForObject(obj) == nil {
				b.Fatal("nil def")
			}
		}
	})
	b.Run("ReflectType", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if reg.DefinitionForObject(objType) == nil {
				b.Fatal("nil def")
			}
		}
	})
}
