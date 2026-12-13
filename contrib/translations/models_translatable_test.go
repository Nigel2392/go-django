package translations

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/queries/src/drivers"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-telepath/telepath"
	"github.com/biter777/countries"
)

type unitTranslatableModel struct {
	TranslatableMixin[*unitTranslatableModel]
	ID    uint64
	Title string
}

func (m *unitTranslatableModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		fattrs.Field(m, "ID", &m.ID, func() fattrs.PtrFieldConfig[*unitTranslatableModel, uint64] {
			return fattrs.PtrFieldConfig[*unitTranslatableModel, uint64]{
				Primary:  true,
				ReadOnly: true,
			}
		}),
		fattrs.Field(m, "Title", &m.Title, func() fattrs.PtrFieldConfig[*unitTranslatableModel, string] {
			return fattrs.PtrFieldConfig[*unitTranslatableModel, string]{}
		}),
	)
}

func TestTagFromRequest(t *testing.T) {
	setTestDjango(t, django.Config(map[string]any{
		trans.APPVAR_TRANSLATIONS_ENABLED:        true,
		trans.APPVAR_TRANSLATIONS_LOCALES:        []trans.Tag{trans.English, trans.Dutch, trans.CountryBelgium, trans.German},
		trans.APPVAR_TRANSLATIONS_DEFAULT_LOCALE: trans.German,
	}))

	for _, tc := range []struct {
		name    string
		query   string
		ctxTag  *trans.Tag
		wantTag string
	}{
		{name: "exact configured query param", query: "?__loc=nl", wantTag: "nl"},
		{name: "regional query resolves to configured country locale", query: "?__loc=nl-BE", wantTag: "BE"},
		{name: "unmatched well-formed query stays explicit", query: "?__loc=ja", wantTag: "ja"},
		{name: "malformed query falls back to context locale", query: "?__loc=bad!!!", ctxTag: &trans.Dutch, wantTag: "nl"},
		{name: "missing query uses context locale", query: "", ctxTag: &trans.English, wantTag: "en"},
		{name: "undetermined query falls back to context locale", query: "?__loc=und", ctxTag: &trans.Dutch, wantTag: "nl"},
		{name: "undetermined context falls back to configured default", query: "", ctxTag: &trans.Und, wantTag: "de"},
		{name: "missing query and context uses configured default", query: "", wantTag: "de"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.ctxTag != nil {
				ctx = trans.ContextWithLocale(ctx, *tc.ctxTag)
			}
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/items/"+tc.query, nil)
			got, err := TagFromRequest(LOCALE_PARAM, req)
			if err != nil {
				t.Fatalf("TagFromRequest error: %v", err)
			}
			if got.String() != tc.wantTag {
				t.Errorf("TagFromRequest(%q) = %q, want %q", tc.query, got.String(), tc.wantTag)
			}
		})
	}
}

func TestTranslatableMixinLocaleFromRequest(t *testing.T) {
	t.Run("returns empty false when translations disabled", func(t *testing.T) {
		setTestDjango(t, django.Config(map[string]any{
			trans.APPVAR_TRANSLATIONS_ENABLED: false,
		}))
		m := &unitTranslatableModel{
			TranslatableMixin: TranslatableMixin[*unitTranslatableModel]{
				Locale: &Locale{LanguageTag: trans.Dutch},
			},
		}
		req := httptest.NewRequest(http.MethodGet, "/items/?__loc=fr", nil)
		if got, ok := m.LocaleFromRequest(req); ok || got != "" {
			t.Errorf("LocaleFromRequest when disabled = (%q, %t), want (\"\", false)", got, ok)
		}
	})

	t.Run("prefers query param over model locale and falls back cleanly", func(t *testing.T) {
		setTestDjango(t, django.Config(map[string]any{
			trans.APPVAR_TRANSLATIONS_ENABLED: true,
		}))
		m := &unitTranslatableModel{
			TranslatableMixin: TranslatableMixin[*unitTranslatableModel]{
				Locale: &Locale{LanguageTag: trans.Dutch},
			},
		}

		reqWithQuery := httptest.NewRequest(http.MethodGet, "/items/?__loc=de", nil)
		if got, ok := m.LocaleFromRequest(reqWithQuery); !ok || got != "de" {
			t.Errorf("LocaleFromRequest(query=de) = (%q, %t), want (\"de\", true)", got, ok)
		}

		reqNoQuery := httptest.NewRequest(http.MethodGet, "/items/", nil)
		if got, ok := m.LocaleFromRequest(reqNoQuery); !ok || got != "nl" {
			t.Errorf("LocaleFromRequest(no query, model=nl) = (%q, %t), want (\"nl\", true)", got, ok)
		}

		empty := &unitTranslatableModel{}
		if got, ok := empty.LocaleFromRequest(reqNoQuery); ok || got != "" {
			t.Errorf("LocaleFromRequest(no query, nil locale) = (%q, %t), want (\"\", false)", got, ok)
		}

		und := &unitTranslatableModel{
			TranslatableMixin: TranslatableMixin[*unitTranslatableModel]{
				Locale: &Locale{LanguageTag: trans.Und},
			},
		}
		if got, ok := und.LocaleFromRequest(reqNoQuery); ok || got != "" {
			t.Errorf("LocaleFromRequest(no query, und locale) = (%q, %t), want (\"\", false)", got, ok)
		}
	})
}

