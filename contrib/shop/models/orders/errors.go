package orders

import "errors"

var (
	// ErrSupplierNotFound is returned when an order item references an empty or unregistered supplier.
	ErrSupplierNotFound = errors.New("supplier not found")

	// ErrSupplierDisabled is returned when a disabled supplier gets utilised.
	ErrSupplierDisabled = errors.New("supplier is disabled")

	// ErrSupplierCancelUnsupported is returned when CancelOrderItem is called on a supplier without cancellation support.
	ErrSupplierCancelUnsupported = errors.New("supplier does not support item cancellation")

	ErrOrderRequired         = errors.New("order ID is required")
	ErrOrderItemRequired     = errors.New("order item ID is required")
	ErrOrderRejected         = errors.New("order is rejected")
	ErrOrderAlreadyCompleted = errors.New("order is already completed")
	ErrInvalidSupplierData   = errors.New("invalid supplier data")

	ErrCartRedemptionsChanged = errors.New("cart coupon redemptions changed during order creation")

	ErrCheckoutEmpty              = errors.New("checkout cart is empty")
	ErrCustomerRequired           = errors.New("a customer email address is required")
	ErrCheckoutAccountRequired    = errors.New("payment account is required")
	ErrCheckoutAccountUnavailable = errors.New("payment account is unavailable")
	ErrCheckoutMethodRequired     = errors.New("payment method is required")
	ErrCheckoutMethodUnavailable  = errors.New("payment method is unavailable")
	ErrCheckoutBlocked            = errors.New("checkout blocked by policy")
	ErrCheckoutConflict           = errors.New("cart changed or already has a checkout")
)
