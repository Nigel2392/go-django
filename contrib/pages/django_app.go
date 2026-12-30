package pages

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"reflect"
	"strings"
	"text/template"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	chooser "github.com/Nigel2392/go-django/contrib/chooser"
	"github.com/Nigel2392/go-django/contrib/reports"
	auditlogs "github.com/Nigel2392/go-django/contrib/reports/audit_logs"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/attrutils"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/core/command"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/elliotchance/orderedmap/v2"
)

type PageAppConfig struct {
	*apps.DBRequiredAppConfig
	routePrefix string
}

// SetRoutePrefix sets the route prefix for the pages app.
//
// Pages app will be served at the route prefix.
func SetRoutePrefix(prefix string) {
	if pageApp == nil {
		panic("app is nil")
	}

	pageApp.routePrefix = prefix
}

// Returns the live URL path for the given page.
//
// This is the URL path that the page will be served at.
func URLPath(page Page) string {
	var ref *PageNode
	switch v := page.(type) {
	case *PageNode:
		ref = v
	default:
		ref = page.Reference()
	}
	return path.Join(pageApp.routePrefix, ref.UrlPath)
}

const (
	// The variable name generally used to refer to the page id in the URL.
	//
	// This is used in the URL patterns for the pages app, as well as javascript code and queries in URLs.
	PageIDVariableName = "page_id"

	CHOOSER_ROOT_PAGES_KEY = "pages.nodes.root"

	CHOOSER_PAGE_REVISIONS_KEY = "pages.page.revisions"
)

var (
	pageApp *PageAppConfig = &PageAppConfig{
		DBRequiredAppConfig: &apps.DBRequiredAppConfig{
			AppConfig: apps.NewAppConfig("pages"),
		},
	}
)

var (
	//go:embed assets
	assetsFS embed.FS

	//go:embed migrations/*
	migrationFS embed.FS
)

// Returns the pages app object itself
func App() *PageAppConfig {
	if pageApp == nil {
		panic("app is nil")
	}

	return pageApp
}

type PageChooserList struct {
	*chooser.WrappedModel[*PageNode]
	Models []*chooser.WrappedModel[*PageNode]
}

