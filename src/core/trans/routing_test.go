package trans

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/mux/v2"
)

func TestLocalizedRouteNestedDispatch(t *testing.T) {
	setLocaleTestSettings(t, localeTestSettings{
		APPVAR_TRANSLATIONS_ENABLED:         true,
		APPVAR_TRANSLATIONS_ACCEPT_LANGUAGE: []Tag{French, Dutch, EuropeanPortuguese},
		APPVAR_TRANSLATIONS_DEFAULT_LOCALE:  German,
	})

	router := mux.New()
	portal := mux.NewRoute(mux.ANY, "/portal", nil, "portal")
	localized := NewLocalizedRoute()
	portal.AddRoute(localized)
	router.AddRoute(portal)

	article := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		fmt.Fprintf(w, "%s:%s:%s", req.Method,
			LocaleFromContext(req.Context()), mux.Vars(req).Get("slug"))
	})
	localized.Get("/articles/<<slug>>", article, "article")
	localized.Post("/articles/<<slug>>/publish", article, "publish")
	localized.Get("/assets", http.HandlerFunc(writeRequestLocale), "assets").
		Preprocess(static.MarkerMiddleware)
	portal.Get("/health", http.HandlerFunc(writeRequestLocale), "health")

	for _, tc := range []struct {
		name, method, path, cookie, header string
		status                             int
		body                               string
	}{
		{name: "captures locale and article slug", method: http.MethodGet, path: "/portal/fr/articles/intro", status: http.StatusOK, body: "GET:fr:intro"},
		{name: "path locale wins over header and cookie", method: http.MethodGet, path: "/portal/pt-PT/articles/intro", cookie: "nl", header: "fr", status: http.StatusOK, body: "GET:pt-PT:intro"},
		{name: "POST child inherits locale", method: http.MethodPost, path: "/portal/nl/articles/intro/publish", status: http.StatusOK, body: "POST:nl:intro"},
		{name: "wrong method cannot invoke publish", method: http.MethodGet, path: "/portal/nl/articles/intro/publish", status: http.StatusNotFound},
		{name: "route needs the locale segment", method: http.MethodGet, path: "/portal/articles/intro", status: http.StatusNotFound},
		{name: "route needs the mount path", method: http.MethodGet, path: "/fr/articles/intro", status: http.StatusNotFound},
		{name: "locale middleware stays in its subtree", method: http.MethodGet, path: "/portal/health", cookie: "nl", header: "fr", status: http.StatusOK, body: "ko"},
		{name: "static preprocessing bypasses localization", method: http.MethodGet, path: "/portal/fr/assets", status: http.StatusOK, body: "ko"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := ContextWithLocale(t.Context(), Korean)
			req := httptest.NewRequestWithContext(ctx, tc.method, tc.path, nil)
			req.Header.Set("Accept-Language", tc.header)
			if tc.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "lang", Value: tc.cookie})
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.status || (tc.body != "" && rec.Body.String() != tc.body) {
				t.Errorf("%s %s = (%d, %q), want (%d, %q)", tc.method, tc.path, rec.Code, rec.Body.String(), tc.status, tc.body)
			}
		})
	}
}

