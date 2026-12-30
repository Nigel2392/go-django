package main

import (
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/mail"
	"os"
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
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/views/public"
	"github.com/Nigel2392/go-django/examples/commerce/tutorial/store"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles"
	mediafs "github.com/Nigel2392/go-django/src/core/filesystem/mediafiles/fs"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/secrets"
	"github.com/justinas/nosurf"
	"golang.org/x/text/currency"
)

func main() {
	port := flag.String("port", "8080", "port for the local commerce tutorial server")
	flag.Parse()
	if err := run(*port); err != nil {
		log.Fatal(err)
	}
}

func run(port string) error {

	os.MkdirAll("./.private/shop", 0755)
	//	os.Remove("./.private/commerce/db.sqlite3")
	//	dst, err := os.Create("./.private/commerce/db.sqlite3")
	//	if err != nil {
	//		panic(err)
	//	}
	//
	//	src, err := os.Open("./.private/commerce/db.sqlite3")
	//	if err != nil {
	//		panic(err)
	//	}
	//
	//	io.Copy(dst, src)
	//	dst.Close()
	//	src.Close()
	// This is the filesystem which will be used
	var mediaBackend = mediafs.NewBackend("./.private/shop/media", 0)
	mediafiles.RegisterBackend("filesystem", mediaBackend)
	mediafiles.SetDefault("filesystem")

	db, err := drivers.Open(context.Background(), "sqlite3", "./.private/shop/db.sqlite3")
	if err != nil {
		panic(err)
	}

	if err != nil {
		return err
	}
	defer db.Close()

	app, err := newTutorialApp(db, port)
	if err != nil {
		return err
	}

	app.Log.SetLevel(
		logger.DBG,
	)

	var created bool
	var user = &auth.User{}
	var e, _ = mail.ParseAddress("admin@localhost")
	user.Email = (*drivers.Email)(e)
	user.Username = "admin"
	user.IsAdministrator = true
	user.IsActive = true
	user.Password = auth.NewPassword("Administrator123!")

	if user, created, err = queries.GetQuerySet(&auth.User{}).Filter("Email", e.Address).GetOrCreate(user); err != nil {
		panic(fmt.Errorf("failed to create admin user: %w", err))
	}

	if created {
		logger.Infof(context.Background(),

			"Admin user created: %v %s %s %t %t", user.ID, user.Username, user.Email, user.IsAdministrator, user.IsActive)
	} else {
		logger.Infof(context.Background(),

			"Admin user already exists: %v %s %s %t %t", user.ID, user.Username, user.Email, user.IsAdministrator, user.IsActive)
	}

	// Start the developer-owned sqledger fulfillment loop tied to the process lifecycle.
	store.StartFulfillmentWorker(context.Background(), 400*time.Millisecond)

	fmt.Printf("ArcadeVault commerce tutorial running at http://127.0.0.1:%s\n", port)
	return app.Serve()
}

func newTutorialApp(db drivers.Database, port string) (*django.Application, error) {

	django.HOOK_SETUP_NOSURF.Register(0, django.NosurfSetupHook(func(_ *django.Application, h *nosurf.CSRFHandler) {
		h.SetIsTLSFunc(func(r *http.Request) bool { return r.TLS != nil })
	}))

	key := "super-secret-test-key"
	hash := sha256.Sum256([]byte(key))
	origin := fmt.Sprintf("http://127.0.0.1:%s", port)
	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_DATABASE:                 db,
			django.APPVAR_HOST:                     "127.0.0.1",
			django.APPVAR_PORT:                     port,
			django.APPVAR_ALLOWED_HOSTS:            []string{"127.0.0.1", "localhost"},
			secrets.APPVAR_SECRET_KEY:              string(hash[:]),
			auth.APPVAR_AUTH_EMAIL_LOGIN:           true,
			migrator.APPVAR_MIGRATION_DIR:          "./.private/shop/migrations",
			shop.APPVAR_SHOP_CURRENCY:              currency.EUR,
			shop.APPVAR_SHOP_CHECKOUT_ORIGIN:       origin,
			shop.APPVAR_SHOP_CHECKOUT_RETURN_PATH:  store.CheckoutReturnPath,
			shop.APPVAR_SHOP_CHECKOUT_GUARD:        orders.CheckoutGuardFunc(store.ValidateCheckout),
			shop.APPVAR_SHOP_PAYMENT_OPTION_FILTER: public.PaymentOptionFilterFunc(store.AllowPaymentOption),
		}),
		django.Apps(
			migrator.NewAppConfig,
			session.NewAppConfig,
			messages.NewAppConfig,
			auth.NewAppConfig,
			admin.AdminSite,
			reports.NewAppConfig,
			auditlogs.NewAppConfig,
			editor.NewAppConfig,
			blocks.NewAppConfig,
			revisions.NewAppConfig,
			settings.NewAppConfig,
			shop.NewAppConfig,
			store.NewAppConfig,
		),
	)
	if err := app.Initialize(); err != nil {
		return nil, err
	}
	return app, nil
}
