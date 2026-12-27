package queries_test

import (
	"context"
	"database/sql/driver"
	stderrors "errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
)

type pkTestInt64Model struct {
	ID int64
}

func (m *pkTestInt64Model) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		fattrs.Field(m, "ID", &m.ID, fattrs.ConfPrimary[*pkTestInt64Model, int64]),
	)
}

type pkTestUint64Model struct {
	ID uint64
}

func (m *pkTestUint64Model) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		fattrs.Field(m, "ID", &m.ID, fattrs.ConfPrimary[*pkTestUint64Model, uint64]),
	)
}

type pkTestStringModel struct {
	Code string
}

func (m *pkTestStringModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		fattrs.Field(m, "Code", &m.Code, fattrs.ConfPrimary[*pkTestStringModel, string]),
	)
}

type pkTestSQLTag struct {
	raw     string
	failVal bool
}

func (t *pkTestSQLTag) Scan(src any) error {
	s, ok := src.(string)
	if !ok {
		return fmt.Errorf("expected string, got %T", src)
	}
	if !strings.HasPrefix(s, "tag:") {
		return fmt.Errorf("invalid tag %q", s)
	}
	t.raw = s
	return nil
}

func (t pkTestSQLTag) Value() (driver.Value, error) {
	if t.failVal {
		return nil, stderrors.New("valuer failure")
	}
	return t.raw, nil
}

type pkTestSQLTagModel struct {
	Tag pkTestSQLTag
}

func (m *pkTestSQLTagModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		fattrs.Field(m, "Tag", &m.Tag, fattrs.ConfPrimary[*pkTestSQLTagModel, pkTestSQLTag]),
	)
}

type pkTestAttrScanner struct {
	code string
}

func (a *pkTestAttrScanner) ScanAttribute(v any) error {
	s, ok := v.(string)
	if !ok || !strings.HasPrefix(s, "attr:") {
		return fmt.Errorf("invalid attr id %v", v)
	}
	a.code = s
	return nil
}

type pkTestAttrScannerModel struct {
	ID pkTestAttrScanner
}

func (m *pkTestAttrScannerModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		fattrs.Field(m, "ID", &m.ID, fattrs.ConfPrimary[*pkTestAttrScannerModel, pkTestAttrScanner]),
	)
}

type pkTestO2OModel struct {
	Parent *pkTestInt64Model
}

func (m *pkTestO2OModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		fattrs.Field(m, "Parent", &m.Parent, func() fattrs.PtrFieldConfig[*pkTestO2OModel, *pkTestInt64Model] {
			return fattrs.PtrFieldConfig[*pkTestO2OModel, *pkTestInt64Model]{
				Primary: true,
				RelOneToOne: attrs.Relate(
					&pkTestInt64Model{},
					"", nil,
				),
			}
		}),
	)
}

type pkTestUnregisteredModel struct {
	ID int64
}

func (m *pkTestUnregisteredModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		fattrs.Field(m, "ID", &m.ID, fattrs.ConfPrimary[*pkTestUnregisteredModel, int64]),
	)
}

func init() {
	attrs.RegisterModel(&pkTestInt64Model{})
	attrs.RegisterModel(&pkTestUint64Model{})
	attrs.RegisterModel(&pkTestStringModel{})
	attrs.RegisterModel(&pkTestSQLTagModel{})
	attrs.RegisterModel(&pkTestAttrScannerModel{})
	attrs.RegisterModel(&pkTestO2OModel{})
}

