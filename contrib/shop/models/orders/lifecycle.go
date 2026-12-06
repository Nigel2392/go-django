package orders

import (
	"context"
	stderrors "errors"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/shop/core/ledger"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/signals"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	dberrors "github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
)

func firstOrderRequest(ctx context.Context, req []*http.Request) *http.Request {
	if len(req) > 0 && req[0] != nil {
		return req[0].WithContext(ctx)
	}
	return nil
}

func lockAndLoadOrder(ctx context.Context, orderID drivers.ULID) (*Order, error) {
	orderQuery := Query().WithContext(ctx).Filter("ID", orderID)
	if _, err := orderQuery.BulkUpdate(expr.As("Completed", expr.Field("Completed"))); err != nil {
		return nil, err
	}
	row, err := orderQuery.Select("*", "Customer.*").Get()
	if err != nil {
		return nil, err
	}
	return row.Object, nil
}

func loadOrderLines(ctx context.Context, orderID drivers.ULID) ([]*OrderItem, error) {
	rows, err := queries.
		GetQuerySet(&OrderItem{}).
		WithContext(ctx).
		Filter(expr.Q("Order", orderID)).
		OrderBy("ID").
		All()
	if err != nil {
		return nil, err
	}
	lines := make([]*OrderItem, len(rows))
	for i, row := range rows {
		lines[i] = row.Object
	}
	return lines, nil
}

