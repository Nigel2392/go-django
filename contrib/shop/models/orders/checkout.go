package orders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/mail"
	"reflect"
	"strings"

	"github.com/Nigel2392/go-django/contrib/auth/users"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	"github.com/Nigel2392/go-django/contrib/shop/models/carts"
	"github.com/Nigel2392/go-django/contrib/shop/models/coupons"
	"github.com/Nigel2392/go-django/contrib/shop/models/customers"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	dberrors "github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/shopspring/decimal"
	"golang.org/x/text/currency"
)

// CheckoutPricer calculates a custom server-side subtotal before the payment
// provider account adds its fee.
type CheckoutPricer func(ctx context.Context, cart *carts.CartRow) (price.Money, error)

func (fn CheckoutPricer) CheckoutSubtotal(ctx context.Context, cart *carts.CartRow) (price.Money, error) {
	return fn(ctx, cart)
}

// CheckoutContext carries the evaluated cart, buyer, and selected payment account/method
// before contacting a PSP or recording an order.
type CheckoutContext struct {
	Request  *http.Request
	Cart     *carts.CartRow
	Customer *customers.Customer
	Account  *payments.ProviderAccount // nil for zero-total free checkouts
	Method   string
	Subtotal price.Money
}

// CheckoutGuard validates a checkout attempt before opening a PSP session or creating an order
// (e.g. GeoIP/country restrictions, spend velocity limits, KYC checks).
type CheckoutGuard interface {
	ValidateCheckout(ctx context.Context, chk CheckoutContext) error
}

type CheckoutGuardFunc func(ctx context.Context, chk CheckoutContext) error

func (fn CheckoutGuardFunc) ValidateCheckout(ctx context.Context, chk CheckoutContext) error {
	return fn(ctx, chk)
}

// CustomerResolver resolves an existing Customer or prepares a pending Customer to create inside
// the checkout transaction.
type CustomerResolver interface {
	ResolveCustomer(ctx context.Context, r *http.Request, cart *carts.Cart) (existing *customers.Customer, pending *customers.Customer, err error)
}

type CustomerResolverFunc func(ctx context.Context, r *http.Request, cart *carts.Cart) (*customers.Customer, *customers.Customer, error)

func (fn CustomerResolverFunc) ResolveCustomer(ctx context.Context, r *http.Request, cart *carts.Cart) (*customers.Customer, *customers.Customer, error) {
	return fn(ctx, r, cart)
}

type CheckoutOptions struct {
	Cart              *carts.Cart
	AccountID         drivers.ULID
	Method            string
	Currency          currency.Unit
	GetCurrency       func(context.Context) currency.Unit
	ReturnURL         func(paymentID, orderID drivers.ULID) string
	WebhookURL        func(account *payments.ProviderAccount) string
	AttemptWebhookURL func(account *payments.ProviderAccount, paymentID drivers.ULID) string
	Pricer            CheckoutPricer
	Guard             CheckoutGuard
	CustomerResolver  CustomerResolver
	Description       string
	Metadata          map[string]string
}

func (opts CheckoutOptions) resolveCurrency(ctx context.Context) currency.Unit {
	if opts.GetCurrency != nil {
		if unit := opts.GetCurrency(ctx); unit != (currency.Unit{}) {
			return unit
		}
	}
	return opts.Currency
}

type CheckoutResult struct {
	Order    *Order
	Items    []*OrderItem
	Payment  *payments.Payment
	Checkout payments.Checkout
	Free     bool
}

