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

func AcceptLanguages() (configured []language.Tag) {
	switch allowed := djangoapps.CONFIG.Get[any](APPVAR_TRANSLATIONS_ACCEPT_LANGUAGE).(type) {
	case nil:
	case []language.Tag:
		if len(allowed) > 0 {
			configured = allowed
		}
	default:
		panic(fmt.Errorf(
			"%s must be []language.Tag, got %T",
			APPVAR_TRANSLATIONS_ACCEPT_LANGUAGE, allowed,
		))
	}

	if len(configured) == 0 {
		var err error
		configured, err = ConfiguredLocales()
		if err != nil {
			panic(fmt.Errorf("failed to retrieve configured locales: %w", err))
		}
	}

	return configured
}
