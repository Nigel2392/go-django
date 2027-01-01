package adminviews

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/columns"
	"github.com/Nigel2392/go-django/contrib/admin/icons"
	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/filters"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/contrib/shop/core/util/forms"
	"github.com/Nigel2392/go-django/contrib/shop/core/util/paystate"
	"github.com/Nigel2392/go-django/contrib/shop/models/orders"
	"github.com/Nigel2392/go-django/contrib/shop/models/payments"
	"github.com/Nigel2392/go-django/contrib/shop/views/adminviews/generic"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/formsets"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"github.com/Nigel2392/go-django/src/forms/widgets/options"
	djmodels "github.com/Nigel2392/go-django/src/models"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/a-h/templ"
	"github.com/shopspring/decimal"
)

func latestOrderPayment(order *orders.Order) (*payments.Payment, int) {
	if order == nil || order.Payments == nil {
		return nil, 0
	}
	attempts := order.Payments.AsList()
	if len(attempts) == 0 {
		return nil, 0
	}
	latest := attempts[0]
	for _, attempt := range attempts[1:] {
		if time.Time(attempt.CreatedAt).After(time.Time(latest.CreatedAt)) ||
			(time.Time(attempt.CreatedAt).Equal(time.Time(latest.CreatedAt)) && attempt.ID.String() > latest.ID.String()) {
			latest = attempt
		}
	}
	return latest, len(attempts)
}

func orderStateBadgeClass(state orders.InternalOrderState) string {
	switch state {
	case orders.OrderStateAccepted:
		return "is-success"
	case orders.OrderStatePending:
		return "is-warning"
	case orders.OrderStateRejected:
		return "is-danger"
	case orders.OrderStateWorkflow:
		return "is-info"
	default:
		return "is-muted"
	}
}

func paymentStateBadgeClass(state paystate.PayState) string {
	switch state {
	case paystate.STATUS_PAID, paystate.STATUS_NO_PAYMENT_REQUIRED:
		return "is-success"
	case paystate.STATUS_INIT,
		paystate.STATUS_PENDING,
		paystate.STATUS_VERIFY,
		paystate.STATUS_AUTHORIZE,
		paystate.STATUS_PARTIAL_PAYMENT,
		paystate.STATUS_PARTLY_CAPTURED,
		paystate.STATUS_PAID_CHECKAMOUNT,
		paystate.STATUS_REFUNDING,
		paystate.STATUS_REFUND,
		paystate.STATUS_PARTIAL_REFUND:
		return "is-warning"
	case paystate.STATUS_CANCEL,
		paystate.STATUS_EXPIRED,
		paystate.STATUS_DENIED,
		paystate.STATUS_FAILURE,
		paystate.STATUS_CHARGEBACK:
		return "is-danger"
	default:
		return "is-muted"
	}
}

func formatOrderTotal(amount decimal.Decimal, currencyCode string) string {
	formatted := amount.StringFixed(2)
	switch currencyCode {
	case "EUR":
		return "€ " + formatted
	case "USD":
		return "$ " + formatted
	case "GBP":
		return "£ " + formatted
	case "":
		return formatted
	default:
		return currencyCode + " " + formatted
	}
}

