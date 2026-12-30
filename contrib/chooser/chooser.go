package chooser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"

	"github.com/Nigel2392/go-django/internal/once"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/goldcrest"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
)

// HOOK_MODEL_ADD and HOOK_BUILD_ROUTING identify chooser lifecycle hooks so callers can extend routing and permission checks without coupling chooser to a specific site.
const (
	HOOK_MODEL_ADD     = "chooser:model:add"
	HOOK_BUILD_ROUTING = "chooser:build_routing"
)

type ChooserModelHookFunc[T attrs.Definer] func(*http.Request, *ChooserDefinition[T], T)

// BuildRoutingHookFunc runs during ChooserDefinition.BuildRouting to configure permissions or routes for the mounted chooser.
type BuildRoutingHookFunc func(m mux.Multiplexer, c Chooser) error

// Chooser exposes non-generic routing and permission hooks on *ChooserDefinition[T] for external mounting integrations.
type Chooser interface {
	GetModel() attrs.Definer
	GetRoute() *mux.Route
	CanCreate() bool
	SetListPermissionsFn(fn func(req *http.Request) []string)
	SetCanCreateFn(fn func(req *http.Request) bool)
}

var _ Chooser = (*ChooserDefinition[attrs.Definer])(nil)

type ChooserDefinition[T attrs.Definer] struct {
	Model         T
	Title         any // string or func(ctx context.Context) string
	Labels        map[string]func(ctx context.Context) string
	PreviewString func(ctx context.Context, instance T) string
	ExtraData     func(ctx context.Context, instance T) map[string]any

	ListPage   *ChooserListPage[T]
	CreatePage *ChooserFormPage[T]

	MediaFn         func() media.Media
	URLArgsForRoute func(context.Context, *ChooserDefinition[T]) []any
	Route           *mux.Route
	once            once.OnceErr

	listPermissionsFn func(req *http.Request) []string
	canCreateFn       func(req *http.Request) bool
}

type WrappedModel[T attrs.Definer] struct {
	Model      T
	Definition *ChooserDefinition[T]
	Context    context.Context
}

func WrapModels[T attrs.Definer](ctx context.Context, def *ChooserDefinition[T], models []T) []*WrappedModel[T] {
	var wrappedModels []*WrappedModel[T]
	for _, model := range models {
		var wrappedModel = WrapModel(ctx, def, model)
		if wrappedModel == nil {
			continue
		}

		wrappedModels = append(
			wrappedModels,
			wrappedModel,
		)
	}
	return wrappedModels
}

func WrapModel[T attrs.Definer](ctx context.Context, def *ChooserDefinition[T], model T) *WrappedModel[T] {
	if reflect.ValueOf(model).IsNil() {
		return nil
	}

	return &WrappedModel[T]{
		Model:      model,
		Definition: def,
		Context:    ctx,
	}
}

func (w *WrappedModel[T]) PreviewHTML() string {
	return w.Definition.GetPreviewString(w.Context, w.Model)
}

func (w *WrappedModel[T]) ExtraData() map[string]any {
	return w.Definition.GetExtraData(w.Context, w.Model)
}

func (c *ChooserDefinition[T]) ensureWasSetup() {
	if !c.once.Done() {
		except.Fail(
			http.StatusInternalServerError,
			"ensure the choosers routes are registered before use: %T",
			c.Model,
		)
	}
}

func (c *ChooserDefinition[T]) setup() error {
	if c.Title == nil {
		return errors.ValueError.Wrap("ChooserDefinition.Title cannot be nil")
	}

	if reflect.ValueOf(c.Model).IsNil() {
		return errors.TypeMismatch.Wrap("ChooserDefinition.Model cannot be nil")
	}

	if err := c.setupListPage(); err != nil {
		return errors.Wrapf(err, "failed to initialize list page for %T", c.Model)
	}

	c.setupCreatePage()

	return nil
}

func (c *ChooserDefinition[T]) FindUrl(ctx context.Context, names ...string) (string, error) {

	var args []any
	if c.URLArgsForRoute != nil {
		args = c.URLArgsForRoute(ctx, c)
	}

	return c.findUrl(args, names...)
}

