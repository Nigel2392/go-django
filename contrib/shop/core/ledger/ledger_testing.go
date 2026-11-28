//go:build test
// +build test

package ledger

import (
	"context"
	"time"
)

type SchedulableLedger[T any] interface {
	Ledger[T]
	RunInSchedule(ctx context.Context) error
}

// Run polls immediately and then once per interval until ctx is canceled.
// Each call to DoWork finishes before this worker polls again.
func RunLedger[T any](ledger SchedulableLedger[T], ctx context.Context, interval time.Duration, onError func(error)) {
	if interval <= 0 {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for ctx.Err() == nil {
		if err := ledger.RunInSchedule(ctx); err != nil && ctx.Err() == nil && onError != nil {
			onError(err)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
