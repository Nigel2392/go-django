package trans

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/mux/v2"
)

var (
	_ mux.BoundMatcher     = localeMatcher{}
	_ mux.ContextFormatter = localeMatcher{}
)

// LocalizedRouteOption configures URL prefix matching and formatting for
// NewLocalizedRoute, TryLocaleRedirect, and LocaleRedirectMiddleware.
type LocalizedRouteOption func(*localizedRouteConfig)

type localizedRouteConfig struct {
	prefixes    map[Tag]string
	prefixToTag map[string]Tag
	formatFn    func(Tag) string
	parseFn     func(string) (Tag, bool)
}

func buildLocalizedRouteConfig(opts []LocalizedRouteOption) *localizedRouteConfig {
	cfg := &localizedRouteConfig{}
	for _, opt := range opts {
		if opt != nil {
			opt(cfg)
		}
	}
	return cfg
}

// WithLocalePrefixes maps specific locale tags to custom URL path segments
// (for example, trans.NetherlandsDutch -> "nl" or trans.BritishEnglish -> "uk").
// Unmapped locales fall back to the lowercase tag string.
func WithLocalePrefixes(prefixes map[Tag]string) LocalizedRouteOption {
	return func(cfg *localizedRouteConfig) {
		if len(prefixes) == 0 {
			return
		}
		if cfg.prefixes == nil {
			cfg.prefixes = make(map[Tag]string, len(prefixes))
		}
		if cfg.prefixToTag == nil {
			cfg.prefixToTag = make(map[string]Tag, len(prefixes))
		}
		for tag, seg := range prefixes {
			clean := strings.Trim(strings.TrimSpace(seg), "/")
			if tag == Und || clean == "" {
				continue
			}
			cfg.prefixes[tag] = clean
			cfg.prefixToTag[strings.ToLower(clean)] = tag
		}
	}
}

// WithLocaleCodec customizes how locale tags are formatted into URL segments
// and parsed back from URL segments.
func WithLocaleCodec(format func(Tag) string, parse func(string) (Tag, bool)) LocalizedRouteOption {
	return func(cfg *localizedRouteConfig) {
		if format != nil {
			cfg.formatFn = format
		}
		if parse != nil {
			cfg.parseFn = parse
		}
	}
}

func (c *localizedRouteConfig) key() string {
	if c == nil || (len(c.prefixToTag) == 0 && c.parseFn == nil) {
		return "locale"
	}
	parts := make([]string, 0, len(c.prefixToTag)+1)
	for seg, tag := range c.prefixToTag {
		parts = append(parts, seg+"="+tag.String())
	}
	slices.Sort(parts)
	if c.parseFn != nil {
		parts = append(parts, fmt.Sprintf("fn=%p", c.parseFn))
	}
	return "locale:" + strings.Join(parts, ",")
}

func (c *localizedRouteConfig) format(tag Tag) string {
	if c != nil {
		if seg, ok := c.prefixes[tag]; ok && seg != "" {
			return seg
		}
		if c.formatFn != nil {
			if seg := strings.Trim(strings.TrimSpace(c.formatFn(tag)), "/"); seg != "" {
				return seg
			}
		}
	}
	return strings.ToLower(tag.String())
}

func (c *localizedRouteConfig) parse(seg string) (Tag, bool) {
	if seg == "" {
		return Und, false
	}
	if c != nil {
		if tag, ok := c.prefixToTag[strings.ToLower(seg)]; ok {
			return tag, true
		}
		if c.parseFn != nil {
			if tag, ok := c.parseFn(seg); ok && tag != Und {
				return tag, true
			}
		}
	}
	tag, err := ParseTag(seg)
	if err != nil {
		return Und, false
	}
	matcher, err := Matcher()
	if err != nil {
		return Und, false
	}
	match, _, matched := matcher.Match(tag)
	if !matched {
		return Und, false
	}
	return match, true
}

type localeMatcher struct {
	name string
	cfg  *localizedRouteConfig
}

func (m localeMatcher) Key() string            { return m.cfg.key() }
func (m localeMatcher) Flags() mux.MatcherFlag { return mux.M_CAPTURE | mux.M_IMPLICIT }
func (m localeMatcher) Priority() int          { return 100 }
func (m localeMatcher) String() string         { return "<<" + m.name + ">>" }
func (m localeMatcher) Name() string           { return m.name }
func (m localeMatcher) Literal() string        { return "" }

