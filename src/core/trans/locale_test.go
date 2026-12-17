package trans

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/mux/v2"
)

type localeTestContextKey struct{}

func TestLocaleFromContext(t *testing.T) {
	for _, tc := range []struct {
		name        string
		settings    localeTestSettings
		contextTag  *Tag
		wantDefault Tag
		want        Tag
	}{
		{name: "no bound settings", wantDefault: English, want: English},
		{name: "no configured default", settings: localeTestSettings{}, wantDefault: English, want: English},
		{name: "nil setting", settings: localeTestSettings{APPVAR_TRANSLATIONS_DEFAULT_LOCALE: nil}, wantDefault: English, want: English},
		{name: "configured default", settings: localeTestSettings{APPVAR_TRANSLATIONS_DEFAULT_LOCALE: Dutch}, wantDefault: Dutch, want: Dutch},
		{name: "explicit undetermined default", settings: localeTestSettings{APPVAR_TRANSLATIONS_DEFAULT_LOCALE: Und}, wantDefault: Und, want: Und},
		{name: "explicit locale", settings: localeTestSettings{APPVAR_TRANSLATIONS_DEFAULT_LOCALE: Dutch}, contextTag: &French, wantDefault: Dutch, want: French},
		{name: "undetermined context locale overrides default", contextTag: &Und, wantDefault: English, want: Und},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setLocaleTestSettings(t, tc.settings)
			parent := context.WithValue(t.Context(), localeTestContextKey{}, "keep")
			ctx := parent
			if tc.contextTag != nil {
				ctx = ContextWithLocale(parent, *tc.contextTag)
			}
			if got := DefaultLocale(); got != tc.wantDefault {
				t.Errorf("DefaultLocale() = %s, want %s", got, tc.wantDefault)
			}
			if got := LocaleFromContext(ctx); got != tc.want {
				t.Errorf("LocaleFromContext() = %s, want %s", got, tc.want)
			}
			if got := LocaleFromContext(parent); got != tc.wantDefault {
				t.Errorf("parent locale = %s, want %s", got, tc.wantDefault)
			}
			if got := ctx.Value(localeTestContextKey{}); got != "keep" {
				t.Errorf("parent context value = %v, want keep", got)
			}
		})
	}
}

func TestLocaleMiddlewareResolvesEachRequest(t *testing.T) {
	settings := localeTestSettings{APPVAR_TRANSLATIONS_DEFAULT_LOCALE: French}
	setLocaleTestSettings(t, settings)
	handler := LocaleMiddleware(func(req *http.Request) (Tag, bool) {
		switch req.URL.Path {
		case "/dutch":
			return Dutch, true
		case "/und":
			return Und, true
		default:
			return Japanese, false
		}
	})(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if got := req.Context().Value(localeTestContextKey{}); got != "keep" {
			t.Errorf("request context value = %v, want keep", got)
		}
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, LocaleFromContext(req.Context()).String())
	}))

	for _, tc := range []struct {
		name, path, want string
		defaultTag       Tag
	}{
		{"resolved locale", "/dutch", "nl", French},
		{"resolved undetermined locale", "/und", "und", French},
		{"unresolved locale uses configured default", "/other", "fr", French},
		{"existing handler follows updated default", "/other", "de", German},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings.Set(APPVAR_TRANSLATIONS_DEFAULT_LOCALE, tc.defaultTag)
			ctx := ContextWithLocale(context.WithValue(t.Context(), localeTestContextKey{}, "keep"), Korean)
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusAccepted || rec.Body.String() != tc.want {
				t.Errorf("response = (%d, %q), want (202, %q)", rec.Code, rec.Body.String(), tc.want)
			}
			if got := LocaleFromContext(req.Context()); got != Korean {
				t.Errorf("middleware changed the input request locale to %s", got)
			}
		})
	}
}

