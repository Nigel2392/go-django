package adminsite

import (
	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/views/adminviews"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/views"
)

var OrdersAdmin = admin.LegacyModelOptions[*orders.Order]{
	Name:                "orders",
	MenuOrder:           300,
	Model:               &orders.Order{},
	MenuLabel:           trans.S("Orders"),
	RegisterToAdminMenu: true,
	ListView: admin.ListViewOptions[*orders.Order]{
		GetHandler: func(adminSite *admin.Admin, adminApp admin.App, model *admin.ModelDefinition[*orders.Order], v *admin.AdminListView[*orders.Order]) views.View {
			return adminviews.ViewOrderList(v)
		},
	},
	AddView: admin.FormViewOptions[*orders.Order]{
		GetHandler: func(adminSite *admin.Admin, adminApp admin.App, model *admin.ModelDefinition[*orders.Order], instance *orders.Order) views.View {
			return ShopHandler{
				Handle: adminviews.ViewAddOrder,
			}
		},
	},
	EditView: admin.FormViewOptions[*orders.Order]{
		GetHandler: func(adminSite *admin.Admin, adminApp admin.App, model *admin.ModelDefinition[*orders.Order], instance *orders.Order) views.View {
			return ShopInstanceHandler[*orders.Order]{
				Instance: instance,
				Handle:   adminviews.ViewEditOrder,
			}
		},
	},
}
