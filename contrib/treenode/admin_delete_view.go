package treenode

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/contrib/messages"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
)

const defaultTreeDeleteTemplate = "treenode/admin/delete.tmpl"

var (
	_ admin.DeleteView     = TreeNodeDeleteView[Model]{}
	_ views.BindableView   = TreeNodeDeleteView[Model]{}
	_ views.ErrorHandler   = TreeNodeDeleteView[Model]{}
	_ admin.BulkDeleteView = TreeNodeBulkDeleteView[Model]{}
	_ views.BindableView   = TreeNodeBulkDeleteView[Model]{}
	_ views.ErrorHandler   = TreeNodeBulkDeleteView[Model]{}
)

// TreeNodeDeleteView deletes a tree node and its entire subtree, displaying all
// affected descendants on confirmation and redirecting back to the parent node
// (or root list) on completion.
type TreeNodeDeleteView[T Model] struct {
	admin.BaseAdminView[admin.DeleteableModel[T]]

	TemplateName    string
	GetInstance     func(r *http.Request, adminSite *admin.Admin, model admin.DeleteableModel[T], id string) (T, error)
	DeleteInstances func(ctx context.Context, instances []T) error
}

func (v TreeNodeDeleteView[T]) ServeXXX(http.ResponseWriter, *http.Request) {}

func (v TreeNodeDeleteView[T]) Bind(w http.ResponseWriter, r *http.Request) (views.View, error) {
	adminSite := v.Admin
	if adminSite == nil {
		adminSite = admin.AdminFromContext(r.Context())
	}
	perms := v.Permissions
	if len(perms) == 0 && adminSite != nil {
		perms = []string{adminSite.Permission(admin.PERM_DELETE)}
	}
	return admin.AdminDeleteView[T]{
		BaseAdminView: v.BaseAdminView,
		GetInstance:   v.GetInstance,
		GetHandler: func(_ *http.Request, instances []T) views.View {
			return newBoundTreeDeleteView(adminSite, v.Model, v.TemplateName, perms, instances, v.DeleteInstances)
		},
	}.Bind(w, r)
}

// TreeNodeBulkDeleteView deletes multiple selected tree nodes and their
// subtrees, showing all deduplicated affected descendants on confirmation.
type TreeNodeBulkDeleteView[T Model] struct {
	admin.BaseAdminView[admin.BulkDeleteableModel]

	TemplateName    string
	GetQuerySet     func(r *http.Request, adminSite *admin.Admin, model admin.Model) *queries.QuerySet[T]
	Prefetch        searches.Prefetch
	DeleteInstances func(ctx context.Context, instances []T) error
}

func (v TreeNodeBulkDeleteView[T]) ServeXXX(http.ResponseWriter, *http.Request) {}

func (v TreeNodeBulkDeleteView[T]) Bind(w http.ResponseWriter, r *http.Request) (views.View, error) {
	adminSite := v.Admin
	if adminSite == nil {
		adminSite = admin.AdminFromContext(r.Context())
	}
	perms := v.Permissions
	if len(perms) == 0 && adminSite != nil {
		perms = []string{
			adminSite.Permission(admin.PERM_BULK_ACTIONS),
			adminSite.Permission(admin.PERM_DELETE),
		}
	}
	return admin.AdminBulkDeleteView[T]{
		BaseAdminView: v.BaseAdminView,
		GetQuerySet:   v.GetQuerySet,
		Prefetch:      v.Prefetch,
		GetHandler: func(_ *http.Request, instances []T) views.View {
			return newBoundTreeDeleteView(adminSite, v.Model, v.TemplateName, perms, instances, v.DeleteInstances)
		},
	}.Bind(w, r)
}

type boundTreeDeleteView[T Model] struct {
	views.BaseView
	Admin           *admin.Admin
	Model           admin.Model
	Permissions     []string
	Targets         []T
	Nodes           []T
	Parent          T
	HasParent       bool
	Params          httputils.RequestParameters
	DeleteInstances func(ctx context.Context, instances []T) error
}

