package adminviews

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/icons"
	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/filters"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/signals"
	"github.com/Nigel2392/go-django/contrib/shop/core/util/forms"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/contrib/shop/views/adminviews/generic"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"github.com/Nigel2392/go-django/src/forms/widgets/options"
	djmodels "github.com/Nigel2392/go-django/src/models"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	gosigs "github.com/Nigel2392/go-signals"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/versatile/clone"
	"github.com/a-h/templ"
)

type BoundCatalogableBackend struct {
	RequiresCataloging int
	Backend            orders.BoundSupplierBackend
}

type boundListView struct {
	generic.ListViewConfig[*products.Product]
}

func ViewProductList(v *admin.AdminListView[*products.Product]) generic.ListViewConfig[*products.Product] {
	return generic.ListViewConfig[*products.Product]{
		AdminView: v,
		ListTitle: trans.S("Product List"),
		Model:     &products.Product{},
		Permissions: []string{
			"products:list",
		},
		// Require products:edit permission before displaying product edit links in the product list view.
		EditPermissions: []string{
			"products:edit",
		},
		GetEditLink: func(r *http.Request, v *products.Product) string {
			return admin.AdminSite.Reverse("shop:products:edit", v.ID)
		},
		GetQuerySet: func(r *http.Request) *queries.QuerySet[*products.Product] {
			return queries.GetQuerySet(&products.Product{}).SelectRelated("Category")
		},
		Filters: []filters.FilterSpec[*products.Product]{
			&filters.BaseFilterSpec[*queries.QuerySet[*products.Product]]{
				SpecName: "supplier",
				FormField: fields.CharField(
					fields.Label(trans.S("Supplier")),
					fields.Widget(options.NewSelectInput(
						map[string]string{"onchange": "this.form.submit()"},
						func(ctx context.Context) []widgets.Option {
							var backends = orders.BoundSupplierBackends(ctx)
							var opts = make([]widgets.Option, 0, len(backends))
							for _, supplier := range backends {
								opts = append(opts, widgets.NewOption(
									supplier.InternalName(),
									supplier.Label(),
									supplier.InternalName(),
								))
							}
							return opts
						},
						func(ow *options.OptionsWidget) {
							ow.IncludeBlank = true
							ow.BlankLabel = "-------"
						},
					)),
				),
				Apply: func(req *http.Request, value interface{}, object *queries.QuerySet[*products.Product]) (*queries.QuerySet[*products.Product], error) {
					if fields.IsZero(value) {
						return object, nil
					}

					return object.Distinct().Filter(expr.Or(
						expr.Q("Supplier", value),
					)), nil
				},
			},
			&filters.BaseFilterSpec[*queries.QuerySet[*products.Product]]{
				SpecName: "search",
				FormField: fields.CharField(
					fields.Placeholder("Search..."),
				),
				Apply: func(req *http.Request, value interface{}, object *queries.QuerySet[*products.Product]) (*queries.QuerySet[*products.Product], error) {
					if fields.IsZero(value) {
						return object, nil
					}

					return object.Distinct().Filter(expr.Or(
						expr.Q("Title__icontains", value),
						expr.Q("Slug__icontains", value),
						expr.Q("Supplier__icontains", value),
						expr.Q("Category.Name__icontains", value),
					)), nil
				},
			},
			//	generic.FilterSpecAmount[*products.Product]("amount", AMOUNT_OPTIONS,
			//		generic.OptFilterSpecApplyAmount(false),
			//	),
		},
		GetPageSidePanels: func(r *http.Request) *menu.SidePanels {
			r, queryParams, err := httputils.RequestParametersForModel(r, &products.Product{})
			if err != nil {
				logger.Errorf("Failure during request parameter retrieval for model: %v", err)
				except.Fail(
					http.StatusInternalServerError,
					trans.T(r.Context(), "Failure during request parameter retrieval for model"),
				)
				return nil
			}

			bound, err := orders.SuppliersQuery().
				WithContext(r.Context()).
				ForCapabilities(orders.CAPABILITY_CATALOGABLE).
				BoundSuppliers(r)

			if errors.Is(err, errors.NoRows) {
				except.RaiseNotFound("No suppliers found.")
				return nil
			}

			if err != nil {
				except.Fail(
					http.StatusInternalServerError,
					"failed to retrieve suppliers: %v", err,
				)
			}

			importable := make([]BoundCatalogableBackend, 0, len(bound))
			for _, supplier := range bound {
				catalog, ok := supplier.SupplierBackend.(orders.CatalogableSupplierBackend)
				if !ok {
					continue
				}

				cataloged, err := catalog.RequiresCataloging(r.Context())
				if err != nil {
					if errors.Is(err, errors.NotImplemented) {
						continue
					}

					except.Fail(
						http.StatusInternalServerError,
						"failed to retrieve suppliers catalog status: %v", err,
					)
				}

				importable = append(importable, BoundCatalogableBackend{
					RequiresCataloging: cataloged,
					Backend:            supplier,
				})
			}

			if len(importable) == 0 {
				return nil
			}

			return &menu.SidePanels{
				Panels: []menu.SidePanel{&menu.BaseSidePanel{
					Request:      r,
					Ordering:     0,
					ID:           "import_suppliers_panel",
					TemplateName: "shop/admin/panels/import_suppliers_panel.tmpl",
					PanelLabel:   trans.S("Import"),
					PanelMedia: func(p *menu.BaseSidePanel, r *http.Request) media.Media {
						var m = media.NewMedia()
						m.AddCSS(media.CSS(django.Static("shop/admin/css/panels/suppliers-import.css")))
						return m
					},
					Context: func(p *menu.BaseSidePanel, r *http.Request, c ctx.Context) ctx.Context {
						c.Set("backends", importable)
						c.Set("admin_url", func(name string, args ...any) string {
							return queryParams.EncodeForURL(v.Admin.Reverse(name, args...))
						})
						return c
					},
				}},
			}
		},
		GetHeaderActions: func(r *http.Request) []templ.Component {

			var amount, _ = strconv.Atoi(r.URL.Query().Get("amount"))
			if amount < 1 {
				amount = 25
			}

			var actions = make([]templ.Component, 0)
			actions = append(actions, generic.AmountHeaderAction(
				r, amount, admin.AdminSite.Name()+":shop:products", nil,
			))

			// Omit the Add product button when the caller lacks products:add permission.
			if !permissions.HasObjectPermission(r, &products.Product{}, "products:add") {
				return actions
			}

			actions = append(actions, components.LinkConfig{
				Text: trans.S("Add"),
				Icon: icons.Icon("icon-plus", map[string]string{}),
				Type: components.ClassTypeSecondary,
				URL: func(ctx context.Context) string {
					u, _, _ := admin.AdminSite.ModelURL(&products.Product{}, admin.URL_ADD)
					newURL := url.URL{Path: u, RawPath: u, RawQuery: fmt.Sprintf(
						"_next=%s", url.QueryEscape(r.URL.String()),
					)}

					params, ok := httputils.RequestParametersFromContext(r.Context())
					if ok {
						newURL.RawQuery = params.Encode()
					}

					return newURL.String()
				},
			})

			return actions
		},
		GetColumns: func(r *http.Request) ([]list.ListColumn[*products.Product], error) {
			var cols = []list.ListColumn[*products.Product]{
				list.FieldColumn[*products.Product](
					trans.S("Title"),
					"Title",
				),
				list.FieldColumn[*products.Product](
					trans.S("Product ID"),
					"ID",
				),
				list.FieldColumn[*products.Product](
					trans.S("Price"),
					"Price",
				),
				list.FieldColumn[*products.Product](
					trans.S("Discount"),
					"DiscountPrice",
				),
				list.FieldColumn[*products.Product](
					trans.S("Category"),
					"Category",
				),
				list.FieldColumn[*products.Product](
					trans.S("Supplier"),
					"Supplier",
				),
			}

			return cols, nil
		},
	}
}

