package admin

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/a-h/templ"
)

// SearchMenuItem renders the global search input in the admin sidebar menu.
type SearchMenuItem struct {
	Request     *http.Request
	Site        *Admin
	Placeholder string
}

func (s *SearchMenuItem) Order() int {
	return 0
}

func (s *SearchMenuItem) IsShown() bool {
	// Guard against a nil Request before querying searchable models to prevent nil-pointer dereferences.
	if s.Site == nil || s.Request == nil {
		return false
	}
	var searchableModels = s.Site.SearchableModels(s.Request)
	return len(searchableModels) > 0
}

func (s *SearchMenuItem) Name() string {
	return "search"
}

func (s *SearchMenuItem) Component() templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		var depthStr = templ.EscapeString(strconv.FormatInt(menu.GetMenuDepthValue(ctx), 10))
		var placeholder = templ.EscapeString(s.Placeholder)

		var searchURL string
		if s.Site != nil {
			searchURL = templ.EscapeString(s.Site.Reverse("search"))
		}

		_, err := fmt.Fprintf(
			w,
			`<form method="get" action="%s" class="menu-item-content search-menu-item" data-depth="%s">`+
				`<button type="submit" class="menu-item-logo menu-button" aria-label="%s">`+
				`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" class="icon" fill="currentColor" viewBox="0 0 16 16">`+
				`<path d="M11.742 10.344a6.5 6.5 0 1 0-1.397 1.398h-.001q.044.06.098.115l3.85 3.85a1 1 0 0 0 1.415-1.414l-3.85-3.85a1 1 0 0 0-.115-.1zM12 6.5a5.5 5.5 0 1 1-11 0 5.5 5.5 0 0 1 11 0"></path>`+
				`</svg>`+
				`</button>`+
				`<div class="menu-item-search-form menu-item-label" data-depth="%s">`+
				`<input type="text" name="global-search" class="menu-item-search-input" placeholder="%s" aria-label="%s" autocomplete="off"> `+
				`<span class="visually-hidden">%s</span>`+
				`</div>`+
				`</form>`,
			searchURL,
			depthStr,
			placeholder,
			depthStr,
			placeholder,
			placeholder,
			placeholder,
		)
		return err
	})
}
