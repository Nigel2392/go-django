package treenode

import (
	"context"
	"encoding"
	stderrors "errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	qerrors "github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/mux/v2"
)

var (
	_ mux.Resolver        = (*TreeNodeResolver[Model])(nil)
	_ mux.ContextResolver = (*TreeNodeResolver[Model])(nil)
	_ http.Handler        = (*TreeNodeResolver[Model])(nil)
)

// Traversable can be implemented by a tree node model to specify which field
// name represents each URL path segment. When not implemented, TreeNodeResolver
// defaults to "Path" (which is always present on TreeNode models).
type Traversable interface {
	TraverseBy() string
}

// URLPathProvider can be implemented by a tree node model to specify a
// precomputed full URL path field name (for example "URLPath") used by
// TreeNodeResolver for single-query Resolve and zero-query Reverse lookups.
type URLPathProvider interface {
	URLPathField() string
}

// ResolverOption configures a TreeNodeResolver created by ResolverForModel.
type ResolverOption[E Model] func(*TreeNodeResolver[E])

// TreeNodeResolver is a generic mux.Resolver and http.Handler for any treenode
// model. It reverses node instances or primary keys into slash-separated URLs
// and resolves incoming URL path segments back into tree nodes.
//
// Example:
//
//	var CategoryResolver = treenode.ResolverForModel(&categories.Category{})
//	router.Get("/c/*", CategoryResolver.HandleFunc(categoryHandler), "category")
//	url, err := router.Reverse("category", cat)
type TreeNodeResolver[E Model] struct {
	model                E
	handler              http.Handler
	traverseField        string
	traverseFieldSet     bool
	urlPathField         string
	urlPathFieldSet      bool
	varName              string
	skipRoot             bool
	querySetFn           func(ctx context.Context, qs *TreeQuerySet[E]) *TreeQuerySet[E]
	resolveQuerySetFn    func(ctx context.Context, qs *TreeQuerySet[E]) *TreeQuerySet[E]
	matchFn              func(vars mux.Variables, path []string) (bool, mux.Variables)
	urlPathFn            func(node E) string
	segmentFn            func(node E) string
	nodeErrorHandlerFn   func(w http.ResponseWriter, r *http.Request, err error)
}

