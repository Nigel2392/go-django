package trans

import (
	"net/http"

	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/mux/v2"
)

func NewLocalizedRoute() *mux.Route {
	const param = "language_tag"
	var route = mux.NewRoute(mux.ANY, "/<<"+param+">>", nil)
	route.Use(localizationMiddleware(param))
	return route
}

func localizationMiddleware(localeParam string) func(next http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {

		matcher, err := Matcher()
		if err != nil {
			return next
		}

		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {

			if static.Request(req) || !Enabled(req.Context()) {
				next.ServeHTTP(w, req)
				return
			}

			var (
				err            error
				tag            Tag
				match          Tag
				matched        bool
				vars           = mux.Vars(req)
				languageId, ok = vars.GetOK(localeParam)
			)

			// if not ok, get from header and `GOTO addTagRequest` label (skip parsing languageId)
			if !ok {
				var preferred string
				if lang, err := req.Cookie("lang"); err == nil {
					preferred = lang.Value
				}

				var header = req.Header.Get("Accept-Language")
				tag, _, _ = matcher.MatchStrings(
					preferred,
					header,
				)

				goto addTagRequest
			}

			tag, err = ParseTag(languageId)
			if err != nil {
				tag = DefaultLocale()
				logger.Warnf("error parsing languageId %q: %v", languageId, err)
				goto addTagRequest
			}

			match, _, matched = matcher.Match(tag)
			if matched {
				tag = match
			}

		addTagRequest:
			req = req.WithContext(
				ContextWithLocale(req.Context(), tag),
			)

			next.ServeHTTP(w, req)
		})
	}
}