func TestLocalizationMiddlewareNegotiation(t *testing.T) {
	setLocaleTestSettings(t, localeTestSettings{
		APPVAR_TRANSLATIONS_ENABLED:        true,
		APPVAR_TRANSLATIONS_LOCALES:        []string{"en", "fr", "nl"},
		APPVAR_TRANSLATIONS_DEFAULT_LOCALE: Dutch,
	})
	for _, tc := range []struct {
		name, param, cookie, header, want string
		static                            bool
	}{
		{name: "path locale beats cookie and header", param: "fr", cookie: "nl", header: "en", want: "fr"},
		{name: "well-formed unmatched path locale stays explicit", param: "ja", cookie: "nl", header: "en", want: "ja"},
		{name: "malformed path locale uses configured default", param: "??", header: "fr", want: "nl"},
		{name: "cookie beats header", cookie: "nl", header: "fr", want: "nl"},
		{name: "malformed cookie falls back to header", cookie: "not a tag", header: "fr", want: "fr"},
		{name: "unmatched cookie falls back to header", cookie: "ja", header: "nl", want: "nl"},
		{name: "weighted headers", header: "en;q=0.3, fr;q=0.9, nl;q=0.5", want: "fr"},
		{name: "no preference uses first supported locale", want: "en"},
		{name: "unsupported header uses first supported locale", header: "ja", want: "en"},
		{name: "static requests bypass localization", param: "nl", cookie: "nl", header: "fr", static: true, want: "ko"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(ContextWithLocale(t.Context(), Korean), http.MethodGet, "/resource", nil)
			if tc.param != "" {
				req = mux.SetContextVars(req, mux.Variables{"locale": {tc.param}})
			}
			if tc.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "lang", Value: tc.cookie})
			}
			req.Header.Set("Accept-Language", tc.header)
			if tc.static {
				req = static.MarkRequest(req, true)
			}
			rec := httptest.NewRecorder()
			localizationMiddleware("locale")(http.HandlerFunc(writeRequestLocale)).ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Body.String() != tc.want {
				t.Errorf("localized response = (%d, %q), want (200, %q)", rec.Code, rec.Body.String(), tc.want)
			}
		})
	}
}

func TestLocalizationMiddlewareHandlesInvalidSettings(t *testing.T) {
	setLocaleTestSettings(t, localeTestSettings{APPVAR_TRANSLATIONS_LOCALES: []string{"??"}})
	req := httptest.NewRequestWithContext(ContextWithLocale(t.Context(), Japanese), http.MethodGet, "/resource", nil)
	req.Header.Set("Accept-Language", "fr")
	rec := httptest.NewRecorder()
	localizationMiddleware("locale")(http.HandlerFunc(writeRequestLocale)).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "ja" {
		t.Errorf("response = (%d, %q), want (200, ja)", rec.Code, rec.Body.String())
	}
}

func TestNewLocalizedRoute(t *testing.T) {
	setLocaleTestSettings(t, localeTestSettings{
		APPVAR_TRANSLATIONS_ENABLED:         true,
		APPVAR_TRANSLATIONS_ACCEPT_LANGUAGE: []Tag{French, EuropeanPortuguese},
		APPVAR_TRANSLATIONS_DEFAULT_LOCALE:  German,
	})
	router := mux.New()
	localized := NewLocalizedRoute()
	localized.Get("/docs", http.HandlerFunc(writeRequestLocale), "translated-docs")
	router.AddRoute(localized)
	router.Get("/plain", http.HandlerFunc(writeRequestLocale), "plain-docs")

	for _, tc := range []struct {
		path   string
		status int
		want   string
	}{
		{"/fr/docs", http.StatusOK, "fr"},
		{"/pt-PT/docs", http.StatusOK, "pt-PT"},
		{"/pt_pt/docs", http.StatusOK, "pt-PT"},
		{"/es/docs", http.StatusNotFound, ""},
		{"/invalid!/docs", http.StatusNotFound, ""},
		{"/plain", http.StatusOK, "de"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.status || (tc.want != "" && rec.Body.String() != tc.want) {
				t.Errorf("GET %s = (%d, %q), want (%d, %q)", tc.path, rec.Code, rec.Body.String(), tc.status, tc.want)
			}
		})
	}
}

func writeRequestLocale(w http.ResponseWriter, req *http.Request) {
	io.WriteString(w, LocaleFromContext(req.Context()).String())
}

