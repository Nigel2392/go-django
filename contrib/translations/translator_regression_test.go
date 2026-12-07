package translations

import (
	"fmt"
	"sync"
	"testing"

	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
)

func TestTranslatorFallsBackForPartialRegionalCatalogs(t *testing.T) {
	const message = "Open"
	ctx := trans.ContextWithLocale(t.Context(), trans.MustParseTag("nl-BE"))
	for _, tc := range []struct {
		name     string
		regional []string
		base     string
		want     string
	}{
		{name: "regional translation takes precedence", regional: []string{"Openen"}, base: "Openmaken", want: "Openen"},
		{name: "missing regional key uses base language", base: "Openmaken", want: "Openmaken"},
		{name: "blank regional entry uses base language", regional: []string{""}, base: "Openmaken", want: "Openmaken"},
		{name: "missing base key uses region", want: "Open region"},
		{name: "blank base entry uses region", want: "Open region"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			translations := map[string]map[string][]string{
				"nl-BE": {"Close": {"Sluiten"}},
				"nl":    {"Open": {tc.base}},
				"BE":    {"Open": {"Open region"}},
			}
			if tc.regional != nil {
				translations["nl-BE"][message] = tc.regional
			}
			if tc.name == "missing base key uses region" {
				delete(translations["nl"], message)
			}
			translator := NewTranslator(nil, translations, nil)
			if got := translator.Translate(ctx, message); got != tc.want {
				t.Errorf("Translate(%q) = %q, want %q", message, got, tc.want)
			}
		})
	}
}

func TestTranslatorAppCatalogLookup(t *testing.T) {
	setTestTranslationsApp(t, nil)
	ctx := trans.ContextWithLocale(t.Context(), trans.MustParseTag("nl-BE"))
	global := map[string]map[string][]string{"nl": {"Hello": {"Hallo"}}}
	appTranslations := map[string]map[string]map[string][]string{
		"shop": {
			"nl-BE": {"Local only": {"Enkel hier"}},
			"nl":    {"Hello": {"Welkom"}},
		},
	}
	translator := NewTranslator(nil, global, appTranslations)
	t.Run("standalone translator without app context", func(t *testing.T) {
		if got := translator.Translate(ctx, "Hello"); got != "Hallo" {
			t.Errorf("Translate = %q, want Hallo", got)
		}
	})
	t.Run("app regional catalog misses key", func(t *testing.T) {
		ctx := djangoapps.ContextWithApp(ctx, apps.NewAppConfig("shop"))
		if got := translator.Translate(ctx, "Hello"); got != "Welkom" {
			t.Errorf("Translate = %q, want Welkom", got)
		}
	})
	t.Run("framework app used when context has no app", func(t *testing.T) {
		setTestTranslationsApp(t, &TranslationsAppConfig{AppConfig: apps.NewAppConfig("shop")})
		if got := translator.Translate(ctx, "Hello"); got != "Welkom" {
			t.Errorf("Translate = %q, want Welkom", got)
		}
	})
}

func TestTranslatorPluralRegionalFallback(t *testing.T) {
	const singular, plural = "item", "items"
	key := getHashForPluralTexts(singular, plural)
	regional := TranslationHeaderLocale{NumPluralForms: 2, PluralRule: "n > 1"}
	base := TranslationHeaderLocale{NumPluralForms: 2, PluralRule: "n != 1"}
	ctx := trans.ContextWithLocale(t.Context(), trans.MustParseTag("fr-CA"))
	for _, tc := range []struct {
		name           string
		exact, base    []string
		regionalHeader TranslationHeaderLocale
		count          int
		want           string
	}{
		{"exact rule and form", []string{"objet", "objets"}, []string{"article", "articles"}, regional, 0, "objet"},
		{"base rule after missing regional message", nil, []string{"article", "articles"}, regional, 0, "articles"},
		{"base rule after empty regional form", []string{"", "objets"}, []string{"article", "articles"}, regional, 0, "articles"},
		{"base rule after truncated regional forms", []string{"objet"}, []string{"article", "articles"}, regional, 2, "articles"},
		{"base rule after empty regional list", []string{}, []string{"article", "articles"}, regional, 1, "article"},
		{"base rule after invalid regional rule", []string{"objet", "objets"}, []string{"article", "articles"}, TranslationHeaderLocale{PluralRule: "n <"}, 2, "articles"},
		{"source selected by regional rule", nil, nil, regional, 0, singular},
		{"source selected by base when regional header is absent", []string{"objet", "objets"}, nil, TranslationHeaderLocale{}, 0, plural},
		{"blank forms fall back to source", []string{"objet", ""}, []string{"article", ""}, regional, 4, plural},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := map[string]TranslationHeaderLocale{"fr": base}
			if tc.regionalHeader.PluralRule != "" {
				headers["fr-CA"] = tc.regionalHeader
			}
			translations := map[string]map[string][]string{
				"fr-CA": {"Other": {"Autre"}},
				"fr":    {"Other": {"Autre"}},
			}
			if tc.exact != nil {
				translations["fr-CA"][key] = tc.exact
			}
			if tc.base != nil {
				translations["fr"][key] = tc.base
			}
			translator := NewTranslator(testHeader(headers), translations, nil)
			if got := translator.Pluralize(ctx, singular, plural, tc.count); got != tc.want {
				t.Errorf("Pluralize(%d) = %q, want %q", tc.count, got, tc.want)
			}
		})
	}
}