func ViewOrderList(v *admin.AdminListView[*orders.Order]) generic.ListViewConfig[*orders.Order] {
	return generic.ListViewConfig[*orders.Order]{
		AdminView: v,
		ListTitle: trans.S("Order List"),
		Model:     &orders.Order{},
		Permissions: []string{
			"orders:list",
		},
		// Require orders:edit permission before displaying order edit links in the order list view.
		EditPermissions: []string{
			"orders:edit",
		},
		GetEditLink: func(r *http.Request, v *orders.Order) string {
			return admin.AdminSite.Reverse("shop:orders:edit", v.ID)
		},
		GetQuerySet: func(r *http.Request) *queries.QuerySet[*orders.Order] {
			return queries.GetQuerySet(&orders.Order{}).
				SelectRelated("Customer").
				Preload(
					queries.NoJoins("Payments"),
					queries.NoJoins("OrderItems"),
				).
				OrderBy("-ID")
		},
		Filters: []filters.FilterSpec[*orders.Order]{
			&filters.BaseFilterSpec[*queries.QuerySet[*orders.Order]]{
				SpecName: "state",
				FormField: fields.CharField(
					fields.Label(trans.S("State")),
					fields.Widget(options.NewSelectInput(
						map[string]string{"onchange": "this.form.submit()"},
						func(ctx context.Context) []widgets.Option {
							return []widgets.Option{
								widgets.NewOption(string(orders.OrderStatePending), orders.OrderStatePending.Label(ctx), string(orders.OrderStatePending)),
								widgets.NewOption(string(orders.OrderStateAccepted), orders.OrderStateAccepted.Label(ctx), string(orders.OrderStateAccepted)),
								widgets.NewOption(string(orders.OrderStateRejected), orders.OrderStateRejected.Label(ctx), string(orders.OrderStateRejected)),
							}
						},
						func(ow *options.OptionsWidget) {
							ow.IncludeBlank = true
							ow.BlankLabel = "All states"
						},
					)),
				),
				Apply: func(req *http.Request, value interface{}, object *queries.QuerySet[*orders.Order]) (*queries.QuerySet[*orders.Order], error) {
					if fields.IsZero(value) {
						return object, nil
					}
					return object.Filter("State", value), nil
				},
			},
			&filters.BaseFilterSpec[*queries.QuerySet[*orders.Order]]{
				SpecName: "payment_state",
				FormField: fields.CharField(
					fields.Label(trans.S("Payment")),
					fields.Widget(options.NewSelectInput(
						map[string]string{"onchange": "this.form.submit()"},
						func(ctx context.Context) []widgets.Option {
							states := []paystate.PayState{
								paystate.STATUS_PAID,
								paystate.STATUS_NO_PAYMENT_REQUIRED,
								paystate.STATUS_PENDING,
								paystate.STATUS_INIT,
								paystate.STATUS_VERIFY,
								paystate.STATUS_AUTHORIZE,
								paystate.STATUS_CANCEL,
								paystate.STATUS_EXPIRED,
								paystate.STATUS_DENIED,
								paystate.STATUS_FAILURE,
								paystate.STATUS_REFUND,
								paystate.STATUS_PARTIAL_REFUND,
								paystate.STATUS_CHARGEBACK,
							}
							opts := make([]widgets.Option, 0, len(states))
							for _, st := range states {
								opts = append(opts, widgets.NewOption(st, paystate.PAYSTATE.StringOf(ctx, st), st))
							}
							return opts
						},
						func(ow *options.OptionsWidget) {
							ow.IncludeBlank = true
							ow.BlankLabel = "All payments"
						},
					)),
				),
				Apply: func(req *http.Request, value interface{}, object *queries.QuerySet[*orders.Order]) (*queries.QuerySet[*orders.Order], error) {
					if fields.IsZero(value) {
						return object, nil
					}
					paymentOrders := queries.GetQuerySet(&payments.Payment{}).
						WithContext(req.Context()).
						Filter("State", value).
						Select("Order")
					return object.Filter(expr.Q("ID__in", queries.Subquery(paymentOrders))), nil
				},
			},
			&filters.BaseFilterSpec[*queries.QuerySet[*orders.Order]]{
				SpecName: "payment_method",
				FormField: fields.CharField(
					fields.Label(trans.S("Method")),
					fields.Widget(options.NewSelectInput(
						map[string]string{"onchange": "this.form.submit()"},
						func(ctx context.Context) []widgets.Option {
							asString := func(v any) string {
								switch s := v.(type) {
								case string:
									return s
								case []byte:
									return string(s)
								case nil:
									return ""
								default:
									return fmt.Sprint(s)
								}
							}

							providerOrder := make([]string, 0)
							providerLabels := make(map[string]string)
							providerMethods := make(map[string]map[string]struct{})
							addProvider := func(name, label string) {
								if _, exists := providerMethods[name]; !exists {
									providerOrder = append(providerOrder, name)
									providerMethods[name] = make(map[string]struct{})
								}
								if label != "" {
									providerLabels[name] = label
								}
							}

							for _, backend := range payments.IterProviderBackends(true) {
								addProvider(backend.InternalName(), backend.Label(ctx))
							}

							rows, err := queries.GetQuerySet(&payments.Payment{}).
								WithContext(ctx).
								Distinct().
								OrderBy("Provider", "Method").
								ValuesList("Provider", "Method")
							if err == nil {
								var extraProviders []string
								for _, row := range rows {
									if len(row) < 2 {
										continue
									}
									prov := strings.TrimSpace(asString(row[0]))
									meth := strings.TrimSpace(asString(row[1]))
									if prov == "" {
										continue
									}
									if _, exists := providerMethods[prov]; !exists {
										providerMethods[prov] = make(map[string]struct{})
										extraProviders = append(extraProviders, prov)
									}
									if meth != "" {
										providerMethods[prov][meth] = struct{}{}
									}
								}
								slices.Sort(extraProviders)
								providerOrder = append(providerOrder, extraProviders...)
							}

							opts := make([]widgets.Option, 0, len(providerOrder)*2)
							for _, prov := range providerOrder {
								label := providerLabels[prov]
								if label == "" {
									if prov == "shop:free-checkout" {
										label = trans.T(ctx, "Free checkout")
									} else {
										label = prov
									}
								}

								methods := make([]string, 0, len(providerMethods[prov]))
								for m := range providerMethods[prov] {
									methods = append(methods, m)
								}
								slices.Sort(methods)

								provVal := "p|" + prov
								provLabel := label
								if len(methods) > 0 {
									provLabel = fmt.Sprintf("%s (%s)", label, trans.T(ctx, "all"))
								}
								opts = append(opts, widgets.NewOption(provVal, provLabel, provVal))

								for _, m := range methods {
									methVal := "m|" + prov + "|" + m
									opts = append(opts, widgets.NewOption(methVal, label+" — "+m, methVal))
								}
							}
							return opts
						},
						func(ow *options.OptionsWidget) {
							ow.IncludeBlank = true
							ow.BlankLabel = "All methods"
						},
					)),
				),
				Apply: func(req *http.Request, value interface{}, object *queries.QuerySet[*orders.Order]) (*queries.QuerySet[*orders.Order], error) {
					if fields.IsZero(value) {
						return object, nil
					}
					raw, ok := value.(string)
					if !ok || raw == "" {
						return object, nil
					}
					kind, rest, ok := strings.Cut(raw, "|")
					if !ok || rest == "" {
						return object, nil
					}
					paymentOrders := queries.GetQuerySet(&payments.Payment{}).
						WithContext(req.Context())
					switch kind {
					case "p":
						paymentOrders = paymentOrders.Filter("Provider", rest)
					case "m":
						prov, meth, hasMeth := strings.Cut(rest, "|")
						if !hasMeth || prov == "" || meth == "" {
							return object, nil
						}
						paymentOrders = paymentOrders.Filter("Provider", prov).Filter("Method", meth)
					default:
						return object, nil
					}
					return object.Filter(expr.Q("ID__in", queries.Subquery(paymentOrders.Select("Order")))), nil
				},
			},
			&filters.BaseFilterSpec[*queries.QuerySet[*orders.Order]]{
				SpecName: "completed",
				FormField: fields.CharField(
					fields.Label(trans.S("Completed")),
					fields.Widget(options.NewSelectInput(
						map[string]string{"onchange": "this.form.submit()"},
						func(ctx context.Context) []widgets.Option {
							return []widgets.Option{
								widgets.NewOption("true", trans.T(ctx, "Completed"), "true"),
								widgets.NewOption("false", trans.T(ctx, "Incomplete"), "false"),
							}
						},
						func(ow *options.OptionsWidget) {
							ow.IncludeBlank = true
							ow.BlankLabel = "All completion"
						},
					)),
				),
				Apply: func(req *http.Request, value interface{}, object *queries.QuerySet[*orders.Order]) (*queries.QuerySet[*orders.Order], error) {
					switch value {
					case "true":
						return object.Filter("Completed", true), nil
					case "false":
						return object.Filter("Completed", false), nil
					default:
						return object, nil
					}
				},
			},
			&filters.BaseFilterSpec[*queries.QuerySet[*orders.Order]]{
				SpecName: "search",
				FormField: fields.CharField(
					fields.Placeholder("Search order, customer, payment..."),
				),
				Apply: func(req *http.Request, value interface{}, object *queries.QuerySet[*orders.Order]) (*queries.QuerySet[*orders.Order], error) {
					if fields.IsZero(value) {
						return object, nil
					}

					paymentOrders := queries.GetQuerySet(&payments.Payment{}).
						WithContext(req.Context()).
						Filter(expr.Or(
							expr.Q("ID__icontains", value),
							expr.Q("Provider__icontains", value),
							expr.Q("Method__icontains", value),
							expr.Q("TransactionID__icontains", value),
						)).
						Select("Order")
					return object.Distinct().Filter(expr.Or(
						expr.Q("ID__icontains", value),
						expr.Q("Customer.Email__icontains", value),
						expr.Q("Customer.FirstName__icontains", value),
						expr.Q("Customer.LastName__icontains", value),
						expr.Q("ID__in", queries.Subquery(paymentOrders)),
					)), nil
				},
			},
		},
		GetHeaderActions: func(r *http.Request) []templ.Component {
			var amount, _ = strconv.Atoi(r.URL.Query().Get("amount"))
			if amount < 1 {
				amount = 25
			}

			var actions = make([]templ.Component, 0, 2)
			actions = append(actions, generic.AmountHeaderAction(
				r, amount, admin.AdminSite.Name()+":shop:orders", nil,
			))

			if !permissions.HasObjectPermission(r, &orders.Order{}, "orders:add") {
				return actions
			}

			actions = append(actions, components.LinkConfig{
				Text: trans.S("Add"),
				Icon: icons.Icon("icon-plus", map[string]string{}),
				Type: components.ClassTypeSecondary,
				URL: func(ctx context.Context) string {
					u, _, _ := admin.AdminSite.ModelURL(&orders.Order{}, admin.URL_ADD)
					newURL := url.URL{Path: u, RawPath: u, RawQuery: fmt.Sprintf(
						"_next=%s", url.QueryEscape(r.URL.String()),
					)}
					if params, ok := httputils.RequestParametersFromContext(r.Context()); ok {
						newURL.RawQuery = params.Encode()
					}
					return newURL.String()
				},
			})

			return actions
		},
		GetColumns: func(r *http.Request) ([]list.ListColumn[*orders.Order], error) {
			var cols = []list.ListColumn[*orders.Order]{
				list.FieldColumn[*orders.Order](
					trans.S("Order ID"),
					"ID",
				),
				list.FuncColumn(trans.S("Created"), func(r *http.Request, _ attrs.Definitions, order *orders.Order) any {
					ts := order.ID.Timestamp()
					if ts.IsZero() {
						return "—"
					}
					return template.HTML(fmt.Sprintf(
						`<span class="shop-badge is-muted" data-controller="tooltip" data-tooltip-content-value="%s" data-tooltip-placement-value="bottom-start" data-tooltip-offset-value="[0, 10]">%s</span>`,
						template.HTMLEscapeString(trans.Time(r.Context(), ts, trans.LONG_TIME_FORMAT)),
						template.HTMLEscapeString(columns.FormatTimeSince(r.Context(), ts, time.Now())),
					))
				}),
				list.FuncColumn(trans.S("Customer"), func(_ *http.Request, _ attrs.Definitions, order *orders.Order) any {
					if order.Customer == nil {
						return "—"
					}
					fullName := strings.TrimSpace(order.Customer.FirstName + " " + order.Customer.LastName)
					email := ""
					if order.Customer.Email != nil {
						email = order.Customer.Email.Address
					}
					switch {
					case fullName != "" && email != "":
						return template.HTML(fmt.Sprintf(
							`<span class="shop-order-customer"><strong>%s</strong> <span class="shop-muted">%s</span></span>`,
							template.HTMLEscapeString(fullName),
							template.HTMLEscapeString(email),
						))
					case email != "":
						return email
					case fullName != "":
						return fullName
					default:
						return "—"
					}
				}),
				list.ProcessableFieldColumn(
					trans.S("State"),
					"State",
					func(r *http.Request, _ attrs.Definitions, _ *orders.Order, state orders.InternalOrderState) any {
						return template.HTML(fmt.Sprintf(
							`<span class="shop-badge %s">%s</span>`,
							orderStateBadgeClass(state),
							template.HTMLEscapeString(state.Label(r.Context())),
						))
					},
				),
				list.FuncColumn(trans.S("Payment"), func(r *http.Request, _ attrs.Definitions, order *orders.Order) any {
					latest, count := latestOrderPayment(order)
					if latest == nil {
						return template.HTML(fmt.Sprintf(
							`<span class="shop-badge is-muted">%s</span>`,
							template.HTMLEscapeString(trans.T(r.Context(), "No payment")),
						))
					}

					var b strings.Builder
					fmt.Fprintf(&b, `<span class="shop-order-payment"><span class="shop-badge %s">%s</span>`,
						paymentStateBadgeClass(latest.State),
						template.HTMLEscapeString(paystate.PAYSTATE.StringOf(r.Context(), latest.State)),
					)
					if !latest.IsFreeCheckout() && latest.Provider != "" {
						providerLabel := latest.Provider
						if latest.Method != "" {
							providerLabel += " (" + latest.Method + ")"
						}
						fmt.Fprintf(&b, ` <span class="shop-muted">%s</span>`, template.HTMLEscapeString(providerLabel))
					}
					if count > 1 {
						fmt.Fprintf(&b, ` <span class="shop-badge is-muted">+%d</span>`, count-1)
					}
					b.WriteString(`</span>`)
					return template.HTML(b.String())
				}),
				list.FuncColumn(trans.S("Total"), func(_ *http.Request, _ attrs.Definitions, order *orders.Order) any {
					if latest, _ := latestOrderPayment(order); latest != nil {
						return formatOrderTotal(latest.Amount, latest.Currency)
					}
					if order.OrderItems == nil {
						return "—"
					}
					items := order.OrderItems.AsList()
					if len(items) == 0 {
						return "—"
					}
					var total decimal.Decimal
					for _, item := range items {
						if item.Pricing.Data != nil {
							total = total.Add(item.Pricing.Data.Totals.Payable())
						} else {
							total = total.Add(item.ItemPrice.Mul(decimal.NewFromInt(int64(item.Amount))))
						}
					}
					return formatOrderTotal(total, "")
				}),
				list.FuncColumn(trans.S("Items"), func(_ *http.Request, _ attrs.Definitions, order *orders.Order) any {
					if order.OrderItems == nil {
						return 0
					}
					qty := 0
					for _, item := range order.OrderItems.AsList() {
						qty += item.Amount
					}
					return qty
				}),
				list.BooleanFieldColumn[*orders.Order](
					trans.S("Processed"),
					"Processed",
				),
				list.BooleanFieldColumn[*orders.Order](
					trans.S("Completed"),
					"Completed",
				),
			}

			return cols, nil
		},
	}
}

