package store

import (
	"embed"
	"net/http"

	"github.com/Nigel2392/go-django/examples/commerce/src/store/paymentproviders"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/mux/v2"
)

const CheckoutReturnPath = "/checkout/return"

//go:embed templates/store/*.tmpl
var templates embed.FS

var PSP *paymentproviders.DemoPSP

func NewAppConfig() *apps.DBRequiredAppConfig {
	config := apps.NewDBAppConfig("store")
	config.Deps = []string{"shop"}
	config.ModelObjects = []attrs.Definer{&DigitalProduct{}}
	config.Init = initializeDemo
	config.Ready = registerSignals
	config.TemplateConfig = &tpl.Config{
		FS:      filesystem.Sub(templates, "templates"),
		Bases:   []string{"store/base.tmpl"},
		Matches: filesystem.MatchExt(".tmpl"),
	}

	RegisterSuppliers()
	PSP = paymentproviders.RegisterPayVault("payvault-tutorial-hmac-secret")

	config.Routing = func(m mux.Multiplexer) {
		s := m.Any("", nil, "store")
		s.Get("/", http.HandlerFunc(storefrontPage), "home")
		s.Get(CheckoutReturnPath, http.HandlerFunc(checkoutReturn), "return")
		s.Get("/orders/<<id>>", http.HandlerFunc(orderPage), "order")
		s.Post("/orders/<<id>>/webhook", http.HandlerFunc(simulateWebhook), "webhook")
		s.Post("/orders/<<id>>/accept", http.HandlerFunc(supportAccept), "accept")
		s.Post("/orders/<<id>>/reject", http.HandlerFunc(supportReject), "reject")
		s.Post("/orders/<<id>>/refund", http.HandlerFunc(supportRefund), "refund")
		s.Post("/orders/<<id>>/cancel-payment", http.HandlerFunc(supportCancelPayment), "cancel_payment")
	}
	return config
}