func ViewAddNewProductSupplier(w http.ResponseWriter, r *http.Request) {
	if !permissions.HasObjectPermission(r, &products.Product{}, "products:add") {
		admin.AdminSite.Redirects.Login(w, r, r.URL.Path)
		return
	}

	r, queryParams, err := httputils.RequestParametersForModel(r, &products.Product{})
	if err != nil {
		logger.Errorf("Failure during request parameter retrieval for model: %v", err)
		except.Fail(
			http.StatusInternalServerError,
			trans.T(r.Context(), "Failure during request parameter retrieval for model"),
		)
		return
	}

	bound, err := orders.SuppliersQuery().
		WithContext(r.Context()).
		BoundSuppliers(r)
	if errors.Is(err, errors.NoRows) {
		except.RaiseNotFound("No suppliers found.")
		return
	}
	if err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"failed to retrieve suppliers: %v", err,
		)
	}

	var (
		backURL string
		data    = admin.AdminSite.NewContext(r, nil)
	)

	if q := r.URL.Query().Get("_next"); q == "" {
		backURL = queryParams.EncodeForURL(admin.AdminSite.Reverse("shop:products"))
	} else {
		backURL = q
	}

	data.Set("definitions", bound)
	data.Set("queryParams", queryParams.Encode())
	data.Set("BackURL", backURL)
	data.SetPage(admin.PageOptions{
		TitleFn:    trans.S("Choose product supplier"),
		SubtitleFn: trans.S("Sets up any extra fields that the supplier might require on a per-product basis"),
		BreadCrumbs: []admin.BreadCrumb{
			{
				Title: trans.T(r.Context(), "Products"),
				URL:   admin.AdminSite.Reverse("shop:products"),
			},
		},
	})

	if err := tpl.FRender(w, data, "shop", "shop/products/admin/suppliers.tmpl"); err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"failed to render suppliers: %v", err,
		)
	}
}

