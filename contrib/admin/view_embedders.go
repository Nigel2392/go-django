package admin

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"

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

type View_List_BulkActionsEmbeddersFunc[T attrs.Definer] = func(*http.Request, *Admin, Model, T, *[]BulkAction[T])

func View_List_BulkActionsEmbedders[T attrs.Definer](obj T) *embedders.MethodRegistry[View_List_BulkActionsEmbeddersFunc[T]] {
	opts := []embedders.Option{
		embedders.NamesFunc(embedderNamesFunc(func(typeName string) []string {
			return []string{fmt.Sprintf("Admin%sBulkActions", typeName)}
		})),
		embedders.Arg(false, reflect.TypeFor[*[]BulkAction[T]]()),
	}

	opts = baseEmbeddersOptions[T](opts...)
	r := embedders.Registry[View_List_BulkActionsEmbeddersFunc[T]](opts...)
	r.Register(obj)
	if r.Count(obj) == 0 {
		return nil
	}

	return r
}

type View_List_MutationURLEmbeddersFunc[T attrs.Definer] = func(*http.Request, *Admin, Model, T, *url.URL)

func View_List_MutationURLEmbedders[T attrs.Definer](obj T) *embedders.MethodRegistry[View_List_MutationURLEmbeddersFunc[T]] {
	opts := []embedders.Option{
		embedders.NamesFunc(embedderNamesFunc(func(typeName string) []string {
			return []string{fmt.Sprintf("Admin%sMutationURL", typeName)}
		})),
		embedders.Arg(false, reflect.TypeFor[*url.URL]()),
	}

	opts = baseEmbeddersOptions[T](opts...)
	r := embedders.Registry[View_List_MutationURLEmbeddersFunc[T]](opts...)
	r.Register(obj)
	if r.Count(obj) == 0 {
		return nil
	}

	return r
}

type View_List_MixinEmbeddersFunc[T attrs.Definer] = func(*http.Request, *Admin, Model, T, *[]views.View)

func View_List_MixinEmbedders[T attrs.Definer](obj T) *embedders.MethodRegistry[View_List_MixinEmbeddersFunc[T]] {
	opts := []embedders.Option{
		embedders.NamesFunc(embedderNamesFunc(func(typeName string) []string {
			return []string{fmt.Sprintf("Admin%sMixins", typeName)}
		})),
		embedders.Arg(false, reflect.TypeFor[*[]views.View]()),
	}

	opts = baseEmbeddersOptions[T](opts...)
	r := embedders.Registry[View_List_MixinEmbeddersFunc[T]](opts...)
	r.Register(obj)
	if r.Count(obj) == 0 {
		return nil
	}

	return r
}

type View_List_HeaderActionsEmbeddersFunc[T attrs.Definer] = func(*http.Request, *Admin, Model, T, *[]templ.Component)

func View_List_HeaderActionsEmbedders[T attrs.Definer](obj T) *embedders.MethodRegistry[View_List_HeaderActionsEmbeddersFunc[T]] {
	opts := []embedders.Option{
		embedders.NamesFunc(embedderNamesFunc(func(typeName string) []string {
			return []string{fmt.Sprintf("Admin%sHeaderActions", typeName)}
		})),
		embedders.Arg(false, reflect.TypeFor[*[]templ.Component]()),
	}

	opts = baseEmbeddersOptions[T](opts...)
	r := embedders.Registry[View_List_HeaderActionsEmbeddersFunc[T]](opts...)
	r.Register(obj)
	if r.Count(obj) == 0 {
		return nil
	}

	return r
}
