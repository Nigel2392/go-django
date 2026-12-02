package admin2

import (
	"fmt"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin/searches"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
)

func SearchView(a *Admin) *searches.SearchView {
	return &searches.SearchView{
		AllowedMethods:  []string{http.MethodGet},
		BaseTemplateKey: a.name,
		TemplateName:    "admin/views/search.tmpl",
		FailURL: func(r *http.Request) string {
			return django.Reverse(fmt.Sprintf("%s:home", a.name))
		},
		GetSearchOption: func(r *http.Request, cTypeName string) *searches.SearchOptions {
			cType := contenttypes.DefinitionForType(cTypeName)
			app, ok := djangoapps.GetAppForModel(cType.Object())
			if !ok {
				return nil
			}

			model := a.FindDefinition(app.Name(), cType.ContentType().Model())

			if model == nil {
				return nil
			}

			searchable, ok := model.(SearchableModel)
			if !ok {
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
