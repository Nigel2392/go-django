//go:build test

package sqledger

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Nigel2392/go-django/contrib/shop/core/ledger"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/stretchr/testify/require"
)

func TestScheduledWorkersShareQueue(t *testing.T) {
	if testdb.ENGINE == "mysql_local" {
		t.Skip("go-mysql-server in-memory engine lacks concurrent UPDATE row lock isolation")
	}
	setupLedgerTest(t)
	ctx := t.Context()
	other := &Ledger[string]{Queue: "receipts"}
	receipt, err := other.Start(ctx, "receipt")
	require.NoError(t, err)

	producer := &Ledger[string]{Queue: "orders"}
	order, err := producer.Start(ctx, "order")
	require.NoError(t, err)
	abandoned, err := producer.Start(ctx, "abandoned")
	require.NoError(t, err)
	_, err = queries.
		GetQuerySet(&Lease{}).
		WithContext(ctx).
		Filter("id", drivers.UUID(abandoned.ID())).
		BulkUpdate(
			expr.As("status", expr.V(ledger.RUNNING)),
			expr.As("tries", expr.V(1)),
			expr.As("expiry", expr.V(time.Now().UTC().Add(-time.Minute))),
		)
	require.NoError(t, err)

	var calls, recoveries atomic.Int32
	work := func(ctx context.Context, payload string, task ledger.TaskState) error {
		if !queries.IsTransactionContext(ctx) {
			return errors.New("supplier callback requires a transaction")
		}
		switch payload {
		case "order":
			calls.Add(1)
			if task.Tries() == 1 {
				return errors.New("supplier unavailable")
			}
		case "abandoned":
			recoveries.Add(1)
		}
		return nil
	}

	runCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{}, 2)
	for range 2 {
		go func() {
			worker := &Ledger[string]{Queue: "orders", Work: work}
			ledger.RunLedger(worker, runCtx, 20*time.Millisecond, func(err error) { t.Log(err) })
			stopped <- struct{}{}
		}()
	}
	t.Cleanup(func() {
		cancel()
		for range 2 {
			select {
			case <-stopped:
			case <-time.After(5 * time.Second):
				t.Fatal("scheduler did not stop after cancellation")
			}
		}
	})

	require.Eventually(t, func() bool {
		state, err := producer.Progress(ctx, order.ID())
		if err != nil {
			return false
		}
		code, _ := state.Failure()
		return code != "" && state.Tries() == 1 && state.ExpiresAt().After(time.Now())
	}, 5*time.Second, 10*time.Millisecond)

	// Make the scheduled retry due while both workers are polling.
	expireLease(t, order)
	require.Eventually(t, func() bool {
		retry, err := producer.Progress(ctx, order.ID())
		if err != nil || retry.Status() != ledger.COMPLETED || retry.Tries() != 2 {
			return false
		}
		recovered, err := producer.Progress(ctx, abandoned.ID())
		return err == nil && recovered.Status() == ledger.COMPLETED && recovered.Tries() == 2
	}, 5*time.Second, 10*time.Millisecond)
	require.EqualValues(t, 2, calls.Load())
	require.EqualValues(t, 1, recoveries.Load())

	state, err := other.Progress(ctx, receipt.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.PENDING, state.Status())
}

func expireLease(t *testing.T, task ledger.Task) {
	t.Helper()
	count, err := queries.
		GetQuerySet(&Lease{}).
		WithContext(t.Context()).
		Filter("id", drivers.UUID(task.ID())).
		BulkUpdate(expr.As("expiry", expr.V(time.Now().UTC().Add(-time.Minute))))
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}

