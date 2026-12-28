package payments

import (
	"context"
	"errors"
	"iter"
	"slices"
	"strings"

	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/elliotchance/orderedmap/v2"
	"github.com/shopspring/decimal"
	"golang.org/x/text/currency"
)

var registry = &providerRegistry{
	backends: orderedmap.NewOrderedMap[string, ProviderBackend](),
}

// ProviderBackend defines a registered payment service provider (PSP) configuration
// and adapter factory kept strictly in Go code outside the database.
type ProviderBackend interface {
	Ordering() int // lowest first, defaults to InternalName otherwise
	InternalName() string
	Label(ctx context.Context) string
	Currency(ctx context.Context) currency.Unit
	FixedFee(ctx context.Context) decimal.Decimal
	PercentageFee(ctx context.Context) decimal.Decimal
	Provider(ctx context.Context, account *ProviderAccount) (Provider, error)
}

// CurrencySupporter is an optional ProviderBackend capability allowing a single
// PSP backend to accept multiple currencies. When unimplemented, BackendSupportsCurrency
// falls back to comparing ProviderBackend.Currency(ctx).
type CurrencySupporter interface {
	SupportsCurrency(ctx context.Context, unit currency.Unit) bool
}

// LocaleSupporter is an optional ProviderBackend capability allowing a PSP backend
// to restrict which storefront locales it is enabled for. When unimplemented,
// BackendSupportsLocale returns true for all locales.
type LocaleSupporter interface {
	SupportsLocale(ctx context.Context, locale trans.Tag) bool
}

// PaymentMethodSpec describes a selectable payment method exposed by a multi-method PSP
// (e.g. "ideal", "bancontact", "paypal", "card" under a single merchant account).
type PaymentMethodSpec struct {
	Code          string
	Label         string
	IconURL       string
	Locales       []trans.Tag
	MinAmount     decimal.Decimal
	MaxAmount     decimal.Decimal
	FixedFee      decimal.Decimal
	PercentageFee decimal.Decimal
}

// AvailableForSubtotal reports whether this method's min/max bounds permit subtotal.
func (s PaymentMethodSpec) AvailableForSubtotal(subtotal decimal.Decimal) bool {
	if s.MinAmount.IsPositive() && subtotal.LessThan(s.MinAmount) {
		return false
	}
	if s.MaxAmount.IsPositive() && subtotal.GreaterThan(s.MaxAmount) {
		return false
	}
	return true
}

// AvailableForLocale reports whether this method is enabled for locale.
// An empty Locales list permits all locales.
func (s PaymentMethodSpec) AvailableForLocale(ctx context.Context, locale trans.Tag) bool {
	if len(s.Locales) == 0 {
		return true
	}
	resolved, ok := resolvePaymentLocale(ctx, locale)
	if !ok {
		return true
	}
	return slices.Contains(s.Locales, resolved)
}

// MethodCatalogBackend is an optional ProviderBackend capability allowing one
// ProviderAccount to expose multiple selectable payment methods in GET /api/payments/options
// and quote/validate a chosen method code at checkout.
// Implementations returning ErrNoMethodCatalog fall back to single-method account quoting.
type MethodCatalogBackend interface {
	PaymentMethods(ctx context.Context, subtotal price.Money) ([]PaymentMethodSpec, error)
}

// BackendSupportsCurrency reports whether backend accepts unit.
func BackendSupportsCurrency(ctx context.Context, backend ProviderBackend, unit currency.Unit) bool {
	if backend == nil || unit == (currency.Unit{}) {
		return false
	}
	if supporter, ok := backend.(CurrencySupporter); ok {
		return supporter.SupportsCurrency(ctx, unit)
	}
	supported := backend.Currency(ctx)
	return supported != (currency.Unit{}) && supported == unit
}

func resolvePaymentLocale(ctx context.Context, locale trans.Tag) (trans.Tag, bool) {
	if !trans.Enabled(ctx) {
		return trans.Und, false
	}
	if locale == trans.Und {
		locale = trans.LocaleFromContext(ctx)
	}
	if locale == trans.Und {
		locale = trans.DefaultLocale()
	}
	locale = trans.ResolveConfiguredLocale(locale)
	if locale == trans.Und {
		return trans.Und, false
	}
	return locale, true
}

