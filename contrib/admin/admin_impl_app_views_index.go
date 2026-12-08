package admin

import (
	"net/http"

	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/views"
)

type AdminAppIndexView struct {
	Permissions []string
	Admin       *Admin
	App         App
	Handle      http.Handler
}

func (AdminAppIndexView) ServeXXX(http.ResponseWriter, *http.Request) {}

// Methods restricts the app index view to GET requests so unsupported HTTP methods are rejected.
func (AdminAppIndexView) Methods() []string {
	return []string{http.MethodGet}
}

func (v AdminAppIndexView) Bind(http.ResponseWriter, *http.Request) (views.View, error) {
	return &adminAppIndexView{
		AllowedMethods:  []string{http.MethodGet},
		BaseTemplateKey: v.Admin.name,
		TemplateName:    "admin/views/apps/index.tmpl",
		permissions:     v.Permissions,
		adminSite:       v.Admin,
		handle:          v.Handle,
		app:             v.App,
	}, nil
}

type adminAppIndexView struct {
	views.BaseView
	permissions []string
	adminSite   *Admin
	handle      http.Handler
	app         App
}

func (v *adminAppIndexView) Setup(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
	// Enforce configured or default view_app permissions before serving the app index to prevent unauthorized access.
	var perms = v.permissions
	if len(perms) == 0 {
		perms = []string{v.adminSite.Permission(PERM_VIEW_APP, v.app.GetName())}
	}
	if !permissions.HasPermission(r, perms...) {
		v.adminSite.Redirects.Login(w, r, r.URL.Path)
		return nil, nil
	}
	// Reject non-GET requests directly in Setup so handlers invoked outside the router still enforce method restrictions.
	if r.Method != http.MethodGet {
		except.Fail(http.StatusMethodNotAllowed, "Method not allowed")
		return nil, nil
	}
	if v.handle != nil {
		v.handle.ServeHTTP(w, r)
		return nil, nil
	}
	return w, r
}

func (v *adminAppIndexView) GetContext(r *http.Request) (ctx.Context, error) {
	var node, ok = v.adminSite.apps.Get(v.app.GetName())
	if !ok {
		except.Fail(
			http.StatusInternalServerError,
			"app %q not registered, this really shouldn't happen...",
			v.app.GetName(),
		)
	}

	// Only include models the user has list permission for via the model's PermissionTester so restricted model names are not leaked.
	var modelNames = make([]string, 0, node.modelsByType.Len())
	for front := node.modelsByType.Front(); front != nil; front = front.Next() {
		if !front.Value.PermissionTester().HasPermission(r, PERM_VIEW_LIST) {
			continue
		}
		modelNames = append(modelNames, front.Value.GetLabel(r.Context()))
	}

	var components = make([]AdminPageComponent, 0)
	for hook := range HOOK_TPL_APP_COMPONENTS.VariableIter(v.app.GetName()) {
		var component = hook(v.adminSite, r, v.app)
		if component != nil {
			components = append(components, component)
		}
	}

	sortComponents(components)

	var context = v.adminSite.NewContext(
		r, nil,
	)

	context.SetPage(PageOptions{
		TitleFn:    v.app.GetLabel,
		SubtitleFn: v.app.GetDescription,
		MediaFn: func() media.Media {
			var appMedia media.Media = media.NewMedia()
			for _, component := range components {
				var m = component.Media()
				if m != nil {
					appMedia = appMedia.Merge(m)
				}
			}
			return appMedia
		},
	})

	context.Set("app", v.app)
	context.Set("models", modelNames)
	context.Set("components", components)
	return context, nil
}
