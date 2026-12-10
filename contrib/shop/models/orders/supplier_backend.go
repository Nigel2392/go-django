package orders

import (
	"context"
	"html/template"
	"iter"

	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/blocks"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders/capabilities"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/elliotchance/orderedmap/v2"
)

const (
	CAPABILITY_LOCALIZED   string = "LOCALIZED"
	CAPABILITY_CATALOGABLE string = "CATALOGABLE"
	CAPABILITY_PRECHECK    string = "PRECHECK"
	CAPABILITY_CANCELABLE  string = "CANCELABLE"
	CAPABILITY_BALANCE     string = "BALANCE"
)

func init() {
	capabilities.RegisterCapability(&capabilities.SupplierCapabilityImpl[LocalizedSupplierBackend]{
		InternalName: CAPABILITY_LOCALIZED,
	})
	capabilities.RegisterCapability(&capabilities.SupplierCapabilityImpl[CatalogableSupplierBackend]{
		InternalName: CAPABILITY_CATALOGABLE,
	})
	capabilities.RegisterCapability(&capabilities.SupplierCapabilityImpl[PrecheckSupplierBackend]{
		InternalName: CAPABILITY_PRECHECK,
	})
	capabilities.RegisterCapability(&capabilities.SupplierCapabilityImpl[CancelableSupplierBackend]{
		InternalName: CAPABILITY_CANCELABLE,
	})
	capabilities.RegisterCapability(&capabilities.SupplierCapabilityImpl[BalanceSupplierBackend]{
		InternalName: CAPABILITY_BALANCE,
	})
}

var registry = &backendRegistry{
	backends: orderedmap.NewOrderedMap[string, SupplierBackend](),
}

type SupplierBackend interface {
	Ordering() int // lowest first, defaults to InternalName otherwise

	// The internal name that is used for this supplier.
	//
	// This name will also be used in form fields.
	//
	// This means, that even though the method is called "InternalName",
	// the name represents nothing more than an identifier for this supplier.
	InternalName() string

	// Relevant information to show when displaying this supplier.
	Icon(ctx context.Context) template.HTML
	Label(ctx context.Context) string
	Description(ctx context.Context) string

	// The model type to work on.
	//
	// This can be decided at runtime.
	//
	// The model's content type and ID will be stored alongside the base model
	// in the database.
	ProductType(ctx context.Context) products.ProductModel

	// Panels to show when creating a new instance of this product
	ProductAddPanel(ctx context.Context) []panels.Panel

	// Panels to show when editing the product instance
	ProductEditPanel(ctx context.Context) []panels.Panel

	// used to display information about the order to the admins
	OrderBlock(ctx context.Context, order *Order, orderItem *OrderItem) (blocks.Block, error)

	// CompleteOrderItem returns a nil error once delivery for orderItem is confirmed.
	//
	// The returned supplier data is optional. Calls may be retried.
	CompleteOrderItem(ctx context.Context, order *Order, orderItem *OrderItem) (*blocks.StructBlockValue, error)
}

type LocalizedSupplierBackend interface {
	Countries() []trans.Tag
}

type CatalogableSupplierBackend interface {
	RequiresCataloging(ctx context.Context) (int, error)
	Catalog(ctx context.Context) ([]products.ProductModel, error)
}

// PrecheckSupplierBackend is an optional capability for validating item availability
// (e.g. region, stock, or denomination rules) before opening a PSP checkout session.
type PrecheckSupplierBackend interface {
	ValidateOrderItem(ctx context.Context, product *products.Product, specific products.ProductModel, amount int) error
}

// CancelableSupplierBackend is an optional capability for revoking or returning
// a delivered order item when supported by the supplier (e.g. epay Cancelable / micromedia IsReturnable).
type CancelableSupplierBackend interface {
	CancelOrderItem(ctx context.Context, order *Order, orderItem *OrderItem) error
}

// BalanceSupplierBackend is an optional capability for querying prepaid wholesale supplier float.
type BalanceSupplierBackend interface {
	Balance(ctx context.Context) ([]price.Money, error)
}

func RegisterSupplier(b SupplierBackend) {
	registry.register(b)
}

func RetrieveSupplier[S ~string](name S) (SupplierBackend, bool) {
	return registry.retrieve(string(name))
}

func SupplierBackendCount() int {
	return registry.count()
}

func IterSupplierBackends(useOrdering bool) iter.Seq2[int, SupplierBackend] {
	return registry.iter(useOrdering)
}

func BoundSupplierBackends(ctx context.Context) []BoundSupplierBackend {
	var l = make([]BoundSupplierBackend, 0, SupplierBackendCount())
	for _, backend := range IterSupplierBackends(true) {
		l = append(l, BoundSupplierBackend{
			Context:         ctx,
			SupplierBackend: backend,
		})
	}
	return l
}

type BoundSupplierBackend struct {
	Context  context.Context
	Instance *SupplierModel
	SupplierBackend
}

func (b *BoundSupplierBackend) Icon() template.HTML {
	return b.SupplierBackend.Icon(b.Context)
}

func (b *BoundSupplierBackend) Label() string {
	return b.SupplierBackend.Label(b.Context)
}

func (b *BoundSupplierBackend) Description() string {
	return b.SupplierBackend.Description(b.Context)
}
