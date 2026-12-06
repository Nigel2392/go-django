# End-to-End Application Flow

This diagram shows the complete `contrib/shop` lifecycle in a single view—from parallel startup and admin configuration through storefront cart assembly, checkout, PSP reconciliation, and signal-driven supplier fulfillment.

```mermaid
flowchart TD
    subgraph Setup["1. Startup & Admin Setup"]
        sup["orders.RegisterSupplier -> sync-suppliers"]
        cat["adminsite: models.Category & products.Product"]
        coup["adminsite: coupons.Coupon (coupons/generators)"]
        pspReg["payments.RegisterProvider -> sync-psp"]
        sup --> cat
    end

    subgraph Cart["2. Storefront Cart (views/public)"]
        items["POST /api/carts/items/* -> carts.Cart"]
        redeem["POST /api/coupons/redeem -> coupons.Redemption"]
        cust["POST /api/carts/customer -> carts.SetCustomer"]
        cartReady["Active carts.CartRow"]
        quote["GET /api/payments/options -> price.QuoteFee"]
    end

    cat --> items
    coup -.->|"Optional"| redeem
    items --> cartReady
    redeem --> cartReady
    cust --> cartReady
    pspReg --> quote

    subgraph Checkout["3. Checkout & Payment (orders, payments)"]
        chk["POST /api/payments/checkout -> orders.CheckoutCart (CheckoutGuard)"]
        zero{"Payable == 0?"}
        free["Tx: orders.CreateOrderFromCart + payments.CreateFreePayment"]
        open["payments.OpenCheckoutWithOptions (Provider / MethodCatalog)"]
        paidTx["Tx: orders.CreateOrderFromCart + payments.RecordPaymentWithMethod"]
        jsonResp["200 OK JSON: PaymentCheckoutResponse {order_id, payment_id, redirect_url}"]
        reconcile["payments.ServeWebhook / payments.Refresh"]
        manualOps["Manual Admin/Support Action: payments.Refund / payments.Cancel"]

        chk --> zero
        zero -->|"Free"| free --> jsonResp
        zero -->|"Paid"| open --> paidTx --> jsonResp
        paidTx -->|"Webhook / Poll"| reconcile
        reconcile -.->|"Manual only"| manualOps
    end

    cartReady --> chk
    quote --> chk

    subgraph Policy["4. Dev-Controlled Order Acceptance & Fulfillment (orders)"]
        decide{"Host App Policy (e.g. Sift / Support)"}
        accept["orders.Accept(ctx, orderID)"]
        hold["Keep OrderStatePending (Support Review)"]
        reject["orders.Reject(ctx, orderID) (Releases Coupons; NO Auto-Refund)"]
        fulfill["Dev Worker / Inline: orders.FulfillItem / orders.Ledger -> SupplierBackend.CompleteOrderItem"]
        complete["orders.TryComplete(ctx, orderID) -> Completed & ReconcileCouponRedemptions"]

        decide -->|"Accept"| accept --> fulfill --> complete
        decide -->|"Hold"| hold
        hold -->|"Support Approves"| accept
        hold -->|"Support Denies"| reject
        decide -->|"Reject"| reject
        reject -.->|"Manual Support Button"| manualOps
    end

    free -->|"payments.Signals.Start"| decide
    paidTx -->|"payments.Signals.Start"| decide
    reconcile -->|"payments.Signals.Update"| decide
```

> [!NOTE]
> **Passive Audit Logging (`contrib/shop/handlers`):** On startup, `shop.NewAppConfig()` invokes `handlers.RegisterAuditLogs()`, which passively subscribes across all five signal packages (`products.Signals`, `carts.Signals`, `coupons.Signals`, `orders.Signals`, and `payments.Signals`) to record structured entries in `contrib/reports/audit_logs` without coupling domain packages to the audit log store.

---

## Stage Reference

| Stage | Packages | Deep-Dive Documentation |
| :--- | :--- | :--- |
| **1. Startup & Admin Setup** | `shop`, `adminsite`, `views/adminviews`, `models`, `products`, `orders`, `coupons`, `coupons/generators`, `payments` | [Configuration & Models](./configuration-and-models.md) · [Admin Integration](./admin.md) · [Suppliers](./suppliers.md) · [Coupons & Discounts](./coupons.md) |
| **2. Storefront Cart** | `views/public`, `carts`, `coupons`, `customers`, `shared/price`, `shared/api` | [HTTP API](./http-api.md) · [Frontend TypeScript API](./frontend-api.md) · [Coupons & Discounts](./coupons.md) |
| **3. Checkout & Payment** | `views/public`, `orders`, `payments`, `util/paystate` | [Payments & Checkout](./payments-and-checkout.md) · [HTTP API](./http-api.md) |
| **4. Order Policy & Fulfillment** | `orders`, `coupons`, `handlers` | [Signals & Order Flow](./signals-and-order-flow.md) · [Suppliers](./suppliers.md) · [Coupons & Discounts](./coupons.md) |
