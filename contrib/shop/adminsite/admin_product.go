package adminsite

import (
	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/contrib/shop/views/adminviews"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/views"
)

var ProductAdmin = admin.LegacyModelOptions[attrs.Definer]{
	Name:                "products",
	MenuOrder:           200,
	Model:               &products.Product{},
	MenuLabel:           trans.S("Products"),
	RegisterToAdminMenu: true,
	URLBuilders: []any{
		&products.ProductChooser,
	},
	ListView: admin.ListViewOptions[attrs.Definer]{
		GetHandler: func(adminSite *admin.Admin, adminApp admin.App, model *admin.ModelDefinition[attrs.Definer]) views.View {
			return adminviews.ViewProductList
		},
	},
	AddView: admin.FormViewOptions[attrs.Definer]{
		GetHandler: func(adminSite *admin.Admin, adminApp admin.App, model *admin.ModelDefinition[attrs.Definer], instance attrs.Definer) views.View {
			return ShopHandler{
				Handle: adminviews.ViewAddNewProductSupplier,
			}
		},
	},
	EditView: admin.FormViewOptions[attrs.Definer]{
		GetHandler: func(adminSite *admin.Admin, adminApp admin.App, model *admin.ModelDefinition[attrs.Definer], instance attrs.Definer) views.View {
			return ShopInstanceHandler[*products.Product]{
				Instance: instance.(*products.Product),
				Handle:   adminviews.ViewEditProduct,
			}
		},
	},
}
