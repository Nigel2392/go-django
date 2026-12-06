package store

import (
	"context"
	"errors"
	"strings"

	"github.com/Nigel2392/go-django/contrib/shop/models/carts"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	"github.com/Nigel2392/go-django/contrib/shop/views/public"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/shopspring/decimal"
)

var MaxCheckoutSubtotal = decimal.NewFromInt(500)

// ValidateCheckout (shop.APPVAR_SHOP_CHECKOUT_GUARD) enforces buyer & spend rules before opening PSP sessions.
func ValidateCheckout(ctx context.Context, chk orders.CheckoutContext) error {
	if chk.Customer != nil && chk.Customer.Email != nil {
		if strings.HasSuffix(strings.ToLower(chk.Customer.Email.Address), "@blocked.example") {
			return errors.New("checkout blocked for restricted domain")
		}
	}
	if chk.Subtotal.Amount.GreaterThan(MaxCheckoutSubtotal) {
		return errors.New("order exceeds guest spend limit")
	}
	if strings.EqualFold(chk.Method, "paypal") && cartHasHighValueItem(ctx, chk.Cart) {
		return errors.New("PayPal is unavailable for high-value gift cards")
	}
	return nil
}

// AllowPaymentOption (shop.APPVAR_SHOP_PAYMENT_OPTION_FILTER) hides PayPal when high-value cards are in the cart.
func AllowPaymentOption(ctx context.Context, cart *carts.CartRow, _ *payments.ProviderAccount, opt public.PaymentOption) bool {
	if strings.EqualFold(opt.Method, "paypal") && cartHasHighValueItem(ctx, cart) {
		return false
	}
	return true
}

func cartHasHighValueItem(ctx context.Context, cart *carts.CartRow) bool {
	if cart == nil || len(cart.Items) == 0 {
		return false
	}
	ids := make([]drivers.ULID, 0, len(cart.Items))
	for _, row := range cart.Items {
		if row != nil && row.CartItem != nil && row.CartItem.Product != nil {
			ids = append(ids, row.CartItem.Product.ID)
		}
	}
	exists, _ := queries.GetQuerySet(&DigitalProduct{}).WithContext(ctx).
		Filter("ID__in", ids).Filter("HighValue", true).Exists()
	return exists
}
