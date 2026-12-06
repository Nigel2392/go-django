package orders

import (
	"context"
	"uuid"

	"github.com/Nigel2392/go-django/contrib/shop/core/ledger"
	"github.com/Nigel2392/go-django/contrib/shop/core/ledger/sqledger"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/signals"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
)

// OrderCreatedSignal is sent within the order transaction by CreateOrder.
type OrderCreatedSignal struct {
	signals.BaseSignal
	Order *Order
	Lines []*OrderItem
}

type OrderUpdatedSignal struct {
	signals.BaseSignal
	Order *Order
	Lines []*OrderItem
}

type OrderAcceptedSignal struct {
	signals.BaseSignal
	Order *Order
	Lines []*OrderItem
}

type OrderRejectedSignal struct {
	signals.BaseSignal
	Order *Order
	Lines []*OrderItem
}

type OrderProcessedSignal struct {
	signals.BaseSignal
	Order *Order
}

type OrderCompletedSignal struct {
	signals.BaseSignal
	Order *Order
}

type orderSignalManager struct {
	Created   signals.Signal[OrderCreatedSignal]
	Updated   signals.Signal[OrderUpdatedSignal]
	Accepted  signals.Signal[OrderAcceptedSignal]
	Rejected  signals.Signal[OrderRejectedSignal]
	Processed signals.Signal[OrderProcessedSignal]
	Completed signals.Signal[OrderCompletedSignal]
}

var Signals = orderSignalManager{
	Created:   signals.Pool.Get[OrderCreatedSignal]("shop.orders.Order.Created"),
	Updated:   signals.Pool.Get[OrderUpdatedSignal]("shop.orders.Order.Updated"),
	Accepted:  signals.Pool.Get[OrderAcceptedSignal]("shop.orders.Order.Accepted"),
	Rejected:  signals.Pool.Get[OrderRejectedSignal]("shop.orders.Order.Rejected"),
	Processed: signals.Pool.Get[OrderProcessedSignal]("shop.orders.Order.Processed"),
	Completed: signals.Pool.Get[OrderCompletedSignal]("shop.orders.Order.Completed"),
}

var Ledger = ledger.Ledgers.Add(func(uuid.UUID, context.Context) (ledger.Ledger[*OrderItem], error) {
	return &sqledger.Ledger[*OrderItem]{
		Work: completeOrderItem,
	}, nil
})

func completeOrderItem(ctx context.Context, item *OrderItem, _ ledger.TaskState) error {
	if item == nil {
		return ErrOrderItemRequired
	}
	if item.Supplier != "" {
		if _, ok := RetrieveSupplier(item.Supplier); !ok {
			return errors.Wrapf(ErrSupplierNotFound, "supplier %q is not found", item.Supplier)
		}
	}
	_, err := fulfillOrderItem(ctx, item.ID, item.Supplier)
	return err
}
