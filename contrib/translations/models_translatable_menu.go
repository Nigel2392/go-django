package translations

import (
	"context"
	"net/http"

	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-telepath/telepath"
	"golang.org/x/text/language"
)

var _ telepath.AdapterGetter = (*TranslatableMenuFilter)(nil)

type TranslatableMenuFilter struct {
	QueryParam string
	Label      string
	Selected   string
	Options    []map[string]string
}

func (f *TranslatableMenuFilter) Adapter(ctx context.Context) telepath.Adapter {
	return &telepath.ObjectAdapter[*TranslatableMenuFilter]{
		JSConstructor: "django.translations.MenuLocaleFilter",
		GetJSArgs: func(ctx context.Context, obj *TranslatableMenuFilter) []interface{} {
			return []interface{}{
				obj.QueryParam,
				obj.Selected,
				obj.Options,
				map[string]interface{}{
					"label": obj.Label,
				},
			}
		},
	}
}

// TranslatableMixinMenuFilters supplies a telepath-packed locale <select> filter
// for treenode sidebar menus when more than one locale is configured.
func (t *TranslatableMixin[T]) TranslatableMixinMenuFilters(r *http.Request, model T, items *[]telepath.AdapterGetter) {
	locales, err := trans.ConfiguredLocales()
	if err != nil || len(locales) <= 1 {
		return
	}

	selectedTag, err := TagFromRequest("translatable_mixin_locale", r)
	if err != nil {
		selectedTag = LanguageTag(trans.DefaultLocale())
	}

	choices := LanguageChoices(r.Context(), locales)
	options := make([]map[string]string, 0, len(choices))
	for _, choice := range choices {
		options = append(options, map[string]string{
			"value": choice.Locale.String(),
			"label": choice.Label,
			"icon":  string(choice.Icon.HTML()),
		})
	}

	*items = append(*items, &TranslatableMenuFilter{
		QueryParam: "translatable_mixin_locale",
		Label:      trans.T(r.Context(), "Locale"),
		Selected:   language.Tag(selectedTag).String(),
		Options:    options,
	})
}
