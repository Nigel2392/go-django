package treenode

import (
	"context"
	"embed"
	"fmt"
	"net/http"
	"sync"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components/columns"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/chooser"
	"github.com/Nigel2392/go-django/contrib/filters"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/builder"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/mux/v2"
	"github.com/a-h/templ"
)

const TreeNodeIDVariableName = "treenode_id"

const (
	URL_CHILDREN  = "children"
	URL_ADD_CHILD = "add_child"
	URL_MOVE      = "move"
	URL_MENU      = "menu"
)

//go:embed assets
var treeMenuAssets embed.FS

var (
	registerTreeStaticOnce sync.Once
	registeredAdmins       sync.Map
	registeredAdminHooks   sync.Map
)

func treeAdminTemplateKey(adminSite *admin.Admin) string {
	if adminSite == nil {
		return "treenode"
	}
	return "treenode:" + adminSite.Name()
}

func registerTreeAssets(adminSite *admin.Admin) {
	registerTreeStaticOnce.Do(func() {
		static.AddFS(
			filesystem.Sub(treeMenuAssets, "assets/static"),
			filesystem.MatchPrefix("treenode/"),
		)

		tpl.Add(tpl.Config{
			AppName: "treenode",
			FS:      filesystem.Sub(treeMenuAssets, "assets/templates"),
			Matches: filesystem.MatchPrefix("treenode/"),
		})
	})

	if adminSite == nil {
		return
	}

	registeredAdmins.Store(adminSite, struct{}{})
	if _, loaded := registeredAdminHooks.LoadOrStore(adminSite, struct{}{}); !loaded {
		tpl.Add(*tpl.MergeConfig(
			&tpl.Config{
				AppName: treeAdminTemplateKey(adminSite),
				FS:      filesystem.Sub(treeMenuAssets, "assets/templates"),
				Matches: filesystem.MatchPrefix("treenode/"),
			},
			adminSite.Templates(),
		))
		admin.HOOK_TPL_MEDIA.RegisterHook(0, func(a *admin.Admin, _ *http.Request) media.Media {
			if a != adminSite {
				return nil
			}
			assets := media.NewMedia()
			assets.AddJS(media.JS(django.Static("treenode/js/menu.js")))
			assets.AddJS(media.JS(django.Static("treenode/js/menu_filters.js")))
			assets.AddCSS(media.CSS(django.Static("treenode/css/menu.css")))
			return assets
		})
	}
}

type TreeNodeListOptions[T Model] struct {
	admin.FieldsView

	PerPage             uint64
	Ordering            []string
	Prefetch            searches.Prefetch
	Columns             map[string]list.ListColumn[T]
	Format              map[string]func(v any) any
	Filters             []filters.FilterSpec[T]
	BulkActions         []admin.BulkAction[T]
	GetListTitle        func(ctx context.Context, model admin.Model, node T, numChild int) string
	GetQuerySet         func(r *http.Request, adminSite *admin.Admin, model admin.Model) *queries.QuerySet[T]
	GetChildrenQuerySet func(r *http.Request, adminSite *admin.Admin, model admin.Model, parent T) *queries.QuerySet[T]
	GetList             func(r *http.Request, adminSite *admin.Admin, model admin.Model, results []T) (list.StringRenderer, error)
	RowActions          func(r *http.Request, next string) []*columns.ListAction[T]
	NodeHeaderActions   func(r *http.Request, node T) []menu.Action
}

type AddChildModel interface {
	admin.Model
	AddChildView(*admin.Admin, admin.Model) admin.CreateView
}

type MoveableModel interface {
	admin.Model
	MoveView(*admin.Admin, admin.Model) admin.AdminView
}

type TreeNodeModelOptions[T Model] struct {
	admin.ModelOptions[T]

	List               TreeNodeListOptions[T]
	GetMenuTitle       func(ctx context.Context, model admin.Model, node T, numChild int, isParent bool) string
	BindModel          func(adminSite *admin.Admin, app admin.App, base *TreeNodeModel[T]) (admin.Model, error)
	ListViewFn         func(*admin.Admin, *TreeNodeModel[T]) admin.ListView
	ChildrenListViewFn func(*admin.Admin, *TreeNodeModel[T]) admin.ListView
}

func (m TreeNodeModelOptions[T]) Bind(adminSite *admin.Admin, app admin.App) (admin.Model, error) {
	registerTreeAssets(adminSite)

	oldBind := m.ModelOptions.BindModel
	m.ModelOptions.BindModel = func(a *admin.Admin, ap admin.App, base *admin.OptionsModel[T]) (admin.Model, error) {

		tree := &TreeNodeModel[T]{
			OptionsModel: base,
			Options:      m,
			admin:        a,
		}

		tree.this = tree

		var (
			err   error
			model admin.Model = tree
		)

		if m.BindModel != nil {
			model, err = m.BindModel(a, ap, tree)
		} else if oldBind != nil {
			model, err = oldBind(a, ap, base)
		}
		if err != nil {
			return nil, err
		}
		if model == nil {
			model = tree
		}

		tree.this = model

		return model, nil
	}

	return m.ModelOptions.Bind(adminSite, app)
}

