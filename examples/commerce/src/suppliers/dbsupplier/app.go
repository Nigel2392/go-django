package dbsupplier

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"reflect"
	"slices"
	"time"

	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/blocks"
	"github.com/Nigel2392/go-django/contrib/settings"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/contrib/translations"
	"github.com/Nigel2392/go-django/internal/forms"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"github.com/Nigel2392/go-django/src/forms/widgets/options"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/gosimple/slug"
	"github.com/oklog/ulid/v2"
	"github.com/shopspring/decimal"
)

var _ orders.CatalogableSupplierBackend = (*DBSupplierAppConfig)(nil)

type BaseSetting struct {
	Type               dbtype.Type
	Default            any
	Permission         []string
	DisplayIcon        func(ctx context.Context) template.HTML
	DisplayLabel       func(ctx context.Context) string
	DisplayDescription func(ctx context.Context) string
	Field              func(ctx context.Context) forms.Field
}

func (b BaseSetting) DBType() dbtype.Type {
	return b.Type
}

func (b BaseSetting) Permissions() []string {
	return b.Permission
}

func (b BaseSetting) DefaultValue() any {
	return b.Default
}

func (b BaseSetting) Icon(ctx context.Context) template.HTML {
	if b.DisplayIcon != nil {
		return b.DisplayIcon(ctx)
	}
	return ""
}

func (b BaseSetting) Label(ctx context.Context) string {
	if b.DisplayLabel != nil {
		return b.DisplayLabel(ctx)
	}
	return ""
}

func (b BaseSetting) Description(ctx context.Context) string {
	if b.DisplayDescription != nil {
		return b.DisplayDescription(ctx)
	}
	return ""
}

func (b BaseSetting) Block(ctx context.Context) blocks.Block {
	if b.Field == nil {
		return nil
	}
	return blocks.FormFieldBlock(b.Field(ctx), drivers.DBToDefaultGoType(b.Type))
}

func (b BaseSetting) ValueFromDB(ctx context.Context, val json.RawMessage) (any, error) {
	var (
		typ  = drivers.DBToDefaultGoType(b.Type)
		nval = reflect.New(typ)
	)

	err := json.Unmarshal(val, nval.Interface())
	return nval.Elem().Interface(), err
}

type DBSupplierAppConfig struct {
	*apps.DBRequiredAppConfig
	Fixtures []products.ProductModel
}

var CONFIG *DBSupplierAppConfig