// NewAppConfig returns a new pages app config.
//
// This is used to initialize the pages app, set up routes, and register the admin application.
func NewAppConfig() django.AppConfig {

	var routePrefixSet = false

	pageApp.Deps = []string{
		admin.AdminSite.Name(),
		"settings",
	}

	pageApp.ModelObjects = []attrs.Definer{
		&Site{},
		&PageNode{},
	}

	pageApp.Cmd = []command.Command{
		commandFixTree,
	}

	pageApp.Init = func(settings django.Settings, db drivers.Database) error {

		if !django.AppInstalled("migrator") {
			var schemaEditor, err = migrator.GetSchemaEditor(db.Driver())
			if err != nil {
				return fmt.Errorf("failed to get schema editor: %w", err)
			}

			var table = migrator.NewModelTable(&PageNode{})
			if err := schemaEditor.CreateTable(context.Background(), table, true); err != nil {
				return fmt.Errorf("failed to create pages table: %w", err)
			}

			for _, index := range table.Indexes() {
				if err := schemaEditor.AddIndex(context.Background(), table, index, true); err != nil {
					return fmt.Errorf("failed to create index %s: %w", index.Name(), err)
				}
			}
		}

		// contenttypes.Register(&contenttypes.ContentTypeDefinition{
		// ContentObject:  &PageNode{},
		// GetLabel:       trans.S("Page"),
		// GetDescription: trans.S("A page in a hierarchical page tree- structure."),
		// GetObject:      func() any { return &PageNode{} },
		// })

		if pageApp.routePrefix == "" {
			pageApp.routePrefix = "/"
		} else {
			routePrefixSet = true
		}

		if !strings.HasPrefix(pageApp.routePrefix, "/") {
			pageApp.routePrefix = "/" + pageApp.routePrefix
		}

		pageApp.routePrefix = strings.TrimSuffix(pageApp.routePrefix, "/")

		Register(&PageDefinition{
			DisallowCreate: true,
			ContentTypeDefinition: &contenttypes.ContentTypeDefinition{
				ContentObject:  &PageNode{},
				GetLabel:       trans.S("Page"),
				GetDescription: trans.S("A page in a hierarchical page tree- structure."),
				Aliases: []string{
					"github.com/Nigel2392/go-django/src/contrib/pages.PageNode",
				},
				GetInstanceLabel: func(a any) string {
					var page, ok = a.(*PageNode)
					if !ok {
						assert.Fail("object %T is not a PageNode", a)
					}
					return fmt.Sprintf(
						"%s (%d)",
						page.Title, page.ID(),
					)
				},
				GetObject: func() any { return &PageNode{} },
				GetInstance: func(ctx context.Context, identifier any) (interface{}, error) {
					var node, err = NewPageQuerySet().WithContext(ctx).Filter("PK", identifier).Get()
					if err != nil {
						return nil, err
					}
					return node.Object, nil
				},
				GetInstances: func(ctx context.Context, amount, offset uint) ([]interface{}, error) {
					var nodes, err = NewPageQuerySet().WithContext(ctx).Offset(int(offset)).Limit(int(amount)).AllNodes()
					return attrutils.InterfaceList(nodes), err
				},
			},
			GetForID: func(ctx context.Context, ref *PageNode, id int64) (Page, error) {
				return ref, nil
			},
		})

		// Return if the admin app is not installed
		// This is used to prevent the pages app's admin setup from running
		if !django.AppInstalled(admin.AdminSite.Name()) {
			return nil
		}

		reports.RegisterMenuItem(func(r *http.Request) []menu.MenuItem {
			return []menu.MenuItem{
				&menu.Item{
					BaseItem: menu.BaseItem{
						Ordering: 1000,
						Label:    trans.T(r.Context(), "Outdated Pages"),
					},
					Link: func() string {
						return admin.AdminSite.Reverse("pages:outdated")
					},
				},
			}
		})

		err := admin.AdminSite.Register(
			&PagesAdminApp{
				Options: pageAdminAppOptions,
				models:  orderedmap.NewOrderedMap[string, admin.Model](),
			},
			pageAdminModelOptions,
		)
		if err != nil {
			return err
		}

		auditlogs.RegisterDefinition("pages:add", newPageLogDefinition())
		auditlogs.RegisterDefinition("pages:add_child", newPageLogDefinition())
		auditlogs.RegisterDefinition("pages:edit", newPageLogDefinition())
		auditlogs.RegisterDefinition("pages:move", newPageLogDefinition())
		auditlogs.RegisterDefinition("pages:publish", newPageLogDefinition())
		auditlogs.RegisterDefinition("pages:unpublish", newPageLogDefinition())
		auditlogs.RegisterDefinition("pages:delete", auditlogs.SimpleDefinition())

		return nil
	}

	// Only register static & templates if the admin app is installed
	if django.AppInstalled(admin.AdminSite.Name()) {
		var assetFileSys, err = fs.Sub(assetsFS, "assets/static")
		if err != nil {
			panic(err)
		}

		templateFileSys, err := fs.Sub(assetsFS, "assets/templates")
		if err != nil {
			panic(err)
		}

		static.AddFS(
			assetFileSys, filesystem.MatchAnd(
				filesystem.MatchPrefix("pages/"),
				filesystem.MatchOr(
					filesystem.MatchSuffix(".css"),
					filesystem.MatchSuffix(".js"),
				),
			),
		)

		tpl.RequestFuncs(func(r *http.Request) template.FuncMap {
			return template.FuncMap{
				"site_for_request": func() (*Site, error) {
					var _, site, err = SiteForRequest(r.Context())
					return site, err
				},
				"PageURL": URLPath,
			}
		})

		pageApp.TemplateConfig = tpl.MergeConfig(
			&tpl.Config{
				AppName: "pages",
				FS:      templateFileSys,
				Matches: filesystem.MatchOr(
					filesystem.MatchAnd(
						filesystem.MatchPrefix("pages/"),
						filesystem.MatchOr(
							filesystem.MatchSuffix(".tmpl"),
						),
					),
				),
			},
			admin.AdminSite.Templates(),
		)
	}

	//	pageApp.Deps = []string{
	//		"revisions",
	//	}

	pageApp.AppConfig.Ready = func() error {

		// If the admin app is not installed we don't need to register the pages app's
		// routes and handlers
		if !django.AppInstalled(admin.AdminSite.Name()) {
			return nil
		}

		if !routePrefixSet {
			django.Global.Log.Fatal(context.Background(),

				1, "Route prefix was not set before calling django.App.Initialize().")
		}

		var handler = http.StripPrefix(pageApp.routePrefix, Serve(
			http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete,
		))
		django.Global.Mux.Any(
			fmt.Sprintf("%s/", pageApp.routePrefix),
			handler, "page",
		)
		django.Global.Mux.Any(
			fmt.Sprintf("%s/*", pageApp.routePrefix),
			&pageRouteResolver{handler}, "pages",
		)

		var djangoMux = django.Global.Mux
		djangoMux.Get(
			fmt.Sprintf("/__pages__/redirect/<<%s>>", PageIDVariableName),
			http.HandlerFunc(redirectHandler),
			"pages_redirect",
		)

		return nil
	}

	return &migrator.MigratorAppConfig{
		AppConfig: pageApp,
		MigrationFS: filesystem.Sub(
			migrationFS, "migrations/pages",
		),
	}
}

var direct_page_methods = [...]string{
	"ID",
	"Reference",
}

func (p *PageAppConfig) Check(ctx context.Context, settings django.Settings) []checks.Message {
	var messages = p.AppConfig.Check(ctx, settings)
	for _, def := range pageRegistryObject.ListDefinitions() {
		var rTyp = reflect.TypeOf(def.ContentObject)
		for _, methodName := range direct_page_methods {
			if isPromoted(rTyp, methodName) {
				messages = append(messages, checks.Critical(
					"pages.method_promoted",
					fmt.Sprintf("promoted method %q is not allowed", methodName),
					def.ContentObject,
					"Please directly define the method on your page type.",
				))
			}
		}
	}
	return messages
}