// CheckoutCart prices an active cart, opens provider checkout when payment is due,
// and converts the cart into an order and payment record only after the PSP accepts
// the checkout request.
func CheckoutCart(r *http.Request, opts CheckoutOptions) (*CheckoutResult, error) {
	if r == nil {
		return nil, errors.New("checkout requires a request")
	}
	ctx := r.Context()
	if !queries.IsCommitContext(ctx) {
		return nil, errors.New("checkout requires a writable commit context")
	}

	var cartQuery *carts.CartQuery
	if opts.Cart != nil {
		if opts.Cart.ID.IsZero() {
			return nil, dberrors.NoRows.Wrap("cart not found")
		}
		cartQuery = carts.Query().WithContext(ctx).Filter("ID", opts.Cart.ID)
	} else {
		cartQuery = carts.Query().WithContext(ctx).CartForRequest(r)
	}

	pricedCart, err := cartQuery.CalcOneWithProducts()
	if err != nil {
		return nil, err
	}
	if pricedCart == nil || pricedCart.Object == nil || !pricedCart.Object.Active {
		return nil, ErrCheckoutConflict
	}
	if len(pricedCart.Items) == 0 {
		return nil, ErrCheckoutEmpty
	}

	var (
		customer        *customers.Customer
		pendingCustomer *customers.Customer
		authUser        users.User
	)
	if u, ok := authentication.Retrieve(r).(users.User); ok && u != nil && !attrs.IsZero(u) && u.IsAuthenticated() {
		authUser = u
	}
	if opts.CustomerResolver != nil {
		customer, pendingCustomer, err = opts.CustomerResolver.ResolveCustomer(ctx, r, pricedCart.Object)
		if err != nil {
			return nil, err
		}
		if customer == nil && pendingCustomer == nil {
			return nil, ErrCustomerRequired
		}
	} else {
		customer, pendingCustomer, authUser, err = resolveCheckoutCustomer(ctx, r, pricedCart.Object)
		if err != nil {
			return nil, err
		}
	}

	effectiveCustomer := customer
	if effectiveCustomer == nil {
		effectiveCustomer = pendingCustomer
	}

	unit := opts.resolveCurrency(ctx)
	subtotal := price.Money{
		Amount:   pricedCart.Totals.Payable(),
		Currency: unit,
	}
	if opts.Pricer != nil {
		subtotal, err = opts.Pricer(ctx, pricedCart)
		if err != nil {
			return nil, fmt.Errorf("price checkout: %w", err)
		}
		if subtotal.Currency == (currency.Unit{}) {
			subtotal.Currency = unit
		}
	}
	if subtotal.Amount.IsNegative() {
		return nil, payments.ErrNonPositiveTotal
	}

	zeroQuote, err := price.QuoteFee(subtotal, decimal.Zero, decimal.Zero)
	if err != nil {
		return nil, fmt.Errorf("price checkout: %w", err)
	}

	if err := runSupplierPrechecks(ctx, pricedCart); err != nil {
		return nil, errors.Join(ErrCheckoutBlocked, err)
	}

	method := strings.TrimSpace(opts.Method)
	orderID := drivers.NewULID()
	paymentID := drivers.NewULID()
	if zeroQuote.Total.IsZero() {
		if opts.Guard != nil {
			if err := opts.Guard.ValidateCheckout(ctx, CheckoutContext{
				Request:  r,
				Cart:     pricedCart,
				Customer: effectiveCustomer,
				Subtotal: subtotal,
			}); err != nil {
				return nil, errors.Join(ErrCheckoutBlocked, err)
			}
		}
		return finalizeCheckout(
			r,
			orderID,
			pricedCart,
			customer,
			pendingCustomer,
			authUser,
			func(txCtx context.Context, order *Order) (*payments.Payment, error) {
				return payments.CreateFreePayment(txCtx, order, subtotal.Currency, paymentID, r)
			},
			payments.Checkout{},
			true,
		)
	}

	if queries.IsTransactionContext(ctx) {
		return nil, errors.New("provider checkout requires a context outside an existing transaction")
	}

	account, err := loadCheckoutAccount(ctx, opts.AccountID, method, subtotal)
	if err != nil {
		return nil, err
	}

	if opts.Guard != nil {
		if err := opts.Guard.ValidateCheckout(ctx, CheckoutContext{
			Request:  r,
			Cart:     pricedCart,
			Customer: effectiveCustomer,
			Account:  account,
			Method:   method,
			Subtotal: subtotal,
		}); err != nil {
			return nil, errors.Join(ErrCheckoutBlocked, err)
		}
	}

	var returnURL string
	if opts.ReturnURL != nil {
		returnURL = opts.ReturnURL(paymentID, orderID)
	}
	var webhookURL string
	switch {
	case opts.AttemptWebhookURL != nil:
		webhookURL = opts.AttemptWebhookURL(account, paymentID)
	case opts.WebhookURL != nil:
		webhookURL = opts.WebhookURL(account)
	}

	var customerEmail string
	if effectiveCustomer != nil && effectiveCustomer.Email != nil {
		customerEmail = effectiveCustomer.Email.Address
	}

	var checkoutLocale string
	if trans.Enabled(ctx) {
		if tag := trans.ResolveConfiguredLocale(trans.LocaleFromContext(ctx)); tag != trans.Und {
			checkoutLocale = tag.String()
		}
	}

	quote, checkout, err := payments.OpenCheckoutWithOptions(ctx, payments.OpenCheckoutOptions{
		Account:       account,
		AttemptID:     paymentID,
		OrderID:       orderID,
		Method:        method,
		Subtotal:      subtotal,
		Locale:        checkoutLocale,
		CustomerEmail: customerEmail,
		ClientIP:      clientIPFromRequest(r),
		Description:   opts.Description,
		Metadata:      opts.Metadata,
		ReturnURL:     returnURL,
		WebhookURL:    webhookURL,
	})
	if err != nil {
		switch {
		case errors.Is(err, payments.ErrPaymentMethodRequired):
			return nil, errors.Join(ErrCheckoutMethodRequired, err)
		case errors.Is(err, payments.ErrPaymentMethodUnavailable):
			return nil, errors.Join(ErrCheckoutMethodUnavailable, err)
		}
		return nil, err
	}

	return finalizeCheckout(
		r,
		orderID,
		pricedCart,
		customer,
		pendingCustomer,
		authUser,
		func(txCtx context.Context, order *Order) (*payments.Payment, error) {
			return payments.RecordPaymentWithMethod(txCtx, order, account, paymentID, method, quote, checkout, r)
		},
		checkout,
		false,
	)
}

