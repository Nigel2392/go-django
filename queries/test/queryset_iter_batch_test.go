//go:build test
// +build test

package queries_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/Nigel2392/go-django/djester/quest"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

type QSBatchItem struct {
	models.Model `table:"qs_batch_items"`
	ID           int64
	Code         string
	Qty          int64
	Enabled      bool
}

func (m *QSBatchItem) FieldDefs(ctx context.Context) attrs.Definitions {
	return m.Model.Define(ctx, m,
		attrs.NewField(m, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(m, "Code", &attrs.Config{}),
		attrs.NewField(m, "Qty", &attrs.Config{}),
		attrs.NewField(m, "Enabled", &attrs.Config{}),
	)
}

func init() {
	tables := quest.Table[*testing.T](nil, &QSBatchItem{})
	tables.IfNotExists = true
	tables.Create()
}

func startBatchTestTx(t *testing.T) (context.Context, func()) {
	t.Helper()
	ctx, tx, err := queries.StartTransaction(t.Context())
	if err != nil {
		t.Fatalf("StartTransaction failed: %v", err)
	}
	return ctx, func() { _ = tx.Rollback(ctx) }
}

func TestQuerySet_IterAllAndIterValuesList_EarlyBreak(t *testing.T) {
	ctx, cleanup := startBatchTestTx(t)
	defer cleanup()

	qs := queries.GetQuerySet(&QSBatchItem{}).WithContext(ctx)
	seed := make([]*QSBatchItem, 10)
	for i := range seed {
		seed[i] = &QSBatchItem{Code: fmt.Sprintf("item-%02d", i), Qty: int64(i * 10), Enabled: i%2 == 0}
	}
	if _, err := qs.BulkCreate(seed); err != nil {
		t.Fatalf("BulkCreate failed: %v", err)
	}

	t.Run("IterAll_EarlyBreakAndReuseConn", func(t *testing.T) {
		for _, stopAfter := range []int{0, 1, 3, 10} {
			count, seq, err := qs.OrderBy("Code").IterAll()
			if err != nil {
				t.Fatalf("IterAll(stop=%d) failed: %v", stopAfter, err)
			}
			if count != 10 {
				t.Fatalf("IterAll count = %d, want 10", count)
			}
			seen := 0
			for row, iterErr := range seq {
				if iterErr != nil {
					t.Fatalf("IterAll yielded error: %v", iterErr)
				}
				if seen == stopAfter {
					break
				}
				want := fmt.Sprintf("item-%02d", seen)
				if row.Object.Code != want {
					t.Errorf("row %d Code = %q, want %q", seen, row.Object.Code, want)
				}
				seen++
			}
			// Verify the transaction/connection is still completely usable after early break.
			c, err := qs.Count()
			if err != nil || c != 10 {
				t.Fatalf("Count after early break(stop=%d) failed: count=%d err=%v", stopAfter, c, err)
			}
		}
	})

	t.Run("IterValuesList_EarlyBreak", func(t *testing.T) {
		_, seq, err := qs.OrderBy("Code").IterValuesList("Code", "Qty")
		if err != nil {
			t.Fatalf("IterValuesList failed: %v", err)
		}
		var codes []string
		for vals, iterErr := range seq {
			if iterErr != nil {
				t.Fatalf("IterValuesList error: %v", iterErr)
			}
			codes = append(codes, vals[0].(string))
			if len(codes) == 2 {
				break
			}
		}
		if !slices.Equal(codes, []string{"item-00", "item-01"}) {
			t.Errorf("IterValuesList early break got %v, want [item-00 item-01]", codes)
		}
		// Ensure DB connection remains healthy after closing rows early.
		if c, err := qs.Count(); err != nil || c != 10 {
			t.Fatalf("Count after IterValuesList early break failed: %d, %v", c, err)
		}
	})

	t.Run("IterAll_EmptyResult", func(t *testing.T) {
		count, seq, err := qs.Filter("Code", "does-not-exist").IterAll()
		if err != nil {
			t.Fatalf("empty IterAll failed: %v", err)
		}
		if count != 0 {
			t.Errorf("empty IterAll count = %d, want 0", count)
		}
		for row, iterErr := range seq {
			t.Errorf("unexpected row in empty IterAll: row=%v err=%v", row, iterErr)
		}
	})
}

func TestQuerySet_ForEachRow(t *testing.T) {
	ctx, cleanup := startBatchTestTx(t)
	defer cleanup()

	qs := queries.GetQuerySet(&QSBatchItem{}).WithContext(ctx)
	if _, err := qs.BulkCreate([]*QSBatchItem{
		{Code: "a", Qty: 1},
		{Code: "b", Qty: 2},
		{Code: "c", Qty: 3},
	}); err != nil {
		t.Fatalf("BulkCreate failed: %v", err)
	}

	t.Run("MutatesRows", func(t *testing.T) {
		visited := 0
		rows, err := qs.OrderBy("Code").ForEachRow(func(_ *queries.QuerySet[*QSBatchItem], row *queries.Row[*QSBatchItem]) error {
			visited++
			row.Object.Qty *= 10
			return nil
		}).All()
		if err != nil {
			t.Fatalf("ForEachRow All failed: %v", err)
		}
		if visited != 3 {
			t.Errorf("visited = %d, want 3", visited)
		}
		if rows[0].Object.Qty != 10 || rows[1].Object.Qty != 20 || rows[2].Object.Qty != 30 {
			t.Errorf("unexpected mutated Qtys: %d, %d, %d", rows[0].Object.Qty, rows[1].Object.Qty, rows[2].Object.Qty)
		}
	})

	t.Run("PropagatesErrorAndStops", func(t *testing.T) {
		sentinel := errors.New("stop-on-b")
		visited := 0
		_, err := qs.OrderBy("Code").ForEachRow(func(_ *queries.QuerySet[*QSBatchItem], row *queries.Row[*QSBatchItem]) error {
			visited++
			if row.Object.Code == "b" {
				return sentinel
			}
			return nil
		}).All()
		if !errors.Is(err, sentinel) {
			t.Fatalf("expected sentinel error, got %v", err)
		}
		if visited != 2 {
			t.Errorf("expected iteration to stop on row 2, visited = %d", visited)
		}
	})
}

func TestQuerySet_BatchCreateAndBatchUpdate(t *testing.T) {
	ctx, cleanup := startBatchTestTx(t)
	defer cleanup()

	qs := queries.GetQuerySet(&QSBatchItem{}).WithContext(ctx)

	t.Run("BatchCreate_EmptyAndMulti", func(t *testing.T) {
		empty, err := qs.BatchCreate(nil)
		if err != nil {
			t.Fatalf("BatchCreate(nil) failed: %v", err)
		}
		if len(empty) != 0 {
			t.Errorf("BatchCreate(nil) returned %d items, want 0", len(empty))
		}

		items := make([]*QSBatchItem, 25)
		for i := range items {
			items[i] = &QSBatchItem{Code: fmt.Sprintf("batch-%02d", i), Qty: int64(i + 1), Enabled: i%2 == 0}
		}
		created, err := qs.BatchCreate(items)
		if err != nil {
			t.Fatalf("BatchCreate(25) failed: %v", err)
		}
		if len(created) != 25 {
			t.Fatalf("BatchCreate returned %d items, want 25", len(created))
		}
		for i, it := range created {
			if it.ID == 0 {
				t.Errorf("item %d has zero ID after BatchCreate", i)
			}
		}

		cnt, err := qs.Count()
		if err != nil || cnt != 25 {
			t.Fatalf("Count after BatchCreate = (%d, %v), want (25, nil)", cnt, err)
		}

		// BatchUpdate all 25 items in batches of 10 (10 + 10 + 5).
		params := make([]any, len(created))
		for i, it := range created {
			it.Qty += 100
			it.Enabled = !it.Enabled
			params[i] = it
		}
		affected, err := qs.Select("Qty", "Enabled").Limit(10).BatchUpdate(params...)
		if err != nil {
			t.Fatalf("BatchUpdate failed: %v", err)
		}
		if affected == 0 {
			t.Errorf("BatchUpdate rows affected = 0, want > 0")
		}

		rows, err := qs.OrderBy("Code").All()
		if err != nil {
			t.Fatalf("All after BatchUpdate failed: %v", err)
		}
		for i, r := range rows {
			if r.Object.Qty != int64(i+101) {
				t.Errorf("row %d Qty = %d, want %d", i, r.Object.Qty, i+101)
			}
			if r.Object.Enabled != (i%2 != 0) {
				t.Errorf("row %d Enabled = %v, want %v", i, r.Object.Enabled, i%2 != 0)
			}
		}
	})
}

func TestQuerySet_ExplicitSaveAndDeleteEdgeCases(t *testing.T) {
	ctx, cleanup := startBatchTestTx(t)
	defer cleanup()

	qs := queries.GetQuerySet(&QSBatchItem{}).WithContext(ctx)

	t.Run("ExplicitSaveWritesZeroValues", func(t *testing.T) {
		rec, err := qs.Create(&QSBatchItem{Code: "nonzero", Qty: 55, Enabled: true})
		if err != nil {
			t.Fatalf("Create failed: %v", err)
		}

		// Reload so ModelState knows initial values, then zero them out via ExplicitSave.
		loaded, err := qs.Filter("ID", rec.ID).Get()
		if err != nil {
			t.Fatalf("Get failed: %v", err)
		}
		loaded.Object.Code = ""
		loaded.Object.Qty = 0
		loaded.Object.Enabled = false

		affected, err := qs.ExplicitSave().Filter("ID", rec.ID).Select("Code", "Qty", "Enabled").Update(loaded.Object)
		if err != nil {
			t.Fatalf("ExplicitSave Update failed: %v", err)
		}
		if affected != 1 {
			t.Errorf("ExplicitSave affected = %d, want 1", affected)
		}

		reloaded, err := qs.Filter("ID", rec.ID).Get()
		if err != nil {
			t.Fatalf("Get after ExplicitSave failed: %v", err)
		}
		if reloaded.Object.Code != "" || reloaded.Object.Qty != 0 || reloaded.Object.Enabled != false {
			t.Errorf("ExplicitSave did not persist zero values: %+v", reloaded.Object)
		}
	})

	t.Run("DeleteExplicitAndNonExistent", func(t *testing.T) {
		items, err := qs.BulkCreate([]*QSBatchItem{
			{Code: "del-1", Qty: 1},
			{Code: "del-2", Qty: 2},
			{Code: "del-3", Qty: 3},
		})
		if err != nil {
			t.Fatalf("BulkCreate failed: %v", err)
		}

		// Delete explicit subset of objects.
		n, err := qs.Delete(items[0], items[2])
		if err != nil {
			t.Fatalf("Delete(items[0], items[2]) failed: %v", err)
		}
		if n != 2 {
			t.Errorf("Delete explicit objects = %d, want 2", n)
		}

		// Deleting non-existent PK returns 0 rows without error.
		n, err = qs.Filter("ID", int64(99999999)).Delete()
		if err != nil {
			t.Fatalf("Delete non-existent failed: %v", err)
		}
		if n != 0 {
			t.Errorf("Delete non-existent affected = %d, want 0", n)
		}

		// Only del-2 should remain among the 3 created here.
		rem, err := qs.Filter("Code__startswith", "del-").All()
		if err != nil {
			t.Fatalf("All remaining failed: %v", err)
		}
		if len(rem) != 1 || rem[0].Object.Code != "del-2" {
			t.Errorf("unexpected remaining rows after Delete: %d", len(rem))
		}
	})
}
