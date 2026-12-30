package pages

import (
	"context"
	"fmt"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/builder"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
	"github.com/elliotchance/orderedmap/v2"
)

var _ admin.App = (*PagesAdminApp)(nil)

type PagesAdminApp struct {
	Admin   *admin.Admin
	Model   *admin.ModelDefinition[attrs.Definer]
	Options admin.AppOptions
	models  *orderedmap.OrderedMap[string, admin.Model]
}

func (a *PagesAdminApp) GetName() string {
	return AdminPagesAppName
}

func (a *PagesAdminApp) GetLabel(ctx context.Context) string {
	if a.Options.AppLabel != nil {
		return a.Options.AppLabel(ctx)
	}
	return trans.T(ctx, "Pages")
}

func (a *PagesAdminApp) GetDescription(ctx context.Context) string {
	if a.Options.AppDescription != nil {
		return a.Options.AppDescription(ctx)
	}
	return trans.T(ctx, "Manage pages in a hierarchical structure.")
}

func (a *PagesAdminApp) GetMenuItem(r *http.Request) menu.MenuItem {
	return &PagesMenuItem{
		Admin: a.Admin,
		BaseItem: menu.BaseItem{
			Label:    trans.T(r.Context(), "Pages"),
			ItemName: "pages",
			Ordering: 5,
			Hidden:   !permissions.HasPermission(r, "pages:list"),
		},
	}
}

func (a *PagesAdminApp) Register(opts admin.ModelConfigOrModel) (model admin.Model, err error) {
	if a.models == nil {
		a.models = orderedmap.NewOrderedMap[string, admin.Model]()
	}

	var md *admin.ModelDefinition[attrs.Definer]
	switch v := opts.(type) {
	case admin.LegacyModelOptions[attrs.Definer]:
		def := &admin.ModelDefinition[attrs.Definer]{LegacyModelOptions: v}
		model, err = def.Bind(a.Admin, a)
		md = def
	case *admin.LegacyModelOptions[attrs.Definer]:
		if v == nil {
			return nil, errors.ValueError.Wrap("nil *LegacyModelOptions")
		}
		def := &admin.ModelDefinition[attrs.Definer]{LegacyModelOptions: *v}
		model, err = def.Bind(a.Admin, a)
		md = def
	case *admin.ModelDefinition[attrs.Definer]:
		model, err = v.Bind(a.Admin, a)
		md = v
	case admin.ModelConfig:
		model, err = v.Bind(a.Admin, a)
		md, _ = model.(*admin.ModelDefinition[attrs.Definer])
	case admin.Model:
		model = v
		md, _ = model.(*admin.ModelDefinition[attrs.Definer])
	default:
		err = errors.TypeMismatch.Wrapf(
			"model %T must be of type Model or ModelConfig", opts,
		)
	}

	if err != nil {
		return nil, errors.Wrapf(
			err, "error during Register in app %q: %T",
			a.GetName(), opts,
		)
	}

	a.models.Set(model.GetName(), model)
	if md != nil && (a.Model == nil || md.GetName() == AdminPagesModelPath || md.ContentType().Model() == AdminPagesModelPath) {
		a.Model = md
	}

	return model, nil
}

func (a *PagesAdminApp) OnRegister(adminSite *admin.Admin) error {
	a.Admin = adminSite

	if a.Options.MediaFn != nil {
		mediaFn := a.Options.MediaFn
		admin.HOOK_TPL_MEDIA.RegisterHook(0, func(s *admin.Admin, _ *http.Request) media.Media {
			if s != adminSite {
				return nil
			}
			return mediaFn()
		})
	}

	admin.HOOK_HOME_COMPONENTS.RegisterHook(0, func(r *http.Request, s *admin.Admin) admin.AdminPageComponent {
		if s != adminSite {
			return nil
		}
		// Skip rendering the pages admin home component when the user lacks pages:list permission.
		if !permissions.HasPermission(r, "pages:list") {
			return nil
		}
		return &PagesAdminHomeComponent{
			ListFields: []string{"Title", "ContentType", "Live", "UrlPath", "UpdatedAt", "Children"},
			AdminSite:  s,
			App:        a,
			Request:    r,
		}
	})

	admin.HOOK_HOME_DISPLAY_PANELS.RegisterHook(1, func(r *http.Request, s *admin.Admin) []admin.DisplayPanel {
		if s != adminSite {
			return nil
		}
		return []admin.DisplayPanel{{
			IconName: "icon-file-earmark",
			// Hide the pages summary panel on the admin dashboard when the user lacks pages:list permission.
			IsShown: func(r *http.Request) bool {
				return permissions.HasPermission(r, "pages:list")
			},
			Title: func(ctx context.Context, count int64) string {
				return trans.P(ctx, "Page", "Pages", count)
			},
			QuerySet: func(r *http.Request) *queries.QuerySet[attrs.Definer] {
				return queries.GetQuerySet[attrs.Definer](&PageNode{})
			},
			URL: func(r *http.Request) string {
				return s.Reverse("pages")
			},
		}}
	})

	return nil
}

func (a *PagesAdminApp) OnReady(adminSite *admin.Admin) error {
	a.Admin = adminSite
	return nil
}

