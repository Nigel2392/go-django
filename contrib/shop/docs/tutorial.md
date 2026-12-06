# Step-by-Step Shop Tutorial (`contrib/shop`)

`contrib/shop` is designed so you write **almost zero checkout boilerplate**: carts, guest details, coupon redemption, currency/method fee quoting, PSP redirects, free checkouts, and CSRF-exempt webhooks ship out of the box. You only plug in your domain models, supplier/PSP adapters, fraud policy, and fulfillment worker.

> **Runnable Companion Example:** See [`examples/commerce/tutorial/`](../../../examples/commerce/tutorial/README.md) (`go run ./examples/commerce/tutorial`) for the complete working app accompanying this guide.

```mermaid
flowchart LR
    ui["Storefront + ShopController"] --> api["Stock /api/carts*, /api/coupons/redeem,<br/>/api/payments/options & /checkout"]
    api -->|"Paid or Free"| sig["payments.Signals.Start & Update"]
    sig --> policy{"3-Way Risk Policy"}
    policy -->|"Accept"| enq["orders.Accept + EnqueueOrderItems"]
    policy -->|"Hold"| hold["OrderStatePending (Support Review)"]
    policy -->|"Reject"| rej["orders.Reject (NO auto-refund)"]
    rej -.->|"Manual button"| rfnd["payments.Refund"]
    enq --> wrk["sqledger Worker -> Supplier PINs<br/>-> orders.TryComplete -> Email"]
```

---

## Step 1: Bootstrapping the Shop App

`shop.NewAppConfig()` requires six contrib apps in `SHOP.Deps` (`session`, `admin`, `editor`, `blocks`, `revisions`, `settings` — plus `messages` for `admin.AdminSite`), a database (`django.APPVAR_DATABASE`), a default `mediafiles` backend for `Product.Image`, and three shop settings:

- `shop.APPVAR_SHOP_CURRENCY`: `currency.Unit` (e.g. `currency.EUR`), ISO string (`"EUR"`), or dynamic `func(context.Context) currency.Unit`.
- `shop.APPVAR_SHOP_CHECKOUT_ORIGIN`: Verified scheme + host origin (e.g. `"http://127.0.0.1:8080"`) used to build PSP return and webhook URLs.
- `shop.APPVAR_SHOP_CHECKOUT_RETURN_PATH`: Relative path (e.g. `"/checkout/return"`) receiving `?payment_id=<ULID>&order_id=<ULID>`.

```go
package main

import (
	"context"
	"net/http"
	"os"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/auth"
	"github.com/Nigel2392/go-django/contrib/blocks"
	"github.com/Nigel2392/go-django/contrib/editor"
	_ "github.com/Nigel2392/go-django/contrib/editor/features"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/revisions"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/contrib/settings"
	"github.com/Nigel2392/go-django/contrib/shop"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles"
	mediafs "github.com/Nigel2392/go-django/src/core/filesystem/mediafiles/fs"
	"golang.org/x/text/currency"
	_ "myshop/paymentproviders"
	"myshop/store"
)

func main() {
	_ = os.MkdirAll("./.data", 0755)
	db, _ := drivers.Open(context.Background(), "sqlite3", "./.data/shop.sqlite3")
	mediafiles.RegisterBackend("fs", mediafs.NewBackend("./.data/media", 0))
	mediafiles.SetDefault("fs")
	admin.ConfigureAuthentication(admin.FormAuthentication[*auth.BaseUserForm]{
		LoginForm: func(r *http.Request) *auth.BaseUserForm { return auth.UserLoginForm(r) },
		LogoutFn:  auth.Logout,
	})

	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_ALLOWED_HOSTS:            []string{"*"},
			django.APPVAR_HOST:                     "127.0.0.1",
			django.APPVAR_PORT:                     "8080",
			django.APPVAR_DATABASE:                 db,
			migrator.APPVAR_MIGRATION_DIR:          "./.data/migrations",
			shop.APPVAR_SHOP_CURRENCY:              currency.EUR,
			shop.APPVAR_SHOP_CHECKOUT_ORIGIN:       "http://127.0.0.1:8080",
			shop.APPVAR_SHOP_CHECKOUT_RETURN_PATH:  "/checkout/return",
			shop.APPVAR_SHOP_CHECKOUT_GUARD:        store.CheckoutGuard(),
			shop.APPVAR_SHOP_PAYMENT_OPTION_FILTER: store.PaymentOptionFilter(),
		}),
		django.Apps(
			session.NewAppConfig, messages.NewAppConfig, auth.NewAppConfig, admin.AdminSite,
			settings.NewAppConfig, editor.NewAppConfig, blocks.NewAppConfig,
			revisions.NewAppConfig, store.NewAppConfig, shop.NewAppConfig, migrator.NewAppConfig,
		),
	)
	if err := app.Serve(); err != nil {
		panic(err)
	}
}
```

