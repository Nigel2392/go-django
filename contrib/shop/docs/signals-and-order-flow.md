# Signals, Order Flow & Audit Logs

## Order Lifecycle

The application decides whether to accept, keep pending, or deny each order. Accepted and pending orders both wait for payment. Once payment is confirmed, ensure delivery of every order line before the order is recorded as completed. Zero-total orders satisfy the payment requirement at checkout.

Run all three order decisions in the [commerce tutorial](../../../examples/commerce/tutorial/README.md).

Blue nodes are application logic. Green nodes are successful outcomes. Red nodes show where the flow stops or needs recovery.

```mermaid
flowchart TD
    checkout(["Checkout creates a pending order"])
    paid["Wait for confirmed payment (STATUS_PAID or IsFreeCheckout)"]
    decision{"App acceptance policy (e.g. Sift / Support)"}
    accepted["orders.Accept: set OrderStateAccepted"]
    pending["Keep OrderStatePending (Support review)"]
    denied["orders.Reject: set OrderStateRejected & release coupons (NO auto-refund)"]
    manualRefund(["Optional manual Support refund button: payments.Refund"])
    delivery["Dev worker / inline: orders.FulfillItem / orders.Ledger"]
    completed(["orders.TryComplete: set Completed & count coupons"])

    checkout --> paid --> decision
    decision -->|"Accept"| accepted --> delivery
    decision -->|"Hold"| pending
    pending -->|"Approved"| accepted
    pending -->|"Denied"| denied
    decision -->|"Reject"| denied
    denied -.->|"Manual only"| manualRefund
    delivery -->|"All lines Complete"| completed

    classDef app fill:#eaf2ff,stroke:#3765aa,color:#182b4a
    classDef success fill:#e4f6ec,stroke:#2c805a,color:#153d2d
    classDef blocked fill:#fdeceb,stroke:#b64b46,color:#551f1c
    class paid,decision,accepted,pending,denied,delivery app
    class completed success
    class manualRefund blocked
```

### Order Decision and Payment

1. Implement order acceptance in your application using the building blocks in `contrib/shop/models/orders/lifecycle.go` (`orders.Accept`, `orders.Reject`, `orders.FulfillItem`, `orders.EnqueueOrderItems`, `orders.TryComplete`). To block a checkout *before* opening a PSP session, configure `orders.CheckoutGuard` (`shop.APPVAR_SHOP_CHECKOUT_GUARD`) or `PrecheckSupplierBackend`.
2. Route `payments.Signals.Start` and `payments.Signals.Update` to the same payment handler. Both paid checkouts (`RecordPaymentWithMethod`) and zero-total checkouts (`CreateFreePayment`) emit `payments.Signals.Start` inside the checkout transaction, and later webhook/`Refresh` transitions emit `payments.Signals.Update`.
3. Once payment reaches `STATUS_PAID` (or `Payment.IsFreeCheckout()`), evaluate your fraud/acceptance policy (such as Sift):
   - **Accept**: call `orders.Accept(ctx, orderID)` and enqueue items via `orders.EnqueueOrderItems(ctx, orderID)` (or fulfill inline via `orders.FulfillItem`).
   - **Hold (gray zone)**: leave the order in `OrderStatePending` for manual Support review in Admin without issuing supplier codes.
   - **Reject**: call `orders.Reject(ctx, orderID)` to set `OrderStateRejected`, release coupon reservations, and record `"shop:orders:reject"`. **`orders.Reject` never initiates an automatic PSP refund** — refunds must be invoked explicitly via `payments.Refund` (for example, from a Support-triggered Admin button).

