package adminsite

import (
	"context"

	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/shop/models/coupons"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
)

var CouponsAdmin = admin.LegacyModelOptions[attrs.Definer]{
	Name:                "coupons",
	MenuOrder:           900,
	Model:               &coupons.Coupon{},
	MenuLabel:           trans.S("Coupons"),
	RegisterToAdminMenu: true,
	DisallowDelete:      true,
	Labels: map[string]func(ctx context.Context) string{
		"ShortDescription": trans.S("Description"),
		"UsageCount":       trans.S("Uses"),
		"UsageLimit":       trans.S("Limit"),
		"ValidFrom":        trans.S("Valid From"),
		"ValidUntil":       trans.S("Valid Until"),
		"CreatedAt":        trans.S("Created"),
	},
	ListView: admin.ListViewOptions[attrs.Definer]{
		Fields: []string{
			"ID",
			"Code",
			"Title",
			"ShortDescription",
			"UsageCount",
			"UsageLimit",
			"ValidFrom",
			"ValidUntil",
			"CreatedAt",
		},
		Search: &searches.SearchOptions{
			Fields: []searches.SearchField{
				{Name: "Code", Lookup: expr.LOOKUP_ICONTANS},
				{Name: "Title", Lookup: expr.LOOKUP_ICONTANS},
				{Name: "ShortDescription", Lookup: expr.LOOKUP_ICONTANS},
				{Name: "CreatedBy.Email", Lookup: expr.LOOKUP_ICONTANS},
			},
		},
	},
	AddView: admin.FormViewOptions[attrs.Definer]{
		Panels: []panels.Panel{
			panels.TabbedPanel(
				panels.PanelTab(
					trans.S("Coupon"),
					panels.TitlePanel(panels.FieldPanel("Title")),
					panels.FieldPanel("Code"),
					panels.FieldPanel("ShortDescription"),
					panels.RowPanel(
						panels.FieldPanel("MaxDiscount"),
						panels.FieldPanel("IsPercentage"),
					),
				),
				panels.PanelTab(
					trans.S("Constraints"),
					panels.FieldPanel("UsageLimit"),
					panels.FieldPanel("MinOrderAmount"),
					panels.FieldPanel("ValidFrom"),
					panels.FieldPanel("ValidUntil"),
				),
				panels.PanelTab(
					trans.S("Products"),
					&admin.ModelFormPanel[*coupons.CouponProductThrough, modelforms.ModelForm[*coupons.CouponProductThrough]]{
						TargetType: &coupons.CouponProductThrough{},
						FieldName:  "Products",
						Classname:  "collapsible",
						MinNum:     1,
						Panels: []panels.Panel{
							panels.FieldPanel("Product"),
						},
					},
				),
			),
		},
	},
	EditView: admin.FormViewOptions[attrs.Definer]{
		Panels: []panels.Panel{
			panels.TabbedPanel(
				panels.PanelTab(
					trans.S("Coupon"),
					panels.TitlePanel(panels.FieldPanel("Title")),
					panels.FieldPanel("Code"),
					panels.FieldPanel("ShortDescription"),
					panels.FieldPanel("CreatedBy"),
					panels.RowPanel(
						panels.FieldPanel("MaxDiscount"),
						panels.FieldPanel("IsPercentage"),
					),
				),
				panels.PanelTab(
					// Constraints for the coupon
					trans.S("Constraints"),
					panels.FieldPanel("UsageCount"),
					panels.FieldPanel("UsageLimit"),
					panels.FieldPanel("MinOrderAmount"),
					panels.FieldPanel("ValidFrom"),
					panels.FieldPanel("ValidUntil"),
					panels.FieldPanel("CreatedAt"),
					panels.FieldPanel("UpdatedAt"),
				),
				panels.PanelTab(
					trans.S("Products"),
					&admin.ModelFormPanel[*coupons.CouponProductThrough, modelforms.ModelForm[*coupons.CouponProductThrough]]{
						TargetType: &coupons.CouponProductThrough{},
						FieldName:  "Products",
						Classname:  "collapsible",
						MinNum:     1,
						Panels: []panels.Panel{
							panels.FieldPanel("Product"),
						},
					},
				),
			),
		},
	},
}
