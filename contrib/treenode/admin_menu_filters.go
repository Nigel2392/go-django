package treenode

import (
	"fmt"
	"net/http"
	"reflect"

	"github.com/Nigel2392/go-django/contrib/admin"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/go-django/src/views/list"
	"github.com/Nigel2392/go-telepath/telepath"
	"github.com/Nigel2392/versatile/embedders"
)

var MenuJSContext = telepath.NewContext()

type MenuFilterEmbeddersFunc[T attrs.Definer] = func(*http.Request, *admin.Admin, admin.Model, T, *[]telepath.AdapterGetter)

func MenuFilterEmbedders[T Model](obj T) *embedders.MethodRegistry[MenuFilterEmbeddersFunc[T]] {
	r := embedders.Registry[MenuFilterEmbeddersFunc[T]](
		embedders.NamesFunc(treeHookNameFunc("MenuFilters")),
		embedders.OnlyDirectEmbedders(true),
		embedders.Arg(true, reflect.TypeFor[*http.Request]()),
		embedders.Arg(true, reflect.TypeFor[*admin.Admin]()),
		embedders.Arg(true, reflect.TypeFor[admin.Model]()),
		embedders.Arg(true, reflect.TypeFor[T]()),
		embedders.Arg(false, reflect.TypeFor[*[]telepath.AdapterGetter]()),
	)
	r.Register(obj)
	if r.Count(obj) == 0 {
		return nil
	}
	return r
}

func packMenuFilters[T Model](r *http.Request, adminSite *admin.Admin, model *TreeNodeModel[T]) string {
	obj := model.modelObj()
	reg := MenuFilterEmbedders(obj)
	if reg == nil {
		return ""
	}

	var items []telepath.AdapterGetter
	if err := reg.Call(obj, r, adminSite, model.self(), obj, &items); err != nil {
		logger.Errorf(r.Context(),

			"failed to call treenode menu filter embedders for %T: %v", obj, err)
		return ""
	}
	if len(items) == 0 {
		return ""
	}

	packed, err := telepath.PackJSON(r.Context(), MenuJSContext, items)
	if err != nil {
		logger.Errorf(r.Context(),

			"failed to pack treenode menu filters for %T: %v", obj, err)
		return ""
	}
	return packed
}

func filterMenuRootQuerySet[T Model](r *http.Request, adminSite *admin.Admin, model *TreeNodeModel[T], qs *queries.QuerySet[T]) (*queries.QuerySet[T], error) {
	obj := model.modelObj()
	reg := admin.View_List_MixinEmbedders(obj)
	if reg == nil {
		return qs, nil
	}

	var mixins []views.View
	if err := reg.Call(obj, r, adminSite, model.self(), obj, &mixins); err != nil {
		return nil, fmt.Errorf("failed to call menu mixin embedders: %w", err)
	}

	var err error
	for _, mixin := range mixins {
		if filterer, ok := mixin.(list.ListView__QuerySetFilterer[T]); ok {
			qs, err = filterer.FilterQuerySet(r, qs)
			if err != nil {
				return nil, err
			}
		}
	}

	return qs, nil
}

func getMenuRootNodes[T Model](r *http.Request, adminSite *admin.Admin, model *TreeNodeModel[T], qs *TreeQuerySet[T]) ([]T, error) {
	rootQS, err := filterMenuRootQuerySet(r, adminSite, model, qs.Base())
	if err != nil {
		return nil, err
	}

	rows, err := rootQS.
		Filter("Depth", 0).
		Limit(1000).
		Offset(0).
		OrderBy("Path").
		All()
	if err != nil {
		return nil, err
	}

	items := make([]T, 0, len(rows))
	for obj := range rows.Objects() {
		items = append(items, obj)
	}
	return items, nil
}
