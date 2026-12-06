package store

import (
	"context"

	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/queries/src/fields"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"golang.org/x/text/currency"
)

var ShopCurrency = currency.EUR

var _ products.ProductModel = (*DigitalProduct)(nil)

// DigitalProduct extends products.Product with supplier SKU, per-order cap, and risk flag.
type DigitalProduct struct {
	*products.Product
	SKU         string `json:"sku"`
	MaxPerOrder int    `json:"max_per_order"`
	HighValue   bool   `json:"high_value"`
}

func (p *DigitalProduct) ProductPrice(context.Context) price.Money {
	return price.Money{Currency: ShopCurrency, Amount: p.Price}
}

func (p *DigitalProduct) FieldDefs(ctx context.Context) attrs.Definitions {
	if p.Product == nil {
		p.Product = &products.Product{Instance: p}
	} else if p.Product.Instance == nil {
		p.Product.Instance = p
	}
	return attrs.Make[*DigitalProduct, any](ctx, p,
		fields.Embed(ctx, &p.Product, fields.EmbedOptions{
			EmbedFields: []any{
				"ID", "Image", "Title", "Slug", "Editor", "Category", "Supplier",
				"Price", "AdditionalFee", "TaxRate", "DiscountPrice", "Ranking",
			},
		}),
		attrs.NewField(p, "SKU", &attrs.Config{MaxLength: 64}),
		attrs.NewField(p, "MaxPerOrder", &attrs.Config{}),
		attrs.NewField(p, "HighValue", &attrs.Config{Blank: true}),
	).WithTableName("tutorial_digital_products")
}