Generate and apply migrations for all 14 shop tables (`Product`, `Category`, `SupplierModel`, `Cart`, `CartItem`, `Customer`, `ProviderAccount`, `Order`, `OrderItem`, `OrderState`, `sqledger.Lease`, `Payment`, `Coupon`, `Redemption`) plus your custom product model:

```powershell
go run . makemigrations
go run . migrate
```

---

## Step 2: Polymorphic Products & Supplier Backends

### 2.1 Concrete `products.ProductModel` (`store/models.go`)

Embed `*products.Product` via `fields.Embed` and implement `ProductPrice(ctx) price.Money`. Register `&DigitalProduct{}` in your app's `ModelObjects` so `orders.CreateOrderFromCart` snapshots both the base `Product` and concrete `DigitalProduct` into `OrderItem.Product`.

```go
package store

import (
	"context"

	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/queries/src/fields"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"golang.org/x/text/currency"
)

type DigitalProduct struct {
	*products.Product
	SKU         string `json:"sku"`
	MaxPerOrder int    `json:"max_per_order"`
	HighValue   bool   `json:"high_value"`
}

func (p *DigitalProduct) ProductPrice(ctx context.Context) price.Money {
	if p.DiscountPrice.IsPositive() {
		return price.Money{Amount: p.DiscountPrice, Currency: currency.EUR}
	}
	return price.Money{Amount: p.Price, Currency: currency.EUR}
}

func (p *DigitalProduct) FieldDefs(ctx context.Context) attrs.Definitions {
	if p.Product == nil {
		p.Product = &products.Product{Instance: p}
	} else if p.Product.Instance == nil {
		p.Product.Instance = p
	}
	return attrs.Make[*DigitalProduct, any](ctx, p,
		fields.Embed(ctx, &p.Product, fields.EmbedOptions{
			EmbedFields: []any{
				"ID", "Image", "Title", "Slug", "Editor", "Category",
				"Supplier", "Price", "AdditionalFee", "TaxRate", "DiscountPrice", "Ranking",
			},
		}),
		attrs.NewField(p, "SKU", &attrs.Config{MaxLength: 64}),
		attrs.NewField(p, "MaxPerOrder", &attrs.Config{Blank: true, Default: 5}),
		attrs.NewField(p, "HighValue", &attrs.Config{Blank: true}),
	)
}
```

> [!NOTE]
> When seeding a product in code, set `spec.Product.Instance = spec`, insert `spec` (`queries.GetQuerySet(&DigitalProduct{}).Create(spec)`), then insert `queries.GetQuerySet(&products.Product{}).ExplicitSave().Create(spec.Product)`.

### 2.2 Supplier Backends & Capabilities (`store/suppliers.go`)

`&orders.Supplier{...}` implements `orders.SupplierBackend` plus optional `PrecheckSupplierBackend` (`PrecheckItem`, run before PSP checkout opens), `CancelableSupplierBackend` (`CancelItem`), and `BalanceSupplierBackend` (`GetBalance`). `OrderBlockType` + `OrderIsAccepted` (`CompleteOrderItem`) persist structured delivery credentials (`*blocks.StructBlockValue`) onto `OrderItem.SupplierData`:

