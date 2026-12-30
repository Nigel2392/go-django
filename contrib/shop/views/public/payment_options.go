package public

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/Nigel2392/go-django/contrib/shop/core/shared/api"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	"github.com/Nigel2392/go-django/contrib/shop/models/carts"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/shopspring/decimal"
	"golang.org/x/text/currency"
)

type PaymentOption struct {
	AccountID         drivers.ULID `json:"account_id"`
	Method            string       `json:"method,omitempty"`
	Label             string       `json:"label"`
	IconURL           string       `json:"icon_url,omitempty"`
	NoPaymentRequired bool         `json:"no_payment_required,omitempty"`
	price.Quote
}

// PaymentOptionFilter allows merchants to hide or restrict specific PSP accounts or payment methods
// based on the active cart (e.g. product category risk rules or spend caps).
type PaymentOptionFilter interface {
	AllowPaymentOption(ctx context.Context, cart *carts.CartRow, account *payments.ProviderAccount, option PaymentOption) bool
}

type PaymentOptionFilterFunc func(ctx context.Context, cart *carts.CartRow, account *payments.ProviderAccount, option PaymentOption) bool

func (fn PaymentOptionFilterFunc) AllowPaymentOption(ctx context.Context, cart *carts.CartRow, account *payments.ProviderAccount, option PaymentOption) bool {
	return fn(ctx, cart, account, option)
}

type paymentOptionJSON struct {
	AccountID         drivers.ULID    `json:"account_id"`
	Method            string          `json:"method,omitempty"`
	Label             string          `json:"label"`
	IconURL           string          `json:"icon_url,omitempty"`
	NoPaymentRequired bool            `json:"no_payment_required,omitempty"`
	Subtotal          decimal.Decimal `json:"subtotal"`
	Fee               decimal.Decimal `json:"fee"`
	Total             decimal.Decimal `json:"total"`
	Currency          string          `json:"currency"`
}

func (o PaymentOption) MarshalJSON() ([]byte, error) {
	var code string
	if o.Currency != (currency.Unit{}) {
		code = o.Currency.String()
	}
	return json.Marshal(paymentOptionJSON{
		AccountID:         o.AccountID,
		Method:            o.Method,
		Label:             o.Label,
		IconURL:           o.IconURL,
		NoPaymentRequired: o.NoPaymentRequired,
		Subtotal:          o.Subtotal,
		Fee:               o.Fee,
		Total:             o.Total,
		Currency:          code,
	})
}

func (o *PaymentOption) UnmarshalJSON(data []byte) error {
	var raw paymentOptionJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	var unit currency.Unit
	if raw.Currency != "" {
		parsed, err := currency.ParseISO(raw.Currency)
		if err != nil || parsed.String() != raw.Currency {
			return fmt.Errorf("invalid ISO currency %q", raw.Currency)
		}
		unit = parsed
	}
	o.AccountID = raw.AccountID
	o.Method = raw.Method
	o.Label = raw.Label
	o.IconURL = raw.IconURL
	o.NoPaymentRequired = raw.NoPaymentRequired
	o.Quote = price.Quote{
		Subtotal: raw.Subtotal,
		Fee:      raw.Fee,
		Total:    raw.Total,
		Currency: unit,
	}
	return nil
}

type PaymentsAPI struct {
	Currency    currency.Unit
	GetCurrency func(context.Context) currency.Unit
	Pricer      orders.CheckoutPricer
	Filter      PaymentOptionFilter
}

func (c PaymentsAPI) resolveCurrency(ctx context.Context) currency.Unit {
	if c.GetCurrency != nil {
		if unit := c.GetCurrency(ctx); unit != (currency.Unit{}) {
			return unit
		}
	}
	return c.Currency
}

