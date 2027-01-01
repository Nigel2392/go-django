//go:build test
// +build test

package adminviews_test

import (
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/shop/core/util/paystate"
	"github.com/Nigel2392/go-django/contrib/shop/models/customers"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	"github.com/Nigel2392/go-django/djester"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/PuerkitoBio/goquery"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func adminOrderListUITests() []djester.Test {
	return []djester.Test{
		&djester.BasicTest{
			Label: "ViewOrderList renders enriched columns, newest-first order, escaping, sorting, and filters",
			Function: func(d *djester.Tester, t *testing.T) {
				loginResp, err := d.Login("admin_user")
				require.NoError(t, err)
				loginResp.Body.Close()
				defer d.Logout()

				custAlice, err := queries.GetQuerySet(&customers.Customer{}).Create(&customers.Customer{
					Email:     drivers.MustParseEmail("alice.list@example.test"),
					FirstName: "Alice",
					LastName:  "<Smith>",
				})
				require.NoError(t, err)
				custBob, err := queries.GetQuerySet(&customers.Customer{}).Create(&customers.Customer{
					Email:     drivers.MustParseEmail("bob.list@example.test"),
					FirstName: "Bob",
					LastName:  "Jones",
				})
				require.NoError(t, err)
				custCharlie, err := queries.GetQuerySet(&customers.Customer{}).Create(&customers.Customer{
					Email:     drivers.MustParseEmail("charlie.list@example.test"),
					FirstName: "Charlie",
					LastName:  "Brown",
				})
				require.NoError(t, err)

				// Sleep briefly between creates so ULID timestamps are strictly increasing.
				orderPending, err := queries.GetQuerySet(&orders.Order{}).Create(&orders.Order{
					Customer:  custAlice,
					State:     orders.OrderStatePending,
					Processed: false,
					Completed: false,
				})
				require.NoError(t, err)
				_, err = queries.GetQuerySet(&orders.OrderItem{}).Create(&orders.OrderItem{
					Order:     orderPending,
					ItemPrice: decimal.RequireFromString("12.50"),
					Amount:    2,
				})
				require.NoError(t, err)
				_, err = queries.GetQuerySet(&orders.OrderItem{}).Create(&orders.OrderItem{
					Order:     orderPending,
					ItemPrice: decimal.RequireFromString("12.50"),
					Amount:    1,
				})
				require.NoError(t, err)

				time.Sleep(2 * time.Millisecond)

				orderPaid, err := queries.GetQuerySet(&orders.Order{}).Create(&orders.Order{
					Customer:  custBob,
					State:     orders.OrderStateAccepted,
					Processed: true,
					Completed: true,
				})
				require.NoError(t, err)
				_, err = queries.GetQuerySet(&orders.OrderItem{}).Create(&orders.OrderItem{
					Order:     orderPaid,
					ItemPrice: decimal.RequireFromString("24.975"),
					Amount:    2,
				})
				require.NoError(t, err)
				_, err = queries.GetQuerySet(&payments.Payment{}).Create(&payments.Payment{
					Order:         orderPaid,
					Provider:      "paynl",
					Method:        "ideal",
					TransactionID: sql.NullString{String: "TX-OLD-001", Valid: true},
					State:         paystate.STATUS_FAILURE,
					Amount:        decimal.RequireFromString("49.95"),
					Currency:      "EUR",
				})
				require.NoError(t, err)
				time.Sleep(2 * time.Millisecond)
				_, err = queries.GetQuerySet(&payments.Payment{}).Create(&payments.Payment{
					Order:         orderPaid,
					Provider:      "mollie",
					Method:        "creditcard",
					TransactionID: sql.NullString{String: "TX-NEW-002", Valid: true},
					State:         paystate.STATUS_PAID,
					Amount:        decimal.RequireFromString("49.95"),
					Currency:      "EUR",
				})
				require.NoError(t, err)

				time.Sleep(2 * time.Millisecond)

				orderRejected, err := queries.GetQuerySet(&orders.Order{}).Create(&orders.Order{
					Customer:  custCharlie,
					State:     orders.OrderStateRejected,
					Processed: true,
					Completed: false,
				})
				require.NoError(t, err)
				_, err = queries.GetQuerySet(&orders.OrderItem{}).Create(&orders.OrderItem{
					Order:     orderRejected,
					ItemPrice: decimal.RequireFromString("19.00"),
					Amount:    1,
				})
				require.NoError(t, err)
				_, err = queries.GetQuerySet(&payments.Payment{}).Create(&payments.Payment{
					Order:         orderRejected,
					Provider:      "stripe",
					Method:        "bancontact",
					TransactionID: sql.NullString{String: "TX-REJ-003", Valid: true},
					State:         paystate.STATUS_CANCEL,
					Amount:        decimal.RequireFromString("19.00"),
					Currency:      "USD",
				})
				require.NoError(t, err)

				listURL := admin.AdminSite.Reverse("shop:orders")
				getList := func(query url.Values) (*goquery.Document, string) {
					t.Helper()
					resp, err := d.Get(listURL, nil, query)
					require.NoError(t, err)
					defer resp.Body.Close()
					require.Equal(t, http.StatusOK, resp.StatusCode)
					doc, err := resp.DOM()
					require.NoError(t, err)
					html, err := doc.Html()
					require.NoError(t, err)
					return doc, html
				}

				findOrderRowText := func(doc *goquery.Document, orderID string) string {
					t.Helper()
					var found string
					doc.Find("tbody tr").Each(func(_ int, tr *goquery.Selection) {
						txt := tr.Text()
						if strings.Contains(txt, orderID) {
							found = txt
						}
					})
					return found
				}

				// 1. Default view: columns, newest-first ordering, badges, escaping, totals, item counts, Add button.
				doc, html := getList(nil)
				headerText := doc.Find("thead").Text()
				for _, col := range []string{"Order ID", "Created", "Customer", "State", "Payment", "Total", "Items", "Processed", "Completed"} {
					require.Contains(t, headerText, col)
				}
				require.Greater(t, doc.Find(`a[href*="/orders/add"]`).Length(), 0, "expected Add order header link")

				idxRejected := strings.Index(html, orderRejected.ID.String())
				idxPaid := strings.Index(html, orderPaid.ID.String())
				idxPending := strings.Index(html, orderPending.ID.String())
				require.True(t, idxRejected >= 0 && idxPaid >= 0 && idxPending >= 0, "expected all 3 seeded orders in list")
				require.Less(t, idxRejected, idxPaid, "expected newest order (rejected) before paid order")
				require.Less(t, idxPaid, idxPending, "expected paid order before oldest pending order")

				// Customer HTML escaping
				require.Zero(t, doc.Find("smith").Length(), "customer last name HTML must be escaped")

				pendingRow := findOrderRowText(doc, orderPending.ID.String())
				require.Contains(t, pendingRow, "Alice <Smith>")
				require.Contains(t, pendingRow, "alice.list@example.test")
				require.Contains(t, pendingRow, "Order Pending")
				require.Contains(t, pendingRow, "No payment")
				require.Contains(t, pendingRow, "37.50")

				paidRow := findOrderRowText(doc, orderPaid.ID.String())
				require.Contains(t, paidRow, "Bob Jones")
				require.Contains(t, paidRow, "bob.list@example.test")
				require.Contains(t, paidRow, "Order Accepted")
				require.Contains(t, paidRow, "mollie (creditcard)")
				require.Contains(t, paidRow, "+1")
				require.Contains(t, paidRow, "€ 49.95")

				rejectedRow := findOrderRowText(doc, orderRejected.ID.String())
				require.Contains(t, rejectedRow, "Charlie Brown")
				require.Contains(t, rejectedRow, "Order Rejected")
				require.Contains(t, rejectedRow, "stripe (bancontact)")
				require.Contains(t, rejectedRow, "$ 19.00")

				// 2. Explicit ascending ID sort overrides default -ID.
				_, ascHTML := getList(url.Values{"sort": {"ID"}})
				require.Less(t, strings.Index(ascHTML, orderPending.ID.String()), strings.Index(ascHTML, orderPaid.ID.String()))
				require.Less(t, strings.Index(ascHTML, orderPaid.ID.String()), strings.Index(ascHTML, orderRejected.ID.String()))

				// 3. State filter.
				stateDoc, _ := getList(url.Values{"filters-state": {string(orders.OrderStateRejected)}})
				stateBody := stateDoc.Find("tbody").Text()
				require.Contains(t, stateBody, orderRejected.ID.String())
				require.NotContains(t, stateBody, orderPaid.ID.String())
				require.NotContains(t, stateBody, orderPending.ID.String())

				// 4. Payment state filter.
				payDoc, _ := getList(url.Values{"filters-payment_state": {string(paystate.STATUS_PAID)}})
				payBody := payDoc.Find("tbody").Text()
				require.Contains(t, payBody, orderPaid.ID.String())
				require.NotContains(t, payBody, orderPending.ID.String())
				require.NotContains(t, payBody, orderRejected.ID.String())

				// 4b. PSP provider and submethod filter.
				provDoc, _ := getList(url.Values{"filters-payment_method": {"p|mollie"}})
				provBody := provDoc.Find("tbody").Text()
				require.Contains(t, provBody, orderPaid.ID.String())
				require.NotContains(t, provBody, orderPending.ID.String())
				require.NotContains(t, provBody, orderRejected.ID.String())

				subDoc, _ := getList(url.Values{"filters-payment_method": {"m|stripe|bancontact"}})
				subBody := subDoc.Find("tbody").Text()
				require.Contains(t, subBody, orderRejected.ID.String())
				require.NotContains(t, subBody, orderPaid.ID.String())
				require.NotContains(t, subBody, orderPending.ID.String())

				// Also matches earlier attempt's PSP/submethod on an order with retries.
				retrySubDoc, _ := getList(url.Values{"filters-payment_method": {"m|paynl|ideal"}})
				retrySubBody := retrySubDoc.Find("tbody").Text()
				require.Contains(t, retrySubBody, orderPaid.ID.String())
				require.NotContains(t, retrySubBody, orderRejected.ID.String())

				// 5. Completed filter.
				compDoc, _ := getList(url.Values{"filters-completed": {"true"}})
				compBody := compDoc.Find("tbody").Text()
				require.Contains(t, compBody, orderPaid.ID.String())
				require.NotContains(t, compBody, orderPending.ID.String())
				require.NotContains(t, compBody, orderRejected.ID.String())

				incompDoc, _ := getList(url.Values{"filters-completed": {"false"}})
				incompBody := incompDoc.Find("tbody").Text()
				require.Contains(t, incompBody, orderPending.ID.String())
				require.Contains(t, incompBody, orderRejected.ID.String())
				require.NotContains(t, incompBody, orderPaid.ID.String())

				// 6. Search by customer email, payment transaction ID, payment method, and order ID.
				for _, tc := range []struct {
					name    string
					query   string
					expect  string
					exclude []string
				}{
					{
						name:    "customer email",
						query:   "alice.list@example.test",
						expect:  orderPending.ID.String(),
						exclude: []string{orderPaid.ID.String(), orderRejected.ID.String()},
					},
					{
						name:    "payment transaction ID",
						query:   "TX-NEW-002",
						expect:  orderPaid.ID.String(),
						exclude: []string{orderPending.ID.String(), orderRejected.ID.String()},
					},
					{
						name:    "payment method",
						query:   "bancontact",
						expect:  orderRejected.ID.String(),
						exclude: []string{orderPending.ID.String(), orderPaid.ID.String()},
					},
					{
						name:    "order ID",
						query:   orderPaid.ID.String(),
						expect:  orderPaid.ID.String(),
						exclude: []string{orderPending.ID.String(), orderRejected.ID.String()},
					},
				} {
					t.Run(tc.name, func(t *testing.T) {
						sDoc, _ := getList(url.Values{"filters-search": {tc.query}})
						body := sDoc.Find("tbody").Text()
						require.Contains(t, body, tc.expect)
						for _, ex := range tc.exclude {
							require.NotContains(t, body, ex)
						}
					})
				}
			},
		},
	}
}
