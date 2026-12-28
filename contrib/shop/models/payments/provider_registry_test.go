//go:build test

package payments

import (
	"context"
	"iter"
	"testing"

	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/expr"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/elliotchance/orderedmap/v2"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/currency"
)

func TestProviderRegistry(t *testing.T) {
	previous := registry
	registry = &providerRegistry{backends: orderedmap.NewOrderedMap[string, ProviderBackend]()}
	t.Cleanup(func() { registry = previous })

	require.Panics(t, func() { RegisterProvider(nil) })
	require.Panics(t, func() { RegisterProvider(&PSP{Name: "   "}) })
	require.Panics(t, func() { RegisterProvider(&PSP{Name: freeCheckoutProvider}) })

	RegisterProvider(&PSP{Name: "zulu", Order: 5, CurrencyUnit: currency.EUR})
	RegisterProvider(&PSP{Name: "alpha", Order: 5, CurrencyUnit: currency.EUR})
	RegisterProvider(&PSP{
		Name:              "first",
		Order:             -1,
		CurrencyUnit:      currency.EUR,
		FixedFeeAmount:    decimal.RequireFromString("0.50"),
		PercentageFeeRate: decimal.RequireFromString("2.5"),
	})
	replacement := &PSP{
		Name:         "zulu",
		Order:        5,
		CurrencyUnit: currency.USD,
		TextLabel:    func(context.Context) string { return "Zulu Pay" },
		GetCurrency:  func(context.Context) currency.Unit { return currency.EUR },
		GetFixedFee: func(context.Context) decimal.Decimal {
			return decimal.RequireFromString("0.25")
		},
		GetPercentageFee: func(context.Context) decimal.Decimal {
			return decimal.RequireFromString("1")
		},
	}
	RegisterProvider(replacement)

	require.Equal(t, 3, ProviderBackendCount())
	backend, ok := RetrieveProvider("zulu")
	require.True(t, ok)
	require.Same(t, replacement, backend)
	require.True(t, ProviderRegistered("zulu"))
	require.False(t, ProviderRegistered("unknown"))
	_, ok = RetrieveProvider("unknown")
	require.False(t, ok)

	names := func(backends iter.Seq2[int, ProviderBackend]) []string {
		var out []string
		for index, b := range backends {
			require.Equal(t, len(out), index)
			out = append(out, b.InternalName())
		}
		return out
	}
	require.Equal(t, []string{"zulu", "alpha", "first"}, names(IterProviderBackends(false)))
	require.Equal(t, []string{"first", "alpha", "zulu"}, names(IterProviderBackends(true)))

	ctx := t.Context()
	bound := BoundProviderBackends(ctx)
	require.Len(t, bound, 3)
	require.Equal(t, "First", bound[0].Label())
	require.Equal(t, currency.EUR, bound[0].Currency())
	require.True(t, bound[0].FixedFee().Equal(decimal.RequireFromString("0.50")))
	require.True(t, bound[0].PercentageFee().Equal(decimal.RequireFromString("2.5")))

	require.Equal(t, "Zulu Pay", bound[2].Label())
	require.Equal(t, currency.EUR, bound[2].Currency())
	require.True(t, bound[2].FixedFee().Equal(decimal.RequireFromString("0.25")))
	require.True(t, bound[2].PercentageFee().Equal(decimal.RequireFromString("1")))

	quote, err := bound[0].Quote(price.Money{Amount: decimal.NewFromInt(10), Currency: currency.EUR})
	require.NoError(t, err)
	require.True(t, quote.Subtotal.Equal(decimal.NewFromInt(10)))
	require.True(t, quote.Fee.Equal(decimal.RequireFromString("0.75")))
	require.True(t, quote.Total.Equal(decimal.RequireFromString("10.75")))
	require.Equal(t, currency.EUR, quote.Currency)

	acct := &ProviderAccount{InternalName: "first", Enabled: true}
	acctQuote, err := acct.Quote(ctx, price.Money{Amount: decimal.NewFromInt(10), Currency: currency.EUR})
	require.NoError(t, err)
	require.Equal(t, quote, acctQuote)

	_, err = acct.Quote(ctx, price.Money{Amount: decimal.NewFromInt(10), Currency: currency.USD})
	require.Error(t, err)

	_, err = acct.Provider(ctx)
	require.Error(t, err)

	missingAcct := &ProviderAccount{InternalName: "unknown"}
	_, err = missingAcct.Quote(ctx, price.Money{Amount: decimal.NewFromInt(10), Currency: currency.EUR})
	require.Error(t, err)
	_, err = missingAcct.Provider(ctx)
	require.Error(t, err)
}

