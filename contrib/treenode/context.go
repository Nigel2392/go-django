package treenode

import (
	"context"

	"github.com/Nigel2392/go-django/src/core/attrs"
)

type parentNodeContextKey struct{}
type inFixTreeContextKey struct{}

// InFixTree reports whether ctx is running inside TreeQuerySet.FixTree.
func InFixTree(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(inFixTreeContextKey{}).(bool)
	return v
}

func contextWithFixTree(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, inFixTreeContextKey{}, true)
}

// ActsBeforeMoveNode is implemented by tree node models that need to run logic
// before MoveNode updates the subtree's Path and Depth. The destination parent
// is available via ParentFromContext.
type ActsBeforeMoveNode interface {
	BeforeMoveNode(ctx context.Context) error
}

// ActsAfterMoveNode is implemented by tree node models that need to run logic
// after MoveNode updates the subtree's Path, Depth, and parent Numchild counts,
// before the transaction commits. The destination parent is available via
// ParentFromContext.
type ActsAfterMoveNode interface {
	AfterMoveNode(ctx context.Context) error
}

// ActsOnFixTree is implemented by tree node models that need to repair derived
// fields (such as URLPath) during FixTree. FixTree visits nodes top-down, so
// the parent node in ParentFromContext has already been processed. Return any
// additional field names modified on the node so FixTree persists them.
type ActsOnFixTree interface {
	FixTreeNode(ctx context.Context) (changedFields []string, err error)
}

// ContextWithParent returns a derived context carrying the parent tree node.
// When parent is zero/nil, the parent value is cleared so nested operations do
// not inherit an unrelated parent from an outer context.
func ContextWithParent[E Model](ctx context.Context, parent E) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if attrs.IsZero(parent) {
		return context.WithValue(ctx, parentNodeContextKey{}, nil)
	}
	return context.WithValue(ctx, parentNodeContextKey{}, parent)
}

// ParentFromContext retrieves the typed parent tree node stored on ctx during
// TreeQuerySet operations such as AddChildren and MoveNode.
func ParentFromContext[E Model](ctx context.Context) (parent E, ok bool) {
	if ctx == nil {
		return parent, false
	}
	v := ctx.Value(parentNodeContextKey{})
	if v == nil {
		return parent, false
	}
	parent, ok = v.(E)
	if !ok || attrs.IsZero(parent) {
		var zero E
		return zero, false
	}
	return parent, true
}

// AnyParentFromContext retrieves the parent tree node stored on ctx as a
// generic Model when the concrete embedder type is unknown.
func AnyParentFromContext(ctx context.Context) (Model, bool) {
	return ParentFromContext[Model](ctx)
}
