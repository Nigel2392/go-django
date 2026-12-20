//go:build test
// +build test

package queries_test

import (
	"context"
	"errors"
	"testing"

	queries "github.com/Nigel2392/go-django/queries/src"
)

type spyWrappedQS struct {
	*queries.WrappedQuerySet[*QSClauseItem, *spyWrappedQS, *queries.QuerySet[*QSClauseItem]]
	tag           string
	beforeCount   *int
	afterCount    *int
	setupCount    *int
	beforeErr     error
	afterErr      error
	lastAfterType *string
}

func newSpyWrappedQS(base *queries.QuerySet[*QSClauseItem], tag string) *spyWrappedQS {
	b, a, s := 0, 0, 0
	last := ""
	w := &spyWrappedQS{
		tag:           tag,
		beforeCount:   &b,
		afterCount:    &a,
		setupCount:    &s,
		lastAfterType: &last,
	}
	w.WrappedQuerySet = queries.WrapQuerySet[*QSClauseItem](base, w)
	return w
}

func (s *spyWrappedQS) CloneQuerySet(wrapped *queries.WrappedQuerySet[*QSClauseItem, *spyWrappedQS, *queries.QuerySet[*QSClauseItem]]) *spyWrappedQS {
	return &spyWrappedQS{
		WrappedQuerySet: wrapped,
		tag:             s.tag,
		beforeCount:     s.beforeCount,
		afterCount:      s.afterCount,
		setupCount:      s.setupCount,
		beforeErr:       s.beforeErr,
		afterErr:        s.afterErr,
		lastAfterType:   s.lastAfterType,
	}
}

func (s *spyWrappedQS) Setup(_ context.Context) error {
	*s.setupCount++
	return nil
}

func (s *spyWrappedQS) BeforeExec() error {
	*s.beforeCount++
	return s.beforeErr
}

func (s *spyWrappedQS) AfterExec(res any) error {
	*s.afterCount++
	if res != nil {
		*s.lastAfterType = "non-nil"
	}
	return s.afterErr
}

func TestWrappedQuerySet_HooksChainingAndCloneIsolation(t *testing.T) {
	ctx, _, cleanup := seedClauseItems(t)
	defer cleanup()

	base := queries.GetQuerySet(&QSClauseItem{}).WithContext(ctx)

	t.Run("BeforeAndAfterHooksFireAcrossReadMethods", func(t *testing.T) {
		w := newSpyWrappedQS(base, "v1")

		rows, err := w.Filter("GroupName", "A").OrderBy("Rank").All()
		if err != nil {
			t.Fatalf("wrapped All failed: %v", err)
		}
		if len(rows) != 3 {
			t.Fatalf("wrapped All returned %d rows, want 3", len(rows))
		}
		if *w.beforeCount != 1 || *w.afterCount != 1 {
			t.Errorf("after All: before=%d after=%d, want 1/1", *w.beforeCount, *w.afterCount)
		}

		cnt, err := w.Filter("Active", true).Count()
		if err != nil || cnt != 4 {
			t.Fatalf("wrapped Count = (%d, %v), want (4, nil)", cnt, err)
		}
		if *w.beforeCount != 2 || *w.afterCount != 2 {
			t.Errorf("after Count: before=%d after=%d, want 2/2", *w.beforeCount, *w.afterCount)
		}

		ok, err := w.Filter("GroupName", "B").Exists()
		if err != nil || !ok {
			t.Fatalf("wrapped Exists = (%v, %v), want (true, nil)", ok, err)
		}
		if *w.beforeCount != 3 || *w.afterCount != 3 {
			t.Errorf("after Exists: before=%d after=%d, want 3/3", *w.beforeCount, *w.afterCount)
		}

		first, err := w.OrderBy("Rank").First()
		if err != nil || first.Object.Name != "b1" {
			t.Fatalf("wrapped First = (%v, %v), want b1", first, err)
		}
		last, err := w.OrderBy("Rank").Last()
		if err != nil || last.Object.Name != "b2" {
			t.Fatalf("wrapped Last = (%v, %v), want b2", last, err)
		}
		if *w.beforeCount != 5 || *w.afterCount != 5 {
			t.Errorf("after First+Last: before=%d after=%d, want 5/5", *w.beforeCount, *w.afterCount)
		}

		vals, err := w.Filter("GroupName", "C").Values("Name")
		if err != nil || len(vals) != 1 || vals[0]["Name"] != "c1" {
			t.Fatalf("wrapped Values failed: %#v, %v", vals, err)
		}
		vlist, err := w.Filter("GroupName", "C").ValuesList("Name")
		if err != nil || len(vlist) != 1 || vlist[0][0] != "c1" {
			t.Fatalf("wrapped ValuesList failed: %#v, %v", vlist, err)
		}
	})

	t.Run("BeforeExecErrorShortCircuits", func(t *testing.T) {
		w := newSpyWrappedQS(base, "err-before")
		sentinel := errors.New("blocked-before-exec")
		w.beforeErr = sentinel

		if _, err := w.All(); !errors.Is(err, sentinel) {
			t.Errorf("All err = %v, want %v", err, sentinel)
		}
		if _, err := w.Count(); !errors.Is(err, sentinel) {
			t.Errorf("Count err = %v, want %v", err, sentinel)
		}
		if _, err := w.Exists(); !errors.Is(err, sentinel) {
			t.Errorf("Exists err = %v, want %v", err, sentinel)
		}
		if _, err := w.Get(); !errors.Is(err, sentinel) {
			t.Errorf("Get err = %v, want %v", err, sentinel)
		}
		if *w.afterCount != 0 {
			t.Errorf("AfterExec should not run when BeforeExec fails; afterCount=%d", *w.afterCount)
		}
	})

	t.Run("AfterExecErrorPropagates", func(t *testing.T) {
		w := newSpyWrappedQS(base, "err-after")
		sentinel := errors.New("failed-after-exec")
		w.afterErr = sentinel

		if _, err := w.Filter("GroupName", "C").All(); !errors.Is(err, sentinel) {
			t.Errorf("All afterErr = %v, want %v", err, sentinel)
		}
		if _, err := w.Filter("GroupName", "C").Count(); !errors.Is(err, sentinel) {
			t.Errorf("Count afterErr = %v, want %v", err, sentinel)
		}
	})

	t.Run("CloneIsolationPreservesParent", func(t *testing.T) {
		parent := newSpyWrappedQS(base.Filter("Active", true), "root")
		child1 := parent.Filter("GroupName", "A").Limit(1)
		child2 := parent.Filter("GroupName", "B").OrderBy("-Rank")

		if child1.tag != "root" || child2.tag != "root" {
			t.Errorf("CloneQuerySet lost wrapper metadata")
		}
		r1, err := child1.OrderBy("Rank").All()
		if err != nil || len(r1) != 1 || r1[0].Object.Name != "a1" {
			t.Fatalf("child1 unexpected: len=%d err=%v", len(r1), err)
		}
		r2, err := child2.All()
		if err != nil || len(r2) != 2 || r2[0].Object.Name != "b2" {
			t.Fatalf("child2 unexpected: len=%d err=%v", len(r2), err)
		}
		rp, err := parent.All()
		if err != nil || len(rp) != 4 {
			t.Fatalf("parent mutated by children: len=%d err=%v", len(rp), err)
		}
	})
}
