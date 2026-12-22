package attrs_test

import (
	"errors"
	"reflect"
	"testing"
	"unsafe"

	"github.com/Nigel2392/go-django/src/core/attrs"
)

type fieldRefEmbedded struct {
	CreatedAt int64 `attrs:"created"`
	Shadowed  string
}

type fieldRefNested struct {
	Version int
	Tag     string `attrs:"tag"`
}

type fieldRefModel struct {
	fieldRefEmbedded
	ID       uint64 `attrs:"primary"`
	Name     string `attrs:"name"`
	Shadowed string
	Meta     fieldRefNested
	Ptr      *int
	Empty    struct{}
}

type fieldRefZero struct{}

func TestFieldRegistry_Field(t *testing.T) {
	var reg attrs.FieldRegistry // zero value should lazy-init

	m := &fieldRefModel{
		fieldRefEmbedded: fieldRefEmbedded{CreatedAt: 100, Shadowed: "inner"},
		ID:               42,
		Name:             "hello",
		Shadowed:         "outer",
		Meta:             fieldRefNested{Version: 3, Tag: "v3"},
	}

	tests := []struct {
		name      string
		ptr       any
		wantName  string
		wantTag   string
		wantValue any
	}{
		{"direct uint64", &m.ID, "ID", "primary", uint64(42)},
		{"direct string", &m.Name, "Name", "name", "hello"},
		{"direct pointer field", &m.Ptr, "Ptr", "", (*int)(nil)},
		{"zero-sized field", &m.Empty, "Empty", "", struct{}{}},
		{"embedded promoted", &m.CreatedAt, "CreatedAt", "created", int64(100)},
		{"outer shadows embedded", &m.Shadowed, "Shadowed", "", "outer"},
		{"explicit embedded shadowed", &m.fieldRefEmbedded.Shadowed, "Shadowed", "", "inner"},
		{"nested value struct int", &m.Meta.Version, "Meta.Version", "", 3},
		{"nested value struct string", &m.Meta.Tag, "Meta.Tag", "tag", "v3"},
	}

	rv := reflect.ValueOf(m).Elem()
	base := uintptr(unsafe.Pointer(m))

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sf, err := reg.Field(m, tc.ptr)
			if err != nil {
				t.Fatalf("Field() unexpected error: %v", err)
			}
			if sf.Name != tc.wantName {
				t.Errorf("Name = %q, want %q", sf.Name, tc.wantName)
			}
			if got := sf.Tag.Get("attrs"); got != tc.wantTag {
				t.Errorf("Tag attrs = %q, want %q", got, tc.wantTag)
			}

			gotVal := rv.FieldByIndex(sf.Index).Interface()
			if !reflect.DeepEqual(gotVal, tc.wantValue) {
				t.Errorf("FieldByIndex(%v) = %#v, want %#v", sf.Index, gotVal, tc.wantValue)
			}

			wantOff := reflect.ValueOf(tc.ptr).Pointer() - base
			if sf.Offset != wantOff {
				t.Errorf("Offset = %d, want %d", sf.Offset, wantOff)
			}
		})
	}
}

func TestFieldRegistry_Default(t *testing.T) {
	reg := attrs.NewFieldRegistry()
	m := &fieldRefModel{Name: "abc"}
	sf, err := reg.Field(m, &m.Name)
	if err != nil || sf.Name != "Name" {
		t.Fatalf("Field() = (%q, %v), want (\"Name\", nil)", sf.Name, err)
	}

	sf2, err := attrs.DefaultFieldRegistry.Field(m, &m.ID)
	if err != nil || sf2.Name != "ID" {
		t.Fatalf("DefaultFieldRegistry.Field() = (%q, %v), want (\"ID\", nil)", sf2.Name, err)
	}
}

func TestFieldRegistry_Errors(t *testing.T) {
	reg := attrs.NewFieldRegistry()
	m1 := &fieldRefModel{}
	m2 := &fieldRefModel{}
	var nilModel *fieldRefModel
	var nilStr *string
	n := 123
	z := &fieldRefZero{}

	tests := []struct {
		name    string
		obj     any
		ptr     any
		wantErr error
	}{
		{"nil obj", nil, &m1.ID, attrs.ErrInvalidStructPointer},
		{"non-ptr obj", *m1, &m1.ID, attrs.ErrInvalidStructPointer},
		{"typed nil obj", nilModel, &m1.ID, attrs.ErrInvalidStructPointer},
		{"ptr to non-struct", &n, &n, attrs.ErrInvalidStructPointer},
		{"nil field ptr", m1, nil, attrs.ErrInvalidFieldPointer},
		{"non-ptr field", m1, m1.ID, attrs.ErrInvalidFieldPointer},
		{"typed nil field ptr", m1, nilStr, attrs.ErrInvalidFieldPointer},
		{"field from other instance", m1, &m2.ID, attrs.ErrFieldNotInStruct},
		{"unrelated local var", m1, &n, attrs.ErrFieldNotInStruct},
		{"wrong type at same offset", m1, (*int64)(unsafe.Pointer(&m1.ID)), attrs.ErrFieldNotInStruct},
		{"zero-sized struct with other ptr", z, &n, attrs.ErrFieldNotInStruct},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := reg.Field(tc.obj, tc.ptr)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("Field() err = %v, want %v", err, tc.wantErr)
			}
		})
	}
}
