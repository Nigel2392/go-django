package translations

import (
	"context"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"os"
	"reflect"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/internal/omap"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/core/command"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/goldcrest"
	"github.com/Nigel2392/mux/v2"
)

//go:embed translations.yml
var translationsFileFS embed.FS

//go:embed migrations/translations
var translationsMigrationFS embed.FS

//go:embed assets/static all:assets/flags-4x3
var translationsStaticFiles embed.FS

func _logger() logger.Log {
	return logger.NameSpace("trans")
}

type Finder interface {
	Find(fSys fs.FS, isExcluded func(filename string) bool) ([]Translation, error)
}

type TranslationsAppConfig struct {
	*apps.AppConfig
	finders         []Finder
	filesystems     []fs.FS
	translations    map[trans.Locale]map[trans.Untranslated][]trans.Translation
	appTranslations map[string]map[trans.Locale]map[trans.Untranslated][]trans.Translation

	translationHeader  *translationHeader
	translationMatches []Translation
}

var translatorApp *TranslationsAppConfig

func (c *TranslationsAppConfig) GetMigrationFS() fs.FS {
	return filesystem.Sub(translationsMigrationFS, "migrations/translations")
}

type translationOptions struct {
	Selected string
	*omap.OrderedMap[string, map[string]any]
}

func newTranslationOptions(baseCap int) *translationOptions {
	return new(translationOptions{
		OrderedMap: omap.NewOrderedMap[string, map[string]any](false, baseCap),
	})
}

func NewAppConfig() django.AppConfig {

	if translatorApp != nil {
		return translatorApp
	}

	var cfg = &TranslationsAppConfig{
		AppConfig:    apps.NewAppConfig("translations"),
		translations: make(map[trans.Locale]map[trans.Untranslated][]trans.Translation),
	}

	cfg.Cmd = []command.Command{
		makeTranslationsCommand,
		syncLocalesCommand,
	}

	cfg.Routing = func(m mux.Multiplexer) {
		m.Use(TranslatorMiddleware())

		m.Get(
			"/i18n/translations.js",
			http.HandlerFunc(translationCatalog),
			"translations.js",
		)
	}

	cfg.ModelObjects = []attrs.Definer{
		&Locale{},
	}

	cfg.Init = func(settings django.Settings) error {

		static.AddFS(
			filesystem.Sub(translationsStaticFiles, "assets/static"),
			filesystem.MatchAnd(
				filesystem.MatchPrefix("translations/"),
			),
		)

		admin.HOOK_TPL_MEDIA.RegisterHook(0, func(adminSite *admin.Admin, r *http.Request) media.Media {
			var reqCtx = context.Background()
			var apps []string
			if name := adminSite.Name(); name != "" {
				apps = append(apps, name)
			}
			if r != nil {
				reqCtx = r.Context()
				if app, ok := djangoapps.AppFromContext(reqCtx); ok && app != nil {
					if name := app.Name(); name != "" && name != adminSite.Name() {
						apps = append(apps, name)
					}
				}
			}
			var m = media.NewMedia()
			m.AddJS(media.JS(
				CatalogURL(reqCtx, apps...),
			))
			m.AddJS(media.JS(
				django.Static("translations/js/menu_locale_filter.js"),
			))
			m.AddCSS(media.CSS(
				django.Static("translations/css/translations.css"),
			))
			return m
		})

		tpl.Funcs(template.FuncMap{
			"translations_url": func(apps ...string) string {
				return CatalogURL(context.Background(), apps...)
			},
		})
		tpl.RequestFuncs(func(req *http.Request) template.FuncMap {
			return template.FuncMap{
				"translations_url": func(apps ...string) string {
					return CatalogURL(req.Context(), apps...)
				},
			}
		})

		tpl.RequestProcessors(func(data ctx.ContextWithRequest) {
			r := data.Request()
			if !trans.Enabled(r.Context()) {
				return
			}

			locales, err := trans.ConfiguredLocales()
			if err != nil || len(locales) <= 1 {
				return
			}

			selectedTag, err := TagFromRequest(LOCALE_PARAM, r)
			if err != nil {
				selectedTag = trans.DefaultLocale()
			}

			choices := LanguageChoices(r.Context(), locales)
			options := newTranslationOptions(len(choices))
			for _, choice := range choices {
				selected := selectedTag.String() == choice.Locale.String()

				if selected {
					options.Selected = choice.Locale.String()
				}

				options.Set(choice.Locale.String(), map[string]any{
					"locale":   choice.Locale,
					"label":    choice.Label,
					"icon":     choice.Icon.HTML(),
					"selected": selected,
				})

			}

			data.Set("translations", options)
		})

		cfg.finders = []Finder{
			&templateTranslationsFinder{
				extensions: djangoapps.CONFIG.Get(
					APPVAR_TRANSLATIONS_EXTENSIONS, []string{
						"tmpl",
						"html",
						"txt",
					},
				),
				matches: templateTranslationMatchers,
			},
			&goTranslationsFinder{
				packageAliases: djangoapps.CONFIG.Get(
					APPVAR_TRANSLATIONS_PACKAGES, []string{},
				),
				functions: goFileTranslationMatchers,
			},
			&godjangoModelsFinder{},
		}

		for _, hook := range goldcrest.Get[TranslationFinderHook](TranslationFinderHookName) {
			var f = hook(settings)
			if len(f) > 0 {
				cfg.finders = append(cfg.finders, f...)
			}
		}

		for _, hook := range goldcrest.Get[TranslationFilesystemHook](TranslationFilesystemHookName) {
			var fsys = hook(settings)
			if len(fsys) > 0 {
				cfg.filesystems = append(cfg.filesystems, fsys...)
			}
		}

		cfg.appTranslations = make(map[string]map[trans.Locale]map[trans.Untranslated][]trans.Translation)

		var hdr = &FileTranslationsHeader{}
		var dirs = make([]fs.FS, 0, len(cfg.filesystems)+2)
		dirs = append(dirs, translationsFileFS)
		wd, err := os.Getwd()
		if err == nil {
			var dirFS = os.DirFS(wd)
			var f, err = fs.Stat(dirFS, translationsFile)
			if err == nil && !f.IsDir() {
				dirs = append(dirs, dirFS)
			}
		}

		translationsList, err := loadTranslationsFromFS(append(dirs, cfg.filesystems...), hdr)
		if err != nil {
			return err
		}

		for _, app := range djangoapps.Apps {
			translatorFs, ok := app.(AppTranslationFilesystemDefiner)
			if !ok {
				continue
			}

			var fsys = translatorFs.TranslationsFS(settings)
			if len(fsys) == 0 {
				continue
			}

			appMatches, err := loadTranslationsFromFS(fsys, hdr)
			if err != nil {
				return err
			}
			if len(appMatches) > 0 {
				cfg.appTranslations[app.Name()] = mapFromTranslations(appMatches)
			}
		}

		cfg.translationMatches = translationsList
		cfg.translationHeader = newTranslationHeader(hdr)
		cfg.translations = mapFromTranslations(cfg.translationMatches)

		return nil
	}

	cfg.Ready = func() error {
		trans.DefaultBackend = &Translator{
			hdr:             cfg.translationHeader,
			translations:    cfg.translations,
			appTranslations: cfg.appTranslations,
		}
		return nil
	}

	translatorApp = cfg
	return cfg
}

