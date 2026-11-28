//go:build test

package sqledger

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"
	"time"

	"github.com/Nigel2392/go-django/contrib/shop/core/ledger"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/stretchr/testify/require"
)

func TestClaimTimestampsAndDeadline(t *testing.T) {
	setupLedgerTest(t)
	ctx := t.Context()
	worker := &Ledger[int]{}
	task, err := worker.Start(ctx, 17)
	require.NoError(t, err)

	var started time.Time
	worker.Work = func(ctx context.Context, _ int, claim ledger.TaskState) error {
		require.Equal(t, task.ID(), claim.ID())
		started = claim.StartedAt()
		require.False(t, started.IsZero())
		require.Equal(t, started, claim.UpdatedAt())
		require.Equal(t, leaseDuration, claim.ExpiresAt().Sub(started))
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.True(t, claim.ExpiresAt().Equal(deadline))
		_, finished := claim.FinishedAt()
		require.False(t, finished)
		return nil
	}
	require.NoError(t, worker.RunInSchedule(ctx))

	state, err := worker.Progress(ctx, task.ID())
	require.NoError(t, err)
	require.WithinDuration(t, started, state.StartedAt(), time.Millisecond)
	finished, ok := state.FinishedAt()
	require.True(t, ok)
	require.True(t, finished.Equal(state.UpdatedAt()))
	require.False(t, finished.Before(state.StartedAt()))
}

func TestRetriedClaimPreservesOriginalStart(t *testing.T) {
	setupLedgerTest(t)
	ctx := t.Context()
	worker := &Ledger[int]{}
	task, err := worker.Start(ctx, 17)
	require.NoError(t, err)
	// Seed a previous attempt far enough in the past to distinguish the two claim times.
	firstStart := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	count, err := queries.
		GetQuerySet(&Lease{}).
		WithContext(ctx).
		Filter("id", drivers.UUID(task.ID())).
		BulkUpdate(
			expr.As("started", expr.V(firstStart)),
			expr.As("expiry", expr.V(firstStart.Add(retryDelay))),
			expr.As("tries", expr.V(1)),
		)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)

	worker.Work = func(_ context.Context, _ int, claim ledger.TaskState) error {
		require.True(t, firstStart.Equal(claim.StartedAt()))
		require.Equal(t, 2, claim.Tries())
		require.True(t, claim.UpdatedAt().After(firstStart))
		require.Equal(t, leaseDuration, claim.ExpiresAt().Sub(claim.UpdatedAt()))
		return nil
	}
	require.NoError(t, worker.RunInSchedule(ctx))
	state, err := worker.Progress(ctx, task.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.COMPLETED, state.Status())
	require.True(t, firstStart.Equal(state.StartedAt()))
}

func TestWorkerHonorsEarlierCallerDeadline(t *testing.T) {
	setupLedgerTest(t)
	ctx := t.Context()
	worker := &Ledger[int]{}
	task, err := worker.Start(ctx, 17)
	require.NoError(t, err)
	deadline := time.Now().Add(leaseDuration / 2)
	limited, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	worker.Work = func(ctx context.Context, _ int, claim ledger.TaskState) error {
		workDeadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.True(t, deadline.Equal(workDeadline))
		require.True(t, claim.ExpiresAt().After(workDeadline))
		return nil
	}
	require.NoError(t, worker.RunInSchedule(limited))
	state, err := worker.Progress(ctx, task.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.COMPLETED, state.Status())
}

func TestPastExpiryDoesNotReopenTerminalTasks(t *testing.T) {
	setupLedgerTest(t)
	ctx := t.Context()
	for _, status := range []ledger.Status{ledger.COMPLETED, ledger.EXPIRED} {
		t.Run(string(status), func(t *testing.T) {
			worker := &Ledger[string]{Queue: string(status)}
			task, err := worker.Start(ctx, "receipt")
			require.NoError(t, err)
			count, err := queries.
				GetQuerySet(&Lease{}).
				WithContext(ctx).
				Filter("id", drivers.UUID(task.ID())).
				BulkUpdate(
					expr.As("status", expr.V(status)),
					expr.As("tries", expr.V(1)),
					expr.As("expiry", expr.V(time.Now().UTC().Add(-time.Hour))),
				)
			require.NoError(t, err)
			require.EqualValues(t, 1, count)
			worker.Work = func(context.Context, string, ledger.TaskState) error {
				t.Fatal("worker reopened a terminal task")
				return nil
			}
			require.NoError(t, worker.RunInSchedule(ctx))
			state, err := worker.Progress(ctx, task.ID())
			require.NoError(t, err)
			require.Equal(t, status, state.Status())
			require.Equal(t, 1, state.Tries())
		})
	}
}

func TestEncodingFailureDoesNotEnqueue(t *testing.T) {
	setupLedgerTest(t)
	ctx := t.Context()
	queue := &Ledger[chan int]{Queue: "unencodable"}
	task, err := queue.Start(ctx, make(chan int))
	require.ErrorContains(t, err, "failed to encode task data")
	require.Nil(t, task)
	count, err := queries.GetQuerySet(&Lease{}).WithContext(ctx).Count()
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestWorkerUsesConfiguredJSONOptions(t *testing.T) {
	setupLedgerTest(t)
	ctx := t.Context()
	type orderItem struct {
		OrderID int
		ItemID  int
	}
	item := orderItem{OrderID: 10, ItemID: 21}
	producer := &Ledger[orderItem]{
		Queue:       "items",
		EncoderOpts: []jsontext.Options{json.StringifyNumbers(true)},
	}
	task, err := producer.Start(ctx, item)
	require.NoError(t, err)
	row, err := queries.
		GetQuerySet(&Lease{}).
		WithContext(ctx).
		Filter("id", drivers.UUID(task.ID())).
		Get()
	require.NoError(t, err)
	require.JSONEq(t, `{"OrderID":"10","ItemID":"21"}`, row.Object.data)

	worker := &Ledger[orderItem]{
		Queue:       producer.Queue,
		DecoderOpts: []jsontext.Options{json.StringifyNumbers(true)},
		Work: func(_ context.Context, decoded orderItem, _ ledger.TaskState) error {
			require.Equal(t, item, decoded)
			return nil
		},
	}
	require.NoError(t, worker.RunInSchedule(ctx))
	state, err := producer.Progress(ctx, task.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.COMPLETED, state.Status())
}
