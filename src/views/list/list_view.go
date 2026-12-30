package list

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"strconv"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/pagination"
	"github.com/Nigel2392/go-django/src/utils/mixins"
	"github.com/Nigel2392/go-django/src/views"
)

var (
	_ ListView__ColumnGetter[attrs.Definer]   = (*View[attrs.Definer])(nil)
	_ ListView__QuerySetGetter[attrs.Definer] = (*View[attrs.Definer])(nil)
	_ ListView__Paginator[attrs.Definer]      = (*View[attrs.Definer])(nil)
	_ views.View                              = (*View[attrs.Definer])(nil)
	_ views.ControlledView                    = (*View[attrs.Definer])(nil)
)

type View[T attrs.Definer] struct {
	Model            T
	AllowedMethods   []string
	BaseTemplateKey  string
	TemplateName     any
	AmountParam      string
	PageParam        string
	OrderParam       string
	OrderableColumns []string
	MaxAmount        int
	DefaultAmount    int
	ListColumns      []ListColumn[T]
	Mixins           func(r *http.Request, v *View[T]) []views.View
	TitleFieldColumn func(col ListColumn[T]) ListColumn[T]
	GetContextFn     func(r *http.Request, qs *queries.QuerySet[T]) (ctx.Context, error)
	ChangeContextFn  func(r *http.Request, qs *queries.QuerySet[T], ctx ctx.Context) (ctx.Context, error)
	List             func(*http.Request, pagination.PageObject[T], []ListColumn[T], ctx.Context) (StringRenderer, error)
	QuerySet         func(r *http.Request) *queries.QuerySet[T]
	CountQuerySet    func(*queries.QuerySet[T]) (int64, error)
	OnError          func(w http.ResponseWriter, r *http.Request, err error)
}

