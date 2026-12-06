# ArcadeVault — Runnable `contrib/shop` Tutorial App

Self-contained digital game voucher and gift-card store showcasing `contrib/shop` end-to-end with minimal code. For the complete progressive developer guide and copy-pasteable code blocks, read **[`contrib/shop/docs/tutorial.md`](../../../contrib/shop/docs/tutorial.md)**.

## Quick Start

From the repository root (boots an in-memory SQLite database, syncs suppliers & PSPs, seeds products/coupons, and starts the `sqledger` fulfillment worker):

```powershell
go run ./examples/commerce/tutorial
```

Open **`http://127.0.0.1:8081`** in your browser (or pass `-port 8082` to pick another port).

To run the automated end-to-end smoke test and verify compilation:

```powershell
Set-Location examples/commerce; go vet ./tutorial/...; go test -v -p 1 ./tutorial/...
```

---

## Architecture & File Map

| File | Tutorial Step | Responsibility |
| :--- | :--- | :--- |
| [`main.go`](./main.go) | [Step 1](../../../contrib/shop/docs/tutorial.md#step-1-bootstrapping-the-shop-app) | Bootstraps `django.App`, `SHOP_CURRENCY` (`EUR`), `SHOP_CHECKOUT_ORIGIN`, `SHOP_CHECKOUT_RETURN_PATH`, policy hooks, and background worker. |
| [`store/app.go`](./store/app.go) | [Step 1](../../../contrib/shop/docs/tutorial.md#step-1-bootstrapping-the-shop-app) | Registers `store` `DBRequiredAppConfig`, `DigitalProduct` model, templates, suppliers, `PayVault` PSP, signals, and routes. |
| [`store/models.go`](./store/models.go) | [Step 2](../../../contrib/shop/docs/tutorial.md#step-2-polymorphic-products--supplier-backends) | Polymorphic `DigitalProduct` (`fields.Embed` + `ProductPrice`) with `SKU`, `MaxPerOrder`, and `HighValue`. |
| [`store/suppliers.go`](./store/suppliers.go) | [Step 2](../../../contrib/shop/docs/tutorial.md#step-2-polymorphic-products--supplier-backends) | Registers `epay-vouchers` and `blackhawk-giftcards` (`OrderBlockType`, `OrderIsAccepted` PIN/serial blocks, `PrecheckItem`, `CancelItem`, `GetBalance`). |
| [`store/seed.go`](./store/seed.go) | [Steps 1–3](../../../contrib/shop/docs/tutorial.md#step-1-bootstrapping-the-shop-app) | Creates tables, runs `orders.SuppliersQuery().Sync()` & `payments.ProvidersQuery().Sync()`, and seeds 4 products + 3 coupons. |
| [`paymentproviders/demo.go`](./paymentproviders/demo.go) | [Step 3](../../../contrib/shop/docs/tutorial.md#step-3-multi-method--multi-currency-payment-providers-psps) | Multi-currency (`EUR`/`USD`), multi-method (`ideal`, `card`, `paypal`) `DemoPSP` (`Provider`, HMAC `HandleWebhook`, `Refunder`, `Canceller`). |
| [`store/hooks.go`](./store/hooks.go) | [Step 4](../../../contrib/shop/docs/tutorial.md#step-4-zero-effort-storefront-checkout--optional-hooks) | `ValidateCheckout` (`CheckoutGuard`) and `AllowPaymentOption` (`PaymentOptionFilter`) with zero custom checkout views. |
| [`store/templates/store/base.tmpl`](./store/templates/store/base.tmpl) & [`checkout.tmpl`](./store/templates/store/checkout.tmpl) | [Step 4](../../../contrib/shop/docs/tutorial.md#step-4-zero-effort-storefront-checkout--optional-hooks) | Storefront UI wired to stock `/api/carts*`, `/api/coupons/redeem`, `/api/payments/options`, and JSON `POST /api/payments/checkout` via `ShopController`. |
| [`store/signals.go`](./store/signals.go) | [Step 5](../../../contrib/shop/docs/tutorial.md#step-5-developer-controlled-order-acceptance--strictly-manual-refunds) | Unified `payments.Signals.Start` & `Update` listener running 3-way Sift risk decisions (`Accept`, `Hold`, `Reject` with **no auto-refund**) + `Completed` listener. |
| [`store/worker.go`](./store/worker.go) | [Step 6](../../../contrib/shop/docs/tutorial.md#step-6-running-your-own-fulfillment-ledger-worker--completing-orders) | Developer-owned `sqledger.Ledger[*orders.OrderItem]` worker on `orders.Ledger` calling `orders.TryComplete`. |
| [`store/views.go`](./store/views.go) & [`order.tmpl`](./store/templates/store/order.tmpl) | [Steps 5–6](../../../contrib/shop/docs/tutorial.md#step-5-developer-controlled-order-acceptance--strictly-manual-refunds) | Order status page, signed PSP webhook simulator, Support Accept/Reject actions, and manual `payments.Refund` / `payments.Cancel` controls. |
| [`tutorial_test.go`](./tutorial_test.go) | [Steps 1–6](../../../contrib/shop/docs/tutorial.md) | `TestTutorialSmoke` verifying PSP methods, supplier prechecks/float, guards, Sift accept/hold/reject, manual refund, and free checkout. |

---

## HTTP Routes Mounted

- **Stock `contrib/shop` JSON APIs** (mounted automatically by `shop.NewAppConfig`):
  - `GET /api/carts`, `POST /api/carts/clear`, `POST /api/carts/customer`, `POST /api/carts/items/add`, `POST /api/carts/items/remove`
  - `POST /api/coupons/redeem`
  - `GET /api/payments/options`, `POST /api/payments/checkout`, `POST /api/payments/webhook/<<account>>/<<payment>>` (CSRF-exempt)
- **Tutorial Store & Support Views** (`store/app.go`):
  - `GET /` — Storefront catalog, cart, coupon box, and `ShopController` checkout
  - `GET /checkout/return` — Post-checkout return target (`SHOP_CHECKOUT_RETURN_PATH`)
  - `GET /orders/<<id>>` — Order status, issued PIN/card credentials, coupon state, and Support controls
  - `POST /orders/<<id>>/webhook` — Dispatches an HMAC-signed `STATUS_PAID` webhook to `/api/payments/webhook/<<account>>/<<payment>>`
  - `POST /orders/<<id>>/accept` & `POST /orders/<<id>>/reject` — Support review decisions for held (`order_pending`) orders
  - `POST /orders/<<id>>/refund` & `POST /orders/<<id>>/cancel-payment` — Explicit manual `payments.Refund` and `payments.Cancel` actions

---

## Seeded Catalog & Coupons (`store/seed.go`)

- **Products**: `Steam Wallet €20 Code` (`epay-vouchers`, €20.00, max 3/order), `Xbox Game Pass — 1 Month` (`epay-vouchers`, €14.99 + 21% tax, max 2/order), `Nintendo eShop €25 Card` (`blackhawk-giftcards`, €25.00, max 4/order), and `PlayStation Store €100 Card` (`blackhawk-giftcards`, €100.00, `HighValue: true`, max 5/order).
- **Coupons**: `SAVE10` (€10.00 fixed off, limit 10), `VIP20PCT` (20% off, limit 25), and `FREE100` (100% off free checkout, limit 5).

---

## Interactive Walkthrough: Testing Every Feature

### 1. Multi-Method PSP Quoting & `PaymentOptionFilter`
1. Add **Steam Wallet €20 Code** (`€20.00`) to your cart.
2. Inspect the live radio buttons returned by `GET /api/payments/options`:
   - **iDEAL Bank Transfer** (`+€0.29` fixed fee, €1–€5,000)
   - **Credit / Debit Card** (`+€0.25 + 1.50%`, €1–€2,500)
   - **PayPal Wallet** (`+€0.35 + 2.90%`, €5–€150)
3. Add **PlayStation Store €100 Card** (`HighValue: true`): `AllowPaymentOption` (`PaymentOptionFilter`) automatically hides **PayPal Wallet** for high-value gift cards.

### 2. Supplier Prechecks & `CheckoutGuard`
- **Supplier Precheck (`PrecheckSupplierBackend`)**: Add 3 units of **Xbox Game Pass — 1 Month** (`MaxPerOrder: 2`) and click **Checkout** — blocked before opening a PSP session.
- **Checkout Guard (`APPVAR_SHOP_CHECKOUT_GUARD`)**: Clear the cart, add 1 item, set email to `buyer@blocked.example` (or exceed `€500` subtotal), and click **Checkout** — blocked with `422` before creating an order or contacting the PSP.

### 3. Coupons & 100% Free Checkout
- Redeem `SAVE10` (`€10` off) or `VIP20PCT` (`20%` off) to re-quote live payment fees.
- Clear the cart, add **Steam Wallet €20 Code**, and redeem `FREE100` (`100%` off): `GET /api/payments/options` switches to `FREE` (`no_payment_required: true`), and clicking **Checkout** (`alice@example.test`) records `STATUS_NO_PAYMENT_REQUIRED` (`IsFreeCheckout() == true`), auto-accepts, fulfills the PIN via `sqledger`, and redirects straight to `/orders/<id>`.

### 4. Sift-Style 3-Way Order Acceptance & Manual Support Refunds
1. **Auto-Accept + Worker Fulfillment (`alice@example.test`)**: Checkout a `< €75` non-`HighValue` cart, then click **Simulate Signed PAID Webhook** on `/orders/<id>`. `onPaymentSettled` calls `orders.Accept` + `orders.EnqueueOrderItems`, the `sqledger` worker issues `EPAY-...` / `6034-8800-...` credentials, `orders.TryComplete` marks `Completed = Yes` (counting any coupon), and `orders.Signals.Completed` records delivery.
2. **Gray-Zone Hold (`review@example.test`, `HighValue` item, or total `>= €75`)**: Settle payment via **Simulate Signed PAID Webhook**. The order stays in `order_pending` with no credentials issued until you click **Support: Accept & Enqueue** or **Support: Reject (No Auto-Refund)**.
3. **Fraud Reject + Strictly Manual Refund (`fraud@example.test`)**: Redeem `SAVE10`, checkout as `fraud@example.test`, and click **Simulate Signed PAID Webhook**. `orders.Reject` sets `order_rejected` and releases the coupon reservation (`Released`), while `Payment.State` stays `STATUS_PAID` (**zero automatic refund**). Use the **Manual Support Refund (`payments.Refund`)** form to issue a full or partial PSP refund on demand.
