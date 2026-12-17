package treenode

import (
	"context"
	"database/sql"
	stderrors "errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/contrib/chooser"
	"github.com/Nigel2392/go-django/contrib/messages"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
)

const (
	defaultTreeMoveTemplate = "treenode/admin/move.tmpl"
	moveParentFieldName     = "new-parent"
)

var (
	_ admin.AdminView    = TreeNodeMoveView[Model]{}
	_ views.BindableView = TreeNodeMoveView[Model]{}
	_ views.MethodsView  = TreeNodeMoveView[Model]{}
	_ views.ErrorHandler = TreeNodeMoveView[Model]{}
)

// TreeNodeMoveView moves a non-root tree node and its subtree under a new
// parent node chosen via Chooser (or a custom ParentWidget).
type TreeNodeMoveView[T Model] struct {
	admin.BaseAdminView[admin.Model]

	// TemplateName overrides the default "treenode/admin/move.tmpl" template.
	TemplateName string

	// Chooser supplies the tree chooser widget used to select the new parent.
	Chooser *chooser.ChooserDefinition[T]

	// ParentWidget overrides the widget for the new-parent field when Chooser is nil or customized.
	ParentWidget func(r *http.Request, node T) widgets.Widget

	// ValidateMove runs optional custom validation before MoveNode is called.
	// Any returned error is added to the "new-parent" form field.
	ValidateMove func(r *http.Request, node, newParent T) error

	// MoveNode overrides how the node is moved. Defaults to TreeQuerySet.MoveNode.
	MoveNode func(ctx context.Context, node, newParent T) error

	// ChangeContext allows customizing the template context before rendering.
	ChangeContext func(r *http.Request, node T, c ctx.Context) (ctx.Context, error)

	// OnSuccess runs after a successful move. Return true if the response was already written.
	OnSuccess func(w http.ResponseWriter, r *http.Request, node, newParent T) bool
}

func (v TreeNodeMoveView[T]) ServeXXX(http.ResponseWriter, *http.Request) {}

func (v TreeNodeMoveView[T]) Methods() []string {
	return []string{http.MethodGet, http.MethodPost}
}

func (v TreeNodeMoveView[T]) Bind(_ http.ResponseWriter, r *http.Request) (views.View, error) {
	adminSite := v.Admin
	if adminSite == nil {
		adminSite = admin.AdminFromContext(r.Context())
	}
	if adminSite == nil || v.Model == nil {
		return nil, except.RaiseInternalServerError("Move view is missing Admin or Model")
	}

	perms := v.Permissions
	if len(perms) == 0 {
		perms = []string{adminSite.Permission("move")}
	}

	// Check model-level move permission before loading the node to avoid probing.
	if !permissions.HasObjectPermission(r, v.Model.GetObject(), perms...) {
		return &deniedMoveRedirectView{admin: adminSite}, nil
	}

	id := mux.Vars(r).Get(TreeNodeIDVariableName)
	if id == "" {
		return nil, except.RaiseBadRequest(trans.T(r.Context(), "%s ID is required", v.Model.GetLabel(r.Context())))
	}

	modelObj := v.Model.GetObject().(T)
	node, err := NewTreeQuerySet(modelObj).WithContext(r.Context()).GetNodeByID(id)
	if err != nil {
		if except.GetServerError(err) != nil {
			return nil, err
		}
		if stderrors.Is(err, errors.NoRows) || stderrors.Is(err, sql.ErrNoRows) {
			return nil, except.RaiseNotFound(trans.T(r.Context(), "%s not found", v.Model.GetLabel(r.Context())))
		}
		if stderrors.Is(err, errors.ValueError) || stderrors.Is(err, errors.FieldNull) || stderrors.Is(err, strconv.ErrSyntax) {
			return nil, except.RaiseBadRequest(trans.T(r.Context(), "Invalid %s ID", v.Model.GetLabel(r.Context())))
		}
		return nil, fmt.Errorf("failed to get node: %w", err)
	}
	if attrs.IsZero(node) {
		return nil, except.RaiseNotFound(trans.T(r.Context(), "%s not found", v.Model.GetLabel(r.Context())))
	}
	if !permissions.HasObjectPermission(r, node, perms...) {
		return &deniedMoveRedirectView{admin: adminSite}, nil
	}
	if node.TreeNodeObject().IsRoot() {
		return nil, except.RaiseBadRequest(trans.T(r.Context(), "Root %s cannot be moved", v.Model.GetLabel(r.Context())))
	}

	tplName := v.TemplateName
	baseKey := adminSite.Name()
	if tplName == "" {
		tplName = defaultTreeMoveTemplate
		registerTreeAssets(adminSite)
		baseKey = treeAdminTemplateKey(adminSite)
	}

	return &boundTreeMoveView[T]{
		BaseView: views.BaseView{
			AllowedMethods:  []string{http.MethodGet, http.MethodPost},
			BaseTemplateKey: baseKey,
			TemplateName:    tplName,
		},
		templateName:  tplName,
		Admin:         adminSite,
		Model:         v.Model,
		Permissions:   perms,
		Node:          node,
		Chooser:       v.Chooser,
		ParentWidget:  v.ParentWidget,
		ValidateMove:  v.ValidateMove,
		MoveNode:      v.MoveNode,
		ChangeContext: v.ChangeContext,
		OnSuccess:     v.OnSuccess,
	}, nil
}

