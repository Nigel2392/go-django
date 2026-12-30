package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Nigel2392/go-django/contrib/shop/core/util/paystate"
	"github.com/Nigel2392/go-django/contrib/shop/models/coupons"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/examples/commerce/src/store/paymentproviders"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	qerrors "github.com/Nigel2392/go-django/queries/src/drivers/errors"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/mux/v2"
	"github.com/shopspring/decimal"
)

func storefrontPage(w http.ResponseWriter, r *http.Request) {
	baseRows, err := queries.GetQuerySet(&products.Product{}).WithContext(r.Context()).OrderBy("ID").All()
	if err != nil {
		serverError(w, err)
		return
	}
	specRows, err := queries.GetQuerySet(&DigitalProduct{}).WithContext(r.Context()).All()
	if err != nil {
		serverError(w, err)
		return
	}
	specs := make(map[drivers.ULID]*DigitalProduct, len(specRows))
	for _, row := range specRows {
		specs[row.Object.ID] = row.Object
	}
	catalog := make([]*DigitalProduct, 0, len(baseRows))
	for _, row := range baseRows {
		if sp := specs[row.Object.ID]; sp != nil {
			sp.Product = row.Object
			catalog = append(catalog, sp)
		}
	}
	page := ctx.RequestContext(r)
	page.Set("Products", catalog)
	page.Set("HostedOrigin", paymentproviders.HostedOrigin)
	if err := tpl.FRender(w, page, "store", "store/checkout.tmpl"); err != nil {
		serverError(w, err)
	}
}

func checkoutReturn(w http.ResponseWriter, r *http.Request) {
	var orderID drivers.ULID
	if err := orderID.UnmarshalText([]byte(r.URL.Query().Get("order_id"))); err != nil || orderID.IsZero() {
		http.Redirect(w, r, django.Reverse("store:home"), http.StatusSeeOther)
		return
	}
	_ = DrainFulfillmentQueue(r.Context())
	http.Redirect(w, r, django.Reverse("store:order", orderID), http.StatusSeeOther)
}

func orderPage(w http.ResponseWriter, r *http.Request) {
	order, payment := loadOrderAndPayment(w, r)
	if order == nil {
		return
	}
	lines, err := queries.GetQuerySet(&orders.OrderItem{}).WithContext(r.Context()).Filter("Order", order.ID).OrderBy("ID").All()
	if err != nil {
		serverError(w, err)
		return
	}
	codes := make(map[drivers.ULID]map[string]string, len(lines))
	for _, row := range lines {
		codes[row.Object.ID] = ExtractSupplierData(row.Object)
	}
	redemptions, err := queries.GetQuerySet(&coupons.Redemption{}).WithContext(r.Context()).Select("*", "Coupon.*").Filter("Order", order.ID).All()
	if err != nil {
		serverError(w, err)
		return
	}

	refundable := payment.Amount.Sub(payment.RefundedAmount)
	settled := payment.State == paystate.STATUS_PAID || payment.State == paystate.STATUS_PARTIAL_REFUND ||
		payment.State == paystate.STATUS_REFUND || payment.IsFreeCheckout()

	page := ctx.RequestContext(r)
	page.Set("Order", order)
	page.Set("Payment", payment)
	page.Set("Lines", lines)
	page.Set("Codes", codes)
	page.Set("Redemptions", redemptions)
	page.Set("Refundable", refundable)
	page.Set("CanPendingActions", payment.State == paystate.STATUS_PENDING)
	page.Set("CanDecide", order.State == orders.OrderStatePending && !order.Completed && settled)
	page.Set("CanRefund", !payment.IsFreeCheckout() && (payment.State == paystate.STATUS_PAID || payment.State == paystate.STATUS_PARTIAL_REFUND) && refundable.IsPositive())
	page.Set("DeliveredTo", CompletedRecipient(order.ID))
	if err := tpl.FRender(w, page, "store", "store/order.tmpl"); err != nil {
		serverError(w, err)
	}
}

