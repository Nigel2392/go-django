package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/Nigel2392/go-django/contrib/blocks"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/shopspring/decimal"
	"golang.org/x/text/currency"
)

const (
	VoucherSupplierName  = "epay-vouchers"
	GiftCardSupplierName = "blackhawk-giftcards"
)

var (
	supplierMu   sync.Mutex
	epayFloatEUR = decimal.RequireFromString("2500.00")
	revokedItems = make(map[drivers.ULID]bool)
)

func IsItemRevoked(id drivers.ULID) bool {
	supplierMu.Lock()
	defer supplierMu.Unlock()
	return revokedItems[id]
}

func RegisterSuppliers() {
	voucherBlock := blocks.NewStructBlock()
	voucherBlock.AddField("pin_code", blocks.CharBlock())
	voucherBlock.AddField("serial_number", blocks.CharBlock())

	giftCardBlock := blocks.NewStructBlock()
	giftCardBlock.AddField("card_number", blocks.CharBlock())
	giftCardBlock.AddField("pin_code", blocks.CharBlock())

	precheck := func(_ context.Context, product *products.Product, specific products.ProductModel, amount int) error {
		dp, ok := specific.(*DigitalProduct)
		if !ok || dp == nil {
			return errors.New("missing digital product specification")
		}
		if dp.MaxPerOrder > 0 && amount > dp.MaxPerOrder {
			return fmt.Errorf("%s allows at most %d per order", product.Title, dp.MaxPerOrder)
		}
		return nil
	}

	// 1. ePay game vouchers: OrderBlockType, OrderIsAccepted, PrecheckItem, CancelItem, and GetBalance.
	orders.RegisterSupplier(&orders.Supplier{
		Order:          10,
		Name:           VoucherSupplierName,
		TextLabel:      func(context.Context) string { return "ePay Game Vouchers" },
		ProductModel:   func(context.Context) products.ProductModel { return &DigitalProduct{} },
		OrderBlockType: func(context.Context, *orders.Order, *orders.OrderItem) (blocks.Block, error) { return voucherBlock, nil },
		PrecheckItem:   precheck,
		OrderIsAccepted: func(_ context.Context, _ *orders.Order, item *orders.OrderItem) (*blocks.StructBlockValue, error) {
			supplierMu.Lock()
			epayFloatEUR = epayFloatEUR.Sub(item.ItemPrice.Mul(decimal.NewFromInt(int64(item.Amount))))
			supplierMu.Unlock()

			tail := strings.ToUpper(item.ID.String()[len(item.ID.String())-6:])
			return blocks.NewBlockValue(voucherBlock, map[string]any{
				"pin_code":      "EPAY-" + tail,
				"serial_number": "SN-" + tail,
			}), nil
		},
		CancelItem: func(_ context.Context, _ *orders.Order, item *orders.OrderItem) error {
			supplierMu.Lock()
			defer supplierMu.Unlock()
			revokedItems[item.ID] = true
			return nil
		},
		GetBalance: func(context.Context) ([]price.Money, error) {
			supplierMu.Lock()
			defer supplierMu.Unlock()
			return []price.Money{{Currency: currency.EUR, Amount: epayFloatEUR}}, nil
		},
	})

	// 2. Blackhawk gift cards: OrderBlockType, OrderIsAccepted, PrecheckItem, and GetBalance (non-cancelable).
	orders.RegisterSupplier(&orders.Supplier{
		Order:          20,
		Name:           GiftCardSupplierName,
		TextLabel:      func(context.Context) string { return "Blackhawk Gift Cards" },
		ProductModel:   func(context.Context) products.ProductModel { return &DigitalProduct{} },
		OrderBlockType: func(context.Context, *orders.Order, *orders.OrderItem) (blocks.Block, error) { return giftCardBlock, nil },
		PrecheckItem:   precheck,
		OrderIsAccepted: func(_ context.Context, _ *orders.Order, item *orders.OrderItem) (*blocks.StructBlockValue, error) {
			tail := strings.ToUpper(item.ID.String()[len(item.ID.String())-6:])
			return blocks.NewBlockValue(giftCardBlock, map[string]any{
				"card_number": "6034-8800-" + tail,
				"pin_code":    "PIN-" + tail[:4],
			}), nil
		},
		GetBalance: func(context.Context) ([]price.Money, error) {
			return []price.Money{{Currency: currency.EUR, Amount: decimal.NewFromInt(5000)}}, nil
		},
	})
}

func ExtractSupplierData(item *orders.OrderItem) map[string]string {
	if item == nil || item.SupplierData == nil || !item.SupplierData.HasData() {
		return nil
	}
	out := make(map[string]string, len(item.SupplierData.V))
	for k, raw := range item.SupplierData.V {
		if b, ok := raw.(blocks.BoundBlockValue); ok && b.Data() != nil {
			out[k] = fmt.Sprint(b.Data())
		} else if raw != nil {
			out[k] = fmt.Sprint(raw)
		}
	}
	return out
}
