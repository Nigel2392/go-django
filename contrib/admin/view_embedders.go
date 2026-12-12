package admin

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"github.com/Nigel2392/go-django/contrib/filters"
	"github.com/Nigel2392/go-django/contrib/shop/core/shared/signals"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/versatile/embedders"
	"github.com/a-h/templ"
)

func baseEmbeddersOptions[T attrs.Definer](appendOpts ...embedders.Option) []embedders.Option {
	baseOpts := []embedders.Option{
		embedders.OnlyDirectEmbedders(true),
		embedders.Arg(true, reflect.TypeFor[*http.Request]()),
		embedders.Arg(true, reflect.TypeFor[*Admin]()),
		embedders.Arg(true, reflect.TypeFor[Model]()),
		embedders.Arg(true, reflect.TypeFor[T]()),
	}

	if len(appendOpts) == 0 {
		return baseOpts
	}

	return append(
		baseOpts,
		appendOpts...,
	)
}

func embedderNamesFunc(format func(typeName string) []string) func(reflect.Type) []string {
	return func(t reflect.Type) []string {
		var name = t.Name()
		if name == "" {
			return nil
		}

		if strings.ToUpper(string(name[0])) != string(name[0]) {
			return nil
		}

		var parts = strings.SplitN(name, "[", 2)
		if len(parts) > 1 {
			name = parts[0]
		}

		return format(name)
	}
}

type embeddersFuncType[M attrs.Definer, V any] = func(*http.Request, *Admin, Model, M, V)

func embeddersFunc[M attrs.Definer, V any, FN ~embeddersFuncType[M, V]](typenameFmt string, obj M) *embedders.MethodRegistry[FN] {
	r := embeddersReg[M, V, FN](typenameFmt)
	r.Register(obj)
	if r.Count(obj) == 0 {
		return nil
	}

	return r
}

func embeddersReg[M attrs.Definer, V any, FN any](typenameFmt string) *embedders.MethodRegistry[FN] {
	opts := []embedders.Option{
		embedders.NamesFunc(embedderNamesFunc(func(typeName string) []string {
			return []string{fmt.Sprintf(typenameFmt, typeName)}
		})),
		embedders.Arg(false, reflect.TypeFor[V]()),
	}

	opts = baseEmbeddersOptions[M](opts...)
	r := embedders.Registry[FN](opts...)
	return r
}

type (
	View_List_MixinEmbeddersFunc[T attrs.Definer]         = embeddersFuncType[T, *[]views.View]
	View_List_BulkActionsEmbeddersFunc[T attrs.Definer]   = embeddersFuncType[T, *[]BulkAction[T]]
	View_List_FiltersEmbeddersFunc[T attrs.Definer]       = embeddersFuncType[T, *filters.Filters[T]]
	View_List_HeaderActionsEmbeddersFunc[T attrs.Definer] = embeddersFuncType[T, *[]templ.Component]
)

func View_List_MixinEmbedders[T attrs.Definer](obj T) *embedders.MethodRegistry[View_List_MixinEmbeddersFunc[T]] {
	return embeddersFunc[T, *[]views.View, View_List_MixinEmbeddersFunc[T]]("Admin%sMixins", obj)
}
func View_List_BulkActionsEmbedders[T attrs.Definer](obj T) *embedders.MethodRegistry[View_List_BulkActionsEmbeddersFunc[T]] {
	return embeddersFunc[T, *[]BulkAction[T], View_List_BulkActionsEmbeddersFunc[T]]("Admin%sBulkActions", obj)
}

func View_List_FiltersURLEmbedders[T attrs.Definer](obj T) *embedders.MethodRegistry[View_List_FiltersEmbeddersFunc[T]] {
	return embeddersFunc[T, *filters.Filters[T], View_List_FiltersEmbeddersFunc[T]]("Admin%sFilter", obj)
}

func View_List_HeaderActionsEmbedders[T attrs.Definer](obj T) *embedders.MethodRegistry[View_List_HeaderActionsEmbeddersFunc[T]] {
	return embeddersFunc[T, *[]templ.Component, View_List_HeaderActionsEmbeddersFunc[T]]("Admin%sHeaderActions", obj)
}

type View_Add_InitialDataEmbeddersFunc = func(*http.Request, attrs.Definer, map[string]any)

var InitialDataEmbedders = embedders.Registry[View_Add_InitialDataEmbeddersFunc](
	embedders.NamesFunc(embedderNamesFunc(func(typeName string) []string {
		return []string{fmt.Sprintf("AdminAdd%sInitialData", typeName)}
	})),
	embedders.OnlyDirectEmbedders(true),
	embedders.Arg(true, reflect.TypeFor[*http.Request]()),
	embedders.Arg(true, reflect.TypeFor[attrs.Definer]()),
	embedders.Arg(false, reflect.TypeFor[map[string]any]()),
)

var _, _ = attrs.InitModelRegister.Listen(context.Background(), func(ctx context.Context, s signals.Signal[attrs.SignalInitMeta], sim attrs.SignalInitMeta) error {
	InitialDataEmbedders.Register(sim.Definer)
	return nil
})
