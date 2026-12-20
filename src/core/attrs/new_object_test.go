package attrs_test

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
)

var newObjectBindCount atomic.Int64

type newObjectBindHook struct {
	owner attrs.Definer
	binds int
}

func (h *newObjectBindHook) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	h.owner = owner
	h.binds++
	newObjectBindCount.Add(1)
	return nil
}

type newObjectTestModel struct {
	newObjectBindHook
	ID int64
}

func (m *newObjectTestModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions(ctx, m)
}

func init() {
	attrs.RegisterModel(&newObjectTestModel{})
	contenttypes.Register(&contenttypes.ContentTypeDefinition{
		ContentObject: &newObjectTestModel{},
		GetObject: func() any {
			return &newObjectTestModel{}
		},
	})
}

// TestNewObjectBindsOnceAcrossInputForms verifies NewObject allocates and runs SetupEmbedded only once per call.
func TestNewObjectBindsOnceAcrossInputForms(t *testing.T) {
	ctx := context.Background()
	ctDef := contenttypes.DefinitionForObject(&newObjectTestModel{})
	if ctDef == nil {
		t.Fatal("expected registered ContentTypeDefinition for newObjectTestModel")
	}
	ct := ctDef.ContentType()

	cases := []struct {
		name  string
		input any
	}{
		{"prototype", &newObjectTestModel{}},
		{"reflect.Type_ptr", reflect.TypeFor[*newObjectTestModel]()},
		{"reflect.Type_val", reflect.TypeFor[newObjectTestModel]()},
		{"ContentType", ct},
		{"ContentTypeDefinition", ctDef},
		{"string", ct.TypeName()},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := newObjectBindCount.Load()
			obj1 := attrs.NewObject[*newObjectTestModel](ctx, tc.input)
			after := newObjectBindCount.Load()
			if obj1 == nil {
				t.Fatal("NewObject returned nil")
			}
			if obj1.owner != obj1 {
				t.Fatalf("owner = %p, want %p", obj1.owner, obj1)
			}
			if obj1.binds != 1 {
				t.Fatalf("instance bind count = %d, want 1", obj1.binds)
			}
			if got := after - before; got != 1 {
				t.Fatalf("total SetupEmbedded calls = %d, want 1", got)
			}

			obj2 := attrs.NewObject[*newObjectTestModel](ctx, tc.input)
			if obj2 == obj1 {
				t.Fatalf("NewObject returned the same instance twice (%p)", obj1)
			}
		})
	}
}