func (a *PagesAdminApp) CanBuildURL() bool {
	return true
}

func (a *PagesAdminApp) BuildURL(sb builder.Builder) {
	sb.WriteString(AdminPagesAppName)
}

func (a *PagesAdminApp) BuildRouting(rt mux.Multiplexer) {
	var pagesRoute = rt.Get(
		"/pages", a.pageAdminAppHandler(listRootPageHandler), "pages",
	)

	// Add outdated pages handler
	pagesRoute.Get(
		"/outdated", a.pageAdminAppHandler(outdatedPagesHandler), "outdated",
	)

	// Choose new root page type
	pagesRoute.Any(
		"/type", a.pageAdminAppHandler(chooseRootPageTypeHandler), "root_type",
	)

	// Add new root page
	pagesRoute.Any(
		"/<<app_name>>/<<model_name>>/add", a.pageAdminAppHandler(addRootPageHandler), "root_add",
	)

	// List all pages
	// Deliberately after the add page route
	pagesRoute.Get(
		fmt.Sprintf("/<<%s>>", PageIDVariableName),
		a.pageHandler(listPageHandler), "list",
	)

	// List page revisions
	var revisionsRoute = pagesRoute.Get(
		fmt.Sprintf("/<<%s>>/revisions", PageIDVariableName),
		a.pageHandler(listRevisionHandler), "revisions",
	)

	// Preview revision
	revisionsRoute.Get(
		"/preview",
		views.Serve(PagePreviewHandler),
		"preview",
	)

	// Revision preview
	revisionsRoute.Get(
		"/latest/preview",
		views.Serve(PageRevisionPreviewHandler),
		"latest_revision_preview",
	)

	// Revision detail
	revisionsRoute.Any(
		"/<<revision_id>>",
		a.pageHandler(revisionDetailHandler), "detail",
	)

	revisionsRoute.Get(
		"/<<revision_id>>/preview",
		views.Serve(PageRevisionPreviewHandler),
		"revision_preview",
	)

	// Compare revisions to current page state
	revisionsRoute.Get(
		"/<<revision_id>>/compare",
		a.pageHandler(revisionCompareHandler), "compare",
	)

	// Compare two revisions
	revisionsRoute.Get(
		"/<<revision_id>>/compare/<<other_revision_id>>",
		a.pageHandler(revisionCompareHandler), "compare_to",
	)

	// Choose page type
	pagesRoute.Get(
		fmt.Sprintf("/<<%s>>/type", PageIDVariableName),
		a.pageHandler(choosePageTypeHandler), "type",
	)

	// Delete page
	pagesRoute.Get(
		fmt.Sprintf("/<<%s>>/delete", PageIDVariableName),
		a.pageHandler(deletePageHandler), "delete",
	)
	pagesRoute.Post(
		fmt.Sprintf("/<<%s>>/delete", PageIDVariableName),
		a.pageHandler(deletePageHandler), "delete",
	)

	// Add new page type to a parent page
	pagesRoute.Any(
		fmt.Sprintf("/<<%s>>/<<app_name>>/<<model_name>>/add", PageIDVariableName),
		a.pageHandler(addPageHandler), "add",
	)

	// Edit page
	pagesRoute.Any(
		fmt.Sprintf("/<<%s>>/edit", PageIDVariableName),
		a.pageHandler(editPageHandler), "edit",
	)

	// Publish page
	pagesRoute.Get(
		fmt.Sprintf("/<<%s>>/publish", PageIDVariableName),
		a.pageHandler(publishPageHandler), "publish",
	)
	pagesRoute.Post(
		fmt.Sprintf("/<<%s>>/publish", PageIDVariableName),
		a.pageHandler(publishPageHandler), "publish",
	)

	// Unpublish page
	pagesRoute.Get(
		fmt.Sprintf("/<<%s>>/unpublish", PageIDVariableName),
		a.pageHandler(unpublishPageHandler), "unpublish",
	)
	pagesRoute.Post(
		fmt.Sprintf("/<<%s>>/unpublish", PageIDVariableName),
		a.pageHandler(unpublishPageHandler), "unpublish",
	)

	// Move page
	pagesRoute.Get(
		fmt.Sprintf("/<<%s>>/move", PageIDVariableName),
		a.pageHandler(movePageHandler), "move",
	)
	pagesRoute.Post(
		fmt.Sprintf("/<<%s>>/move", PageIDVariableName),
		a.pageHandler(movePageHandler), "move",
	)

	var pagesAPI = pagesRoute.Get(
		"/api", nil, "api",
	)

	pagesAPI.Get(
		"/menu", http.HandlerFunc(pageMenuHandler), "menu",
	)

	choosersRoute := pagesAPI.Get("/choosers", nil, "choosers")
	assert.Err(ChooseAllPageNodes.BuildRouting(choosersRoute.Get("all", nil, "all")))
	assert.Err(ChooseRootNodes.BuildRouting(choosersRoute.Get("root", nil, "root")))
	assert.Err(ChoosePageRevisions.BuildRouting(choosersRoute.Get("revisions", nil, "revisions")))
}