func newBoundTreeDeleteView[T Model](
	adminSite *admin.Admin,
	model admin.Model,
	templateName string,
	perms []string,
	targets []T,
	deleteInstances func(ctx context.Context, instances []T) error,
) *boundTreeDeleteView[T] {
	baseKey := adminSite.Name()
	if templateName == "" {
		templateName = defaultTreeDeleteTemplate
		registerTreeAssets(adminSite)
		baseKey = treeAdminTemplateKey(adminSite)
	}
	return &boundTreeDeleteView[T]{
		BaseView: views.BaseView{
			AllowedMethods:  []string{http.MethodGet, http.MethodPost},
			BaseTemplateKey: baseKey,
			TemplateName:    templateName,
		},
		Admin:           adminSite,
		Model:           model,
		Permissions:     perms,
		Targets:         targets,
		DeleteInstances: deleteInstances,
	}
}

func (v *boundTreeDeleteView[T]) Setup(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
	if len(v.Targets) == 0 {
		except.Fail(http.StatusNotFound, trans.T(r.Context(), "No instances found to delete"))
		return nil, nil
	}

	req, params, err := httputils.RequestParametersForModel(r, v.Targets[0])
	if err != nil {
		except.Fail(http.StatusInternalServerError, err)
		return nil, nil
	}
	r = req
	v.Params = params

	modelObj := v.Model.GetObject().(T)
	qs := NewTreeQuerySet(modelObj).WithContext(r.Context())

	pathExprs := make([]*expr.ExprNode, 0, len(v.Targets))
	for _, target := range v.Targets {
		if tn := target.TreeNodeObject(); tn.Path != "" {
			pathExprs = append(pathExprs, expr.Expr("Path", expr.LOOKUP_STARTSWITH, tn.Path))
		}
	}
	if len(pathExprs) > 0 {
		nodes, err := qs.Filter(expr.Or(pathExprs...)).OrderBy("Path").AllNodes()
		if err != nil {
			except.Fail(http.StatusInternalServerError, err)
			return nil, nil
		}
		v.Nodes = nodes
	} else {
		v.Nodes = v.Targets
	}

	for _, node := range v.Nodes {
		if !permissions.HasObjectPermission(r, node, v.Permissions...) {
			v.Admin.Redirects.Login(w, r, r.URL.Path)
			return nil, nil
		}
	}

	if len(v.Targets) == 1 {
		tn := v.Targets[0].TreeNodeObject()
		if tn.Depth > 0 && tn.Path != "" {
			parent, err := qs.ParentNode(tn.Path, int(tn.Depth))
			if err == nil {
				v.Parent = parent
				v.HasParent = true
			}
		}
	}

	return w, r
}

func (v *boundTreeDeleteView[T]) pkList(c context.Context) []any {
	pks := make([]any, len(v.Targets))
	for i, target := range v.Targets {
		pks[i] = attrs.PrimaryKey(c, target)
	}
	return pks
}

