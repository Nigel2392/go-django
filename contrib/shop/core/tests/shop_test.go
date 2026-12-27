//go:build test

package shop_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/auth"
	"github.com/Nigel2392/go-django/contrib/blocks"
	"github.com/Nigel2392/go-django/contrib/editor"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/reports"
	auditlogs "github.com/Nigel2392/go-django/contrib/reports/audit_logs"
	"github.com/Nigel2392/go-django/contrib/revisions"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/contrib/settings"
	"github.com/Nigel2392/go-django/contrib/shop"
	"github.com/Nigel2392/go-django/contrib/shop/core/handlers"
	"github.com/Nigel2392/go-django/contrib/shop/core/ledger"
	"github.com/Nigel2392/go-django/contrib/shop/core/ledger/sqledger"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	"github.com/Nigel2392/go-django/contrib/shop/models/carts"
	"github.com/Nigel2392/go-django/contrib/shop/models/categories"
	"github.com/Nigel2392/go-django/contrib/shop/models/coupons"
	"github.com/Nigel2392/go-django/contrib/shop/models/customers"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/djester"
	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/queries/src/fields"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles/memory"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/currency"
)

type e2eTestUser struct {
	ID              int `attrs:"primary"`
	Name            string
	LoggedIn        bool
	IsAdministrator bool
}

func (u *e2eTestUser) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions(ctx, u).(*attrs.ObjectDefinitions).
		WithTableName("e2e_test_users")
}

func (u *e2eTestUser) IsAuthenticated() bool {
	return u.LoggedIn
}

func (u *e2eTestUser) IsAdmin() bool {
	return u.IsAdministrator
}

type e2eSupplierProduct struct {
	*products.Product
	SKU string
}

func (p *e2eSupplierProduct) ProductPrice(ctx context.Context) price.Money {
	return price.Money{
		Currency: currency.EUR,
		Amount:   p.Price,
	}
}

func (p *e2eSupplierProduct) FieldDefs(ctx context.Context) attrs.Definitions {
	if p.Product == nil {
		p.Product = &products.Product{Instance: p}
	}
	return attrs.Make[*e2eSupplierProduct, any](ctx, p,
		fields.Embed(ctx, &p.Product, fields.EmbedOptions{
			EmbedFields: []any{
				"ID",
				"Image",
				"Title",
				"Slug",
				"Editor",
				"Category",
				"Supplier",
				"Price",
				"TaxRate",
				"DiscountPrice",
				"Ranking",
			},
		}),
		fattrs.Field(p, "SKU", &p.SKU, func() fattrs.PtrFieldConfig[*e2eSupplierProduct, string] {
			return fattrs.PtrFieldConfig[*e2eSupplierProduct, string]{
				Config: attrs.Config{
					Blank: true,
				},
			}
		}),
	)
}

func seedE2EProduct(t *testing.T, cat *categories.Category, supplierName, title, slug, sku, price string) *products.Product {
	t.Helper()
	spec := &e2eSupplierProduct{
		Product: &products.Product{
			Image:         &mediafiles.SimpleStoredObject{Filepath: slug + ".png"},
			Title:         title,
			Slug:          slug,
			Category:      cat,
			Editor:        &editor.EditorJSBlockData{},
			Supplier:      products.SupplierValue(supplierName),
			Price:         decimal.RequireFromString(price),
			TaxRate:       decimal.RequireFromString("21.00"),
			DiscountPrice: decimal.Zero,
			Ranking:       1,
		},
		SKU: sku,
	}
	spec.Product.Instance = spec

	_, err := queries.GetQuerySet(&e2eSupplierProduct{}).Create(spec)
	require.NoError(t, err)

	created, err := queries.GetQuerySet(&products.Product{}).Create(spec.Product)
	require.NoError(t, err)
	return created
}

