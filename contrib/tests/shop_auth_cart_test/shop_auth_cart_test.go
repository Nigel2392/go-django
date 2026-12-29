//go:build test

package shop_auth_cart_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/auth"
	"github.com/Nigel2392/go-django/contrib/auth/users"
	"github.com/Nigel2392/go-django/contrib/editor"
	auditlogs "github.com/Nigel2392/go-django/contrib/reports/audit_logs"
	"github.com/Nigel2392/go-django/contrib/session"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/api"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/price"
	_ "github.com/Nigel2392/go-django/contrib/shop/core/shared/relations/modelkeys"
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
	"github.com/Nigel2392/go-django/queries/src/fields"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/queries/src/models"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles/memory"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware/sessions"
	"github.com/alexedwards/scs/v2"
	"github.com/justinas/nosurf"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/currency"
)

type testShopProduct struct {
	*products.Product
	SKU string
}

func (p *testShopProduct) ProductPrice(ctx context.Context) price.Money {
	return price.Money{
		Currency: currency.EUR,
		Amount:   p.Price,
	}
}

func (p *testShopProduct) FieldDefs(ctx context.Context) attrs.Definitions {
	if p.Product == nil {
		p.Product = &products.Product{Instance: p}
	}
	return attrs.Make[*testShopProduct, any](ctx, p,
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
		fattrs.Field(p, "SKU", &p.SKU, func() fattrs.PtrFieldConfig[*testShopProduct, string] {
			return fattrs.PtrFieldConfig[*testShopProduct, string]{
				Config: attrs.Config{
					Blank: true,
				},
			}
		}),
	)
}

