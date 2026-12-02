package admin2

import (
	"context"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
)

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

type CheckableApp interface {
	App
	checks.Checker
}

type CheckableModel interface {
	Model
	checks.Checker
}

type OnRegisterModel interface {
	Model
	OnRegister(App)
}

type SearchableModel interface {
	Model
	SearchOptions(r *http.Request) *searches.SearchOptions
}

type ListableModel interface {
	Model
	ListView(*Admin, Model) ListView
}

type CreateableModel interface {
	Model
	CreateView(*Admin, Model) CreateView
}

type EditableModel interface {
	Model
	EditView(*Admin, Model) EditView
}

type DeleteableModel interface {
	Model
	DeleteView(*Admin, Model) DeleteView
}

type BulkDeleteableModel interface {
	Model
	BulkDeleteView(*Admin, Model) BulkDeleteView
}

type CRUDModel interface {
	ListableModel
	CreateableModel
	EditableModel
	DeleteableModel
	BulkDeleteableModel
}

type AdminView interface {
	views.View
	//	GetPageTitle() string
	//	GetPageSubtitle() string
	//	GetPageMedia() media.Media
	//	GetPageBreadCrumbs() []BreadCrumb
	//	GetPageActions() []Action
	//	GetPageSidePanels() *menu.SidePanels
	//	GetPageHeaderComponents() []templ.Component
}

type ListView interface {
	AdminView
}

type CreateView interface {
	AdminView
}

type EditView interface {
	AdminView
}

type DeleteView interface {
	AdminView
}

type BulkDeleteView interface {
	AdminView
}

//	var AdminSite = NewAdmin(
//		"admin", "/admin", Config{
//			HomeView:   HomeView,
//			SearchView: SearchView,
//		},
//	)