func TestTranslatableMixinBeforeCreate(t *testing.T) {
	t.Run("no-op when translations disabled", func(t *testing.T) {
		setTestDjango(t, django.Config(map[string]any{
			trans.APPVAR_TRANSLATIONS_ENABLED: false,
			trans.APPVAR_TRANSLATIONS_LOCALES: []trans.Tag{trans.Dutch},
		}))
		m := &unitTranslatableModel{}
		if err := m.BeforeCreate(trans.ContextWithLocale(t.Context(), trans.Dutch)); err != nil {
			t.Fatalf("BeforeCreate error: %v", err)
		}
		if !attrs.IsZero(m.TranslationKey) {
			t.Errorf("TranslationKey = %v, want zero when disabled", m.TranslationKey)
		}
		if m.Locale != nil {
			t.Errorf("Locale = %v, want nil when disabled", m.Locale)
		}
	})

	t.Run("populates TranslationKey and resolves Locale when enabled", func(t *testing.T) {
		setTestDjango(t, django.Config(map[string]any{
			trans.APPVAR_TRANSLATIONS_ENABLED:        true,
			trans.APPVAR_TRANSLATIONS_LOCALES:        []trans.Tag{trans.CountryBelgium, trans.Dutch},
			trans.APPVAR_TRANSLATIONS_DEFAULT_LOCALE: trans.Dutch,
		}))

		// Context locale nl-BE resolves to configured BE locale.
		m := &unitTranslatableModel{}
		ctx := trans.ContextWithLocale(t.Context(), trans.NewTag("nl", countries.BE))
		if err := m.BeforeCreate(ctx); err != nil {
			t.Fatalf("BeforeCreate error: %v", err)
		}
		if attrs.IsZero(m.TranslationKey) {
			t.Error("expected non-zero TranslationKey")
		}
		if m.Locale == nil || m.Locale.LanguageTag != trans.CountryBelgium {
			t.Errorf("Locale = %v, want BE", m.Locale)
		}

		// Undetermined context falls back to configured DefaultLocale.
		mDefault := &unitTranslatableModel{}
		if err := mDefault.BeforeCreate(trans.ContextWithLocale(t.Context(), trans.Und)); err != nil {
			t.Fatalf("BeforeCreate(Und) error: %v", err)
		}
		if mDefault.Locale == nil || mDefault.Locale.LanguageTag != trans.Dutch {
			t.Errorf("Locale(Und) = %v, want nl", mDefault.Locale)
		}

		// Explicit TranslationKey and Locale are preserved.
		explicitKey := drivers.NewULID()
		explicitLocale := &Locale{LanguageTag: trans.French}
		mExplicit := &unitTranslatableModel{
			TranslatableMixin: TranslatableMixin[*unitTranslatableModel]{
				TranslationKey: explicitKey,
				Locale:         explicitLocale,
			},
		}
		if err := mExplicit.BeforeCreate(ctx); err != nil {
			t.Fatalf("BeforeCreate(explicit) error: %v", err)
		}
		if mExplicit.TranslationKey != explicitKey {
			t.Errorf("TranslationKey overwritten: got %v, want %v", mExplicit.TranslationKey, explicitKey)
		}
		if mExplicit.Locale != explicitLocale || mExplicit.Locale.LanguageTag != trans.French {
			t.Errorf("Locale overwritten: got %v, want fr", mExplicit.Locale)
		}
	})
}

