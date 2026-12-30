package httputils

import (
	"context"
	"net/http"
	"net/url"
	"reflect"
	"sync"

	"github.com/Nigel2392/go-django/contrib/shop/core/shared/signals"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/utils/bedmaking"
	"github.com/Nigel2392/versatile/embedders"
)

type (
	RequestParameterEmbeddersRegistryFunc = func(r *http.Request, object attrs.Definer, params RequestParameters)
	requestParametersContextKey           struct{}
)

var (
	_getLogger func() logger.Log = sync.OnceValue(func() logger.Log {
		return logger.NameSpace("httputils")
	})
)

func getLogger() logger.Log {
	if log := _getLogger(); log != nil {
		return log
	}

	return &logger.Logger{}
}

var RequestParameterEmbeddersRegistry = bedmaking.Make[RequestParameterEmbeddersRegistryFunc](bedmaking.Config{
	NameFormat: "DjangoRequestParameters_For_%s",
	Options: []embedders.Option{
		embedders.OnlyDirectEmbedders(true),
		embedders.Arg(false, reflect.TypeFor[*http.Request]()),
		embedders.Arg(false, reflect.TypeFor[attrs.Definer]()),
		embedders.Arg(false, reflect.TypeFor[RequestParameters]()),
	},
})

type RequestParameters url.Values

func (v RequestParameters) EncodeForURL(u string) string {
	if len(v) == 0 {
		return u
	}

	_u, err := url.Parse(u)
	if err != nil {
		return u
	}

	if _u.RawQuery == "" {
		_u.RawQuery = v.Encode()
	} else {
		_u.RawQuery = _u.RawQuery + "&" + v.Encode()
	}

	return _u.String()
}

func (v RequestParameters) Add(key string, value string) {
	(url.Values)(v).Add(key, value)
}
func (v RequestParameters) Clone() url.Values {
	return (url.Values)(v).Clone()
}
func (v RequestParameters) Del(key string) {
	(url.Values)(v).Del(key)
}
func (v RequestParameters) Encode() string {
	return (url.Values)(v).Encode()
}
func (v RequestParameters) Get(key string) string {
	return (url.Values)(v).Get(key)
}
func (v RequestParameters) Has(key string) bool {
	return (url.Values)(v).Has(key)
}
func (v RequestParameters) Set(key string, value string) {
	(url.Values)(v).Set(key, value)
}

func RequestParametersFromContext(ctx context.Context) (RequestParameters, bool) {
	v := ctx.Value(requestParametersContextKey{})
	if v == nil {
		return RequestParameters{}, false
	}

	p, ok := v.(RequestParameters)
	if !ok {
		return p, false
	}

	return p, true
}

func RequestParametersForModel(r *http.Request, object attrs.Definer) (*http.Request, RequestParameters, error) {
	if RequestParameterEmbeddersRegistry.Count(object) == 0 {
		getLogger().Debugf(r.Context(), "object %T has no request parameter embedders or is not registered", object)
		return r, RequestParameters{}, nil
	}

	destination := make(RequestParameters)
	err := RequestParameterEmbeddersRegistry.Call(
		object, r, object, destination,
	)
	if err != nil {
		return r, destination, err
	}

	if len(destination) > 0 {
		getLogger().Debugf(r.Context(), "adding request parameters to object %T: %v", object, destination.Encode())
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
	getLogger().Debugf(ctx, "registering object %T: %d", sim.Definer, RequestParameterEmbeddersRegistry.Count(sim.Definer))
	return nil
})
