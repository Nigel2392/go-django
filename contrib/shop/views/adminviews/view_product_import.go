package adminviews

import (
	"net/http"
	"strconv"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/products"
	"github.com/Nigel2392/go-django/contrib/translations"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/mux/v2"
	"github.com/gosimple/slug"
)

type SupplierHandler func(w http.ResponseWriter, r *http.Request, b orders.BoundSupplierBackend)

func (s SupplierHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !permissions.HasObjectPermission(r, &products.Product{}, "products:add", "products:import") {
		admin.AdminSite.Redirects.Login(w, r, r.URL.String())
		return
	}

	r, _, err := httputils.RequestParametersForModel(r, &products.Product{})
	if err != nil {
		logger.Ctx(r.Context()).
			NameSpace("shop").
			NameSpace("admin").
			NameSpace("imports").
			With("model", "products.Product", "err", err).
			Error(r.Context(), "failure during request parameter retrieval for model")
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
	_, ok = supplierModel.SupplierBackend.(orders.CatalogableSupplierBackend)
	if !ok {
		except.Fail(
			http.StatusNotFound,
			"cannot catalog %q: %T",
			supplierVal.InternalName(),
			supplierModel.SupplierBackend,
		)
	}

	s(w, r, supplierModel)
}

var ViewImportProductFromSupplier = SupplierHandler(func(w http.ResponseWriter, r *http.Request, supplierModel orders.BoundSupplierBackend) {
	catalog := supplierModel.SupplierBackend.(orders.CatalogableSupplierBackend)

	productImports, err := catalog.Catalog(r.Context())
	if err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"failed to fetch catalog status of %q",
			supplierModel.InternalName(),
		)
	}

	var (
		backURL          string
		data             = admin.AdminSite.NewContext(r, nil)
		queryParams, _   = httputils.RequestParametersFromContext(r.Context())
		localizedImports = make([]products.ProductModel, 0, len(productImports))
	)

	if q := r.URL.Query().Get("_next"); q == "" {
		backURL = queryParams.EncodeForURL(admin.AdminSite.Reverse("shop:products"))
	} else {
		backURL = q
	}

	var _, isLocalizedBackend = supplierModel.SupplierBackend.(orders.LocalizedSupplierBackend)
	for i := range productImports {
		external := attrs.Setup[products.ProductModel](r.Context(), productImports[i])
		specific := external.SpecificObject()
		product := specific.Embedder().(*products.Product)
		product.Supplier = products.SupplierValue(supplierModel.InternalName())

		if product.Title != "" && product.Slug == "" {
			product.Slug = slug.Make(product.Title)
		}

		hasLoc := (product.Locale != nil && product.Locale.LanguageTag != trans.Und)
		if isLocalizedBackend && trans.Enabled(r.Context()) {

			tag, err := translations.TagFromRequest(translations.LOCALE_PARAM, r)
			if err != nil {
				logger.Ctx(r.Context()).
					NameSpace("shop").
					NameSpace("admin").
					NameSpace("imports").
					With("supplier", supplierModel.InternalName(), "err", err).
					Warn(r.Context(), "error parsing locale from request")
				tag = trans.LocaleFromContext(r.Context())
			}

			if hasLoc {
				matcher := trans.NewMatcher([]trans.Tag{tag})
				countries := []trans.Tag{product.Locale.LanguageTag}
				matched, _, ok := matcher.Match(countries...)
				if matched == trans.Und || !ok {
					continue
				}
			} else {
				product.Locale = &translations.Locale{LanguageTag: tag}
			}

			if product.TranslationKey.IsZero() {
				product.TranslationKey = drivers.NewULID()
			}
		}

		localizedImports = append(localizedImports, external)
	}

	if r.Method == http.MethodPost {
		if err := r.ParseForm(); err != nil {
			except.Fail(
				http.StatusInternalServerError,
				"failed to parse POST form: %v", err,
			)
			return
		}

		confirmed, _ := strconv.ParseBool(r.PostForm.Get("confirm"))
		if !confirmed {
			messages.Warning(r, trans.T(r.Context(), "Confirmation of import was unsuccesful."))
			http.Redirect(
				w, r,
				queryParams.EncodeForURL(admin.AdminFromContext(r.Context()).
					Reverse("shop:products:import_from_supplier", supplierModel.InternalName())),
				http.StatusFound,
			)
			return
		}

		_, err = products.ImportCore.
			GetQuerySet(r.Context()).
			Create(localizedImports...)
		if err != nil {
			except.Fail(
				http.StatusInternalServerError,
				"failed to create product imports: %v", err,
			)
			return
		}

		messages.Success(r, trans.T(r.Context(), "Products succesfully imported"))
		http.Redirect(
			w, r,
			queryParams.EncodeForURL(admin.AdminFromContext(r.Context()).
				Reverse("shop:products:imported")),
			http.StatusFound,
		)
		return
	}

	data.Set("supplier", supplierModel)
	data.Set("needsCreate", len(localizedImports))
	data.Set("imports", localizedImports)
	data.Set("BackURL", backURL)
	data.Set("queryParams", queryParams)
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
})

func ViewImportProductList(w http.ResponseWriter, r *http.Request) {
	if !permissions.HasObjectPermission(r, &products.Product{}, "products:add", "products:import") {
		admin.AdminSite.Redirects.Login(w, r, r.URL.String())
		return
	}

}