func TestPluralizeWithoutCatalogHeader(t *testing.T) {
	translators := map[string]*Translator{
		"zero value":       {},
		"nil header":       NewTranslator(nil, nil, nil),
		"nil locale map":   NewTranslator(&FileTranslationsHeader{}, nil, nil),
		"empty locale map": NewTranslator(testHeader(nil), nil, nil),
		"locale with no plural rule": NewTranslator(testHeader(map[string]TranslationHeaderLocale{
			"en": {NumPluralForms: 2},
		}), nil, nil),
	}
	ctx := trans.ContextWithLocale(t.Context(), trans.English)
	for name, translator := range translators {
		t.Run(name, func(t *testing.T) {
			for _, tc := range []struct {
				count int
				want  string
			}{
				{-1, "files"},
				{0, "files"},
				{1, "file"},
				{2, "files"},
			} {
				t.Run(fmt.Sprint(tc.count), func(t *testing.T) {
					if got := translator.Pluralize(ctx, "file", "files", tc.count); got != tc.want {
						t.Errorf("Pluralize(%d) = %q, want %q", tc.count, got, tc.want)
					}
				})
			}
		})
	}
}

func TestMalformedPluralRuleDoesNotAffectOtherLocales(t *testing.T) {
	header := testHeader(map[string]TranslationHeaderLocale{
		"nl": {NumPluralForms: 2, PluralRule: "n != 1"},
		"de": {NumPluralForms: 2, PluralRule: "n <"},
	})
	translator := NewTranslator(header, map[string]map[string][]string{
		"nl": {getHashForPluralTexts("file", "files"): {"bestand", "bestanden"}},
	}, nil)
	for _, tc := range []struct {
		locale trans.Tag
		want   string
	}{
		{trans.Dutch, "bestanden"},
		{trans.German, "file"},
		{trans.Dutch, "bestanden"},
	} {
		ctx := trans.ContextWithLocale(t.Context(), tc.locale)
		if got := translator.Pluralize(ctx, "file", "files", 2); got != tc.want {
			t.Errorf("Pluralize(%s) = %q, want %q", tc.locale, got, tc.want)
		}
	}
}

func TestTranslatorPluralizeConcurrentInitialLookup(t *testing.T) {
	header := testHeader(map[string]TranslationHeaderLocale{
		"nl": {NumPluralForms: 2, PluralRule: "n != 1"},
		"fr": {NumPluralForms: 2, PluralRule: "n > 1"},
	})
	key := getHashForPluralTexts("file", "files")
	translator := NewTranslator(header, map[string]map[string][]string{
		"nl": {key: {"bestand", "bestanden"}},
		"fr": {key: {"fichier", "fichiers"}},
	}, nil)
	start := make(chan struct{})
	var requests sync.WaitGroup
	for range 32 {
		requests.Go(func() {
			<-start
			for _, tc := range []struct {
				locale trans.Tag
				count  int
				want   string
			}{
				{trans.Dutch, 0, "bestanden"},
				{trans.Dutch, 1, "bestand"},
				{trans.French, 0, "fichier"},
				{trans.French, 2, "fichiers"},
			} {
				ctx := trans.ContextWithLocale(t.Context(), tc.locale)
				if got := translator.Pluralize(ctx, "file", "files", tc.count); got != tc.want {
					t.Errorf("Pluralize(%s, %d) = %q, want %q", tc.locale, tc.count, got, tc.want)
				}
			}
		})
	}
	close(start)
	requests.Wait()
}