```go
package store

import (
	"context"
	"fmt"

	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/blocks"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/shopspring/decimal"
	"golang.org/x/text/currency"
)

var voucherBlock = func() *blocks.StructBlock {
	b := blocks.NewStructBlock()
	b.AddField("code", blocks.CharBlock())
	b.AddField("serial", blocks.CharBlock())
	return b
}()

func RegisterSuppliers() {
	orders.RegisterSupplier(&orders.Supplier{
		Order:        10,
		Name:         "game_voucher",
		TextLabel:    trans.S("Game Voucher Supplier"),
		ProductModel: func(ctx context.Context) products.ProductModel { return &DigitalProduct{} },
		AddPanel:     func(ctx context.Context) []panels.Panel { return (&products.Product{}).AddPanels(ctx) },
		EditPanel:    func(ctx context.Context) []panels.Panel { return (&products.Product{}).EditPanels(ctx) },
		OrderBlockType: func(ctx context.Context, _ *orders.Order, _ *orders.OrderItem) (blocks.Block, error) {
			return voucherBlock, nil
		},
		// PrecheckSupplierBackend: blocks checkout before contacting PSP if quantity exceeds cap
		PrecheckItem: func(ctx context.Context, prod *products.Product, spec products.ProductModel, amount int) error {
			if dp, ok := spec.(*DigitalProduct); ok && dp != nil && dp.MaxPerOrder > 0 && amount > dp.MaxPerOrder {
				return fmt.Errorf("%s allows at most %d per order", prod.Title, dp.MaxPerOrder)
			}
			return nil
		},
		// CompleteOrderItem: idempotent credential issuance (use item.ID as upstream idempotency key)
		OrderIsAccepted: func(ctx context.Context, order *orders.Order, item *orders.OrderItem) (*blocks.StructBlockValue, error) {
			id := item.ID.String()
			return blocks.NewBlockValue(voucherBlock, map[string]any{
				"code":   "VCHR-" + id[len(id)-8:],
				"serial": "SN-" + id[:8],
			}), nil
		},
		// CancelableSupplierBackend & BalanceSupplierBackend
		CancelItem: func(ctx context.Context, order *orders.Order, item *orders.OrderItem) error { return nil },
		GetBalance: func(ctx context.Context) ([]price.Money, error) {
			return []price.Money{{Amount: decimal.RequireFromString("2500.00"), Currency: currency.EUR}}, nil
		},
	})
}
```

Sync code-registered suppliers into `orders.SupplierModel` via CLI (`go run . sync-suppliers`) or in a startup transaction (`orders.SuppliersQuery().WithContext(ctx).Sync()`).

---

## Step 3: Multi-Method & Multi-Currency Payment Providers (PSPs)

`&payments.PSP{...}` keeps credentials, supported currencies (`Currencies` / `CurrencySupporter`), and dynamic method catalogs (`Methods` / `MethodCatalogBackend`) in Go code, while `payments.ProviderAccount` only stores `(ID, InternalName, Enabled)` in SQL.

- `GET /api/payments/options` expands `Methods` into per-method quotes (`FixedFee` + `PercentageFee`), automatically hiding methods whose `MinAmount` / `MaxAmount` bounds exclude the cart subtotal.
- `CreatePayment` runs **outside** any DB transaction before an order row is created; use `req.AttemptID` for idempotency.
- `HandleWebhook` receives `req.AttemptID` pre-parsed from `/api/payments/webhook/<<account>>/<<payment>>`.
- Implementing `payments.Refunder` and `payments.Canceller` unlocks `payments.Refund` and `payments.Cancel`.

