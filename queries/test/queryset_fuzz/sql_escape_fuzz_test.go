//go:build test
// +build test

package queryset_fuzz_test

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/expr"
)

// FuzzQueryBuildSQL fuzzes pure QuerySet SQL compilation (no DB I/O) to verify:
//   - arbitrary builder chains never panic
//   - placeholder count matches len(args)
//   - user string arguments are never interpolated raw into SQL
//   - Clone() isolates parent SQL/args from child mutations
//   - double Reverse() is idempotent
func FuzzQueryBuildSQL(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7}, "hello", int64(42))
	f.Add([]byte{1, 1, 8, 9, 10, 11}, `'; DROP TABLE qs_fuzz_items; --`, int64(-1))
	f.Add([]byte{2, 5, 6, 6, 12, 13}, `%_\"'`+"`?$1", int64(0))
	f.Add([]byte{3, 4, 7, 8, 14, 15}, "![Title] ?[1] table(SELF)", int64(999999))

	fields := []string{"ID", "Title", "Group", "Score", "Active", "Note"}
	orderFields := []string{"ID", "-ID", "Title", "-Title", "Group", "-Group", "Score", "-Score", "Active", "-Active"}
	strLookups := []string{
		"Title", "Title__exact", "Title__iexact",
		"Title__contains", "Title__icontains",
		"Title__startswith", "Title__istartswith",
		"Title__endswith", "Title__iendswith",
	}
	numLookups := []string{"Score", "Score__gt", "Score__gte", "Score__lt", "Score__lte"}

	f.Fuzz(func(t *testing.T, ops []byte, strArg string, numArg int64) {
		if len(ops) > 32 {
			ops = ops[:32]
		}
		// Keep a distinct marker string so we can check it never leaks raw into SQL.
		safeMarker := "FUZZ_SQLI_MARKER_" + strArg
		if len(safeMarker) > 96 {
			safeMarker = safeMarker[:96]
		}

		qs := queries.GetQuerySet(&FuzzItem{})
		hasGroup := false

		for i := 0; i < len(ops); i++ {
			b := ops[i]
			switch b % 15 {
			case 0:
				qs = qs.Filter(strLookups[int(b)%len(strLookups)], safeMarker)
			case 1:
				qs = qs.Filter(numLookups[int(b)%len(numLookups)], numArg)
			case 2:
				qs = qs.Filter("Active", b%2 == 0)
			case 3:
				qs = qs.Filter("Note__isnull", b%2 == 0)
			case 4:
				qs = qs.Filter("Title__in", safeMarker, strArg)
			case 5:
				qs = qs.Filter(expr.Or(
					expr.Q("Title__contains", safeMarker),
					expr.Q("Score__gte", numArg),
				))
			case 6:
				qs = qs.OrderBy(orderFields[int(b)%len(orderFields)])
			case 7:
				qs = qs.Reverse()
			case 8:
				qs = qs.ClearOrderBy()
			case 9:
				qs = qs.Distinct()
			case 10:
				qs = qs.Limit(int(b % 20))
			case 11:
				qs = qs.Offset(int(b % 10))
			case 12:
				qs = qs.Select(fields[int(b)%len(fields)], "ID")
			case 13:
				qs = qs.Annotate("score_sum", expr.SUM("Score"))
			case 14:
				if !hasGroup {
					qs = qs.GroupBy("Group")
					hasGroup = true
				} else {
					qs = qs.ClearGroupBy()
					hasGroup = false
				}
			}
		}

		// Capture baseline before forking clones.
		compiled := qs.QueryAll()
		sqlStr := compiled.SQL()
		args := compiled.Args()

		if sqlStr == "" {
			t.Fatalf("compiled SQL is empty")
		}
		if strings.Contains(sqlStr, "FUZZ_SQLI_MARKER_") {
			t.Fatalf("user string argument leaked directly into SQL: %s", sqlStr)
		}
		if ph := countPlaceholders(sqlStr); ph != len(args) {
			t.Fatalf("placeholder count %d != len(args) %d\nSQL:  %s\nArgs: %#v", ph, len(args), sqlStr, args)
		}

		// QueryCount & Peek must also compile cleanly.
		cntQuery := qs.QueryCount()
		if ph := countPlaceholders(cntQuery.SQL()); ph != len(cntQuery.Args()) {
			t.Fatalf("QueryCount placeholder count %d != len(args) %d\nSQL: %s", ph, len(cntQuery.Args()), cntQuery.SQL())
		}
		_ = qs.Peek()

		// Double Reverse() idempotency on compiled SQL.
		dblRevSQL := qs.Reverse().Reverse().QueryAll().SQL()
		if dblRevSQL != sqlStr {
			t.Fatalf("double Reverse() changed SQL:\n orig: %s\n dbl:  %s", sqlStr, dblRevSQL)
		}

		// Clone isolation: mutate a fork heavily and ensure parent SQL/args are unchanged.
		fork := qs.Clone().Filter("Title", "mutated").OrderBy("-ID").Limit(1).Distinct()
		_ = fork.QueryAll().SQL()
		if afterSQL := qs.QueryAll().SQL(); afterSQL != sqlStr {
			t.Fatalf("Clone() mutation leaked into parent SQL:\n before: %s\n after:  %s", sqlStr, afterSQL)
		}
		if afterArgs := qs.QueryAll().Args(); !slices.Equal(afterArgs, args) {
			t.Fatalf("Clone() mutation leaked into parent Args:\n before: %#v\n after:  %#v", args, afterArgs)
		}
	})
}

