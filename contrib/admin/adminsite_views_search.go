package admin

import (
	"fmt"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/go-django/src/views"
)

func SearchView(a *Admin) *searches.SearchView {
	return &searches.SearchView{
		BaseView: views.BaseView{
			AllowedMethods:  []string{http.MethodGet},
			BaseTemplateKey: a.name,
			TemplateName:    "admin/views/search.tmpl",
		},
		HasEditPermission: func(r *http.Request, v *searches.BoundSearchView, opts *searches.SearchOptions) bool {
			// Verify the model supports edit URLs and the user has object-level edit permission before showing search edit links.
			if opts == nil || opts.Model == nil {
				return false
			}
			return a.CanModelURL(opts.Model, URL_EDIT) &&
				permissions.HasObjectPermission(r, opts.Model, fmt.Sprintf("%s:edit", a.name))
		},
		SearchURL: func(r *http.Request) string {
			return a.Reverse("search")
		},
		FailURL: func(r *http.Request) string {
			return a.Reverse("home")
		},
		GetSearchOption: func(r *http.Request, cTypeName string) *searches.SearchOptions {
			cType := contenttypes.DefinitionForType(cTypeName)
			if cType == nil {
				return nil
			}
			app, ok := djangoapps.GetAppForModel(cType.Object())
			if !ok {
				return nil
			}

			model := a.FindDefinition(cType.ContentType().Model(), app.Name())
			if model == nil {
				return nil
			}

			searchable, ok := model.(SearchableModel)
			if !ok {
				return nil
			}

			// Deny search options for models the user cannot list to prevent unauthorized search access.
			if !permissions.HasObjectPermission(r, model.GetObject(), fmt.Sprintf("%s:view_list", a.name)) {
				return nil
			}

			return searchable.SearchOptions(r)
		},
		GetSearchOptions: func(r *http.Request) []*searches.SearchOptions {
			return a.SearchableModels(r)
		},
		SetupOptions: func(r *http.Request, opts *searches.SearchOptions) error {
			return nil
		},
		GetContext: func(r *http.Request, v *searches.BoundSearchView) ctx.ContextWithRequest {
			var context = a.NewContext(r, nil)
			var contextPage = PageOptions{
				TitleFn: trans.S(
					"Search %s", v.Search.PluralLabel(r.Context()),
				),
			}
			context.SetPage(contextPage)
			return context
		},
	}
}