```go
package paymentproviders

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	"github.com/Nigel2392/go-django/contrib/shop/core/util/paystate"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/shopspring/decimal"
	"golang.org/x/text/currency"
)

func init() {
	gw := &demoPSP{txns: make(map[string]payments.PaymentStatus)}

	payments.RegisterProvider(&payments.PSP{
		Order:      10,
		Name:       "demo_psp",
		TextLabel:  trans.S("Demo Multi-PSP"),
		Currencies: []currency.Unit{currency.EUR, currency.USD},
		Methods: func(ctx context.Context, subtotal price.Money) ([]payments.PaymentMethodSpec, error) {
			return []payments.PaymentMethodSpec{
				{Code: "ideal", Label: "iDEAL", MinAmount: decimal.NewFromInt(1), MaxAmount: decimal.NewFromInt(5000), FixedFee: decimal.RequireFromString("0.29")},
				{Code: "card", Label: "Card", MinAmount: decimal.NewFromInt(1), MaxAmount: decimal.NewFromInt(2500), FixedFee: decimal.RequireFromString("0.25"), PercentageFee: decimal.RequireFromString("1.90")},
				{Code: "paypal", Label: "PayPal", MinAmount: decimal.NewFromInt(5), MaxAmount: decimal.NewFromInt(1500), FixedFee: decimal.RequireFromString("0.35"), PercentageFee: decimal.RequireFromString("2.90")},
			}, nil
		},
		Factory: func(ctx context.Context, _ *payments.ProviderAccount) (payments.Provider, error) { return gw, nil },
	})
}

type demoPSP struct {
	mu   sync.RWMutex
	txns map[string]payments.PaymentStatus
}

func (g *demoPSP) CreatePayment(ctx context.Context, req payments.CreatePaymentRequest) (payments.Checkout, error) {
	ref := "psp_" + req.AttemptID.String()
	g.mu.Lock()
	st, ok := g.txns[ref]
	if !ok {
		st = payments.PaymentStatus{ProviderRef: ref, State: paystate.STATUS_PENDING, Amount: req.Amount}
		g.txns[ref] = st
	}
	g.mu.Unlock()
	return payments.Checkout{
		PaymentStatus: st,
		URL:           fmt.Sprintf("https://psp.example.com/pay/%s?method=%s", ref, req.Method),
	}, nil
}

func (g *demoPSP) GetPayment(ctx context.Context, ref string) (payments.PaymentStatus, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if st, ok := g.txns[ref]; ok {
		return st, nil
	}
	return payments.PaymentStatus{}, fmt.Errorf("unknown ref %q", ref)
}

func (g *demoPSP) HandleWebhook(ctx context.Context, req payments.WebhookRequest) (payments.WebhookResult, error) {
	var body struct {
		ProviderRef string            `json:"provider_ref"`
		State       paystate.PayState `json:"state"`
		Secret      string            `json:"secret"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil || body.Secret != "whsec_demo" {
		return payments.WebhookResult{}, payments.ErrInvalidWebhook
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.txns[body.ProviderRef]
	if !ok {
		return payments.WebhookResult{}, payments.ErrInvalidWebhook
	}
	st.State = body.State
	g.txns[body.ProviderRef] = st
	return payments.WebhookResult{AttemptID: req.AttemptID, Payment: st}, nil
}

func (g *demoPSP) RefundPayment(ctx context.Context, req payments.RefundRequest) (payments.RefundResult, error) {
	return payments.RefundResult{ProviderRef: req.ProviderRef + "_rfnd_" + req.RequestID}, nil
}

func (g *demoPSP) CancelPayment(ctx context.Context, req payments.CancelRequest) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if st, ok := g.txns[req.ProviderRef]; ok {
		st.State = paystate.STATUS_CANCEL
		g.txns[req.ProviderRef] = st
	}
	return nil
}
```

Sync accounts via CLI (`go run . sync-psp`) or `payments.ProvidersQuery().WithContext(ctx).Sync()`.

---

## Step 4: Zero-Effort Storefront Checkout & Optional Hooks

`shop.NewAppConfig()` mounts all public JSON endpoints automatically:

- **Carts & Coupons**: `GET /api/carts`, `POST /api/carts/clear`, `POST /api/carts/customer`, `POST /api/carts/items/add`, `POST /api/carts/items/remove`, `POST /api/coupons/redeem`.
- **Options & Checkout**: `GET /api/payments/options` and always-JSON `POST /api/payments/checkout` returning `PaymentCheckoutResponse` (`{ order_id, payment_id, method, state, redirect_url, free }`). When a 100% coupon zeros the cart, `options` returns `no_payment_required: true` and `checkout` (`{ "account_id": "" }`) creates a free order and returns `free: true` + `redirect_url` to your `SHOP_CHECKOUT_RETURN_PATH`.

### 4.1 `ShopController` HTML & TypeScript

Mount `/static/shop/public/js/index.js` (`contrib/shop/assets/static_src/public/controller.ts`) on `data-controller="shop"`:

```html
<div id="shop"
     data-controller="shop"
     data-shop-get-cart-url-value="{{ url "api:carts" }}"
     data-shop-clear-cart-url-value="{{ url "api:carts:clear" }}"
     data-shop-set-customer-url-value="{{ url "api:carts:customer" }}"
     data-shop-add-cart-item-url-value="{{ url "api:carts:add_item" }}"
     data-shop-remove-cart-item-url-value="{{ url "api:carts:remove_item" }}"
     data-shop-redeem-coupon-url-value="{{ url "api:coupons:redeem" }}"
     data-shop-payment-options-url-value="{{ url "api:payments:options" }}"
     data-shop-checkout-url-value="{{ url "api:payments:checkout" }}"
     data-shop-csrf-token-value="{{ csrf_token }}">
</div>
<script defer src="{{ static "shop/public/js/index.js" }}"></script>
```

```ts
import type { ShopController } from "./controller";
import { isErrorResponse } from "./api/types";

const el = document.getElementById("shop") as HTMLElement & { SHOP: ShopController };

