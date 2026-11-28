//go:build test

package sqledger

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/Nigel2392/go-django/contrib/shop/core/ledger"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/stretchr/testify/require"
)

func TestCallbackFailuresExhaustRetries(t *testing.T) {
	for _, failure := range []string{"error", "panic"} {
		t.Run(failure, func(t *testing.T) {
			setupLedgerTest(t)
			ctx := t.Context()
			calls := 0
			worker := Ledger[string]{
				Queue: "fulfillment",
				Work: func(_ context.Context, _ string, claim ledger.TaskState) error {
					calls++
					require.Equal(t, calls, claim.Tries())
					require.Equal(t, ledger.RUNNING, claim.Status())
					if failure == "panic" {
						panic("supplier unavailable")
					}
					return errors.New("supplier unavailable")
				},
			}
			task, err := worker.Start(ctx, "item")
			require.NoError(t, err)

			for attempt := 1; attempt <= maxTries; attempt++ {
				require.NoError(t, worker.RunInSchedule(ctx))
				state, err := worker.Progress(ctx, task.ID())
				require.NoError(t, err)
				require.Equal(t, attempt, state.Tries())
				code, message := state.Failure()
				require.Equal(t, "work_failed", code)
				require.Contains(t, message, "supplier unavailable")
				_, finished := state.FinishedAt()

				if attempt == maxTries {
					require.Equal(t, ledger.FAILED, state.Status())
					require.True(t, finished)
					break
				}
				require.Equal(t, ledger.PENDING, state.Status())
				require.False(t, finished)
				require.Equal(t, retryDelay, state.ExpiresAt().Sub(state.UpdatedAt()))
				require.NoError(t, worker.RunInSchedule(ctx))
				require.Equal(t, attempt, calls, "retried before the scheduled time")
				expireLease(t, task)
			}

			expireLease(t, task)
			require.NoError(t, worker.RunInSchedule(ctx))
			require.Equal(t, maxTries, calls, "terminal tasks must stay terminal")
		})
	}
}

func TestRetryCommitsCallbackWritesOnlyOnSuccess(t *testing.T) {
	setupLedgerTest(t)
	ctx := t.Context()
	receiptID := drivers.UUID(uuid.NewV7())
	worker := Ledger[string]{
		Queue: "fulfillment",
		Work: func(ctx context.Context, item string, claim ledger.TaskState) error {
			require.True(t, queries.IsTransactionContext(ctx))
			_, err := queries.
				GetQuerySet(&Lease{}).
				WithContext(ctx).
				Create(&Lease{id: receiptID, queue: "receipts", status: ledger.PENDING, data: item})
			if err != nil {
				return err
			}
			if claim.Tries() == 1 {
				return errors.New("supplier unavailable")
			}
			return nil
		},
	}
	task, err := worker.Start(ctx, "item")
	require.NoError(t, err)
	require.NoError(t, worker.RunInSchedule(ctx))

	receipts := queries.
		GetQuerySet(&Lease{}).
		WithContext(ctx).
		Filter("id", receiptID)
	count, err := receipts.Count()
	require.NoError(t, err)
	require.Zero(t, count, "the failed callback's write escaped rollback")
	state, err := worker.Progress(ctx, task.ID())
	require.NoError(t, err)
	code, message := state.Failure()
	require.Equal(t, "work_failed", code)
	require.Contains(t, message, "supplier unavailable")

	expireLease(t, task)
	require.NoError(t, worker.RunInSchedule(ctx))
	row, err := receipts.Get()
	require.NoError(t, err)
	require.Equal(t, "item", row.Object.data)
	state, err = worker.Progress(ctx, task.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.COMPLETED, state.Status())
	require.Equal(t, 2, state.Tries())
	code, message = state.Failure()
	require.Empty(t, code)
	require.Empty(t, message)
	_, finished := state.FinishedAt()
	require.True(t, finished)
}

func TestMalformedPayloadExhaustsRetriesWithoutCallingWorker(t *testing.T) {
	setupLedgerTest(t)
	ctx := t.Context()
	worker := Ledger[int]{
		Queue: "malformed",
		Work: func(context.Context, int, ledger.TaskState) error {
			t.Fatal("callback received an undecodable payload")
			return nil
		},
	}
	task, err := queries.
		GetQuerySet(&Lease{}).
		WithContext(ctx).
		Create(&Lease{id: drivers.UUID(uuid.NewV7()), queue: worker.Queue, status: ledger.PENDING, data: "{"})
	require.NoError(t, err)

	for attempt := 1; attempt <= maxTries; attempt++ {
		if attempt > 1 {
			expireLease(t, task)
		}
		require.NoError(t, worker.RunInSchedule(ctx))
	}

	state, err := worker.Progress(ctx, task.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.FAILED, state.Status())
	require.Equal(t, maxTries, state.Tries())
	_, message := state.Failure()
	require.Contains(t, message, "failed to decode")
}
