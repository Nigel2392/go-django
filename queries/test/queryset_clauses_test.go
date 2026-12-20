//go:build test
// +build test

package queries_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/djester/quest"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

type QSClauseItem struct {
	models.Model `table:"qs_clause_items"`
	ID           int64
	GroupName    string
	Name         string
	Rank         int64
	Active       bool
}

func (m *QSClauseItem) FieldDefs(ctx context.Context) attrs.Definitions {
	return m.Model.Define(ctx, m,
		attrs.NewField(m, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(m, "GroupName", &attrs.Config{}),
		attrs.NewField(m, "Name", &attrs.Config{}),
		attrs.NewField(m, "Rank", &attrs.Config{}),
		attrs.NewField(m, "Active", &attrs.Config{}),
	)
}

func init() {
	tables := quest.Table[*testing.T](nil, &QSClauseItem{})
	tables.IfNotExists = true
	tables.Create()
}

func seedClauseItems(t *testing.T) (context.Context, []*QSClauseItem, func()) {
	t.Helper()
	ctx, tx, err := queries.StartTransaction(t.Context())
	if err != nil {
		t.Fatalf("StartTransaction failed: %v", err)
	}
	items := []*QSClauseItem{
		{GroupName: "A", Name: "a1", Rank: 10, Active: true},
		{GroupName: "A", Name: "a2", Rank: 30, Active: false},
		{GroupName: "A", Name: "a3", Rank: 20, Active: true},
		{GroupName: "B", Name: "b1", Rank: 5, Active: true},
		{GroupName: "B", Name: "b2", Rank: 40, Active: true},
		{GroupName: "C", Name: "c1", Rank: 15, Active: false},
	}
	if _, err := queries.GetQuerySet(&QSClauseItem{}).WithContext(ctx).BulkCreate(items); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("BulkCreate failed: %v", err)
	}
	return ctx, items, func() { _ = tx.Rollback(ctx) }
}

func itemNames(rows queries.Rows[*QSClauseItem]) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Object.Name
	}
	return out
}

func TestQuerySet_DistinctLimitOffset(t *testing.T) {
	ctx, _, cleanup := seedClauseItems(t)
	defer cleanup()

	qs := queries.GetQuerySet(&QSClauseItem{}).WithContext(ctx)

	t.Run("DistinctGroups", func(t *testing.T) {
		vals, err := qs.Distinct().OrderBy("GroupName").ValuesList("GroupName")
		if err != nil {
			t.Fatalf("Distinct ValuesList failed: %v", err)
		}
		got := make([]string, len(vals))
		for i, v := range vals {
			got[i] = v[0].(string)
		}
		want := []string{"A", "B", "C"}
		if !slices.Equal(got, want) {
			t.Errorf("Distinct groups = %v, want %v", got, want)
		}
	})

	t.Run("LimitOffsetPagination", func(t *testing.T) {
		base := qs.OrderBy("Rank") // b1(5), a1(10), c1(15), a3(20), a2(30), b2(40)

		p1, err := base.Limit(2).Offset(0).All()
		if err != nil {
			t.Fatalf("page 1 failed: %v", err)
		}
		if !slices.Equal(itemNames(p1), []string{"b1", "a1"}) {
			t.Errorf("page 1 = %v, want [b1 a1]", itemNames(p1))
		}

		p2, err := base.Limit(2).Offset(2).All()
		if err != nil {
			t.Fatalf("page 2 failed: %v", err)
		}
		if !slices.Equal(itemNames(p2), []string{"c1", "a3"}) {
			t.Errorf("page 2 = %v, want [c1 a3]", itemNames(p2))
		}

		p3, err := base.Limit(10).Offset(4).All()
		if err != nil {
			t.Fatalf("page 3 failed: %v", err)
		}
		if !slices.Equal(itemNames(p3), []string{"a2", "b2"}) {
			t.Errorf("page 3 = %v, want [a2 b2]", itemNames(p3))
		}

		pastEnd, err := base.Limit(5).Offset(100).All()
		if err != nil {
			t.Fatalf("past-end offset failed: %v", err)
		}
		if len(pastEnd) != 0 {
			t.Errorf("past-end offset returned %d rows, want 0", len(pastEnd))
		}
	})
}

