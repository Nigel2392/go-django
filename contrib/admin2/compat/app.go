package compat

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin2"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
)

var _ admin2.App = (*Application)(nil)

// Application wraps admin2.Application so admin (v1) model definitions
// (admin.ModelOptions, *admin.ModelOptions, and *admin.ModelDefinition) can be
// registered alongside native admin2 models via Admin.Register.
type Application struct {
	admin2.Application
	V1Admin *admin.AdminApplication
	V1App   *admin.AppDefinition

	adminSite *admin2.Admin
	models    []admin2.Model
	mediaOnce sync.Once
}

// Wrap wraps an admin2.Application so it accepts both admin (v1) and admin2 model definitions.
func Wrap(app admin2.Application) *Application {
	return &Application{
		Application: app,
	}
}

// FromAppDefinition creates an admin2-compatible Application from an existing admin (v1) AppDefinition.
func FromAppDefinition(v1App *admin.AppDefinition, v1Admin ...*admin.AdminApplication) *Application {
	if v1App == nil {
		return nil
	}

	var srcAdmin = admin.AdminSite
	if len(v1Admin) > 0 && v1Admin[0] != nil {
		srcAdmin = v1Admin[0]
	}

	var menuIcon func(context.Context, io.Writer) error
	if v1App.Options.MenuIcon != nil {
		iconFn := v1App.Options.MenuIcon
		menuIcon = func(_ context.Context, w io.Writer) error {
			_, err := io.WriteString(w, iconFn())
			return err
		}
	}

	var label any = v1App.Options.AppLabel
	if label == nil {
		label = trans.S(v1App.Name)
	}

	return &Application{
		Application: admin2.Application{
			Name:            v1App.Name,
			Label:           label,
			Description:     v1App.Options.AppDescription,
			MenuLabel:       v1App.Options.MenuLabel,
			MenuOrder:       v1App.Options.MenuOrder,
			MenuIcon:        menuIcon,
			FullAdminMenu:   v1App.Options.FullAdminMenu,
			EnableIndexView: v1App.Options.EnableIndexView,
		},
		V1Admin: srcAdmin,
		V1App:   v1App,
	}
}

// AppModels returns the v1 models registered on v1App so they can be passed
// to adminSite.Register(compat.FromAppDefinition(v1App), compat.AppModels(v1App)...).
func AppModels(v1App *admin.AppDefinition) []admin2.ModelConfigOrModel {
	if v1App == nil || v1App.Models == nil {
		return nil
	}
	configs := make([]admin2.ModelConfigOrModel, 0, v1App.Models.Len())
	for front := v1App.Models.Front(); front != nil; front = front.Next() {
		if front.Value != nil {
			configs = append(configs, front.Value)
		}
	}
	return configs
}

// RegisterApp converts a v1 AppDefinition and its models and registers them onto adminSite,
// appending any additional native admin2 or v1 model configs.
func RegisterApp(adminSite *admin2.Admin, v1App *admin.AppDefinition, extra ...admin2.ModelConfigOrModel) error {
	if adminSite == nil {
		return fmt.Errorf("compat.RegisterApp: adminSite is nil")
	}
	if v1App == nil {
		return fmt.Errorf("compat.RegisterApp: v1App is nil")
	}
	configs := AppModels(v1App)
	if len(extra) > 0 {
		configs = append(configs, extra...)
	}
	return adminSite.Register(FromAppDefinition(v1App), configs...)
}

func (a *Application) v1Admin() *admin.AdminApplication {
	if a.V1Admin != nil {
		return a.V1Admin
	}
	return admin.AdminSite
}

func (a *Application) v1App() *admin.AppDefinition {
	if a.V1App != nil {
		return a.V1App
	}
	a.V1App = &admin.AppDefinition{
		Name: a.GetName(),
		Options: admin.AppOptions{
			RegisterToAdminMenu: true,
			AppLabel:            a.GetLabel,
			AppDescription:      a.GetDescription,
			FullAdminMenu:       a.FullAdminMenu,
			EnableIndexView:     a.EnableIndexView,
			MenuOrder:           a.MenuOrder,
		},
	}
	return a.V1App
}

func (a *Application) OnRegister(adminSite *admin2.Admin) error {
	a.adminSite = adminSite
	if err := a.Application.OnRegister(adminSite); err != nil {
		return err
	}

	if a.V1App != nil && a.V1App.Options.MediaFn != nil && adminSite != nil {
		mediaFn := a.V1App.Options.MediaFn
		target := adminSite
		a.mediaOnce.Do(func() {
			admin2.HOOK_TPL_MEDIA.RegisterHook(0, func(site *admin2.Admin) media.Media {
				if site != target {
					return nil
				}
				return mediaFn()
			})
		})
	}

	return nil
}

func (a *Application) GetMenuItem(r *http.Request) menu.MenuItem {
	if a.V1App != nil {
		switch v := a.V1App.Options.RegisterToAdminMenu.(type) {
		case nil:
			return nil
		case bool:
			if !v {
				return nil
			}
		}
	}
	return a.Application.GetMenuItem(r)
}

func (a *Application) BuildRouting(rt mux.Multiplexer) {
	if a.V1App != nil && a.V1App.Options.IndexView != nil && a.EnableIndexView {
		appRoute := rt.Handle(
			mux.ANY,
			fmt.Sprintf("/apps/%s/", a.Name),
			views.Serve(a.V1App.Options.IndexView(a.v1Admin(), a.v1App())),
			a.Name,
		)
		for _, m := range a.models {
			m.BuildRouting(appRoute)
		}
		return
	}
	a.Application.BuildRouting(rt)
}

func (a *Application) Register(opts admin2.ModelConfigOrModel) (admin2.Model, error) {
	var adapted admin2.ModelConfigOrModel
	switch v := opts.(type) {
	case admin.ModelOptions:
		adapted = adaptModelConfig(a.v1Admin(), a.v1App(), nil, v)
	case *admin.ModelOptions:
		if v == nil {
			return nil, fmt.Errorf("compat: nil *admin.ModelOptions")
		}
		adapted = adaptModelConfig(a.v1Admin(), a.v1App(), nil, *v)
	case *admin.ModelDefinition:
		if v == nil {
			return nil, fmt.Errorf("compat: nil *admin.ModelDefinition")
		}
		adapted = AdaptModel(a.v1Admin(), a.v1App(), v)
	default:
		adapted = opts
	}

	m, err := a.Application.Register(adapted)
	if err != nil {
		return nil, err
	}
	a.models = append(a.models, m)
	return m, nil
}
