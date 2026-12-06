package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Nigel2392/go-django/contrib/auth"
	"github.com/Nigel2392/go-django/contrib/editor"
	auditlogs "github.com/Nigel2392/go-django/contrib/reports/audit_logs"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/contrib/shop/core/ledger/sqledger"
	"github.com/Nigel2392/go-django/contrib/shop/models/carts"
	"github.com/Nigel2392/go-django/contrib/shop/models/categories"
	"github.com/Nigel2392/go-django/contrib/shop/models/coupons"
	"github.com/Nigel2392/go-django/contrib/shop/models/customers"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	qerrors "github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/queries/src/migrator/sql/sqlite"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles"
	"github.com/shopspring/decimal"
)

func initializeDemo(_ django.Settings, db drivers.Database) error {
	ctx := context.Background()
	schema := sqlite.NewSQLiteSchemaEditor(db)
	for _, model := range []attrs.Definer{
		&session.Session{}, &auth.User{}, &auditlogs.Entry{}, &categories.Category{}, &orders.SupplierModel{},
		&products.Product{}, &DigitalProduct{}, &customers.Customer{}, &carts.Cart{}, &carts.CartItem{},
		&orders.OrderState{}, &orders.Order{}, &orders.OrderItem{}, &sqledger.Lease{},
		&coupons.Coupon{}, &coupons.CouponProductThrough{}, &coupons.Redemption{},
		&payments.ProviderAccount{}, &payments.Payment{},
	} {
		table := migrator.NewModelTable(model)
		if err := schema.CreateTable(ctx, table, true); err != nil {
			return fmt.Errorf("create %T table: %w", model, err)
		}
		for _, index := range table.Indexes() {
			if err := schema.AddIndex(ctx, table, index, true); err != nil {
				return fmt.Errorf("create %T index %s: %w", model, index.Name(), err)
			}
		}
	}

	if err := orders.SuppliersQuery().WithContext(ctx).Sync(); err != nil {
		return err
	}
	if err := payments.ProvidersQuery().WithContext(ctx).Sync(); err != nil {
		return err
	}

	if _, err := queries.GetQuerySet(&categories.Category{}).WithContext(ctx).Filter("Slug", "digital-codes").Get(); err == nil {
		return nil
	} else if !errors.Is(err, qerrors.NoRows) {
		return err
	}

	category, err := queries.GetQuerySet(&categories.Category{}).WithContext(ctx).Create(&categories.Category{
		Name: "Digital Codes", Slug: "digital-codes",
	})
	if err != nil {
		return err
	}

	for _, item := range []struct {
		title, slug, supplier, sku, price, tax string
		maxPerOrder                            int
		highValue                              bool
	}{
		{"Steam Wallet €20 Code", "steam-wallet-20", VoucherSupplierName, "STEAM-EUR-20", "20.00", "0.00", 3, false},
		{"Xbox Game Pass — 1 Month", "xbox-gamepass-1m", VoucherSupplierName, "XBOX-GPU-1M", "14.99", "21.00", 2, false},
		{"Nintendo eShop €25 Card", "nintendo-eshop-25", GiftCardSupplierName, "ESHOP-EUR-25", "25.00", "0.00", 4, false},
		{"PlayStation Store €100 Card", "psn-pro-card-100", GiftCardSupplierName, "PSN-EUR-100", "100.00", "0.00", 5, true},
	} {
		dp := &DigitalProduct{
			Product: &products.Product{
				Title:    item.title,
				Slug:     item.slug,
				Category: category,
				Supplier: products.SupplierValue(item.supplier),
				Image:    &mediafiles.SimpleStoredObject{Filepath: item.slug + ".png"},
				Editor:   &editor.EditorJSBlockData{},
				Price:    decimal.RequireFromString(item.price),
				TaxRate:  decimal.RequireFromString(item.tax),
			},
			SKU:         item.sku,
			MaxPerOrder: item.maxPerOrder,
			HighValue:   item.highValue,
		}
		dp.Product.Instance = dp
		if _, err := queries.GetQuerySet(&DigitalProduct{}).WithContext(ctx).Create(dp); err != nil {
			return err
		}
		if _, err := queries.GetQuerySet(&products.Product{}).WithContext(ctx).Create(dp.Product); err != nil {
			return err
		}
	}

	now := time.Now().UTC()
	for _, c := range []*coupons.Coupon{
		{Title: "€10 Off", Code: "SAVE10", MaxDiscount: decimal.NewFromInt(10), UsageLimit: 10, ValidFrom: now.Add(-time.Hour), ValidUntil: now.AddDate(1, 0, 0)},
		{Title: "20% Off", Code: "VIP20PCT", IsPercentage: true, MaxDiscount: decimal.NewFromInt(20), UsageLimit: 25, ValidFrom: now.Add(-time.Hour), ValidUntil: now.AddDate(1, 0, 0)},
		{Title: "100% Free Promo", Code: "FREE100", IsPercentage: true, MaxDiscount: decimal.NewFromInt(100), UsageLimit: 5, ValidFrom: now.Add(-time.Hour), ValidUntil: now.AddDate(1, 0, 0)},
	} {
		if _, err := queries.GetQuerySet(&coupons.Coupon{}).WithContext(ctx).Create(c); err != nil {
			return err
		}
	}
	return nil
}