func NewAppConfig() *DBSupplierAppConfig {
	CONFIG = &DBSupplierAppConfig{
		DBRequiredAppConfig: apps.NewDBAppConfig("dbsupplier"),
	}

	CONFIG.ModelObjects = []attrs.Definer{
		&Product{},
	}

	orders.RegisterSupplier(CONFIG)

	settings.RegisterGroup(0, "suppliers", settings.SettingsGroup{
		Label:       trans.S("Suppliers"),
		Description: trans.S("Supplier specific settings"),
	})
	settings.RegisterSetting(0, "suppliers", "commerce.dbsupplier.backend", BaseSetting{
		Type:               dbtype.Bool,
		DisplayLabel:       trans.S("Datebase Supplier Enabled"),
		DisplayDescription: trans.S("Wether to enable or disable the database supplier backend."),
		Field: func(ctx context.Context) forms.Field {
			return fields.BooleanField()
		},
	})
	settings.RegisterSetting(0, "suppliers", "commerce.dbsupplier.backend.storage", BaseSetting{
		Type:               dbtype.String,
		DisplayLabel:       trans.S("Datebase Supplier Storage"),
		DisplayDescription: trans.S("Which storage backend to use for the database supplier."),
		Field: func(ctx context.Context) forms.Field {
			return fields.CharField(fields.Widget(options.NewSelectInput(nil, func(ctx context.Context) []widgets.Option {
				return []widgets.Option{
					widgets.NewOption("local", trans.T(ctx, "Local"), "local"),
					widgets.NewOption("cloud", trans.T(ctx, "Cloud"), "cloud"),
				}
			})))
		},
	})

	var newProducts = func(title string, price decimal.Decimal, discountPrice decimal.Decimal) []products.ProductModel {
		taxRate := decimal.NewFromInt(21)
		translationKey := ulid.Make()
		return []products.ProductModel{
			&Product{
				SupplierID: slug.Make(fmt.Sprintf("%s-%s-%d", title, trans.Dutch, time.Now().Year())),
				Product: &products.Product{
					Title:          title,
					Slug:           slug.Make(title),
					TranslationKey: drivers.ULID(translationKey),
					Locale:         &translations.Locale{LanguageTag: trans.Dutch},
					Price:          price,
					TaxRate:        taxRate,
					DiscountPrice:  discountPrice,
				},
			},
			&Product{
				SupplierID: slug.Make(fmt.Sprintf("%s-%s-%d", title, trans.CountryBelgium, time.Now().Year())),
				Product: &products.Product{
					Title:          title,
					Slug:           slug.Make(title),
					TranslationKey: drivers.ULID(translationKey),
					Locale:         &translations.Locale{LanguageTag: trans.CountryBelgium},
					Price:          price,
					TaxRate:        taxRate,
					DiscountPrice:  discountPrice,
				},
			},
			&Product{
				SupplierID: slug.Make(fmt.Sprintf("%s-%s-%d", title, trans.German, time.Now().Year())),
				Product: &products.Product{
					Title:          title,
					Slug:           slug.Make(title),
					TranslationKey: drivers.ULID(translationKey),
					Locale:         &translations.Locale{LanguageTag: trans.German},
					Price:          price,
					TaxRate:        taxRate,
					DiscountPrice:  discountPrice,
				},
			},
		}
	}

	fixP := func(l ...[]products.ProductModel) []products.ProductModel { return slices.Concat(l...) }

	CONFIG.Fixtures = fixP(
		newProducts("Steam Gift Card", decimal.NewFromInt(10), decimal.Zero),
		newProducts("PaysafeCard", decimal.NewFromInt(10), decimal.Zero),
		newProducts("CryptoVoucher", decimal.NewFromInt(10), decimal.Zero),
		newProducts("Boekenbon", decimal.NewFromInt(10), decimal.Zero),
	)

	return CONFIG
}

func (s *DBSupplierAppConfig) Ordering() int {
	return 0
}
func (s *DBSupplierAppConfig) InternalName() string {
	return s.AppName
}

func (s *DBSupplierAppConfig) RequiresCataloging(ctx context.Context) (int, error) {
	refs, err := products.ImportCore.
		GetQuerySet(ctx).
		Types(&Product{}).
		// Imported(true).
		ReferenceMap()
	if err != nil && !errors.Is(err, errors.NoRows) {
		return 0, err
	}

	var fixtures = make([]products.ProductModel, 0, len(s.Fixtures))
	for _, obj := range s.Fixtures {
		m := obj.(*Product)
		if _, ok := refs[m.SupplierID]; ok {
			continue
		}

		if !trans.Enabled(ctx) {
			fixtures = append(fixtures, obj)
			continue
		}

		params, _ := httputils.RequestParametersFromContext(ctx)
		loc, ok := params[translations.LOCALE_PARAM]
		if !ok {
			fixtures = append(fixtures, obj)
			continue
		}

		if len(loc) == 0 {
			continue
		}

		if loc[0] == m.Locale.LanguageTag.String() {
			fixtures = append(fixtures, obj)
		}
	}

	return len(fixtures), nil
}

func (s *DBSupplierAppConfig) Catalog(ctx context.Context) ([]products.ProductModel, error) {
	refs, err := products.ImportCore.
		GetQuerySet(ctx).
		Types(&Product{}).
		ReferenceMap()
	if err != nil && !errors.Is(err, errors.NoRows) {
		return nil, err
	}

	var fixtures = make([]products.ProductModel, 0, len(s.Fixtures))
	for _, obj := range s.Fixtures {
		m := obj.(*Product)
		if _, ok := refs[m.SupplierID]; ok {
			continue
		}

		fixtures = append(fixtures, obj)
	}

	return fixtures, nil
}

