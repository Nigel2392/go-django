package admin

import (
	"context"
	"net/url"

	"github.com/Nigel2392/go-django/src/core/attrs"
)

type contextKey struct{ contextFor string }

var (
	contextKeyAdmin             = contextKey{"admin.Admin"}
	contextKeyBulkActions       = contextKey{"admin.BulkActions"}
	contextKeyRequestParameters = contextKey{"admin.ModelRequestParameters"}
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

func RequestParametersFromContext(ctx context.Context) (url.Values, bool) {
	v := ctx.Value(contextKeyRequestParameters)
	if v == nil {
		return nil, false
	}

	p, ok := v.(url.Values)
	if !ok {
		return nil, false
	}

	return p, true
}