// ResolverForModel creates a generic TreeNodeResolver for model.
//
// By default:
//   - Segment traversal defaults to Traversable.TraverseBy(), falling back to
//     "Path" (splitting the materialized Path into StepLen segments).
//   - If the model implements URLPathProvider, or defines a "URLPath" field while
//     traversing by "Slug" with skipRoot=false, that field is used automatically
//     for fast Reverse and Resolve lookups.
//   - Match stores captured remainder segments under mux.GLOB ("*").
func ResolverForModel[E Model](model E, opts ...ResolverOption[E]) *TreeNodeResolver[E] {
	r := &TreeNodeResolver[E]{
		model:   model,
		varName: mux.GLOB,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r
}

// WithResolverHandler sets the http.Handler invoked by ServeHTTP.
func WithResolverHandler[E Model](h http.Handler) ResolverOption[E] {
	return func(r *TreeNodeResolver[E]) {
		r.handler = h
	}
}

// WithResolverHandlerFunc sets an http.HandlerFunc invoked by ServeHTTP.
func WithResolverHandlerFunc[E Model](fn http.HandlerFunc) ResolverOption[E] {
	return func(r *TreeNodeResolver[E]) {
		r.handler = fn
	}
}

// WithResolverTraverseBy overrides the field name used for each URL segment.
func WithResolverTraverseBy[E Model](field string) ResolverOption[E] {
	return func(r *TreeNodeResolver[E]) {
		r.traverseField = field
		r.traverseFieldSet = true
	}
}

// WithResolverURLPathField sets the precomputed full URL path field name.
// Pass "" to disable URLPath lookups and always traverse by segment field.
func WithResolverURLPathField[E Model](field string) ResolverOption[E] {
	return func(r *TreeNodeResolver[E]) {
		r.urlPathField = field
		r.urlPathFieldSet = true
	}
}

// WithResolverSkipRoot configures whether depth-0 root nodes are omitted from
// reversed URLs and matched against empty path segments (as in contrib/pages).
func WithResolverSkipRoot[E Model](skip bool) ResolverOption[E] {
	return func(r *TreeNodeResolver[E]) {
		r.skipRoot = skip
	}
}

// WithResolverVarName sets the mux.Variables key populated by Match and read by
// ResolveRequest. Defaults to mux.GLOB ("*").
func WithResolverVarName[E Model](name string) ResolverOption[E] {
	return func(r *TreeNodeResolver[E]) {
		if name != "" {
			r.varName = name
		}
	}
}

// WithResolverQuerySet customizes the base TreeQuerySet used during Reverse and
// Resolve (for example, adding locale or published filters from context).
func WithResolverQuerySet[E Model](fn func(ctx context.Context, qs *TreeQuerySet[E]) *TreeQuerySet[E]) ResolverOption[E] {
	return func(r *TreeNodeResolver[E]) {
		r.querySetFn = fn
	}
}

// WithResolverResolveQuerySet customizes the TreeQuerySet used only during
// Resolve (for example, filtering by request locale without restricting
// primary-key lookups during Reverse).
func WithResolverResolveQuerySet[E Model](fn func(ctx context.Context, qs *TreeQuerySet[E]) *TreeQuerySet[E]) ResolverOption[E] {
	return func(r *TreeNodeResolver[E]) {
		r.resolveQuerySetFn = fn
	}
}

// WithResolverMatch overrides the mux.Resolver Match implementation.
func WithResolverMatch[E Model](fn func(vars mux.Variables, path []string) (bool, mux.Variables)) ResolverOption[E] {
	return func(r *TreeNodeResolver[E]) {
		r.matchFn = fn
	}
}

// WithResolverURLPathFunc extracts a precomputed URL path directly from a node
// instance during Reverse before falling back to field/DB lookup.
func WithResolverURLPathFunc[E Model](fn func(node E) string) ResolverOption[E] {
	return func(r *TreeNodeResolver[E]) {
		r.urlPathFn = fn
	}
}

// WithResolverSegmentFunc extracts the URL segment string from a node instance
// during Reverse and Resolve instead of reading the traverse field via attrs.
func WithResolverSegmentFunc[E Model](fn func(node E) string) ResolverOption[E] {
	return func(r *TreeNodeResolver[E]) {
		r.segmentFn = fn
	}
}

// WithResolverErrorHandler customizes how HandleNode responds when ResolveRequest
// returns an error. Defaults to 404 on NoRows and 500 otherwise.
func WithResolverErrorHandler[E Model](fn func(w http.ResponseWriter, r *http.Request, err error)) ResolverOption[E] {
	return func(r *TreeNodeResolver[E]) {
		r.nodeErrorHandlerFn = fn
	}
}

// With returns a shallow copy of the resolver with opts applied.
func (r *TreeNodeResolver[E]) With(opts ...ResolverOption[E]) *TreeNodeResolver[E] {
	cp := *r
	for _, opt := range opts {
		if opt != nil {
			opt(&cp)
		}
	}
	return &cp
}

// Handle returns a copy of the resolver wrapping h as its http.Handler.
func (r *TreeNodeResolver[E]) Handle(h http.Handler) *TreeNodeResolver[E] {
	return r.With(WithResolverHandler[E](h))
}

// HandleFunc returns a copy of the resolver wrapping fn as its http.Handler.
func (r *TreeNodeResolver[E]) HandleFunc(fn http.HandlerFunc) *TreeNodeResolver[E] {
	return r.With(WithResolverHandlerFunc[E](fn))
}

// HandleNode returns a copy of the resolver whose ServeHTTP resolves the matched
// tree node from the request and invokes fn with it.
func (r *TreeNodeResolver[E]) HandleNode(fn func(w http.ResponseWriter, req *http.Request, node E)) *TreeNodeResolver[E] {
	cp := *r
	cp.handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		node, err := cp.ResolveRequest(req)
		if err != nil {
			if cp.nodeErrorHandlerFn != nil {
				cp.nodeErrorHandlerFn(w, req, err)
				return
			}
			if stderrors.Is(err, qerrors.NoRows) {
				http.NotFound(w, req)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		fn(w, req, node)
	})
	return &cp
}

// ServeHTTP delegates to the configured handler, or responds 404 if none is set.
func (r *TreeNodeResolver[E]) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if r.handler == nil {
		http.NotFound(w, req)
		return
	}
	r.handler.ServeHTTP(w, req)
}

