package orders

import "errors"

var (
	// ErrSupplierNotFound is returned when an order item references an empty or unregistered supplier.
	ErrSupplierNotFound = errors.New("supplier not found")

	// ErrSupplierDisabled is returned when a disabled supplier gets utilised.
	ErrSupplierDisabled = errors.New("supplier not found")

	ErrCartRedemptionsChanged = errors.New("cart coupon redemptions changed during order creation")

	ErrCheckoutEmpty              = errors.New("checkout cart is empty")
	ErrCustomerRequired           = errors.New("a customer email address is required")
	ErrCheckoutAccountRequired    = errors.New("payment account is required")
	ErrCheckoutAccountUnavailable = errors.New("payment account is unavailable")
	ErrCheckoutConflict           = errors.New("cart changed or already has a checkout")
)