func TestEnabledAndSetContextState(t *testing.T) {
	t.Run("defaults to false when unset or nil", func(t *testing.T) {
		setLocaleTestSettings(t, nil)
		if Enabled(t.Context()) {
			t.Fatal("Enabled() = true with nil settings, want false")
		}
		setLocaleTestSettings(t, localeTestSettings{})
		if Enabled(t.Context()) {
			t.Fatal("Enabled() = true when APPVAR_TRANSLATIONS_ENABLED unset, want false")
		}
		setLocaleTestSettings(t, localeTestSettings{APPVAR_TRANSLATIONS_ENABLED: nil})
		if Enabled(t.Context()) {
			t.Fatal("Enabled() = true when APPVAR_TRANSLATIONS_ENABLED is nil, want false")
		}
	})

	t.Run("respects bool setting", func(t *testing.T) {
		setLocaleTestSettings(t, localeTestSettings{APPVAR_TRANSLATIONS_ENABLED: true})
		if !Enabled(t.Context()) {
			t.Fatal("Enabled() = false with bool true, want true")
		}
		setLocaleTestSettings(t, localeTestSettings{APPVAR_TRANSLATIONS_ENABLED: false})
		if Enabled(t.Context()) {
			t.Fatal("Enabled() = true with bool false, want false")
		}
	})

	t.Run("respects func setting with context", func(t *testing.T) {
		type allowKey struct{}
		setLocaleTestSettings(t, localeTestSettings{
			APPVAR_TRANSLATIONS_ENABLED: func(ctx context.Context) bool {
				allow, _ := ctx.Value(allowKey{}).(bool)
				return allow
			},
		})
		if Enabled(t.Context()) {
			t.Fatal("Enabled() = true when func returns false, want false")
		}
		if !Enabled(context.WithValue(t.Context(), allowKey{}, true)) {
			t.Fatal("Enabled() = false when func returns true, want true")
		}
	})

	t.Run("SetContextState overrides settings in both directions", func(t *testing.T) {
		setLocaleTestSettings(t, localeTestSettings{APPVAR_TRANSLATIONS_ENABLED: false})
		if !Enabled(SetContextState(t.Context(), true)) {
			t.Fatal("SetContextState(true) did not override false setting")
		}

		setLocaleTestSettings(t, localeTestSettings{APPVAR_TRANSLATIONS_ENABLED: true})
		if Enabled(SetContextState(t.Context(), false)) {
			t.Fatal("SetContextState(false) did not override true setting")
		}
	})

	t.Run("misconfigured setting raises 500 server error", func(t *testing.T) {
		setLocaleTestSettings(t, localeTestSettings{APPVAR_TRANSLATIONS_ENABLED: "yes"})
		defer func() {
			r := recover()
			if r == nil {
				t.Fatal("expected panic for invalid APPVAR_TRANSLATIONS_ENABLED setting")
			}
			err, ok := r.(error)
			if !ok {
				t.Fatalf("panic value = %T (%v), want error", r, r)
			}
			srvErr := except.GetServerError(err)
			if srvErr == nil || srvErr.StatusCode() != http.StatusInternalServerError {
				t.Fatalf("server error = %v, want 500", srvErr)
			}
		}()
		_ = Enabled(t.Context())
	})

	t.Run("localizationMiddleware bypasses negotiation when disabled", func(t *testing.T) {
		setLocaleTestSettings(t, localeTestSettings{
			APPVAR_TRANSLATIONS_ENABLED:        false,
			APPVAR_TRANSLATIONS_LOCALES:        []string{"en", "fr", "nl"},
			APPVAR_TRANSLATIONS_DEFAULT_LOCALE: Dutch,
		})
		req := httptest.NewRequestWithContext(ContextWithLocale(t.Context(), Korean), http.MethodGet, "/resource", nil)
		req = mux.SetContextVars(req, mux.Variables{"locale": {"fr"}})
		req.Header.Set("Accept-Language", "nl")
		rec := httptest.NewRecorder()
		localizationMiddleware("locale")(http.HandlerFunc(writeRequestLocale)).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != "ko" {
			t.Errorf("disabled localizationMiddleware = (%d, %q), want (200, \"ko\")", rec.Code, rec.Body.String())
		}

		// Re-enabling via SetContextState activates negotiation for that request only.
		reqEnabled := req.WithContext(SetContextState(req.Context(), true))
		recEnabled := httptest.NewRecorder()
		localizationMiddleware("locale")(http.HandlerFunc(writeRequestLocale)).ServeHTTP(recEnabled, reqEnabled)
		if recEnabled.Code != http.StatusOK || recEnabled.Body.String() != "fr" {
			t.Errorf("context-enabled localizationMiddleware = (%d, %q), want (200, \"fr\")", recEnabled.Code, recEnabled.Body.String())
		}
	})
}
