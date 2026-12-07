package translations

import (
	"context"
	"fmt"
	"html/template"
	"io/fs"
	"path"
	"strings"
	"sync"

	"github.com/Nigel2392/go-django/src/core/trans"
)

const flagsDir = "assets/flags-4x3"

var (
	flagSVGs      = make(map[string]template.HTML)
	loadFlagsOnce = sync.OnceFunc(_loadFlags)
)

// Fallback flag key for language-only tags (when no Country is set).
var languageDefaultFlags = map[string]string{
	"af":  "za",
	"am":  "et",
	"ar":  "sa",
	"az":  "az",
	"be":  "by",
	"bg":  "bg",
	"bn":  "bd",
	"bo":  "cn",
	"bs":  "ba",
	"ca":  "_catalonia",
	"cs":  "cz",
	"cy":  "_wales",
	"da":  "dk",
	"de":  "de",
	"dv":  "mv",
	"dz":  "bt",
	"el":  "gr",
	"en":  "gb",
	"eo":  "eo",
	"es":  "es",
	"et":  "ee",
	"eu":  "_basque",
	"fa":  "ir",
	"fi":  "fi",
	"fil": "ph",
	"fj":  "fj",
	"fo":  "fo",
	"fr":  "fr",
	"fy":  "nl",
	"ga":  "ie",
	"gd":  "_scotland",
	"gl":  "_galicia",
	"gn":  "py",
	"gu":  "in",
	"gv":  "im",
	"ha":  "ng",
	"he":  "il",
	"hi":  "in",
	"hr":  "hr",
	"ht":  "ht",
	"hu":  "hu",
	"hy":  "am",
	"id":  "id",
	"ig":  "ng",
	"is":  "is",
	"it":  "it",
	"ja":  "jp",
	"jv":  "id",
	"ka":  "ge",
	"kk":  "kz",
	"kl":  "gl",
	"km":  "kh",
	"kn":  "in",
	"ko":  "kr",
	"ky":  "kg",
	"lb":  "lu",
	"lo":  "la",
	"lt":  "lt",
	"lv":  "lv",
	"mg":  "mg",
	"mh":  "mh",
	"mi":  "nz",
	"mk":  "mk",
	"ml":  "in",
	"mn":  "mn",
	"mr":  "in",
	"ms":  "my",
	"mt":  "mt",
	"my":  "mm",
	"na":  "nr",
	"nb":  "no",
	"ne":  "np",
	"nl":  "nl",
	"nn":  "no",
	"no":  "no",
	"ny":  "mw",
	"pa":  "in",
	"pl":  "pl",
	"ps":  "af",
	"pt":  "pt",
	"rm":  "ch",
	"rn":  "bi",
	"ro":  "ro",
	"ru":  "ru",
	"rw":  "rw",
	"sco": "_scotland",
	"sd":  "pk",
	"se":  "no",
	"sg":  "cf",
	"si":  "lk",
	"sk":  "sk",
	"sl":  "si",
	"sm":  "ws",
	"sn":  "zw",
	"so":  "so",
	"sq":  "al",
	"sr":  "rs",
	"ss":  "sz",
	"st":  "ls",
	"sv":  "se",
	"sw":  "ke",
	"ta":  "in",
	"te":  "in",
	"tg":  "tj",
	"th":  "th",
	"ti":  "er",
	"tk":  "tm",
	"tl":  "ph",
	"tn":  "bw",
	"to":  "to",
	"tr":  "tr",
	"uk":  "ua",
	"ur":  "pk",
	"uz":  "uz",
	"vi":  "vn",
	"wo":  "sn",
	"xh":  "za",
	"yo":  "ng",
	"zh":  "cn",
	"zu":  "za",
}

type LocaleIcon interface {
	Key() string
	Locale() trans.Tag
	HTML() template.HTML
}

type icon struct {
	key    string
	loaded template.HTML
	locale trans.Tag
}

func (i icon) Key() string         { return i.key }
func (i icon) Locale() trans.Tag   { return i.locale }
func (i icon) HTML() template.HTML { return i.loaded }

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

func flagKeyForLocale(tag trans.Tag) string {
	loadFlagsOnce()

	if tag.Country.IsValid() {
		key := strings.ToLower(tag.Country.Alpha2())
		if _, ok := flagSVGs[key]; ok {
			return key
		}
	}

	if tag.Language != "" {
		if key, ok := languageDefaultFlags[tag.Language]; ok {
			if _, exists := flagSVGs[key]; exists {
				return key
			}
		}
		if _, exists := flagSVGs[tag.Language]; exists {
			return tag.Language
		}
	}

	return "_generic"
}

func FlagForLocale(locale trans.Tag) LocaleIcon {
	key := flagKeyForLocale(locale)
	return flagForLocaleKey(locale, key)
}

func flagForLocaleKey(locale trans.Tag, key string) icon {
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
	Locale   trans.Tag
	Selected bool
}

func localeDisplayLabel(ctx context.Context, locale trans.Tag) string {
	switch {
	case locale.Country.IsValid() && locale.Language != "":
		return fmt.Sprintf("%s (%s)", trans.T(ctx, locale.Language), locale.Country.String())
	case locale.Country.IsValid():
		return locale.Country.String()
	default:
		return trans.T(ctx, locale.String())
	}
}

func LanguageChoices(ctx context.Context, opts []trans.Tag, selected ...string) []LocaleOption {
	var selectedVals = make(map[string]struct{})
	for _, s := range selected {
		selectedVals[s] = struct{}{}
	}

	var locales = make([]LocaleOption, 0, len(opts))
	for _, locale := range opts {
		key := flagKeyForLocale(locale)
		_, isSel := selectedVals[key]
		if !isSel {
			_, isSel = selectedVals[locale.String()]
		}

		locales = append(locales, LocaleOption{
			Icon:     flagForLocaleKey(locale, key),
			Locale:   locale,
			Label:    localeDisplayLabel(ctx, locale),
			Value:    key,
			Selected: isSel,
		})
	}

	return locales
}
