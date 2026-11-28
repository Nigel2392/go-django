//go:build test

package sqledger

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Nigel2392/go-django/contrib/shop/core/ledger"
	"github.com/Nigel2392/go-django/djester/quest"
	queries "github.com/Nigel2392/go-django/queries/src"
	django "github.com/Nigel2392/go-django/src"
	"github.com/stretchr/testify/require"
)

func TestLedgerProcessFailover(t *testing.T) {
	const (
		databaseEnv = "SQLEDGER_TEST_DATABASE"
		readyEnv    = "SQLEDGER_TEST_READY_FILE"
	)

	if path := os.Getenv(databaseEnv); path != "" {
		db := openLedgerTestDB(t, path)
		django.App(django.Configure(map[string]any{django.APPVAR_DATABASE: db}))
		quest.Table(t, &Lease{})

		receipts := &Ledger[string]{Queue: "receipts"}
		worker := &Ledger[string]{
			Queue: "orders",
			Work: func(ctx context.Context, item string, _ ledger.TaskState) error {
				if _, err := receipts.Start(ctx, item); err != nil {
					return err
				}
				if ready := os.Getenv(readyEnv); ready != "" {
					// Tell the parent that the receipt exists inside the open transaction.
					if err := os.WriteFile(ready, nil, 0600); err != nil {
						return err
					}
					<-ctx.Done()
					return ctx.Err()
				}
				return nil
			},
		}
		require.NoError(t, worker.RunInSchedule(t.Context()))
		return
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "ledger.db")
	db := openLedgerTestDB(t, path)
	django.App(django.Configure(map[string]any{django.APPVAR_DATABASE: db}))
	tables := quest.Table(t, &Lease{})
	tables.Create()
	t.Cleanup(tables.Drop)

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	orders := &Ledger[string]{Queue: "orders"}
	task, err := orders.Start(ctx, "voucher")
	require.NoError(t, err)

	executable, err := os.Executable()
	require.NoError(t, err)
	newWorker := func(ready string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, executable, "-test.run=^TestLedgerProcessFailover$")
		cmd.Env = append(os.Environ(), databaseEnv+"="+path, readyEnv+"="+ready)
		return cmd
	}

	ready := filepath.Join(dir, "receipt-staged")
	holder := newWorker(ready)
	var holderOutput bytes.Buffer
	holder.Stdout = &holderOutput
	holder.Stderr = &holderOutput
	require.NoError(t, holder.Start())
	defer func() {
		if holder.ProcessState == nil {
			_ = holder.Process.Kill()
			_ = holder.Wait()
		}
		if t.Failed() {
			t.Logf("first worker output: %s", holderOutput.String())
		}
	}()

	require.Eventually(t, func() bool {
		_, err := os.Stat(ready)
		return err == nil
	}, 8*time.Second, 10*time.Millisecond)

	// The second process cannot take a live lease or see its uncommitted receipt.
	output, err := newWorker("").CombinedOutput()
	require.NoError(t, err, "%s", output)
	state, err := orders.Progress(ctx, task.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.RUNNING, state.Status())
	require.Equal(t, 1, state.Tries())
	receipts := queries.GetQuerySet(&Lease{}).WithContext(ctx).Filter("queue", "receipts")
	count, err := receipts.Count()
	require.NoError(t, err)
	require.Zero(t, count)

	// Kill the process without cleanup and make its persisted lease due.
	require.NoError(t, holder.Process.Kill())
	require.Error(t, holder.Wait())
	count, err = receipts.Count()
	require.NoError(t, err)
	require.Zero(t, count, "a crashed worker's receipt must roll back")

	expireLease(t, task)
	output, err = newWorker("").CombinedOutput()
	require.NoError(t, err, "%s", output)
	state, err = orders.Progress(ctx, task.ID())
	require.NoError(t, err)
	require.Equal(t, ledger.COMPLETED, state.Status())
	require.Equal(t, 2, state.Tries())
	receipt, err := receipts.Get()
	require.NoError(t, err)
	require.JSONEq(t, `"voucher"`, receipt.Object.data)
}