// Match implements mux.Resolver.
func (r *TreeNodeResolver[E]) Match(vars mux.Variables, path []string) (bool, mux.Variables) {
	if r.matchFn != nil {
		return r.matchFn(vars, path)
	}
	if vars == nil {
		vars = make(mux.Variables)
	}
	varName := r.varName
	if varName == "" {
		varName = mux.GLOB
	}
	vars[varName] = path
	if varName != mux.GLOB {
		vars[mux.GLOB] = path
	}
	return true, vars
}

// Reverse implements mux.Resolver. It accepts either an instance of E or a
// primary key value (matching or convertible to the model's PK type, including
// decimal string representations for numeric primary keys).
func (r *TreeNodeResolver[E]) Reverse(baseURL string, variables ...any) (string, error) {
	return r.ReverseContext(context.Background(), baseURL, variables...)
}

// ReverseContext is like Reverse but runs any database lookups using ctx.
func (r *TreeNodeResolver[E]) ReverseContext(ctx context.Context, baseURL string, variables ...any) (string, error) {
	if len(variables) == 0 {
		return "", mux.ErrNotEnoughVariables
	}
	if len(variables) > 1 {
		return "", mux.ErrTooManyVariables
	}

	arg := variables[0]
	if arg == nil {
		return "", qerrors.ValueError.Wrapf("cannot reverse tree node route: nil value")
	}

	if node, ok := arg.(E); ok {
		if attrs.IsZero(node) {
			return "", qerrors.ValueError.Wrapf("cannot reverse tree node route: zero %T", node)
		}
		return r.reverseNode(ctx, baseURL, node)
	}

	pkVal, err := r.coercePrimaryKey(ctx, arg)
	if err != nil {
		return "", err
	}

	node, err := r.baseQuerySet(ctx).GetNodeByID(pkVal)
	if err != nil {
		return "", err
	}
	return r.reverseNode(ctx, baseURL, node)
}

// ResolveRequest resolves the tree node corresponding to the glob segments on req.
func (r *TreeNodeResolver[E]) ResolveRequest(req *http.Request) (E, error) {
	vars := mux.Vars(req)
	var segments []string
	if vars != nil {
		varName := r.varName
		if varName == "" {
			varName = mux.GLOB
		}
		segments = vars.GetAll(varName)
		if len(segments) == 0 && varName != mux.GLOB {
			segments = vars.GetAll(mux.GLOB)
		}
	}
	return r.Resolve(req.Context(), segments)
}

// Resolve looks up the tree node matching pathSegments.
func (r *TreeNodeResolver[E]) Resolve(ctx context.Context, pathSegments []string) (E, error) {
	var zero E
	segments := cleanSegments(pathSegments)

	if len(segments) == 0 {
		if r.skipRoot {
			row, err := r.resolveQuerySet(ctx).RootNodes().OrderBy("Path").Get()
			if err != nil {
				return zero, err
			}
			return row.Object, nil
		}
		return zero, qerrors.NoRows
	}

	if urlPathField := r.resolveURLPathField(ctx); urlPathField != "" {
		target := "/" + strings.Join(segments, "/")
		row, err := r.resolveQuerySet(ctx).Filter(urlPathField, target).Get()
		if err != nil {
			return zero, err
		}
		return row.Object, nil
	}

	traverseField := r.resolveTraverseField()
	if traverseField == "Path" && r.segmentFn == nil {
		return r.resolveByMaterializedPath(ctx, segments)
	}

	targetDepth := int64(len(segments) - 1)
	if r.skipRoot {
		targetDepth = int64(len(segments))
	}

	leafSegment := segments[len(segments)-1]
	candidates, err := r.resolveQuerySet(ctx).
		Filter("Depth", targetDepth).
		Filter(traverseField, leafSegment).
		OrderBy("Path").
		AllNodes()
	if err != nil {
		return zero, err
	}
	if len(candidates) == 0 {
		return zero, qerrors.NoRows
	}

	if len(segments) == 1 && !r.skipRoot {
		return candidates[0], nil
	}

	for _, candidate := range candidates {
		tn := candidate.TreeNodeObject()
		ancestors, err := r.resolveQuerySet(ctx).
			Ancestors(tn.Path, tn.Depth, true).
			OrderBy("Path").
			AllNodes()
		if err != nil {
			return zero, err
		}
		gotSegments, err := r.segmentsFromNodes(ctx, ancestors)
		if err != nil {
			return zero, err
		}
		if slices.Equal(gotSegments, segments) {
			return candidate, nil
		}
	}

	return zero, qerrors.NoRows
}

