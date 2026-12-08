package admin

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/builder"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
	"github.com/a-h/templ"
	"github.com/elliotchance/orderedmap/v2"
)

type Application struct {
	Name            string
	Label           any
	Description     any
	MenuLabel       any
	MenuOrder       int
	MenuIcon        func(context.Context, io.Writer) error
	Routing         func(mux.Multiplexer, App)
	FullAdminMenu   bool
	EnableIndexView bool

	models *orderedmap.OrderedMap[string, Model]
	admin  *Admin
}

func (a *Application) GetName() string {
	return a.Name
}

func (a *Application) GetLabel(ctx context.Context) string {
	t, _ := trans.GetText(ctx, a.Label)
	return t
}

func (a *Application) GetDescription(ctx context.Context) string {
	t, _ := trans.GetText(ctx, a.Description)
	return t
}

func (a *Application) GetMenuItem(r *http.Request) menu.MenuItem {
	var menuLabel = a.MenuLabel
	if a.MenuLabel == nil {
		menuLabel = a.Label
	}

	if menuLabel == nil {
		menuLabel = trans.T(r.Context(), a.Name)
	}

	var logoFn templ.Component
	if a.MenuIcon != nil {
		logoFn = templ.ComponentFunc(a.MenuIcon)
	}

	var label, _ = trans.GetText(r.Context(), menuLabel)
	var menuItem = &menu.SubmenuItem{
		ItemName: a.Name,
		Label:    label,
		Logo:     logoFn,
		Ordering: a.MenuOrder,
		Hidden: !permissions.HasPermission(
			r, fmt.Sprintf("%s:view_app:%s", a.admin.name, a.Name),
		),
		Menu: &menu.Menu{
			Items: make([]menu.MenuItem, 0),
		},
	}

	if a.EnableIndexView {
		menuItem.Menu.Items = append(menuItem.Menu.Items, &menu.Item{
			Label: label,
			// Propagate the app's hidden state to its index menu item so unauthorized users cannot see the link when the submenu collapses.
			Hidden: menuItem.Hidden,
			Link: func() string {
				return a.admin.Reverse(a.Name)
			},
		})
	}

	if a.models != nil {
		for entry := a.models.Front(); entry != nil; entry = entry.Next() {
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

			var items = hook(a.admin, r, a)
			if len(items) == 0 {
				continue
			}

			menuItem.Menu.Items = append(menuItem.Menu.Items, items...)
		}
	}

	if len(menuItem.Menu.Items) == 1 && !a.FullAdminMenu {
		return menuItem.Menu.Items[0]
	} else {
		return menuItem
	}
}

func (a *Application) CanBuildURL() bool {
	return true
}

func (a *Application) BuildURL(sb builder.Builder) {
	sb.WriteString(a.Name)
}

func (a *Application) BuildRouting(rt mux.Multiplexer) {
	var appHandler http.Handler
	if a.EnableIndexView {
		appHandler = views.Serve(AdminAppIndexView{
			Admin: a.admin,
			App:   a,
		})
	}

	appRoute := rt.Handle(
		mux.ANY,                          // method
		fmt.Sprintf("/apps/%s/", a.Name), // route
		appHandler,                       // handler
		a.Name,                           // name
	)

	if a.models != nil {
		for entry := a.models.Front(); entry != nil; entry = entry.Next() {
			entry.Value.BuildRouting(appRoute)
		}
	}

	if a.Routing != nil {
		a.Routing(appRoute, a)
	}
}

func (a *Application) Register(opts ModelConfigOrModel) (model Model, err error) {
	if a.models == nil {
		a.models = orderedmap.NewOrderedMap[string, Model]()
	}

	switch opts := opts.(type) {
	case ModelConfig:
		model, err = opts.Bind(a.admin, a)
	case Model:
		model = opts
	default:
		err = errors.TypeMismatch.Wrapf(
			"model %T must be of type Model or ModelConfig", opts)
	}

	if err != nil {
		return nil, errors.Wrapf(err,
			"error during Register in app %q: %T",
			a.GetName(), opts,
		)
	}

	modelViewEmbedders.Register(model)

	a.models.Set(model.GetName(), model)

	return model, nil
}

func (a *Application) OnRegister(admin *Admin) error {
	a.admin = admin
	return nil
}

func (a *Application) OnReady(admin *Admin) error {
	return nil
}