func ViewImportProductFromSupplier(w http.ResponseWriter, r *http.Request) {
	if !permissions.HasObjectPermission(r, &products.Product{}, "products:add", "products:import") {
		admin.AdminSite.Redirects.Login(w, r, r.URL.Path)
		return
	}

	r, queryParams, err := httputils.RequestParametersForModel(r, &products.Product{})
	if err != nil {
		logger.Errorf("Failure during request parameter retrieval for model: %v", err)
		except.Fail(
			http.StatusInternalServerError,
			trans.T(r.Context(), "Failure during request parameter retrieval for model"),
		)
		return
	}

	var supplierInternalName = mux.Vars(r).Get("supplier")
	var supplierVal, ok = orders.RetrieveSupplier(supplierInternalName)
	if !ok {
		except.Fail(
			http.StatusNotFound,
			"supplier %q not found in registry",
			supplierInternalName,
		)
	}

	supplierModels, err := orders.
		SuppliersQuery().
		Filter("InternalName", supplierInternalName).
		ForCapabilities(orders.CAPABILITY_CATALOGABLE).
		BoundSuppliers(r)

	if len(supplierModels) == 0 || errors.Is(err, errors.NoRows) {
		except.RaiseNotFound("No suppliers found.")
		return
	}

	if err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"failed to retrieve suppliers: %v", err,
		)
	}

	supplierModel := supplierModels[0]
	catalog, ok := supplierModel.SupplierBackend.(orders.CatalogableSupplierBackend)
	if !ok {
		except.Fail(
			http.StatusNotFound,
			"cannot catalog %q",
			supplierVal.InternalName(),
		)
	}

	transactionCtx, tx, err := queries.StartTransaction(r.Context())
	if err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"failed to start transaction",
		)
	}

	defer tx.Rollback(transactionCtx)

	needsCreate, err := catalog.RequiresCataloging(transactionCtx)
	if err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"failed to fetch catalog status of %q",
			supplierVal.InternalName(),
		)
	}

	var (
		backURL string
		data    = admin.AdminSite.NewContext(r, nil)
	)

	if q := r.URL.Query().Get("_next"); q == "" {
		backURL = queryParams.EncodeForURL(admin.AdminSite.Reverse("shop:products"))
	} else {
		backURL = q
	}

	data.Set("supplier", supplierModel)
	data.Set("needsCreate", needsCreate)
	data.Set("BackURL", backURL)
	data.SetPage(admin.PageOptions{
		TitleFn:    trans.S("Import products from supplier %q", supplierModel.Label()),
		SubtitleFn: trans.S("Import new products from the suppliers' catalog."),
		BreadCrumbs: []admin.BreadCrumb{
			{
				Title: trans.T(r.Context(), "Products"),
				URL:   queryParams.EncodeForURL(admin.AdminSite.Reverse("shop:products")),
			},
		},
	})

	if err := tpl.FRender(w, data, "shop", "shop/products/admin/suppliers_catalog.tmpl"); err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"failed to render suppliers catalog: %v", err,
		)
	}
}

