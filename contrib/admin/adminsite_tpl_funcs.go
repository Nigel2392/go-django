package admin

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"net/http"
	"runtime/debug"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/icons"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/forms/media"
)

func (a *Admin) templateFuncs() template.FuncMap {

	firstInit()
	iconHTML := icons.DefsHTML()

	return template.FuncMap{
		"string": attrs.ToString,
		"icons": func() template.HTML {
			return iconHTML
		},
		"icon": func(name string, attrPairs ...string) template.HTML {
			if len(attrPairs)%2 != 0 {
				except.RaiseInternalServerError(
					"Invalid attributes for icon %q, attributes must be in pairs",
					name, attrPairs,
				)
			}

			defer func() {
				if r := recover(); r != nil {
					logger.Errorf(context.Background(),

						"Failed to render icon %q: %v: %s",
						name, r, debug.Stack(),
					)
				}
			}()

			var attrMap = make(map[string]string)
			for i := 0; i < len(attrPairs); i += 2 {
				attrMap[attrPairs[i]] = attrPairs[i+1]
			}

			var buf = new(bytes.Buffer)
			var cmp = icons.Icon(name, attrMap)
			cmp.Render(context.Background(), buf)
			return template.HTML(buf.String())
		},
		"menu": func(r *http.Request) template.HTML {
			var m = &menu.Menu{
				ID:          "sidebar-menu",
				ItemClasses: []string{"sidebar-menu-item"},
			}
			var menuItems = components.NewItems[menu.MenuItem]()
			for hook := range HOOK_TPL_MAIN_MENU.Iter {
				hook(a, r, menuItems)
			}
			for front := a.apps.Front(); front != nil; front = front.Next() {
				if item := front.Value.app.GetMenuItem(r); item != nil {
					menuItems.Append(item)
				}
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
			for hook := range HOOK_TPL_FOOTER_MENU.Iter {
				hook(a, r, menuItems)
			}
			m.Items = menuItems.All()
			var buf = new(bytes.Buffer)
			m.Component().Render(r.Context(), buf)
			return template.HTML(buf.String())
		},
		"script_hook_output": func(r *http.Request) media.Media {
			var m media.Media = media.NewMedia()
			for hook := range HOOK_TPL_MEDIA.Iter {
				var hookM = hook(a, r)
				if hookM != nil {
					m = m.Merge(hookM)
				}
			}
			return m
		},
		"admin_url": func(name string, args ...any) string {
			return a.Reverse(name, args...)
		},
		"model_url": func(model any, viewName string, args ...any) string {
			u, impl, err := a.ModelURL(model, viewName, args...)
			if !impl || err != nil {
				return ""
			}
			return u
		},
		"can_model_url": func(model any, viewName string) bool {
			return a.CanModelURL(model, viewName)
		},
		"admin_perm": func(perm string) string {
			return a.Permission(perm)
		},
		"typestring": func(obj any) string {
			switch o := obj.(type) {
			case Model:
				return o.ContentType().ShortTypeName()
			case attrs.Definer:
				return contenttypes.NewContentType(o).ShortTypeName()
			case nil:
				return ""
			default:
				return fmt.Sprintf("%T", obj)
			}
		},
	}
}