var (
	_ admin.Model                = (*TreeNodeModel[Model])(nil)
	_ admin.ListableModel[Model] = (*TreeNodeModel[Model])(nil)
)

type TreeNodeModel[T Model] struct {
	*admin.OptionsModel[T]
	Options TreeNodeModelOptions[T]
	admin   *admin.Admin
	this    admin.Model
}

func (m *TreeNodeModel[T]) Admin() *admin.Admin {
	return m.admin
}

func (m *TreeNodeModel[T]) self() admin.Model {
	if m.this != nil {
		return m.this
	}
	return m
}

func (m *TreeNodeModel[T]) modelObj() T {
	return m.GetObject().(T)
}

func (m *TreeNodeModel[T]) GetMenuItem(r *http.Request) menu.MenuItem {
	if m.Options.GetMenuItem != nil {
		if item := m.Options.GetMenuItem(r, m.self()); item != nil {
			return item
		}
	}

	menuURL, menuImpl, err := m.admin.ModelURL(m.self(), URL_MENU)
	if err != nil || !menuImpl {
		if err != nil {
			logger.Errorf(r.Context(),

				"error during menu URL retrieval of treenode model %T in app %q: %v",
				m.Options.Model, m.App().GetName(), err,
			)
		}
		return nil
	}

	rootURL, rootImpl, err := m.admin.ModelURL(m.self(), admin.URL_INDEX)
	if err != nil || !rootImpl {
		if err != nil {
			logger.Errorf(r.Context(),

				"error during root URL retrieval of treenode model %T in app %q: %v",
				m.Options.Model, m.App().GetName(), err,
			)
		}
		return nil
	}

	itemURL, itemImpl, err := m.admin.ModelURL(m.self(), URL_CHILDREN, "__NODE_ID__")
	if err != nil || !itemImpl {
		itemURL, itemImpl, err = m.admin.ModelURL(m.self(), admin.URL_EDIT, "__NODE_ID__")
		if err != nil || !itemImpl {
			itemURL = ""
		}
	}

	var menuIcon templ.Component
	if m.Options.Menu.Icon != nil {
		menuIcon = templ.Raw(m.Options.Menu.Icon(r.Context()))
	}

	menuLabel, ok := trans.GetText(r.Context(), m.Options.Menu.Label)
	if !ok {
		menuLabel = m.GetPluralLabel(r.Context())
	}

	return &TreeNodeMenuItem{
		MenuURL:     menuURL,
		RootURL:     rootURL,
		ItemURL:     itemURL,
		FiltersJSON: packMenuFilters(r, m.admin, m),
		BaseItem: menu.BaseItem{
			ItemName: fmt.Sprintf("%s_treenode", m.GetName()),
			Ordering: m.Options.Menu.Order,
			Logo:     menuIcon,
			Label:    menuLabel,
			Hidden: !permissions.HasObjectPermission(
				r, m.GetObject(), m.admin.Permission(admin.PERM_VIEW_LIST),
			),
		},
	}
}

func (m *TreeNodeModel[T]) CanBuildModelURL(model any, viewName string) bool {
	switch viewName {
	case admin.URL_INDEX, URL_CHILDREN, URL_MENU:
		return true
	case URL_ADD_CHILD:
		_, ok := m.self().(AddChildModel)
		return ok
	case URL_MOVE:
		_, ok := m.self().(MoveableModel)
		return ok
	}
	return m.OptionsModel.CanBuildModelURL(model, viewName)
}

func (m *TreeNodeModel[T]) BuildModelURL(sb builder.Builder, model any, viewName string, args ...any) {
	if !m.self().CanBuildModelURL(model, viewName) {
		sb.AddError(errors.NotImplemented)
		return
	}

	switch viewName {
	case admin.URL_INDEX:
		sb.WriteString(m.GetName())
	case URL_MENU:
		sb.WriteString(m.GetName() + mux.NAME_SEPARATOR + URL_MENU)
	case URL_CHILDREN, URL_ADD_CHILD, URL_MOVE:
		sb.WriteString(m.GetName() + mux.NAME_SEPARATOR + viewName)
		sb.AddVar(args...)
	default:
		m.OptionsModel.BuildModelURL(sb, model, viewName, args...)
	}
}