func (s *DBSupplierAppConfig) Countries() []trans.Tag {
	return []trans.Tag{
		trans.Dutch,
		trans.CountryBelgium,
		trans.German,
	}
}

func (s *DBSupplierAppConfig) Icon(ctx context.Context) template.HTML {
	return `<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32" fill="currentColor" class="bi bi-device-hdd" viewBox="0 0 16 16">
 	<path d="M12 2.5a.5.5 0 1 1-1 0 .5.5 0 0 1 1 0m0 11a.5.5 0 1 1-1 0 .5.5 0 0 1 1 0m-7.5.5a.5.5 0 1 0 0-1 .5.5 0 0 0 0 1M5 2.5a.5.5 0 1 1-1 0 .5.5 0 0 1 1 0M8 8a1 1 0 1 0 0-2 1 1 0 0 0 0 2"/>
 	<path d="M12 7a4 4 0 0 1-3.937 4c-.537.813-1.02 1.515-1.181 1.677a1.102 1.102 0 0 1-1.56-1.559c.1-.098.396-.314.795-.588A4 4 0 0 1 8 3a4 4 0 0 1 4 4m-1 0a3 3 0 1 0-3.891 2.865c.667-.44 1.396-.91 1.955-1.268.224-.144.483.115.34.34l-.62.96A3 3 0 0 0 11 7"/>
 	<path d="M2 2a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2zm2-1a1 1 0 0 0-1 1v12a1 1 0 0 0 1 1h8a1 1 0 0 0 1-1V2a1 1 0 0 0-1-1z"/>
</svg>`
}

func (s *DBSupplierAppConfig) Label(ctx context.Context) string {
	return trans.T(ctx, "Database Supplier")
}

func (s *DBSupplierAppConfig) Description(ctx context.Context) string {
	return trans.T(ctx, "Product storage from a database")
}

func (s *DBSupplierAppConfig) ProductType(ctx context.Context) products.ProductModel {
	return &Product{}
}

func (s *DBSupplierAppConfig) ProductAddPanel(ctx context.Context) []panels.Panel {
	return []panels.Panel{
		panels.TabbedPanel(
			panels.PanelTab(
				trans.S("Content"),
				panels.TitlePanel(panels.FieldPanel("Title")).
					WithOutputFields("Slug"),
				panels.FieldPanel("Slug"),
				panels.FieldPanel("Image"),
				panels.FieldPanel("Editor").Class("fullsize"),
			),
			panels.PanelTab(
				trans.S("Metadata"),
				panels.FieldPanel("Ranking"),
				panels.FieldPanel("Category"),
				panels.RowPanel(
					panels.FieldPanel("Price"),
					panels.FieldPanel("TaxRate"),
					panels.FieldPanel("DiscountPrice"),
				),
				panels.FieldPanel("Supplier"),
				panels.FieldPanel("SupplierID"),
			),
		),
	}
}

func (s *DBSupplierAppConfig) ProductEditPanel(ctx context.Context) []panels.Panel {
	return []panels.Panel{
		panels.TabbedPanel(
			panels.PanelTab(
				trans.S("Content"),
				panels.TitlePanel(panels.FieldPanel("Title")).
					WithOutputFields("Slug"),
				panels.FieldPanel("Slug"),
				panels.FieldPanel("Image"),
				panels.FieldPanel("Editor").Class("fullsize"),
			),
			panels.PanelTab(
				trans.S("Metadata"),
				panels.FieldPanel("Ranking"),
				panels.FieldPanel("Category"),
				panels.RowPanel(
					panels.FieldPanel("Price"),
					panels.FieldPanel("TaxRate"),
					panels.FieldPanel("DiscountPrice"),
				),
				panels.FieldPanel("Supplier"),
				panels.FieldPanel("SupplierID"),
			),
		),
	}
}

func (s *DBSupplierAppConfig) OrderBlock(ctx context.Context, order *orders.Order, orderItem *orders.OrderItem) (blocks.Block, error) {
	return nil, nil
}

func (s *DBSupplierAppConfig) CompleteOrderItem(ctx context.Context, order *orders.Order, orderItem *orders.OrderItem) (*blocks.StructBlockValue, error) {
	return nil, nil
}
