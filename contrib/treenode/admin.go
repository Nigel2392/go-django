package treenode

import (
	"context"
	"embed"
	"fmt"
	"io"
	"net/http"
	"sync"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/mux/v2"
	"github.com/a-h/templ"
)

const TreeNodeIDVariableName = "treenode_id"

const (
	treeNodeMenuPath = "menu/"
	treeNodeMenuName = "treenode_menu"
)

//go:embed assets
var treeMenuAssets embed.FS

var registerTreeMenuMedia sync.Once

func init() {
	admin.RegisterModelsRouteHook(func(_ *admin.AdminApplication, models mux.Multiplexer) {
		// Keep the names used by the tree menu templates on the legacy branch.
		models.Any("", nil, "ext").Get(treeNodeMenuPath, nil, treeNodeMenuName)
	})
}

func TreeNodeModelAdmin[T Model](model T, opts ...admin.ModelOptions) admin.ModelOptions {
	var treeNodeOpts admin.ModelOptions
	if len(opts) > 0 {
		treeNodeOpts = opts[0]
	}

	if treeNodeOpts.Model == nil {
		treeNodeOpts.Model = model
	}
	if treeNodeOpts.DisallowList {
		return treeNodeOpts
	}

	treeNodeMenuItem(model, &treeNodeOpts)
	treeNodeListView(model, &treeNodeOpts)

	return treeNodeOpts
}

func treeNodeMenuItem[T Model](object T, opts *admin.ModelOptions) {
	if opts.MenuItem != nil {
		panic("cannot define custom menu item for tree model admin")
	}

	var routing = func(m mux.Multiplexer, a *admin.AdminApplication, app *admin.AppDefinition, model *admin.ModelDefinition) {
		registerTreeMenuMedia.Do(func() {
			static.AddFS(filesystem.Sub(treeMenuAssets, "assets"), filesystem.MatchPrefix("treenode/"))
			admin.RegisterGlobalMedia(func(*admin.AdminApplication) media.Media {
				assets := media.NewMedia()
				assets.AddJS(media.JS(django.Static("treenode/menu.js")))
				assets.AddCSS(media.CSS(django.Static("treenode/menu.css")))
				return assets
			})
		})
		tree := treeModel{app: app, model: model}
		m.Get(treeNodeMenuPath, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tree.treeNodeHandler(w, r, object)
		}), treeNodeMenuName)
	}

	if opts.Routing == nil {
		opts.Routing = routing
	} else {
		optsRouting := opts.Routing
		opts.Routing = func(m mux.Multiplexer, aa *admin.AdminApplication, ad *admin.AppDefinition, md *admin.ModelDefinition) {
			optsRouting(m, aa, ad, md)
			routing(m, aa, ad, md)
		}
	}

	opts.MenuItem = func(r *http.Request, adminSite *admin.AdminApplication, app *admin.AppDefinition, model *admin.ModelDefinition) menu.MenuItem {
		var menuIcon templ.Component
		if model.MenuIcon != nil {
			menuIcon = templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
				_, err := w.Write([]byte(model.MenuIcon(ctx)))
				return err
			})
		}

		var menuLabel string
		if model.MenuLabel != nil {
			menuLabel = model.MenuLabel(r.Context())
		}

		return &TreeNodeMenuItem{
			App:      app,
			Model:    model,
			ItemName: fmt.Sprintf("%s_treenode", model.GetName()),
			Logo:     menuIcon,
			Label:    menuLabel,
		}
	}
}

func treeNodeListView[T Model](_ T, opts *admin.ModelOptions) {
	//
}
