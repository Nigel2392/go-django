package translations

import (
	"context"
	"html/template"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/Nigel2392/go-django/src/core/trans"
	"golang.org/x/text/language"
)

const flagsDir = "assets/flags-4x3"

var (
	flagSVGs      = make(map[string]template.HTML)
	loadFlagsOnce = sync.OnceFunc(_loadFlags)
)

// Unicode subdivision extensions (-u-sd-...), e.g. en-GB-u-sd-gbsct.
var subdivisionFlags = map[string]string{
	"gbsct": "_scotland",
	"gbwls": "_wales",
	"esct":  "_catalonia",
	"espv":  "_basque",
	"esga":  "_galicia",
}

// Non-ISO-3166-1 macroregion codes.
var regionOverrides = map[string]string{
	"001": "_earth_pernefeldt", // World (e.g. en-001)
	"150": "eu",                // Europe (e.g. en-150)
	"UN":  "_united_nations",
}

type langOverride struct {
	flag           string
	defaultRegions []string
}

// Languages with dedicated non-country flags.
// Used when no region is explicitly specified, or when the explicit region is in defaultRegions.
var languageOverrides = map[string]langOverride{
	"eu":  {flag: "_basque", defaultRegions: []string{"ES", "FR"}},
	"ca":  {flag: "_catalonia", defaultRegions: []string{"ES"}},
	"gl":  {flag: "_galicia", defaultRegions: []string{"ES"}},
	"cy":  {flag: "_wales", defaultRegions: []string{"GB"}},
	"gd":  {flag: "_scotland", defaultRegions: []string{"GB"}},
	"sco": {flag: "_scotland", defaultRegions: []string{"GB"}},
	"eo":  {flag: "eo"},
}

type LocaleIcon interface {
	Key() string
	Locale() language.Tag
	HTML() template.HTML
}

type icon struct {
	key    string
	loaded template.HTML
	locale language.Tag
}

func (i icon) Key() string {
	return i.key
}

func (i icon) Locale() language.Tag {
	return i.locale
}

func (i icon) HTML() template.HTML {
	return i.loaded
}

func _loadFlags() {
	entries, err := fs.ReadDir(translationsStaticFiles, flagsDir)
	if err != nil {
		panic(err)
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".svg") {
			continue
		}

		data, err := fs.ReadFile(translationsStaticFiles, path.Join(flagsDir, entry.Name()))
		if err != nil {
			panic(err)
		}

		key := strings.TrimSuffix(entry.Name(), ".svg")
		flagSVGs[key] = template.HTML(data)
	}
}

func flagKeyForLocale(tag language.Tag) string {
	// 1. Explicit subdivision extension (e.g. en-GB-u-sd-gbsct).
	if sd := tag.TypeForKey("sd"); sd != "" {
		if key, ok := subdivisionFlags[sd]; ok {
			return key
		}
	}

	// 2. Braille script (e.g. en-Brai).
	if script, conf := tag.Script(); conf >= language.High && script.String() == "Brai" {
		return "brl"
	}

	base, _ := tag.Base()
	region, regConf := tag.Region()

	// 3. Sub-national and constructed language overrides.
	if ov, ok := languageOverrides[base.String()]; ok {
		if regConf != language.Exact || slices.Contains(ov.defaultRegions, region.String()) {
			return ov.flag
		}
	}

	// 4. Country / region lookup (explicit or CLDR-inferred).
	if regConf != language.No {
		regStr := region.String()
		if key, ok := regionOverrides[regStr]; ok {
			return key
		}
		if key := strings.ToLower(regStr); key != "" {
			if _, ok := flagSVGs[key]; ok {
				return key
			}
		}
	}

	return "_generic"
}

func FlagForLocale(locale language.Tag) LocaleIcon {
	key := flagKeyForLocale(locale)
	return flagForLocaleKey(locale, key)
}

func flagForLocaleKey(locale language.Tag, key string) icon {
	loadFlagsOnce()

	svg, ok := flagSVGs[key]
	if !ok {
		key = "_generic"
		svg = flagSVGs[key]
	}

	return icon{
		key:    key,
		locale: locale,
		loaded: svg,
	}
}

type LocaleOption struct {
	Icon     LocaleIcon
	Label    string
	Value    string
	Locale   language.Tag
	Selected bool
}

func LanguageChoices(ctx context.Context, opts []language.Tag, selected ...string) []LocaleOption {
	var selectedVals = make(map[string]struct{})
	for _, s := range selected {
		selectedVals[s] = struct{}{}
	}

	var locales = make([]LocaleOption, 0, len(opts))
	for _, locale := range opts {

		key := flagKeyForLocale(locale)
		_, selected := selectedVals[key]

		locales = append(locales, LocaleOption{
			Icon:     flagForLocaleKey(locale, key),
			Locale:   locale,
			Label:    trans.T(ctx, locale.String()),
			Value:    key,
			Selected: selected,
		})
	}

	return locales
}
