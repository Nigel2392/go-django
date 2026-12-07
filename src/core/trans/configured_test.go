package trans

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/biter777/countries"
)

type localeTestSettings map[string]any

func (s localeTestSettings) Get(key string) (any, bool) {
	val, ok := s[key]
	return val, ok
}

func (s localeTestSettings) Set(key string, value any) {
	s[key] = value
}

func setLocaleTestSettings(t *testing.T, settings localeTestSettings) {
	t.Helper()
	previous := djangoapps.CONFIG.ApplicationSettings
	t.Cleanup(func() { djangoapps.CONFIG.ApplicationSettings = previous })
	if settings == nil {
		djangoapps.CONFIG.ApplicationSettings = nil
		return
	}
	djangoapps.CONFIG.ApplicationSettings = settings
}

func TestConfiguredLocales(t *testing.T) {
	for _, tc := range []struct {
		name      string
		setting   any
		want      []string
		wantError string
	}{
		{name: "unset"},
		{name: "empty list", setting: []string{}},
		{name: "empty typed list", setting: []Tag(nil)},
		{name: "single string", setting: []string{"nl"}, want: []string{"nl"}},
		{name: "country codes", setting: []countries.CountryCode{countries.BE, countries.NL}, want: []string{"BE", "NL"}},
		{name: "country strings", setting: []string{"BE", "nl-BE", "fr-BE"}, want: []string{"BE", "nl-BE", "fr-BE"}},
		{name: "typed tags", setting: []Tag{Japanese, French, Und}, want: []string{"ja", "fr", "und"}},
		{name: "canonicalizes script and region", setting: []string{" zh-hant-tw ", "en_gb"}, want: []string{"zh-TW", "en-GB"}},
		{name: "duplicates keep first position", setting: []string{"fr", "EN-us", "fr", "en-US", "nl"}, want: []string{"fr", "en-US", "nl"}},
		{name: "typed duplicates", setting: []Tag{Dutch, English, Dutch}, want: []string{"nl", "en"}},
		{name: "wrong setting type", setting: "en", wantError: "must be []string, []trans.Tag, or []countries.CountryCode"},
		{name: "mixed slice type", setting: []any{"en", French}, wantError: "must be []string, []trans.Tag, or []countries.CountryCode"},
		{name: "invalid tag after valid one", setting: []string{"en", "??"}, wantError: "invalid locale \"??\""},
		{name: "empty tag", setting: []string{""}, wantError: "invalid locale \"\""},
		{name: "blank tag retains original spelling in error", setting: []string{" "}, wantError: "invalid locale \" \""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setLocaleTestSettings(t, localeTestSettings{APPVAR_TRANSLATIONS_LOCALES: tc.setting})
			got, err := ConfiguredLocales()
			if tc.wantError != "" {
				if len(got) != 0 || err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("ConfiguredLocales() = %v, %v, want no tags and error %q", got, err, tc.wantError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, tag := range got {
				names = append(names, tag.String())
			}
			if !slices.Equal(names, tc.want) {
				t.Errorf("ConfiguredLocales() = %v, want %v", names, tc.want)
			}
		})
	}
}

func TestConfiguredLocalesReadCurrentSettings(t *testing.T) {
	setLocaleTestSettings(t, nil)
	got, err := ConfiguredLocales()
	if err != nil || len(got) != 0 {
		t.Fatalf("before settings bind: got %v, %v, want empty locales", got, err)
	}

	settings := localeTestSettings{}
	setLocaleTestSettings(t, settings)
	input := []Tag{French, Japanese}
	settings.Set(APPVAR_TRANSLATIONS_LOCALES, input)
	got, err = ConfiguredLocales()
	if err != nil || !slices.Equal(got, input) {
		t.Fatalf("after binding: got %v, %v, want %v", got, err, input)
	}
	got[0] = German
	got, err = ConfiguredLocales()
	if err != nil || !slices.Equal(got, []Tag{French, Japanese}) {
		t.Fatalf("mutating result changed settings: got %v, %v", got, err)
	}
	settings.Set(APPVAR_TRANSLATIONS_LOCALES, []string{"nl"})
	got, err = ConfiguredLocales()
	if err != nil || !slices.Equal(got, []Tag{Dutch}) {
		t.Errorf("after settings change: got %v, %v, want Dutch", got, err)
	}
	delete(settings, APPVAR_TRANSLATIONS_LOCALES)
	got, err = ConfiguredLocales()
	if err != nil || len(got) != 0 {
		t.Errorf("after setting removal: got %v, %v, want empty locales", got, err)
	}
}

func TestMatcherLocalePreferences(t *testing.T) {
	for _, tc := range []struct {
		name                string
		configured, allowed any
		defaultLocale       any
		preferred           string
		want                string
		wantConfigured      string
		matches             bool
		wantError           string
	}{
		{name: "English fallback", preferred: "en", want: "en", matches: true},
		{name: "configured default fallback", defaultLocale: French, want: "fr"},
		{name: "configured order", configured: []string{"ja", "fr"}, want: "ja"},
		{name: "accepted order overrides configured", configured: []string{"ja"}, allowed: []Tag{Dutch, French}, want: "nl"},
		{name: "matching result", configured: []string{"ja", "fr"}, preferred: "fr", want: "fr", matches: true},
		{name: "first supported preference", configured: []string{"ja", "fr"}, preferred: "de,fr;q=0.9,ja;q=0.7", want: "fr", matches: true},
		{name: "unsupported preference has no confidence", configured: []string{"ja", "fr"}, preferred: "de"},
		{name: "explicit override excludes translation locales", configured: []string{"ja"}, allowed: []Tag{French}, preferred: "ja", want: "fr"},
		{name: "empty override uses configured", configured: []string{"nl"}, allowed: []Tag{}, preferred: "nl", want: "nl", matches: true},
		{name: "accepted regional locale", allowed: []Tag{MustParseTag("pt-PT")}, preferred: "pt-PT", want: "pt-PT", matches: true},
		{name: "belgium country match preserves lang", configured: []countries.CountryCode{countries.NL, countries.BE}, preferred: "nl-BE", want: "nl-BE", wantConfigured: "BE", matches: true},
		{name: "belgium nl-BE keeps nl for UI and resolves to BE", configured: []Tag{Dutch, English, CountryBelgium, French, German}, preferred: "nl-BE", want: "nl-BE", wantConfigured: "BE", matches: true},
		{name: "belgium fr-BE keeps fr for UI and resolves to BE", configured: []Tag{Dutch, English, CountryBelgium, French, German}, preferred: "fr-BE", want: "fr-BE", wantConfigured: "BE", matches: true},
		{name: "belgium lowercase be resolves to BE", configured: []Tag{Dutch, English, CountryBelgium, French, German}, preferred: "be", want: "BE", wantConfigured: "BE", matches: true},
		{name: "netherlands nl-NL resolves to nl", configured: []Tag{Dutch, English, CountryBelgium, French, German}, preferred: "nl-NL", want: "nl", wantConfigured: "nl", matches: true},
		{name: "france fr-FR resolves to fr", configured: []Tag{Dutch, English, CountryBelgium, French, German}, preferred: "fr-FR", want: "fr", wantConfigured: "fr", matches: true},
		{name: "belgium exact regional match", configured: []string{"nl-NL", "nl-BE", "fr-BE"}, preferred: "nl-BE", want: "nl-BE", wantConfigured: "nl-BE", matches: true},
		{name: "malformed locale setting", configured: []string{"??"}, wantError: "invalid locale"},
		{name: "malformed accepted language setting", allowed: []string{"nl"}, wantError: "must be []trans.Tag"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setLocaleTestSettings(t, localeTestSettings{
				APPVAR_TRANSLATIONS_LOCALES:         tc.configured,
				APPVAR_TRANSLATIONS_ACCEPT_LANGUAGE: tc.allowed,
				APPVAR_TRANSLATIONS_DEFAULT_LOCALE:  tc.defaultLocale,
			})
			matcher, err := Matcher()
			if tc.wantError != "" {
				if matcher != nil || err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("Matcher() = %v, %v, want nil matcher and error %q", matcher, err, tc.wantError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}

			preferred, err := ParseAcceptLanguage(tc.preferred)
			if err != nil {
				t.Fatal(err)
			}
			tag, idx, matched := matcher.Match(preferred...)
			if (tc.want != "" && tag.String() != tc.want) || matched != tc.matches {
				t.Errorf("Match(%q) = %s (matched=%t), want %s, matched=%t", tc.preferred, tag, matched, tc.want, tc.matches)
			}
			if tc.wantConfigured != "" {
				if got := matcher.Supported(idx).String(); got != tc.wantConfigured {
					t.Errorf("Supported(%d) = %s, want %s", idx, got, tc.wantConfigured)
				}
				if got := ResolveConfiguredLocale(tag).String(); got != tc.wantConfigured {
					t.Errorf("ResolveConfiguredLocale(%s) = %s, want %s", tag, got, tc.wantConfigured)
				}
			}
		})
	}
}

func TestMatcherFollowsSettingChanges(t *testing.T) {
	settings := localeTestSettings{}
	setLocaleTestSettings(t, settings)
	first := checkMatcherDefault(t, English)
	if same := checkMatcherDefault(t, English); same != first {
		t.Error("unchanged settings built another matcher")
	}
	settings.Set(APPVAR_TRANSLATIONS_LOCALES, []string{"fr", "nl"})
	french := checkMatcherDefault(t, French)
	if french == first {
		t.Error("updated settings reused the previous matcher")
	}
	settings.Set(APPVAR_TRANSLATIONS_LOCALES, []string{"invalid!"})
	if m, err := Matcher(); err == nil || m != nil {
		t.Fatalf("Matcher() = %v, %v, want a configuration error", m, err)
	}
	settings.Set(APPVAR_TRANSLATIONS_LOCALES, []string{"fr"})
	allowed := []Tag{Japanese}
	settings.Set(APPVAR_TRANSLATIONS_ACCEPT_LANGUAGE, allowed)
	checkMatcherDefault(t, Japanese)
	allowed[0] = German
	checkMatcherDefault(t, German)
	delete(settings, APPVAR_TRANSLATIONS_ACCEPT_LANGUAGE)
	checkMatcherDefault(t, French)
}

func TestMatcherConcurrentReuse(t *testing.T) {
	setLocaleTestSettings(t, localeTestSettings{
		APPVAR_TRANSLATIONS_LOCALES: []string{"nl", "ja", "fr"},
	})
	start := make(chan struct{})
	var workers sync.WaitGroup
	results := make(chan *TagMatcher, 20)
	for range cap(results) {
		workers.Go(func() {
			<-start
			results <- checkMatcherDefault(t, Dutch)
		})
	}
	close(start)
	workers.Wait()
	close(results)
	want := checkMatcherDefault(t, Dutch)
	for got := range results {
		if got != want {
			t.Error("concurrent callers received different matchers for the same configuration")
		}
	}
}

func checkMatcherDefault(t *testing.T, want Tag) *TagMatcher {
	t.Helper()
	matcher, err := Matcher()
	if err != nil {
		t.Error(err)
		return nil
	}
	if tag, _, _ := matcher.Match(); tag != want {
		t.Errorf("matcher default = %s, want %s", tag, want)
	}
	return matcher
}