// FuzzArgumentsAndLikeEscaping fuzzes arbitrary ASCII/UTF-8 needle strings (including
// '%', '_', '\', quotes, and SQLi payloads) across LIKE-based and exact lookups,
// comparing SQL execution against a pure-Go reference oracle.
func FuzzArgumentsAndLikeEscaping(f *testing.F) {
	f.Add("alpha", uint8(0))
	f.Add("100%", uint8(1))
	f.Add("beta_1", uint8(2))
	f.Add(`path\to`, uint8(3))
	f.Add(`a\%b`, uint8(4))
	f.Add(`a\_b`, uint8(5))
	f.Add(`'; DROP TABLE qs_fuzz_items; --`, uint8(6))
	f.Add(`O'Reilly`, uint8(7))
	f.Add(`what? $1`, uint8(8))
	f.Add(`%_\"'`+"`", uint8(1))
	f.Add("", uint8(0))

	lookups := []string{
		"Title__exact",
		"Title__contains",
		"Title__icontains",
		"Title__startswith",
		"Title__istartswith",
		"Title__endswith",
		"Title__iendswith",
		"Title__iexact",
	}

	f.Fuzz(func(t *testing.T, needle string, mode uint8) {
		if !utf8.ValidString(needle) || strings.ContainsRune(needle, 0) || len(needle) > 64 {
			return
		}
		// SQLite LOWER() only folds ASCII letters; restrict case-insensitive oracle to ASCII
		// so Go's strings.ToLower matches SQLite's LOWER() semantics exactly.
		lookup := lookups[int(mode)%len(lookups)]
		isCI := strings.Contains(lookup, "__i")
		if isCI && !isASCII(needle) {
			return
		}

		qs := queries.GetQuerySet(&FuzzItem{}).Filter(lookup, needle).OrderBy("ID")
		compiled := qs.QueryAll()
		if ph := countPlaceholders(compiled.SQL()); ph != len(compiled.Args()) {
			t.Fatalf("placeholder mismatch for %s(%q): %d != %d\nSQL: %s",
				lookup, needle, ph, len(compiled.Args()), compiled.SQL())
		}

		rows, err := qs.All()
		if err != nil {
			t.Fatalf("Filter(%q, %q) failed: %v\nSQL: %s\nArgs: %#v", lookup, needle, err, compiled.SQL(), compiled.Args())
		}

		var gotIDs []int64
		for _, r := range rows {
			gotIDs = append(gotIDs, r.Object.ID)
		}

		var wantIDs []int64
		for _, item := range seededFuzzItems {
			// Skip non-ASCII rows when comparing ASCII-only SQLite case folding.
			if isCI && !isASCII(item.Title) {
				continue
			}
			if matchesOracle(lookup, item.Title, needle) {
				wantIDs = append(wantIDs, item.ID)
			}
		}

		// go-mysql-server (mysql_local) has a known LIKE backslash-escape emulator quirk (real mysql/mariadb pass).
		if testdb.ENGINE == "mysql_local" && lookup != "Title__exact" && lookup != "Title__iexact" && strings.ContainsAny(needle, `%_\`) {
			return
		}

		// For SQLite's default case-insensitive LIKE on contains/startswith/endswith with ASCII letters,
		// check exact match for exact/i* lookups and letter-free wildcard strings (like "%", "_", "\").
		canAssertExact := lookup == "Title__exact" || isCI || !hasASCIILetter(needle)
		if canAssertExact && !slices.Equal(gotIDs, wantIDs) {
			t.Fatalf("escaping/oracle mismatch for Filter(%q, %q):\n got IDs:  %v\n want IDs: %v\n SQL:  %s\n Args: %#v",
				lookup, needle, gotIDs, wantIDs, compiled.SQL(), compiled.Args())
		}
	})
}

// FuzzParseExpression fuzzes ParseExpression with valid templates + fuzzed value arguments
// (confirming value args are never re-parsed or interpolated) AND malformed templates
// (catching unexpected slice-bounds / nil-pointer panics in expr.ParseExprStatement).
func FuzzParseExpression(f *testing.F) {
	f.Add("SELECT ![ID], ![Title] FROM TABLE(SELF) WHERE ![Title] = ?", "![Title] ?[1] 'quoted'", int64(1))
	f.Add("SELECT ![ID] FROM TABLE(SELF) WHERE ![Score] = ?[2] OR ![Title] = ?[1]", "O'Reilly ? $1", int64(10))
	f.Add("SELECT ![ID] FROM TABLE(SELF) WHERE ![Title] = ? AND ![Group] = ?", "%_\\", int64(0))
	f.Add("SELECT 'Title' FROM TABLE(SELF)", "x", int64(0))
	f.Add("expr() ?[0] ![BadField] table(SELF as 'alias')", "y", int64(2))

	f.Fuzz(func(t *testing.T, tmpl string, argStr string, argInt int64) {
		if !utf8.ValidString(tmpl) || !utf8.ValidString(argStr) || len(tmpl) > 256 {
			return
		}

		qs := queries.GetQuerySet(&FuzzItem{})

		// 1. Safe template + fuzzed value args: must NEVER panic and must keep args bound.
		marker := "PARSE_MARKER_" + argStr
		if len(marker) > 80 {
			marker = marker[:80]
		}
		sqlStr, args := qs.ParseExpression(
			"SELECT ![ID], ![Title] FROM TABLE(SELF) WHERE ![Title] = ?[1] OR ![Score] = ?[2] OR ![Title] = ?[1]",
			marker, argInt,
		)
		if strings.Contains(sqlStr, "PARSE_MARKER_") {
			t.Fatalf("ParseExpression interpolated arg into SQL: %s", sqlStr)
		}
		if len(args) != 3 || args[0] != marker || args[1] != argInt || args[2] != marker {
			t.Fatalf("ParseExpression unexpected args: %#v", args)
		}
		if ph := countPlaceholders(sqlStr); ph != len(args) {
			t.Fatalf("ParseExpression placeholder mismatch: %d != %d in %s", ph, len(args), sqlStr)
		}

		// 2. Arbitrary template input: ParseExpression is documented to panic with a wrapped error
		// on unknown fields / bad arg indices, so we allow error-typed panics while FAILING on
		// runtime panics (index out of range, slice bounds out of range, nil pointer dereference).
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, isErr := r.(error); isErr {
						// Check it's not a runtime.Error (bounds/nil-deref).
						if rtErr, ok := r.(interface{ RuntimeError() }); ok && rtErr != nil {
							t.Fatalf("runtime panic in ParseExpression(%q): %v", tmpl, r)
						}
					} else if s, ok := r.(string); ok {
						// Explicit panic("...") is allowed only if not a runtime crash.
						_ = s
					}
				}
			}()
			_, _ = qs.ParseExpression(
				tmpl,
				argStr,
				argInt,
				expr.PARSER.Expr.Expressions(map[string]expr.Expression{
					"e": expr.Q("Score__gte", argInt),
				}),
			)
		}()
	})
}

func matchesOracle(lookup, haystack, needle string) bool {
	switch lookup {
	case "Title__exact":
		return haystack == needle
	case "Title__iexact":
		return strings.ToLower(haystack) == strings.ToLower(needle)
	case "Title__contains":
		return strings.Contains(haystack, needle)
	case "Title__icontains":
		return strings.Contains(strings.ToLower(haystack), strings.ToLower(needle))
	case "Title__startswith":
		return strings.HasPrefix(haystack, needle)
	case "Title__istartswith":
		return strings.HasPrefix(strings.ToLower(haystack), strings.ToLower(needle))
	case "Title__endswith":
		return strings.HasSuffix(haystack, needle)
	case "Title__iendswith":
		return strings.HasSuffix(strings.ToLower(haystack), strings.ToLower(needle))
	default:
		return false
	}
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func hasASCIILetter(s string) bool {
	for i := 0; i < len(s); i++ {
		if (s[i] >= 'a' && s[i] <= 'z') || (s[i] >= 'A' && s[i] <= 'Z') {
			return true
		}
	}
	return false
}

func countPlaceholders(sqlStr string) int {
	inSingle := false
	qMarks := 0
	dollars := 0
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
			dollars++
			for i+1 < len(sqlStr) && sqlStr[i+1] >= '0' && sqlStr[i+1] <= '9' {
				i++
			}
		}
	}
	if dollars > 0 {
		return dollars
	}
	return qMarks
}