func TestLocalizedRouteReverseRoundTrip(t *testing.T) {
	setLocaleTestSettings(t, localeTestSettings{
		APPVAR_TRANSLATIONS_ENABLED:         true,
		APPVAR_TRANSLATIONS_ACCEPT_LANGUAGE: []Tag{French, EuropeanPortuguese},
		APPVAR_TRANSLATIONS_DEFAULT_LOCALE:  French,
	})
	router := mux.New()
	localized := NewLocalizedRoute()
	localized.Get("/articles/<<slug>>", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		fmt.Fprintf(w, "%s:%s", LocaleFromContext(req.Context()), mux.Vars(req).Get("slug"))
	}), "localized-article")
	router.AddRoute(localized)

	for _, tc := range []struct {
		locale Tag
		prefix string
		slug   string
	}{
		{French, "fr", "getting-started"},
		{EuropeanPortuguese, "pt-pt", "installation"},
	} {
		t.Run(tc.locale.String(), func(t *testing.T) {
			want := "/" + tc.prefix + "/articles/" + tc.slug + "/"

			path, err := router.Reverse("localized-article", tc.locale, tc.slug)
			if err != nil || path != want {
				t.Fatalf("Reverse(tag, slug) = (%q, %v), want (%q, nil)", path, err, want)
			}

			ctxPath, err := router.ReverseContext(ContextWithLocale(t.Context(), tc.locale), "localized-article", tc.slug)
			if err != nil || ctxPath != want {
				t.Fatalf("ReverseContext(slug) = (%q, %v), want (%q, nil)", ctxPath, err, want)
			}

			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if wantBody := tc.locale.String() + ":" + tc.slug; rec.Code != http.StatusOK || rec.Body.String() != wantBody {
				t.Errorf("GET %s = (%d, %q), want (200, %q)", path, rec.Code, rec.Body.String(), wantBody)
			}
		})
	}

	// Default locale fallback when neither ctx locale nor Tag arg is supplied.
	if got, err := router.Reverse("localized-article", "intro"); err != nil || got != "/fr/articles/intro/" {
		t.Fatalf("Reverse(default, intro) = (%q, %v), want (/fr/articles/intro/, nil)", got, err)
	}

	if _, err := router.Reverse("localized-article", French); !errors.Is(err, mux.ErrNotEnoughVariables) {
		t.Errorf("Reverse(French) err = %v, want ErrNotEnoughVariables", err)
	}
	if _, err := router.Reverse("localized-article", "fr", "getting-started"); !errors.Is(err, mux.ErrTooManyVariables) {
		t.Errorf("Reverse(string, slug) err = %v, want ErrTooManyVariables", err)
	}
}

func TestLocaleRedirectMiddleware(t *testing.T) {
	setLocaleTestSettings(t, localeTestSettings{
		APPVAR_TRANSLATIONS_ENABLED:         true,
		APPVAR_TRANSLATIONS_ACCEPT_LANGUAGE: []Tag{French, EuropeanPortuguese},
		APPVAR_TRANSLATIONS_DEFAULT_LOCALE:  French,
	})

	router := mux.New()
	localized := NewLocalizedRoute()
	localized.Get("/", http.HandlerFunc(writeRequestLocale), "index")
	localized.Get("/articles/<<slug>>", http.HandlerFunc(writeRequestLocale), "article")
	router.AddRoute(localized)
	router.Get("/plain", http.HandlerFunc(writeRequestLocale), "plain")

	handler := LocaleRedirectMiddleware(router)(router)

	for _, tc := range []struct {
		name, method, path, cookie, header string
		status                             int
		location                           string
	}{
		{name: "root redirects to default locale", method: http.MethodGet, path: "/", status: http.StatusFound, location: "/fr/"},
		{name: "root respects Accept-Language", method: http.MethodGet, path: "/", header: "pt-PT", status: http.StatusFound, location: "/pt-pt/"},
		{name: "unprefixed localized route redirects with query", method: http.MethodGet, path: "/articles/intro?tab=2", cookie: "pt-PT", status: http.StatusFound, location: "/pt-pt/articles/intro?tab=2"},
		{name: "existing non-localized route is untouched", method: http.MethodGet, path: "/plain", status: http.StatusOK},
		{name: "already localized route is untouched", method: http.MethodGet, path: "/fr/articles/intro", status: http.StatusOK},
		{name: "invalid prefix stays 404", method: http.MethodGet, path: "/invalid!/articles/intro", status: http.StatusNotFound},
		{name: "unknown path stays 404", method: http.MethodGet, path: "/missing", status: http.StatusNotFound},
		{name: "POST is not redirected", method: http.MethodPost, path: "/articles/intro", status: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.header != "" {
				req.Header.Set("Accept-Language", tc.header)
			}
			if tc.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "lang", Value: tc.cookie})
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.status || rec.Header().Get("Location") != tc.location {
				t.Errorf("%s %s = (%d, Location=%q), want (%d, Location=%q)",
					tc.method, tc.path, rec.Code, rec.Header().Get("Location"), tc.status, tc.location)
			}
		})
	}
}

