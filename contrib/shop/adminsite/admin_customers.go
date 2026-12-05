package adminsite

import (
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/shop/models/customers"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/trans"
)

var CustomersAdmin = admin.LegacyModelOptions[attrs.Definer]{
	Name:                "customers",
	Model:               &customers.Customer{},
	MenuOrder:           500,
	MenuLabel:           trans.S("Customers"),
	RegisterToAdminMenu: true,
	ListView: admin.ListViewOptions[attrs.Definer]{
		ViewOptions: admin.ViewOptions{
			Fields: []string{"Email", "FirstName", "LastName", "FirstSeen"},
		},
		Ordering: []string{"-FirstSeen"},
		Search: &searches.SearchOptions{
			Fields: []searches.SearchField{
				{Name: "Email", Lookup: expr.LOOKUP_ICONTANS},
				{Name: "FirstName", Lookup: expr.LOOKUP_ICONTANS},
				{Name: "LastName", Lookup: expr.LOOKUP_ICONTANS},
			},
		},
	},
	AddView: admin.FormViewOptions[attrs.Definer]{
		ViewOptions: admin.ViewOptions{
			Fields: []string{"Email", "FirstName", "LastName"},
		},
		Panels: []panels.Panel{
			panels.FieldPanel("Email"),
			panels.RowPanel(panels.FieldPanel("FirstName"), panels.FieldPanel("LastName")),
		},
	},
	EditView: admin.FormViewOptions[attrs.Definer]{
		ViewOptions: admin.ViewOptions{
			Fields: []string{"Email", "FirstName", "LastName"},
		},
		Panels: []panels.Panel{
			panels.FieldPanel("Email"),
			panels.RowPanel(panels.FieldPanel("FirstName"), panels.FieldPanel("LastName")),
		},
	},
}
