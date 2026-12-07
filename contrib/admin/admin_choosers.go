package admin

import (
	"net/http"
	"slices"

	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/chooser"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/views"
)

func ChooserFormCreateView[T attrs.Definer](r *http.Request, d *chooser.ChooserDefinition[T]) *views.FormView[modelforms.ModelForm[T]] {
	adminSite := AdminFromContext(r.Context())
	if adminSite == nil {
		adminSite = AdminSite
	}
	adminModel := adminSite.FindDefinition(d.Model)
	if adminModel == nil {
		return nil
	}

	var instance = attrs.NewObject[T](r.Context(), d.Model)
	var definer = attrs.Define(r.Context(), instance)
	var primary = definer.Primary()

	var formView ModelFormView[T]
	if creatable, ok := adminModel.(CreateableModel); ok {
		if fv, ok := creatable.CreateView(adminSite, adminModel).(ModelFormView[T]); ok {
			formView = fv
		}
	}

	return &views.FormView[modelforms.ModelForm[T]]{
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: adminSite.Name(),
		TemplateName:    "admin/views/models/add.tmpl",
		GetContextFn: func(req *http.Request) (ctx.Context, error) {
			var context = adminSite.NewContext(req, nil)
			context.Set("app", adminModel.App())
			context.Set("model", adminModel)
			context.Set("instance", instance)
			context.Set("primaryField", primary)

			var next = req.URL.Query().Get("_next")
			if next != "" {
				context.Set("BackURL", next)
			}

			return context, nil
		},
		GetFormFn: func(req *http.Request) modelforms.ModelForm[T] {
			var form modelforms.ModelForm[T]
			var panelList []panels.Panel
			if formView != nil {
				form = formView.ModelForm(req, instance)
				panelList = slices.Clone(formView.GetPanels(instance))
			} else if fd, ok := any(instance).(FormDefiner[T]); ok {
				form = fd.AdminForm(req, adminSite, adminModel)
				form.SetInstance(instance)
			} else {
				form = modelforms.NewBaseModelForm(req.Context(), instance)
				form.SetInstance(instance)
			}

			var adminForm = &panels.PanelForm[modelforms.ModelForm[T], T]{
				Panels:  panelList,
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

			for _, def := range attrs.Define(req.Context(), instance).Fields() {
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

			for hook := range HOOK_MODEL_ADD.Iter {
				hook(adminSite, req, adminModel, instance)
			}

			except.AssertNotNil(instance, 500, trans.T(
				req.Context(), "instance is nil after form submission",
			))

			messages.Success(req,
				trans.T(req.Context(),
					"Successfully saved %s (%v)",
					attrs.ToString(instance),
					attrs.PrimaryKey(req.Context(), instance),
				),
			)

			if nextURL := req.FormValue("_next"); nextURL != "" {
				http.Redirect(w, req, nextURL, http.StatusSeeOther)
				return
			}

			if listViewURL, impl, err := adminSite.ModelURL(adminModel.GetObject(), URL_INDEX); impl && err == nil {
				http.Redirect(w, req, listViewURL, http.StatusSeeOther)
				return
			}

			http.Redirect(w, req, adminSite.Reverse("home"), http.StatusSeeOther)
		},
	}
}
