package admin

import (
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin2/panels"
	"github.com/Nigel2392/go-django/contrib/chooser"
	"github.com/Nigel2392/go-django/contrib/messages"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/goldcrest"
)

func ChooserFormCreateView[T attrs.Definer](r *http.Request, d *chooser.ChooserDefinition[T]) *views.FormView[modelforms.ModelForm[T]] {
	adminModel := FindDefinition(d.Model)
	if adminModel == nil {
		return nil
	}

	var instance = attrs.NewObject[T](r.Context(), d.Model)
	var definer = attrs.Define(r.Context(), instance)
	var primary = definer.Primary()

	return &views.FormView[modelforms.ModelForm[T]]{
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: BASE_KEY,
		TemplateName:    "admin/views/models/add.tmpl",
		GetContextFn: func(req *http.Request) (ctx.Context, error) {
			var context = NewContext(req, AdminSite, nil)
			context.Set("app", adminModel._app)
			context.Set("model", adminModel)
			context.Set("instance", instance)
			context.Set("primaryField", primary)

			var next = r.URL.Query().Get("next")
			if next != "" {
				context.Set("BackURL", next)
			}

			return context, nil
		},
		GetFormFn: func(req *http.Request) modelforms.ModelForm[T] {
			var form modelforms.ModelForm[T]
			form = GetAdminForm(instance, adminModel.AddView, adminModel._app, adminModel, req)
			form.SetFields(attrs.FieldNames(instance, adminModel.AddView.Exclude)...)

			form.SetInstance(instance)

			for name, widget := range adminModel.AddView.Widgets {
				form.AddWidget(name, widget)
			}

			var adminForm = &panels.PanelForm[modelforms.ModelForm[T], T]{
				Panels:  adminModel.AddView.Panels,
				Form:    form,
				Request: req,
			}

			adminForm.Load()

			return adminForm
		},
		GetInitialFn: func(req *http.Request) map[string]interface{} {
			var initial = make(map[string]interface{})
			if attrs.IsZero(instance) {
				return initial
			}

			for _, def := range adminModel.ModelFields(adminModel.AddView.ViewOptions, instance) {
				var v = def.GetValue()
				var n = def.Name()
				if attrs.IsZero(v) {
					initial[n] = def.GetDefault()
				} else {
					initial[n] = v
				}
			}

			return initial
		},
		SuccessFn: func(w http.ResponseWriter, req *http.Request, form modelforms.ModelForm[T]) {
			var instance = form.Instance()

			_, itr := goldcrest.GetIter[AdminModelHookFunc]("admin:model:add")
			for hook := range itr {
				hook(req, AdminSite, adminModel, instance)
			}

			except.AssertNotNil(instance, 500, trans.T(
				r.Context(), "instance is nil after form submission",
			))

			messages.Success(req,
				trans.T(r.Context(),
					"Successfully saved %s (%v)",
					attrs.ToString(instance),
					attrs.PrimaryKey(r.Context(), instance),
				),
			)

			if nextURL := req.FormValue("next"); nextURL != "" {
				http.Redirect(w, req, nextURL, http.StatusSeeOther)
				return
			}

			var listViewURL = django.Reverse("admin:apps:model", adminModel._app.Name, adminModel.GetName())
			http.Redirect(w, r, listViewURL, http.StatusSeeOther)
		},
	}
}