func (c *ChooserDefinition[T]) findUrl(args []any, names ...string) (string, error) {
	match, ok := c.Route.Find(append([]string{c.Route.Name}, names...))
	if !ok {
		return "", errors.Wrapf(mux.ErrRouteNotFound, "%T.FindUrl(%v)", c, names)
	}

	url, err := match.Path.Reverse(args...)
	if err != nil {
		return url, errors.Wrapf(err, "%T.FindUrl(%v)", c, names)
	}

	return url, nil
}

func (c *ChooserDefinition[T]) setupListPage() error {
	if c.ListPage == nil {
		c.ListPage = &ChooserListPage[T]{}
	}

	// Ensure ListPage references its parent definition so permission hooks are available immediately after setup.
	c.ListPage._Definition = c

	if len(c.ListPage.AllowedMethods) == 0 {
		c.ListPage.AllowedMethods = []string{"GET"}
	}

	if c.ListPage.PerPage == 0 {
		c.ListPage.PerPage = 20
	}

	var (
		meta = attrs.GetModelMeta(c.Model)
		defs = meta.Definitions()
	)

	if len(c.ListPage.Fields) == 0 {

		fields := defs.Fields()
		c.ListPage.Fields = make([]string, 0, len(fields))

		for _, field := range fields {
			var rel = field.Rel()
			if rel == nil {
				continue
			}
			var relType = rel.Type()
			var relThrough = rel.Through()
			switch {
			case relType == attrs.RelManyToOne,
				relType == attrs.RelOneToOne && relThrough == nil:
				continue
			default:
			}

			c.ListPage.Fields = append(
				c.ListPage.Fields,
				field.Name(),
			)
		}

	}

	if len(c.ListPage.Labels) == 0 {
		c.ListPage.Labels = make(map[string]func(ctx context.Context) string)
		for _, name := range c.ListPage.Fields {
			field, ok := defs.Field(name)
			if !ok {
				return errors.FieldNotFound.Wrapf(
					"field %q not found in model %T",
					name, c.Model,
				)
			}

			c.ListPage.Labels[name] = field.Label
		}
	}

	if len(c.ListPage.Columns) == 0 {
		var newCols = make(map[string]list.ListColumn[T], len(c.ListPage.Fields))
		for _, name := range c.ListPage.Fields {
			newCols[name] = c.GetColumn(name)
		}
		c.ListPage.Columns = newCols
	}

	return nil

}

func (c *ChooserDefinition[T]) setupCreatePage() {
	if c.CreatePage == nil {
		return
	}

	c.CreatePage._Definition = c

	if len(c.CreatePage.AllowedMethods) == 0 {
		c.CreatePage.AllowedMethods = []string{"POST"}
	}
}

func (c *ChooserDefinition[T]) GetTitle(ctx context.Context) string {
	c.ensureWasSetup()
	var title, ok = trans.GetText(ctx, c.Title)
	if ok {
		return title
	}
	assert.Fail("ChooserDefinition.Title must be a string or a function that returns a string")
	return ""
}

func (o *ChooserDefinition[T]) GetLabel(labels map[string]func(context.Context) string, field string, default_ any) func(ctx context.Context) string {
	if labels != nil {
		var label, ok = labels[field]
		if ok {
			return label
		}
	}
	if o.Labels != nil {
		var label, ok = o.Labels[field]
		if ok {
			return label
		}
	}
	if fn := trans.GetTextFunc(default_); fn != nil {
		return fn
	}
	assert.Fail("ChooserDefinition.GetLabel: default_ must be a string or a function that returns a string")
	return nil
}

func (c *ChooserDefinition[T]) GetPreviewString(ctx context.Context, instance attrs.Definer) (previewString string) {
	c.ensureWasSetup()
	if c.PreviewString != nil {
		previewString = c.PreviewString(ctx, instance.(T))
	}

	if previewString == "" {
		previewString = attrs.ToString(instance)
	}

	if previewString == "" {
		previewString = fmt.Sprintf(
			"%T(%v)",
			instance, attrs.PrimaryKey(ctx, instance),
		)
	}

	return previewString
}