func resolveCheckoutCustomer(ctx context.Context, r *http.Request, cart *carts.Cart) (*customers.Customer, *customers.Customer, users.User, error) {
	var authUser users.User
	if u, ok := authentication.Retrieve(r).(users.User); ok && u != nil && !attrs.IsZero(u) && u.IsAuthenticated() {
		authUser = u
	}

	if cart != nil && cart.Customer != nil && !cart.Customer.ID.IsZero() {
		customer := cart.Customer
		if customer.Email == nil || strings.TrimSpace(customer.Email.Address) == "" {
			row, err := queries.GetQuerySet(&customers.Customer{}).
				WithContext(ctx).
				Filter("ID", customer.ID).
				Get()
			if err != nil {
				if errors.Is(err, dberrors.NoRows) {
					return nil, nil, authUser, ErrCustomerRequired
				}
				return nil, nil, authUser, err
			}
			customer = row.Object
		}
		if customer.Email == nil || strings.TrimSpace(customer.Email.Address) == "" {
			return nil, nil, authUser, ErrCustomerRequired
		}
		return customer, nil, authUser, nil
	}

	if authUser == nil {
		return nil, nil, nil, ErrCustomerRequired
	}

	existing, err := queries.
		GetQuerySet(&customers.Customer{}).
		WithContext(ctx).
		Filter(expr.Q("User", authUser)).
		OrderBy("FirstSeen", "ID").
		First()
	switch {
	case err == nil:
		if existing.Object.Email == nil || strings.TrimSpace(existing.Object.Email.Address) == "" {
			return nil, nil, authUser, ErrCustomerRequired
		}
		return existing.Object, nil, authUser, nil

	case errors.Is(err, dberrors.NoRows):
		defs := attrs.Define(ctx, authUser)
		values := make(map[string]string, 3)
		for _, name := range []string{"Email", "FirstName", "LastName"} {
			field, ok := defs.Field(name)
			if !ok {
				continue
			}
			data := field.GetValue()
			if !attrs.IsZero(data) {
				values[name] = strings.TrimSpace(attrs.ToString(data))
			}
		}
		address, err := mail.ParseAddress(values["Email"])
		if err != nil || address == nil || strings.TrimSpace(address.Address) == "" {
			return nil, nil, authUser, ErrCustomerRequired
		}
		pending := &customers.Customer{
			User:      authUser,
			Email:     (*drivers.Email)(address),
			FirstName: values["FirstName"],
			LastName:  values["LastName"],
		}
		return nil, pending, authUser, nil

	default:
		return nil, nil, authUser, err
	}
}