func TestProviderLocaleSupport(t *testing.T) {
	previousRegistry := registry
	registry = &providerRegistry{backends: orderedmap.NewOrderedMap[string, ProviderBackend]()}
	t.Cleanup(func() { registry = previousRegistry })

	previousSettings := djangoapps.CONFIG.ApplicationSettings
	t.Cleanup(func() { djangoapps.CONFIG.ApplicationSettings = previousSettings })

	djangoapps.CONFIG.ApplicationSettings = django.Config(map[string]any{
		trans.APPVAR_TRANSLATIONS_ENABLED:        true,
		trans.APPVAR_TRANSLATIONS_DEFAULT_LOCALE: trans.NetherlandsDutch,
		trans.APPVAR_TRANSLATIONS_LOCALES: []trans.Tag{
			trans.NetherlandsDutch,
			trans.GermanGermany,
		},
	})

	nlOnly := &PSP{
		Name:         "nl-only",
		CurrencyUnit: currency.EUR,
		Locales:      []trans.Tag{trans.NetherlandsDutch},
	}
	checkFn := &PSP{
		Name:         "de-check",
		CurrencyUnit: currency.EUR,
		CheckLocale: func(_ context.Context, locale trans.Tag) bool {
			return locale == trans.GermanGermany
		},
	}
	multi := &PSP{
		Name:         "multi-method",
		CurrencyUnit: currency.EUR,
		Methods: func(context.Context, price.Money) ([]PaymentMethodSpec, error) {
			return []PaymentMethodSpec{
				{Code: "ideal", Label: "iDEAL", Locales: []trans.Tag{trans.NetherlandsDutch}},
				{Code: "giropay", Label: "Giropay", Locales: []trans.Tag{trans.GermanGermany}},
				{Code: "card", Label: "Card"},
			}, nil
		},
	}
	RegisterProvider(nlOnly)
	RegisterProvider(checkFn)
	RegisterProvider(multi)

	nlCtx := trans.ContextWithLocale(t.Context(), trans.NetherlandsDutch)
	deCtx := trans.ContextWithLocale(t.Context(), trans.GermanGermany)
	subtotal := price.Money{Amount: decimal.NewFromInt(20), Currency: currency.EUR}

	require.True(t, BackendSupportsLocale(nlCtx, nlOnly, trans.NetherlandsDutch))
	require.False(t, BackendSupportsLocale(deCtx, nlOnly, trans.GermanGermany))
	require.False(t, BackendSupportsLocale(nlCtx, checkFn, trans.NetherlandsDutch))
	require.True(t, BackendSupportsLocale(deCtx, checkFn, trans.GermanGermany))
	require.True(t, BackendSupportsLocale(nlCtx, multi, trans.NetherlandsDutch))
	require.True(t, BackendSupportsLocale(deCtx, multi, trans.GermanGermany))

	nlAcct := &ProviderAccount{InternalName: "nl-only", Enabled: true}
	_, err := nlAcct.Quote(nlCtx, subtotal)
	require.NoError(t, err)
	_, err = nlAcct.Quote(deCtx, subtotal)
	require.Error(t, err)

	multiAcct := &ProviderAccount{InternalName: "multi-method", Enabled: true}
	_, err = multiAcct.QuoteMethod(nlCtx, subtotal, "ideal")
	require.NoError(t, err)
	_, err = multiAcct.QuoteMethod(deCtx, subtotal, "ideal")
	require.ErrorIs(t, err, ErrPaymentMethodUnavailable)
	_, err = multiAcct.QuoteMethod(deCtx, subtotal, "giropay")
	require.NoError(t, err)
	_, err = multiAcct.QuoteMethod(nlCtx, subtotal, "card")
	require.NoError(t, err)
	_, err = multiAcct.QuoteMethod(deCtx, subtotal, "card")
	require.NoError(t, err)

	// When translations are disabled, locale restrictions are ignored.
	djangoapps.CONFIG.ApplicationSettings = django.Config(map[string]any{
		trans.APPVAR_TRANSLATIONS_ENABLED: false,
	})
	require.True(t, BackendSupportsLocale(deCtx, nlOnly, trans.GermanGermany))
	_, err = nlAcct.Quote(deCtx, subtotal)
	require.NoError(t, err)
	_, err = multiAcct.QuoteMethod(deCtx, subtotal, "ideal")
	require.NoError(t, err)
}

func testProviderSync(t *testing.T) {
	previous := registry
	registry = &providerRegistry{backends: orderedmap.NewOrderedMap[string, ProviderBackend]()}
	t.Cleanup(func() { registry = previous })

	ctx := t.Context()
	_, err := queries.GetQuerySet(&Payment{}).WithContext(ctx).Delete()
	require.NoError(t, err)
	qs := ProvidersQuery().WithContext(ctx)
	_, err = qs.Delete()
	require.NoError(t, err)

	_, err = qs.BulkCreate([]*ProviderAccount{
		{InternalName: "disabled_existing_psp", Enabled: true},
		{InternalName: "enabled_existing_psp", Enabled: true},
		{InternalName: "retired_psp", Enabled: true},
	})
	require.NoError(t, err)

	_, err = qs.Filter("InternalName", "disabled_existing_psp").
		BulkUpdate(expr.As("Enabled", expr.V(false)))
	require.NoError(t, err)

	RegisterProvider(&PSP{Name: "disabled_existing_psp", CurrencyUnit: currency.EUR})
	RegisterProvider(&PSP{Name: "enabled_existing_psp", CurrencyUnit: currency.EUR})
	RegisterProvider(&PSP{Name: "new_registered_psp", CurrencyUnit: currency.EUR})

	for range 2 {
		require.NoError(t, qs.Sync())
		rows, err := qs.All()
		require.NoError(t, err)

		got := make(map[string]bool, len(rows))
		for _, row := range rows {
			require.False(t, row.Object.ID.IsZero())
			got[row.Object.InternalName] = row.Object.Enabled
		}
		require.Equal(t, map[string]bool{
			"disabled_existing_psp": false,
			"enabled_existing_psp":  true,
			"retired_psp":           false,
			"new_registered_psp":    true,
		}, got)
	}

	// Syncing with no registered providers disables all rows.
	registry = &providerRegistry{backends: orderedmap.NewOrderedMap[string, ProviderBackend]()}
	require.NoError(t, qs.Sync())
	rows, err := qs.All()
	require.NoError(t, err)
	for _, row := range rows {
		require.False(t, row.Object.Enabled, "expected %s to be disabled when registry is empty", row.Object.InternalName)
	}
}