func (o *ChooserDefinition[T]) GetColumn(field string) list.ListColumn[T] {
	if o.ListPage.Columns != nil {
		var col, ok = o.ListPage.Columns[field]
		if ok {
			return col
		}
	}

	return list.Column[T](
		o.GetLabel(o.Labels, field, field),
		o.FormatColumn(field),
	)
}

func (o *ChooserDefinition[T]) FormatColumn(field string) any {
	if o.ListPage.Format == nil {
		return field
	}

	var format, ok = o.ListPage.Format[field]
	if !ok {
		return field
	}

	return func(_ *http.Request, defs attrs.Definitions, _ attrs.Definer) interface{} {
		var value = defs.Get(field)
		return format(value)
	}
}

func (c *ChooserDefinition[T]) GetExtraData(ctx context.Context, instance attrs.Definer) map[string]any {
	c.ensureWasSetup()
	if c.ExtraData != nil {
		return c.ExtraData(ctx, instance.(T))
	}
	return map[string]any{}
}

func (c *ChooserDefinition[T]) GetModel() attrs.Definer {
	return attrs.NewObject[attrs.Definer](context.Background(), c.Model)
}

func (c *ChooserDefinition[T]) GetRoute() *mux.Route {
	return c.Route
}

func (c *ChooserDefinition[T]) SetListPermissionsFn(fn func(req *http.Request) []string) {
	c.listPermissionsFn = fn
}

func (c *ChooserDefinition[T]) SetCanCreateFn(fn func(req *http.Request) bool) {
	c.canCreateFn = fn
}

// listPermissions and canCreateForRequest evaluate explicit page permissions or routing-hook callbacks without hardcoding site-specific names.
func (c *ChooserDefinition[T]) listPermissions(req *http.Request) []string {
	if c.ListPage != nil && len(c.ListPage.Permissions) > 0 {
		return c.ListPage.Permissions
	}
	if c.listPermissionsFn != nil {
		return c.listPermissionsFn(req)
	}
	return nil
}

func (c *ChooserDefinition[T]) canCreateForRequest(req *http.Request) bool {
	if !c.CanCreate() {
		return false
	}
	if c.canCreateFn != nil && !c.canCreateFn(req) {
		return false
	}
	if c.CreatePage != nil && len(c.CreatePage.Permissions) > 0 {
		return permissions.HasObjectPermission(req, c.Model, c.CreatePage.Permissions...)
	}
	return true
}

func (c *ChooserDefinition[T]) CanCreate() bool {
	return c.CreatePage != nil
}

func (c *ChooserDefinition[T]) ListView() views.View {
	if c.ListPage != nil {
		c.ListPage._Definition = c
	}
	return c.ListPage
}

func (c *ChooserDefinition[T]) CreateView() views.View {
	if c.CreatePage != nil {
		c.CreatePage._Definition = c
	}
	return c.CreatePage
}

func (c *ChooserDefinition[T]) Media() media.Media {
	c.ensureWasSetup()
	if c.MediaFn != nil {
		return c.MediaFn()
	}
	return media.NewMedia()
}

func (c *ChooserDefinition[T]) GetContext(req *http.Request, page, bound views.View) *ModalContext[T] {
	c.ensureWasSetup()
	var ctx = ctx.RequestContext(req)
	ctx.Set("chooser", c)
	ctx.Set("chooser_page", page)
	ctx.Set("chooser_view", bound)

	args, err := mux.ReverseArgs(req)
	if err != nil {
		logger.Errorf(req.Context(),

			"error during choosers' list route reverse args retrieval: %v", err)
		except.Fail(http.StatusInternalServerError, "error retrieving model URL arguments")
		return nil
	}

	listUrl, err := c.findUrl(args, "list")
	if err != nil {
		logger.Errorf(req.Context(),

			"error during choosers' list route path reversal: %v", err)
		except.Fail(http.StatusInternalServerError, "error retrieving list model URL")
		return nil
	}

	params, _ := httputils.RequestParametersFromContext(req.Context())
	urlMap := map[string]string{
		"choose": params.EncodeForURL(listUrl),
	}

	// Only expose the create URL in modal context when creation is permitted for the current request.
	if c.canCreateForRequest(req) {
		createUrl, err := c.findUrl(args, "create")
		if err != nil {
			logger.Errorf(req.Context(),

				"error during choosers' create route path reversal: %v", err)
			except.Fail(http.StatusInternalServerError, "error retrieving create model URL")
			return nil
		}

		urlMap["create"] = params.EncodeForURL(createUrl)
	}

	ctx.Set("urls", urlMap)

	return &ModalContext[T]{
		ContextWithRequest: ctx,
		Definition:         c,
		View:               bound,
	}
}

