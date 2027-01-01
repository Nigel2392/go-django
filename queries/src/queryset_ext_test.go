package queries

import (
	"slices"
	"testing"
)

type anyClonerExt struct {
	tags []string
}

func (e *anyClonerExt) Clone() any {
	return &anyClonerExt{
		tags: slices.Clone(e.tags),
	}
}

type typedClonerExt struct {
	tags []string
}

func (e *typedClonerExt) Clone() *typedClonerExt {
	return &typedClonerExt{
		tags: slices.Clone(e.tags),
	}
}

type plainExt struct {
	label string
}

func TestQuerySetInternalsExtAndClone(t *testing.T) {
	t.Run("ExtCloner_interface", func(t *testing.T) {
		orig := &anyClonerExt{tags: []string{"a"}}
		var internals QuerySetInternals
		internals.SetExt(orig)

		got, ok := Ext[*anyClonerExt](&internals)
		if !ok || got != orig {
			t.Fatalf("expected original ext, got (%v, %v)", got, ok)
		}

		clonedMap := internals.ext.clone()
		cloned, ok := clonedMap.get[*anyClonerExt]()
		if !ok || cloned == orig {
			t.Fatalf("expected distinct cloned *anyClonerExt, got %p vs %p", cloned, orig)
		}
		cloned.tags[0] = "mutated"
		if orig.tags[0] != "a" {
			t.Errorf("mutating clone affected original: %v", orig.tags)
		}
	})

	t.Run("multiple_extension_types_coexist", func(t *testing.T) {
		var internals QuerySetInternals
		a := &anyClonerExt{tags: []string{"one"}}
		b := &typedClonerExt{tags: []string{"two"}}
		internals.SetExt(a)
		internals.SetExt(b)

		gotA, okA := Ext[*anyClonerExt](&internals)
		gotB, okB := Ext[*typedClonerExt](&internals)
		if !okA || gotA != a || !okB || gotB != b {
			t.Fatalf("expected both extension types to coexist, got (%v,%v) (%v,%v)", gotA, okA, gotB, okB)
		}

		cloned := internals.ext.clone()
		ca, _ := cloned.get[*anyClonerExt]()
		cb, _ := cloned.get[*typedClonerExt]()
		ca.tags[0] = "changed-a"
		cb.tags[0] = "changed-b"
		if a.tags[0] != "one" || b.tags[0] != "two" {
			t.Errorf("cloning map did not isolate both extension types: a=%v b=%v", a.tags, b.tags)
		}
	})

	t.Run("typed_Clone_method", func(t *testing.T) {
		orig := &typedClonerExt{tags: []string{"x"}}
		cloned, ok := cloneExt(orig).(*typedClonerExt)
		if !ok || cloned == orig {
			t.Fatalf("expected distinct cloned *typedClonerExt, got %p vs %p", cloned, orig)
		}
		cloned.tags[0] = "y"
		if orig.tags[0] != "x" {
			t.Errorf("mutating typed clone affected original: %v", orig.tags)
		}
	})

	t.Run("plain_and_nil_values", func(t *testing.T) {
		if cloneExt(nil) != nil {
			t.Errorf("expected nil for nil ext")
		}
		var typedNil *typedClonerExt
		if cloneExt(typedNil) != typedNil {
			t.Errorf("expected typed nil to pass through without panic")
		}
		p := plainExt{label: "plain"}
		if got := cloneExt(p); got != p {
			t.Errorf("expected %v, got %v", p, got)
		}
		var internals QuerySetInternals
		if _, ok := Ext[plainExt](&internals); ok {
			t.Errorf("expected ok=false on empty internals")
		}
		if _, ok := Ext[plainExt](nil); ok {
			t.Errorf("expected ok=false on nil provider")
		}
		var nilInternals *QuerySetInternals
		if _, ok := Ext[plainExt](nilInternals); ok {
			t.Errorf("expected ok=false on typed-nil *QuerySetInternals")
		}
		var nilQS *GenericQuerySet
		if _, ok := Ext[plainExt](nilQS); ok {
			t.Errorf("expected ok=false on typed-nil *QuerySet")
		}
	})
}