type deniedMoveRedirectView struct {
	admin *admin.Admin
}

func (*deniedMoveRedirectView) ServeXXX(http.ResponseWriter, *http.Request) {}

func (v *deniedMoveRedirectView) Setup(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
	v.admin.Redirects.Login(w, r, r.URL.Path)
	return nil, nil
}

type boundTreeMoveView[T Model] struct {
	views.BaseView
	templateName  string
	Admin         *admin.Admin
	Model         admin.Model
	Permissions   []string
	Node          T
	CurrentParent T
	HasParent     bool
	Params        httputils.RequestParameters
	Form          *forms.BaseForm
	Chooser       *chooser.ChooserDefinition[T]
	ParentWidget  func(r *http.Request, node T) widgets.Widget
	ValidateMove  func(r *http.Request, node, newParent T) error
	MoveNode      func(ctx context.Context, node, newParent T) error
	ChangeContext func(r *http.Request, node T, c ctx.Context) (ctx.Context, error)
	OnSuccess     func(w http.ResponseWriter, r *http.Request, node, newParent T) bool
}

func (v *boundTreeMoveView[T]) Setup(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request) {
	req, params, err := httputils.RequestParametersForModel(r, v.Node)
	if err != nil {
		except.Fail(http.StatusInternalServerError, err)
		return nil, nil
	}
	r = req
	v.Params = params

	modelObj := v.Model.GetObject().(T)
	tn := v.Node.TreeNodeObject()
	if tn.Depth > 0 && tn.Path != "" {
		if parent, err := NewTreeQuerySet(modelObj).WithContext(r.Context()).ParentNode(tn.Path, int(tn.Depth)); err == nil {
			v.CurrentParent = parent
			v.HasParent = true
		}
	}

	fieldOpts := []func(fields.Field){
		fields.Name(moveParentFieldName),
		fields.Label(trans.S("New Parent %s", v.Model.GetLabel(r.Context()))),
		fields.Required(true),
		fields.HelpText(trans.S("Select the new parent — this cannot be the node itself or one of its children.")),
	}
	if v.ParentWidget != nil {
		if wgt := v.ParentWidget(r, v.Node); wgt != nil {
			fieldOpts = append(fieldOpts, fields.Widget(wgt))
		}
	} else if v.Chooser != nil {
		fieldOpts = append(fieldOpts, fields.Widget(v.Chooser.NewChooserWidget(nil)))
	}

	v.Form = forms.NewBaseForm(
		r.Context(),
		forms.WithRequestData(http.MethodPost, r),
		forms.WithFields(fields.CharField(fieldOpts...)),
	)
	if v.HasParent {
		v.Form.SetInitial(map[string]any{
			moveParentFieldName: v.CurrentParent,
		})
	}

	return w, r
}