func (r *TreeNodeResolver[E]) reverseNode(ctx context.Context, baseURL string, node E) (string, error) {
	if r.urlPathFn != nil {
		if p := r.urlPathFn(node); p != "" {
			return joinResolverURL(baseURL, p), nil
		}
	}

	if urlPathField := r.resolveURLPathField(ctx); urlPathField != "" {
		if p, ok := readStringField(ctx, node, urlPathField); ok && p != "" {
			return joinResolverURL(baseURL, p), nil
		}
	}

	tn := node.TreeNodeObject()
	if tn.Path == "" {
		if pk := attrs.PrimaryKey(ctx, node); !attrs.IsZero(pk) {
			loaded, err := r.baseQuerySet(ctx).GetNodeByID(pk)
			if err != nil {
				return "", err
			}
			node = loaded
			tn = node.TreeNodeObject()
			if urlPathField := r.resolveURLPathField(ctx); urlPathField != "" {
				if p, ok := readStringField(ctx, node, urlPathField); ok && p != "" {
					return joinResolverURL(baseURL, p), nil
				}
			}
		} else {
			if r.skipRoot {
				return joinResolverURL(baseURL, ""), nil
			}
			seg, err := r.nodeSegment(ctx, node)
			if err != nil {
				return "", err
			}
			if seg == "" {
				return "", qerrors.ValueError.Wrapf("cannot reverse unsaved %T with empty %s", node, r.resolveTraverseField())
			}
			return joinResolverURL(baseURL, seg), nil
		}
	}

	if r.resolveTraverseField() == "Path" && r.segmentFn == nil {
		return joinResolverURL(baseURL, strings.Join(r.pathSegments(tn.Path), "/")), nil
	}

	if tn.Depth == 0 {
		if r.skipRoot {
			return joinResolverURL(baseURL, ""), nil
		}
		seg, err := r.nodeSegment(ctx, node)
		if err != nil {
			return "", err
		}
		return joinResolverURL(baseURL, seg), nil
	}

	ancestors, err := r.baseQuerySet(ctx).
		Ancestors(tn.Path, tn.Depth, true).
		OrderBy("Path").
		AllNodes()
	if err != nil {
		return "", err
	}

	segments, err := r.segmentsFromNodes(ctx, ancestors)
	if err != nil {
		return "", err
	}
	return joinResolverURL(baseURL, strings.Join(segments, "/")), nil
}

func (r *TreeNodeResolver[E]) baseQuerySet(ctx context.Context) *TreeQuerySet[E] {
	qs := NewTreeQuerySet(r.model).WithContext(ctx)
	if r.querySetFn != nil {
		qs = r.querySetFn(ctx, qs)
	}
	return qs
}

func (r *TreeNodeResolver[E]) resolveQuerySet(ctx context.Context) *TreeQuerySet[E] {
	qs := r.baseQuerySet(ctx)
	if r.resolveQuerySetFn != nil {
		qs = r.resolveQuerySetFn(ctx, qs)
	}
	return qs
}

