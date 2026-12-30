package admin

import (
	"context"
	"net/http"

	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
)

func init() {
	HOOK_HOME_COMPONENTS.RegisterHook(0, func(r *http.Request, a *Admin) AdminPageComponent {
		var boundPanels = make([]*boundDisplayPanel, 0)
		for fn := range HOOK_HOME_DISPLAY_PANELS.Iter {
			var panels = fn(r, a)
			for i, panel := range panels {
				if panel.IsShown != nil && !panel.IsShown(r) {
					continue
				}

				var count, err = panel.QuerySet(r).Count()
				if err != nil {
					logger.Errorf(r.Context(),

						"Error counting panel items for panel %d: %v", i, err)
					continue
				}

				var p = panel
				boundPanels = append(boundPanels, &boundDisplayPanel{
					DisplayPanel: &p,
					r:            r,
					count:        count,
				})
			}
		}

		if len(boundPanels) == 0 {
			return nil
		}

		return &homePageDisplayPanels{panels: boundPanels, r: r}
	})
}

func getTextFunc(text any, request *http.Request) func(ctx context.Context) string {
	switch t := text.(type) {
	case string:
		return func(ctx context.Context) string {
			return t
		}

	case trans.TranslateFunc:
		return t

	case func(ctx context.Context) string:
		return t

	case func(*http.Request) string:
		return func(ctx context.Context) string {
			return t(request)
		}
	}
	return nil
}

func HomeView(a *Admin) views.View {
	return &views.BaseView{
		AllowedMethods:  []string{http.MethodGet},
		BaseTemplateKey: a.name,
		TemplateName:    "admin/views/home.tmpl",
		GetContextFn: func(req *http.Request) (ctx.Context, error) {
			var context = a.NewContext(req, nil)
			var user = authentication.Retrieve(req)

			// Initialize / retrieve home page intro texts
			var pageTitle = djangoapps.CONFIG.Get[any](
				APPVAR_HOME_PAGE_TITLE,
				trans.S("Home"),
			)

			var pageSubtitle = djangoapps.CONFIG.Get[any](
				APPVAR_HOME_PAGE_SUBTITLE,
				func(r *http.Request) string {
					return trans.T(
						r.Context(),
						"Welcome to the Go-Django admin dashboard, %s!",
						attrs.ToString(user),
					)
				},
			)

			// Set up media files for the home page template
			var homeMedia media.Media = media.NewMedia()
			homeMedia.AddCSS(media.CSS(django.Static(
				"admin/css/home.css",
			)))

			// Initialize / retrieve the home page logo's static path
			var logo = djangoapps.CONFIG.Get[any](
				APPVAR_HOME_PAGE_LOGO_PATH,
				django.Static("admin/images/home_logo.png"),
			)
			var logoPath string
			switch t := logo.(type) {
			case string:
				logoPath = t
			case func() string:
				logoPath = t()
			case func(*http.Request) string:
				logoPath = t(req)
			}

			// Add home page breadcrumbs and actions
			var breadCrumbs = make([]BreadCrumb, 0)
			for hook := range HOOK_HOME_BREADCRUMBS.Iter {
				breadCrumbs = hook(req, a, breadCrumbs)
			}

			var actions = make([]Action, 0)
			for hook := range HOOK_HOME_ACTIONS.Iter {
				actions = hook(req, a, actions)
			}

			// Add custom home page components
			var components = make([]AdminPageComponent, 0)
			for hook := range HOOK_HOME_COMPONENTS.Iter {
				var component = hook(req, a)
				if component != nil {
					components = append(components, &componentWrapper{component})
				}
			}

			components = sortComponents(components)

			context.SetPage(PageOptions{
				TitleFn:     getTextFunc(pageTitle, req),
				SubtitleFn:  getTextFunc(pageSubtitle, req),
				BreadCrumbs: breadCrumbs,
				Actions:     actions,
				MediaFn: func() media.Media {
					for _, component := range components {
						var media = component.Media()
						if media != nil {
							homeMedia = homeMedia.Merge(media)
						}
					}
					return homeMedia
				},
			})

			// Order the components by their ordering
			context.Set("Components", components)

			if logoPath != "" {
				context.Set("LogoPath", logoPath)
			}

			return context, nil
		},
	}
}