await el.SHOP.addCartItem({ product_id: productId, amount: 1 });
await el.SHOP.setCustomer({ email: "buyer@example.com", first_name: "Ada", last_name: "Lovelace" });
await el.SHOP.redeemCoupon({ coupon_code: "SAVE10" });

const opts = await el.SHOP.paymentOptions();
if (!isErrorResponse(opts) && opts.data.length > 0) {
    const choice = opts.data[0];
    const res = await el.SHOP.checkout({
        account_id: choice.no_payment_required ? "" : choice.account_id,
        method: choice.method,
    });
    if (!isErrorResponse(res)) {
        window.location.assign(res.data.redirect_url);
    }
}
```

### 4.2 Policy Hooks Without Custom Checkout Views (`store/hooks.go`)

Wire `public.PaymentOptionFilter` (`APPVAR_SHOP_PAYMENT_OPTION_FILTER`) and `orders.CheckoutGuard` (`APPVAR_SHOP_CHECKOUT_GUARD`) to enforce method/velocity/domain rules cleanly:

```go
package store

import (
	"context"
	"errors"
	"strings"

	"github.com/Nigel2392/go-django/contrib/shop/models/carts"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	"github.com/Nigel2392/go-django/contrib/shop/views/public"
	"github.com/shopspring/decimal"
)

func PaymentOptionFilter() public.PaymentOptionFilter {
	capAmt := decimal.NewFromInt(100)
	return public.PaymentOptionFilterFunc(func(_ context.Context, _ *carts.CartRow, _ *payments.ProviderAccount, opt public.PaymentOption) bool {
		return !(opt.Method == "paypal" && opt.Subtotal.GreaterThan(capAmt))
	})
}

func CheckoutGuard() orders.CheckoutGuard {
	maxOrder := decimal.NewFromInt(500)
	return orders.CheckoutGuardFunc(func(_ context.Context, chk orders.CheckoutContext) error {
		if chk.Customer != nil && chk.Customer.Email != nil && strings.HasSuffix(chk.Customer.Email.Address, "@blocked.example") {
			return errors.New("email domain blocked")
		}
		if chk.Subtotal.Amount.GreaterThan(maxOrder) {
			return errors.New("checkout exceeds 500.00 spend limit")
		}
		return nil
	})
}
```

---

## Step 5: Developer-Controlled Order Acceptance & Strictly Manual Refunds

`contrib/shop` never auto-accepts orders and **never** auto-refunds rejected payments. Route `payments.Signals.Start` (paid initial states & `CreateFreePayment`) and `payments.Signals.Update` (webhook/`Refresh` transitions) to one handler implementing your 3-way risk decision:

```go
package store

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/Nigel2392/go-django/contrib/shop/core/shared/signals"
	"github.com/Nigel2392/go-django/contrib/shop/core/util/paystate"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/mux/v2"
)

func RegisterSignals() {
	ctx := context.Background()
	_, _ = payments.Signals.Start.Listen(ctx, func(ctx context.Context, _ signals.Signal[payments.PaymentStartedSignal], s payments.PaymentStartedSignal) error {
		return onPayment(ctx, s.Payment, s.Request)
	})
	_, _ = payments.Signals.Update.Listen(ctx, func(ctx context.Context, _ signals.Signal[payments.PaymentUpdatedSignal], s payments.PaymentUpdatedSignal) error {
		return onPayment(ctx, s.Payment, s.Request)
	})
	_, _ = orders.Signals.Completed.Listen(ctx, onOrderCompleted)
}

func onPayment(ctx context.Context, p *payments.Payment, req *http.Request) error {
	if p == nil || (p.State != paystate.STATUS_PAID && !p.IsFreeCheckout()) {
		return nil
	}
	orderID, _ := attrs.PrimaryKey(p.Order).(drivers.ULID)
	row, err := orders.Query().WithContext(ctx).Select("*", "Customer.*").Filter("ID", orderID).Get()
	if err != nil || row.Object.State != orders.OrderStatePending {
		return err
	}

	email := ""
	if row.Object.Customer != nil && row.Object.Customer.Email != nil {
		email = strings.ToLower(row.Object.Customer.Email.Address)
	}

	switch {
	case strings.Contains(email, "fraud@"):
		// 1. Reject: releases coupon reservations; strictly ZERO automatic PSP refund!
		_, err = orders.Reject(ctx, orderID, req)
		return err
	case strings.Contains(email, "review@"):
		// 2. Hold (gray zone): stays OrderStatePending until Support approves or rejects
		return nil
	default:
		// 3. Accept: marks OrderStateAccepted & enqueues items into orders.Ledger
		if _, _, err := orders.Accept(ctx, orderID, req); err != nil {
			return err
		}
		_, err = orders.EnqueueOrderItems(ctx, orderID)
		return err
	}
}

