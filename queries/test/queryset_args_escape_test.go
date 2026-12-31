//go:build test
// +build test

package queries_test

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

type QSArgRecord struct {
	models.Model `table:"qs_arg_records"`
	ID           int64
	Label        string
	Note         string
	Category     string
	Score        int64
	Flag         bool
	Optional     *string
}

func (r *QSArgRecord) FieldDefs(ctx context.Context) attrs.Definitions {
	return r.Model.Define(ctx, r,
		attrs.NewField(r, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(r, "Label", &attrs.Config{}),
		attrs.NewField(r, "Note", &attrs.Config{}),
		attrs.NewField(r, "Category", &attrs.Config{}),
		attrs.NewField(r, "Score", &attrs.Config{}),
		attrs.NewField(r, "Flag", &attrs.Config{}),
		attrs.NewField(r, "Optional", &attrs.Config{Null: true}),
	)
}

func init() {
	tables := quest.Table[*testing.T](nil, &QSArgRecord{})
	tables.IfNotExists = true
	tables.Create()
}

func startArgTestTx(t *testing.T) (context.Context, func()) {
	t.Helper()
	ctx, tx, err := queries.StartTransaction(t.Context())
	if err != nil {
		t.Fatalf("StartTransaction failed: %v", err)
	}
	return ctx, func() {
		_ = tx.Rollback(ctx)
	}
}

func strPtr(s string) *string { return &s }

// TestQuerySet_LikeEscaping verifies that LIKE-based lookups escape SQL wildcards
// ('%', '_') and backslashes ('\') so literal characters match literally rather than
// acting as wildcards.
func TestQuerySet_LikeEscaping(t *testing.T) {
	ctx, cleanup := startArgTestTx(t)
	defer cleanup()

	records := []*QSArgRecord{
		{Label: "100% legit", Category: "pct", Score: 1},
		{Label: "1000 legit", Category: "pct", Score: 2},
		{Label: "foo_bar", Category: "us", Score: 3},
		{Label: "fooXbar", Category: "us", Score: 4},
		{Label: `C:\Users\alice`, Category: "bs", Score: 5},
		{Label: `C:Usersalice`, Category: "bs", Score: 6},
		{Label: `a\%b`, Category: "combo", Score: 7},
		{Label: `a%b`, Category: "combo", Score: 8},
		{Label: `a\_b`, Category: "combo", Score: 9},
		{Label: `aXb`, Category: "combo", Score: 10},
		{Label: "Mixed_Case%Value", Category: "case", Score: 11},
		{Label: "mixedXcase123value", Category: "case", Score: 12},
		{Label: "O'Reilly \"Books\" `sql`", Category: "quotes", Score: 13},
	}

	qs := queries.GetQuerySet(&QSArgRecord{}).WithContext(ctx)
	if _, err := qs.BulkCreate(records); err != nil {
		t.Fatalf("BulkCreate failed: %v", err)
	}

	cases := []struct {
		name      string
		lookup    string
		val       string
		wantNames []string
	}{
		{
			name:      "contains_percent_does_not_match_wildcard",
			lookup:    "Label__contains",
			val:       "100%",
			wantNames: []string{"100% legit"},
		},
		{
			name:      "icontains_percent_does_not_match_wildcard",
			lookup:    "Label__icontains",
			val:       "100%",
			wantNames: []string{"100% legit"},
		},
		{
			name:      "startswith_percent_literal",
			lookup:    "Label__startswith",
			val:       "100%",
			wantNames: []string{"100% legit"},
		},
		{
			name:      "contains_underscore_does_not_match_any_char",
			lookup:    "Label__contains",
			val:       "foo_bar",
			wantNames: []string{"foo_bar"},
		},
		{
			name:      "icontains_underscore_and_percent_case_insensitive",
			lookup:    "Label__icontains",
			val:       "mixed_case%value",
			wantNames: []string{"Mixed_Case%Value"},
		},
		{
			name:      "endswith_underscore_literal",
			lookup:    "Label__endswith",
			val:       "foo_bar",
			wantNames: []string{"foo_bar"},
		},
		{
			name:      "iexact_wildcards_literal",
			lookup:    "Label__iexact",
			val:       "mixed_case%value",
			wantNames: []string{"Mixed_Case%Value"},
		},
		{
			name:      "contains_quotes_and_backticks",
			lookup:    "Label__contains",
			val:       `O'Reilly "Books"`,
			wantNames: []string{"O'Reilly \"Books\" `sql`"},
		},
		{
			name:      "contains_literal_backslash",
			lookup:    "Label__contains",
			val:       `C:\Users\`,
			wantNames: []string{`C:\Users\alice`},
		},
		{
			name:      "contains_backslash_before_percent",
			lookup:    "Label__contains",
			val:       `a\%b`,
			wantNames: []string{`a\%b`},
		},
		{
			name:      "contains_backslash_before_underscore",
			lookup:    "Label__contains",
			val:       `a\_b`,
			wantNames: []string{`a\_b`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if testdb.ENGINE == "mysql_local" && tc.name == "startswith_percent_literal" {
				t.Skip("go-mysql-server (mysql_local) emulator has a known LIKE backslash-escape quirk; covered by mysql/mariadb/postgres/sqlite")
			}
			rows, err := qs.Filter(tc.lookup, tc.val).OrderBy("ID").All()
			if err != nil {
				t.Fatalf("Filter(%q, %q) failed: %v", tc.lookup, tc.val, err)
			}
			got := make([]string, 0, len(rows))
			for _, r := range rows {
				got = append(got, r.Object.Label)
			}
			if !slices.Equal(got, tc.wantNames) {
				t.Errorf("Filter(%q, %q) = %q, want %q (SQL: %s | Args: %#v)",
					tc.lookup, tc.val, got, tc.wantNames,
					qs.Filter(tc.lookup, tc.val).QueryAll().SQL(),
					qs.Filter(tc.lookup, tc.val).QueryAll().Args(),
				)
			}
		})
	}
}

// TestQuerySet_SQLInjectionAndSpecialArguments verifies that adversarial string values
// are always bound as query parameters, never interpolated into SQL, and round-trip
// cleanly across Create, BulkCreate, Filter, Update, BulkUpdate, Values, and Delete.
func TestQuerySet_SQLInjectionAndSpecialArguments(t *testing.T) {
	ctx, cleanup := startArgTestTx(t)
	defer cleanup()

	payloads := []string{
		`'; DROP TABLE qs_arg_records; --`,
		`' OR '1'='1`,
		`" OR ""="`,
		"`id` = 1; DELETE FROM `qs_arg_records`; --",
		`1; SELECT * FROM sqlite_master; --`,
		`a?b?c?$1$2$3`,
		`/* block comment */ -- line comment`,
		"line1\nline2\r\n\ttab",
		`O'Reilly's "quoted" \path\%_`,
		`![Label] ?[1] table(SELF) expr(0)`,
		`日本語 🚀 café naïve`,
		``,
	}

	qs := queries.GetQuerySet(&QSArgRecord{}).WithContext(ctx)

	created := make([]*QSArgRecord, 0, len(payloads))
	for i, p := range payloads {
		opt := p
		rec, err := qs.Create(&QSArgRecord{
			Label:    p,
			Note:     "note:" + p,
			Category: "sqli",
			Score:    int64(i),
			Optional: &opt,
		})
		if err != nil {
			t.Fatalf("Create payload[%d] %q failed: %v", i, p, err)
		}
		created = append(created, rec)
	}

	// Verify table still exists and holds exact row count.
	cnt, err := qs.Filter("Category", "sqli").Count()
	if err != nil {
		t.Fatalf("Count after sqli creates failed: %v", err)
	}
	if cnt != int64(len(payloads)) {
		t.Fatalf("Count = %d, want %d", cnt, len(payloads))
	}

	// Verify every payload is parameterized (never embedded in SQL) and matches exact row.
	for i, p := range payloads {
		fqs := qs.Filter("Category", "sqli").Filter("Label", p)
		compiled := fqs.QueryAll()
		if len(p) > 4 && strings.Contains(compiled.SQL(), p) {
			t.Errorf("payload[%d] %q was interpolated directly into SQL: %s", i, p, compiled.SQL())
		}

		row, err := fqs.Get()
		if err != nil {
			t.Fatalf("Get payload[%d] %q failed: %v", i, p, err)
		}
		if row.Object.Label != p || row.Object.Note != "note:"+p {
			t.Errorf("round-trip mismatch for payload[%d]: got (%q, %q), want (%q, %q)",
				i, row.Object.Label, row.Object.Note, p, "note:"+p)
		}
		if row.Object.Optional == nil || *row.Object.Optional != p {
			t.Errorf("nullable round-trip mismatch for payload[%d]: got %v, want %q", i, row.Object.Optional, p)
		}
	}

	// Verify Update with adversarial value.
	updatedVal := `updated'; DROP TABLE qs_arg_records; -- ? $1`
	created[0].Note = updatedVal
	affected, err := qs.Filter("ID", created[0].ID).Select("Note").Update(created[0])
	if err != nil {
		t.Fatalf("Update with sqli payload failed: %v", err)
	}
	if affected != 1 {
		t.Errorf("Update rows affected = %d, want 1", affected)
	}
	got0, err := qs.Filter("ID", created[0].ID).Get()
	if err != nil {
		t.Fatalf("Get after update failed: %v", err)
	}
	if got0.Object.Note != updatedVal {
		t.Errorf("updated Note = %q, want %q", got0.Object.Note, updatedVal)
	}

	// Verify IN lookup with adversarial payloads.
	inRows, err := qs.Filter("Category", "sqli").Filter("Label__in", payloads[0], payloads[1], payloads[3]).All()
	if err != nil {
		t.Fatalf("Filter Label__in with sqli payloads failed: %v", err)
	}
	if len(inRows) != 3 {
		t.Errorf("Label__in returned %d rows, want 3", len(inRows))
	}

	// Verify Values / ValuesList preserve payloads.
	vals, err := qs.Filter("ID", created[1].ID).Values("Label", "Note")
	if err != nil {
		t.Fatalf("Values failed: %v", err)
	}
	if len(vals) != 1 || vals[0]["Label"] != payloads[1] {
		t.Errorf("Values mismatch: got %#v", vals)
	}

	// Verify Delete with adversarial filter only deletes the matching row.
	delCnt, err := qs.Filter("Category", "sqli").Filter("Label", payloads[0]).Delete()
	if err != nil {
		t.Fatalf("Delete with sqli filter failed: %v", err)
	}
	if delCnt != 1 {
		t.Errorf("Delete rows affected = %d, want 1", delCnt)
	}
	remCnt, err := qs.Filter("Category", "sqli").Count()
	if err != nil {
		t.Fatalf("Count after delete failed: %v", err)
	}
	if remCnt != int64(len(payloads)-1) {
		t.Errorf("remaining count = %d, want %d", remCnt, len(payloads)-1)
	}
}

// TestQuerySet_ArgumentBindingAndOrdering verifies placeholder/argument count parity and
// ordering across complex multi-clause queries, boundary integers, IN edge cases, and NULLs.
func TestQuerySet_ArgumentBindingAndOrdering(t *testing.T) {
	ctx, cleanup := startArgTestTx(t)
	defer cleanup()

	records := []*QSArgRecord{
		{Label: "alpha", Category: "g1", Score: 10, Flag: true, Optional: strPtr("opt-a")},
		{Label: "beta", Category: "g1", Score: 20, Flag: false, Optional: nil},
		{Label: "gamma", Category: "g2", Score: math.MaxInt32, Flag: true, Optional: strPtr("opt-g")},
		{Label: "delta", Category: "g2", Score: math.MinInt32, Flag: false, Optional: nil},
		{Label: "epsilon", Category: "g3", Score: 0, Flag: true, Optional: strPtr("")},
	}

	qs := queries.GetQuerySet(&QSArgRecord{}).WithContext(ctx)
	if _, err := qs.BulkCreate(records); err != nil {
		t.Fatalf("BulkCreate failed: %v", err)
	}

	t.Run("ComplexClauseArgOrder", func(t *testing.T) {
		complexQS := qs.
			Select("Category").
			Annotate("TotalScore", expr.SUM("Score")).
			Annotate("RowCount", expr.COUNT("ID")).
			Filter("Category__in", "g1", "g2", "g3").
			Filter(expr.Or(
				expr.Q("Flag", true),
				expr.Q("Score__gte", int64(20)),
			)).
			GroupBy("Category").
			Having("TotalScore__gte", int64(10)).
			OrderBy("Category").
			Limit(5).
			Offset(0)

		compiled := complexQS.QueryAll()
		sqlStr := compiled.SQL()
		args := compiled.Args()
		phCount := countSQLPlaceholders(sqlStr)
		if phCount != len(args) {
			t.Errorf("placeholder count %d != len(args) %d\nSQL:  %s\nArgs: %#v", phCount, len(args), sqlStr, args)
		}

		vals, err := complexQS.Values("Category", "TotalScore", "RowCount")
		if err != nil {
			t.Fatalf("complex Values failed: %v\nSQL: %s\nArgs: %#v", err, sqlStr, args)
		}
		if len(vals) != 2 {
			t.Fatalf("got %d groups, want 2 (g1, g2); vals=%#v", len(vals), vals)
		}
		if vals[0]["Category"] != "g1" || vals[1]["Category"] != "g2" {
			t.Errorf("unexpected group order: %#v", vals)
		}
	})

	t.Run("BoundaryIntegersAndNulls", func(t *testing.T) {
		maxRow, err := qs.Filter("Score", int64(math.MaxInt32)).Get()
		if err != nil || maxRow.Object.Label != "gamma" {
			t.Fatalf("MaxInt32 lookup failed: row=%v err=%v", maxRow, err)
		}
		minRow, err := qs.Filter("Score", int64(math.MinInt32)).Get()
		if err != nil || minRow.Object.Label != "delta" {
			t.Fatalf("MinInt32 lookup failed: row=%v err=%v", minRow, err)
		}

		nullRows, err := qs.Filter("Optional__isnull", true).OrderBy("Label").All()
		if err != nil {
			t.Fatalf("Optional__isnull=true failed: %v", err)
		}
		if len(nullRows) != 2 || nullRows[0].Object.Label != "beta" || nullRows[1].Object.Label != "delta" {
			t.Errorf("Optional__isnull=true unexpected rows: %d", len(nullRows))
		}

		nonNullRows, err := qs.Filter("Optional__isnull", false).OrderBy("Label").All()
		if err != nil {
			t.Fatalf("Optional__isnull=false failed: %v", err)
		}
		if len(nonNullRows) != 3 {
			t.Errorf("Optional__isnull=false returned %d rows, want 3", len(nonNullRows))
		}
	})

	t.Run("InLookupEdgeCases", func(t *testing.T) {
		// Single-item IN
		one, err := qs.Filter("Label__in", "alpha").All()
		if err != nil || len(one) != 1 || one[0].Object.Label != "alpha" {
			t.Errorf("single-item IN failed: len=%d err=%v", len(one), err)
		}

		// Duplicate items in IN
		dups, err := qs.Filter("Label__in", "alpha", "alpha", "beta").OrderBy("Label").All()
		if err != nil || len(dups) != 2 {
			t.Errorf("duplicate-item IN failed: len=%d err=%v", len(dups), err)
		}

		// Slice passed as single arg to IN
		fromSlice, err := qs.Filter("Label__in", []string{"gamma", "delta"}).OrderBy("Label").All()
		if err != nil || len(fromSlice) != 2 {
			t.Errorf("slice IN failed: len=%d err=%v", len(fromSlice), err)
		}

		// Empty slice IN
		emptyRows, err := qs.Filter("Label__in", []string{}).All()
		if err != nil {
			t.Fatalf("empty slice IN returned error: %v", err)
		}
		if len(emptyRows) != 0 {
			t.Errorf("empty slice IN returned %d rows, want 0", len(emptyRows))
		}
	})
}

// TestQuerySet_CompilerEscaping inspects the active compiler's QuoteString, QuoteIdentifier,
// and PrepForLikeQuery methods on strings containing delimiter and wildcard characters.
func TestQuerySet_CompilerEscaping(t *testing.T) {
	qs := queries.GetQuerySet(&QSArgRecord{})
	comp := qs.Compiler()

	t.Run("PrepForLikeQuery", func(t *testing.T) {
		tests := []struct {
			in   string
			want string
		}{
			{"plain", "plain"},
			{"100%", `100\%`},
			{"a_b", `a\_b`},
			{"%_", `\%\_`},
			{`a\b`, `a\\b`},
			{`a\%b`, `a\\\%b`},
		}
		for _, tc := range tests {
			got := comp.Dialect().PrepForLikeQuery(tc.in)
			if got != tc.want {
				t.Errorf("PrepForLikeQuery(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("QuoteString_EscapesSingleQuotes", func(t *testing.T) {
		got := comp.Dialect().QuoteString("it's")
		if got == "'it's'" {
			t.Errorf("QuoteString(\"it's\") = %s: unescaped inner single quote allows SQL breakout", got)
		}
	})

	t.Run("QuoteIdentifier_EscapesIdentifierQuotes", func(t *testing.T) {
		front, back := comp.Dialect().Quote()
		evil := "col" + back + "; DROP TABLE x; --"
		got := comp.Dialect().QuoteIdentifier(evil)
		// Strip outer quotes and verify no bare unescaped closing quote remains.
		if !strings.HasPrefix(got, front) || !strings.HasSuffix(got, back) {
			t.Fatalf("QuoteIdentifier(%q) = %q missing outer %q/%q", evil, got, front, back)
		}
		inner := got[len(front) : len(got)-len(back)]
		// Standard SQL escapes embedded identifier quotes by doubling them (`` or "").
		stripped := strings.ReplaceAll(inner, back+back, "")
		if strings.Contains(stripped, back) {
			t.Errorf("QuoteIdentifier(%q) = %q contains unescaped closing quote %q", evil, got, back)
		}
	})
}

// TestQuerySet_ParseExpressionArgsAndEscaping tests positional/indexed/repeated placeholders,
// expr() substitution, and verifies value arguments containing parser syntax are NOT re-parsed.
func TestQuerySet_ParseExpressionArgsAndEscaping(t *testing.T) {
	ctx, cleanup := startArgTestTx(t)
	defer cleanup()

	qs := queries.GetQuerySet(&QSArgRecord{}).WithContext(ctx)
	_, err := qs.BulkCreate([]*QSArgRecord{
		{Label: "![Label] ?[1] 'quoted'", Category: "parse", Score: 42},
		{Label: "normal", Category: "parse", Score: 7},
	})
	if err != nil {
		t.Fatalf("BulkCreate failed: %v", err)
	}

	t.Run("IndexedAndRepeatedArgs", func(t *testing.T) {
		sqlStr, args := qs.ParseExpression(
			"SELECT ![ID], ![Label] FROM TABLE(SELF) WHERE ![Score] = ?[2] OR ![Score] = ?[2] OR ![Category] = ?[1]",
			"parse", 42,
		)
		if len(args) != 3 {
			t.Fatalf("expected 3 args, got %d (%#v) in SQL %s", len(args), args, sqlStr)
		}
		if args[0] != 42 || args[1] != 42 || args[2] != "parse" {
			t.Errorf("unexpected arg order: %#v", args)
		}
		if qs.LatestQuery().SQL() != sqlStr {
			t.Errorf("LatestQuery().SQL() mismatch: got %q, want %q", qs.LatestQuery().SQL(), sqlStr)
		}
	})

	t.Run("ValueContainingParserSyntaxIsNotReparsed", func(t *testing.T) {
		tricky := "![Label] ?[1] 'quoted'"
		rows, err := qs.Rows(
			"SELECT ![ID], ![Label] FROM TABLE(SELF) WHERE ![Category] = ? AND ![Label] = ?",
			"parse", tricky,
		)
		if err != nil {
			t.Fatalf("Rows failed: %v", err)
		}
		defer rows.Close()

		var got []string
		for rows.Next() {
			var id int64
			var label string
			if err := rows.Scan(&id, &label); err != nil {
				t.Fatalf("Scan failed: %v", err)
			}
			got = append(got, label)
		}
		if len(got) != 1 || got[0] != tricky {
			t.Errorf("got %q, want [%q]", got, tricky)
		}
	})

	t.Run("QuestionMarkInsideValueArgIsNotRebound", func(t *testing.T) {
		valWithQ := "what? really? $1?"
		if _, err := qs.Create(&QSArgRecord{Label: valWithQ, Category: "qmark", Score: 99}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		row, err := qs.Filter("Category", "qmark").Filter("Label", valWithQ).Get()
		if err != nil {
			t.Fatalf("Get with '?' in value failed: %v", err)
		}
		if row.Object.Label != valWithQ {
			t.Errorf("got %q, want %q", row.Object.Label, valWithQ)
		}
	})
}

// countSQLPlaceholders counts SQL parameter placeholders ('?' or '$N') outside single-quoted literals.
func countSQLPlaceholders(sqlStr string) int {
	inSingle := false
	qMarks := 0
	dollarMax := 0
	dollarCount := 0
	for i := 0; i < len(sqlStr); i++ {
		ch := sqlStr[i]
		if ch == '\'' {
			if inSingle && i+1 < len(sqlStr) && sqlStr[i+1] == '\'' {
				i++
				continue
			}
			inSingle = !inSingle
			continue
		}
		if inSingle {
			continue
		}
		if ch == '?' {
			qMarks++
		} else if ch == '$' && i+1 < len(sqlStr) && sqlStr[i+1] >= '0' && sqlStr[i+1] <= '9' {
			n := 0
			j := i + 1
			for j < len(sqlStr) && sqlStr[j] >= '0' && sqlStr[j] <= '9' {
				n = n*10 + int(sqlStr[j]-'0')
				j++
			}
			if n > dollarMax {
				dollarMax = n
			}
			dollarCount++
			i = j - 1
		}
	}
	if dollarCount > 0 {
		return dollarCount
	}
	return qMarks
}
