package admin

import (
	"context"
	"net/http"
	"slices"

	"github.com/Nigel2392/go-django/contrib/admin/panels"
	"github.com/Nigel2392/go-django/contrib/chooser"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/goldcrest"
	"github.com/Nigel2392/mux/v2"
)

// init registers the admin chooser routing hook so choosers mounted under any Admin site inherit site-scoped permissions.
func init() {
	goldcrest.Register(chooser.HOOK_BUILD_ROUTING, 0, adminChooserBuildRoutingHook)
}

// adminChooserBuildRoutingHook wires request-scoped admin permissions onto choosers mounted outside URLBuilders (e.g. pages).
func adminChooserBuildRoutingHook(_ mux.Multiplexer, c chooser.Chooser) error {
	configureAdminChooser(c, nil, nil)
	return nil
}

// buildModelURLBuilders builds model URL builders and binds admin-scoped chooser permissions to any mounted choosers.
func buildModelURLBuilders(adminSite *Admin, model Model, modelRoute mux.Multiplexer, urlBuilders httputils.URLBuilders, extra ...any) error {
	args := make([]any, 0, len(extra)+1)
	args = append(args, extra...)
	if adminSite != nil {
		args = append(args, adminSite)
	}
	if err := httputils.BuildRouting(modelRoute, urlBuilders, args...); err != nil {
		return err
	}
	for builder, err := range httputils.UnwrapRouters(urlBuilders) {
		if err != nil {
			return err
		}
		if c, ok := builder.(chooser.Chooser); ok {
			configureAdminChooser(c, adminSite, model)
		}
	}
	return nil
}

// configureAdminChooser attaches site-scoped list/create permission checks and create-eligibility checks to an admin chooser.
func configureAdminChooser(c chooser.Chooser, boundAdmin *Admin, boundModel Model) {
	resolve := func(r *http.Request) (*Admin, Model) {
		var a *Admin
		if r != nil {
			a = AdminFromContext(r.Context())
		}
		if a != nil {
			if a == boundAdmin && boundModel != nil {
				return a, boundModel
			}
			return a, a.FindDefinition(c.GetModel())
		}
		if boundAdmin != nil {
			return boundAdmin, boundModel
		}
		return nil, nil
	}

	// Scope chooser list permissions to the active admin site's view_list permission so cross-app choosers remain usable without app-index access.
	c.SetListPermissionsFn(func(r *http.Request) []string {
		a, _ := resolve(r)
		if a == nil {
			return nil
		}
		return []string{a.Permission(PERM_VIEW_LIST)}
	})

	// Gate chooser creation via modelAllowsCreate and the model's PermissionTester so DisallowCreate and custom CreateView permissions are enforced through the interface.
	c.SetCanCreateFn(func(r *http.Request) bool {
		a, mdl := resolve(r)
		if a == nil {
			return true
		}

		if mdl == nil {
			return permissions.HasObjectPermission(r, c.GetModel(), a.Permission(PERM_ADD))
		}

		return modelAllowsCreate(a, mdl) && mdl.PermissionTester().HasPermission(r, PERM_ADD)
	})
}

// modelAllowsCreate verifies the model permits URL_ADD and provides a CreateView so choosers cannot bypass DisallowCreate.
func modelAllowsCreate(a *Admin, mdl Model) bool {
	if a == nil || mdl == nil {
		return false
	}

	if !a.CanModelURL(mdl.GetObject(), URL_ADD) {
		logger.Warnf(context.Background(),

			"model %T (%T) does not allow creation as the model's create URL cannot be retrieved", mdl, mdl.GetObject())
		return false
	}

	creatable, ok := mdl.(CreateableModel)
	if !ok {
		logger.Warnf(context.Background(),

			"model %T (%T) does not allow creation as the model does not implement CreateableModel", mdl, mdl.GetObject())
		return false
	}

	ok = creatable.CreateView(a, mdl) != nil
	if !ok {
		logger.Warnf(context.Background(),

			"model %T (%T) does not allow creation as the model returned a nil CreateView", mdl, mdl.GetObject())
	}
	return ok
}

func ChooserFormCreateView[T attrs.Definer](r *http.Request, d *chooser.ChooserDefinition[T]) *views.FormView[modelforms.ModelForm[T]] {
	adminSite := AdminFromContext(r.Context())
	if adminSite == nil {
		adminSite = AdminSite
	}

	adminModel := adminSite.FindDefinition(d.Model)
	if adminModel == nil {
		except.Fail(
			http.StatusInternalServerError,
			"model of type %T is not found in the admin registry",
			d.Model,
		)
		return nil
	}

	// Enforce model create eligibility and create permissions so chooser creation cannot bypass DisallowCreate or custom CreateView permissions.
	if !adminSite.CanModelURL(adminModel.GetObject(), URL_ADD) {
		except.Fail(
			http.StatusInternalServerError,
			"model of type %T does not allow creation",
			d.Model,
		)
		return nil
	}

	creatable, ok := adminModel.(CreateableModel)
	if !ok {
		except.Fail(
			http.StatusInternalServerError,
			"model of type %T does not allow creation",
			d.Model,
		)
		return nil
	}

	createView := creatable.CreateView(adminSite, adminModel)
	if createView == nil {
		except.Fail(
			http.StatusInternalServerError,
			"model of type %T does not allow creation",
			d.Model,
		)
		return nil
	}

	// Enforce model-scoped add permissions via PermissionTester so chooser creation cannot bypass custom CreateView permissions.
	if !adminModel.PermissionTester().HasPermission(r, PERM_ADD) {
		except.Fail(
			http.StatusForbidden,
			"User does not have permission to add this object",
		)
		return nil
	}

	var instance = attrs.NewObject[T](r.Context(), d.Model)
	var definer = attrs.Define(r.Context(), instance)
	var primary = definer.Primary()

	var formView ModelFormView[T]
	if fv, ok := createView.(ModelFormView[T]); ok {
		formView = fv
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

			form.SetPrefix("chooser_form")

			adminForm.Load()

			return adminForm
		},
		GetInitialFn: func(req *http.Request) map[string]interface{} {
			var initial = make(map[string]interface{})
			// Check for a nil pointer rather than zero struct fields so freshly allocated models still run defaults and InitialDataEmbedders.
			if isNilValue(instance) {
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

			err := InitialDataEmbedders.Call(
				instance, req, instance, initial,
			)

			if err != nil {
				logger.Errorf(req.Context(),

					"failed to call initial data embedders: %v", err)
				except.Fail(
					http.StatusInternalServerError,
					trans.T(req.Context(), "Failed to call initial data embedders"),
				)
				return initial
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
