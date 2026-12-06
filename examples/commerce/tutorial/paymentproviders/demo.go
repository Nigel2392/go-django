package paymentproviders

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	"github.com/Nigel2392/go-django/contrib/shop/core/util/paystate"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/shopspring/decimal"
	"golang.org/x/text/currency"
)

const (
	DriverName      = "payvault"
	SignatureHeader = "X-PayVault-Signature"
	HostedOrigin    = "https://checkout.payvault.example"
)

var (
	_ payments.Provider  = (*DemoPSP)(nil)
	_ payments.Refunder  = (*DemoPSP)(nil)
	_ payments.Canceller = (*DemoPSP)(nil)
)

type session struct {
	AttemptID  drivers.ULID
	WebhookURL string
	Status     payments.PaymentStatus
	Refunded   decimal.Decimal
}

// DemoPSP is an in-memory multi-currency, multi-method payment provider for the tutorial.
type DemoPSP struct {
	mu       sync.Mutex
	secret   []byte
	sessions map[string]*session
}

func RegisterPayVault(secret string) *DemoPSP {
	psp := &DemoPSP{secret: []byte(secret), sessions: make(map[string]*session)}
	payments.RegisterProvider(&payments.PSP{
		Name:       DriverName,
		TextLabel:  func(context.Context) string { return "PayVault" },
		Currencies: []currency.Unit{currency.EUR, currency.USD},
		Methods: func(context.Context, price.Money) ([]payments.PaymentMethodSpec, error) {
			return []payments.PaymentMethodSpec{
				{Code: "ideal", Label: "iDEAL Bank Transfer", FixedFee: decimal.RequireFromString("0.29"), MinAmount: decimal.NewFromInt(1), MaxAmount: decimal.NewFromInt(5000)},
				{Code: "card", Label: "Credit / Debit Card", FixedFee: decimal.RequireFromString("0.25"), PercentageFee: decimal.RequireFromString("1.50"), MinAmount: decimal.NewFromInt(1), MaxAmount: decimal.NewFromInt(2500)},
				{Code: "paypal", Label: "PayPal Wallet", FixedFee: decimal.RequireFromString("0.35"), PercentageFee: decimal.RequireFromString("2.90"), MinAmount: decimal.NewFromInt(5), MaxAmount: decimal.NewFromInt(150)},
			}, nil
		},
		Factory: func(context.Context, *payments.ProviderAccount) (payments.Provider, error) { return psp, nil },
	})
	return psp
}

func (d *DemoPSP) CreatePayment(_ context.Context, req payments.CreatePaymentRequest) (payments.Checkout, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	ref := "pv_" + req.AttemptID.String()
	url := HostedOrigin + "/pay/" + req.AttemptID.String()
	if s, ok := d.sessions[ref]; ok {
		return payments.Checkout{PaymentStatus: s.Status, URL: url}, nil
	}
	s := &session{
		AttemptID:  req.AttemptID,
		WebhookURL: req.WebhookURL,
		Status:     payments.PaymentStatus{ProviderRef: ref, State: paystate.STATUS_PENDING, Amount: req.Amount},
	}
	d.sessions[ref] = s
	return payments.Checkout{PaymentStatus: s.Status, URL: url}, nil
}

func (d *DemoPSP) GetPayment(_ context.Context, ref string) (payments.PaymentStatus, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s, ok := d.sessions[ref]
	if !ok {
		return payments.PaymentStatus{}, fmt.Errorf("unknown payment %q", ref)
	}
	return s.Status, nil
}

func (d *DemoPSP) HandleWebhook(_ context.Context, req payments.WebhookRequest) (payments.WebhookResult, error) {
	sig, err := hex.DecodeString(req.Header.Get(SignatureHeader))
	if err != nil || !hmac.Equal(sig, d.sign(req.Body)) {
		return payments.WebhookResult{}, payments.ErrInvalidWebhook
	}
	var payload struct {
		ProviderRef string `json:"provider_ref"`
	}
	if err := json.Unmarshal(req.Body, &payload); err != nil {
		return payments.WebhookResult{}, payments.ErrInvalidWebhook
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	ref := payload.ProviderRef
	if !req.AttemptID.IsZero() {
		ref = "pv_" + req.AttemptID.String()
	}
	s, ok := d.sessions[ref]
	if !ok {
		return payments.WebhookResult{}, payments.ErrInvalidWebhook
	}
	return payments.WebhookResult{AttemptID: s.AttemptID, Payment: s.Status}, nil
}

func (d *DemoPSP) RefundPayment(_ context.Context, req payments.RefundRequest) (payments.RefundResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s, ok := d.sessions[req.ProviderRef]
	if !ok {
		return payments.RefundResult{}, fmt.Errorf("unknown payment %q", req.ProviderRef)
	}
	next := s.Refunded.Add(req.Amount.Amount)
	if next.GreaterThan(s.Status.Amount.Amount) {
		return payments.RefundResult{}, errors.New("refund exceeds settled amount")
	}
	s.Refunded = next
	s.Status.State = paystate.STATUS_PARTIAL_REFUND
	if next.Equal(s.Status.Amount.Amount) {
		s.Status.State = paystate.STATUS_REFUND
	}
	return payments.RefundResult{ProviderRef: "re_" + req.RequestID}, nil
}

func (d *DemoPSP) CancelPayment(_ context.Context, req payments.CancelRequest) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	s, ok := d.sessions[req.ProviderRef]
	if !ok {
		return fmt.Errorf("unknown payment %q", req.ProviderRef)
	}
	s.Status.State = paystate.STATUS_CANCEL
	return nil
}

// SettleWebhook updates the PSP-side state and returns a signed webhook payload for session.WebhookURL.
func (d *DemoPSP) SettleWebhook(attemptID drivers.ULID, state paystate.PayState) (webhookURL string, body []byte, sig string, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s, ok := d.sessions["pv_"+attemptID.String()]
	if !ok {
		return "", nil, "", fmt.Errorf("unknown attempt %s", attemptID)
	}
	s.Status.State = state
	body, err = json.Marshal(map[string]string{"provider_ref": s.Status.ProviderRef})
	return s.WebhookURL, body, hex.EncodeToString(d.sign(body)), err
}

func (d *DemoPSP) sign(body []byte) []byte {
	mac := hmac.New(sha256.New, d.secret)
	mac.Write(body)
	return mac.Sum(nil)
}
