package translations

import (
	"net/http"

	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
)

func TranslatorMiddleware() func(next http.Handler) http.Handler {
	fallbackMatcher := trans.NewMatcher([]trans.Tag{
		trans.English,
		trans.Dutch,
	})
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {

			if static.Request(req) {
				next.ServeHTTP(w, req)
				return
			}

			matcher := fallbackMatcher
			if accept, err := trans.AcceptLanguagesErr(); err == nil && len(accept) > 0 {
				if m, err := trans.Matcher(); err == nil && m != nil {
					matcher = m
				}
			} else if configured, err := trans.ConfiguredLocales(); err == nil && len(configured) > 0 {
				if m, err := trans.Matcher(); err == nil && m != nil {
					matcher = m
				}
			}

			var explicit = req.Header.Get("X-Locale")
			var preferred string
			if lang, err := req.Cookie("lang"); err == nil {
				preferred = lang.Value
			}

			var header = req.Header.Get("Accept-Language")
			var tag, _, _ = matcher.MatchStrings(
				explicit,
				preferred,
				header,
			)

			req = req.WithContext(
				trans.ContextWithLocale(req.Context(), tag),
			)

			logger.Debugf(
				"Using locale '%s' for header %s",
				tag.String(),
				header,
			)

			next.ServeHTTP(w, req)
		})
	}
}
