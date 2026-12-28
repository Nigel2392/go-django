//go:build test

package public_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Nigel2392/go-django/contrib/editor"
	auditlogs "github.com/Nigel2392/go-django/contrib/reports/audit_logs"
	"github.com/Nigel2392/go-django/contrib/shop"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/api"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	"github.com/Nigel2392/go-django/contrib/shop/models/carts"
	"github.com/Nigel2392/go-django/contrib/shop/models/categories"
	"github.com/Nigel2392/go-django/contrib/shop/models/coupons"
	"github.com/Nigel2392/go-django/contrib/shop/models/customers"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/contrib/shop/views/public"
	"github.com/Nigel2392/go-django/contrib/translations"
	"github.com/Nigel2392/go-django/contrib/treenode"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles/memory"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware/sessions"
	"github.com/alexedwards/scs/v2"
	"github.com/alexedwards/scs/v2/memstore"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/currency"
)

func TestLocalizedCartsAndPaymentProviders(t *testing.T) {
	mediafiles.RegisterBackend("memory", memory.NewBackend(10))
	mediafiles.SetDefault("memory")

	db, err := drivers.Open(context.Background(), "sqlite3", "file:localized_shop_test?mode=memory&cache=shared")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	previousGlobal := django.Global
	previousSettings := djangoapps.CONFIG.ApplicationSettings
	t.Cleanup(func() {
		django.Global = previousGlobal
		djangoapps.CONFIG.ApplicationSettings = previousSettings
		_ = attrs.ResetDefinitions.Send(context.Background(), nil)
	})

	settings := django.Config(map[string]any{
		django.APPVAR_DATABASE:                   db,
		trans.APPVAR_TRANSLATIONS_ENABLED:        true,
		trans.APPVAR_TRANSLATIONS_DEFAULT_LOCALE: trans.NetherlandsDutch,
		trans.APPVAR_TRANSLATIONS_LOCALES: []trans.Tag{
			trans.NetherlandsDutch,
			trans.GermanGermany,
		},
	})
	m := mux.New()
	django.Global = &django.Application{Settings: settings, Mux: m}
	djangoapps.CONFIG.ApplicationSettings = settings

	modelsToCreate := []attrs.Definer{
		&auditlogs.Entry{},
		&translations.Locale{},
		&categories.Category{},
		&products.Product{},
		&testCartSupplierProduct{},
		&customers.Customer{},
		&carts.Cart{},
		&carts.CartItem{},
		&coupons.Coupon{},
		&coupons.CouponProductThrough{},
		&coupons.Redemption{},
		&orders.OrderState{},
		&orders.Order{},
		&orders.OrderItem{},
		&payments.ProviderAccount{},
		&payments.Payment{},
	}
	for _, mdl := range modelsToCreate {
		attrs.RegisterModel(mdl)
	}
	_ = attrs.ResetDefinitions.Send(context.Background(), nil)

	schemaEditor, err := migrator.GetSchemaEditor(db.Driver())
	require.NoError(t, err)
	for _, mdl := range modelsToCreate {
		require.NoError(t, schemaEditor.CreateTable(context.Background(), migrator.NewModelTable(mdl), true))
	}

	ctx := t.Context()
	for _, tag := range []trans.Tag{trans.NetherlandsDutch, trans.GermanGermany} {
		_, err := queries.GetQuerySet(&translations.Locale{}).WithContext(ctx).Create(&translations.Locale{LanguageTag: tag})
		require.NoError(t, err)
	}

	nlCtx := trans.ContextWithLocale(ctx, trans.NetherlandsDutch)
	deCtx := trans.ContextWithLocale(ctx, trans.GermanGermany)

	nlCat := &categories.Category{Name: "Games NL", Slug: "games-nl"}
	require.NoError(t, treenode.NewTreeQuerySet(&categories.Category{}).WithContext(nlCtx).AddRoot(nlCat))
	deCat := &categories.Category{Name: "Games DE", Slug: "games-de"}
	require.NoError(t, treenode.NewTreeQuerySet(&categories.Category{}).WithContext(deCtx).AddRoot(deCat))

	nlSpec := &testCartSupplierProduct{
		Product: &products.Product{
			Title:    "NL Card 20",
			Slug:     "nl-card-20",
			Category: nlCat,
			Editor:   &editor.EditorJSBlockData{},
			Price:    decimal.RequireFromString("20.00"),
			Image:    &mediafiles.SimpleStoredObject{},
		},
		SKU: "SKU-NL-20",
	}
	nlSpec.Product.Instance = nlSpec
	nlSpec, err = queries.GetQuerySet(&testCartSupplierProduct{}).WithContext(nlCtx).Create(nlSpec)
	require.NoError(t, err)
	nlProd, err := queries.GetQuerySet(&products.Product{}).WithContext(nlCtx).Create(nlSpec.Product)
	require.NoError(t, err)

	deSpec := &testCartSupplierProduct{
		Product: &products.Product{
			Title:    "DE Karte 25",
			Slug:     "de-karte-25",
			Category: deCat,
			Editor:   &editor.EditorJSBlockData{},
			Price:    decimal.RequireFromString("25.00"),
			Image:    &mediafiles.SimpleStoredObject{},
		},
		SKU: "SKU-DE-25",
	}
	deSpec.Product.Instance = deSpec
	deSpec, err = queries.GetQuerySet(&testCartSupplierProduct{}).WithContext(deCtx).Create(deSpec)
	require.NoError(t, err)
	deProd, err := queries.GetQuerySet(&products.Product{}).WithContext(deCtx).Create(deSpec.Product)
	require.NoError(t, err)

	nlProvider := &testPaymentProvider{}
	deProvider := &testPaymentProvider{}
	multiProvider := &testPaymentProvider{}

	payments.RegisterProvider(&payments.PSP{
		Name:         "loc-nl-only",
		TextLabel:    func(context.Context) string { return "NL Only PSP" },
		CurrencyUnit: currency.EUR,
		Locales:      []trans.Tag{trans.NetherlandsDutch},
		Factory:      func(context.Context, *payments.ProviderAccount) (payments.Provider, error) { return nlProvider, nil },
	})
	payments.RegisterProvider(&payments.PSP{
		Name:         "loc-de-only",
		TextLabel:    func(context.Context) string { return "DE Only PSP" },
		CurrencyUnit: currency.EUR,
		Locales:      []trans.Tag{trans.GermanGermany},
		Factory:      func(context.Context, *payments.ProviderAccount) (payments.Provider, error) { return deProvider, nil },
	})
	payments.RegisterProvider(&payments.PSP{
		Name:         "loc-multi",
		TextLabel:    func(context.Context) string { return "Multi PSP" },
		CurrencyUnit: currency.EUR,
		Methods: func(context.Context, price.Money) ([]payments.PaymentMethodSpec, error) {
			return []payments.PaymentMethodSpec{
				{Code: "ideal", Label: "iDEAL", Locales: []trans.Tag{trans.NetherlandsDutch}},
				{Code: "giropay", Label: "Giropay", Locales: []trans.Tag{trans.GermanGermany}},
				{Code: "card", Label: "Card"},
			}, nil
		},
		Factory: func(context.Context, *payments.ProviderAccount) (payments.Provider, error) { return multiProvider, nil },
	})

	nlAcct, err := queries.GetQuerySet(&payments.ProviderAccount{}).WithContext(ctx).Create(&payments.ProviderAccount{InternalName: "loc-nl-only", Enabled: true})
	require.NoError(t, err)
	deAcct, err := queries.GetQuerySet(&payments.ProviderAccount{}).WithContext(ctx).Create(&payments.ProviderAccount{InternalName: "loc-de-only", Enabled: true})
	require.NoError(t, err)
	multiAcct, err := queries.GetQuerySet(&payments.ProviderAccount{}).WithContext(ctx).Create(&payments.ProviderAccount{InternalName: "loc-multi", Enabled: true})
	require.NoError(t, err)

	// Mount minimal session + translator middleware + shop API handlers.
	sm := scs.New()
	sm.Store = memstore.New()
	m.Use(sessions.SessionMiddleware(sm))
	m.Use(translations.TranslatorMiddleware())

	cartAPI := public.CartAPI{}
	payAPI := public.PaymentsAPI{Currency: currency.EUR}
	checkoutAPI := public.CheckoutAPI{
		Currency:   currency.EUR,
		Origin:     "https://shop.example.test",
		ReturnPath: "/return",
	}
	apiRoute := m.Get("/api", nil, "api")
	cRoute := apiRoute.Get("/carts", http.HandlerFunc(cartAPI.GetOrCreateCart), "carts")
	cRoute.Post("/clear", http.HandlerFunc(cartAPI.ClearCart), "clear")
	cRoute.Post("/customer", http.HandlerFunc(cartAPI.SetCustomer), "customer")
	cRoute.Post("/items/add", http.HandlerFunc(cartAPI.AddCartItem), "add_item")
	pRoute := apiRoute.Get("/payments", nil, "payments")
	pRoute.Get("/options", http.HandlerFunc(payAPI.PaymentOptions), "options")
	pRoute.Post("/checkout", http.HandlerFunc(checkoutAPI.Checkout), "checkout")
	pRoute.Post("/webhook/<<account>>", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), "webhook")
	pRoute.Post("/webhook/<<account>>/<<payment>>", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), "webhook_payment")
	_ = shop.APPVAR_SHOP_CURRENCY

	var cookies []*http.Cookie
	doJSON := func(method, path, locale string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			require.NoError(t, json.NewEncoder(&buf).Encode(body))
		}
		req := httptest.NewRequest(method, path, &buf)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if locale != "" {
			req.Header.Set("X-Locale", locale)
		}
		for _, ck := range cookies {
			req.AddCookie(ck)
		}
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, req)
		if resCookies := rec.Result().Cookies(); len(resCookies) > 0 {
			cookies = resCookies
		}
		return rec
	}

	// 1. Add NL product in nl-NL cart.
	rec := doJSON(http.MethodPost, "/api/carts/items/add", "nl-NL", public.CartItemRequest{ProductID: nlProd.ID.String(), Amount: 1})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// 2. Fetching cart under de-DE returns a separate, empty cart.
	rec = doJSON(http.MethodGet, "/api/carts", "de-DE", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var deCartResp api.DataResponse[carts.CartRow]
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &deCartResp))
	require.Empty(t, deCartResp.Data.Items)
	require.NotNil(t, deCartResp.Data.Object.Locale)
	require.Equal(t, trans.GermanGermany, deCartResp.Data.Object.Locale.LanguageTag)

	// 3. Adding NL product under de-DE is rejected with 404.
	rec = doJSON(http.MethodPost, "/api/carts/items/add", "de-DE", public.CartItemRequest{ProductID: nlProd.ID.String(), Amount: 1})
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())

	// 4. Add DE product under de-DE; NL and DE carts remain distinct.
	rec = doJSON(http.MethodPost, "/api/carts/items/add", "de-DE", public.CartItemRequest{ProductID: deProd.ID.String(), Amount: 2})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = doJSON(http.MethodGet, "/api/carts", "nl-NL", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var nlCartResp api.DataResponse[carts.CartRow]
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &nlCartResp))
	require.Len(t, nlCartResp.Data.Items, 1)
	require.Equal(t, nlProd.ID, nlCartResp.Data.Items[0].CartItem.Product.ID)
	require.NotEqual(t, nlCartResp.Data.Object.ID, deCartResp.Data.Object.ID)

	// 5. Payment options are filtered by locale (both PSP-level and method-level).
	rec = doJSON(http.MethodGet, "/api/payments/options", "nl-NL", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var nlOpts api.DataResponse[[]public.PaymentOption]
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &nlOpts))
	nlKeys := make([]string, 0, len(nlOpts.Data))
	for _, opt := range nlOpts.Data {
		nlKeys = append(nlKeys, opt.AccountID.String()+":"+opt.Method)
	}
	require.Contains(t, nlKeys, nlAcct.ID.String()+":")
	require.Contains(t, nlKeys, multiAcct.ID.String()+":ideal")
	require.Contains(t, nlKeys, multiAcct.ID.String()+":card")
	require.NotContains(t, nlKeys, deAcct.ID.String()+":")
	require.NotContains(t, nlKeys, multiAcct.ID.String()+":giropay")

	rec = doJSON(http.MethodGet, "/api/payments/options", "de-DE", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var deOpts api.DataResponse[[]public.PaymentOption]
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &deOpts))
	deKeys := make([]string, 0, len(deOpts.Data))
	for _, opt := range deOpts.Data {
		deKeys = append(deKeys, opt.AccountID.String()+":"+opt.Method)
	}
	require.Contains(t, deKeys, deAcct.ID.String()+":")
	require.Contains(t, deKeys, multiAcct.ID.String()+":giropay")
	require.Contains(t, deKeys, multiAcct.ID.String()+":card")
	require.NotContains(t, deKeys, nlAcct.ID.String()+":")
	require.NotContains(t, deKeys, multiAcct.ID.String()+":ideal")

	// 6. Checkout rejects disallowed locale PSP/method and forwards locale on allowed checkout.
	rec = doJSON(http.MethodPost, "/api/carts/customer", "de-DE", public.CartCustomerRequest{
		Email: "buyer-de@example.test", FirstName: "Hans", LastName: "Tester",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = doJSON(http.MethodPost, "/api/payments/checkout", "de-DE", public.PaymentCheckoutRequest{AccountID: nlAcct.ID.String()})
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())

	rec = doJSON(http.MethodPost, "/api/payments/checkout", "de-DE", public.PaymentCheckoutRequest{AccountID: multiAcct.ID.String(), Method: "ideal"})
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())

	rec = doJSON(http.MethodPost, "/api/payments/checkout", "de-DE", public.PaymentCheckoutRequest{AccountID: multiAcct.ID.String(), Method: "giropay"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, multiProvider.requests, 1)
	require.Equal(t, "de-DE", multiProvider.requests[0].Locale)
	require.Equal(t, "giropay", multiProvider.requests[0].Method)

	// 7. Checking out de-DE cart left nl-NL cart active and untouched.
	rec = doJSON(http.MethodGet, "/api/carts", "nl-NL", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var nlAfter api.DataResponse[carts.CartRow]
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &nlAfter))
	require.Len(t, nlAfter.Data.Items, 1)
	require.Equal(t, nlProd.ID, nlAfter.Data.Items[0].CartItem.Product.ID)
}