func (r *TreeNodeResolver[E]) resolveTraverseField() string {
	if r.traverseFieldSet && r.traverseField != "" {
		return r.traverseField
	}
	if t, ok := any(r.model).(Traversable); ok {
		if field := t.TraverseBy(); field != "" {
			return field
		}
	}
	return "Path"
}

func (r *TreeNodeResolver[E]) pathSegments(treePath string) []string {
	if treePath == "" {
		return nil
	}
	cfg := TreePathConfig(r.model)
	if cfg.StepLen <= 0 || len(treePath)%cfg.StepLen != 0 {
		if r.skipRoot {
			return nil
		}
		return []string{treePath}
	}
	count := len(treePath) / cfg.StepLen
	start := 0
	if r.skipRoot {
		start = 1
	}
	if start >= count {
		return nil
	}
	parts := make([]string, 0, count-start)
	for i := start; i < count; i++ {
		parts = append(parts, treePath[i*cfg.StepLen:(i+1)*cfg.StepLen])
	}
	return parts
}

func (r *TreeNodeResolver[E]) resolveByMaterializedPath(ctx context.Context, segments []string) (E, error) {
	var zero E
	joined := strings.Join(segments, "")
	if joined == "" {
		return zero, qerrors.NoRows
	}
	if r.skipRoot {
		rootRow, err := r.resolveQuerySet(ctx).RootNodes().OrderBy("Path").Get()
		if err != nil {
			return zero, err
		}
		joined = rootRow.Object.TreeNodeObject().Path + joined
	}
	return r.resolveQuerySet(ctx).GetNodeByPath(joined)
}

func (r *TreeNodeResolver[E]) resolveURLPathField(ctx context.Context) string {
	if r.urlPathFieldSet {
		return r.urlPathField
	}
	if p, ok := any(r.model).(URLPathProvider); ok {
		return p.URLPathField()
	}
	if r.skipRoot || r.traverseFieldSet || r.segmentFn != nil {
		return ""
	}
	if r.resolveTraverseField() != "Slug" {
		return ""
	}
	defs := attrs.Define(ctx, r.model)
	if _, ok := defs.Field("URLPath"); ok {
		return "URLPath"
	}
	return ""
}

func (r *TreeNodeResolver[E]) nodeSegment(ctx context.Context, node E) (string, error) {
	if r.segmentFn != nil {
		return strings.Trim(r.segmentFn(node), "/"), nil
	}
	fieldName := r.resolveTraverseField()
	val, ok := readStringField(ctx, node, fieldName)
	if !ok {
		return "", qerrors.ValueError.Wrapf("field %q not found on %T", fieldName, node)
	}
	return strings.Trim(val, "/"), nil
}

func (r *TreeNodeResolver[E]) segmentsFromNodes(ctx context.Context, nodes []E) ([]string, error) {
	segments := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if r.skipRoot && n.TreeNodeObject().Depth == 0 {
			continue
		}
		seg, err := r.nodeSegment(ctx, n)
		if err != nil {
			return nil, err
		}
		if seg != "" {
			segments = append(segments, seg)
		}
	}
	return segments, nil
}