// Manual Support Refund handler (POST /orders/<<id>>/refund) — called ONLY by explicit staff action
func SupportRefundHandler(w http.ResponseWriter, r *http.Request) {
	var paymentID drivers.ULID
	if err := paymentID.UnmarshalText([]byte(r.PostFormValue("payment_id"))); err != nil {
		http.Error(w, "invalid payment ID", http.StatusBadRequest)
		return
	}
	row, err := queries.GetQuerySet(&payments.Payment{}).WithContext(r.Context()).Filter("ID", paymentID).Get()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	pay := row.Object
	reqID := fmt.Sprintf("manual-refund-%s-%s", pay.ID, pay.RefundedAmount.StringFixed(2))
	// Must run outside an open DB transaction; reqID guarantees idempotency
	if _, err := payments.Refund(r.Context(), pay.ID, reqID, pay.Amount.Sub(pay.RefundedAmount)); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	http.Redirect(w, r, "/orders/"+mux.Vars(r).Get("id"), http.StatusSeeOther)
}
```

---

## Step 6: Running Your Own Fulfillment Ledger Worker & Completing Orders

You own running the worker that drains `orders.Ledger` (`*sqledger.Ledger[*orders.OrderItem]`, or calling `orders.FulfillItem(ctx, itemID)` directly). Once every line on an accepted order has `Complete == true`, calling `orders.TryComplete(ctx, orderID)` atomically sets `Completed = true` and `Processed = true`, counts coupons via `orders.ReconcileCouponRedemptions`, and fires `orders.Signals.Completed`:

```go
package store

import (
	"context"
	"fmt"
	"time"

	"github.com/Nigel2392/go-django/contrib/blocks"
	"github.com/Nigel2392/go-django/contrib/shop/core/ledger"
	"github.com/Nigel2392/go-django/contrib/shop/core/ledger/sqledger"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/signals"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/logger"
)

func StartWorker(ctx context.Context, interval time.Duration) error {
	raw, err := ledger.Ledgers.Get[*orders.OrderItem](ctx, orders.Ledger)
	if err != nil {
		return err
	}
	sqlLedger := raw.(*sqledger.Ledger[*orders.OrderItem])
	baseWork := sqlLedger.Work
	sqlLedger.Work = func(wCtx context.Context, item *orders.OrderItem, state ledger.TaskState) error {
		if err := baseWork(wCtx, item, state); err != nil {
			return err
		}
		row, err := queries.GetQuerySet(&orders.OrderItem{}).WithContext(wCtx).Select("ID", "Order").Filter("ID", item.ID).Get()
		if err != nil || row.Object.Order == nil {
			return err
		}
		_, err = orders.TryComplete(wCtx, row.Object.Order.ID)
		return err
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for ctx.Err() == nil {
			_ = sqlLedger.RunInSchedule(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return nil
}

func onOrderCompleted(ctx context.Context, _ signals.Signal[orders.OrderCompletedSignal], sig orders.OrderCompletedSignal) error {
	items, err := queries.GetQuerySet(&orders.OrderItem{}).WithContext(ctx).Filter("Order", sig.Order.ID).All()
	if err != nil {
		return err
	}
	for _, row := range items {
		var code any
		if row.Object.SupplierData != nil {
			if b, ok := row.Object.SupplierData.V["code"].(blocks.BoundBlockValue); ok {
				code = b.Data()
			}
		}
		logger.Infof("Delivering order %s to %v: code=%v", sig.Order.ID, sig.Order.Customer.Email, fmt.Sprint(code))
	}
	return nil
}
```

---

## Further Reference

- **Live Walkthrough**: [`examples/commerce/tutorial/README.md`](../../../examples/commerce/tutorial/README.md)
- **Reference Guides**: [Configuration & Models](./configuration-and-models.md) · [Suppliers](./suppliers.md) · [Payments & Checkout](./payments-and-checkout.md) · [HTTP API](./http-api.md) · [Frontend API](./frontend-api.md) · [Coupons](./coupons.md) · [Signals & Order Flow](./signals-and-order-flow.md)
