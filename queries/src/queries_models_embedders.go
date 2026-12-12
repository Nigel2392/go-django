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
		embedders.ContextArg(true),
		embedders.Arg(false, reflect.TypeFor[attrs.Definer]()),
		embedders.Arg(false, reflect.TypeFor[AbstractBaseQuerySet]()),
	},
})