func ViewAddProduct(w http.ResponseWriter, r *http.Request) {
	if !permissions.HasObjectPermission(r, &products.Product{}, "products:add") {
		admin.AdminSite.Redirects.Login(w, r, r.URL.Path)
		return
	}

	r, queryParams, err := httputils.RequestParametersForModel(r, &products.Product{})
	if err != nil {
		logger.Errorf("Failure during request parameter retrieval for model: %v", err)
		except.Fail(
			http.StatusInternalServerError,
			trans.T(r.Context(), "Failure during request parameter retrieval for model"),
		)
		return
	}

	var supplierVal, ok = orders.RetrieveSupplier(mux.Vars(r).Get("supplier"))
	if !ok {
		except.Fail(
			http.StatusNotFound,
			"supplier %q not found in registry",
		)
	}

	transactionCtx, tx, err := queries.StartTransaction(r.Context())
	if err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"failed to start transaction",
		)
	}

	defer tx.Rollback(transactionCtx)
	r = r.WithContext(transactionCtx)

	var model = supplierVal.ProductType(r.Context())
	if model == nil {
		except.Fail(
			http.StatusInternalServerError,
			"Misconfigured, supplier product is nil",
		)
	}

	model = attrs.NewObject[products.ProductModel](r.Context(), model)

	var form = forms.NewAdminForm(r, model, func(p products.ProductModel) []panels.Panel {
		return supplierVal.ProductAddPanel(r.Context())
	})

	form.Load()

	form.Form.SaveInstance = func(ctx context.Context, p products.ProductModel) error {
		saved, err := djmodels.SaveModel(ctx, p)
		if err == nil && !saved {
			err = fmt.Errorf("model %T not saved", p)
		}

		if err != nil {
			return err
		}

		product := p.SpecificObject().Embedder().(*products.Product)
		product.Supplier = products.SupplierValue(supplierVal.InternalName())

		_, err = queries.GetQuerySet[attrs.Definer](&products.Product{}).
			WithContext(ctx).
			ExplicitSave().
			Create(product)

		if err != nil {
			return err
		}

		return nil
	}

	var view = &views.FormView[*panels.PanelForm[*modelforms.BaseModelForm[products.ProductModel], products.ProductModel]]{
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: "shop",
		TemplateName:    "shop/products/admin/add.tmpl",
		GetContextFn: func(req *http.Request) (ctx.Context, error) {
			var context = admin.AdminSite.NewContext(req, nil)
			var backURL string
			if q := req.URL.Query().Get("_next"); q == "" {
				backURL = queryParams.EncodeForURL(admin.AdminSite.Reverse("shop:products"))
			} else {
				backURL = q
			}

			context.Set("supplier", supplierVal)
			context.Set("BackURL", backURL)
			context.Set("PostURL", queryParams.EncodeForURL(admin.AdminSite.Reverse(
				"shop:products:new_with_supplier", supplierVal.InternalName(),
			)))

			context.SetPage(admin.PageOptions{
				TitleFn: trans.S("Add new product"),
			})

			return context, nil
		},
		GetFormFn: func(req *http.Request) *panels.PanelForm[*modelforms.BaseModelForm[products.ProductModel], products.ProductModel] {
			return form
		},
		GetInitialFn: func(req *http.Request) map[string]interface{} {
			var initial = make(map[string]interface{})
			for _, field := range attrs.Define(r.Context(), &products.Product{}).Fields() {
				initial[field.Name()] = field.GetDefault()
			}

			inst := form.Instance()
			embedder := inst.SpecificObject().Embedder()

			admin.InitialDataEmbedders.Call(
				inst, r, inst, initial,
			)
			admin.InitialDataEmbedders.Call(
				embedder, r, embedder, initial,
			)

			initial["Supplier"] = supplierVal.InternalName()
			return initial
		},
		SuccessFn: func(w http.ResponseWriter, req *http.Request, form *panels.PanelForm[*modelforms.BaseModelForm[products.ProductModel], products.ProductModel]) {
			var instance = form.Instance()
			except.Assert(
				instance != nil,
				http.StatusInternalServerError,
				"instance is nil after form submission",
			)

			err := products.Signals.Created.Send(r.Context(), products.ProductCreatedSignal{
				Request:  r,
				Product:  instance.SpecificObject().Embedder().(*products.Product),
				Specific: instance,
			})
			if err != nil {
				e, ok := gosigs.SignalError(err)
				if !ok || len(e.Related) != 1 {
					except.Fail(
						http.StatusInternalServerError,
						"error while sending shop product created signal: %v", err,
					)
				}

				except.Fail(
					http.StatusInternalServerError,
					"error while sending shop product created signal: %v", e.Related[0],
				)
			}

			if err = tx.Commit(transactionCtx); err != nil {
				except.Fail(
					http.StatusInternalServerError,
					"failed to commit transaction: %v", err,
				)
			}

			messages.Success(r, "Product added")

			http.Redirect(w, r, queryParams.EncodeForURL(admin.AdminSite.Reverse("shop:products")), http.StatusSeeOther)

		},
	}

	if err := views.Invoke(view, w, r); err != nil {
		except.Fail(500, err)
		return
	}
}