// Accept transitions a non-rejected order to OrderStateAccepted and emits Signals.Accepted.
// Calling Accept on an already-accepted order is an idempotent no-op.
func Accept(ctx context.Context, orderID drivers.ULID, req ...*http.Request) (*Order, []*OrderItem, error) {
	if orderID.IsZero() {
		return nil, nil, ErrOrderRequired
	}
	if !queries.IsCommitContext(ctx) {
		return nil, nil, stderrors.New("order acceptance requires a writable commit context")
	}

	ctx, tx, err := queries.StartTransaction(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback(ctx)

	order, err := lockAndLoadOrder(ctx, orderID)
	if err != nil {
		return nil, nil, err
	}
	if order.State == OrderStateRejected {
		return nil, nil, ErrOrderRejected
	}

	lines, err := loadOrderLines(ctx, order.ID)
	if err != nil {
		return nil, nil, err
	}
	if order.State == OrderStateAccepted {
		return order, lines, tx.Commit(ctx)
	}

	order.State = OrderStateAccepted
	if _, err := Query().WithContext(ctx).Filter("ID", order.ID).Select("State").Update(order); err != nil {
		return nil, nil, err
	}

	if err := Signals.Accepted.Send(ctx, OrderAcceptedSignal{
		Request: firstOrderRequest(ctx, req),
		Order:   order,
		Lines:   lines,
	}); err != nil {
		return nil, nil, err
	}

	return order, lines, tx.Commit(ctx)
}

// Reject transitions an uncompleted order to OrderStateRejected, releases pending coupon
// reservations via ReconcileCouponRedemptions, and emits Signals.Rejected.
// Reject never initiates a PSP refund or cancellation; payment refunds remain strictly manual.
func Reject(ctx context.Context, orderID drivers.ULID, req ...*http.Request) (*Order, error) {
	if orderID.IsZero() {
		return nil, ErrOrderRequired
	}
	if !queries.IsCommitContext(ctx) {
		return nil, stderrors.New("order rejection requires a writable commit context")
	}

	ctx, tx, err := queries.StartTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	order, err := lockAndLoadOrder(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if order.Completed {
		return nil, ErrOrderAlreadyCompleted
	}
	if order.State == OrderStateRejected {
		if err := ReconcileCouponRedemptions(ctx, order.ID); err != nil {
			return nil, err
		}
		return order, tx.Commit(ctx)
	}

	lines, err := loadOrderLines(ctx, order.ID)
	if err != nil {
		return nil, err
	}

	order.State = OrderStateRejected
	if _, err := Query().WithContext(ctx).Filter("ID", order.ID).Select("State").Update(order); err != nil {
		return nil, err
	}
	if err := ReconcileCouponRedemptions(ctx, order.ID); err != nil {
		return nil, err
	}

	if err := Signals.Rejected.Send(ctx, OrderRejectedSignal{
		Request: firstOrderRequest(ctx, req),
		Order:   order,
		Lines:   lines,
	}); err != nil {
		return nil, err
	}

	return order, tx.Commit(ctx)
}

// FulfillItem executes SupplierBackend.CompleteOrderItem for a single OrderItem inside a transaction.
// It is idempotent when the item is already marked Complete, verifies that the order is not rejected,
// and ensures the supplier is enabled in SupplierModel when synced.
func FulfillItem(ctx context.Context, itemID drivers.ULID) (*OrderItem, error) {
	if itemID.IsZero() {
		return nil, ErrOrderItemRequired
	}
	if !queries.IsCommitContext(ctx) {
		return nil, stderrors.New("order item fulfillment requires a writable commit context")
	}
	return fulfillOrderItem(ctx, itemID, "")
}

func fulfillOrderItem(ctx context.Context, itemID drivers.ULID, fallbackSupplier products.SupplierValue) (*OrderItem, error) {
	ctx, tx, err := queries.StartTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	itemRow, err := queries.
		GetQuerySet(&OrderItem{}).
		WithContext(ctx).
		Select("*", "Order.*", "Order.Customer.*").
		Filter("ID", itemID).
		Get()
	if err != nil {
		return nil, dberrors.Wrapf(err, "failed to query for order item %q", itemID.String())
	}
	item := itemRow.Object
	if item.Complete {
		return item, tx.Commit(ctx)
	}
	if item.Order != nil && item.Order.State == OrderStateRejected {
		return nil, ErrOrderRejected
	}

	supplierName := item.Supplier
	if supplierName == "" && item.Product.Data.Product != nil {
		supplierName = item.Product.Data.Product.Supplier
	}
	if supplierName == "" {
		supplierName = fallbackSupplier
	}

	supplier, ok := RetrieveSupplier(supplierName)
	if !ok {
		return nil, dberrors.Wrapf(ErrSupplierNotFound, "supplier %q is not found", supplierName)
	}

	supRow, err := SuppliersQuery().
		WithContext(ctx).
		Filter("InternalName", string(supplierName)).
		Get()
	if err != nil && !dberrors.Is(err, dberrors.NoRows) {
		return nil, err
	}
	if err == nil && !supRow.Object.Enabled {
		return nil, dberrors.Wrapf(ErrSupplierDisabled, "supplier %q is disabled", supplierName)
	}

	block, err := supplier.OrderBlock(ctx, item.Order, item)
	if err != nil {
		return nil, dberrors.Wrapf(err, "failed to retrieve supplier block for %q", supplierName)
	}

	response, err := supplier.CompleteOrderItem(ctx, item.Order, item)
	if err != nil {
		return nil, dberrors.Wrapf(err, "failed to accept item %q for supplier %q", item.ID.String(), supplierName)
	}

	selectFields := []any{"Complete"}
	if response != nil {
		if block != nil {
			if err := response.BindToBlock(block); err != nil {
				return nil, stderrors.Join(ErrInvalidSupplierData, dberrors.Wrapf(
					err, "failed to bind supplier block for item %q and supplier %q", item.ID.String(), supplierName,
				))
			}
		}
		selectFields = append(selectFields, "SupplierData")
		item.SupplierData = response
	}

	item.Complete = true
	count, err := queries.
		GetQuerySet(&OrderItem{}).
		WithContext(ctx).
		Select(selectFields...).
		Filter("ID", item.ID).
		Update(item)
	if err != nil {
		return nil, dberrors.Wrapf(err, "failed to save order item %q with supplier %q", item.ID.String(), supplierName)
	}
	if count != 1 {
		return nil, dberrors.NoChanges.Wrapf("failed to save supplier data for item %q", item.ID.String())
	}

	return item, tx.Commit(ctx)
}

// EnqueueOrderItems enqueues all incomplete OrderItems of an order into orders.Ledger.
// The host application owns running a worker loop (e.g. sqledger) to process queued items.
func EnqueueOrderItems(ctx context.Context, orderID drivers.ULID) ([]ledger.Task, error) {
	if orderID.IsZero() {
		return nil, ErrOrderRequired
	}
	if !queries.IsCommitContext(ctx) {
		return nil, stderrors.New("order item enqueueing requires a writable commit context")
	}

	ctx, tx, err := queries.StartTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	order, err := lockAndLoadOrder(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if order.State == OrderStateRejected {
		return nil, ErrOrderRejected
	}

	lines, err := loadOrderLines(ctx, order.ID)
	if err != nil {
		return nil, err
	}

	tasks := make([]ledger.Task, 0, len(lines))
	for _, line := range lines {
		if line.Complete {
			continue
		}
		_, task, err := ledger.Ledgers.Start(ctx, Ledger, &OrderItem{
			ID:       line.ID,
			Supplier: line.Supplier,
		})
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}

	return tasks, tx.Commit(ctx)
}

// TryComplete atomically checks whether an accepted order has all OrderItems marked Complete.
// When every item is complete, it sets Processed = true and Completed = true, reconciles coupon
// redemptions, and emits Signals.Processed and Signals.Completed.
func TryComplete(ctx context.Context, orderID drivers.ULID, req ...*http.Request) (bool, error) {
	if orderID.IsZero() {
		return false, ErrOrderRequired
	}
	if !queries.IsCommitContext(ctx) {
		return false, stderrors.New("order completion requires a writable commit context")
	}

	ctx, tx, err := queries.StartTransaction(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	order, err := lockAndLoadOrder(ctx, orderID)
	if err != nil {
		return false, err
	}
	if order.State == OrderStateRejected {
		return false, ErrOrderRejected
	}
	if order.Completed && order.Processed {
		return true, tx.Commit(ctx)
	}
	if order.State != OrderStateAccepted {
		return false, tx.Commit(ctx)
	}

	rows, err := queries.
		GetQuerySet(&OrderItem{}).
		WithContext(ctx).
		Select("ID", "Complete").
		Filter(expr.Q("Order", order.ID)).
		All()
	if err != nil {
		return false, err
	}
	if len(rows) == 0 {
		return false, tx.Commit(ctx)
	}
	for _, row := range rows {
		if !row.Object.Complete {
			return false, tx.Commit(ctx)
		}
	}

	order.Processed = true
	order.Completed = true
	if _, err := Query().
		WithContext(ctx).
		Filter("ID", order.ID).
		Select("Processed", "Completed").
		Update(order); err != nil {
		return false, err
	}

	if err := ReconcileCouponRedemptions(ctx, order.ID); err != nil {
		return false, err
	}

	baseSig := signals.BaseSignal{Request: firstOrderRequest(ctx, req)}
	if err := Signals.Processed.Send(ctx, OrderProcessedSignal{
		BaseSignal: baseSig,
		Order:      order,
	}); err != nil {
		return false, err
	}
	if err := Signals.Completed.Send(ctx, OrderCompletedSignal{
		BaseSignal: baseSig,
		Order:      order,
	}); err != nil {
		return false, err
	}

	return true, tx.Commit(ctx)
}