func (v *View[T]) TakeControl(w http.ResponseWriter, r *http.Request, view views.View) {

	var err error
	var qs *queries.QuerySet[T]
	if getter, ok := view.(ListView__QuerySetGetter[T]); ok {
		qs, err = getter.GetQuerySet(r)
	} else {
		qs, err = v.GetQuerySet(r)
	}
	if err != nil {
		v.onError(w, r, err)
		return
	}

	qs = qs.WithContext(r.Context())

	if getter, ok := view.(ListView__QuerySetFilterer[T]); ok {
		qs, err = getter.FilterQuerySet(r, qs)
		if err != nil {
			v.onError(w, r, err)
			return
		}
	}

	mixins := mixins.BuildMixinTreeFunc(view, mixins.EmbeddedMixins)

	for mixin, depth := range mixins.Iter(false) {
		if depth == 0 {
			continue
		}

		if filterer, ok := mixin.Root.(ListView__QuerySetFilterer[T]); ok {
			qs, err = filterer.FilterQuerySet(r, qs)
			if err != nil {
				v.onError(w, r, err)
				return
			}
		}
	}

	orderParam := v.OrderParam
	if orderParam == "" {
		orderParam = "order"
	}

	orderValues := r.URL.Query()[orderParam]
	if len(orderValues) > 0 {
		var validOrders []string
		for _, orderValue := range orderValues {
			var checkVal = orderValue
			if checkVal != "" && checkVal[0] == '-' {
				checkVal = checkVal[1:]
			}
			if slices.Contains(v.OrderableColumns, checkVal) {
				validOrders = append(validOrders, orderValue)
			}
		}
		if len(validOrders) > 0 {
			qs = qs.OrderBy(validOrders...)
		}
	}

	for mixin, depth := range mixins.Iter(false) {
		if depth == 0 {
			continue
		}

		for {
			if setup, ok := mixin.Root.(ListView__MixinSetup[T]); ok {
				w, r = setup.Setup(w, r, qs)
			}

			if w == nil || r == nil {
				return
			}

			if binder, ok := mixin.Root.(ListView__MixinBinder); ok {
				w, r, mixin.Root = binder.Bind(w, r, mixin.Root)
			} else {
				break
			}

			if w == nil || r == nil {
				return
			}
		}
	}

	var (
		paginator  pagination.Pagination[T]
		pageObject pagination.PageObject[T]
	)
	if getter, ok := view.(ListView__Paginator[T]); ok {
		paginator, pageObject, err = getter.GetPaginator(r, qs)
	} else {
		paginator, pageObject, err = v.GetPaginator(r, qs)
	}
	if err != nil && !errors.Is(err, errors.NoRows) {
		v.onError(w, r, err)
		return
	}

	r = r.WithContext(
		context.WithValue(
			context.WithValue(r.Context(), contextKeyPaginator, paginator),
			contextKeyPage, pageObject,
		),
	)

	viewCtx, err := v.GetContext(r, qs)
	if err != nil {
		v.onError(w, r, err)
		return
	}

	viewCtx.Set("view", view)
	viewCtx.Set("view_paginator", paginator)
	viewCtx.Set("view_paginator_object", pageObject)
	viewCtx.Set("view_max_amount", v.MaxAmount)
	viewCtx.Set("view_amount_param", v.AmountParam)
	viewCtx.Set("view_page_param", v.PageParam)

	for mixin, depth := range mixins.Iter(false) {
		// only call the GetContext method for mixins.
		// do not include the view itself, the GetContext method
		// of the view will be called later.
		if depth == 0 {
			continue
		}

		if getter, ok := mixin.Root.(ListView__ContextGetter[T]); ok {
			viewCtx, err = getter.GetContext(r, qs, viewCtx)
			if err != nil {
				v.onError(w, r, err)
				return
			}
		}

		if getter, ok := mixin.Root.(ListView__MixinContextGetter[T]); ok {
			viewCtx, err = getter.GetContext(r, view, qs, viewCtx)
			if err != nil {
				v.onError(w, r, err)
				return
			}
		}
	}

	if getter, ok := view.(ListView__ContextGetter[T]); ok {
		viewCtx, err = getter.GetContext(r, qs, viewCtx)
		if err != nil {
			v.onError(w, r, err)
			return
		}
	}

	for mixin, depth := range mixins.Iter(false) {
		// The view itself cannot hijack like this.
		// The view has to override the Render method.
		if depth == 0 {
			continue
		}

		if getter, ok := mixin.Root.(ListView__MixinHijacker[T]); ok {
			wr, req, err := getter.Hijack(w, r, view, qs, viewCtx)
			if err != nil {
				v.onError(w, r, err)
				return
			}

			// The mixin has hijacked and written to the response.
			// No need to keep processing further.
			if wr == nil || req == nil {
				return
			}
			w = wr
			r = req
		}
	}

	if err = views.TryServeTemplateView(w, r, []views.View{view, v}, viewCtx); err != nil {
		v.onError(w, r, err)
	}
}

func (v *View[T]) Clone() *View[T] {
	return &View[T]{
		Model:            attrs.NewObject[T](context.Background(), reflect.TypeOf(v.Model)),
		AllowedMethods:   slices.Clone(v.AllowedMethods),
		BaseTemplateKey:  v.BaseTemplateKey,
		TemplateName:     v.TemplateName,
		AmountParam:      v.AmountParam,
		PageParam:        v.PageParam,
		OrderParam:       v.OrderParam,
		OrderableColumns: slices.Clone(v.OrderableColumns),
		MaxAmount:        v.MaxAmount,
		DefaultAmount:    v.DefaultAmount,
		ListColumns:      slices.Clone(v.ListColumns),
		Mixins:           v.Mixins,
		TitleFieldColumn: v.TitleFieldColumn,
		GetContextFn:     v.GetContextFn,
		ChangeContextFn:  v.ChangeContextFn,
		List:             v.List,
		CountQuerySet:    v.CountQuerySet,
		QuerySet:         v.QuerySet,
		OnError:          v.OnError,
	}
}

func (v *View[T]) onError(w http.ResponseWriter, r *http.Request, err error) {
	logger.Errorf(r.Context(),

		"Error while serving view: %v", err,
	)
	if v.OnError != nil {
		v.OnError(w, r, err)
	} else {
		except.Fail(
			http.StatusInternalServerError,
			"Error while serving view: %v", err,
		)
	}
}

