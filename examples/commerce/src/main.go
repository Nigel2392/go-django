package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/mail"
	"os"
	"runtime"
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
	"github.com/Nigel2392/go-django/contrib/shop/models/carts"
	"github.com/Nigel2392/go-django/contrib/shop/models/coupons"
	"github.com/Nigel2392/go-django/contrib/translations"
	"github.com/Nigel2392/go-django/examples/commerce/src/suppliers/dbsupplier"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/migrator"

	// _ "github.com/Nigel2392/go-django/queries/src/migrator/pkg/javascript"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/filesystem/mediafiles"
	mediafs "github.com/Nigel2392/go-django/src/core/filesystem/mediafiles/fs"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/secrets"
	"github.com/Nigel2392/go-django/src/core/trans"

	_ "github.com/mattn/go-sqlite3"
)

func main() {
	os.MkdirAll("./.private/commerce", 0755)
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
	var mediaBackend = mediafs.NewBackend("./.private/commerce/media", 0)
	mediafiles.RegisterBackend("filesystem", mediaBackend)
	mediafiles.SetDefault("filesystem")

	db, err := drivers.Open(context.Background(), "sqlite3", "./.private/commerce/db.sqlite3")
	if err != nil {
		panic(err)
	}

	key := "super-secret-test-key"
	hash := sha256.Sum256([]byte(key))

	var app = django.App(
		django.Configure(map[string]interface{}{
			django.APPVAR_ALLOWED_HOSTS:              []string{"*"},
			django.APPVAR_DEBUG:                      true,
			django.APPVAR_HOST:                       "127.0.0.1",
			django.APPVAR_PORT:                       "8080",
			django.APPVAR_DATABASE:                   db,
			django.APPVAR_RECOVERER:                  false,
			django.APPVAR_DISABLE_NOSURF:             true,
			trans.APPVAR_TRANSLATIONS_ENABLED:        true,
			trans.APPVAR_TRANSLATIONS_DEFAULT_LOCALE: trans.Dutch.String(),
			trans.APPVAR_TRANSLATIONS_LOCALES: []trans.Tag{
				trans.Dutch,
				trans.English,
				trans.CountryBelgium,
				trans.French,
				trans.German,
			},
			secrets.APPVAR_SECRET_KEY:     string(hash[:]),
			auth.APPVAR_AUTH_EMAIL_LOGIN:  true,
			migrator.APPVAR_MIGRATION_DIR: "./.private/commerce/migrations",
			// migrator.APPVAR_MIGRATION_FORMAT: ".js",
		}),

		django.Apps(
			migrator.NewAppConfig,
			session.NewAppConfig,
			messages.NewAppConfig,
			// openauth2.NewAppConfig(openauth2.Config{}),
			translations.NewAppConfig,
			auth.NewAppConfig,
			admin.AdminSite,
			auditlogs.NewAppConfig,
			reports.NewAppConfig,
			editor.NewAppConfig,
			blocks.NewAppConfig,
			shop.NewAppConfig,
			revisions.NewAppConfig,
			dbsupplier.NewAppConfig,
			settings.NewAppConfig,
			NewAppConfig,
		),
	)
	go func() {
		for {
			time.Sleep(500 * time.Millisecond)
			runtime.GC()
		}
	}()

	contenttypes.RegisterAlias(
		"github.com/Nigel2392/go-django/contrib/shop/models.CartItem",
		"github.com/Nigel2392/go-django/contrib/shop/models/carts.CartItem",
	)
	contenttypes.RegisterAlias(
		"github.com/Nigel2392/go-django/contrib/shop/models.Cart",
		"github.com/Nigel2392/go-django/contrib/shop/models/carts.Cart",
	)
	contenttypes.RegisterAlias(
		"github.com/Nigel2392/go-django/contrib/shop/models.OrderState",
		"github.com/Nigel2392/go-django/contrib/shop/models/orders.OrderState",
	)
	contenttypes.RegisterAlias(
		"github.com/Nigel2392/go-django/contrib/shop/models.OrderItem",
		"github.com/Nigel2392/go-django/contrib/shop/models/orders.OrderItem",
	)
	contenttypes.RegisterAlias(
		"github.com/Nigel2392/go-django/contrib/shop/models.Order",
		"github.com/Nigel2392/go-django/contrib/shop/models/orders.Order",
	)
	contenttypes.RegisterAlias(
		"github.com/Nigel2392/go-django/contrib/shop/models.Payment",
		"github.com/Nigel2392/go-django/contrib/shop/models/payments.Payment",
	)
	contenttypes.RegisterAlias(
		"github.com/Nigel2392/go-django/contrib/shop/models.Product",
		"github.com/Nigel2392/go-django/contrib/shop/models/products.Product",
	)
	err = app.Initialize()
	if err != nil {
		panic(err)
	}

	app.Log.SetLevel(
		logger.DBG,
	)

	// categories.CategoryQueryset().Base().FixTree()

	qs := queries.GetQuerySet(&carts.Cart{})
	_, _, _ = queries.
		GetQuerySet(&coupons.Redemption{}).
		WithContext(qs.Context()).
		Filter("Cart__in", qs.Select("ID")).
		Filter("Coupon.Products__in", qs.Select("CartItems.Product")).
		Preload("Coupon.Products").
		IterAll()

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

	if err := app.Serve(); err != nil {
		panic(err)
	}
}