func ViewEditProduct(w http.ResponseWriter, r *http.Request, instance *products.Product) {
	if !permissions.HasObjectPermission(r, &products.Product{}, "products:edit") {
		admin.AdminSite.Redirects.Login(w, r, r.URL.Path)
		return
	}

	r, queryParams, err := httputils.RequestParametersForModel(r, &products.Product{})
	if err != nil {
		logger.Errorf("Failure during request parameter retrieval for model: %v", err)
		except.Fail(
			http.StatusInternalServerError,
			trans.T(r.Context(), "Failure during request parameter retrieval for model"),
		)
		return
	}

	specificObj, err := instance.Specific.Specific(r.Context(), true)
	if err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"error retrieving specific instance of product: %v", err,
		)
	}

	var (
		specific         = specificObj.(products.ProductModel)
		originalProduct  *products.Product
		originalInstance products.ProductModel
	)
	if r.Method == http.MethodPost {
		err = clone.Copy(
			r.Context(),
			&originalProduct,
			instance,
			clone.Flag(clone.CF_NOVALIDATE),
		)
		if err != nil {
			except.Fail(
				http.StatusInternalServerError,
				"error retrieving cloning instance of product: %v", err,
			)
		}

		err = clone.Copy(
			r.Context(),
			&originalInstance,
			specific,
			clone.Flag(clone.CF_NOVALIDATE),
		)
		if err != nil {
			except.Fail(
				http.StatusInternalServerError,
				"error retrieving cloning instance of product: %v", err,
			)
		}
	}

	transactionCtx, tx, err := queries.StartTransaction(r.Context())
	if err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"failed to start transaction",
		)
	}

	defer tx.Rollback(transactionCtx)
	r = r.WithContext(transactionCtx)

	backend, ok := orders.RetrieveSupplier(instance.Supplier)
	if !ok {
		except.Fail(
			http.StatusInternalServerError,
			"no supplier found for %q", instance.Supplier,
		)
	}

	var form = forms.NewAdminForm(r, specific, func(p products.ProductModel) []panels.Panel {
		return backend.ProductEditPanel(r.Context())
	})

	form.Load()

	form.Form.SaveInstance = func(ctx context.Context, p products.ProductModel) error {

		saved, err := djmodels.SaveModel(ctx, p)
		if err == nil && !saved {
			err = fmt.Errorf("model %T not saved", p)
		}

		if err != nil {
			return err
		}

		product := p.SpecificObject().Embedder().(*products.Product)

		_, err = queries.GetQuerySet[attrs.Definer](&products.Product{}).
			WithContext(ctx).
			ExplicitSave().
			Update(product)

		return err
	}

	var view = &views.FormView[*panels.PanelForm[*modelforms.BaseModelForm[products.ProductModel], products.ProductModel]]{
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: "shop",
		TemplateName:    "shop/products/admin/edit.tmpl",
		GetContextFn: func(req *http.Request) (ctx.Context, error) {
			var context = admin.AdminSite.NewContext(req, nil)

			var backURL string
			if q := r.URL.Query().Get("_next"); q == "" {
				backURL = queryParams.EncodeForURL(admin.AdminSite.Reverse("shop:products"))
			} else {
				backURL = q
			}

			context.Set("supplier", instance.Supplier)
			context.Set("BackURL", backURL)
			context.Set("PostURL", queryParams.EncodeForURL(admin.AdminSite.Reverse(
				"shop:products:edit", instance.ID,
			)))

			context.SetPage(admin.PageOptions{
				TitleFn: trans.S("Change product"),
			})

			return context, nil
		},
		GetFormFn: func(req *http.Request) *panels.PanelForm[*modelforms.BaseModelForm[products.ProductModel], products.ProductModel] {
			return form
		},
		GetInitialFn: func(req *http.Request) map[string]interface{} {
			var initial = make(map[string]interface{})
			for _, field := range attrs.Define(r.Context(), specific).Fields() {
				initial[field.Name()] = field.GetValue()
			}
			return initial
		},
		SuccessFn: func(w http.ResponseWriter, req *http.Request, form *panels.PanelForm[*modelforms.BaseModelForm[products.ProductModel], products.ProductModel]) {
			var instance = form.Instance()
			except.Assert(
				instance != nil,
				http.StatusInternalServerError,
				"instance is nil after form submission",
			)

			err := products.Signals.Updated.Send(r.Context(), products.ProductUpdatedSignal{
				Request: r,
				Product: signals.Changed[*products.Product]{
					Old: originalProduct,
					New: instance.SpecificObject().Embedder().(*products.Product),
				},
				Specific: signals.Changed[products.ProductModel]{
					Old: originalInstance,
					New: instance,
				},
			})
			if err != nil {
				e, ok := gosigs.SignalError(err)
				if !ok || len(e.Related) != 1 {
					except.Fail(
						http.StatusInternalServerError,
						"error while sending shop product updated signal: %v", err,
					)
				}

				except.Fail(
					http.StatusInternalServerError,
					"error while sending shop product updated signal: %v", e.Related[0],
				)
			}

			if err = tx.Commit(transactionCtx); err != nil {
				except.Fail(
					http.StatusInternalServerError,
					"failed to commit transaction: %v", err,
				)
			}

			messages.Success(r, "Product changed")

			http.Redirect(w, r, queryParams.EncodeForURL(admin.AdminSite.Reverse("shop:products")), http.StatusSeeOther)
		},
	}

	if err := views.Invoke(view, w, r); err != nil {
		except.Fail(500, err)
		return
	}
}