func TestQuerySet_ReverseAndClearClauses(t *testing.T) {
	ctx, _, cleanup := seedClauseItems(t)
	defer cleanup()

	qs := queries.GetQuerySet(&QSClauseItem{}).WithContext(ctx)

	t.Run("SingleAndMultiColumnReverse", func(t *testing.T) {
		fwd, err := qs.OrderBy("GroupName", "-Rank").All()
		if err != nil {
			t.Fatalf("forward OrderBy failed: %v", err)
		}
		wantFwd := []string{"a2", "a3", "a1", "b2", "b1", "c1"}
		if !slices.Equal(itemNames(fwd), wantFwd) {
			t.Fatalf("forward = %v, want %v", itemNames(fwd), wantFwd)
		}

		rev, err := qs.OrderBy("GroupName", "-Rank").Reverse().All()
		if err != nil {
			t.Fatalf("Reverse failed: %v", err)
		}
		wantRev := []string{"c1", "b1", "b2", "a1", "a3", "a2"}
		if !slices.Equal(itemNames(rev), wantRev) {
			t.Errorf("reverse = %v, want %v", itemNames(rev), wantRev)
		}

		// Double reverse must match original order.
		dblRev, err := qs.OrderBy("GroupName", "-Rank").Reverse().Reverse().All()
		if err != nil {
			t.Fatalf("double Reverse failed: %v", err)
		}
		if !slices.Equal(itemNames(dblRev), wantFwd) {
			t.Errorf("double reverse = %v, want %v", itemNames(dblRev), wantFwd)
		}
	})

	t.Run("ReverseWithoutOrderBy", func(t *testing.T) {
		rows, err := qs.Reverse().All()
		if err != nil {
			t.Fatalf("Reverse without OrderBy failed: %v", err)
		}
		if len(rows) != 6 {
			t.Errorf("Reverse without OrderBy returned %d rows, want 6", len(rows))
		}
	})

	t.Run("ClearOrderBy", func(t *testing.T) {
		cleared := qs.OrderBy("-Rank").ClearOrderBy()
		if strings.Contains(strings.ToUpper(cleared.QueryAll().SQL()), "ORDER BY") {
			t.Errorf("ClearOrderBy still emitted ORDER BY: %s", cleared.QueryAll().SQL())
		}
		reordered, err := cleared.OrderBy("Rank").All()
		if err != nil {
			t.Fatalf("reordered after ClearOrderBy failed: %v", err)
		}
		if reordered[0].Object.Name != "b1" {
			t.Errorf("first row after ClearOrderBy+OrderBy(Rank) = %q, want b1", reordered[0].Object.Name)
		}
	})

	t.Run("ClearGroupBy", func(t *testing.T) {
		grouped := qs.Select("GroupName").GroupBy("GroupName")
		if !strings.Contains(strings.ToUpper(grouped.QueryAll().SQL()), "GROUP BY") {
			t.Fatalf("expected GROUP BY in %s", grouped.QueryAll().SQL())
		}
		cleared := grouped.ClearGroupBy()
		if strings.Contains(strings.ToUpper(cleared.QueryAll().SQL()), "GROUP BY") {
			t.Errorf("ClearGroupBy still emitted GROUP BY: %s", cleared.QueryAll().SQL())
		}
	})
}

func TestQuerySet_FirstLastExistsHaving(t *testing.T) {
	ctx, _, cleanup := seedClauseItems(t)
	defer cleanup()

	qs := queries.GetQuerySet(&QSClauseItem{}).WithContext(ctx)

	t.Run("FirstAndLast", func(t *testing.T) {
		ordered := qs.OrderBy("Rank")
		first, err := ordered.First()
		if err != nil || first.Object.Name != "b1" {
			t.Fatalf("First() = (%v, %v), want b1", first, err)
		}
		last, err := ordered.Last()
		if err != nil || last.Object.Name != "b2" {
			t.Fatalf("Last() = (%v, %v), want b2", last, err)
		}

		// Empty result returns ErrNoRows for both First and Last.
		if _, err := qs.Filter("GroupName", "NOPE").First(); !errors.Is(err, errors.NoRows) {
			t.Errorf("empty First() err = %v, want errors.NoRows", err)
		}
		if _, err := qs.Filter("GroupName", "NOPE").Last(); !errors.Is(err, errors.NoRows) {
			t.Errorf("empty Last() err = %v, want errors.NoRows", err)
		}
	})

	t.Run("Exists", func(t *testing.T) {
		ok, err := qs.Filter("GroupName", "A").Exists()
		if err != nil || !ok {
			t.Errorf("Exists(A) = (%v, %v), want (true, nil)", ok, err)
		}
		ok, err = qs.Filter("GroupName", "Z").Exists()
		if err != nil || ok {
			t.Errorf("Exists(Z) = (%v, %v), want (false, nil)", ok, err)
		}
	})

	t.Run("HavingWithGroupBy", func(t *testing.T) {
		// Group sums: A=60 (3 items), B=45 (2 items), C=15 (1 item)
		vals, err := qs.
			Select("GroupName").
			Annotate("SumRank", expr.SUM("Rank")).
			Annotate("Cnt", expr.COUNT("ID")).
			GroupBy("GroupName").
			Having("SumRank__gt", int64(20)).
			OrderBy("GroupName").
			Values("GroupName", "SumRank", "Cnt")
		if err != nil {
			t.Fatalf("Having query failed: %v", err)
		}
		if len(vals) != 2 {
			t.Fatalf("Having returned %d groups, want 2 (A, B): %#v", len(vals), vals)
		}
		if vals[0]["GroupName"] != "A" || vals[1]["GroupName"] != "B" {
			t.Errorf("unexpected Having groups: %#v", vals)
		}
	})
}

