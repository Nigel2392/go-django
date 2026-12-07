package trans

import (
	"fmt"

	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"golang.org/x/text/language"
)

const (
	APPVAR_TRANSLATIONS_LOCALES         = "APPVAR_TRANSLATIONS_LOCALES"        // []string or []language.Tag
	APPVAR_TRANSLATIONS_ACCEPT_LANGUAGE = "APPVAR_TRANSLATION_ACCEPT_LANGUAGE" // language.Tag slice
	APPVAR_TRANSLATIONS_DEFAULT_LOCALE  = "APPVAR_TRANSLATIONS_DEFAULT_LOCALE" // language.Tag
)

func acceptLanguages() (configured []language.Tag, err error) {
	switch allowed := djangoapps.CONFIG.Get[any](APPVAR_TRANSLATIONS_ACCEPT_LANGUAGE).(type) {
	case nil:
	case []language.Tag:
		if len(allowed) > 0 {
			configured = allowed
		}
	default:
		return nil, fmt.Errorf(
			"%s must be []language.Tag, got %T",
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

func AcceptLanguages() []language.Tag {
	configured, err := acceptLanguages()
	if err != nil {
		panic(err)
	}
	return configured
}