```mermaid
flowchart TD
    initial["payments.Signals.Start<br/>Initial PSP or FreeCheckout state"]
    updated["payments.Signals.Update<br/>Webhook or Refresh transition"]
    settled{"STATUS_PAID or<br/>IsFreeCheckout()?"}
    retryable{"Can this attempt still settle?"}
    waitPayment["Wait for next payment update"]
    failed["Handle failed/expired payment"]
    policy{"Evaluate acceptance policy"}
    accept["orders.Accept + EnqueueOrderItems"]
    hold["Keep OrderStatePending for Support"]
    reject["orders.Reject (no auto-refund)"]

    initial --> settled
    updated --> settled
    settled -->|"Yes"| policy
    settled -->|"No"| retryable
    retryable -->|"Yes"| waitPayment
    retryable -->|"No"| failed
    policy -->|"Accept"| accept
    policy -->|"Hold"| hold
    policy -->|"Reject"| reject

    classDef app fill:#eaf2ff,stroke:#3765aa,color:#182b4a
    classDef success fill:#e4f6ec,stroke:#2c805a,color:#153d2d
    classDef blocked fill:#fdeceb,stroke:#b64b46,color:#551f1c
    class settled,retryable,waitPayment,policy,hold app
    class accept success
    class reject,failed blocked
```

### Delivery and Completion

Developers own running their delivery worker loop (for example, running `sqledger` against `orders.Ledger`, or calling `orders.FulfillItem` from their own queue/handler) and calling `orders.TryComplete(ctx, orderID)` after item fulfillment:

```mermaid
flowchart TD
    accepted(["Order Accepted"])
    enqueue["orders.EnqueueOrderItems -> orders.Ledger<br/>(or direct orders.FulfillItem calls)"]
    worker["Dev worker claims item & calls SupplierBackend.CompleteOrderItem"]
    itemOk{"Supplier succeeded?"}
    retry["sqledger schedules backoff retry"]
    saveItem["Saves OrderItem.Complete = true & SupplierData"]
    tryDone{"orders.TryComplete:<br/>All items Complete?"}
    waitMore["Wait for remaining items"]
    complete(["Sets Completed & Processed = true,<br/>reconciles coupons, emits Processed & Completed"])

    accepted --> enqueue --> worker --> itemOk
    itemOk -->|"No"| retry --> worker
    itemOk -->|"Yes"| saveItem --> tryDone
    tryDone -->|"No"| waitMore
    tryDone -->|"Yes"| complete

    classDef app fill:#eaf2ff,stroke:#3765aa,color:#182b4a
    classDef success fill:#e4f6ec,stroke:#2c805a,color:#153d2d
    classDef blocked fill:#fdeceb,stroke:#b64b46,color:#551f1c
    class enqueue,worker,itemOk,saveItem,tryDone,waitMore app
    class complete success
    class retry blocked
```

