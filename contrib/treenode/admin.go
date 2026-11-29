package treenode

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/mux/v2"
	"github.com/a-h/templ"
)

const TreeNodeIDVariableName = "treenode_id"

func TreeNodeModelAdmin[T Model](model T, opts ...admin.ModelOptions) admin.ModelOptions {
	var treeNodeOpts admin.ModelOptions
	if len(opts) > 0 {
		treeNodeOpts = opts[0]
	}

	if treeNodeOpts.DisallowList {
		return treeNodeOpts
	}

	treeNodeMenuItem(model, &treeNodeOpts)
	treeNodeListView(model, &treeNodeOpts)

	return treeNodeOpts
}

func treeNodeMenuItem[T Model](_ T, opts *admin.ModelOptions) {
	if opts.MenuItem != nil {
		panic("cannot define custom menu item for tree model admin")
	}

	var routing = func(m mux.Multiplexer, a *admin.AdminApplication, app *admin.AppDefinition, model *admin.ModelDefinition) {
		tree := treeModel{app: app, model: model}
		m.Get("/menu", http.HandlerFunc(tree.treeNodeHandler[T]), "treenode_menu")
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
