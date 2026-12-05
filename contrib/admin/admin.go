package admin

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"runtime/debug"

	cmpts "github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/icons"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	queries "github.com/Nigel2392/go-django/queries/src"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/components"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/models"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/go-telepath/telepath"
	"github.com/Nigel2392/goldcrest"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/a-h/templ"
	"github.com/elliotchance/orderedmap/v2"
)

type ModelHandlerFunc func(func(w http.ResponseWriter, req *http.Request, adminSite *AdminApplication, app *AppDefinition, model *ModelDefinition)) http.Handler

var (
	//go:embed assets/**
	adminFS embed.FS

	tplFS    fs.FS
	staticFS fs.FS
)

func init() {
	var err error
	tplFS, err = fs.Sub(adminFS, "assets/templates")
	if err != nil {
		panic(err)
	}

	staticFS, err = fs.Sub(adminFS, "assets/static")
	if err != nil {
		panic(err)
	}
}

const BASE_KEY = "admin"

var ADMIN_BASE_URL = "admin/"

var AdminSite *AdminApplication = &AdminApplication{
	AppConfig: apps.NewAppConfig("admin"),
	Apps: orderedmap.NewOrderedMap[
		string, *AppDefinition,
	](),
	Ordering: make([]string, 0),
	Route: mux.NewRoute(
		mux.ANY, ADMIN_BASE_URL, nil, "admin",
	),
}

var (
	RegisterApp   = AdminSite.RegisterApp
	IsReady       = AdminSite.IsReady
	ConfigureAuth = AdminSite.configureAuth
)

