package admin2

import (
	"context"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/mux/v2"
)

type ModelConfig interface {
	Bind(App) (Model, error)
}

type Model interface {
	App() App
	GetName() string
	GetLabel(context.Context) string
	GetPluralLabel(context.Context) string
	GetObject() attrs.Definer
	GetMenuItem(*http.Request) menu.MenuItem
	ContentType() contenttypes.ContentType
	BuildRouting(mux.Multiplexer)
}

type App interface {
	GetName() string
	GetLabel(ctx context.Context) string
	GetDescription(ctx context.Context) string
	GetMenuItem(*http.Request) menu.MenuItem
	BuildRouting(mux.Multiplexer)
	Register(opts ModelConfig) (Model, error)
	OnRegister(*Admin) error
	OnReady(*Admin) error
}

type OnRegisterModel interface {
	Model
	OnRegister(App)
}

type SearchableModel interface {
	Model
	SearchOptions(r *http.Request) *searches.SearchOptions
}

type CheckableModel interface {
	Model
	checks.Checker
}

type CheckableApp interface {
	App
	checks.Checker
}

//	var AdminSite = NewAdmin(
//		"admin", "/admin", Config{
//			HomeView:   HomeView,
//			SearchView: SearchView,
//		},
//	)
