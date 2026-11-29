// Package embedder provides the fixed lifecycle registries built on embedders.
package embedder

import (
	"context"
	"reflect"

	"github.com/Nigel2392/versatile/embedders"
)

// Registry discovers and invokes a named lifecycle method on embedded fields.
type Registry interface {
	// Bind uses a cached lookup and invokes matching hooks by reflection.
	Bind(ctx context.Context, obj any) error
	// Count reads the cached number of hooks for obj's type.
	Count(obj any) int
	// Register scans the type on its first registration and caches the result.
	Register(obj any)
	// Walk visits cached paths and copies the index for each callback.
	Walk(obj any, walkFn func(depth int, field reflect.StructField) (stop bool)) bool
}

// Each phase uses its own plan because different fields can handle
// registration, initialization, or saves.
var (
	// Register invokes RegisterEmbedded hooks.
	Register = NewRegistry("RegisterEmbedded")
	// Init invokes SetupEmbedded hooks.
	Init = NewRegistry("SetupEmbedded")
	// PreSave invokes PreSaveEmbedded hooks.
	PreSave = NewRegistry("PreSaveEmbedded")
	// PostSave invokes PostSaveEmbedded hooks.
	PostSave = NewRegistry("PostSaveEmbedded")
)

type modelRegistry struct {
	*embedders.MethodRegistry[func(context.Context) error]
}

// NewRegistry builds a lifecycle registry for a named method taking the
// enclosing object, with optional context and field metadata.
func NewRegistry(methodName string) Registry {
	// Adapt the fixed lifecycle signature to the shared engine so parent
	// binding and cached paths behave like a configurable registry.
	return &modelRegistry{embedders.Registry[func(context.Context) error](
		embedders.Names(methodName),
		embedders.ContextArg(true),
		embedders.EmbedValue(false, embedders.Ascend[any](1)),
		// Existing lifecycle hooks index fields from the root.
		embedders.EmbedValue(true, embedders.ROOT_STRUCT_FIELD),
	)}
}

func (r *modelRegistry) Bind(ctx context.Context, obj any) error {
	// Run the shared hook plan, which can allocate embedded pointers and
	// mutate obj through the lifecycle hooks.
	return r.Call(obj, ctx)
}

// RootValueContext carries the outermost object passed to Bind.
type RootValueContext = embedders.RootValueContext

// RootContext returns the root information attached by Bind, if present.
func RootContext(ctx context.Context) *RootValueContext {
	// Read the same metadata whether the hook uses either package's helper.
	return embedders.RootContext(ctx)
}

// FieldValue pairs a field with its enclosing struct.
type FieldValue struct {
	Struct reflect.Value
	Field  reflect.Value
}

// FieldByIndexNew returns the immediate parent and field at index, allocating
// nil pointers along the path.
func FieldByIndexNew(value reflect.Value, index []int) (parent, field reflect.Value) {
	// Keep field allocation consistent with the registry's path traversal.
	return embedders.FieldByIndexNew(value, index)
}