func (r *TreeNodeResolver[E]) coercePrimaryKey(ctx context.Context, raw any) (any, error) {
	defs := attrs.Define(ctx, r.model)
	pkField := defs.Primary()
	if pkField == nil {
		return nil, qerrors.ValueError.Wrapf("model %T has no primary key field", r.model)
	}
	pkType := pkField.Type()
	rv := reflect.ValueOf(raw)
	if !rv.IsValid() {
		return nil, qerrors.ValueError.Wrapf("cannot reverse tree node route: invalid key %T", raw)
	}
	if rv.Type().AssignableTo(pkType) {
		return raw, nil
	}

	if s, ok := raw.(string); ok {
		switch pkType.Kind() {
		case reflect.String:
			return rv.Convert(pkType).Interface(), nil
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			parsed, err := strconv.ParseInt(s, 10, pkType.Bits())
			if err != nil {
				return nil, qerrors.ValueError.WithCause(err).Wrapf(
					"cannot reverse tree node route, expected %T or %s primary key, got %q", r.model, pkType, s,
				)
			}
			out := reflect.New(pkType).Elem()
			out.SetInt(parsed)
			return out.Interface(), nil
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			parsed, err := strconv.ParseUint(s, 10, pkType.Bits())
			if err != nil {
				return nil, qerrors.ValueError.WithCause(err).Wrapf(
					"cannot reverse tree node route, expected %T or %s primary key, got %q", r.model, pkType, s,
				)
			}
			out := reflect.New(pkType).Elem()
			out.SetUint(parsed)
			return out.Interface(), nil
		default:
			dst := reflect.New(pkType)
			if unmarshaler, ok := dst.Interface().(encoding.TextUnmarshaler); ok {
				if err := unmarshaler.UnmarshalText([]byte(s)); err != nil {
					return nil, qerrors.ValueError.WithCause(err).Wrapf(
						"cannot reverse tree node route: failed to parse %s from %q", pkType, s,
					)
				}
				return dst.Elem().Interface(), nil
			}
			return nil, qerrors.ValueError.Wrapf(
				"cannot reverse tree node route, expected %T or %s primary key, got %T", r.model, pkType, raw,
			)
		}
	}

	if isSignedInt(rv.Kind()) && isSignedInt(pkType.Kind()) {
		n := rv.Int()
		out := reflect.New(pkType).Elem()
		if out.OverflowInt(n) {
			return nil, qerrors.ValueError.Wrapf("primary key %d overflows %s", n, pkType)
		}
		out.SetInt(n)
		return out.Interface(), nil
	}
	if isSignedInt(rv.Kind()) && isUnsignedInt(pkType.Kind()) {
		n := rv.Int()
		if n < 0 {
			return nil, qerrors.ValueError.Wrapf("primary key %d cannot be negative for %s", n, pkType)
		}
		out := reflect.New(pkType).Elem()
		if out.OverflowUint(uint64(n)) {
			return nil, qerrors.ValueError.Wrapf("primary key %d overflows %s", n, pkType)
		}
		out.SetUint(uint64(n))
		return out.Interface(), nil
	}
	if isUnsignedInt(rv.Kind()) && isUnsignedInt(pkType.Kind()) {
		n := rv.Uint()
		out := reflect.New(pkType).Elem()
		if out.OverflowUint(n) {
			return nil, qerrors.ValueError.Wrapf("primary key %d overflows %s", n, pkType)
		}
		out.SetUint(n)
		return out.Interface(), nil
	}
	if isUnsignedInt(rv.Kind()) && isSignedInt(pkType.Kind()) {
		n := rv.Uint()
		out := reflect.New(pkType).Elem()
		if n > uint64(^uint64(0)>>1) || out.OverflowInt(int64(n)) {
			return nil, qerrors.ValueError.Wrapf("primary key %d overflows %s", n, pkType)
		}
		out.SetInt(int64(n))
		return out.Interface(), nil
	}

	return nil, qerrors.TypeMismatch.Wrapf(
		"cannot reverse tree node route, expected %T or %s primary key, got %T", r.model, pkType, raw,
	)
}

func readStringField(ctx context.Context, obj attrs.Definer, fieldName string) (string, bool) {
	defs := attrs.Define(ctx, obj)
	f, ok := defs.Field(fieldName)
	if !ok {
		return "", false
	}
	v := f.GetValue()
	if v == nil {
		return "", true
	}
	if s, ok := v.(string); ok {
		return s, true
	}
	return fmt.Sprint(v), true
}

func cleanSegments(segments []string) []string {
	out := make([]string, 0, len(segments))
	for _, s := range segments {
		for _, part := range strings.Split(s, "/") {
			if part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

func joinResolverURL(baseURL, relPath string) string {
	cleanRel := strings.Trim(relPath, "/")
	if cleanRel == "" {
		if baseURL == "" {
			return "/"
		}
		return baseURL
	}
	if baseURL == "" || baseURL == "/" {
		return "/" + cleanRel
	}
	return strings.TrimRight(baseURL, "/") + "/" + cleanRel
}

func isSignedInt(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return true
	}
	return false
}

func isUnsignedInt(k reflect.Kind) bool {
	switch k {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}
	return false
}
