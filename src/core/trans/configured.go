package trans

import (
	"fmt"
	"slices"
	"sync"

	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/biter777/countries"
)

var matcherCache struct {
	sync.Mutex
	locales []Tag
	matcher *TagMatcher
}

func Matcher() (*TagMatcher, error) {
	configured, err := ConfiguredLocales()
	if err != nil {
		return nil, err
	}

	accept, err := AcceptLanguagesErr()
	if err != nil {
		return nil, err
	}
	if len(accept) > 0 {
		configured = accept
	}
	if len(configured) == 0 {
		configured = []Tag{DefaultLocale()}
	}

	matcherCache.Lock()
	defer matcherCache.Unlock()
	if matcherCache.matcher == nil || !slices.Equal(matcherCache.locales, configured) {
		matcherCache.locales = slices.Clone(configured)
		matcherCache.matcher = NewMatcher(matcherCache.locales)
	}

	return matcherCache.matcher, nil
}

func ConfiguredLocales() ([]Tag, error) {
	var localeList []Tag
	switch locales := djangoapps.CONFIG.Get[any](APPVAR_TRANSLATIONS_LOCALES).(type) {
	case nil:
		return nil, nil
	case []string:
		localeList = make([]Tag, 0, len(locales))
		for _, locale := range locales {
			tag, err := ParseTag(locale)
			if err != nil {
				return nil, err
			}
			localeList = append(localeList, tag)
		}
	case []Tag:
		localeList = locales
	case []countries.CountryCode:
		localeList = make([]Tag, 0, len(locales))
		for _, c := range locales {
			if !c.IsValid() {
				return nil, fmt.Errorf("invalid country code %d", c)
			}
			localeList = append(localeList, FromCountry(c))
		}
	default:
		return nil, fmt.Errorf("%s must be []string, []trans.Tag, or []countries.CountryCode, got %T", APPVAR_TRANSLATIONS_LOCALES, locales)
	}

	seen := make(map[Tag]struct{}, len(localeList))
	unique := make([]Tag, 0, len(localeList))
	for _, locale := range localeList {
		if _, exists := seen[locale]; !exists {
			unique = append(unique, locale)
			seen[locale] = struct{}{}
		}
	}
	return unique, nil
}

// ResolveConfiguredLocale maps a request tag (e.g. "fr-BE" or "nl-BE") to its
// canonical configured locale (e.g. "BE") for database storage and filtering,
// leaving unmatched tags unchanged.
func ResolveConfiguredLocale(tag Tag) Tag {
	matcher, err := Matcher()
	if err != nil {
		return tag
	}
	if _, idx, ok := matcher.Match(tag); ok {
		return matcher.Supported(idx)
	}
	return tag
}
