package translations

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"text/template"

	_ "embed"

	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/secrets/signing"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
)

//go:embed views_translations.js
var jsFile string

const catalogSignerSalt = "contrib.translations.catalog"

var (
	ephemeralCatalogKeyOnce sync.Once
	ephemeralCatalogKey     []byte
)

func catalogSigner() signing.Signer {
	if key, ok := djangoapps.CONFIG.GetOK[string]("APPVAR_SECRET_KEY"); ok && key != "" {
		var fallbacks [][]byte
		if raw, ok := djangoapps.CONFIG.GetOK[any]("APPVAR_SECRET_KEY_FALLBACKS"); ok && raw != nil {
			switch v := raw.(type) {
			case []string:
				fallbacks = make([][]byte, 0, len(v))
				for _, s := range v {
					if s != "" {
						fallbacks = append(fallbacks, []byte(s))
					}
				}
			case [][]byte:
				fallbacks = v
			}
		}
		return signing.NewBaseSigner([]byte(key), ":", []byte(catalogSignerSalt), "sha256", fallbacks)
	}
	ephemeralCatalogKeyOnce.Do(func() {
		ephemeralCatalogKey = make([]byte, 32)
		_, _ = rand.Read(ephemeralCatalogKey)
	})
	return signing.NewBaseSigner(ephemeralCatalogKey, ":", []byte(catalogSignerSalt), "sha256", nil)
}

// CatalogURL returns the translations.js script URL, optionally carrying a deterministic
// HMAC-SHA256 signed ?apps= parameter. If no apps are passed explicitly, it falls back
// to the current application attached to ctx via djangoapps.AppFromContext.
func CatalogURL(ctx context.Context, apps ...string) string {
	base := "/i18n/translations.js"
	if django.Global != nil && django.Global.Mux != nil {
		if reversed, err := django.Global.Mux.ReverseContext(ctx, "translations.js"); err == nil && reversed != "" {
			base = reversed
		}
	}

	cleaned := make([]string, 0, len(apps))
	for _, a := range apps {
		if a = strings.TrimSpace(a); a != "" {
			cleaned = append(cleaned, a)
		}
	}
	if len(cleaned) == 0 && ctx != nil {
		if app, ok := djangoapps.AppFromContext(ctx); ok && app != nil {
			if name := strings.TrimSpace(app.Name()); name != "" {
				cleaned = append(cleaned, name)
			}
		}
	}
	if len(cleaned) == 0 {
		return base
	}

	if ctx == nil {
		ctx = context.Background()
	}
	signed, err := catalogSigner().Sign(ctx, []byte(strings.Join(cleaned, ",")))
	if err != nil {
		return base
	}
	return base + "?apps=" + url.QueryEscape(signed)
}

func requestedCatalogApps(req *http.Request) ([]string, error) {
	token := req.URL.Query().Get("apps")
	if token == "" {
		return nil, nil
	}
	unsigned, err := catalogSigner().Unsign(req.Context(), token)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(string(unsigned), ",")
	apps := make([]string, 0, len(parts))
	for _, p := range parts {
		if name := strings.TrimSpace(p); name != "" {
			apps = append(apps, name)
		}
	}
	return apps, nil
}

func mergeLocaleCatalog(
	dst map[trans.Untranslated][]trans.Translation,
	src map[trans.Locale]map[trans.Untranslated][]trans.Translation,
	checks []string,
) {
	if len(src) == 0 {
		return
	}
	// Apply from least-specific to most-specific locale so regional entries override base ones.
	for i := len(checks) - 1; i >= 0; i-- {
		for key, forms := range src[checks[i]] {
			if len(forms) == 0 {
				continue
			}
			dst[key] = forms
		}
	}
}

func translationCatalog(w http.ResponseWriter, req *http.Request) {
	requestedApps, err := requestedCatalogApps(req)
	if err != nil {
		_logger().
			With("err", err).
			Warn(req.Context(), "invalid translations catalog signature")
		http.Error(w, "invalid catalog signature", http.StatusBadRequest)
		return
	}

	var (
		locale      = trans.LocaleFromContext(req.Context())
		checks      = localeChecks(locale)
		foundChecks = make([]string, 0, len(checks))

		activeHeader          = translatorApp.translationHeader
		activeTranslations    = translatorApp.translations
		activeAppTranslations = translatorApp.appTranslations
	)
	if backend, ok := trans.DefaultBackend.(*Translator); ok && backend != nil {
		if backend.hdr != nil {
			activeHeader = backend.hdr
		}
		activeTranslations = backend.translations
		activeAppTranslations = backend.appTranslations
	}

	// Loop over all locale checks to find the first matching translation header.
	// If no translation header is found, we use the default plural rule (n != 1).
	for _, check := range checks {
		if _, ok := activeHeader.hdr.Locales.Get(check); !ok {
			continue
		}
		foundChecks = append(foundChecks, check)
	}

	if len(foundChecks) == 0 {
		foundChecks = []string{trans.DefaultLocale().String()}
	}

	header, ok := activeHeader.hdr.Locales.Get(foundChecks[0])
	if !ok {
		header = TranslationHeaderLocale{
			NumPluralForms:  2,
			ShortTimeFormat: trans.SHORT_TIME_FORMAT,
			LongTimeFormat:  trans.LONG_TIME_FORMAT,
		}
	}

	if strings.TrimSpace(header.PluralRule) == "" {
		header.PluralRule = "n != 1"
	}

	// Merge global translations across all locale checks (e.g. "nl" then "nl-NL"),
	// then overlay any verified ?apps=<signed> catalogs in order.
	translations := make(map[trans.Untranslated][]trans.Translation)
	mergeLocaleCatalog(translations, activeTranslations, checks)

	appCatalogs := make(map[string]map[trans.Untranslated][]trans.Translation)
	for _, appName := range requestedApps {
		if activeAppTranslations == nil {
			continue
		}
		appSrc, ok := activeAppTranslations[appName]
		if !ok {
			continue
		}
		appMerged := make(map[trans.Untranslated][]trans.Translation)
		mergeLocaleCatalog(appMerged, appSrc, checks)
		if len(appMerged) > 0 {
			appCatalogs[appName] = appMerged
			for k, v := range appMerged {
				translations[k] = v
			}
		}
	}

	var data = ctx.RequestContext(req)
	data.Set("header", header)
	data.Set("translations", translations)
	data.Set("app_translations", appCatalogs)

	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")

	var funcMap = template.FuncMap{
		"json": func(v any) string {
			b, err := json.Marshal(v)
			if err != nil {
				logger.Errorf(req.Context(),
					"failed to marshal JSON: %v",
					err,
				)
				return "null"
			}
			return string(b)
		},
	}

	var tmpl = template.New("translations")
	tmpl = tmpl.Funcs(funcMap)
	tmpl, err = tmpl.Parse(jsFile)
	if err != nil {
		except.Fail(
			http.StatusInternalServerError, err,
		)
	}

	err = tmpl.Execute(w, data)
	if err != nil {
		except.Fail(
			http.StatusInternalServerError, err,
		)
	}
}
