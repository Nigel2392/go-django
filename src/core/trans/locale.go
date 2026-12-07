package trans

import (
	"context"
	"fmt"
	"net/http"

	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/mux/v2/middleware"
	"github.com/biter777/countries"
)

type localeContextKey struct{}

// ContextWithLocale returns a new context with the given locale set.
func ContextWithLocale(ctx context.Context, locale Tag) context.Context {
	return context.WithValue(ctx, localeContextKey{}, locale)
}

// LocaleFromContext retrieves the locale from the current context.
// It uses DefaultLocale when no locale is stored in the context.
func LocaleFromContext(ctx context.Context) Tag {
	if locale, ok := ctx.Value(localeContextKey{}).(Tag); ok {
		return locale
	}

	return DefaultLocale()
}

func DefaultLocale() Tag {
	if djangoapps.CONFIG.ApplicationSettings == nil {
		return English
	}
	loc, ok := djangoapps.CONFIG.ApplicationSettings.Get(APPVAR_TRANSLATIONS_DEFAULT_LOCALE)
	if !ok || loc == nil {
		return English
	}

	switch loc := loc.(type) {
	case string:
		return MustParseTag(loc)
	case Tag:
		return loc
	case countries.CountryCode:
		return FromCountry(loc)
	default:
		panic(fmt.Errorf("%T is not of type string, trans.Tag, or countries.CountryCode", loc))
	}
}

func LocaleMiddleware(localeFromRequest func(r *http.Request) (Tag, bool)) middleware.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tag, ok := localeFromRequest(r)
			if !ok {
				tag = DefaultLocale()
			}

			next.ServeHTTP(w, r.WithContext(
				ContextWithLocale(r.Context(), tag),
			))
		})
	}
}