func (m *TreeNodeModel[T]) BuildRouting(rt mux.Multiplexer) {
	registerTreeAssets(m.admin)

	self := m.self()
	var listHandler http.Handler
	if listable, ok := self.(admin.ListableModel[T]); ok {
		listHandler = views.Serve(listable.ListView(m.admin, self))
	} else {
		listHandler = views.Serve(m.ListView(m.admin, self))
	}

	modelRoute := rt.Handle(
		mux.ANY,
		fmt.Sprintf("/%s/", m.GetName()),
		listHandler,
		m.GetName(),
	)

	modelRoute.Get("menu/", http.HandlerFunc(m.menuHandler), URL_MENU)

	if creatable, ok := self.(admin.CreateableModel); ok {
		modelRoute.Get("add/", views.Serve(creatable.CreateView(m.admin, self)), admin.URL_ADD)
		modelRoute.Post("add/", views.Serve(creatable.CreateView(m.admin, self)))
	}

	if addChild, ok := self.(AddChildModel); ok {
		modelRoute.Get(fmt.Sprintf("add/<<%s>>/", TreeNodeIDVariableName), views.Serve(addChild.AddChildView(m.admin, self)), URL_ADD_CHILD)
		modelRoute.Post(fmt.Sprintf("add/<<%s>>/", TreeNodeIDVariableName), views.Serve(addChild.AddChildView(m.admin, self)))
	}

	if editable, ok := self.(admin.EditableModel[T]); ok {
		modelRoute.Get("edit/<<model_id>>/", views.Serve(editable.EditView(m.admin, self)), admin.URL_EDIT)
		modelRoute.Post("edit/<<model_id>>/", views.Serve(editable.EditView(m.admin, self)))
	}

	if moveable, ok := self.(MoveableModel); ok {
		modelRoute.Get(fmt.Sprintf("move/<<%s>>/", TreeNodeIDVariableName), views.Serve(moveable.MoveView(m.admin, self)), URL_MOVE)
		modelRoute.Post(fmt.Sprintf("move/<<%s>>/", TreeNodeIDVariableName), views.Serve(moveable.MoveView(m.admin, self)))
	}

	if deletable, ok := self.(admin.DeleteableModel[T]); ok {
		modelRoute.Get("delete/<<model_id>>/", views.Serve(deletable.DeleteView(m.admin, self)), admin.URL_DELETE)
		modelRoute.Post("delete/<<model_id>>/", views.Serve(deletable.DeleteView(m.admin, self)))
	}

	if bulkDeletable, ok := self.(admin.BulkDeleteableModel); ok {
		modelRoute.Get("delete/", views.Serve(bulkDeletable.BulkDeleteView(m.admin, self)), admin.URL_BULK_DELETE)
		modelRoute.Post("delete/", views.Serve(bulkDeletable.BulkDeleteView(m.admin, self)))
	}

	if m.Options.URLBuilders != nil {
		for builder, err := range httputils.UnwrapRouters(m.Options.URLBuilders) {
			if err != nil {
				panic(fmt.Errorf("failed to unwrap routes for treenode of %T: %w", m.Options.Model, err))
			}

			if err := httputils.BuildRouting(modelRoute, builder); err != nil {
				panic(fmt.Errorf("failed to build routes for treenode of %T: %w", m.Options.Model, err))
			}

			if c, ok := builder.(chooser.Chooser); ok {
				_configureAdminChooser(c, m.admin, self)
			}
		}
	}

	modelRoute.Any(
		fmt.Sprintf("<<%s>>/", TreeNodeIDVariableName),
		views.Serve(m.ChildrenListView(m.admin, self)),
		URL_CHILDREN,
	)
}

func (m *TreeNodeModel[T]) ListColumn(ctx context.Context, field string) list.ListColumn[T] {
	if m.Options.List.Columns != nil {
		if col, ok := m.Options.List.Columns[field]; ok {
			return col
		}
	}

	var labelFn func(context.Context) string
	if m.Options.List.Labels != nil {
		labelFn = m.Options.List.Labels[field]
	}

	if labelFn == nil {
		var meta = attrs.GetModelMeta(m.GetObject())
		var defs = meta.Definitions()
		if def, ok := defs.Field(field); ok {
			labelFn = def.Label
		}
	}

	if labelFn == nil {
		labelFn = trans.S(field)
	}

	if m.Options.List.Format != nil {
		if fmtFn, ok := m.Options.List.Format[field]; ok {
			return list.ProcessableFieldColumn(
				labelFn, field,
				func(_ *http.Request, _ attrs.Definitions, _ T, value any) any {
					return fmtFn(value)
				},
			)
		}
	}

	return list.FieldColumn[T](labelFn, field)
}

func (m *TreeNodeModel[T]) ListView(adminSite *admin.Admin, model admin.Model) admin.ListView {
	if m.Options.ListViewFn != nil {
		return m.Options.ListViewFn(adminSite, m)
	}
	return TreeNodeListView[T]{
		BaseAdminMixinView: admin.BaseAdminMixinView[T, admin.Model]{
			Admin: adminSite,
			Model: m,
		},
		Model: m,
	}
}

func (m *TreeNodeModel[T]) ChildrenListView(adminSite *admin.Admin, model admin.Model) admin.ListView {
	if m.Options.ChildrenListViewFn != nil {
		return m.Options.ChildrenListViewFn(adminSite, m)
	}
	return TreeNodeChildrenListView[T]{
		BaseAdminMixinView: admin.BaseAdminMixinView[T, admin.Model]{
			Admin: adminSite,
			Model: m,
		},
		Model: m,
	}
}