type orderItemFormset interface {
	Forms() ([]modelforms.ModelForm[*orders.OrderItem], error)
}

func ViewAddOrder(w http.ResponseWriter, r *http.Request) {
	if !permissions.HasObjectPermission(r, &orders.Order{}, "orders:add") {
		admin.AdminSite.Redirects.Login(w, r, r.URL.Path)
		return
	}

	var form = forms.NewAdminForm(r, &orders.Order{}, func(p *orders.Order) []panels.Panel {
		return p.AddPanels(r.Context())
	})

	form.Load()

	form.Form.SaveInstance = func(ctx context.Context, p *orders.Order) error {

		flist, err := form.FormSet().Forms()
		if err != nil {
			return err
		}

		var (
			skuFormSet orderItemFormset
		)

		for i, form := range flist {
			if c, ok := form.(panels.ClusterOrderableFormT[formsets.BaseFormSetForm]); ok {
				flist[i] = c.Form()
			}
		}

		for _, form := range flist {
			switch f := form.(type) {
			case orderItemFormset:
				skuFormSet = f
			default:
				panic("unhandled form type")
			}
		}

		skuForms, err := skuFormSet.Forms()
		if err != nil {
			return err
		}

		// var priceMax decimal.Decimal
		var skus = make([]*orders.OrderItem, 0, len(skuForms))
		for _, form := range skuForms {

			sku := form.Instance()
			skus = append(skus, sku)

			//	if sku.Price.GreaterThan(priceMax) {
			//		priceMax = sku.Price
			//	}

			form.CleanedData()["Order"] = p
		}

		//	p.SkuCount = len(skus)
		//	p.PriceMax = priceMax

		saved, err := djmodels.SaveModel(ctx, p)
		if err == nil && !saved {
			err = fmt.Errorf("model %T not saved", p)
		}
		if err != nil {
			return err
		}

		return orders.Signals.Created.Send(ctx, orders.OrderCreatedSignal{
			Request: r.WithContext(ctx),
			Order:   p,
			Lines:   skus,
		})
	}

	var view = &views.FormView[*panels.PanelForm[*modelforms.BaseModelForm[*orders.Order], *orders.Order]]{
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: "shop",
		TemplateName:    "shop/orders/admin/add.tmpl",
		GetContextFn: func(req *http.Request) (ctx.Context, error) {
			var context = admin.AdminSite.NewContext(req, nil)

			var backURL string
			if q := req.URL.Query().Get("_next"); q != "" {
				backURL = q
			}

			context.Set("BackURL", backURL)
			context.Set("PostURL", admin.AdminSite.Reverse("shop:orders:add"))
			context.SetPage(admin.PageOptions{
				TitleFn: trans.S("Change order"),
			})

			return context, nil
		},
		GetFormFn: func(req *http.Request) *panels.PanelForm[*modelforms.BaseModelForm[*orders.Order], *orders.Order] {
			return form
		},
		GetInitialFn: func(req *http.Request) map[string]interface{} {
			var initial = make(map[string]interface{})
			for _, field := range attrs.Define(r.Context(), &orders.Order{}).Fields() {
				initial[field.Name()] = field.GetValue()
			}
			return initial
		},
		SuccessFn: func(w http.ResponseWriter, req *http.Request, form *panels.PanelForm[*modelforms.BaseModelForm[*orders.Order], *orders.Order]) {
			var instance = form.Instance()
			except.Assert(
				instance != nil,
				http.StatusInternalServerError,
				"instance is nil after form submission",
			)

			messages.Success(r, "Order changed")

			http.Redirect(w, r, admin.AdminSite.Reverse("shop:orders"), http.StatusSeeOther)
		},
	}

	if err := views.Invoke(view, w, r); err != nil {
		except.Fail(500, err)
		return
	}
}