func (v *boundTreeDeleteView[T]) GetContext(req *http.Request) (ctx.Context, error) {
	c := v.Admin.NewContext(req, nil)
	c.Set("app", v.Model.App())
	c.Set("model", v.Model)
	c.Set("instances", v.Targets)
	c.Set("pk_list", v.pkList(req.Context()))
	c.Set("Nodes", v.Nodes)
	c.Set("DeleteURL", req.URL.RequestURI())

	descendants := len(v.Nodes) - len(v.Targets)
	if descendants < 0 {
		descendants = 0
	}
	c.Set("DescendantCount", descendants)

	targetPKs := make(map[any]bool, len(v.Targets))
	for _, t := range v.Targets {
		targetPKs[attrs.PrimaryKey(req.Context(), t)] = true
	}
	c.Set("TargetPKs", targetPKs)

	if len(v.Targets) == 1 {
		c.Set("instance", v.Targets[0])
	}

	if next := req.FormValue("_next"); next != "" {
		c.Set("NextURL", next)
		c.Set("BackURL", next)
	} else if len(v.Targets) == 1 {
		if childrenURL, impl, err := v.Admin.ModelURL(v.Model, URL_CHILDREN, v.Targets[0].TreeNodeObject().ID()); impl && err == nil {
			c.Set("BackURL", v.Params.EncodeForURL(childrenURL))
		}
	} else if rootURL, impl, err := v.Admin.ModelURL(v.Model, admin.URL_INDEX); impl && err == nil {
		c.Set("BackURL", v.Params.EncodeForURL(rootURL))
	}

	pageOpts := admin.PageOptions{
		TitleFn: func(c context.Context) string {
			if len(v.Targets) == 1 {
				return trans.T(c, "Delete %s", v.Model.GetLabel(c))
			}
			return trans.T(c, "Delete %d %s", len(v.Targets), v.Model.GetPluralLabel(c))
		},
		SubtitleFn: func(c context.Context) string {
			if len(v.Targets) == 1 {
				return trans.T(c, "Are you sure you want to delete %q?", attrs.ToString(v.Targets[0]))
			}
			return trans.T(c, "Are you sure you want to delete these %s?", v.Model.GetPluralLabel(c))
		},
	}
	if len(v.Targets) == 1 {
		if breadcrumbs, err := NodeBreadcrumbs(req, v.Admin, v.Model, v.Targets[0], false); err == nil {
			pageOpts.BreadCrumbs = breadcrumbs
		}
	}
	c.SetPage(pageOpts)

	return c, nil
}

func (v *boundTreeDeleteView[T]) ServePOST(w http.ResponseWriter, r *http.Request) {
	definerInstances := make([]attrs.Definer, len(v.Targets))
	for i, target := range v.Targets {
		definerInstances[i] = target
	}
	for hook := range admin.HOOK_MODEL_DELETE.Iter {
		hook(v.Admin, r, v.Model, definerInstances)
	}

	var err error
	if v.DeleteInstances != nil {
		err = v.DeleteInstances(r.Context(), v.Targets)
	} else {
		_, err = NewTreeQuerySet(v.Model.GetObject().(T)).WithContext(r.Context()).Delete(v.Targets...)
	}

	var pks any
	pkList := v.pkList(r.Context())
	if len(pkList) == 1 {
		pks = pkList[0]
	} else {
		pks = pkList
	}

	if err != nil {
		messages.Error(r, trans.T(r.Context(), "Failed to delete %s (%v): %v", v.Model.GetLabel(r.Context()), pks, err))
	} else {
		messages.Warning(r, trans.T(r.Context(), "Successfully deleted %s (%v)", v.Model.GetLabel(r.Context()), pks))
	}

	if nextURL := r.FormValue("_next"); nextURL != "" {
		pointsToDeleted := false
		if parsed, err := url.Parse(nextURL); err == nil {
			cleanTarget := strings.TrimRight(parsed.Path, "/")
			for _, node := range v.Nodes {
				pk := node.TreeNodeObject().ID()
				for _, viewName := range []string{URL_CHILDREN, admin.URL_EDIT, admin.URL_DELETE, URL_MOVE} {
					if u, impl, err := v.Admin.ModelURL(v.Model, viewName, pk); impl && err == nil && strings.TrimRight(u, "/") == cleanTarget {
						pointsToDeleted = true
						break
					}
				}
				if pointsToDeleted {
					break
				}
			}
		}
		if !pointsToDeleted {
			http.Redirect(w, r, nextURL, http.StatusSeeOther)
			return
		}
	}

	if v.HasParent {
		if parentURL, impl, err := v.Admin.ModelURL(v.Model, URL_CHILDREN, v.Parent.TreeNodeObject().ID()); impl && err == nil {
			http.Redirect(w, r, v.Params.EncodeForURL(parentURL), http.StatusSeeOther)
			return
		}
	}

	if rootURL, impl, err := v.Admin.ModelURL(v.Model, admin.URL_INDEX); impl && err == nil {
		http.Redirect(w, r, v.Params.EncodeForURL(rootURL), http.StatusSeeOther)
		return
	}

	v.Admin.Redirects.Home(w, r)
}
