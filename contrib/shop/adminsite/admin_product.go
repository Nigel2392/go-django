package adminsite

import (
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/contrib/shop/views/adminviews"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
)

var ProductAdmin = admin.LegacyModelOptions[*products.Product]{
	Name:                "products",
	MenuOrder:           200,
	Model:               &products.Product{},
	MenuLabel:           trans.S("Products"),
	RegisterToAdminMenu: true,
	URLBuilders: []any{
		&products.ProductChooser,
		httputils.HandlerBuilder[mux.Multiplexer](
			"/add/<<supplier>>", http.HandlerFunc(adminviews.ViewAddProduct), "new_with_supplier",
			http.MethodGet, http.MethodPost,
		),
		httputils.HandlerBuilder[mux.Multiplexer](
			"/import/<<supplier>>", adminviews.ViewImportProductFromSupplier, "import_from_supplier",
			http.MethodGet, http.MethodPost,
		),
		httputils.HandlerBuilder[mux.Multiplexer](
			"/imported/", adminviews.ViewImportProductFromSupplier, "imported",
			http.MethodGet, http.MethodPost,
		),
	},
	ListView: admin.ListViewOptions[*products.Product]{
		GetHandler: func(adminSite *admin.Admin, adminApp admin.App, model *admin.ModelDefinition[*products.Product], v *admin.AdminListView[*products.Product]) views.View {
			return adminviews.ViewProductList(v)
		},
	},
	AddView: admin.FormViewOptions[*products.Product]{
		GetHandler: func(adminSite *admin.Admin, adminApp admin.App, model *admin.ModelDefinition[*products.Product], instance *products.Product) views.View {
			return ShopHandler{
				Handle: adminviews.ViewAddNewProductSupplier,
			}
		},
	},
	EditView: admin.FormViewOptions[*products.Product]{
		GetHandler: func(adminSite *admin.Admin, adminApp admin.App, model *admin.ModelDefinition[*products.Product], instance *products.Product) views.View {
			return ShopInstanceHandler[*products.Product]{
				Instance: instance,
				Handle:   adminviews.ViewEditProduct,
			}
		},
	},
}