func TestLocalizedRouteCustomPrefixesAndCodec(t *testing.T) {
	setLocaleTestSettings(t, localeTestSettings{
		APPVAR_TRANSLATIONS_ENABLED:        true,
		APPVAR_TRANSLATIONS_DEFAULT_LOCALE: NetherlandsDutch,
		APPVAR_TRANSLATIONS_LOCALES: []Tag{
			NetherlandsDutch,
			BritishEnglish,
			GermanGermany,
		},
	})

	prefixOpt := WithLocalePrefixes(map[Tag]string{
		NetherlandsDutch: "nl",
		BritishEnglish:   "uk",
	})

	router := mux.New()
	localized := NewLocalizedRoute(prefixOpt)
	localized.Get("/shop", http.HandlerFunc(writeRequestLocale), "shop")
	router.AddRoute(localized)

	// Custom mapped prefixes and unmapped lowercase fallback.
	if got, err := router.Reverse("shop"); err != nil || got != "/nl/shop/" {
		t.Fatalf("Reverse(default) = (%q, %v), want (/nl/shop/, nil)", got, err)
	}
	if got, err := router.Reverse("shop", BritishEnglish); err != nil || got != "/uk/shop/" {
		t.Fatalf("Reverse(BritishEnglish) = (%q, %v), want (/uk/shop/, nil)", got, err)
	}
	if got, err := router.Reverse("shop", GermanGermany); err != nil || got != "/de-de/shop/" {
		t.Fatalf("Reverse(GermanGermany) = (%q, %v), want (/de-de/shop/, nil)", got, err)
	}

	// Dispatch resolves custom non-BCP-47 segment "uk" to BritishEnglish ("en-GB").
	recUK := httptest.NewRecorder()
	router.ServeHTTP(recUK, httptest.NewRequest(http.MethodGet, "/uk/shop", nil))
	if recUK.Code != http.StatusOK || recUK.Body.String() != "en-GB" {
		t.Fatalf("GET /uk/shop = (%d, %q), want (200, en-GB)", recUK.Code, recUK.Body.String())
	}

	// Redirect middleware honors the same option.
	handler := LocaleRedirectMiddleware(router, prefixOpt)(router)
	req := httptest.NewRequest(http.MethodGet, "/shop", nil)
	req.Header.Set("Accept-Language", "en-GB")
	recRedir := httptest.NewRecorder()
	handler.ServeHTTP(recRedir, req)
	if recRedir.Code != http.StatusFound || recRedir.Header().Get("Location") != "/uk/shop" {
		t.Fatalf("GET /shop (en-GB) = (%d, %q), want (302, /uk/shop)", recRedir.Code, recRedir.Header().Get("Location"))
	}

	// WithLocaleCodec custom formatter/parser.
	codecRouter := mux.New()
	codecLocalized := NewLocalizedRoute(WithLocaleCodec(
		func(tag Tag) string { return "lang-" + tag.Language },
		func(seg string) (Tag, bool) {
			if seg == "lang-de" {
				return GermanGermany, true
			}
			return Und, false
		},
	))
	codecLocalized.Get("/home", http.HandlerFunc(writeRequestLocale), "home")
	codecRouter.AddRoute(codecLocalized)

	if got, err := codecRouter.Reverse("home", GermanGermany); err != nil || got != "/lang-de/home/" {
		t.Fatalf("codec Reverse(de) = (%q, %v), want (/lang-de/home/, nil)", got, err)
	}
	recCodec := httptest.NewRecorder()
	codecRouter.ServeHTTP(recCodec, httptest.NewRequest(http.MethodGet, "/lang-de/home", nil))
	if recCodec.Code != http.StatusOK || recCodec.Body.String() != "de-DE" {
		t.Fatalf("GET /lang-de/home = (%d, %q), want (200, de-DE)", recCodec.Code, recCodec.Body.String())
	}
}
