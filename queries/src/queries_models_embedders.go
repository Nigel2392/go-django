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

func makeActorEmbedder(nameFormat string) *embedders.MethodRegistry[func(context.Context) error] {
	return bedmaking.Make[func(context.Context) error](bedmaking.Config{
		NameFormat: nameFormat,
		Options: []embedders.Option{
			embedders.OnlyDirectEmbedders(true),
			// Pass context directly (no RootContext allocation) and bind the enclosing owner via Ascend
			// so hooks can accept concrete types, interfaces (e.g. attrs.Definer), or omit the owner.
			embedders.Arg(true, reflect.TypeFor[context.Context]()),
			embedders.EmbedValue(true, embedders.Ascend[any](1)),
			embedders.EmbedValue(true, embedders.ROOT_STRUCT_FIELD),
		},
	})
}

// Actor and validation lifecycle embedder registries using typename-prefixed method names
// (e.g. BeforeMyMixinSave, AfterMyMixinQuery, ValidateMyMixin).
var (
	BeforeSaveEmbedders   = makeActorEmbedder("Before%sSave")
	AfterSaveEmbedders    = makeActorEmbedder("After%sSave")
	BeforeCreateEmbedders = makeActorEmbedder("Before%sCreate")
	AfterCreateEmbedders  = makeActorEmbedder("After%sCreate")
	BeforeUpdateEmbedders = makeActorEmbedder("Before%sUpdate")
	AfterUpdateEmbedders  = makeActorEmbedder("After%sUpdate")
	BeforeDeleteEmbedders = makeActorEmbedder("Before%sDelete")
	AfterDeleteEmbedders  = makeActorEmbedder("After%sDelete")
	AfterQueryEmbedders   = makeActorEmbedder("After%sQuery")
	ValidateEmbedders     = makeActorEmbedder("Validate%s")
)

var allActorEmbedders = [...]*embedders.MethodRegistry[func(context.Context) error]{
	actsAfterQuery:   AfterQueryEmbedders,
	actsBeforeSave:   BeforeSaveEmbedders,
	actsAfterSave:    AfterSaveEmbedders,
	actsBeforeCreate: BeforeCreateEmbedders,
	actsAfterCreate:  AfterCreateEmbedders,
	actsBeforeUpdate: BeforeUpdateEmbedders,
	actsAfterUpdate:  AfterUpdateEmbedders,
	actsBeforeDelete: BeforeDeleteEmbedders,
	actsAfterDelete:  AfterDeleteEmbedders,
}

func registerActorEmbedders(model attrs.Definer) {
	for _, reg := range allActorEmbedders {
		reg.Register(model)
	}
	ValidateEmbedders.Register(model)
}

func hasActorEmbedder(reg *embedders.MethodRegistry[func(context.Context) error], obj attrs.Definer) bool {
	if obj == nil {
		return false
	}
	reg.Register(obj)
	return reg.Count(obj) > 0
}
