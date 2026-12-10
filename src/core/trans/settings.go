package trans

import (
	"context"
	"fmt"
	"net/http"

	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/biter777/countries"
)

const (
	APPVAR_TRANSLATIONS_ENABLED         = "APPVAR_TRANSLATIONS_ENABLED"        // bool | func(context.Context) bool
	APPVAR_TRANSLATIONS_LOCALES         = "APPVAR_TRANSLATIONS_LOCALES"        // []string, []trans.Tag, or []countries.CountryCode
	APPVAR_TRANSLATIONS_ACCEPT_LANGUAGE = "APPVAR_TRANSLATION_ACCEPT_LANGUAGE" // []trans.Tag or []countries.CountryCode
	APPVAR_TRANSLATIONS_DEFAULT_LOCALE  = "APPVAR_TRANSLATIONS_DEFAULT_LOCALE" // string, trans.Tag, or countries.CountryCode
)

func Enabled(ctx context.Context) bool {
	switch allowed := djangoapps.CONFIG.Get[any](APPVAR_TRANSLATIONS_ENABLED).(type) {
	case bool:
		return allowed
	case func(context.Context) bool:
		return allowed(ctx)
	default:
		except.Fail(
			http.StatusInternalServerError,
			"translations backend is misconfigured for setting `APPVAR_TRANSLATIONS_ENABLED`",
		)
	}
	return false
}

func acceptLanguages() (configured []Tag, err error) {
	switch allowed := djangoapps.CONFIG.Get[any](APPVAR_TRANSLATIONS_ACCEPT_LANGUAGE).(type) {
	case nil:
	case []Tag:
		if len(allowed) > 0 {
			configured = allowed
		}
	case []countries.CountryCode:
		if len(allowed) > 0 {
			configured = make([]Tag, 0, len(allowed))
			for _, c := range allowed {
				configured = append(configured, FromCountry(c))
			}
		}
	default:
		return nil, fmt.Errorf(
			"%s must be []trans.Tag or []countries.CountryCode, got %T",
			APPVAR_TRANSLATIONS_ACCEPT_LANGUAGE, allowed,
		)
	}

	if len(configured) == 0 {
		configured, err = ConfiguredLocales()
		if err != nil {
			return nil, fmt.Errorf("failed to retrieve configured locales: %w", err)
		}
	}

	return configured, nil
}

func AcceptLanguages() []Tag {
	configured, err := acceptLanguages()
	if err != nil {
		panic(err)
	}
	return configured
}