func TestReplacedWorkerCannotCommit(t *testing.T) {
	setupLedgerTest(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	// A separate row records the supplier's database write inside each callback.
	receipts := &Ledger[string]{Queue: "receipts"}
	receipt, err := receipts.Start(ctx, "receipt")
	require.NoError(t, err)
	writeReceipt := func(ctx context.Context, value string) error {
		_, err := queries.
			GetQuerySet(&Lease{}).
			WithContext(ctx).
			Filter("id", drivers.UUID(receipt.ID())).
			BulkUpdate(expr.As("data", expr.V(value)))
		return err
	}

	claimed := make(chan struct{})
	release := make(chan struct{})
	oldWrite := make(chan error, 1)
	first := &Ledger[string]{Queue: "orders"}
	first.Work = func(ctx context.Context, _ string, _ ledger.TaskState) error {
		close(claimed)
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		err := writeReceipt(ctx, "old worker")
		oldWrite <- err
		return err
	}
	order, err := first.Start(ctx, "order")
	require.NoError(t, err)
	finished := make(chan error, 1)
	go func() { finished <- first.RunInSchedule(ctx) }()
	select {
	case <-claimed:
	case <-ctx.Done():
		t.Fatal("first worker did not claim the order")
	}

	second := &Ledger[string]{Queue: "orders"}
	second.Work = func(ctx context.Context, _ string, _ ledger.TaskState) error {
		return writeReceipt(ctx, "new worker")
	}
	expireLease(t, order)
	require.NoError(t, second.RunInSchedule(ctx))
	close(release)
	select {
	case err := <-finished:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("first worker did not return")
	}
	select {
	case err := <-oldWrite:
		require.NoError(t, err)
	default:
		t.Fatal("first worker did not write inside its transaction")
	}

	row, err := queries.
		GetQuerySet(&Lease{}).
		WithContext(ctx).
		Filter("id", drivers.UUID(receipt.ID())).
		Get()
	require.NoError(t, err)
	require.Equal(t, "new worker", row.Object.data)
	state, err := second.Progress(ctx, order.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.COMPLETED, state.Status())
	require.Equal(t, 2, state.Tries())
}

func TestCanceledWorkerReleasesWorkForTakeover(t *testing.T) {
	setupLedgerTest(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	runCtx, stop := context.WithCancel(ctx)
	defer stop()

	claimed := make(chan struct{})
	first := &Ledger[string]{Queue: "orders"}
	first.Work = func(ctx context.Context, _ string, _ ledger.TaskState) error {
		close(claimed)
		<-ctx.Done()
		return ctx.Err()
	}
	order, err := first.Start(ctx, "order")
	require.NoError(t, err)
	done := make(chan struct{})
	go func() {
		ledger.RunLedger(first, runCtx, time.Hour, func(err error) { t.Log(err) })
		close(done)
	}()
	select {
	case <-claimed:
	case <-ctx.Done():
		t.Fatal("first worker did not claim the order immediately")
	}
	stop()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("scheduler did not stop during the callback")
	}

	second := &Ledger[string]{Queue: "orders"}
	second.Work = func(context.Context, string, ledger.TaskState) error { return nil }
	state, err := second.Progress(ctx, order.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.RUNNING, state.Status())
	require.Equal(t, 1, state.Tries())

	expireLease(t, order)
	require.NoError(t, second.RunInSchedule(ctx))
	state, err = second.Progress(ctx, order.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.COMPLETED, state.Status())
	require.Equal(t, 2, state.Tries())
}

func TestConcurrentWorkersDrainBacklog(t *testing.T) {
	if testdb.ENGINE == "mysql_local" {
		t.Skip("go-mysql-server in-memory engine lacks concurrent UPDATE row lock isolation")
	}
	setupLedgerTest(t)
	ctx := t.Context()
	producer := &Ledger[int]{Queue: "orders"}
	taskIDs := make([]ledger.Task, 24)
	for i := range taskIDs {
		task, err := producer.Start(ctx, i)
		require.NoError(t, err)
		taskIDs[i] = task
	}

	var calls [24]atomic.Int32
	runCtx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			worker := &Ledger[int]{
				Queue: producer.Queue,
				Work: func(_ context.Context, item int, _ ledger.TaskState) error {
					calls[item].Add(1)
					return nil
				},
			}
			ledger.RunLedger(worker, runCtx, 5*time.Millisecond, func(err error) { t.Log(err) })
		})
	}
	defer func() {
		cancel()
		workers.Wait()
	}()

	completed := queries.
		GetQuerySet(&Lease{}).
		WithContext(ctx).
		Filter("queue", producer.Queue).
		Filter("status", ledger.COMPLETED)
	require.Eventually(t, func() bool {
		rows, err := completed.Count()
		return err == nil && rows == int64(len(taskIDs))
	}, 5*time.Second, 10*time.Millisecond)

	for i, task := range taskIDs {
		state, err := producer.Progress(ctx, task.ID())
		require.NoError(t, err)
		require.Equal(t, ledger.COMPLETED, state.Status())
		require.Equal(t, 1, state.Tries())
		require.EqualValues(t, 1, calls[i].Load())
	}
}