func TestParsePrimaryKey(t *testing.T) {
	int42 := int64(42)
	int42Ptr := &int42
	uint99 := uint64(99)
	str88 := "88"
	strBad := "not-a-num"
	var nilInt64 *int64
	var nilUint64 *uint64
	var nilInt64Ptr **int64

	t.Run("int64", func(t *testing.T) {
		m := &pkTestInt64Model{}

		valid := []struct {
			name string
			in   any
			want int64
		}{
			{"exact", int64(42), 42},
			{"ptr_exact", &int42, 42},
			{"double_ptr_exact", &int42Ptr, 42},
			{"ptr_different_numeric", &uint99, 99},
			{"ptr_string", &str88, 88},
			{"int_widening", int(7), 7},
			{"string_positive", "123", 123},
			{"string_negative", "-99", -99},
		}
		for _, tc := range valid {
			t.Run(tc.name, func(t *testing.T) {
				got, err := queries.ParsePrimaryKey(m, tc.in)
				if err != nil {
					t.Fatalf("ParsePrimaryKey(%v) unexpected error: %v", tc.in, err)
				}
				if got != tc.want {
					t.Fatalf("ParsePrimaryKey(%v) = %#v, want %#v", tc.in, got, tc.want)
				}
			})
		}

		invalid := []struct {
			name    string
			in      any
			wantErr error
		}{
			{"nil", nil, errors.FieldNull},
			{"nil_ptr", nilInt64, errors.FieldNull},
			{"nil_ptr_different_numeric", nilUint64, errors.FieldNull},
			{"nil_double_ptr", nilInt64Ptr, errors.FieldNull},
			{"ptr_invalid_string", &strBad, errors.ValueError},
			{"zero_int", int64(0), errors.FieldNull},
			{"zero_string", "0", errors.FieldNull},
			{"empty_string", "", errors.ValueError},
			{"non_numeric", "not-an-id", errors.ValueError},
			{"sqli", "1 OR 1=1", errors.ValueError},
			{"struct_unsupported", struct{}{}, errors.ValueError},
		}
		for _, tc := range invalid {
			t.Run(tc.name, func(t *testing.T) {
				got, err := queries.ParsePrimaryKey(m, tc.in)
				if err == nil {
					t.Fatalf("ParsePrimaryKey(%v) = %#v, want error %v", tc.in, got, tc.wantErr)
				}
				if !stderrors.Is(err, tc.wantErr) {
					t.Fatalf("ParsePrimaryKey(%v) error = %v, want %v", tc.in, err, tc.wantErr)
				}
			})
		}

		_, err := queries.ParsePrimaryKey(m, "not-an-id")
		if !stderrors.Is(err, strconv.ErrSyntax) {
			t.Fatalf("expected wrapped strconv.ErrSyntax, got %v", err)
		}
	})

	t.Run("uint64", func(t *testing.T) {
		m := &pkTestUint64Model{}

		got, err := queries.ParsePrimaryKey(m, "42")
		if err != nil || got != uint64(42) {
			t.Fatalf("ParsePrimaryKey(\"42\") = (%#v, %v), want (uint64(42), nil)", got, err)
		}

		if _, err := queries.ParsePrimaryKey(m, "-5"); !stderrors.Is(err, errors.ValueError) {
			t.Fatalf("ParsePrimaryKey(\"-5\") error = %v, want errors.ValueError", err)
		}
		if _, err := queries.ParsePrimaryKey(m, uint64(0)); !stderrors.Is(err, errors.FieldNull) {
			t.Fatalf("ParsePrimaryKey(0) error = %v, want errors.FieldNull", err)
		}
	})

	t.Run("string", func(t *testing.T) {
		m := &pkTestStringModel{}

		got, err := queries.ParsePrimaryKey(m, "abc-1")
		if err != nil || got != "abc-1" {
			t.Fatalf("ParsePrimaryKey(\"abc-1\") = (%#v, %v), want (\"abc-1\", nil)", got, err)
		}

		gotBytes, err := queries.ParsePrimaryKey(m, []byte("abc-2"))
		if err != nil || gotBytes != "abc-2" {
			t.Fatalf("ParsePrimaryKey([]byte) = (%#v, %v), want (\"abc-2\", nil)", gotBytes, err)
		}

		if _, err := queries.ParsePrimaryKey(m, ""); !stderrors.Is(err, errors.FieldNull) {
			t.Fatalf("ParsePrimaryKey(\"\") error = %v, want errors.FieldNull", err)
		}
	})

	t.Run("sql_scanner_and_valuer", func(t *testing.T) {
		m := &pkTestSQLTagModel{}

		got, err := queries.ParsePrimaryKey(m, "tag:nl-BE")
		if err != nil || got != "tag:nl-BE" {
			t.Fatalf("ParsePrimaryKey(\"tag:nl-BE\") = (%#v, %v), want (\"tag:nl-BE\", nil)", got, err)
		}

		gotDirect, err := queries.ParsePrimaryKey(m, pkTestSQLTag{raw: "tag:de"})
		if err != nil || gotDirect != "tag:de" {
			t.Fatalf("ParsePrimaryKey(direct) = (%#v, %v), want (\"tag:de\", nil)", gotDirect, err)
		}

		gotPtrValuer, err := queries.ParsePrimaryKey(m, &pkTestSQLTag{raw: "tag:fr"})
		if err != nil || gotPtrValuer != "tag:fr" {
			t.Fatalf("ParsePrimaryKey(ptr valuer) = (%#v, %v), want (\"tag:fr\", nil)", gotPtrValuer, err)
		}

		if _, err := queries.ParsePrimaryKey(m, "bad-tag"); !stderrors.Is(err, errors.ValueError) {
			t.Fatalf("ParsePrimaryKey(\"bad-tag\") error = %v, want errors.ValueError", err)
		}

		if _, err := queries.ParsePrimaryKey(m, pkTestSQLTag{failVal: true}); !stderrors.Is(err, errors.ValueError) {
			t.Fatalf("ParsePrimaryKey(failVal) error = %v, want errors.ValueError", err)
		}

		if _, err := queries.ParsePrimaryKey(m, pkTestSQLTag{}); !stderrors.Is(err, errors.FieldNull) {
			t.Fatalf("ParsePrimaryKey(empty tag) error = %v, want errors.FieldNull", err)
		}
	})

	t.Run("attrs_scanner", func(t *testing.T) {
		m := &pkTestAttrScannerModel{}

		got, err := queries.ParsePrimaryKey(m, "attr:99")
		if err != nil {
			t.Fatalf("ParsePrimaryKey(\"attr:99\") unexpected error: %v", err)
		}
		if got != (pkTestAttrScanner{code: "attr:99"}) {
			t.Fatalf("ParsePrimaryKey(\"attr:99\") = %#v, want pkTestAttrScanner{code:\"attr:99\"}", got)
		}

		if _, err := queries.ParsePrimaryKey(m, "wrong"); !stderrors.Is(err, errors.ValueError) {
			t.Fatalf("ParsePrimaryKey(\"wrong\") error = %v, want errors.ValueError", err)
		}
	})

	t.Run("one_to_one_relation_pk", func(t *testing.T) {
		m := &pkTestO2OModel{}

		got, err := queries.ParsePrimaryKey(m, "55")
		if err != nil || got != int64(55) {
			t.Fatalf("ParsePrimaryKey(\"55\") = (%#v, %v), want (int64(55), nil)", got, err)
		}
		if _, err := queries.ParsePrimaryKey(m, "bad"); !stderrors.Is(err, errors.ValueError) {
			t.Fatalf("ParsePrimaryKey(\"bad\") error = %v, want errors.ValueError", err)
		}
	})

	t.Run("unregistered_model_fallback", func(t *testing.T) {
		got, err := queries.ParsePrimaryKey(&pkTestUnregisteredModel{}, "77")
		if err != nil || got != int64(77) {
			t.Fatalf("ParsePrimaryKey(unregistered, \"77\") = (%#v, %v), want (int64(77), nil)", got, err)
		}
	})

	t.Run("nil_field_definition", func(t *testing.T) {
		if _, err := queries.ParseFieldValue(nil, "1"); !stderrors.Is(err, errors.FieldNotFound) {
			t.Fatalf("ParseFieldValue(nil) error = %v, want errors.FieldNotFound", err)
		}
	})
}

func TestParsePrimaryKeys(t *testing.T) {
	m := &pkTestInt64Model{}

	got, err := queries.ParsePrimaryKeys(m, []string{"1", "2", "3"})
	if err != nil {
		t.Fatalf("ParsePrimaryKeys valid unexpected error: %v", err)
	}
	want := []any{int64(1), int64(2), int64(3)}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d] = %#v, want %#v", i, got[i], want[i])
		}
	}

	empty, err := queries.ParsePrimaryKeys(m, []string{})
	if err != nil || len(empty) != 0 {
		t.Fatalf("ParsePrimaryKeys empty = (%#v, %v), want ([], nil)", empty, err)
	}

	if _, err := queries.ParsePrimaryKeys(m, []string{"1", "1 OR 1=1"}); !stderrors.Is(err, errors.ValueError) {
		t.Fatalf("ParsePrimaryKeys invalid error = %v, want errors.ValueError", err)
	}
}
