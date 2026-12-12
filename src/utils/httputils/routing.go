package httputils

import (
	"fmt"
	"iter"
	"net/http"
	"reflect"

	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/versatile"
)

type URLBuilders interface {
	// any | []any ->
	// MultiplexerBuilder | MultiplexerErrBuilder
}

type MultiplexerBuilder[T mux.Multiplexer] interface {
	BuildRouting(T)
}

type MultiplexerErrBuilder[T mux.Multiplexer] interface {
	BuildRouting(T) error
}

type URLBuilder[T mux.Multiplexer] struct {
	routeMethods []string
	routeName    string
	routePath    string
	routeHandler http.Handler
}

func HandlerBuilder[T mux.Multiplexer](path string, handler http.Handler, name string, methods ...string) MultiplexerBuilder[T] {
	if len(methods) == 0 {
		methods = []string{http.MethodGet}
	}

	return URLBuilder[T]{
		routeMethods: methods,
		routeName:    name,
		routePath:    path,
		routeHandler: handler,
	}
}

func (u URLBuilder[T]) BuildRouting(mux T) {
	for i, method := range u.routeMethods {
		// fmt.Printf("%+v\n", method)
		if i == 0 {
			mux.Handle(method, u.routePath, u.routeHandler, u.routeName)
			continue
		}

		mux.Handle(method, u.routePath, u.routeHandler)
	}
}

func BuildRouting[T mux.Multiplexer](mux T, builderVar any, extra ...any) error {
	muxV := reflect.ValueOf(&mux).Elem()
	errorT := reflect.TypeFor[error]()

	extras := make([]reflect.Value, len(extra))
	for i, arg := range extra {
		extras[i] = reflect.ValueOf(arg)
		if !extras[i].IsValid() {
			return fmt.Errorf("BuildRouting extra argument %d requires a type", i+1)
		}
	}

	for builder, err := range UnwrapRouters(builderVar) {
		if err != nil {
			return err
		}

		method := reflect.ValueOf(builder).MethodByName("BuildRouting")
		sig := method.Type()
		if sig.IsVariadic() || sig.NumIn() == 0 || !muxV.Type().AssignableTo(sig.In(0)) || sig.NumOut() > 1 || (sig.NumOut() == 1 && sig.Out(0) != errorT) {
			return fmt.Errorf("%T.BuildRouting has incompatible signature %v", builder, sig)
		}

		args := make([]reflect.Value, 1, sig.NumIn())
		args[0] = muxV

		// Match any extras the builder accepts in the order the caller supplied them.
		remaining := extras
		for i := 1; i < sig.NumIn(); i++ {
			want := sig.In(i)
			for len(remaining) > 0 && !remaining[0].Type().AssignableTo(want) {
				remaining = remaining[1:]
			}
			if len(remaining) == 0 {
				return fmt.Errorf("%T.BuildRouting requires argument %d of type %v", builder, i+1, want)
			}
			args = append(args, remaining[0])
			remaining = remaining[1:]
		}

		results := method.Call(args)
		if len(results) == 1 && !results[0].IsNil() {
			return fmt.Errorf("%T.BuildRouting: %w", builder, results[0].Interface().(error))
		}
	}

	return nil
}

func UnwrapRouters(builderVar any) iter.Seq2[any, error] {
	var builder = reflect.ValueOf(builderVar)
	var unwrap func(rv reflect.Value, yield func(any, error) bool) bool
	unwrap = func(rv reflect.Value, yield func(any, error) bool) bool {

		if rv.Kind() == reflect.Interface && !rv.IsNil() {
			rv = rv.Elem()
		}

		if !rv.IsValid() || (rv.Kind() == reflect.Pointer && rv.IsNil()) {
			return yield(nil, versatile.ErrMethodNotFound.Wrapf("nil routing builder of type %T", builder))
		}

		switch rv.Kind() {
		case reflect.Array, reflect.Slice:
			for i := range rv.Len() {
				if !unwrap(rv.Index(i), yield) {
					break
				}
			}
		default:
			_, ok := rv.Type().MethodByName("BuildRouting")
			if !ok {
				return yield(nil, versatile.ErrMethodNotFound.Wrapf("%s does not have method 'BuildRouting'", rv.Type()))
			}

			if !yield(rv.Interface(), nil) {
				return false
			}
		}

		return true
	}

	return func(yield func(any, error) bool) {
		unwrap(builder, yield)
	}
}