func ViewEditOrder(w http.ResponseWriter, r *http.Request, instance *orders.Order) {
	if !permissions.HasObjectPermission(r, &orders.Order{}, "orders:edit") {
		admin.AdminSite.Redirects.Login(w, r, r.URL.Path)
		return
	}

	editPanels, err := instance.EditPanels(r.Context())
	if err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"failed to retrieve order panels: %v", err,
		)
	}

	var form = forms.NewAdminForm(r, instance, func(p *orders.Order) []panels.Panel {
		return editPanels
	})

	form.Load()

	form.Form.SaveInstance = func(ctx context.Context, p *orders.Order) error {

		flist, err := form.FormSet().Forms()
		if err != nil {
			return err
		}

		var (
			skuFormSet orderItemFormset
		)

		for i, form := range flist {
			if c, ok := form.(panels.ClusterOrderableFormT[formsets.BaseFormSetForm]); ok {
				flist[i] = c.Form()
			}
		}

		for _, form := range flist {
			switch f := form.(type) {
			case orderItemFormset:
				skuFormSet = f
			default:
				panic("unhandled form type")
			}
		}

		skuForms, err := skuFormSet.Forms()
		if err != nil {
			return err
		}

		// var priceMax decimal.Decimal
		var skus = make([]*orders.OrderItem, 0, len(skuForms))
		for _, form := range skuForms {

			sku := form.Instance()
			skus = append(skus, sku)

			//	if sku.Price.GreaterThan(priceMax) {
			//		priceMax = sku.Price
			//	}

			form.CleanedData()["Order"] = p
		}

		//	p.SkuCount = len(skus)
		//	p.PriceMax = priceMax

		saved, err := djmodels.SaveModel(ctx, p)
		if err == nil && !saved {
			err = fmt.Errorf("model %T not saved", p)
		}
		if err != nil {
			return err
		}

		if err := orders.ReconcileCouponRedemptions(ctx, p.ID); err != nil {
			return err
		}

		return orders.Signals.Updated.Send(ctx, orders.OrderUpdatedSignal{
			Request: r.WithContext(ctx),
			Order:   p,
			Lines:   skus,
		})
	}

	var view = &views.FormView[*panels.PanelForm[*modelforms.BaseModelForm[*orders.Order], *orders.Order]]{
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: "shop",
		TemplateName:    "shop/orders/admin/edit.tmpl",
		GetContextFn: func(req *http.Request) (ctx.Context, error) {
			var context = admin.AdminSite.NewContext(req, nil)

			var backURL string
			if q := req.URL.Query().Get("_next"); q != "" {
				backURL = q
			}

			context.Set("BackURL", backURL)
			context.Set("PostURL", admin.AdminSite.Reverse("shop:orders:edit", instance.ID))
			context.SetPage(admin.PageOptions{
				TitleFn: trans.S("Change order"),
			})

			return context, nil
		},
		GetFormFn: func(req *http.Request) *panels.PanelForm[*modelforms.BaseModelForm[*orders.Order], *orders.Order] {
			return form
		},
		GetInitialFn: func(req *http.Request) map[string]interface{} {
			var initial = make(map[string]interface{})
			for _, field := range attrs.Define(r.Context(), instance).Fields() {
				initial[field.Name()] = field.GetValue()
			}
			return initial
		},
		SuccessFn: func(w http.ResponseWriter, req *http.Request, form *panels.PanelForm[*modelforms.BaseModelForm[*orders.Order], *orders.Order]) {
			var instance = form.Instance()
			except.Assert(
				instance != nil,
				http.StatusInternalServerError,
				"instance is nil after form submission",
			)

			messages.Success(r, "Order changed")

			http.Redirect(w, r, admin.AdminSite.Reverse("shop:orders"), http.StatusSeeOther)
		},
	}

	if err := views.Invoke(view, w, r); err != nil {
		except.Fail(500, err)
		return
	}
}