func TestQuerySet_CloneIsolationAndScope(t *testing.T) {
	ctx, _, cleanup := seedClauseItems(t)
	defer cleanup()

	base := queries.GetQuerySet(&QSClauseItem{}).WithContext(ctx).Filter("Active", true)
	baseSQL := base.QueryAll().SQL()
	baseArgs := slices.Clone(base.QueryAll().Args())

	// Fork multiple independent children mutating different internal slices/maps.
	childA := base.Filter("GroupName", "A").OrderBy("Rank").Limit(1)
	childB := base.Filter("GroupName", "B").Annotate("Doubled", expr.Raw("![Rank] * 2")).OrderBy("-Rank")
	childC := base.Clone().Distinct().Select("GroupName").GroupBy("GroupName").Having("GroupName", "A")
	childD := base.Prefix("trace").Offset(1)

	// Execute all children to ensure compilation/caching does not bleed back to base.
	if rowsA, err := childA.All(); err != nil || len(rowsA) != 1 || rowsA[0].Object.Name != "a1" {
		t.Fatalf("childA failed: len=%d err=%v", len(rowsA), err)
	}
	if rowsB, err := childB.All(); err != nil || len(rowsB) != 2 || rowsB[0].Object.Name != "b2" {
		t.Fatalf("childB failed: len=%d err=%v", len(rowsB), err)
	}
	if rowsC, err := childC.Values("GroupName"); err != nil || len(rowsC) != 1 {
		t.Fatalf("childC failed: len=%d err=%v", len(rowsC), err)
	}
	if rowsD, err := childD.OrderBy("Rank").All(); err != nil || len(rowsD) != 3 {
		t.Fatalf("childD failed: len=%d err=%v", len(rowsD), err)
	}

	// Base must compile identically and still return all 4 active items.
	if gotSQL := base.QueryAll().SQL(); gotSQL != baseSQL {
		t.Errorf("base SQL mutated after child forks:\n got: %s\nwant: %s", gotSQL, baseSQL)
	}
	if gotArgs := base.QueryAll().Args(); !slices.Equal(gotArgs, baseArgs) {
		t.Errorf("base Args mutated: got %#v, want %#v", gotArgs, baseArgs)
	}
	baseRows, err := base.All()
	if err != nil || len(baseRows) != 4 {
		t.Errorf("base.All() = (%d, %v), want (4, nil)", len(baseRows), err)
	}

	// Scope helper chaining.
	activeInGroup := func(group string) func(*queries.QuerySet[*QSClauseItem], *queries.QuerySetInternals) *queries.QuerySet[*QSClauseItem] {
		return func(q *queries.QuerySet[*QSClauseItem], _ *queries.QuerySetInternals) *queries.QuerySet[*QSClauseItem] {
			return q.Filter("Active", true).Filter("GroupName", group)
		}
	}
	minRank := func(min int64) func(*queries.QuerySet[*QSClauseItem], *queries.QuerySetInternals) *queries.QuerySet[*QSClauseItem] {
		return func(q *queries.QuerySet[*QSClauseItem], _ *queries.QuerySetInternals) *queries.QuerySet[*QSClauseItem] {
			return q.Filter("Rank__gte", min).OrderBy("Rank")
		}
	}

	scoped, err := queries.GetQuerySet(&QSClauseItem{}).WithContext(ctx).
		Scope(activeInGroup("A"), minRank(15)).
		All()
	if err != nil {
		t.Fatalf("Scope failed: %v", err)
	}
	if !slices.Equal(itemNames(scoped), []string{"a3"}) {
		t.Errorf("Scope result = %v, want [a3]", itemNames(scoped))
	}
}

func TestQuerySet_InspectionHelpersAndForUpdate(t *testing.T) {
	ctx, _, cleanup := seedClauseItems(t)
	defer cleanup()

	rawQS := queries.GetQuerySet(&QSClauseItem{}).WithContext(ctx)
	if rawQS.HasWhereClause() {
		t.Errorf("unfiltered QuerySet should have HasWhereClause() == false")
	}

	filtered := rawQS.Filter("GroupName", "A").OrderBy("Rank").Limit(2).Offset(1)
	if !filtered.HasWhereClause() {
		t.Errorf("filtered QuerySet should have HasWhereClause() == true")
	}

	peek := filtered.Peek()
	if peek.Limit != 2 || peek.Offset != 1 {
		t.Errorf("Peek Limit/Offset = (%d, %d), want (2, 1)", peek.Limit, peek.Offset)
	}
	if !strings.Contains(filtered.String(), "QSClauseItem") && filtered.String() == "" {
		t.Errorf("String() returned empty string")
	}
	if filtered.GoString() == "" {
		t.Errorf("GoString() returned empty string")
	}

	prefixed := rawQS.Clone().Prefix("my_prefix").Filter("GroupName", "A")
	if !strings.Contains(prefixed.QueryAll().SQL(), "my_prefix_qs_clause_items") {
		t.Errorf("Prefix not applied to table alias in SQL: %s", prefixed.QueryAll().SQL())
	}

	// ForUpdate should set the flag without panicking and produce valid SQL on supported drivers.
	fu := rawQS.Filter("GroupName", "A").ForUpdate()
	if fu.QueryAll().SQL() == "" {
		t.Errorf("ForUpdate() produced empty SQL")
	}
}