// BackendSupportsLocale reports whether backend is enabled for locale.
// Returns true when translations are disabled or backend does not implement LocaleSupporter.
func BackendSupportsLocale(ctx context.Context, backend ProviderBackend, locale trans.Tag) bool {
	if backend == nil {
		return false
	}
	resolved, ok := resolvePaymentLocale(ctx, locale)
	if !ok {
		return true
	}
	if supporter, ok := backend.(LocaleSupporter); ok {
		return supporter.SupportsLocale(ctx, resolved)
	}
	return true
}

// BackendPaymentMethods resolves a backend's dynamic method catalog when supported.
// hasCatalog is false when backend does not implement MethodCatalogBackend or returns ErrNoMethodCatalog.
func BackendPaymentMethods(ctx context.Context, backend ProviderBackend, subtotal price.Money) (methods []PaymentMethodSpec, hasCatalog bool, err error) {
	catalog, ok := backend.(MethodCatalogBackend)
	if !ok {
		return nil, false, nil
	}
	methods, err = catalog.PaymentMethods(ctx, subtotal)
	if errors.Is(err, ErrNoMethodCatalog) {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	return methods, true, nil
}

// RegisterProvider registers (or replaces) a PSP backend keyed by its InternalName.
func RegisterProvider(b ProviderBackend) {
	if b == nil || strings.TrimSpace(b.InternalName()) == "" {
		panic("payments: provider backend and non-empty internal name are required")
	}
	if b.InternalName() == freeCheckoutProvider {
		panic("payments: reserved provider key " + b.InternalName())
	}
	registry.register(b)
}

// RetrieveProvider looks up a registered PSP backend by its internal name.
func RetrieveProvider[S ~string](name S) (ProviderBackend, bool) {
	return registry.retrieve(string(name))
}

// ProviderRegistered reports whether a PSP backend with the given internal name is registered.
func ProviderRegistered[S ~string](name S) bool {
	_, ok := registry.retrieve(string(name))
	return ok
}

// ProviderBackendCount returns the number of registered PSP backends.
func ProviderBackendCount() int {
	return registry.count()
}

// IterProviderBackends iterates over registered PSP backends, optionally sorted by Ordering then InternalName.
func IterProviderBackends(useOrdering bool) iter.Seq2[int, ProviderBackend] {
	return registry.iter(useOrdering)
}

// BoundProviderBackends returns all registered PSP backends bound to ctx in display order.
func BoundProviderBackends(ctx context.Context) []BoundProviderBackend {
	list := make([]BoundProviderBackend, 0, ProviderBackendCount())
	for _, backend := range IterProviderBackends(true) {
		list = append(list, BoundProviderBackend{
			Context:         ctx,
			ProviderBackend: backend,
		})
	}
	return list
}

// BoundProviderBackend pairs a ProviderBackend with a context and optional ProviderAccount row.
type BoundProviderBackend struct {
	Context  context.Context
	Instance *ProviderAccount
	ProviderBackend
}

func (b *BoundProviderBackend) Label() string {
	return b.ProviderBackend.Label(b.Context)
}

func (b *BoundProviderBackend) Currency() currency.Unit {
	return b.ProviderBackend.Currency(b.Context)
}

func (b *BoundProviderBackend) FixedFee() decimal.Decimal {
	return b.ProviderBackend.FixedFee(b.Context)
}

func (b *BoundProviderBackend) PercentageFee() decimal.Decimal {
	return b.ProviderBackend.PercentageFee(b.Context)
}

func (b *BoundProviderBackend) Quote(subtotal price.Money) (price.Quote, error) {
	return quoteBackend(b.Context, b.ProviderBackend, subtotal, "")
}

func (b *BoundProviderBackend) QuoteMethod(subtotal price.Money, method string) (price.Quote, error) {
	return quoteBackend(b.Context, b.ProviderBackend, subtotal, method)
}