func TestCartAuthLifecycleWithCSRF(t *testing.T) {
	mediafiles.RegisterBackend("memory", memory.NewBackend(10))
	mediafiles.SetDefault("memory")

	db, err := drivers.Open(context.Background(), "sqlite3", "file:shop_auth_cart_test?mode=memory&cache=shared")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	previousGlobal := django.Global
	previousSettings := djangoapps.CONFIG.ApplicationSettings
	previousAuth := *auth.Auth
	t.Cleanup(func() {
		django.Global = previousGlobal
		djangoapps.CONFIG.ApplicationSettings = previousSettings
		*auth.Auth = previousAuth
		_ = attrs.ResetDefinitions.Send(context.Background(), nil)
	})

	sm := scs.New()
	sm.Store = session.NewQueryStore(db)

	contenttypes.Register(&contenttypes.ContentTypeDefinition{
		ContentObject:  &auth.User{},
		GetLabel:       trans.S("User"),
		GetPluralLabel: trans.S("Users"),
	})

	modelsToCreate := []attrs.Definer{
		&session.Session{},
		&auth.User{},
		&users.Group{},
		&users.Permission{},
		&users.UserGroup{},
		&users.GroupPermission{},
		&users.UserPermission{},
		&auditlogs.Entry{},
		&translations.Locale{},
		&categories.Category{},
		&products.Product{},
		&testShopProduct{},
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

	django.Global = nil
	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_DATABASE:                   db,
			django.APPVAR_SESSION_MANAGER:            sm,
			auth.APPVAR_AUTH_EMAIL_LOGIN:             true,
			trans.APPVAR_TRANSLATIONS_ENABLED:        true,
			trans.APPVAR_TRANSLATIONS_DEFAULT_LOCALE: trans.NetherlandsDutch,
			trans.APPVAR_TRANSLATIONS_LOCALES: []trans.Tag{
				trans.NetherlandsDutch,
				trans.BritishEnglish,
			},
		}),
		django.Flag(
			django.FlagSkipDepsCheck,
			django.FlagSkipChecks,
			django.FlagSkipCmds,
		),
		django.Apps(func() django.AppConfig {
			cfg := apps.NewDBAppConfig("shop")
			cfg.ModelObjects = modelsToCreate
			return cfg
		}),
	)
	require.NoError(t, app.Initialize())

	auth.Auth.Session = sm
	auth.Auth.LoginWithEmail = true
	auth.Auth.LoginReverseURL = "auth:login"

	ctx := t.Context()

	// Ensure real session rotation/destruction runs under both -tags="test" and -tags="testing_auth test".
	loginRecv, err := core.SIGNAL_USER_LOGGED_IN.Listen(ctx, func(_ context.Context, _ signals.Signal[core.UserWithRequest], uwr core.UserWithRequest) error {
		u, ok := uwr.User.(*auth.User)
		if !ok || u == nil || uwr.Req == nil {
			return nil
		}
		sess := sessions.Retrieve(uwr.Req)
		if sess == nil {
			return nil
		}
		if cur, has := sess.Get(auth.SESSION_COOKIE_NAME).(uint64); !has || cur != u.ID {
			if err := sess.RenewToken(); err != nil {
				return err
			}
			sess.Set(auth.SESSION_COOKIE_NAME, u.ID)
		}
		return nil
	})
	require.NoError(t, err)
	logoutRecv, err := core.SIGNAL_USER_LOGGED_OUT.Listen(ctx, func(_ context.Context, _ signals.Signal[core.UserWithRequest], uwr core.UserWithRequest) error {
		if uwr.Req == nil {
			return nil
		}
		sess := sessions.Retrieve(uwr.Req)
		if sess == nil {
			return nil
		}
		if sess.Get(auth.SESSION_COOKIE_NAME) != nil {
			return sess.Destroy()
		}
		return nil
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = core.SIGNAL_USER_LOGGED_IN.Disconnect(ctx, loginRecv)
		_ = core.SIGNAL_USER_LOGGED_OUT.Disconnect(ctx, logoutRecv)
	})

	schemaEditor, err := migrator.GetSchemaEditor(db.Driver())
	require.NoError(t, err)
	for _, mdl := range modelsToCreate {
		require.NoError(t, schemaEditor.CreateTable(context.Background(), migrator.NewModelTable(mdl), true))
	}

	for _, tag := range []trans.Tag{trans.NetherlandsDutch, trans.BritishEnglish} {
		_, err := queries.GetQuerySet(&translations.Locale{}).WithContext(ctx).Create(&translations.Locale{LanguageTag: tag})
		require.NoError(t, err)
	}

	user := models.Setup(ctx, &auth.User{
		Email:     drivers.MustParseEmail("buyer@example.test"),
		Username:  "buyer",
		FirstName: "Buyer",
		LastName:  "Test",
		Password:  auth.NewPassword("SuperSecret123!"),
		Base: users.Base{
			IsActive: true,
		},
	})
	user, err = auth.GetUserQuerySet().WithContext(ctx).Create(user)
	require.NoError(t, err)

	nlCtx := trans.ContextWithLocale(ctx, trans.NetherlandsDutch)
	nlCat := &categories.Category{Name: "Games NL", Slug: "games-nl"}
	require.NoError(t, treenode.NewTreeQuerySet(&categories.Category{}).WithContext(nlCtx).AddRoot(nlCat))

	nlSpec := &testShopProduct{
		Product: &products.Product{
			Title:    "NL Card 20",
			Slug:     "nl-card-20",
			Category: nlCat,
			Editor:   &editor.EditorJSBlockData{},
			Price:    decimal.RequireFromString("20.00"),
			Image:    &mediafiles.SimpleStoredObject{},
		},
		SKU: "SKU-NL-AUTH",
	}
	nlSpec.Product.Instance = nlSpec
	nlSpec, err = queries.GetQuerySet(&testShopProduct{}).WithContext(nlCtx).Create(nlSpec)
	require.NoError(t, err)
	nlProd, err := queries.GetQuerySet(&products.Product{}).WithContext(nlCtx).Create(nlSpec.Product)
	require.NoError(t, err)

	m := app.Mux
	m.Use(sessions.SessionMiddleware(sm))
	m.Use(auth.AddUserMiddleware())
	m.Use(translations.TranslatorMiddleware())

	cartAPI := public.CartAPI{}
	apiRoute := m.Get("/api", nil, "api")
	cRoute := apiRoute.Get("/carts", http.HandlerFunc(cartAPI.GetOrCreateCart), "carts")
	cRoute.Post("/clear", http.HandlerFunc(cartAPI.ClearCart), "clear")
	cRoute.Post("/customer", http.HandlerFunc(cartAPI.SetCustomer), "customer")
	cRoute.Post("/items/add", http.HandlerFunc(cartAPI.AddCartItem), "add_item")
	cRoute.Post("/items/remove", http.HandlerFunc(cartAPI.RemoveCartItem), "remove_item")

	m.Get("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/nl-nl/", http.StatusFound)
	}), "root")
	m.Get("/nl-nl/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(nosurf.Token(r)))
	}), "nl_index")

	authRoute := m.Any("/auth", nil, "auth")
	authRoute.Handle(mux.GET, "/login", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(nosurf.Token(r)))
	}), "login")
	authRoute.Handle(mux.POST, "/login", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := auth.Login(r, user); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}))
	authRoute.Handle(mux.POST, "/logout", http.HandlerFunc(auth.LogoutView), "logout")

	srv, err := app.TestServe(true)
	require.NoError(t, err)
	t.Cleanup(func() { _ = app.Quit() })

	newClient := func(t *testing.T) *http.Client {
		t.Helper()
		jar, err := cookiejar.New(nil)
		require.NoError(t, err)
		return &http.Client{
			Jar: jar,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}

	getPageCSRF := func(t *testing.T, cl *http.Client, path string) (*http.Response, string) {
		t.Helper()
		resp, err := cl.Get(srv.URL + path)
		require.NoError(t, err)
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp, string(b)
	}

	doFormPost := func(t *testing.T, cl *http.Client, path, csrf string) *http.Response {
		t.Helper()
		form := url.Values{"csrf_token": {csrf}}
		req, err := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(form.Encode()))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		resp, err := cl.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		return resp
	}

	doAPI := func(t *testing.T, cl *http.Client, method, path, locale, csrf string, body any) (*http.Response, []byte) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			var buf bytes.Buffer
			require.NoError(t, json.NewEncoder(&buf).Encode(body))
			rdr = &buf
		}
		req, err := http.NewRequest(method, srv.URL+path, rdr)
		require.NoError(t, err)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if locale != "" {
			req.Header.Set("X-Locale", locale)
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		resp, err := cl.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp, b
	}

	t.Run("SubpathEntry_Login_GetCartShowsItems_PostCartSucceeds", func(t *testing.T) {
		_, _ = queries.GetQuerySet(&carts.CartItem{}).Delete()
		_, _ = queries.GetQuerySet(&carts.Cart{}).Delete()

		// 1. Seed a signed-in user cart with 2 items.
		cl1 := newClient(t)
		_, csrf1 := getPageCSRF(t, cl1, "/auth/login")
		loginResp := doFormPost(t, cl1, "/auth/login", csrf1)
		require.Equal(t, http.StatusSeeOther, loginResp.StatusCode)

		resp, body := doAPI(t, cl1, http.MethodPost, "/api/carts/items/add", "nl-NL", csrf1, public.CartItemRequest{
			ProductID: nlProd.ID.String(),
			Amount:    2,
		})
		require.Equal(t, http.StatusOK, resp.StatusCode, "initial signed-in add failed: %s", string(body))

		// 2. Fresh client lands directly on /auth/login (no root "/" csrf_token cookie yet).
		cl2 := newClient(t)
		loginPageResp, loginCSRF := getPageCSRF(t, cl2, "/auth/login")
		var csrfCookie *http.Cookie
		for _, ck := range loginPageResp.Cookies() {
			if ck.Name == nosurf.CookieName {
				csrfCookie = ck
			}
		}
		require.NotNil(t, csrfCookie, "expected csrf_token cookie on GET /auth/login")
		require.Equal(t, "/", csrfCookie.Path)
		require.True(t, csrfCookie.HttpOnly)
		require.Equal(t, http.SameSiteLaxMode, csrfCookie.SameSite)

		// Navigation mounts cart controller on /auth/login -> GET /api/carts while signed out.
		resp, body = doAPI(t, cl2, http.MethodGet, "/api/carts", "nl-NL", "", nil)
		require.Equal(t, http.StatusOK, resp.StatusCode, "unauth GET /api/carts failed: %s", string(body))
		for _, ck := range resp.Cookies() {
			require.NotEqual(t, nosurf.CookieName, ck.Name, "GET /api/carts must reuse root csrf_token cookie")
		}

		// 3. Sign in via /auth/login -> 303 "/" -> 302 "/nl-nl/".
		loginResp2 := doFormPost(t, cl2, "/auth/login", loginCSRF)
		require.Equal(t, http.StatusSeeOther, loginResp2.StatusCode)

		rootResp, _ := getPageCSRF(t, cl2, "/")
		require.Equal(t, http.StatusFound, rootResp.StatusCode)
		_, pageCSRF := getPageCSRF(t, cl2, "/nl-nl/")

		// 4. GET /api/carts shows the user's existing items, and cart mutations succeed.
		resp, body = doAPI(t, cl2, http.MethodGet, "/api/carts", "nl-NL", "", nil)
		require.Equal(t, http.StatusOK, resp.StatusCode, "re-logged-in GET /api/carts failed: %s", string(body))
		var got api.DataResponse[carts.CartRow]
		require.NoError(t, json.Unmarshal(body, &got))
		require.Len(t, got.Data.Items, 1)
		require.Equal(t, uint64(2), got.Data.Items[0].CartItem.Amount)

		resp, body = doAPI(t, cl2, http.MethodPost, "/api/carts/items/add", "nl-NL", pageCSRF, public.CartItemRequest{
			ProductID: nlProd.ID.String(),
			Amount:    1,
		})
		require.Equal(t, http.StatusOK, resp.StatusCode, "POST /api/carts/items/add after re-login failed: %s", string(body))

		resp, body = doAPI(t, cl2, http.MethodPost, "/api/carts/items/remove", "nl-NL", pageCSRF, public.CartItemRequest{
			ProductID: nlProd.ID.String(),
			Amount:    1,
		})
		require.Equal(t, http.StatusOK, resp.StatusCode, "POST /api/carts/items/remove after re-login failed: %s", string(body))

		resp, body = doAPI(t, cl2, http.MethodPost, "/api/carts/clear", "nl-NL", pageCSRF, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode, "POST /api/carts/clear after re-login failed: %s", string(body))
	})

	t.Run("SignedIn_Add_Logout_VisitLogin_ReLogin_Interact", func(t *testing.T) {
		_, _ = queries.GetQuerySet(&carts.CartItem{}).Delete()
		_, _ = queries.GetQuerySet(&carts.Cart{}).Delete()

		cl := newClient(t)

		// 1. Land on /nl-nl/, sign in, and add items to cart.
		_, nlCSRF := getPageCSRF(t, cl, "/nl-nl/")
		loginResp := doFormPost(t, cl, "/auth/login", nlCSRF)
		require.Equal(t, http.StatusSeeOther, loginResp.StatusCode)

		resp, body := doAPI(t, cl, http.MethodPost, "/api/carts/items/add", "nl-NL", nlCSRF, public.CartItemRequest{
			ProductID: nlProd.ID.String(),
			Amount:    3,
		})
		require.Equal(t, http.StatusOK, resp.StatusCode, "signed-in add failed: %s", string(body))

		// 2. Sign out and visit /auth/login (triggers GET /api/carts while signed out).
		logoutResp := doFormPost(t, cl, "/auth/logout", nlCSRF)
		require.Equal(t, http.StatusSeeOther, logoutResp.StatusCode)

		_, loginCSRF := getPageCSRF(t, cl, "/auth/login")
		resp, body = doAPI(t, cl, http.MethodGet, "/api/carts", "nl-NL", "", nil)
		require.Equal(t, http.StatusOK, resp.StatusCode, "unauth GET /api/carts failed: %s", string(body))

		// 3. Sign in again and return to /nl-nl/.
		loginResp2 := doFormPost(t, cl, "/auth/login", loginCSRF)
		require.Equal(t, http.StatusSeeOther, loginResp2.StatusCode)
		_, pageCSRF := getPageCSRF(t, cl, "/nl-nl/")

		// 4. Items remain in the user's cart and all cart mutations succeed.
		resp, body = doAPI(t, cl, http.MethodGet, "/api/carts", "nl-NL", "", nil)
		require.Equal(t, http.StatusOK, resp.StatusCode, "re-logged-in GET /api/carts failed: %s", string(body))
		var got api.DataResponse[carts.CartRow]
		require.NoError(t, json.Unmarshal(body, &got))
		require.Len(t, got.Data.Items, 1)
		require.Equal(t, uint64(3), got.Data.Items[0].CartItem.Amount)

		resp, body = doAPI(t, cl, http.MethodPost, "/api/carts/items/add", "nl-NL", pageCSRF, public.CartItemRequest{
			ProductID: nlProd.ID.String(),
			Amount:    2,
		})
		require.Equal(t, http.StatusOK, resp.StatusCode, "add after re-login failed: %s", string(body))

		resp, body = doAPI(t, cl, http.MethodPost, "/api/carts/items/remove", "nl-NL", pageCSRF, public.CartItemRequest{
			ProductID: nlProd.ID.String(),
			Amount:    1,
		})
		require.Equal(t, http.StatusOK, resp.StatusCode, "remove after re-login failed: %s", string(body))

		resp, body = doAPI(t, cl, http.MethodPost, "/api/carts/clear", "nl-NL", pageCSRF, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode, "clear after re-login failed: %s", string(body))
	})
}