func NewAppConfig() django.AppConfig {
	// AdminSite.Route.Use(RequiredMiddleware)
	var iconHTML template.HTML

	AdminSite.Deps = []string{
		"messages",
	}
	AdminSite.Init = func(settings django.Settings) error {
		settings.App().Mux.AddRoute(AdminSite.Route)

		autherrors.OnAuthenticationError(RedirectLoginFailedToAdmin)

		components.Register("admin.header", func(level int, headingText, subText string, extra ...any) templ.Component {
			var comps []templ.Component
			for _, c := range extra {
				switch v := c.(type) {
				case templ.Component:
					comps = append(comps, v)
				case []templ.Component:
					if comps == nil {
						comps = v
					} else {
						comps = append(comps, v...)
					}
				default:
					panic(fmt.Sprintf(
						"unexpected component type: %T", c,
					))
				}
			}
			return cmpts.Header(level, headingText, subText, comps...)
		})

		components.Register("admin.heading", cmpts.Heading)
		components.Register("admin.heading1", cmpts.Heading1)
		components.Register("admin.heading2", cmpts.Heading2)
		components.Register("admin.heading3", cmpts.Heading3)
		components.Register("admin.heading4", cmpts.Heading4)
		components.Register("admin.heading5", cmpts.Heading5)
		components.Register("admin.heading6", cmpts.Heading6)

		components.Register("admin.button", cmpts.NewButton)
		components.Register("admin.button.primary", cmpts.ButtonPrimary)
		components.Register("admin.button.secondary", cmpts.ButtonSecondary)
		components.Register("admin.button.success", cmpts.ButtonSuccess)
		components.Register("admin.button.danger", cmpts.ButtonDanger)
		components.Register("admin.button.warning", cmpts.ButtonWarning)

		goldcrest.Register(
			RegisterMenuItemHook, 0,
			RegisterMenuItemHookFunc(func(r *http.Request, adminSite *AdminApplication, items cmpts.Items[menu.MenuItem]) {
				items.Append(&SearchMenuItem{
					Request:     r,
					Site:        adminSite,
					Placeholder: trans.T(r.Context(), "Search..."),
				})
			}),
		)

		goldcrest.Register(
			RegisterFooterMenuItemHook, 0,
			RegisterFooterMenuItemHookFunc(func(r *http.Request, adminSite *AdminApplication, items cmpts.Items[menu.MenuItem]) {

				var menuItem = &menu.Menu{
					Items: make([]menu.MenuItem, 0),
				}

				var user = authentication.Retrieve(r)
				var model = FindDefinition(user)

				if user.IsAdmin() && permissions.HasObjectPermission(r, user, "admin:edit") {
					menuItem.Items = append(menuItem.Items, &menu.Item{
						ItemName: "user_change",
						Label:    trans.T(r.Context(), "Edit Account"),
						Logo: templ.Raw(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" fill="currentColor" class="bi bi-person-gear" viewBox="0 0 16 16">
								<!-- The MIT License (MIT) -->
								<!-- Copyright (c) 2011-2024 The Bootstrap Authors -->
								<path d="M11 5a3 3 0 1 1-6 0 3 3 0 0 1 6 0M8 7a2 2 0 1 0 0-4 2 2 0 0 0 0 4m.256 7a4.5 4.5 0 0 1-.229-1.004H3c.001-.246.154-.986.832-1.664C4.484 10.68 5.711 10 8 10q.39 0 .74.025c.226-.341.496-.65.804-.918Q8.844 9.002 8 9c-5 0-6 3-6 4s1 1 1 1zm3.63-4.54c.18-.613 1.048-.613 1.229 0l.043.148a.64.64 0 0 0 .921.382l.136-.074c.561-.306 1.175.308.87.869l-.075.136a.64.64 0 0 0 .382.92l.149.045c.612.18.612 1.048 0 1.229l-.15.043a.64.64 0 0 0-.38.921l.074.136c.305.561-.309 1.175-.87.87l-.136-.075a.64.64 0 0 0-.92.382l-.045.149c-.18.612-1.048.612-1.229 0l-.043-.15a.64.64 0 0 0-.921-.38l-.136.074c-.561.305-1.175-.309-.87-.87l.075-.136a.64.64 0 0 0-.382-.92l-.148-.045c-.613-.18-.613-1.048 0-1.229l.148-.043a.64.64 0 0 0 .382-.921l-.074-.136c-.306-.561.308-1.175.869-.87l.136.075a.64.64 0 0 0 .92-.382zM14 12.5a1.5 1.5 0 1 0-3 0 1.5 1.5 0 0 0 3 0"/>
							</svg>`),
						Link: func() string {
							return django.Reverse(
								"admin:apps:model:edit",
								model.App().Name, model.GetName(), attrs.PrimaryKey(r.Context(), user.(attrs.Definer)),
							)
						},
					})
				}

				menuItem.Items = append(menuItem.Items, &menu.Item{
					ItemName: "logout",
					Label:    trans.T(r.Context(), "Logout"),
					Logo: templ.Raw(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" fill="currentColor" class="bi bi-box-arrow-right" viewBox="0 0 16 16">
							<!-- The MIT License (MIT) -->
							<!-- Copyright (c) 2011-2024 The Bootstrap Authors -->
						  	<path fill-rule="evenodd" d="M10 12.5a.5.5 0 0 1-.5.5h-8a.5.5 0 0 1-.5-.5v-9a.5.5 0 0 1 .5-.5h8a.5.5 0 0 1 .5.5v2a.5.5 0 0 0 1 0v-2A1.5 1.5 0 0 0 9.5 2h-8A1.5 1.5 0 0 0 0 3.5v9A1.5 1.5 0 0 0 1.5 14h8a1.5 1.5 0 0 0 1.5-1.5v-2a.5.5 0 0 0-1 0z"/>
						  	<path fill-rule="evenodd" d="M15.854 8.354a.5.5 0 0 0 0-.708l-3-3a.5.5 0 0 0-.708.708L14.293 7.5H5.5a.5.5 0 0 0 0 1h8.793l-2.147 2.146a.5.5 0 0 0 .708.708z"/>
						</svg>`),
					Link: func() string {
						return django.Reverse("admin:logout")
					},
				})

				items.Append(&menu.DropdownItem{
					ItemName: "account_details",
					Label:    trans.T(r.Context(), "Account Details"),
					Logo: templ.Raw(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" fill="currentColor" class="bi bi-person" viewBox="0 0 16 16">
							<!-- The MIT License (MIT) -->
							<!-- Copyright (c) 2011-2024 The Bootstrap Authors -->
							<path d="M8 8a3 3 0 1 0 0-6 3 3 0 0 0 0 6m2-3a2 2 0 1 1-4 0 2 2 0 0 1 4 0m4 8c0 1-1 1-1 1H3s-1 0-1-1 1-4 6-4 6 3 6 4m-1-.004c-.001-.246-.154-.986-.832-1.664C11.516 10.68 10.289 10 8 10s-3.516.68-4.168 1.332c-.678.678-.83 1.418-.832 1.664z"/>
						</svg>`),
					Menu: menuItem,
				})
			}),
		)

		return nil
	}

	AdminSite.Ready = func() error {

		if AdminSite.auth == nil {
			assert.Fail(
				"AdminApplication.Ready: authentication was not setup with admin.ConfigureAuth(...)",
			)
		}

		if AdminSite.auth.GetLoginForm == nil && AdminSite.auth.GetLoginHandler == nil {
			assert.Fail(
				"AdminApplication.Ready: GetLoginForm or GetLoginHandler was not set with admin.ConfigureAuth(...)",
			)
		}

		if AdminSite.auth.Logout == nil {
			assert.Fail(
				"AdminApplication.Ready: logoutFunc was not set with admin.ConfigureAuth(...)",
			)
		}

		if err := icons.Register(staticFS,
			"admin/icons/view.svg",
			"admin/icons/funnel.svg",
			"admin/icons/history.svg",
			"admin/icons/download.svg",
			"admin/icons/image.svg",
			"admin/icons/pulse.svg",
			"admin/icons/plus.svg",
			"admin/icons/trash.svg",
			"admin/icons/link.svg",
			"admin/icons/arrow-right.svg",
			"admin/icons/arrow-left.svg",
			"admin/icons/arrow-up.svg",
			"admin/icons/arrow-down.svg",
			"admin/icons/grip-horizontal.svg",
			"admin/icons/file-earmark.svg",
			"admin/icons/file-document.svg",
			"admin/icons/no-view.svg",

			"admin/icons/graph-up.svg",
			"admin/icons/save.svg",
			"admin/icons/graph-down.svg",
			"admin/icons/cash.svg",
			"admin/icons/calendar.svg",
			"admin/icons/cake.svg",
			"admin/icons/list.svg",
			"admin/icons/toggles.svg",
		); err != nil {
			panic(err)
		}

		iconHTML = icons.DefsHTML()
		AdminSite.Route.Use(AppMiddleware)

		// First initialize routes which do not require authentication
		AdminSite.Route.Get(
			"login/", http.HandlerFunc(loginHandler),
			"login", // admin:login
		)
		AdminSite.Route.Post(
			"login/", http.HandlerFunc(loginHandler),
			"login", // admin:login
		)

		AdminSite.Route.Get(
			"logout/", http.HandlerFunc(logoutHandler),
			"logout", // admin:logout
		)

		AdminSite.Route.Get(
			"relogin/", http.HandlerFunc(reloginHandler),
			"relogin", // admin:relogin
		)

		// Add authentication/administrator middleware to all subsequent routes added
		AdminSite.Route.Use(
			RequiredMiddleware,
		)

		AdminSite.Route.Get(
			"", views.Serve(HomeHandler), "home",
		)

		AdminSite.Route.Get(
			"search/", views.Serve(SearchView),
			"search", // admin:search
		)

		var hooks = goldcrest.Get[RegisterRouteHookFunc](RegisterRouteHook)
		for _, hook := range hooks {
			hook(AdminSite, AdminSite.Route)
		}

		// Keep the dynamic route names, default fallbacks, and model extension hooks.
		var baseApps = AdminSite.Route.Handle(
			mux.ANY, "apps/<<app_name>>/",
			newAppHandler(AppHandler),
			"apps", // admin:apps
		)

		var baseModelsRoute = baseApps.Handle(
			mux.ANY, "<<model_name>>/",
			NewModelHandler("app_name", "model_name", ModelListHandler),
			"model", // admin:apps:model
		)

		baseModelsRoute.Handle(
			mux.ANY, "add/",
			NewModelHandler("app_name", "model_name", ModelAddHandler),
			"add", // admin:apps:model:add
		)

		baseModelsRoute.Handle(
			mux.ANY, "edit/<<model_id>>/",
			NewInstanceHandler("app_name", "model_name", "model_id", ModelEditHandler),
			"edit", // admin:apps:model:edit
		)

		baseModelsRoute.Handle(
			mux.ANY, "delete/<<model_id>>/",
			NewInstanceHandler("app_name", "model_name", "model_id", ModelDeleteHandler),
			"delete", // admin:apps:model:delete
		)

		baseModelsRoute.Handle(
			mux.ANY, "delete/",
			NewModelHandler("app_name", "model_name", ModelBulkDeleteHandler),
			"bulk_delete", // admin:apps:model:bulk_delete
		)

		hooks = goldcrest.Get[RegisterRouteHookFunc](AdminModelHookRegisterRoute)
		for _, hook := range hooks {
			hook(AdminSite, baseModelsRoute)
		}

		// Register all custom app URLs to the extension route
		for front := AdminSite.Apps.Front(); front != nil; front = front.Next() {
			front.Value.BuildRouting(AdminSite.Route, AdminSite)

			ext := AdminSite.Route.Get("/ext", nil, "extra")
			route := ext.Get(fmt.Sprintf("/%s", front.Value.Name), nil, front.Value.Name)
			for head := front.Value.Models.Front(); head != nil; head = head.Next() {
				if head.Value.URLBuilders != nil {
					modelsRoute := route.Get(fmt.Sprintf("/%s", head.Value.GetName()), nil, head.Value.GetName())
					if err := httputils.BuildRouting[mux.Multiplexer](modelsRoute, head.Value.URLBuilders, head.Value); err != nil {
						panic(fmt.Errorf("failed to build routes for chooser of %T: %w", head.Value.Model, err))
					}
				}
			}
		}

		for front := AdminSite.Apps.Front(); front != nil; front = front.Next() {
			front.Value.OnReady(AdminSite)
		}

		// Mark the admin site as ready
		AdminSite.ready.Store(true)

		return nil
	}

	static.AddFS(staticFS, filesystem.MatchAnd(
		filesystem.MatchPrefix("admin/"),
		filesystem.MatchOr(
			filesystem.MatchExt(".css"),
			filesystem.MatchExt(".js"),
			filesystem.MatchExt(".png"),
			filesystem.MatchExt(".jpg"),
			filesystem.MatchExt(".jpeg"),
			filesystem.MatchExt(".svg"),
			filesystem.MatchExt(".gif"),
			filesystem.MatchExt(".ico"),
		),
	))

	static.AddFS(
		// telepath.TelepathJS,
		filesystem.Sub(telepath.TelepathJS, "static"),
		filesystem.MatchPrefix("telepath/"),
	)

	AdminSite.TemplateConfig = &tpl.Config{
		AppName: "admin",
		FS:      tplFS,
		Bases: []string{
			"admin/skeleton.tmpl",
			"admin/messages.tmpl",
			"admin/base.tmpl",
		},
		Matches: filesystem.MatchAnd(
			filesystem.MatchPrefix("admin/"),
			filesystem.MatchOr(
				filesystem.MatchExt(".tmpl"),
			),
		),
		Funcs: template.FuncMap{
			"string": attrs.ToString,
			"icons": func() template.HTML {
				return iconHTML
			},
			"icon": func(name string, attrs ...string) template.HTML {
				if len(attrs)%2 != 0 {
					except.RaiseInternalServerError(
						"Invalid attributes for icon %q, attributes must be in pairs",
						name, attrs,
					)
				}

				defer func() {
					if r := recover(); r != nil {
						logger.Errorf(
							"Failed to render icon %q: %v: %s",
							name, r, debug.Stack(),
						)
					}
				}()

				var m = make(map[string]string)
				for i := 0; i < len(attrs); i += 2 {
					m[attrs[i]] = attrs[i+1]
				}

				var buf = new(bytes.Buffer)
				var cmp = icons.Icon(name, m)
				cmp.Render(context.Background(), buf)
				return template.HTML(buf.String())
			},
			"menu": func(r *http.Request) template.HTML {
				var m = &menu.Menu{
					ID:          "sidebar-menu",
					ItemClasses: []string{"sidebar-menu-item"},
				}
				var menuItems = cmpts.NewItems[menu.MenuItem]()
				var hooks = goldcrest.Get[RegisterMenuItemHookFunc](RegisterMenuItemHook)
				for _, hook := range hooks {
					hook(r, AdminSite, menuItems)
				}
				m.Items = menuItems.All()
				var buf = new(bytes.Buffer)
				m.Component().Render(r.Context(), buf)
				return template.HTML(buf.String())
			},
			"footer_menu": func(r *http.Request) template.HTML {
				var m = &menu.Menu{
					ItemClasses: []string{"sidebar-menu-item"},
				}
				var menuItems = cmpts.NewItems[menu.MenuItem]()
				var hooks = goldcrest.Get[RegisterFooterMenuItemHookFunc](RegisterFooterMenuItemHook)
				for _, hook := range hooks {
					hook(r, AdminSite, menuItems)
				}
				m.Items = menuItems.All()
				var buf = new(bytes.Buffer)
				m.Component().Render(r.Context(), buf)
				return template.HTML(buf.String())
			},
			"script_hook_output": func() media.Media {
				var hooks = goldcrest.Get[RegisterMediaHookFunc](RegisterGlobalMediaHook)
				var m media.Media = media.NewMedia()
				for _, hook := range hooks {
					var hook_m = hook(AdminSite)
					if hook_m != nil {
						m = m.Merge(hook_m)
					}
				}
				return m
			},
		},
	}

	tpl.RequestFuncs(func(r *http.Request) template.FuncMap {
		return template.FuncMap{
			"getCookie": func(name string) string {
				var cookie, err = r.Cookie(name)
				if err != nil {
					return ""
				}
				return cookie.Value
			},
			"templ": func(obj any) (html template.HTML, err error) {
				var buf = new(bytes.Buffer)
				switch v := obj.(type) {
				case components.Component:
					err = v.Render(r.Context(), buf)
				case func(ctx context.Context, w io.Writer) error:
					err = v(r.Context(), buf)
				}
				return template.HTML(buf.String()), err
			},
		}
	})

	return AdminSite
}

func (a *AdminApplication) Check(ctx context.Context, settings django.Settings) []checks.Message {
	var messages = a.AppConfig.Check(ctx, settings)

	for head := a.Apps.Front(); head != nil; head = head.Next() {

		var app = head.Value
		if !nameRegex.MatchString(app.Name) {
			messages = append(messages, checks.Criticalf(
				"admin.app_name_invalid",
				"App name does not match regex %v", app.Name,
				"",
				nameRegex,
			))
		}

		var _, ok = djangoapps.GetAppForName(app.Name)
		if !ok {
			messages = append(messages, checks.Criticalf(
				"admin.app_not_registered",
				"App %q is not registered in django.Global.Apps",
				nil, "",
				app.Name,
			))
		}

		for front := app.Models.Front(); front != nil; front = front.Next() {
			var implementsSave, implementsDelete = models.ImplementsMethods(front.Value.Model)
			if !implementsSave || !implementsDelete {
				//logger.Warnf(
				//	"Model %q is not fully implemented, canSave: %t, canDelete: %t",
				//	front.Value.GetName(), implementsSave, implementsDelete,
				//)
				messages = append(messages, checks.Warningf(
					"admin.model_not_fully_implemented",
					"Model %q is not fully implemented, canSave: %t, canDelete: %t",
					front.Value.Model,
					"Implement both models.ContextSaver and models.ContextDeleter interfaces to"+
						" avoid issues with saving or deleting instances of this model.",
					front.Value.GetName(), implementsSave, implementsDelete,
				))
			}

			messages = append(
				messages,
				front.Value.Check(ctx, app)...,
			)
		}
	}
	return messages
}

func (a *AdminApplication) SearchableModels(r *http.Request) []*searches.SearchOptions {
	var search = make([]*searches.SearchOptions, 0)
	for front := a.Apps.Front(); front != nil; front = front.Next() {
		var app = front.Value
		for modelFront := app.Models.Front(); modelFront != nil; modelFront = modelFront.Next() {
			var model = modelFront.Value
			if model.ListView.Search != nil && model.ListView.Search.CanSearch(r) {

				s := model.ListView.Search
				setupSearchWithModel(r, s, model)
				search = append(search, s)
			}
		}
	}

	return search
}

func setupSearchWithModel(r *http.Request, s *searches.SearchOptions, model *ModelDefinition) {
	if s.ContentType() != nil {
		return
	}

	if s.Model == nil {
		s.Model = model.Model
	}
	if s.PerPage == 0 {
		s.PerPage = int(model.ListView.PerPage)
	}
	if len(s.ListFields) == 0 {
		s.ListFields = model.ListView.Fields
	}
	if s.Order == 0 {
		s.Order = model.App().Options.MenuOrder
	}

	app := model.App()
	if s.GetEditLink == nil {
		s.GetEditLink = func(req *http.Request, id any) string {
			return django.Reverse(
				"admin:apps:model:edit",
				app.Name,
				model.GetName(),
				attrs.ToString(id),
			)
		}
	}
	if s.PluralLabel == nil {
		s.PluralLabel = model.PluralLabel
	}
	if s.QuerySet == nil && model.ListView.GetQuerySet != nil {
		s.QuerySet = func(req *http.Request) *queries.QuerySet[attrs.Definer] {
			return model.ListView.GetQuerySet(r, AdminSite, app, model)
		}
	}
	if s.GetList == nil && model.ListView.GetList != nil {
		s.GetList = func(b *searches.BoundSearchView, list []attrs.Definer, columns []list.ListColumn[attrs.Definer]) (StringRenderer, error) {
			return model.ListView.GetList(r, AdminSite, app, model, list)
		}
	}
	if s.GetColumn == nil {
		s.GetColumn = func(ctx context.Context, opts *searches.SearchOptions, field string) list.ListColumn[attrs.Definer] {
			return model.GetColumn(ctx, model.ListView, field)
		}
	}
	if len(s.Prefetch.PrefetchRelated) == 0 {
		s.Prefetch.PrefetchRelated = model.ListView.Prefetch.PrefetchRelated
	}
	if len(s.Prefetch.SelectRelated) == 0 {
		s.Prefetch.SelectRelated = model.ListView.Prefetch.SelectRelated
	}
	if s.AllowEdit == nil {
		s.AllowEdit = func(req *http.Request) bool {
			return !model.DisallowEdit
		}
	}
}

func newHandler(handler func(w http.ResponseWriter, r *http.Request)) http.Handler {
	return http.HandlerFunc(handler)
}

func NewInstanceHandler(appnameVar, modelVar, idVar string, handler func(w http.ResponseWriter, req *http.Request, adminSite *AdminApplication, app *AppDefinition, model *ModelDefinition, instance attrs.Definer)) http.Handler {
	return newHandler(func(w http.ResponseWriter, req *http.Request) {
		var (
			vars      = mux.Vars(req)
			appName   = vars.Get(appnameVar)
			modelName = vars.Get(modelVar)
			modelID   = vars.Get(idVar)
		)

		if modelName == "" || appName == "" || modelID == "" {
			except.Fail(http.StatusBadRequest, "App, Model name and Model ID is required")
			return
		}

		var app, ok = AdminSite.Apps.Get(appName)
		if !ok {
			except.Fail(http.StatusBadRequest, "App not found")
			return
		}

		model, ok := app.modelsByName[modelName]
		if !ok {
			except.Fail(http.StatusBadRequest, "Model %q not found", modelName)
			return
		}

		var instance, err = model.GetInstance(req.Context(), modelID)
		if err != nil {
			except.Fail(
				http.StatusInternalServerError,
				"Failed to get instance: %s", err,
			)
			return
		}

		handler(w, req, AdminSite, app, model, instance)
	})
}

func NewModelHandler(appnameVar, modelVar string, handler func(w http.ResponseWriter, r *http.Request, adminSite *AdminApplication, app *AppDefinition, model *ModelDefinition), fail ...func(w http.ResponseWriter, r *http.Request, msg string)) http.Handler {
	if len(fail) == 0 {
		fail = append(fail, func(w http.ResponseWriter, r *http.Request, msg string) {
			Home(w, r, msg)
		})
	}

	if len(fail) > 1 {
		assert.Fail("NewModelHandler: too many fail functions provided, only one is allowed")
		return nil
	}

	return newHandler(func(w http.ResponseWriter, req *http.Request) {
		var (
			vars      = mux.Vars(req)
			appName   = vars.Get(appnameVar)
			modelName = vars.Get(modelVar)
		)

		if modelName == "" || appName == "" {
			fail[0](w, req, "App and Model name is required")
			return
		}

		var app, ok = AdminSite.Apps.Get(appName)
		if !ok {
			fail[0](w, req, "App not found")
			return
		}

		model, ok := app.modelsByName[modelName]
		if !ok {
			fail[0](w, req, "Model not found")
			return
		}

		handler(w, req, AdminSite, app, model)
	})
}

func newAppHandler(handler func(w http.ResponseWriter, r *http.Request, adminSite *AdminApplication, app *AppDefinition)) http.Handler {
	return newHandler(func(w http.ResponseWriter, req *http.Request) {
		var vars = mux.Vars(req)
		var appName = vars.Get("app_name")

		if appName == "" {
			except.Fail(http.StatusBadRequest, "App name is required")
			return
		}

		var app, ok = AdminSite.Apps.Get(appName)
		if !ok {
			except.Fail(http.StatusBadRequest, "App not found")
			return
		}

		handler(w, req, AdminSite, app)
	})
}
