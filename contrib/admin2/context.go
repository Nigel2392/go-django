package admin2

import (
	"context"

	"github.com/Nigel2392/go-django/src/core/attrs"
)

type contextKey struct{ contextFor string }

var (
	contextKeyAdmin       = contextKey{"admin2.Admin"}
	contextKeyBulkActions = contextKey{"admin2.BulkActions"}
)

func contextWith[T any](ctx context.Context, contextKey contextKey, val T) context.Context {
	return context.WithValue(ctx, contextKey, val)
}

func AdminFromContext(ctx context.Context) *Admin {
	v := ctx.Value(contextKeyAdmin)
	if v == nil {
		return nil
	}

	a, ok := v.(*Admin)
	if !ok {
		return nil
	}

	return a
}

func BulkActionsFromContext[T attrs.Definer](ctx context.Context) *BoundBulkActionsMixin[T] {
	v := ctx.Value(contextKeyBulkActions)
	if v == nil {
		return nil
	}

	a, ok := v.(*BoundBulkActionsMixin[T])
	if !ok {
		return nil
	}

	return a
}
