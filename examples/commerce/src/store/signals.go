package store

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/Nigel2392/go-django/contrib/shop/core/shared/signals"
	"github.com/Nigel2392/go-django/contrib/shop/core/util/paystate"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/shopspring/decimal"
)

var (
	signalsOnce     sync.Once
	completedMu     sync.RWMutex
	completedEmails = make(map[drivers.ULID]string)
)

func CompletedRecipient(orderID drivers.ULID) string {
	completedMu.RLock()
	defer completedMu.RUnlock()
	return completedEmails[orderID]
}

func registerSignals() error {
	var regErr error
	signalsOnce.Do(func() {
		ctx := context.Background()
		if _, err := payments.Signals.Start.Listen(ctx, func(ctx context.Context, _ signals.Signal[payments.PaymentStartedSignal], ev payments.PaymentStartedSignal) error {
			return onPaymentSettled(ctx, ev.Payment, ev.Request)
		}); err != nil {
			regErr = err
			return
		}
		if _, err := payments.Signals.Update.Listen(ctx, func(ctx context.Context, _ signals.Signal[payments.PaymentUpdatedSignal], ev payments.PaymentUpdatedSignal) error {
			return onPaymentSettled(ctx, ev.Payment, ev.Request)
		}); err != nil {
			regErr = err
			return
		}
		_, regErr = orders.Signals.Completed.Listen(ctx, func(_ context.Context, _ signals.Signal[orders.OrderCompletedSignal], ev orders.OrderCompletedSignal) error {
			if ev.Order != nil && ev.Order.Customer != nil && ev.Order.Customer.Email != nil {
				completedMu.Lock()
				completedEmails[ev.Order.ID] = ev.Order.Customer.Email.Address
				completedMu.Unlock()
			}
			return nil
		})
	})
	return regErr
}

// onPaymentSettled runs Sift-style fraud evaluation once a payment is PAID or IsFreeCheckout():
//   - Reject ("fraud@..."): calls orders.Reject (releases coupons, strictly NEVER auto-refunds!)
//   - Hold   ("review@...", HighValue item, or total >= 75): leaves OrderStatePending for Support
//   - Accept (trusted): calls orders.Accept + orders.EnqueueOrderItems
func onPaymentSettled(ctx context.Context, payment *payments.Payment, req *http.Request) error {
	if payment == nil || (payment.State != paystate.STATUS_PAID && !payment.IsFreeCheckout()) {
		return nil
	}
	stub, ok := payment.Order.(*orders.Order)
	if !ok || stub == nil || stub.ID.IsZero() {
		return fmt.Errorf("payment %s has no order", payment.ID)
	}

	row, err := orders.Query().WithContext(ctx).Select("*", "Customer.*").Filter("ID", stub.ID).Get()
	if err != nil {
		return err
	}
	order := row.Object
	if order.Completed || order.State != orders.OrderStatePending {
		return nil
	}

	lines, err := queries.GetQuerySet(&orders.OrderItem{}).WithContext(ctx).Filter("Order", order.ID).All()
	if err != nil {
		return err
	}

	var email string
	if order.Customer != nil && order.Customer.Email != nil {
		email = strings.ToLower(strings.TrimSpace(order.Customer.Email.Address))
	}

	if strings.HasPrefix(email, "fraud@") {
		_, err := orders.Reject(ctx, order.ID, req)
		return err
	}
	if strings.HasPrefix(email, "review@") || payment.Amount.GreaterThanOrEqual(decimal.NewFromInt(75)) {
		return nil // Stay in orders.OrderStatePending until Support accepts or rejects.
	}
	for _, line := range lines {
		if dp, ok := line.Object.Product.Data.Specific.(*DigitalProduct); ok && dp != nil && dp.HighValue {
			return nil
		}
	}

	if _, _, err := orders.Accept(ctx, order.ID, req); err != nil {
		return err
	}
	if _, err := orders.EnqueueOrderItems(ctx, order.ID); err != nil {
		return err
	}
	NudgeFulfillmentWorker()
	return nil
}
