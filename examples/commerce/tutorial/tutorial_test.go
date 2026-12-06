package main

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	"github.com/Nigel2392/go-django/contrib/shop/core/util/paystate"
	"github.com/Nigel2392/go-django/contrib/shop/models/carts"
	"github.com/Nigel2392/go-django/contrib/shop/models/coupons"
	"github.com/Nigel2392/go-django/contrib/shop/models/customers"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/contrib/shop/views/public"
	"github.com/Nigel2392/go-django/examples/commerce/tutorial/paymentproviders"
	"github.com/Nigel2392/go-django/examples/commerce/tutorial/store"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	django "github.com/Nigel2392/go-django/src"
	"github.com/shopspring/decimal"
	"golang.org/x/text/currency"
)

type muxTransport struct{ h http.Handler }

func (m muxTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	m.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func TestTutorialSmoke(t *testing.T) {
	drivers.LOG_SQL_QUERIES = false
	db, err := drivers.Open(context.Background(), "sqlite3", "file:tutorial_smoke?mode=memory&cache=shared&_foreign_keys=on",
		drivers.SQLDBOption(func(_ string, db *sql.DB) error {
			db.SetMaxOpenConns(1)
			return nil
		}),
	)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	django.Global = nil
	app, err := newTutorialApp(db, "8081")
	if err != nil {
		t.Fatalf("init tutorial app: %v", err)
	}

	const baseURL = "http://127.0.0.1:8081"
	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar:       jar,
		Transport: muxTransport{h: django.RequestSignalMiddleware(app.Mux)},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	ctx := context.Background()
	steamRow, err := queries.GetQuerySet(&products.Product{}).WithContext(ctx).Filter("Slug", "steam-wallet-20").Get()
	if err != nil {
		t.Fatalf("load steam product: %v", err)
	}
	psnRow, err := queries.GetQuerySet(&products.Product{}).WithContext(ctx).Filter("Slug", "psn-pro-card-100").Get()
	if err != nil {
		t.Fatalf("load psn product: %v", err)
	}
	steamSpec, err := queries.GetQuerySet(&store.DigitalProduct{}).WithContext(ctx).Filter("ID", steamRow.Object.ID).Get()
	if err != nil {
		t.Fatalf("load steam spec: %v", err)
	}
	accountRow, err := queries.GetQuerySet(&payments.ProviderAccount{}).WithContext(ctx).Filter("InternalName", paymentproviders.DriverName).Get()
	if err != nil {
		t.Fatalf("load provider account: %v", err)
	}
	save10Row, err := queries.GetQuerySet(&coupons.Coupon{}).WithContext(ctx).Filter("Code", "SAVE10").Get()
	if err != nil {
		t.Fatalf("load coupon: %v", err)
	}

	// 1. Verify multi-currency & multi-method PSP + Supplier capabilities + Hooks
	backend, ok := payments.RetrieveProvider(paymentproviders.DriverName)
	if !ok || !payments.BackendSupportsCurrency(ctx, backend, currency.EUR) || !payments.BackendSupportsCurrency(ctx, backend, currency.USD) {
		t.Fatalf("expected PayVault PSP to support EUR and USD")
	}
	methods, hasCatalog, err := payments.BackendPaymentMethods(ctx, backend, price.Money{Amount: decimal.NewFromInt(20), Currency: currency.EUR})
	if err != nil || !hasCatalog || len(methods) != 3 {
		t.Fatalf("expected 3 payment methods, got len=%d err=%v", len(methods), err)
	}
	epaySupplier, ok := orders.RetrieveSupplier(store.VoucherSupplierName)
	if !ok {
		t.Fatalf("expected epay-vouchers supplier")
	}
	if err := epaySupplier.(orders.PrecheckSupplierBackend).ValidateOrderItem(ctx, steamRow.Object, steamSpec.Object, 4); err == nil {
		t.Fatalf("expected PrecheckItem to reject qty > MaxPerOrder")
	}
	if balances, err := epaySupplier.(orders.BalanceSupplierBackend).Balance(ctx); err != nil || len(balances) == 0 {
		t.Fatalf("expected supplier float balance, err=%v", err)
	}
	blockedCust := &customers.Customer{Email: drivers.MustParseEmail("buyer@blocked.example")}
	if err := store.ValidateCheckout(ctx, orders.CheckoutContext{
		Customer: blockedCust,
		Subtotal: price.Money{Amount: decimal.NewFromInt(20), Currency: currency.EUR},
	}); err == nil {
		t.Fatalf("expected ValidateCheckout to block @blocked.example")
	}
	hvCartRow := &carts.CartRow{Items: []*carts.CartItemRow{{CartItem: &carts.CartItem{Product: psnRow.Object, Amount: 1}}}}
	if store.AllowPaymentOption(ctx, hvCartRow, accountRow.Object, public.PaymentOption{Method: "paypal"}) {
		t.Fatalf("expected AllowPaymentOption to hide paypal on high-value card")
	}

	openOrderWithPSP := func(email, method string) (*orders.Order, *payments.Payment) {
		t.Helper()
		cust, err := queries.GetQuerySet(&customers.Customer{}).WithContext(ctx).Create(&customers.Customer{
			Email: drivers.MustParseEmail(email), FirstName: "Demo", LastName: "Buyer",
		})
		if err != nil {
			t.Fatalf("create customer: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, baseURL+"/api/payments/checkout", nil).WithContext(ctx)
		ord, _, err := orders.CreateOrder(req, cust, nil, &carts.CartItem{Product: steamRow.Object, Amount: 1})
		if err != nil {
			t.Fatalf("create order: %v", err)
		}
		attemptID := drivers.NewULID()
		webhookURL := baseURL + django.Reverse("api:payments:webhook_payment", accountRow.Object.ID, attemptID)
		quote, chk, err := payments.OpenCheckoutWithOptions(ctx, payments.OpenCheckoutOptions{
			Account:    accountRow.Object,
			AttemptID:  attemptID,
			OrderID:    ord.ID,
			Method:     method,
			Subtotal:   price.Money{Amount: decimal.NewFromInt(20), Currency: currency.EUR},
			WebhookURL: webhookURL,
		})
		if err != nil {
			t.Fatalf("open checkout: %v", err)
		}
		pay, err := payments.RecordPaymentWithMethod(ctx, ord, accountRow.Object, attemptID, method, quote, chk, req)
		if err != nil {
			t.Fatalf("record payment: %v", err)
		}
		return ord, pay
	}

	// 2. Trusted checkout + pending order page renders webhook button + signed webhook -> Sift Accept + sqledger + TryComplete
	ord1, pay1 := openOrderWithPSP("alice@example.test", "ideal")
	if r, err := client.Get(baseURL + "/orders/" + ord1.ID.String()); err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("GET pending /orders/<id> status=%v err=%v", r.StatusCode, err)
	} else {
		raw, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if !strings.Contains(string(raw), "Simulate Signed PAID Webhook") {
			t.Fatalf("expected pending order page to render webhook button")
		}
	}
	whURL, whBody, whSig, err := store.PSP.SettleWebhook(pay1.ID, paystate.STATUS_PAID)
	if err != nil {
		t.Fatalf("settle webhook: %v", err)
	}
	if err := store.DispatchSignedWebhook(whURL, whBody, whSig, "127.0.0.1:8081"); err != nil {
		t.Fatalf("dispatch webhook: %v", err)
	}
	if err := store.DrainFulfillmentQueue(ctx); err != nil {
		t.Fatalf("drain worker: %v", err)
	}

	reloaded1, _ := orders.Query().WithContext(ctx).Filter("ID", ord1.ID).Get()
	if !reloaded1.Object.Completed || reloaded1.Object.State != orders.OrderStateAccepted {
		t.Fatalf("expected accepted & completed order, got state=%s completed=%v", reloaded1.Object.State, reloaded1.Object.Completed)
	}
	if store.CompletedRecipient(ord1.ID) != "alice@example.test" {
		t.Fatalf("expected Signals.Completed recipient alice@example.test")
	}
	item1, _ := queries.GetQuerySet(&orders.OrderItem{}).WithContext(ctx).Filter("Order", ord1.ID).First()
	if store.ExtractSupplierData(item1.Object)["pin_code"] == "" {
		t.Fatalf("expected issued voucher pin_code on fulfilled item")
	}
	if err := epaySupplier.(orders.CancelableSupplierBackend).CancelOrderItem(ctx, reloaded1.Object, item1.Object); err != nil || !store.IsItemRevoked(item1.Object.ID) {
		t.Fatalf("expected CancelOrderItem to revoke voucher: %v", err)
	}

	// Verify storefront and order HTML pages render cleanly.
	if r, err := client.Get(baseURL + "/"); err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("GET / status=%v err=%v", r.StatusCode, err)
	} else {
		r.Body.Close()
	}
	if r, err := client.Get(baseURL + "/orders/" + ord1.ID.String()); err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("GET /orders/<id> status=%v err=%v", r.StatusCode, err)
	} else {
		r.Body.Close()
	}

	// 3. Sift Hold ("review@...") -> stays OrderStatePending until Support POST /orders/<id>/accept
	ord2, pay2 := openOrderWithPSP("review@example.test", "card")
	whURL2, whBody2, whSig2, _ := store.PSP.SettleWebhook(pay2.ID, paystate.STATUS_PAID)
	_ = store.DispatchSignedWebhook(whURL2, whBody2, whSig2, "127.0.0.1:8081")
	ord2Held, _ := orders.Query().WithContext(ctx).Filter("ID", ord2.ID).Get()
	if ord2Held.Object.State != orders.OrderStatePending || ord2Held.Object.Completed {
		t.Fatalf("expected gray-zone order to stay pending, got %s", ord2Held.Object.State)
	}
	_, _ = client.PostForm(baseURL+"/orders/"+ord2.ID.String()+"/accept", url.Values{})
	ord2Acc, _ := orders.Query().WithContext(ctx).Filter("ID", ord2.ID).Get()
	if !ord2Acc.Object.Completed || ord2Acc.Object.State != orders.OrderStateAccepted {
		t.Fatalf("expected support accept to complete order, got state=%s completed=%v", ord2Acc.Object.State, ord2Acc.Object.Completed)
	}

	// 4. Sift Reject ("fraud@...") -> releases coupon, NO auto-refund -> manual Support Refund
	ord3, pay3 := openOrderWithPSP("fraud@example.test", "ideal")
	red3, err := queries.GetQuerySet(&coupons.Redemption{}).WithContext(ctx).Create(&coupons.Redemption{
		Coupon: save10Row.Object, Customer: ord3.Customer, Order: ord3,
		DiscountAmount: decimal.NewFromInt(10), RedeemedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("create redemption: %v", err)
	}
	whURL3, whBody3, whSig3, _ := store.PSP.SettleWebhook(pay3.ID, paystate.STATUS_PAID)
	_ = store.DispatchSignedWebhook(whURL3, whBody3, whSig3, "127.0.0.1:8081")

	rejOrd, _ := orders.Query().WithContext(ctx).Filter("ID", ord3.ID).Get()
	rejPay, _ := queries.GetQuerySet(&payments.Payment{}).WithContext(ctx).Filter("ID", pay3.ID).Get()
	rejRed, _ := queries.GetQuerySet(&coupons.Redemption{}).WithContext(ctx).Filter("ID", red3.ID).Get()
	if rejOrd.Object.State != orders.OrderStateRejected || !rejRed.Object.Invalidated {
		t.Fatalf("expected fraud order rejected & coupon released")
	}
	if rejPay.Object.State != paystate.STATUS_PAID || !rejPay.Object.RefundedAmount.IsZero() {
		t.Fatalf("expected strictly NO auto-refund on rejected order, got state=%s", rejPay.Object.State)
	}
	_, _ = client.PostForm(baseURL+"/orders/"+ord3.ID.String()+"/refund", url.Values{"amount": {"5.00"}})
	partPay, _ := queries.GetQuerySet(&payments.Payment{}).WithContext(ctx).Filter("ID", pay3.ID).Get()
	if partPay.Object.State != paystate.STATUS_PARTIAL_REFUND {
		t.Fatalf("expected partial refund state, got %s", partPay.Object.State)
	}

	// 5. Free checkout -> IsFreeCheckout() -> Sift Accept + sqledger fulfillment
	freeCust, _ := queries.GetQuerySet(&customers.Customer{}).WithContext(ctx).Create(&customers.Customer{
		Email: drivers.MustParseEmail("free@example.test"), FirstName: "Free", LastName: "User",
	})
	freeReq := httptest.NewRequest(http.MethodPost, baseURL+"/api/payments/checkout", nil).WithContext(ctx)
	freeOrd, _, err := orders.CreateOrder(freeReq, freeCust, nil, &carts.CartItem{Product: steamRow.Object, Amount: 1})
	if err != nil {
		t.Fatalf("create free order: %v", err)
	}
	freePay, err := payments.CreateFreePayment(ctx, freeOrd, currency.EUR, drivers.NewULID(), freeReq)
	if err != nil || !freePay.IsFreeCheckout() {
		t.Fatalf("create free payment: %v", err)
	}
	_ = store.DrainFulfillmentQueue(ctx)
	freeReloaded, _ := orders.Query().WithContext(ctx).Filter("ID", freeOrd.ID).Get()
	if !freeReloaded.Object.Completed {
		t.Fatalf("expected free checkout order to complete")
	}
}