func (v *View[T]) ServeXXX(w http.ResponseWriter, req *http.Request) {}

func (v *View[T]) Methods() []string {
	return v.AllowedMethods
}

func (v *View[T]) Bind(w http.ResponseWriter, req *http.Request) (views.View, error) {
	var mixins []views.View = []views.View{
		&ListObjectMixin[T]{ListView: v},
	}
	if v.Mixins != nil {
		mixins = append(mixins, v.Mixins(req, v)...)
	}
	return NewBoundView(w, req, v, mixins), nil
}

func (v *View[T]) GetTemplates(req *http.Request) []string {
	switch t := v.TemplateName.(type) {
	case string:
		return []string{t}
	case []string:
		return t
	}
	return []string{}
}

func (v *View[T]) Render(w http.ResponseWriter, req *http.Request, templateName string, context ctx.Context) error {
	return tpl.FRender(w, context, v.BaseTemplateKey, templateName)
}

func (v *View[T]) GetListColumns(r *http.Request) ([]ListColumn[T], error) {
	if v.ListColumns == nil {
		return nil, errors.ValueError.Wrapf("no columns defined for list view")
	}

	var cols = slices.Clone(v.ListColumns)
	if v.TitleFieldColumn != nil && len(cols) > 0 {
		cols[0] = v.TitleFieldColumn(cols[0])
	}

	orderParam := v.OrderParam
	if orderParam == "" {
		orderParam = "order"
	}

	for i, col := range cols {
		if slices.Contains(v.OrderableColumns, col.FieldName()) {
			cols[i] = OrderableColumn(col, orderParam)
		}
	}

	return cols, nil
}

func (v *View[T]) GetQuerySet(r *http.Request) (*queries.QuerySet[T], error) {
	var qs *queries.QuerySet[T]
	if v.QuerySet == nil {
		var newObj = attrs.NewObject[T](
			r.Context(),
			reflect.TypeOf(new(T)).Elem(),
		)
		qs = queries.GetQuerySet(newObj)
	} else {
		qs = v.QuerySet(r)
	}
	return qs, nil
}

func (v *View[T]) GetContext(r *http.Request, qs *queries.QuerySet[T]) (c ctx.Context, err error) {
	if v.GetContextFn != nil {
		c, err = v.GetContextFn(r, qs)
	} else {
		c = ctx.RequestContext(r)
	}
	if err != nil {
		return c, err
	}

	if v.ChangeContextFn != nil {
		c, err = v.ChangeContextFn(r, qs, c)
	}

	return c, err
}

func (v *View[T]) getPaginator(req *http.Request, qs *queries.QuerySet[T]) (pagination.Pagination[T], pagination.PageObject[T], int, int, error) {
	var (
		amountValue = req.URL.Query().Get(v.AmountParam)
		pageValue   = req.URL.Query().Get(v.PageParam)
		amount      int
		page        int
		err         error
	)
	if amountValue == "" || v.AmountParam == "" {
		amount = v.DefaultAmount
	} else {
		amount, err = strconv.Atoi(amountValue)
	}
	if err != nil {
		amount = v.DefaultAmount
	}

	if pageValue == "" {
		page = 1
	} else {
		page, err = strconv.Atoi(pageValue)
	}
	if err != nil {
		page = 1
	}

	var paginator = &pagination.QueryPaginator[T]{
		Context:  req.Context(),
		Amount:   int(amount),
		GetCount: v.CountQuerySet,
		BaseQuerySet: func() *queries.QuerySet[T] {
			return qs
		},
	}

	var pageObject pagination.PageObject[T]
	pageObject, err = paginator.Page(int(page))
	return paginator, pageObject, amount, page, err
}

func (v *View[T]) GetPaginator(req *http.Request, qs *queries.QuerySet[T]) (pagination.Pagination[T], pagination.PageObject[T], error) {
	pagination, pageObject, _, _, err := v.getPaginator(req, qs)
	return pagination, pageObject, err
}