type pageLogDefinition struct {
	auditlogs.Definition
}

func newPageLogDefinition() *pageLogDefinition {
	return &pageLogDefinition{
		Definition: auditlogs.SimpleDefinition(),
	}
}

func (p *pageLogDefinition) GetLabel(r *http.Request, logEntry auditlogs.LogEntry) string {
	var cType *PageDefinition
	var unpublishChildren, _ = logEntry.Data()["unpublish_children"].(bool)
	var _, hasRevision = logEntry.Data()["revision_id"]
	var cTypeName, ok = logEntry.Data()["cType"].(string)
	if ok {
		cType = DefinitionForType(cTypeName)
	} else {
		cTypeName = fmt.Sprintf(
			"%s.%s",
			AdminPagesAppName,
			AdminPagesModelPath,
		)
		cType = DefinitionForType(cTypeName)
	}

	if cType != nil {
		cTypeName = cType.Label(r.Context())
	}

	switch logEntry.Type() {
	case "pages:add":
		return trans.T(r.Context(), "Page type %q added",
			cTypeName,
		)
	case "pages:add_child":
		return trans.T(r.Context(), "Child page type %q added",
			cTypeName,
		)
	case "pages:edit":
		if hasRevision {
			return trans.T(r.Context(), "Page type %q edited (new revision created)", cTypeName)
		}
		return trans.T(r.Context(), "Page type %q edited",
			cTypeName,
		)
	case "pages:publish":
		if hasRevision {
			return trans.T(r.Context(), "Page type %q published (new revision created)", cTypeName)
		}
		return trans.T(r.Context(), "Page type %q published",
			cTypeName,
		)
	case "pages:unpublish":
		if unpublishChildren {
			return trans.T(r.Context(), "Page type %q and it's children were unpublished",
				cTypeName,
			)
		}

		if hasRevision {
			return trans.T(r.Context(), "Page type %q unpublished (new revision created)", cTypeName)
		}

		return trans.T(r.Context(), "Page type %q unpublished",
			cTypeName,
		)
	}
	return trans.T(r.Context(), "Unknown page log entry type")
}

func (p *pageLogDefinition) GetActions(r *http.Request, l auditlogs.LogEntry) []auditlogs.LogEntryAction {
	var id = l.ObjectID()
	if id == nil {
		return nil
	}

	var actions = make([]auditlogs.LogEntryAction, 0)
	if permissions.HasPermission(r, "pages:edit") {
		actions = append(actions, &auditlogs.BaseAction{
			DisplayLabel: trans.T(r.Context(), "Edit Live Page"),
			ActionURL: fmt.Sprintf("%s?%s=%s",
				admin.AdminSite.Reverse("pages:edit", id),
				"_next",
				r.URL.Path,
			),
		})

		var nextURL = r.URL.String()
		revId, ok := l.Data()["revision_id"]
		if ok {
			actions = append(actions, &auditlogs.BaseAction{
				DisplayLabel: trans.T(r.Context(), "View Revision"),
				ActionURL: addNextUrl(
					admin.AdminSite.Reverse("pages:revisions:detail", id, revId),
					nextURL,
				),
			})
		}
	}

	return actions
}

func (p *pageLogDefinition) FormatMessage(r *http.Request, logEntry auditlogs.LogEntry) any {
	var cTypeName, ok = logEntry.Data()["cType"].(string)
	var label, _ = logEntry.Data()["label"].(string)
	var cType *contenttypes.ContentTypeDefinition
	if ok {
		cType = contenttypes.DefinitionForType(cTypeName)
	} else {
		cTypeName = fmt.Sprintf(
			"%s.%s",
			AdminPagesAppName,
			AdminPagesModelPath,
		)
		cType = contenttypes.DefinitionForType(cTypeName)
	}

	if cType != nil {
		cTypeName = cType.Label(r.Context())
	}

	switch logEntry.Type() {
	case "pages:add":
		return trans.T(r.Context(), "Page %q with id %v and content type %q was added",
			label, logEntry.ObjectID(), cTypeName,
		)
	case "pages:add_child":
		return trans.T(r.Context(), "Child page %q with id %v and content type %q was added under parent with id %v",
			label, logEntry.Data()["page_id"], cTypeName, logEntry.ObjectID(),
		)
	case "pages:edit":
		return trans.T(r.Context(), "Page %q with id %v and content type %q was edited",
			label, logEntry.ObjectID(), cTypeName,
		)
	case "pages:publish":
		return trans.T(r.Context(), "Page %q with id %v and content type %q was published",
			label, logEntry.ObjectID(), cTypeName,
		)
	case "pages:unpublish":
		return trans.T(r.Context(), "Page %q with id %v and content type %q was unpublished",
			label, logEntry.ObjectID(), cTypeName,
		)
	}
	return trans.T(r.Context(), "Unknown page log entry type")
}