func (m localeMatcher) Match(p *mux.PathBuf) (string, bool) {
	seg := p.Consume()
	if _, ok := m.cfg.parse(seg); !ok {
		return "", false
	}
	return seg, true
}

func (m localeMatcher) Format(b io.StringWriter, args []any) (int, error) {
	return m.FormatContext(context.Background(), b, args)
}

func (m localeMatcher) FormatContext(ctx context.Context, b io.StringWriter, args []any) (int, error) {
	if len(args) > 0 {
		if tag, ok := args[0].(Tag); ok && tag != Und {
			_, err := b.WriteString(m.cfg.format(tag))
			return 1, err
		}
	}
	tag := LocaleFromContext(ctx)
	if tag == Und {
		tag = DefaultLocale()
	}
	tag = ResolveConfiguredLocale(tag)
	_, err := b.WriteString(m.cfg.format(tag))
	return 0, err
}

func NewLocalizedRoute(opts ...LocalizedRouteOption) *mux.Route {
	const param = "language_tag"
	cfg := buildLocalizedRouteConfig(opts)
	var route = mux.NewRoute(mux.ANY, "/<<"+param+">>", nil)
	route.Path.Path[0].Matcher = localeMatcher{name: param, cfg: cfg}
	route.Use(localizationMiddlewareWithConfig(param, cfg))
	return route
}

// TryLocaleRedirect checks whether an unmatched GET/HEAD request matches a
// route under the request's detected locale prefix and, if so, writes a 302
// redirect preserving the query string.
func TryLocaleRedirect(m *mux.Mux, w http.ResponseWriter, req *http.Request, opts ...LocalizedRouteOption) bool {
	if m == nil || (req.Method != http.MethodGet && req.Method != http.MethodHead) {
		return false
	}
	if static.Request(req) || !Enabled(req.Context()) {
		return false
	}

	tag := detectRequestLocale(req)
	if tag == Und {
		return false
	}

	cfg := buildLocalizedRouteConfig(opts)
	prefix := cfg.format(tag)

	var targetPath string
	if req.URL.Path == "" || req.URL.Path == "/" {
		targetPath = "/" + prefix + "/"
	} else {
		targetPath = "/" + prefix + "/" + strings.TrimPrefix(req.URL.Path, "/")
	}

	if route, _ := m.Match(req.Method, targetPath); route == nil {
		return false
	}

	targetURL := targetPath
	if req.URL.RawQuery != "" {
		targetURL += "?" + req.URL.RawQuery
	}
	http.Redirect(w, req, targetURL, http.StatusFound)
	return true
}

// LocaleRedirectMiddleware wraps next (typically a *mux.Mux) and redirects
// unmatched GET/HEAD requests to their locale-prefixed counterpart when one
// exists on m.
func LocaleRedirectMiddleware(m *mux.Mux, opts ...LocalizedRouteOption) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if m != nil {
				if route, _ := m.Match(req.Method, req.URL.Path); route == nil {
					if TryLocaleRedirect(m, w, req, opts...) {
						return
					}
				}
			}
			next.ServeHTTP(w, req)
		})
	}
}

func detectRequestLocale(req *http.Request) Tag {
	var preferred string
	if lang, err := req.Cookie("lang"); err == nil {
		preferred = lang.Value
	}
	header := req.Header.Get("Accept-Language")

	if matcher, err := Matcher(); err == nil {
		if tag, _, matched := matcher.MatchStrings(preferred, header); matched {
			return tag
		}
	}

	tag := LocaleFromContext(req.Context())
	if tag == Und {
		tag = DefaultLocale()
	}
	return ResolveConfiguredLocale(tag)
}

func localizationMiddleware(localeParam string) func(next http.Handler) http.Handler {
	return localizationMiddlewareWithConfig(localeParam, nil)
}

func localizationMiddlewareWithConfig(localeParam string, cfg *localizedRouteConfig) func(next http.Handler) http.Handler {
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

			if parsed, ok := cfg.parse(languageId); ok {
				tag = parsed
				goto addTagRequest
			}

			tag, err = ParseTag(languageId)
			if err != nil {
				tag = DefaultLocale()
				logger.NameSpace("translate").Warnf(req.Context(),

					"error parsing languageId %q: %v", languageId, err)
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
