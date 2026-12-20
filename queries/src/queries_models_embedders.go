package queries

import (
	"context"
	"reflect"

	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/utils/bedmaking"
	"github.com/Nigel2392/versatile/embedders"
)

var QuerySetEmbedders = bedmaking.Make[func(context.Context, attrs.Definer, AbstractBaseQuerySet)](bedmaking.Config{
	NameFormat: "Setup%sQuerySet",
	Options: []embedders.Option{
		embedders.OnlyDirectEmbedders(true),
		// Pass context directly because QuerySetEmbedders already receives the model explicitly and does not use RootContext.
		embedders.Arg(true, reflect.TypeFor[context.Context]()),
		embedders.Arg(false, reflect.TypeFor[attrs.Definer]()),
		embedders.Arg(false, reflect.TypeFor[AbstractBaseQuerySet]()),
	},
})

func EmbeddersQuerySet[T attrs.Definer](ctx context.Context, model T, query ...*QuerySet[T]) *QuerySet[T] {
	var qs *QuerySet[T]
	if len(query) > 0 {
		qs = query[0].WithContext(ctx)
	} else {
		qs = GetQuerySetWithContext(ctx, model)
	}

	QuerySetEmbedders.Call(model, ctx, model, qs)
	return qs
}
