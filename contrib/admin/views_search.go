package admin

import (
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin/searches"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
)

var SearchView = &searches.SearchView{
	AllowedMethods:  []string{http.MethodGet},
	BaseTemplateKey: BASE_KEY,
	TemplateName:    "admin/views/search.tmpl",
	HasEditPermission: func(r *http.Request, v *searches.BoundSearchView, opts *searches.SearchOptions) bool {
		return permissions.HasPermission(r, "admin:edit")
	},
	SearchURL: func(r *http.Request) string {
		return django.Reverse("admin:search")
	},
	FailURL: func(r *http.Request) string {
		return django.Reverse("admin:home")
	},
	GetSearchOption: func(r *http.Request, cTypeName string) *searches.SearchOptions {
		cType := contenttypes.DefinitionForType(cTypeName)
		model := FindDefinition(cType.ContentType().Model())

		if model == nil {
			return nil
		}

		return model.ListView.Search
	},
	GetSearchOptions: func(r *http.Request) []*searches.SearchOptions {
		return AdminSite.SearchableModels(r)
	},
	SetupOptions: func(r *http.Request, opts *searches.SearchOptions) error {
		setupSearchWithModel(r, opts, FindDefinition(opts.ContentType()))
		return nil
	},
	GetContext: func(r *http.Request, v *searches.BoundSearchView) ctx.ContextWithRequest {
		var context = NewContext(r, AdminSite, nil)
		var contextPage = PageOptions{
			TitleFn: trans.S(
				"Search %s", v.Search.PluralLabel(r.Context()),
			),
		}
		context.SetPage(contextPage)
		return context
	},
}