// PaymentOptions quotes checkout in the shop currency for the active cart.
func (c PaymentsAPI) PaymentOptions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Add("Vary", "X-Locale")
	ctx := r.Context()
	unit := c.resolveCurrency(ctx)
	if unit == (currency.Unit{}) {
		api.RespondError(w, http.StatusServiceUnavailable, "shop payment currency is unavailable")
		return
	}

	cart, err := cartQuery(ctx, r, false).
		CalcOne()
	if errors.Is(err, errors.NoRows) {
		api.RespondError(w, http.StatusNotFound, "cart not found")
		return
	}
	if err != nil {
		logger.Ctx(ctx).
			NameSpace("shop").
			NameSpace("payments").
			With("err", err).
			Warn(ctx, "error calculating cart for payment options")
		api.RespondError(w, http.StatusInternalServerError, "failed to calculate payment options")
		return
	}

	subtotal := price.Money{
		Amount:   cart.Totals.Payable(),
		Currency: unit,
	}
	if c.Pricer != nil {
		priced, err := c.Pricer(ctx, cart)
		if err != nil {
			logger.Ctx(ctx).
				NameSpace("shop").
				NameSpace("payments").
				With("cart_id", cart.Object.ID.String(), "err", err).
				Warn(ctx, "error running custom pricer for payment options")
			api.RespondError(w, http.StatusInternalServerError, "failed to calculate payment options")
			return
		}
		if priced.Currency == (currency.Unit{}) {
			priced.Currency = unit
		}
		subtotal = priced
	}
	quote, err := price.QuoteFee(subtotal, decimal.Zero, decimal.Zero)
	if len(cart.Items) > 0 && err == nil && quote.Total.IsZero() {
		options := []PaymentOption{
			{
				Label:             trans.T(ctx, "No payment required"),
				NoPaymentRequired: true,
				Quote:             quote,
			},
		}
		if err := api.Respond(w, options); err != nil {
			logger.Ctx(ctx).
				NameSpace("shop").
				NameSpace("payments").
				With("cart_id", cart.Object.ID.String(), "err", err).
				Warn(ctx, "error writing payment options")
		}
		return
	}

	accounts, err := queries.
		GetQuerySet(&payments.ProviderAccount{}).
		WithContext(ctx).
		Filter("Enabled", true).
		All()
	if err != nil {
		logger.Ctx(ctx).
			NameSpace("shop").
			NameSpace("payments").
			With("cart_id", cart.Object.ID.String(), "err", err).
			Warn(ctx, "error loading accounts for payment options")
		api.RespondError(w, http.StatusInternalServerError, "failed to load payment options")
		return
	}

	type optionEntry struct {
		ordering  int
		methodIdx int
		label     string
		id        string
		option    PaymentOption
	}
	locale := trans.LocaleFromContext(ctx)
	entries := make([]optionEntry, 0, len(accounts))
	for _, row := range accounts {
		account := row.Object
		backend, ok := payments.RetrieveProvider(account.InternalName)
		if !ok || !payments.BackendSupportsCurrency(ctx, backend, subtotal.Currency) || !payments.BackendSupportsLocale(ctx, backend, locale) {
			continue
		}

		methods, hasCatalog, err := payments.BackendPaymentMethods(ctx, backend, subtotal)
		if err != nil {
			logger.Ctx(ctx).
				NameSpace("shop").
				NameSpace("payments").
				With("account_id", account.ID.String(), "provider", account.InternalName, "err", err).
				Warn(ctx, "error loading payment methods for account")
			continue
		}
		if hasCatalog {
			for idx, spec := range methods {
				if spec.Code == "" || !spec.AvailableForSubtotal(subtotal.Amount) || !spec.AvailableForLocale(ctx, locale) {
					continue
				}
				quote, err := price.QuoteFee(subtotal, spec.FixedFee, spec.PercentageFee)
				if err != nil {
					logger.Ctx(ctx).
						NameSpace("shop").
						NameSpace("payments").
						With("account_id", account.ID.String(), "provider", account.InternalName, "method", spec.Code, "err", err).
						Warn(ctx, "error quoting payment method")
					continue
				}
				label := spec.Label
				if label == "" {
					label = backend.Label(ctx)
				}
				opt := PaymentOption{
					AccountID: account.ID,
					Method:    spec.Code,
					Label:     label,
					IconURL:   spec.IconURL,
					Quote:     quote,
				}
				if c.Filter != nil && !c.Filter.AllowPaymentOption(ctx, cart, account, opt) {
					continue
				}
				entries = append(entries, optionEntry{
					ordering:  backend.Ordering(),
					methodIdx: idx,
					label:     label,
					id:        account.ID.String() + ":" + spec.Code,
					option:    opt,
				})
			}
			continue
		}

		quote, err := account.Quote(ctx, subtotal)
		if err != nil {
			logger.Ctx(ctx).
				NameSpace("shop").
				NameSpace("payments").
				With("account_id", account.ID.String(), "provider", account.InternalName, "err", err).
				Warn(ctx, "error quoting payment account")
			continue
		}
		label := backend.Label(ctx)
		opt := PaymentOption{
			AccountID: account.ID,
			Label:     label,
			Quote:     quote,
		}
		if c.Filter != nil && !c.Filter.AllowPaymentOption(ctx, cart, account, opt) {
			continue
		}
		entries = append(entries, optionEntry{
			ordering: backend.Ordering(),
			label:    label,
			id:       account.ID.String(),
			option:   opt,
		})
	}
	slices.SortFunc(entries, func(a, b optionEntry) int {
		return cmp.Or(
			cmp.Compare(a.ordering, b.ordering),
			cmp.Compare(a.methodIdx, b.methodIdx),
			cmp.Compare(a.label, b.label),
			cmp.Compare(a.id, b.id),
		)
	})
	options := make([]PaymentOption, len(entries))
	for i, entry := range entries {
		options[i] = entry.option
	}
	if err := api.Respond(w, options); err != nil {
		logger.Ctx(ctx).
			NameSpace("shop").
			NameSpace("payments").
			With("cart_id", cart.Object.ID.String(), "option_count", len(options), "err", err).
			Warn(ctx, "error writing payment options")
	}
}
