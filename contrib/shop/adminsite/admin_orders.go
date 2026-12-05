package adminsite

import (
	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/views/adminviews"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/views"
)

var OrdersAdmin = admin.LegacyModelOptions[attrs.Definer]{
	Name:                "orders",
	MenuOrder:           300,
	Model:               &orders.Order{},
	MenuLabel:           trans.S("Orders"),
	RegisterToAdminMenu: true,
	ListView: admin.ListViewOptions[attrs.Definer]{
		GetHandler: func(adminSite *admin.Admin, adminApp admin.App, model *admin.ModelDefinition[attrs.Definer]) views.View {
			return adminviews.ViewOrderList
		},
	},
	AddView: admin.FormViewOptions[attrs.Definer]{
		GetHandler: func(adminSite *admin.Admin, adminApp admin.App, model *admin.ModelDefinition[attrs.Definer], instance attrs.Definer) views.View {
			return ShopHandler{
				Handle: adminviews.ViewAddOrder,
			}
		},
	},
	EditView: admin.FormViewOptions[attrs.Definer]{
		GetHandler: func(adminSite *admin.Admin, adminApp admin.App, model *admin.ModelDefinition[attrs.Definer], instance attrs.Definer) views.View {
			return ShopHandler{
				Handle: adminviews.ViewEditOrder,
			}
		},
	},
}
