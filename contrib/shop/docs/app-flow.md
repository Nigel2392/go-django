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
        chk["POST /api/payments/checkout -> orders.CheckoutCart"]
        zero{"Payable == 0?"}
        free["Tx: orders.CreateOrderFromCart + payments.CreateFreePayment"]
        open["payments.OpenCheckout (payments.Provider)"]
        paidTx["Tx: orders.CreateOrderFromCart + payments.RecordPayment"]
        reconcile["payments.ServeWebhook / payments.Refresh"]
        ops["payments.Refund / payments.Cancel"]

        chk --> zero
        zero -->|"Free"| free
        zero -->|"Paid"| open --> paidTx
        paidTx -->|"Webhook / Poll"| reconcile
        reconcile -.->|"Optional"| ops
    end

    cartReady --> chk
    quote --> chk

    subgraph Policy["4. Order Policy & Fulfillment (orders, coupons)"]
        decide{"Host App Policy"}
        fulfill["orders.Signals.Completed -> orders.SupplierBackend.OrderAccepted"]
        accepted["orders.OrderStateAccepted + orders.ReconcileCouponRedemptions (Count)"]
        rejected["orders.OrderStateRejected + orders.ReconcileCouponRedemptions (Release)"]

        decide -->|"Accept"| fulfill --> accepted
        decide -->|"Reject"| rejected
    end

    free -->|"orders.Signals.Created / result.Free"| decide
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
