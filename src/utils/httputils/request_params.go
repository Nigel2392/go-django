package httputils

import (
	"context"
	"net/http"
	"net/url"
	"reflect"

	"github.com/Nigel2392/go-django/contrib/shop/core/shared/signals"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/utils/bedmaking"
	"github.com/Nigel2392/versatile/embedders"
)

type (
	RequestParameterEmbeddersRegistryFunc = func(r *http.Request, object attrs.Definer, params url.Values)
	requestParametersContextKey           struct{}
)

var RequestParameterEmbeddersRegistry = bedmaking.Make[RequestParameterEmbeddersRegistryFunc](bedmaking.Config{
	NameFormat: "DjangoRequestParameters_For_%s",
	Options: []embedders.Option{
		embedders.OnlyDirectEmbedders(true),
		embedders.Arg(false, reflect.TypeFor[*http.Request]()),
		embedders.Arg(false, reflect.TypeFor[attrs.Definer]()),
		embedders.Arg(false, reflect.TypeFor[url.Values]()),
	},
})

func RequestParametersFromContext(ctx context.Context) (url.Values, bool) {
	v := ctx.Value(requestParametersContextKey{})
	if v == nil {
		return url.Values{}, false
	}

	p, ok := v.(url.Values)
	if !ok {
		return p, false
	}

	return p, true
}

func RequestParametersForModel(r *http.Request, object attrs.Definer) (*http.Request, url.Values, error) {
	if RequestParameterEmbeddersRegistry.Count(object) == 0 {
		return r, url.Values{}, nil
	}

	destination := make(url.Values)
	err := RequestParameterEmbeddersRegistry.Call(
		object, r, object, destination,
	)
	if err != nil {
		return r, destination, err
	}

	if len(destination) > 0 {
		r = r.WithContext(context.WithValue(
			r.Context(),
			requestParametersContextKey{},
			destination,
		))
	}

	return r, destination, nil
}

var _, _ = attrs.InitModelRegister.Listen(context.Background(), func(ctx context.Context, s signals.Signal[attrs.SignalInitMeta], sim attrs.SignalInitMeta) error {
	RequestParameterEmbeddersRegistry.Register(sim.Definer)
	return nil
})
