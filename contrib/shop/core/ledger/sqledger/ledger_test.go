//go:build test

package sqledger

import (
	"context"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"github.com/Nigel2392/go-django/contrib/shop/core/ledger"
	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	django "github.com/Nigel2392/go-django/src"
	"github.com/stretchr/testify/require"
)

func setupLedgerTest(t *testing.T) *quest.DBTables[*testing.T] {
	t.Helper()
	var db drivers.Database
	if testdb.ENGINE == "sqlite3" {
		// Independent connections share the file and can read while a worker writes.
		db = openLedgerTestDB(t, filepath.Join(t.TempDir(), "ledger.db"))
	} else {
		_, db = testdb.Open()
	}
	django.App(django.Configure(map[string]any{django.APPVAR_DATABASE: db}))
	tables := quest.Table(t, &Lease{})
	tables.Create()
	t.Cleanup(tables.Drop)
	return tables
}

func openLedgerTestDB(t *testing.T, path string) drivers.Database {
	t.Helper()
	db, err := drivers.Open(t.Context(), "sqlite3", path+"?_journal_mode=WAL&_busy_timeout=5000")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db
}

func TestEnqueueSharesCallerTransaction(t *testing.T) {
	setupLedgerTest(t)
	ctx := t.Context()
	queue := &Ledger[string]{}
	txCtx, tx, err := queries.StartTransaction(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)

	task, err := queue.Start(txCtx, "gift card")
	require.NoError(t, err)
	state, err := queue.Progress(txCtx, task.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.PENDING, state.Status())
	require.Zero(t, state.Tries())

	_, err = queue.Progress(ctx, task.ID())
	require.ErrorIs(t, err, errors.NoRows)
	require.NoError(t, tx.Rollback(ctx))
	_, err = queue.Progress(ctx, task.ID())
	require.ErrorIs(t, err, errors.NoRows)
}

func TestProgressIsScopedToQueue(t *testing.T) {
	setupLedgerTest(t)
	ctx := t.Context()
	queue := &Ledger[string]{Queue: "receipts"}
	task, err := queue.Start(ctx, "receipt")
	require.NoError(t, err)

	other := &Ledger[string]{Queue: "vouchers"}
	_, err = other.Progress(ctx, task.ID())
	require.ErrorIs(t, err, errors.NoRows)
	_, err = queue.Progress(ctx, uuid.NewV7())
	require.ErrorIs(t, err, errors.NoRows)
}

func TestWorkerRequiresWritableContextAndCallback(t *testing.T) {
	setupLedgerTest(t)
	ctx := t.Context()
	queue := &Ledger[int]{}
	task, err := queue.Start(ctx, 7)
	require.NoError(t, err)
	require.Error(t, queue.RunInSchedule(ctx))

	queue.Work = func(context.Context, int, ledger.TaskState) error {
		t.Fatal("an invalid worker must not claim the task")
		return nil
	}
	require.Error(t, queue.RunInSchedule(queries.CommitContext(ctx, false)))
	txCtx, tx, err := queries.StartTransaction(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	require.Error(t, queue.RunInSchedule(txCtx))
	state, err := queue.Progress(ctx, task.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.PENDING, state.Status())
	require.Zero(t, state.Tries())
}

func TestCanceledRunLeavesPendingWork(t *testing.T) {
	setupLedgerTest(t)
	ctx := t.Context()
	queue := &Ledger[int]{Work: func(context.Context, int, ledger.TaskState) error {
		t.Fatal("canceled scheduler called Work")
		return nil
	}}
	task, err := queue.Start(ctx, 1)
	require.NoError(t, err)

	stopped, cancel := context.WithCancel(ctx)
	cancel()
	ledger.RunLedger(queue, stopped, time.Hour, nil)
	state, err := queue.Progress(ctx, task.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.PENDING, state.Status())
	require.Zero(t, state.Tries())
}

func TestRunResumesAfterDatabaseError(t *testing.T) {
	tables := setupLedgerTest(t)
	tables.Drop()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	failures := make(chan error, 1)
	stopped := make(chan struct{})
	queue := &Ledger[int]{Work: func(context.Context, int, ledger.TaskState) error { return nil }}
	go func() {
		defer close(stopped)
		ledger.RunLedger(queue, ctx, 10*time.Millisecond, func(err error) {
			select {
			case failures <- err:
			default:
			}
		})
	}()
	t.Cleanup(func() {
		cancel()
		<-stopped
	})

	select {
	case err := <-failures:
		require.ErrorContains(t, err, "find available ledger task")
	case <-ctx.Done():
		t.Fatal("scheduler never reported the database error")
	}

	tables.Create()
	task, err := queue.Start(ctx, 1)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		state, err := queue.Progress(ctx, task.ID())
		return err == nil && state.Status() == ledger.COMPLETED && state.Tries() == 1
	}, 3*time.Second, 10*time.Millisecond)
}

func TestRetryDelayDoesNotBlockLaterTasks(t *testing.T) {
	setupLedgerTest(t)
	ctx := t.Context()
	var calls []string
	queue := &Ledger[string]{
		Work: func(_ context.Context, item string, state ledger.TaskState) error {
			calls = append(calls, item)
			if item == "first" && state.Tries() == 1 {
				return errors.ValueError.Wrap("supplier unavailable")
			}
			return nil
		},
	}

	first, err := queue.Start(ctx, "first")
	require.NoError(t, err)
	require.NoError(t, queue.RunInSchedule(ctx))
	second, err := queue.Start(ctx, "second")
	require.NoError(t, err)

	require.NoError(t, queue.RunInSchedule(ctx))
	require.Equal(t, []string{"first", "second"}, calls)
	state, err := queue.Progress(ctx, second.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.COMPLETED, state.Status())
	require.Equal(t, 1, state.Tries())

	expireLease(t, first)
	require.NoError(t, queue.RunInSchedule(ctx))
	require.Equal(t, []string{"first", "second", "first"}, calls)
	state, err = queue.Progress(ctx, first.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.COMPLETED, state.Status())
	require.Equal(t, 2, state.Tries())
}

func TestExpiredWorkerCannotCommitBeforeTakeover(t *testing.T) {
	setupLedgerTest(t)
	ctx := t.Context()
	receipts := &Ledger[string]{Queue: "receipts"}
	receipt, err := receipts.Start(ctx, "original")
	require.NoError(t, err)

	queue := &Ledger[string]{Queue: "orders"}
	task, err := queue.Start(ctx, "order")
	require.NoError(t, err)
	queue.Work = func(workCtx context.Context, _ string, _ ledger.TaskState) error {
		expireLease(t, task)
		rows, err := queries.
			GetQuerySet(&Lease{}).
			WithContext(workCtx).
			Filter("id", drivers.UUID(receipt.ID())).
			BulkUpdate(expr.As("data", expr.V(`"late receipt"`)))
		require.NoError(t, err)
		require.EqualValues(t, 1, rows)
		return nil
	}
	require.NoError(t, queue.RunInSchedule(ctx))

	row, err := queries.GetQuerySet(&Lease{}).WithContext(ctx).Filter("id", drivers.UUID(receipt.ID())).Get()
	require.NoError(t, err)
	require.JSONEq(t, `"original"`, row.Object.data)
	state, err := queue.Progress(ctx, task.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.RUNNING, state.Status())
	require.Equal(t, 1, state.Tries())
	require.True(t, state.ExpiresAt().Before(time.Now()))
	_, finished := state.FinishedAt()
	require.False(t, finished)
}
