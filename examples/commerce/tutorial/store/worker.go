package store

import (
	"context"
	"time"

	"github.com/Nigel2392/go-django/contrib/shop/core/ledger"
	"github.com/Nigel2392/go-django/contrib/shop/core/ledger/sqledger"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/logger"
)

var workerNudge = make(chan struct{}, 1)

func NudgeFulfillmentWorker() {
	select {
	case workerNudge <- struct{}{}:
	default:
	}
}

// NewFulfillmentWorker wraps orders.Ledger so each fulfilled OrderItem also calls orders.TryComplete
// inside the same sqledger transaction.
func NewFulfillmentWorker(ctx context.Context) (*sqledger.Ledger[*orders.OrderItem], error) {
	registered, err := ledger.Ledgers.Get[*orders.OrderItem](ctx, orders.Ledger)
	if err != nil {
		return nil, err
	}
	sqlLedger := registered.(*sqledger.Ledger[*orders.OrderItem])
	baseWork := sqlLedger.Work
	sqlLedger.Work = func(workCtx context.Context, item *orders.OrderItem, state ledger.TaskState) error {
		if err := baseWork(workCtx, item, state); err != nil {
			return err
		}
		row, err := queries.GetQuerySet(&orders.OrderItem{}).WithContext(workCtx).
			Select("ID", "Order").Filter("ID", item.ID).Get()
		if err != nil || row.Object.Order == nil {
			return err
		}
		_, err = orders.TryComplete(workCtx, row.Object.Order.ID)
		return err
	}
	return sqlLedger, nil
}

// DrainFulfillmentQueue processes all due tasks currently queued in orders.Ledger.
func DrainFulfillmentQueue(ctx context.Context) error {
	worker, err := NewFulfillmentWorker(ctx)
	if err != nil {
		return err
	}
	for range 32 {
		now := time.Now().UTC()
		due, err := queries.GetQuerySet(&sqledger.Lease{}).WithContext(ctx).
			Filter("queue", worker.Queue).
			Filter(expr.Or[expr.Expression](
				expr.And(expr.Q("status", ledger.PENDING), expr.Q("tries", 0)),
				expr.And(expr.Q("status__in", []ledger.Status{ledger.RUNNING, ledger.PENDING}), expr.Q("expiry__lte", now)),
			)).Count()
		if err != nil || due == 0 {
			return err
		}
		if err := worker.RunInSchedule(ctx); err != nil {
			return err
		}
	}
	return nil
}

// StartFulfillmentWorker polls orders.Ledger in the background until ctx is canceled.
func StartFulfillmentWorker(ctx context.Context, interval time.Duration) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if err := DrainFulfillmentQueue(ctx); err != nil && ctx.Err() == nil {
				logger.Warnf(ctx,

					"fulfillment worker: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-workerNudge:
			case <-ticker.C:
			}
		}
	}()
}