func (v *boundTreeMoveView[T]) GetContext(req *http.Request) (ctx.Context, error) {
	c := v.Admin.NewContext(req, nil)
	c.Set("app", v.Model.App())
	c.Set("model", v.Model)
	c.Set("node", v.Node)
	c.Set("instance", v.Node)
	c.Set("form", v.Form)

	if next := req.FormValue("_next"); next != "" {
		c.Set("NextURL", next)
		c.Set("BackURL", next)
	} else if v.HasParent {
		if parentURL, impl, err := v.Admin.ModelURL(v.Model, URL_CHILDREN, v.CurrentParent.TreeNodeObject().ID()); impl && err == nil {
			c.Set("BackURL", v.Params.EncodeForURL(parentURL))
		}
	} else if childrenURL, impl, err := v.Admin.ModelURL(v.Model, URL_CHILDREN, v.Node.TreeNodeObject().ID()); impl && err == nil {
		c.Set("BackURL", v.Params.EncodeForURL(childrenURL))
	}

	breadcrumbs, err := NodeBreadcrumbs(req, v.Admin, v.Model, v.Node, false)
	if err != nil {
		return nil, err
	}

	c.SetPage(admin.PageOptions{
		TitleFn:     trans.S("Move %s %q", v.Model.GetLabel(req.Context()), attrs.ToString(v.Node)),
		SubtitleFn:  trans.S("Moving a %s will change its position in the hierarchy", v.Model.GetLabel(req.Context())),
		BreadCrumbs: breadcrumbs,
	})

	if v.ChangeContext != nil {
		return v.ChangeContext(req, v.Node, c)
	}
	return c, nil
}

func (v *boundTreeMoveView[T]) ServePOST(w http.ResponseWriter, r *http.Request) {
	if !forms.IsValid(r.Context(), v.Form) {
		v.renderForm(w, r)
		return
	}

	cleaned := v.Form.CleanedData()
	rawParent := cleaned[moveParentFieldName]
	var parentPK any = rawParent
	if def, ok := rawParent.(attrs.Definer); ok {
		parentPK = attrs.PrimaryKey(r.Context(), def)
	}

	modelObj := v.Model.GetObject().(T)
	qs := NewTreeQuerySet(modelObj).WithContext(r.Context())
	newParent, err := qs.GetNodeByID(parentPK)
	if err != nil {
		v.Form.AddError(moveParentFieldName, err)
		v.renderForm(w, r)
		return
	}

	if !permissions.HasObjectPermission(r, newParent, v.Permissions...) {
		v.Admin.Redirects.Login(w, r, r.URL.Path)
		return
	}

	if v.ValidateMove != nil {
		if err := v.ValidateMove(r, v.Node, newParent); err != nil {
			v.Form.AddError(moveParentFieldName, err)
			v.renderForm(w, r)
			return
		}
	}

	if v.MoveNode != nil {
		err = v.MoveNode(r.Context(), v.Node, newParent)
	} else {
		err = qs.MoveNode(v.Node, newParent)
	}
	if err != nil {
		v.Form.AddError(moveParentFieldName, err)
		v.renderForm(w, r)
		return
	}

	if v.OnSuccess != nil && v.OnSuccess(w, r, v.Node, newParent) {
		return
	}

	messages.Success(r, trans.T(r.Context(), "Successfully moved %s under %s", attrs.ToString(v.Node), attrs.ToString(newParent)))

	if next := r.FormValue("_next"); next != "" {
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}

	if parentURL, impl, err := v.Admin.ModelURL(v.Model, URL_CHILDREN, newParent.TreeNodeObject().ID()); impl && err == nil {
		http.Redirect(w, r, v.Params.EncodeForURL(parentURL), http.StatusSeeOther)
		return
	}

	if rootURL, impl, err := v.Admin.ModelURL(v.Model, admin.URL_INDEX); impl && err == nil {
		http.Redirect(w, r, v.Params.EncodeForURL(rootURL), http.StatusSeeOther)
		return
	}

	v.Admin.Redirects.Home(w, r)
}

func (v *boundTreeMoveView[T]) renderForm(w http.ResponseWriter, r *http.Request) {
	c, err := v.GetContext(r)
	if err != nil {
		except.Fail(http.StatusInternalServerError, err)
		return
	}
	if err := v.BaseView.Render(w, r, []string{v.templateName}, c); err != nil {
		except.Fail(http.StatusInternalServerError, err)
	}
}