func loadTranslationsFromFS(filesystems []fs.FS, hdr *FileTranslationsHeader) ([]Translation, error) {
	var translationsList []Translation
	for _, fsys := range filesystems {
		var f, err = fs.Stat(fsys, translationsFile)
		if err != nil || f.IsDir() {
			continue
		}

		file, err := fsys.Open(translationsFile)
		if err != nil {
			return nil, errors.Wrapf(
				err, "failed to open %s in filesystem", translationsFile,
			)
		}

		previousLocales := hdr.Locales
		translationsList, err = readTranslationsYAML(
			file, hdr, translationsList,
		)
		file.Close()
		if err != nil {
			return nil, errors.Wrapf(
				err, "failed to read translations from %s in filesystem",
				translationsFile,
			)
		}

		if previousLocales != nil && hdr.Locales != previousLocales {
			for locale := hdr.Locales.Front(); locale != nil; locale = locale.Next() {
				previousLocales.Set(locale.Key, locale.Value)
			}
			hdr.Locales = previousLocales
		}
	}
	return translationsList, nil
}

func (c *TranslationsAppConfig) Check(ctx context.Context, settings django.Settings) []checks.Message {
	var messages = c.AppConfig.Check(ctx, settings)

	if len(c.translations) == 0 && len(c.appTranslations) == 0 {
		messages = append(messages, checks.Warning(
			"translations.no_translations",
			"Translations are not set up. Please run the make-translations command to find and add translations.",
			nil,
		))
	}

	return messages
}

func errIfNotOk(ok bool, err any) error {
	if ok {
		return nil
	}

	switch e := err.(type) {
	case error:
		return e
	case string:
		return errors.ValueError.Wrap(e)
	}

	panic(fmt.Sprintf(
		"unexpected error type: %s", reflect.TypeOf(err),
	))
}