func clientIPFromRequest(r *http.Request) string {
	if r == nil || r.RemoteAddr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

func runSupplierPrechecks(ctx context.Context, pricedCart *carts.CartRow) error {
	for _, itemRow := range pricedCart.Items {
		if itemRow == nil || itemRow.CartItem == nil || itemRow.CartItem.Product == nil {
			continue
		}
		prod := itemRow.CartItem.Product
		backend, ok := RetrieveSupplier(prod.Supplier)
		if !ok {
			continue
		}
		if decl, isDecl := backend.(*Supplier); isDecl && decl.PrecheckItem == nil {
			continue
		}
		prechecker, ok := backend.(PrecheckSupplierBackend)
		if !ok {
			continue
		}
		specific, err := loadSingleSpecificProduct(ctx, prod)
		if err != nil {
			return err
		}
		if err := prechecker.ValidateOrderItem(ctx, prod, specific, int(itemRow.CartItem.Amount)); err != nil {
			return err
		}
	}
	return nil
}

func loadSingleSpecificProduct(ctx context.Context, prod *products.Product) (products.ProductModel, error) {
	if prod == nil || prod.SpecificContentType == nil || prod.SpecificID == "" {
		return nil, nil
	}
	model, err := newSnapshotProduct(prod)
	if err != nil {
		return nil, err
	}
	primary := attrs.GetModelMeta(model).Primary()
	pk := reflect.New(primary.Type())
	if err := json.Unmarshal([]byte(prod.SpecificID), pk.Interface()); err != nil {
		return nil, err
	}
	row, err := queries.
		GetQuerySet(model).
		WithContext(ctx).
		Filter(primary.Name(), pk.Elem().Interface()).
		Get()
	if err != nil {
		return nil, err
	}
	return row.Object, nil
}

func loadCheckoutAccount(ctx context.Context, accountID drivers.ULID, method string, subtotal price.Money) (*payments.ProviderAccount, error) {
	if accountID.IsZero() {
		return nil, ErrCheckoutAccountRequired
	}
	row, err := queries.
		GetQuerySet(&payments.ProviderAccount{}).
		WithContext(ctx).
		Filter(
			expr.Q("ID", accountID),
			expr.Q("Enabled", true),
		).
		Get()
	switch {
	case errors.Is(err, dberrors.NoRows):
		return nil, errors.Join(ErrCheckoutAccountUnavailable, err)
	case err != nil:
		return nil, err
	}

	account := row.Object
	backend, ok := payments.RetrieveProvider(account.InternalName)
	if !ok || backend == nil {
		return nil, ErrCheckoutAccountUnavailable
	}
	if !payments.BackendSupportsCurrency(ctx, backend, subtotal.Currency) || !payments.BackendSupportsLocale(ctx, backend, trans.LocaleFromContext(ctx)) {
		return nil, ErrCheckoutAccountUnavailable
	}
	if _, err := account.QuoteMethod(ctx, subtotal, method); err != nil {
		switch {
		case errors.Is(err, payments.ErrPaymentMethodRequired):
			return nil, errors.Join(ErrCheckoutMethodRequired, err)
		case errors.Is(err, payments.ErrPaymentMethodUnavailable):
			return nil, errors.Join(ErrCheckoutMethodUnavailable, err)
		default:
			return nil, err
		}
	}
	return account, nil
}

func finalizeCheckout(
	r *http.Request,
	orderID drivers.ULID,
	pricedCart *carts.CartRow,
	customer *customers.Customer,
	pendingCustomer *customers.Customer,
	authUser users.User,
	createPayment func(txCtx context.Context, order *Order) (*payments.Payment, error),
	checkout payments.Checkout,
	free bool,
) (*CheckoutResult, error) {
	txCtx, tx, err := queries.StartTransaction(r.Context())
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(txCtx)

	if customer == nil {
		if pendingCustomer == nil {
			return nil, ErrCustomerRequired
		}
		customer, err = queries.
			GetQuerySet(&customers.Customer{}).
			WithContext(txCtx).
			Create(pendingCustomer)
		if err != nil {
			return nil, err
		}
	}

	cart := pricedCart.Object
	cart.Active = false
	selectFields := []any{"Active"}
	if cart.Customer == nil && customer != nil {
		cart.Customer = customer
		selectFields = append(selectFields, "Customer")
	}
	if authUser != nil && attrs.IsZero(cart.User) {
		cart.User = authUser
		selectFields = append(selectFields, "User")
	}

	count, err := queries.
		GetQuerySet(&carts.Cart{}).
		WithContext(txCtx).
		Filter(
			expr.Q("ID", cart.ID),
			expr.Q("Active", true),
		).
		Select(selectFields...).
		Update(cart)
	if err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, ErrCheckoutConflict
	}

	order, items, err := createOrderFromCartWithID(r.WithContext(txCtx), orderID, customer, pricedCart)
	if errors.Is(err, ErrCartRedemptionsChanged) {
		return nil, ErrCheckoutConflict
	}
	if err != nil {
		return nil, err
	}

	_, err = queries.
		GetQuerySet(&coupons.Redemption{}).
		WithContext(txCtx).
		Filter(
			expr.Q("Cart", cart.ID),
			expr.Q("Invalidated", false),
			expr.Q("Order__isnull", true),
		).
		Select("Invalidated").
		Update(&coupons.Redemption{
			Invalidated: true,
		})
	if err != nil && !errors.Is(err, dberrors.NoRows) {
		return nil, err
	}

	payment, err := createPayment(txCtx, order)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(txCtx); err != nil {
		return nil, err
	}

	return &CheckoutResult{
		Order:    order,
		Items:    items,
		Payment:  payment,
		Checkout: checkout,
		Free:     free,
	}, nil
}
