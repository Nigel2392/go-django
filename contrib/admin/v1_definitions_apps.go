package admin

import (
	"context"
	"fmt"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/builder"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
	"github.com/a-h/templ"
	"github.com/elliotchance/orderedmap/v2"
)

var (
	_ App = (*AppDefinition)(nil)
	_ App = (*AppOptions)(nil)
)

type AppOptions struct {
	Name string

	// RegisterToAdminMenu allows for registering this app to the admin menu by default.
	RegisterToAdminMenu any

	// FullAdminMenu allows for always displaying the full admin menu for this app.
	//
	// Otherwise, if the app only has one model, it will be displayed directly in the admin menu.
	FullAdminMenu bool

	// EnableIndexView allows for enabling the index view for this app.
	//
	// If this is disabled, only a main sub-menu item will be created, but not for the index view.
	EnableIndexView bool

	// Applabel must return a human readable label for the app.
	AppLabel func(ctx context.Context) string

	// AppDescription must return a human readable description of this app.
	AppDescription func(ctx context.Context) string

	// MenuLabel must return a human readable label for the menu, this is how the app's name will appear in the admin's navigation.
	MenuLabel func(ctx context.Context) string

	// MenuOrder is the order in which the app will appear in the admin's navigation.
	MenuOrder int

	// MenuIcon must return a string representing the icon to use for the menu.
	//
	// This should be a HTML element, I.E. "<svg>...</svg>".
	MenuIcon func() string

	// MediaFn must return a media.Media object that will be used for this app.
	//
	// It will always be included in the admin's media.
	MediaFn func() media.Media

	// A custom index view for the app.
	//
	// This will override the default index view for the app.
	IndexView func(adminSite *Admin, app App) views.View

	_def *AppDefinition
}

func (o *AppOptions) def() *AppDefinition {
	if o._def == nil {
		o._def = &AppDefinition{
			Name:    o.Name,
			Options: *o,
		}
	}
	return o._def
}

func (o *AppOptions) GetName() string                         { return o.def().GetName() }
func (o *AppOptions) GetLabel(ctx context.Context) string       { return o.def().GetLabel(ctx) }
func (o *AppOptions) GetDescription(ctx context.Context) string { return o.def().GetDescription(ctx) }
func (o *AppOptions) GetMenuItem(r *http.Request) menu.MenuItem { return o.def().GetMenuItem(r) }
func (o *AppOptions) Register(opts ModelConfigOrModel) (Model, error) {
	return o.def().Register(opts)
}
func (o *AppOptions) OnRegister(admin *Admin) error { return o.def().OnRegister(admin) }
func (o *AppOptions) OnReady(admin *Admin) error    { return o.def().OnReady(admin) }
func (o *AppOptions) CanBuildURL() bool             { return o.def().CanBuildURL() }
func (o *AppOptions) BuildURL(sb builder.Builder)   { o.def().BuildURL(sb) }
func (o *AppOptions) BuildRouting(rt mux.Multiplexer) { o.def().BuildRouting(rt) }

type AppDefinition struct {
	Name    string
	Options AppOptions
	Models  *orderedmap.OrderedMap[
		string, *ModelDefinition[attrs.Definer],
	]
	Routing      func(mux.Multiplexer)
	ModelsByName map[string]*ModelDefinition[attrs.Definer]

	admin        *Admin
	adminModels *orderedmap.OrderedMap[string, Model]
}

func (a *AppDefinition) GetName() string {
	return a.Name
}

func (a *AppDefinition) Label(ctx context.Context) string {
	if a.Options.AppLabel != nil {
		return a.Options.AppLabel(ctx)
	}
	return a.Name
}

func (a *AppDefinition) GetLabel(ctx context.Context) string {
	return a.Label(ctx)
}

func (a *AppDefinition) Description(ctx context.Context) string {
	if a.Options.AppDescription != nil {
		return a.Options.AppDescription(ctx)
	}
	return ""
}

func (a *AppDefinition) GetDescription(ctx context.Context) string {
	return a.Description(ctx)
}