func TestFlagForLocaleAndLanguageChoices(t *testing.T) {
	nlBE := trans.NewTag("nl", countries.BE)
	iconBE := FlagForLocale(nlBE)
	if iconBE.Key() != "be" || iconBE.Locale() != nlBE || !strings.Contains(string(iconBE.HTML()), "<svg") {
		t.Errorf("FlagForLocale(nl-BE) = key=%q locale=%s html_len=%d", iconBE.Key(), iconBE.Locale(), len(iconBE.HTML()))
	}

	iconEN := FlagForLocale(trans.English)
	if iconEN.Key() != "gb" || !strings.Contains(string(iconEN.HTML()), "<svg") {
		t.Errorf("FlagForLocale(en) = key=%q html_len=%d, want gb SVG", iconEN.Key(), len(iconEN.HTML()))
	}

	iconGeneric := FlagForLocale(trans.Und)
	if iconGeneric.Key() != "_generic" || !strings.Contains(string(iconGeneric.HTML()), "<svg") {
		t.Errorf("FlagForLocale(und) = key=%q html_len=%d, want _generic SVG", iconGeneric.Key(), len(iconGeneric.HTML()))
	}

	choices := LanguageChoices(t.Context(), []trans.Tag{trans.English, nlBE, trans.CountryBelgium}, "nl-BE")
	if len(choices) != 3 {
		t.Fatalf("LanguageChoices len = %d, want 3", len(choices))
	}
	if choices[0].Selected || choices[0].Value != "gb" {
		t.Errorf("choice[0] (en) = %+v", choices[0])
	}
	if !choices[1].Selected || choices[1].Locale != nlBE || !strings.Contains(choices[1].Label, "Belgium") {
		t.Errorf("choice[1] (nl-BE) = %+v", choices[1])
	}
	if choices[2].Selected || choices[2].Locale != trans.CountryBelgium || choices[2].Label == "" {
		t.Errorf("choice[2] (BE) = %+v", choices[2])
	}
}

func TestTranslatableAdminHeaderComponentRender(t *testing.T) {
	nlBE := trans.NewTag("nl", countries.BE)
	deDE := trans.FromCountry(countries.DE)
	setTestDjango(t, django.Config(map[string]any{
		trans.APPVAR_TRANSLATIONS_ENABLED:        true,
		trans.APPVAR_TRANSLATIONS_LOCALES:        []trans.Tag{nlBE, deDE},
		trans.APPVAR_TRANSLATIONS_DEFAULT_LOCALE: nlBE,
	}))

	req := httptest.NewRequest(http.MethodGet, "/admin/apps/shop/category/?search=phone&__loc=DE", nil)
	comp := TranslatableAdminHeaderComponent{
		QueryParam: LOCALE_PARAM,
		Request:    req,
	}

	var buf bytes.Buffer
	if err := comp.Render(req.Context(), &buf); err != nil {
		t.Fatalf("TranslatableAdminHeaderComponent.Render error: %v", err)
	}
	html := buf.String()

	if !strings.Contains(html, `data-locale="DE"`) {
		t.Errorf("expected data-locale=\"DE\" in rendered selector:\n%s", html)
	}
	if !strings.Contains(html, `__loc=nl-BE`) || !strings.Contains(html, `__loc=DE`) {
		t.Errorf("expected locale links for nl-BE and DE:\n%s", html)
	}
	if !strings.Contains(html, `search=phone`) {
		t.Errorf("expected existing query parameter search=phone preserved:\n%s", html)
	}
	if !strings.Contains(html, `translatable-mixin--locale-selector--selected`) {
		t.Errorf("expected active locale marked selected:\n%s", html)
	}
}

func TestTranslatableMenuFilterAdapter(t *testing.T) {
	f := &TranslatableMenuFilter{
		QueryParam: LOCALE_PARAM,
		Label:      "Locale",
		Selected:   "nl",
		Options: []map[string]string{
			{"value": "nl", "label": "nl", "icon": "<svg/>"},
			{"value": "de", "label": "de", "icon": "<svg/>"},
		},
	}

	packed, err := telepath.PackJSON(t.Context(), telepath.NewContext(), f)
	if err != nil {
		t.Fatalf("telepath.PackJSON error: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(packed), &payload); err != nil {
		t.Fatalf("unmarshal telepath JSON: %v", err)
	}
	if payload["_type"] != "django.translations.MenuLocaleFilter" {
		t.Errorf("telepath _type = %v, want django.translations.MenuLocaleFilter", payload["_type"])
	}
	args, ok := payload["_args"].([]any)
	if !ok || len(args) != 4 || args[0] != LOCALE_PARAM || args[1] != "nl" {
		t.Errorf("telepath _args = %#v, want [__loc nl options meta]", payload["_args"])
	}
}
