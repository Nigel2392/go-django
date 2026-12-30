package pages

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/panels"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/modelforms"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/mux/v2"
)

func (a *PagesAdminApp) pageAdminAppHandler(fn func(http.ResponseWriter, *http.Request, *PagesAdminApp, *admin.ModelDefinition[attrs.Definer])) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if a == nil || a.Model == nil {
			except.Fail(http.StatusBadRequest, "Model %q not found in pages admin app", AdminPagesModelPath)
			return
		}

		fn(w, req, a, a.Model)
	})
}

func (a *PagesAdminApp) pageHandler(fn func(http.ResponseWriter, *http.Request, *PagesAdminApp, *admin.ModelDefinition[attrs.Definer], *PageNode)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {

		var (
			routeVars = mux.Vars(req)
			pageID    = routeVars.GetInt(PageIDVariableName)
		)
		if pageID == 0 {
			except.Fail(http.StatusNotFound, "invalid page id")
			return
		}

		var qs = NewPageQuerySet().WithContext(req.Context())
		var page, err = qs.GetNodeByID(int64(pageID))
		if err != nil {
			except.Fail(http.StatusNotFound, "Failed to get page")
			return
		}

		var app django.AppConfig = pageApp
		if page.PageID != 0 && page.ContentType != "" {
			var pagesDef = DefinitionForType(page.ContentType)
			var appConf, ok = django.GetAppForModel(pagesDef.Object().(attrs.Definer))
			if !ok {
				logger.Errorf(req.Context(), "Failed to get django.AppConfig for page type %q", page.ContentType)
				except.Fail(http.StatusNotFound, "App for page type not found")
				return
			}
			app = appConf
		}

		req = req.WithContext(djangoapps.ContextWithApp(
			req.Context(), app,
		))

		var handler = a.pageAdminAppHandler(func(w http.ResponseWriter, req *http.Request, app *PagesAdminApp, model *admin.ModelDefinition[attrs.Definer]) {
			fn(w, req, app, model, page)
		})

		handler.ServeHTTP(w, req)
	})
}

func getPageBreadcrumbs(adminSite *admin.Admin, r *http.Request, p *PageNode, urlForLast bool) ([]admin.BreadCrumb, error) {
	var breadcrumbs = make([]admin.BreadCrumb, 0, p.Depth+2)
	var qs = NewPageQuerySet().WithContext(r.Context())
	if p.Depth > 0 {
		var ancestors, err = qs.GetAncestors(
			p.Path, p.Depth,
		)
		if err != nil {
			return nil, err
		}
		slices.SortStableFunc(ancestors, func(a, b *PageNode) int {
			if a.Depth < b.Depth {
				return -1
			}
			if a.Depth > b.Depth {
				return 1
			}
			return 0
		})

		for _, a := range ancestors {
			breadcrumbs = append(breadcrumbs, admin.BreadCrumb{
				Title: a.Title,
				URL:   adminSite.Reverse("pages:list", a.ID()),
			})
		}

		var b = admin.BreadCrumb{
			Title: p.Title,
		}

		if urlForLast && p.ID() != 0 {
			b.URL = adminSite.Reverse("pages:list", p.ID())
		}

		breadcrumbs = append(breadcrumbs, b)
	} else {
		breadcrumbs = append(breadcrumbs, admin.BreadCrumb{
			Title: trans.T(r.Context(), "Root Pages"),
			URL:   adminSite.Reverse("pages"),
		})

		if urlForLast && p.ID() != 0 {
			breadcrumbs = append(breadcrumbs, admin.BreadCrumb{
				Title: p.Title,
				URL:   adminSite.Reverse("pages:list", p.ID()),
			})
		}
	}
	return breadcrumbs, nil
}

func getPageActions(adminSite *admin.Admin, rq *http.Request, p *PageNode) []admin.Action {
	var actions = make([]admin.Action, 0)
	if p.ID() == 0 {
		return actions
	}

	if p.StatusFlags.Is(StatusFlagPublished) {
		actions = append(actions, admin.Action{
			Icon:   "icon-view",
			Target: "_blank",
			Title:  trans.T(rq.Context(), "View Live"),
			URL:    URLPath(p),
		})
	}

	// Gate the revisions action link on object-level pages:view_revisions permission to match the revision list view.
	if django.AppInstalled("revisions") && permissions.HasObjectPermission(rq, p, "pages:view_revisions") {
		actions = append(actions, admin.Action{
			Icon:  "icon-history",
			Title: trans.T(rq.Context(), "Revisions"),
			URL:   adminSite.Reverse("pages:revisions", p.ID()),
		})
	}

	if django.AppInstalled("auditlogs") && permissions.HasPermission(rq, "auditlogs:list") {
		var u = adminSite.Reverse(
			"auditlogs",
		)

		var url, err = url.Parse(u)
		if err != nil {
			return actions
		}

		var q = url.Query()
		q.Set(
			"filters-object_id",
			strconv.Itoa(int(p.ID())),
		)
		q.Set(
			"filters-content_type",
			contenttypes.NewContentType(p).ShortTypeName(),
		)
		url.RawQuery = q.Encode()

		actions = append(actions, admin.Action{
			Icon:  "icon-history",
			Title: trans.T(rq.Context(), "History"),
			URL:   url.String(),
		})
	}

	return actions
}

func addNextUrl(current string, next string) string {
	if next == "" {
		return current
	}
	if current == "" {
		assert.Fail("current url is empty")
		return ""
	}

	var u, err = url.Parse(current)
	if err != nil {
		return current
	}
	var q = u.Query()
	q.Set("_next", next)
	u.RawQuery = q.Encode()
	return u.String()
}

func PageEditForm(r *http.Request, instance Page) *panels.PanelForm[*modelforms.BaseModelForm[attrs.Definer], attrs.Definer] {
	var fieldDefs = attrs.Define(r.Context(), instance)
	var definition = DefinitionForObject(instance)
	var panel []panels.Panel
	if definition == nil || definition.EditPanels == nil {
		panel = make([]panels.Panel, 0, fieldDefs.Len())
		for _, def := range fieldDefs.Fields() {
			var formField = def.FormField()
			if formField == nil {
				continue
			}

			panel = append(panel, panels.FieldPanel(def.Name()))
		}
	} else {
		panel = definition.EditPanels(r, instance)
	}

	var form = modelforms.NewBaseModelForm[attrs.Definer](r.Context(), instance)
	var adminForm = panels.NewPanelForm(r, form, panel...)
	return adminForm
}