func (a *AppDefinition) GetMenuItem(r *http.Request) menu.MenuItem {
	switch v := a.Options.RegisterToAdminMenu.(type) {
	case nil:
		return nil
	case bool:
		if !v {
			return nil
		}
	}

	var label string
	if a.Options.MenuLabel != nil {
		label = a.Options.MenuLabel(r.Context())
	} else {
		label = a.Name
	}

	var logo templ.Component
	if a.Options.MenuIcon != nil {
		logo = templ.Raw(a.Options.MenuIcon())
	}

	var hidden bool
	if a.admin != nil {
		hidden = !permissions.HasPermission(r, a.admin.Permission(PERM_VIEW_APP, a.Name))
	}

	var menuItem = &menu.SubmenuItem{
		ItemName: a.Name,
		Label:    label,
		Logo:     logo,
		Ordering: a.Options.MenuOrder,
		Hidden:   hidden,
		Menu: &menu.Menu{
			Items: make([]menu.MenuItem, 0),
		},
	}

	if a.Options.EnableIndexView && a.admin != nil {
		menuItem.Menu.Items = append(menuItem.Menu.Items, &menu.Item{
			Label: label,
			// Propagate the app's hidden state to its index menu item so unauthorized users cannot see the link when the submenu collapses.
			Hidden: menuItem.Hidden,
			Link: func() string {
				return a.admin.Reverse(a.Name)
			},
		})
	}

	if a.adminModels != nil {
		for entry := a.adminModels.Front(); entry != nil; entry = entry.Next() {
			if item := entry.Value.GetMenuItem(r); item != nil {
				menuItem.Menu.Items = append(menuItem.Menu.Items, item)
			}
		}
	} else if a.Models != nil {
		for entry := a.Models.Front(); entry != nil; entry = entry.Next() {
			if item := entry.Value.GetMenuItem(r); item != nil {
				menuItem.Menu.Items = append(menuItem.Menu.Items, item)
			}
		}
	}

	// Skip app menu hooks when the app is hidden so unauthorized users cannot see hook-injected menu items.
	if !menuItem.Hidden {
		for hook := range HOOK_TPL_APP_MENU.VariableIter(a.Name) {
			if hook == nil {
				continue
			}
			if items := hook(a.admin, r, a); len(items) > 0 {
				menuItem.Menu.Items = append(menuItem.Menu.Items, items...)
			}
		}
	}

	if len(menuItem.Menu.Items) == 1 && !a.Options.FullAdminMenu {
		return menuItem.Menu.Items[0]
	}
	return menuItem
}

func (a *AppDefinition) CanBuildURL() bool {
	return true
}

func (a *AppDefinition) BuildURL(sb builder.Builder) {
	sb.WriteString(a.Name)
}

func (a *AppDefinition) BuildRouting(rt mux.Multiplexer) {
	var appHandler http.Handler
	if a.Options.EnableIndexView {
		var customHandler http.Handler
		if a.Options.IndexView != nil {
			customHandler = views.Serve(a.Options.IndexView(a.admin, a))
		}
		appHandler = views.Serve(AdminAppIndexView{
			Admin:  a.admin,
			App:    a,
			Handle: customHandler,
		})
	}

	appRoute := rt.Handle(
		mux.ANY,
		fmt.Sprintf("/apps/%s/", a.Name),
		appHandler,
		a.Name,
	)

	if a.adminModels != nil {
		for entry := a.adminModels.Front(); entry != nil; entry = entry.Next() {
			entry.Value.BuildRouting(appRoute)
		}
	} else if a.Models != nil {
		for entry := a.Models.Front(); entry != nil; entry = entry.Next() {
			entry.Value.BuildRouting(appRoute)
		}
	}

	if a.Routing != nil {
		a.Routing(appRoute)
	}
}

func (a *AppDefinition) Register(opts ModelConfigOrModel) (model Model, err error) {
	if a.adminModels == nil {
		a.adminModels = orderedmap.NewOrderedMap[string, Model]()
	}
	if a.Models == nil {
		a.Models = orderedmap.NewOrderedMap[string, *ModelDefinition[attrs.Definer]]()
	}
	if a.ModelsByName == nil {
		a.ModelsByName = make(map[string]*ModelDefinition[attrs.Definer])
	}

	switch opts := opts.(type) {
	case ModelConfig:
		model, err = opts.Bind(a.admin, a)
	case Model:
		model = opts
	default:
		err = errors.TypeMismatch.Wrapf(
			"model %T must be of type Model or ModelConfig", opts,
		)
	}

	if err != nil {
		return nil, errors.Wrapf(err,
			"error during Register in app %q: %T",
			a.GetName(), opts,
		)
	}

	modelViewEmbedders.Register(model)

	a.adminModels.Set(model.GetName(), model)
	if md := unwrapModelDefinition(model); md != nil {
		a.Models.Set(md.ContentType().Model(), md)
		a.ModelsByName[md.GetName()] = md
	}

	return model, nil
}

func (a *AppDefinition) OnRegister(admin *Admin) error {
	a.admin = admin
	return nil
}

func (a *AppDefinition) OnReady(admin *Admin) error {
	a.admin = admin
	if a.Options.MediaFn != nil {
		mediaFn := a.Options.MediaFn
		HOOK_TPL_MEDIA.RegisterHook(0, func(s *Admin, _ *http.Request) media.Media {
			if s != admin {
				return nil
			}
			return mediaFn()
		})
	}
	return nil
}