func TestTranslateLocaleDefaultsAndMalformedEntries(t *testing.T) {
	oldBackend := trans.DefaultBackend
	t.Cleanup(func() {
		trans.DefaultBackend = oldBackend
	})
	trans.DefaultBackend = NewTranslator(testHeader(map[string]TranslationHeaderLocale{
		"en": {}, "nl": {}, "fr": {},
	}), map[string]map[string][]string{
		"en": {"Open": {"Open in English"}, "Blank": {}},
		"nl": {"Open": {"Openen"}, "Blank": {"Gevuld"}, "Close": {"Sluiten"}},
		"fr": {"Close": {"Fermer"}},
	}, nil)

	for _, tc := range []struct {
		name          string
		configured    any
		defaultLocale trans.Tag
		key, want     string
		locales       []trans.Tag
		found         bool
	}{
		{name: "default locale first", configured: []string{"nl"}, key: "Open", want: "Open in English", found: true},
		{name: "custom default locale first", configured: []string{"nl"}, defaultLocale: trans.French, key: "Close", want: "Fermer", found: true},
		{name: "configured locale strings", configured: []string{"bad_tag!", "nl", "fr"}, key: "Close", want: "Sluiten", found: true},
		{name: "configured locale tags", configured: []trans.Tag{trans.French, trans.Dutch}, key: "Close", want: "Fermer", found: true},
		{name: "explicit locales override settings", configured: []string{"nl"}, key: "Close", want: "Fermer", locales: []trans.Tag{trans.French}, found: true},
		{name: "empty forms skip to next locale", configured: []string{"nl"}, key: "Blank", want: "Gevuld", found: true},
		{name: "missing locale", configured: []string{"fr"}, key: "Unknown", want: "Unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := django.Config(map[string]any{trans.APPVAR_TRANSLATIONS_LOCALES: tc.configured})
			if tc.defaultLocale != trans.Und {
				settings.Set(trans.APPVAR_TRANSLATIONS_DEFAULT_LOCALE, tc.defaultLocale)
			}
			setTestDjango(t, settings)
			if got, found := Translate(tc.key, tc.locales...); got != tc.want || found != tc.found {
				t.Errorf("Translate(%q) = (%q, %t), want (%q, %t)", tc.key, got, found, tc.want, tc.found)
			}
		})
	}

	t.Run("country locale shares BE model locale while preserving fr and nl UI translations", func(t *testing.T) {
		settings := django.Config(map[string]any{
			trans.APPVAR_TRANSLATIONS_LOCALES: []trans.Tag{
				trans.Dutch,
				trans.English,
				trans.CountryBelgium,
				trans.French,
				trans.German,
			},
		})
		setTestDjango(t, settings)

		matcher, err := trans.Matcher()
		if err != nil {
			t.Fatal(err)
		}

		for _, tc := range []struct {
			accept   string
			wantTag  string
			wantText string
		}{
			{accept: "nl-BE", wantTag: "nl-BE", wantText: "Sluiten"},
			{accept: "fr-BE", wantTag: "fr-BE", wantText: "Fermer"},
		} {
			matched, idx, ok := matcher.MatchStrings(tc.accept)
			if !ok || matched.String() != tc.wantTag {
				t.Fatalf("MatchStrings(%q) = (%s, %t), want (%s, true)", tc.accept, matched, ok, tc.wantTag)
			}
			if got := matcher.Supported(idx); got != trans.CountryBelgium {
				t.Errorf("Supported(%d) = %s, want BE", idx, got)
			}
			if got := trans.ResolveConfiguredLocale(matched); got != trans.CountryBelgium {
				t.Errorf("ResolveConfiguredLocale(%s) = %s, want BE", matched, got)
			}
			ctx := trans.ContextWithLocale(t.Context(), matched)
			if got := trans.T(ctx, "Close"); got != tc.wantText {
				t.Errorf("trans.T(%s, Close) = %q, want %q", matched, got, tc.wantText)
			}
		}
	})

	t.Run("without a django application", func(t *testing.T) {
		setTestDjango(t, nil)
		django.Global = nil
		if got, ok := Translate("Open"); got != "Open in English" || !ok {
			t.Errorf("Translate = (%q, %t), want (Open in English, true)", got, ok)
		}
	})

	t.Run("without catalog header", func(t *testing.T) {
		trans.DefaultBackend = NewTranslator(nil, nil, nil)
		if got, ok := Translate("Open", trans.English); got != "Open" || ok {
			t.Errorf("Translate = (%q, %t), want (Open, false)", got, ok)
		}
	})
}
