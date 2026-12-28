package payments

import (
	"context"
	"fmt"
	"slices"

	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/shopspring/decimal"
	"golang.org/x/text/currency"
)

var (
	_ ProviderBackend      = (*PSP)(nil)
	_ CurrencySupporter    = (*PSP)(nil)
	_ LocaleSupporter      = (*PSP)(nil)
	_ MethodCatalogBackend = (*PSP)(nil)
)

// PSP is a declarative ProviderBackend implementation whose configuration and
// factory stay in Go code and are never persisted to the database.
type PSP struct {
	Order             int
	Name              string
	TextLabel         func(ctx context.Context) string
	CurrencyUnit      currency.Unit
	Currencies        []currency.Unit
	GetCurrency       func(ctx context.Context) currency.Unit
	CheckCurrency     func(ctx context.Context, unit currency.Unit) bool
	Locales           []trans.Tag
	CheckLocale       func(ctx context.Context, locale trans.Tag) bool
	FixedFeeAmount    decimal.Decimal
	GetFixedFee       func(ctx context.Context) decimal.Decimal
	PercentageFeeRate decimal.Decimal
	GetPercentageFee  func(ctx context.Context) decimal.Decimal
	Methods           func(ctx context.Context, subtotal price.Money) ([]PaymentMethodSpec, error)
	Factory           ProviderFactory
}

// Ordering returns the display priority (lowest first).
func (p *PSP) Ordering() int {
	return p.Order
}

// InternalName returns the unique registry key persisted on ProviderAccount.
func (p *PSP) InternalName() string {
	return p.Name
}

// Label returns the human-readable label, falling back to a formatted Name.
func (p *PSP) Label(ctx context.Context) string {
	if p.TextLabel == nil {
		return attrs.NiceName(p.Name)
	}
	return p.TextLabel(ctx)
}

// Currency returns the primary ISO currency unit configured on this PSP.
func (p *PSP) Currency(ctx context.Context) currency.Unit {
	if p.GetCurrency != nil {
		return p.GetCurrency(ctx)
	}
	if p.CurrencyUnit != (currency.Unit{}) {
		return p.CurrencyUnit
	}
	if len(p.Currencies) > 0 {
		return p.Currencies[0]
	}
	return currency.Unit{}
}

// SupportsCurrency reports whether this PSP accepts unit.
func (p *PSP) SupportsCurrency(ctx context.Context, unit currency.Unit) bool {
	if unit == (currency.Unit{}) {
		return false
	}
	if p.CheckCurrency != nil {
		return p.CheckCurrency(ctx, unit)
	}
	if len(p.Currencies) > 0 {
		return slices.Contains(p.Currencies, unit)
	}
	primary := p.Currency(ctx)
	return primary != (currency.Unit{}) && primary == unit
}

// SupportsLocale reports whether this PSP is enabled for locale.
// An empty Locales list with nil CheckLocale permits all locales.
func (p *PSP) SupportsLocale(ctx context.Context, locale trans.Tag) bool {
	if p.CheckLocale != nil {
		return p.CheckLocale(ctx, locale)
	}
	if len(p.Locales) == 0 {
		return true
	}
	return slices.Contains(p.Locales, locale)
}

// PaymentMethods returns dynamic payment methods when Methods is configured,
// or ErrNoMethodCatalog when this PSP acts as a single-method account.
func (p *PSP) PaymentMethods(ctx context.Context, subtotal price.Money) ([]PaymentMethodSpec, error) {
	if p.Methods == nil {
		return nil, ErrNoMethodCatalog
	}
	return p.Methods(ctx, subtotal)
}

// FixedFee returns the customer-facing fixed fee for this PSP.
func (p *PSP) FixedFee(ctx context.Context) decimal.Decimal {
	if p.GetFixedFee != nil {
		return p.GetFixedFee(ctx)
	}
	return p.FixedFeeAmount
}

// PercentageFee returns the customer-facing percentage fee for this PSP.
func (p *PSP) PercentageFee(ctx context.Context) decimal.Decimal {
	if p.GetPercentageFee != nil {
		return p.GetPercentageFee(ctx)
	}
	return p.PercentageFeeRate
}

// Provider instantiates the runtime Provider adapter for the given account.
func (p *PSP) Provider(ctx context.Context, account *ProviderAccount) (Provider, error) {
	if p.Factory == nil {
		return nil, fmt.Errorf("payment provider %q is unavailable", p.Name)
	}
	return p.Factory(ctx, account)
}