Implement delivery and its metadata schema through the [supplier backend](suppliers.md). See the [workflow execution steps](#execution-steps) for the transaction details.

---

## `shared/signals` (`contrib/shop/shared/signals/signals.go`)

```go
type BaseSignal struct {
	Request *http.Request
}

type Signal[T any] = signals.Signal[T]

type Changed[TYP any] struct {
	Old TYP
	New TYP
}

type ModelSignals[SIGNAL_T any] struct {
	Created signals.Signal[SIGNAL_T]
	Updated signals.Signal[SIGNAL_T]
	Deleted signals.Signal[SIGNAL_T]
}

var Pool = signals.NewGPool()
```

All shop signal managers retrieve typed `signals.Signal[T]` instances from `signals.Pool` using dotted string names. Returning an error from a listener registered on a signal that fires inside a database transaction aborts and rolls back that transaction.

---

## Complete Signal Reference

### `products.Signals` (`contrib/shop/products/signals.go`)

| Field | Pool Name | Payload Struct | When It Fires & Transaction Scope |
| --- | --- | --- | --- |
| `Created` | `"shop.products.Product.Created"` | `ProductCreatedSignal{ BaseSignal; Product *Product; Specific ProductModel }` | Admin product creation (`view_product.go` `ViewAddProduct` `SuccessFn`), **inside** the save transaction before `tx.Commit` |
| `Updated` | `"shop.products.Product.Updated"` | `ProductUpdatedSignal{ BaseSignal; Product signals.Changed[*Product]; Specific signals.Changed[ProductModel] }` | Admin product edit (`view_product.go` `ViewEditProduct` `SuccessFn`), **inside** the save transaction before `tx.Commit` |

### `carts.Signals` (`contrib/shop/carts/signals.go`)

Note: `CartAPISignal` and `CartItemAPISignal` do not embed `signals.BaseSignal`; they declare `Cart *Cart`, `Request *http.Request`, and `User authentication.User` directly.

| Field | Pool Name | Payload Struct | When It Fires & Transaction Scope |
| --- | --- | --- | --- |
| `Created` | `"shop.carts.Cart.Created"` | `CartAPISignal{ Cart *Cart; Request *http.Request; User authentication.User }` | `getOrCreateCart` (**outside** an outer tx for `GetOrCreateCart` after `CalcOneOrCreate` commits; **inside** `SetCustomer`'s tx and `ClearCart`'s tx when an active cart existed) and `AddCartItem` (**inside** tx before `tx.Commit`) when a new cart is created |
| `Cleared` | `"shop.carts.Cart.Cleared"` | `CartAPISignal{ Cart *Cart; Request *http.Request; User authentication.User }` | `ClearCart` (**inside** tx after deactivating the cart and invalidating unattached coupon redemptions) |
| `Item.Add` | `"shop.carts.CartItem.Add"` | `CartItemAPISignal{ CartAPISignal; CartItem *CartItem }` | `AddCartItem` (**inside** tx before `tx.Commit`) |
| `Item.Remove` | `"shop.carts.CartItem.Remove"` | `CartItemAPISignal{ CartAPISignal; CartItem *CartItem }` | `RemoveCartItem` (**inside** tx before `tx.Commit`) |

### `coupons.Signals` (`contrib/shop/coupons/signals.go`)

| Field | Pool Name | Payload Struct | When It Fires & Transaction Scope |
| --- | --- | --- | --- |
| `Created` | `"shop.coupons.Coupon.Created"` | `CouponCreatedSignal{ BaseSignal; Coupon *Coupon }` | Declared for coupon creation listeners (registered in `handlers`) |
| `Updated` | `"shop.coupons.Coupon.Updated"` | `CouponUpdatedSignal{ BaseSignal; Coupon *Coupon }` | Declared for coupon update listeners (registered in `handlers`) |
| `Redeemed` | `"shop.coupons.Coupon.Redeemed"` | `CouponRedeemedSignal{ BaseSignal; Coupon *Coupon; Cart attrs.Definer }` | `RedemptionAPI.RedeemCode` (`POST /api/coupons/redeem`), **inside** the redemption transaction before `tx.Commit` |

### `orders.Signals` (`contrib/shop/orders/signals.go`)

| Field | Pool Name | Payload Struct | When It Fires & Transaction Scope |
| --- | --- | --- | --- |
| `Created` | `"shop.orders.Order.Created"` | `OrderCreatedSignal{ BaseSignal; Order *Order; Lines []*OrderItem }` | `orders.CreateOrder` / `CreateOrderFromCart` (**inside** tx before `tx.Commit`) and admin order add (`view_order.go`, **inside** form save tx) |
| `Updated` | `"shop.orders.Order.Updated"` | `OrderUpdatedSignal{ BaseSignal; Order *Order; Lines []*OrderItem }` | Admin order edit (`view_order.go`, **inside** form save tx after `ReconcileCouponRedemptions`) |
| `Accepted` | `"shop.orders.Order.Accepted"` | `OrderAcceptedSignal{ BaseSignal; Order *Order; Lines []*OrderItem }` | Emitted **inside** `orders.Accept` transaction after setting `OrderStateAccepted` |
| `Rejected` | `"shop.orders.Order.Rejected"` | `OrderRejectedSignal{ BaseSignal; Order *Order; Lines []*OrderItem }` | Emitted **inside** `orders.Reject` transaction after setting `OrderStateRejected` and releasing coupon reservations |
| `Processed` | `"shop.orders.Order.Processed"` | `OrderProcessedSignal{ BaseSignal; Order *Order }` | Emitted **inside** `orders.TryComplete` transaction when all lines are `Complete == true` |
| `Completed` | `"shop.orders.Order.Completed"` | `OrderCompletedSignal{ BaseSignal; Order *Order }` | Emitted **inside** `orders.TryComplete` transaction right after `Processed` |

### `payments.Signals` (`contrib/shop/payments/signals.go`)

| Field | Pool Name | Payload Struct | When It Fires & Transaction Scope |
| --- | --- | --- | --- |
| `Start` | `"shop.payments.Payment.Start"` | `PaymentStartedSignal{ BaseSignal; Payment *Payment }` | `payments.RecordPaymentWithMethod` and `payments.CreateFreePayment` (**inside** tx when a checkout payment or zero-total record is persisted) |
| `Update` | `"shop.payments.Payment.Update"` | `PaymentUpdatedSignal{ BaseSignal; Payment *Payment; PreviousState string }` | `applyStatus` via `Refresh` / `ServeWebhook` (when `State` changes, **inside** tx; not fired for `ProviderFee`-only updates), `payments.Refund` (if state changed, **inside** tx), and `payments.Cancel` (if state changed, **inside** tx) |
| `Refund` | `"shop.payments.Payment.Refund"` | `PaymentRefundedSignal{ BaseSignal; Payment *Payment; RequestID string; Amount price.Money; Result RefundResult }` | `payments.Refund` (**inside** tx after `Refunder.RefundPayment` succeeds) |
| `Cancel` | `"shop.payments.Payment.Cancel"` | `PaymentCancelledSignal{ BaseSignal; Payment *Payment; RequestID string }` | `payments.Cancel` (**inside** tx after `Canceller.CancelPayment` succeeds) |

---

## Order Creation (`orders.CreateOrder` & `orders.CreateOrderFromCart`)

Implemented in `contrib/shop/orders/models_order_create.go`:

- `CreateOrder(r *http.Request, customer *customers.Customer, cart *carts.Cart, items ...*carts.CartItem) (*Order, []*OrderItem, error)` creates an order from a cart and optional explicit item list.
- `CreateOrderFromCart(r *http.Request, customer *customers.Customer, cart *carts.CartRow) (*Order, []*OrderItem, error)` requires a non-nil priced `*carts.CartRow` (typically from `CartQuery.CalcOneWithProducts()`) with at least one item.

Inside a database transaction:
1. Initializes `&Order{ State: OrderStatePending, Customer: customer }`.
2. Loads each item's specific `products.ProductModel` via `SpecificContentType` and `SpecificID`.
3. Builds `OrderItem` rows with a `ProductData` JSON snapshot (`Product` + `Specific` `ProductModel`), `ItemPrice`, `TaxRate`, `Amount`, `Supplier`, and (when `pricedCart != nil`) `Pricing.Data = &OrderItemPricing{ Totals: line.CalculatedPrice, RedemptionAmounts: maps.Clone(line.RedemptionAmounts) }`.
4. Persists the `Order` and bulk-creates the `OrderItem` rows.
5. If `pricedCart != nil && len(pricedCart.RedemptionAmounts) != 0`, iterates `pricedCart.RedemptionAmounts` in **sorted redemption ID order** and updates each `coupons.Redemption` (`ID = id`, `Cart = cart.ID`, `Invalidated = false`, `Order__isnull = true`) with `Order`, `Customer`, and `DiscountAmount`. If `count != 1`, aborts with `orders.ErrCartRedemptionsChanged`.
6. Fires `orders.Signals.Created` (`OrderCreatedSignal{ Request: r.WithContext(ctx), Order: order, Lines: orderItems }`) **inside the transaction** before `tx.Commit(ctx)`.

---

## Order Acceptance & Fulfillment Building Blocks (`contrib/shop/models/orders/lifecycle.go`)

`contrib/shop` deliberately does **not** run a hidden background fulfillment loop or auto-accept/auto-refund orders. Instead, `models/orders` provides transactional, idempotent building blocks:

- `orders.Accept(ctx, orderID, req...) (*Order, []*OrderItem, error)`: Locks the order, rejects if `OrderStateRejected`, sets `OrderStateAccepted`, and emits `orders.Signals.Accepted`.
- `orders.Reject(ctx, orderID, req...) (*Order, error)`: Locks an uncompleted order, sets `OrderStateRejected`, calls `orders.ReconcileCouponRedemptions` to release coupon reservations, and emits `orders.Signals.Rejected`. **Never triggers an automatic PSP refund** — refunds are always manual via `payments.Refund`.
- `orders.FulfillItem(ctx, itemID) (*OrderItem, error)`: Runs `SupplierBackend.CompleteOrderItem` for a single `OrderItem` (idempotent no-op if `item.Complete == true`, verifies `OrderState != Rejected` and `SupplierModel.Enabled == true`), binds `SupplierData` to `OrderBlock`, and sets `Complete = true`.
- `orders.EnqueueOrderItems(ctx, orderID) ([]ledger.Task, error)`: Enqueues incomplete `OrderItem`s into `orders.Ledger` (`sqledger`) for processing by the host application's worker loop.
- `orders.TryComplete(ctx, orderID, req...) (bool, error)`: Checks if `Order.State == OrderStateAccepted` and every `OrderItem` has `Complete == true`; if so, sets `Processed = true` and `Completed = true`, counts coupons via `orders.ReconcileCouponRedemptions`, and emits `orders.Signals.Processed` and `orders.Signals.Completed`.

---

## Order States & Transitions (`contrib/shop/orders/models_order_state.go`)

`Order.State` has type `InternalOrderState` (`string`), and `Order` also tracks boolean flags `Processed` and `Completed`. `OrderState` is a model with `ID`, `Label`, `Action InternalOrderState`, and `WorkflowID drivers.ULID`.

Exported `InternalOrderState` constants:
- `orders.OrderStatePending` (`"order_pending"` — `"Order Pending"`): initial state set by `createOrder`.
- `orders.OrderStateAccepted` (`"order_accepted"` — `"Order Accepted"`): can be set by the application's order decision before payment. The built-in workflow also saves this state together with `Completed = true` and `Processed = true`.
- `orders.OrderStateRejected` (`"order_rejected"` — `"Order Rejected"`): rejected order; blocks fulfillment and invalidates pending coupon reservations.
- `orders.OrderStateWorkflow` (`"order_workflow"` — `"Order Workflow"`): transient state set while `handleOrderCompleted` runs supplier fulfillment.

Transitions happen via:
- **Payment signal listeners -> `orders.Signals.Completed`**: applications listen to `payments.Signals.Start` and `payments.Signals.Update` and send `orders.Signals.Completed` once payment is verified, letting `orders/supplier_workflow.go` advance `State` / `Completed` / `Processed`, reconcile coupons, and emit `Accepted` / `Processed`.
- **Admin order edit** (`view_order.go`), which saves `Order`, runs `orders.ReconcileCouponRedemptions(ctx, p.ID)`, and fires `orders.Signals.Updated` in the same transaction.
  - When `Order.State == OrderStateRejected`, `ReconcileCouponRedemptions` invalidates pending coupon reservations (`Invalidated = true`).
  - When `Order.Completed == true`, `ReconcileCouponRedemptions` marks pending coupon reservations `Counted = true` and increments `Coupon.UsageCount`.

---

## Audit Logs (`contrib/shop/handlers/`)

`NewAppConfig()` in `contrib/shop/app.go` calls `handlers.RegisterAuditLogs()`, which uses `sync.Once` to register all `auditlogs.Definition` types and attach listeners to every shop signal. `logAudit` silently ignores `auditlogs.ErrLogsNotReady`.

### Registered Audit Log Definitions & Listeners

| Audit Kind | Signal Listened | Level | `Definition` Struct | Data Keys Recorded |
| --- | --- | --- | --- | --- |
| `"shop:product:add"` | `products.Signals.Created` | `INF` | `productAddedDefinition` | `title` |
| `"shop:product:edit"` | `products.Signals.Updated` | `INF` | `productEditedDefinition` | `title`, `changes` |
| `"shop:carts:create"` | `carts.Signals.Created` | `INF` | `cartCreatedDefinition` | _(none)_ |
| `"shop:carts:clear"` | `carts.Signals.Cleared` | `INF` | `cartClearedDefinition` | _(none)_ |
| `"shop:carts:items:add"` | `carts.Signals.Item.Add` | `INF` | `cartItemAddedDefinition` | `cart_id` |
| `"shop:carts:items:remove"` | `carts.Signals.Item.Remove` | `INF` | `cartItemRemovedDefinition` | `cart_id` |
| `"shop:coupons:create"` | `coupons.Signals.Created` | `INF` | `couponCreatedDefinition` | `title` |
| `"shop:coupons:update"` | `coupons.Signals.Updated` | `INF` | `couponUpdatedDefinition` | `title` |
| `"shop:coupons:redeem"` | `coupons.Signals.Redeemed` | `INF` | `couponRedeemedDefinition` | `title`, `cart_id` |
| `"shop:orders:create"` | `orders.Signals.Created` | `INF` | `orderCreatedDefinition` | `state`, `line_count` |
| `"shop:orders:update"` | `orders.Signals.Updated` | `INF` | `orderUpdatedDefinition` | `state`, `line_count` |
| `"shop:orders:accept"` | `orders.Signals.Accepted` | `INF` | `orderAcceptedDefinition` | `state`, `line_count` |
| `"shop:orders:reject"` | `orders.Signals.Rejected` | `WRN` | `orderRejectedDefinition` | `state`, `line_count` |
| `"shop:orders:process"` | `orders.Signals.Processed` | `INF` | `orderProcessedDefinition` | `state` |
| `"shop:orders:complete"` | `orders.Signals.Completed` | `INF` | `orderCompletedDefinition` | `state` |
| `"shop:payments:start"` | `payments.Signals.Start` | `paymentStateLevel` (`ERR` for `FAILURE`, `WRN` for `DENIED`/`VERIFY`/`PAID_CHECKAMOUNT`/`CHARGEBACK`, else `INF`) | `paymentStartedDefinition` | `state`, `amount`, `currency`, `provider`, `account_id`, `order_id` |
| `"shop:payments:update"` | `payments.Signals.Update` | `paymentStateLevel` | `paymentUpdatedDefinition` | `paymentAudit` keys + `previous_state` |
| `"shop:payments:refund"` | `payments.Signals.Refund` | `INF` | `paymentRefundedDefinition` | `paymentAudit` keys + `request_id`, `refund_amount`, `refund_currency` |
| `"shop:payments:cancel"` | `payments.Signals.Cancel` | `INF` | `paymentCancelledDefinition` | `paymentAudit` keys + `request_id` |

Shared action helpers in `handlers/auditlogs_definition.go`:
- `shopEditAuditAction`: builds an `"admin:apps:model:edit"` action with `?_next=<r.URL.Path>` when the user has `admin:edit` and any extra required permissions (`"products:edit"`, `"orders:edit"`).
- `shopListAuditAction`: builds an `"admin:apps:model"` action when the user has `admin:view_list` (used by cart and payment audit entries).