func simulateWebhook(w http.ResponseWriter, r *http.Request) {
	order, payment := loadOrderAndPayment(w, r)
	if order == nil {
		return
	}
	webhookURL, body, sig, err := PSP.SettleWebhook(payment.ID, paystate.STATUS_PAID)
	if err == nil {
		err = DispatchSignedWebhook(webhookURL, body, sig, r.Host)
	}
	if err != nil {
		serverError(w, err)
		return
	}
	_ = DrainFulfillmentQueue(r.Context())
	http.Redirect(w, r, django.Reverse("store:order", order.ID), http.StatusSeeOther)
}

func DispatchSignedWebhook(webhookURL string, body []byte, sig string, fallbackHost string) error {
	u, err := url.Parse(webhookURL)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, u.RequestURI(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Host = u.Host
	if req.Host == "" {
		req.Host = fallbackHost
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(paymentproviders.SignatureHeader, sig)

	rec := &statusRecorder{header: make(http.Header), code: http.StatusOK}
	django.RequestSignalMiddleware(django.Global.Mux).ServeHTTP(rec, req)
	if rec.code < 200 || rec.code >= 300 {
		return fmt.Errorf("webhook %s returned %d: %s", u.Path, rec.code, strings.TrimSpace(rec.body.String()))
	}
	return nil
}

func supportAccept(w http.ResponseWriter, r *http.Request) {
	if order, _ := loadOrderAndPayment(w, r); order != nil {
		if _, _, err := orders.Accept(r.Context(), order.ID, r); err == nil {
			_, _ = orders.EnqueueOrderItems(r.Context(), order.ID)
			NudgeFulfillmentWorker()
			_ = DrainFulfillmentQueue(r.Context())
		}
		http.Redirect(w, r, django.Reverse("store:order", order.ID), http.StatusSeeOther)
	}
}

func supportReject(w http.ResponseWriter, r *http.Request) {
	if order, _ := loadOrderAndPayment(w, r); order != nil {
		_, _ = orders.Reject(r.Context(), order.ID, r)
		http.Redirect(w, r, django.Reverse("store:order", order.ID), http.StatusSeeOther)
	}
}

func supportRefund(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if order, payment := loadOrderAndPayment(w, r); order != nil {
		if amount, err := decimal.NewFromString(strings.TrimSpace(r.PostForm.Get("amount"))); err == nil && amount.IsPositive() {
			reqID := fmt.Sprintf("refund-%s-%d", payment.ID, time.Now().UnixNano())
			_, _ = payments.Refund(r.Context(), payment.ID, reqID, amount)
		}
		http.Redirect(w, r, django.Reverse("store:order", order.ID), http.StatusSeeOther)
	}
}

func supportCancelPayment(w http.ResponseWriter, r *http.Request) {
	if order, payment := loadOrderAndPayment(w, r); order != nil {
		_ = payments.Cancel(r.Context(), payment.ID, "cancel-"+payment.ID.String())
		http.Redirect(w, r, django.Reverse("store:order", order.ID), http.StatusSeeOther)
	}
}

func loadOrderAndPayment(w http.ResponseWriter, r *http.Request) (*orders.Order, *payments.Payment) {
	var id drivers.ULID
	if err := id.UnmarshalText([]byte(mux.Vars(r).Get("id"))); err != nil || id.IsZero() {
		http.NotFound(w, r)
		return nil, nil
	}
	ordRow, err := orders.Query().WithContext(r.Context()).Select("*", "Customer.*").Filter("ID", id).Get()
	if errors.Is(err, qerrors.NoRows) {
		http.NotFound(w, r)
		return nil, nil
	}
	if err != nil {
		serverError(w, err)
		return nil, nil
	}
	payRow, err := queries.GetQuerySet(&payments.Payment{}).WithContext(r.Context()).Filter("Order", id).OrderBy("-CreatedAt", "-ID").First()
	if err != nil {
		serverError(w, err)
		return nil, nil
	}
	w.Header().Set("Cache-Control", "no-store")
	return ordRow.Object, payRow.Object
}

func serverError(w http.ResponseWriter, err error) {
	logger.Error(context.Background(),

		err)
	http.Error(w, "Internal store error", http.StatusInternalServerError)
}

type statusRecorder struct {
	header http.Header
	body   bytes.Buffer
	code   int
}

func (r *statusRecorder) Header() http.Header         { return r.header }
func (r *statusRecorder) WriteHeader(code int)        { r.code = code }
func (r *statusRecorder) Write(b []byte) (int, error) { return r.body.Write(b) }