type ChooserResponse struct {
	HTML      string         `json:"html"`
	Preview   string         `json:"preview,omitempty"`
	ExtraData map[string]any `json:"data,omitempty"`
	PK        any            `json:"pk,omitempty"`
}

func (c *ChooserDefinition[T]) Render(w http.ResponseWriter, req *http.Request, context ctx.Context, base, template string) error {
	c.ensureWasSetup()
	var buf = new(bytes.Buffer)
	if err := tpl.FRender(buf, context, base, template); err != nil {
		return err
	}

	var response = ChooserResponse{
		HTML: buf.String(),
	}

	return json.NewEncoder(w).Encode(response)
}

func (c *ChooserDefinition[T]) BuildRouting(m mux.Multiplexer) error {
	onceReady()

	if err := c.once.Do(c.setup); err != nil {
		return err
	}

	var chooserRoot = m.Any("chooser/", nil, "chooser")
	chooserRoot.Handle(mux.ANY, "list/", http.HandlerFunc(c.listChooser), "list")
	chooserRoot.Handle(mux.ANY, "create/", http.HandlerFunc(c.createChooser), "create")
	c.Route = chooserRoot

	// Invoke BuildRouting hooks so mounting sites can attach site-scoped permission and create-eligibility checks.
	for _, hook := range goldcrest.Get[BuildRoutingHookFunc](HOOK_BUILD_ROUTING) {
		if err := hook(m, c); err != nil {
			return err
		}
	}

	return nil
}

func (c *ChooserDefinition[T]) listChooser(w http.ResponseWriter, r *http.Request) {
	c.ensureWasSetup()
	var view = c.ListView()
	if view == nil {
		logger.Errorf(r.Context(), "No list view registered for model type %T", c.Model)
		except.Fail(
			http.StatusNotFound,
			"List view not found for model type %T", c.Model,
		)
		return
	}

	r, _, err := httputils.RequestParametersForModel(r, c.Model)
	if err != nil {
		logger.Errorf(r.Context(),

			"Failure during request parameter retrieval for model: %v", err)
		except.Fail(
			http.StatusInternalServerError,
			trans.T(r.Context(), "Failure during request parameter retrieval for model"),
		)
		return
	}

	views.Invoke(view, w, r)
}

func (c *ChooserDefinition[T]) createChooser(w http.ResponseWriter, r *http.Request) {
	c.ensureWasSetup()
	// Reject create requests when creation is disabled statically or by a mounting-site eligibility check.
	if !c.CanCreate() || (c.canCreateFn != nil && !c.canCreateFn(r)) {
		logger.Errorf(r.Context(),

			"Chooser for model type %T does not support creation, %q has tried anyways",
			c.Model, authentication.Retrieve(r),
		)
		except.Fail(
			http.StatusForbidden,
			"Creating new instances is not allowed for this chooser",
		)
		return
	}

	var view = c.CreateView()
	if view == nil {
		logger.Errorf(r.Context(), "No create view registered for model type %T", c.Model)
		except.Fail(
			http.StatusNotFound,
			"Create view not found for model type %T", c.Model,
		)
		return
	}

	r, _, err := httputils.RequestParametersForModel(r, c.Model)
	if err != nil {
		logger.Errorf(r.Context(),

			"Failure during request parameter retrieval for model: %v", err)
		except.Fail(
			http.StatusInternalServerError,
			trans.T(r.Context(), "Failure during request parameter retrieval for model"),
		)
		return
	}

	views.Invoke(view, w, r)
}
