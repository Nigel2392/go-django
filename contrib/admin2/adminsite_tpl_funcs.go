package admin2

import (
	"bytes"
	"context"
	"html/template"
	"net/http"
	"runtime/debug"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/icons"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/goldcrest"
)

func (a *Admin) templateFuncs() template.FuncMap {

	iconHTML := icons.DefsHTML()

	return template.FuncMap{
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
			var menuItems = components.NewItems[menu.MenuItem]()
			for hook := range HooksOf[HookTemplateMainMenu](ADMIN_TPL_MAIN_MENU) {
				hook(r, a, menuItems)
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
			var menuItems = components.NewItems[menu.MenuItem]()
			for hook := range HooksOf[HookTemplateFooterMenu](ADMIN_TPL_FOOTER_MENU) {
				hook(r, a, menuItems)
			}
			m.Items = menuItems.All()
			var buf = new(bytes.Buffer)
			m.Component().Render(r.Context(), buf)
			return template.HTML(buf.String())
		},
		"script_hook_output": func() media.Media {
			var hooks = goldcrest.Get[HookTemplateMedia](string(ADMIN_TPL_MEDIA))
			var m media.Media = media.NewMedia()
			for _, hook := range hooks {
				var hook_m = hook(a)
				if hook_m != nil {
					m = m.Merge(hook_m)
				}
			}
			return m
		},
	}
}
