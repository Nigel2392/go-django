package admin2

import (
	"fmt"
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

func (v AdminAppIndexView) Bind(http.ResponseWriter, *http.Request) (views.View, error) {
	return &adminAppIndexView{
		BaseView: views.BaseView{
			AllowedMethods:  []string{http.MethodGet},
			BaseTemplateKey: v.Admin.name,
			TemplateName:    "admin2/views/apps/index.tmpl",
		},
		permissions: v.Permissions,
		adminSite:   v.Admin,
		handle:      v.Handle,
		app:         v.App,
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
	if !permissions.HasPermission(r, fmt.Sprintf("%s:view_app:%s", v.adminSite.name, v.app.GetName())) {
		v.adminSite.Redirects.Login(w, r, r.URL.Path)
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

	var modelNames = make([]string, node.modelsByType.Len())
	var i = 0
	for front := node.modelsByType.Front(); front != nil; front = front.Next() {
		modelNames[i] = front.Value.GetLabel(r.Context())
		i++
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