func TestSupplierWorkflowE2E(t *testing.T) {
	_, db := testdb.Open()
	t.Cleanup(func() { _ = db.Close() })

	mediafiles.RegisterBackend("memory", memory.NewBackend(5))
	mediafiles.SetDefault("memory")

	admin.ConfigureAuthentication(admin.FormAuthentication[*auth.BaseUserForm]{
		LoginForm: func(r *http.Request) *auth.BaseUserForm {
			return auth.UserLoginForm(r)
		},
		LogoutFn: auth.Logout,
	})

	contenttypes.Register(&contenttypes.ContentTypeDefinition{
		ContentObject:  &e2eTestUser{},
		GetObject:      func() any { return &e2eTestUser{} },
		GetLabel:       func(ctx context.Context) string { return "E2E Test User" },
		GetPluralLabel: func(ctx context.Context) string { return "E2E Test Users" },
	})

	voucherBlock := blocks.NewStructBlock()
	voucherBlock.AddField("code", blocks.CharBlock())
	voucherBlock.AddField("serial", blocks.CharBlock())

	giftcardBlock := blocks.NewStructBlock()
	giftcardBlock.AddField("pin", blocks.CharBlock())

	var (
		voucherCalls  int
		giftcardCalls int
		failGiftcard  error
	)

	orders.RegisterSupplier(&orders.Supplier{
		Order: 1,
		Name:  "e2e_voucher_supplier",
		TextLabel: func(ctx context.Context) string {
			return "E2E Voucher Supplier"
		},
		ProductModel: func(ctx context.Context) products.ProductModel {
			return &e2eSupplierProduct{}
		},
		OrderBlockType: func(ctx context.Context, order *orders.Order, item *orders.OrderItem) (blocks.Block, error) {
			return voucherBlock, nil
		},
		OrderIsAccepted: func(ctx context.Context, order *orders.Order, item *orders.OrderItem) (*blocks.StructBlockValue, error) {
			voucherCalls++
			if order.Customer == nil || order.Customer.Email == nil || order.Customer.Email.Address == "" {
				return nil, errors.New("expected preloaded customer email on order")
			}
			return blocks.NewBlockValue(voucherBlock, map[string]any{
				"code":   fmt.Sprintf("VOUCHER-%s", item.ID.String()[:6]),
				"serial": "SER-1001",
			}), nil
		},
	})

	orders.RegisterSupplier(&orders.Supplier{
		Order: 2,
		Name:  "e2e_giftcard_supplier",
		TextLabel: func(ctx context.Context) string {
			return "E2E Giftcard Supplier"
		},
		ProductModel: func(ctx context.Context) products.ProductModel {
			return &e2eSupplierProduct{}
		},
		OrderBlockType: func(ctx context.Context, order *orders.Order, item *orders.OrderItem) (blocks.Block, error) {
			return giftcardBlock, nil
		},
		OrderIsAccepted: func(ctx context.Context, order *orders.Order, item *orders.OrderItem) (*blocks.StructBlockValue, error) {
			giftcardCalls++
			if failGiftcard != nil {
				return nil, failGiftcard
			}
			if order.Customer == nil || order.Customer.FirstName == "" {
				return nil, errors.New("expected preloaded customer first name on order")
			}
			return blocks.NewBlockValue(giftcardBlock, map[string]any{
				"pin": "PIN-9988",
			}), nil
		},
	})

	setupApp := func() django.AppConfig {
		cfg := apps.NewDBAppConfig("e2e_shop_test")
		cfg.ModelObjects = []attrs.Definer{
			&e2eTestUser{},
			&e2eSupplierProduct{},
		}
		cfg.Init = func(s django.Settings, db drivers.Database) error {
			if ed, err := migrator.GetSchemaEditor(db.Driver()); err == nil {
				_ = ed.DropTable(context.Background(), migrator.NewModelTable(&auditlogs.Entry{}), true)
			}
			tables := quest.Table(t,
				&e2eTestUser{},
				&auditlogs.Entry{},
				&revisions.Revision{},
				&categories.Category{},
				&orders.SupplierModel{},
				&orders.OrderState{},
				&e2eSupplierProduct{},
				&products.Product{},
				&customers.Customer{},
				&carts.Cart{},
				&carts.CartItem{},
				&payments.ProviderAccount{},
				&orders.Order{},
				&orders.OrderItem{},
				&sqledger.Lease{},
				&payments.Payment{},
				&coupons.Coupon{},
				&coupons.CouponProductThrough{},
				&coupons.Redemption{},
			)
			tables.IfNotExists = true
			tables.Create()
			t.Cleanup(tables.Drop)
			return nil
		}
		return cfg
	}

	var (
		cat         *categories.Category
		voucherProd *products.Product
		giftProd    *products.Product
		customer    *customers.Customer
	)

	d := &djester.Tester{
		Settings: map[string]any{
			django.APPVAR_ALLOWED_HOSTS:           []string{"*"},
			django.APPVAR_DISABLE_NOSURF:          true,
			django.APPVAR_DEBUG:                   true,
			django.APPVAR_DATABASE:                db,
			shop.APPVAR_SHOP_CURRENCY:             "EUR",
			shop.APPVAR_SHOP_CHECKOUT_ORIGIN:      "https://merchant.example.test",
			shop.APPVAR_SHOP_CHECKOUT_RETURN_PATH: "/order/thanks",
		},
		Flags: []django.AppFlag{
			django.FlagSkipCmds,
			django.FlagSkipChecks,
			django.FlagSkipDepsCheck,
		},
		Apps: []djester.AppInitFuncOrAppConfig{
			session.NewAppConfig,
			messages.NewAppConfig,
			func() django.AppConfig { return admin.AdminSite },
			settings.NewAppConfig,
			setupApp,
			reports.NewAppConfig,
			auditlogs.NewAppConfig,
			editor.NewAppConfig,
			blocks.NewAppConfig,
			revisions.NewAppConfig,
			shop.NewAppConfig,
		},
		Auth: &djester.TesterAuth{
			UnauthenticatedUser: func() authentication.User {
				return &e2eTestUser{LoggedIn: false}
			},
			Users: map[string]authentication.User{
				"e2e_user": &e2eTestUser{ID: 1, Name: "e2e_user", LoggedIn: true},
			},
		},
		Tests: []djester.Test{
			&djester.BasicTest{
				Label: "Seed shop stack and verify bootstrap",
				Function: func(_ *djester.Tester, t *testing.T) {
					handlers.RegisterAuditLogs()
					require.NoError(t, orders.SuppliersQuery().Sync())

					for _, name := range []string{"e2e_voucher_supplier", "e2e_giftcard_supplier"} {
						row, err := orders.SuppliersQuery().Filter("InternalName", name).Get()
						require.NoError(t, err)
						require.True(t, row.Object.Enabled, "supplier %s should be synced as enabled", name)
					}

					// Subsequent Sync() remains idempotent
					require.NoError(t, orders.SuppliersQuery().Sync())

					var err error
					cat, err = queries.GetQuerySet(&categories.Category{}).Create(&categories.Category{
						Name: "Digital Codes",
						Slug: "digital-codes",
					})
					require.NoError(t, err)

					voucherProd = seedE2EProduct(t, cat, "e2e_voucher_supplier", "Game Voucher 20", "game-voucher-20", "SKU-V20", "20.00")
					giftProd = seedE2EProduct(t, cat, "e2e_giftcard_supplier", "Gift Card 50", "gift-card-50", "SKU-G50", "50.00")

					customer, err = queries.GetQuerySet(&customers.Customer{}).Create(&customers.Customer{
						Email:     drivers.MustParseEmail("buyer@example.test"),
						FirstName: "Alice",
						LastName:  "Example",
					})
					require.NoError(t, err)
				},
			},
			&djester.BasicTest{
				Label: "Order acceptance, rejection, manual item fulfillment, and TryComplete building blocks",
				Function: func(_ *djester.Tester, t *testing.T) {
					ctx := t.Context()
					voucherCalls = 0
					giftcardCalls = 0
					failGiftcard = nil

					now := time.Now()
					coupon, err := queries.GetQuerySet(&coupons.Coupon{}).Create(&coupons.Coupon{
						Code:        coupons.CouponCode("BLOCKS5"),
						Title:       "Blocks Save 5",
						UsageLimit:  2,
						MaxDiscount: decimal.NewFromInt(5),
						ValidFrom:   now.Add(-time.Hour),
						ValidUntil:  now.Add(time.Hour),
					})
					require.NoError(t, err)

					req := httptest.NewRequest(http.MethodPost, "/checkout", nil).WithContext(ctx)

					// 1. Rejected order releases coupon reservation and blocks fulfillment without auto-refund
					rejectedOrder, rejectedItems, err := orders.CreateOrder(
						req,
						customer,
						nil,
						&carts.CartItem{Product: voucherProd, Amount: 1},
					)
					require.NoError(t, err)
					rejectedRedemption, err := queries.GetQuerySet(&coupons.Redemption{}).Create(&coupons.Redemption{
						Coupon:         coupon,
						Customer:       customer,
						Order:          rejectedOrder,
						DiscountAmount: decimal.NewFromInt(5),
						RedeemedAt:     now,
					})
					require.NoError(t, err)

					rejected, err := orders.Reject(ctx, rejectedOrder.ID, req)
					require.NoError(t, err)
					require.Equal(t, orders.OrderStateRejected, rejected.State)

					_, _, err = orders.Accept(ctx, rejectedOrder.ID, req)
					require.ErrorIs(t, err, orders.ErrOrderRejected)
					_, err = orders.FulfillItem(ctx, rejectedItems[0].ID)
					require.ErrorIs(t, err, orders.ErrOrderRejected)

					reloadedRejRedemption, err := queries.GetQuerySet(&coupons.Redemption{}).Filter("ID", rejectedRedemption.ID).Get()
					require.NoError(t, err)
					require.True(t, reloadedRejRedemption.Object.Invalidated)
					require.False(t, reloadedRejRedemption.Object.Counted)

					// 2. Pending order cannot complete until Accepted AND all items Complete
					acceptedOrder, items, err := orders.CreateOrder(
						req,
						customer,
						nil,
						&carts.CartItem{Product: voucherProd, Amount: 1},
						&carts.CartItem{Product: giftProd, Amount: 1},
					)
					require.NoError(t, err)
					acceptedRedemption, err := queries.GetQuerySet(&coupons.Redemption{}).Create(&coupons.Redemption{
						Coupon:         coupon,
						Customer:       customer,
						Order:          acceptedOrder,
						DiscountAmount: decimal.NewFromInt(5),
						RedeemedAt:     now,
					})
					require.NoError(t, err)

					done, err := orders.TryComplete(ctx, acceptedOrder.ID, req)
					require.NoError(t, err)
					require.False(t, done, "pending order must not complete")

					accepted, lines, err := orders.Accept(ctx, acceptedOrder.ID, req)
					require.NoError(t, err)
					require.Equal(t, orders.OrderStateAccepted, accepted.State)
					require.Len(t, lines, 2)

					// Fulfill first item only -> TryComplete remains false
					_, err = orders.FulfillItem(ctx, items[0].ID)
					require.NoError(t, err)
					require.Equal(t, 1, voucherCalls)

					// Re-fulfilling an already-completed item is an idempotent no-op (never re-buys PIN)
					_, err = orders.FulfillItem(ctx, items[0].ID)
					require.NoError(t, err)
					require.Equal(t, 1, voucherCalls)

					done, err = orders.TryComplete(ctx, acceptedOrder.ID, req)
					require.NoError(t, err)
					require.False(t, done, "partially fulfilled order must not complete")

					// Enqueue remaining incomplete items (only items[1]) into orders.Ledger and run worker step
					tasks, err := orders.EnqueueOrderItems(ctx, acceptedOrder.ID)
					require.NoError(t, err)
					require.Len(t, tasks, 1)

					ledg, err := ledger.Ledgers.Get[*orders.OrderItem](ctx, orders.Ledger)
					require.NoError(t, err)
					require.NoError(t, ledg.(ledger.SchedulableLedger[*orders.OrderItem]).RunInSchedule(ctx))
					require.Equal(t, 1, giftcardCalls)

					done, err = orders.TryComplete(ctx, acceptedOrder.ID, req)
					require.NoError(t, err)
					require.True(t, done)

					// Idempotent TryComplete replay does not double-count coupons
					done, err = orders.TryComplete(ctx, acceptedOrder.ID, req)
					require.NoError(t, err)
					require.True(t, done)

					reloadedCoupon, err := queries.GetQuerySet(&coupons.Coupon{}).Filter("ID", coupon.ID).Get()
					require.NoError(t, err)
					require.EqualValues(t, 1, reloadedCoupon.Object.UsageCount)

					reloadedAccRedemption, err := queries.GetQuerySet(&coupons.Redemption{}).Filter("ID", acceptedRedemption.ID).Get()
					require.NoError(t, err)
					require.True(t, reloadedAccRedemption.Object.Counted)
					require.False(t, reloadedAccRedemption.Object.Invalidated)

					// Completed order cannot be rejected
					_, err = orders.Reject(ctx, acceptedOrder.ID, req)
					require.ErrorIs(t, err, orders.ErrOrderAlreadyCompleted)
				},
			},
			&djester.BasicTest{
				Label: "Gift card delivery can retry independently of a delivered voucher",
				Function: func(_ *djester.Tester, t *testing.T) {
					ctx := t.Context()
					req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/checkout", nil)
					_, items, err := orders.CreateOrder(req, customer, nil,
						&carts.CartItem{Product: voucherProd, Amount: 1},
						&carts.CartItem{Product: giftProd, Amount: 1},
					)
					require.NoError(t, err)
					require.Len(t, items, 2)
					require.EqualValues(t, "e2e_giftcard_supplier", items[1].Supplier)

					voucherCalls = 0
					giftcardCalls = 0
					failGiftcard = errors.New("supplier has not issued the gift card")
					t.Cleanup(func() { failGiftcard = nil })

					var giftTask ledger.Task
					for _, item := range items {
						ledg, task, err := ledger.Ledgers.Start(ctx, orders.Ledger, &orders.OrderItem{ID: item.ID, Supplier: item.Supplier})
						require.NoError(t, err)
						require.NoError(t, ledg.(ledger.SchedulableLedger[*orders.OrderItem]).RunInSchedule(ctx))
						if item.Supplier == "e2e_giftcard_supplier" {
							giftTask = task
						}
					}

					require.Equal(t, 1, voucherCalls)
					require.Equal(t, 1, giftcardCalls)

					gift, err := ledger.Ledgers.Progress(ctx, orders.Ledger, giftTask.ID())
					require.NoError(t, err)
					require.Equal(t, ledger.PENDING, gift.Status())
					require.Equal(t, 1, gift.Tries())
					code, message := gift.Failure()
					require.Equal(t, "work_failed", code)
					require.Contains(t, message, failGiftcard.Error())

					// A second poll before the retry is due must leave the supplier alone.
					ledg, _ := ledger.Ledgers.Get[*orders.OrderItem](t.Context(), orders.Ledger)
					require.NoError(t, ledg.(ledger.SchedulableLedger[*orders.OrderItem]).RunInSchedule(ctx))
					require.Equal(t, 1, giftcardCalls)

					for i, item := range items {
						row, err := queries.GetQuerySet(&orders.OrderItem{}).Filter("ID", item.ID).Get()
						require.NoError(t, err)
						require.Equal(t, i == 0, row.Object.Complete, "supplier %s complete", item.Supplier)
						require.Equal(t, i == 0, row.Object.SupplierData.HasData(), "supplier %s data", item.Supplier)
					}

					// Bring the stored retry forward once the supplier can issue the card.
					failGiftcard = nil
					n, err := queries.GetQuerySet(&sqledger.Lease{}).
						Filter("id", drivers.UUID(giftTask.ID())).
						BulkUpdate(expr.As("expiry", expr.V(time.Now().UTC().Add(-time.Second))))
					require.NoError(t, err)
					require.EqualValues(t, 1, n)
					require.NoError(t, ledg.(ledger.SchedulableLedger[*orders.OrderItem]).RunInSchedule(ctx))

					gift, err = ledg.Progress(ctx, giftTask.ID())
					require.NoError(t, err)
					require.Equal(t, ledger.COMPLETED, gift.Status())
					require.Equal(t, 2, gift.Tries())
					code, message = gift.Failure()
					require.Empty(t, code)
					require.Empty(t, message)
					row, err := queries.GetQuerySet(&orders.OrderItem{}).Filter("ID", items[1].ID).Get()
					require.NoError(t, err)
					require.True(t, row.Object.Complete)
					require.Same(t, giftcardBlock, row.Object.SupplierData.Block())
					pin, ok := row.Object.SupplierData.V["pin"].(blocks.BoundBlockValue)
					require.True(t, ok)
					require.Equal(t, "PIN-9988", pin.Data())
				},
			},
			&djester.BasicTest{
				Label: "Missing supplier and missing item produce distinct delivery failures",
				Function: func(_ *djester.Tester, t *testing.T) {
					ctx := t.Context()
					ledg, _ := ledger.Ledgers.Get[*orders.OrderItem](t.Context(), orders.Ledger)
					for _, tc := range []struct {
						name     string
						supplier products.SupplierValue
						want     string
					}{
						{"supplier", "unknown", "supplier \"unknown\" is not found"},
						{"item", "e2e_voucher_supplier", "failed to query for order item"},
					} {
						t.Run(tc.name, func(t *testing.T) {
							task, err := ledg.Start(ctx, &orders.OrderItem{
								ID: drivers.NewULID(), Supplier: tc.supplier,
							})
							require.NoError(t, err)
							require.NoError(t, ledg.(ledger.SchedulableLedger[*orders.OrderItem]).RunInSchedule(ctx))
							state, err := ledg.Progress(ctx, task.ID())
							require.NoError(t, err)
							code, message := state.Failure()
							require.Equal(t, "work_failed", code)
							require.Contains(t, message, tc.want)
							require.Equal(t, ledger.PENDING, state.Status())
							require.Equal(t, 1, state.Tries())
						})
					}
				},
			},
		},
	}

	d.Test(t)
}
