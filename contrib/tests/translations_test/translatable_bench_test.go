//go:build test

package translations_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Nigel2392/go-django/contrib/translations"
	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/biter777/countries"
)

// BenchmarkTranslatableMixin measures TranslatableMixin FieldEmbedders, QuerySetEmbedders, and SQLite scans.
func BenchmarkTranslatableMixin(b *testing.B) {
	nlBE := trans.NewTag("nl", countries.BE)
	deDE := trans.FromCountry(countries.DE)

	if dbtype.IsLocked() {
		dbtype.TYPES.Unlock()
	}
	_, db := testdb.Open()
	django.Global = nil

	testApp := apps.NewAppConfig("embedbench")
	testApp.ModelObjects = []attrs.Definer{&embedTestArticle{}}

	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_DATABASE:                 db,
			trans.APPVAR_TRANSLATIONS_ENABLED:      true,
			trans.APPVAR_TRANSLATIONS_LOCALES:      []trans.Tag{nlBE, deDE},
			trans.APPVAR_TRANSLATIONS_DEFAULT_LOCALE: nlBE,
		}),
		django.Apps(testApp),
		django.Flag(django.FlagSkipCmds, django.FlagSkipChecks, django.FlagSkipDepsCheck),
	)
	if err := app.Initialize(); err != nil {
		b.Fatal(err)
	}
	_ = attrs.ResetDefinitions.Send(context.Background(), nil)

	tables := quest.Table(b, &translations.Locale{}, &embedTestArticle{})
	tables.IfNotExists = true
	tables.Create()
	b.Cleanup(tables.Drop)
	seedTestLocales(b, []trans.Tag{nlBE, deDE})

	ctx := drivers.SetLogSQLContext(b.Context(), false)
	seedQS := queries.GetQuerySetWithContext(ctx, &embedTestArticle{}).ExplicitSave()
	const perLocale = 100
	for i := range perLocale {
		if _, err := seedQS.Create(&embedTestArticle{
			Title: fmt.Sprintf("NL Article #%d", i),
			Slug:  fmt.Sprintf("nl-%d", i),
			TranslatableMixin: translations.TranslatableMixin[*embedTestArticle]{
				Locale: &translations.Locale{LanguageTag: nlBE},
			},
		}); err != nil {
			b.Fatal(err)
		}
		if _, err := seedQS.Create(&embedTestArticle{
			Title: fmt.Sprintf("DE Article #%d", i),
			Slug:  fmt.Sprintf("de-%d", i),
			TranslatableMixin: translations.TranslatableMixin[*embedTestArticle]{
				Locale: &translations.Locale{LanguageTag: deDE},
			},
		}); err != nil {
			b.Fatal(err)
		}
	}

	reqDE := httptest.NewRequest(http.MethodGet, "/?__loc=DE", nil)
	reqDE, _, err := httputils.RequestParametersForModel(reqDE, &embedTestArticle{})
	if err != nil {
		b.Fatal(err)
	}
	ctxDE := drivers.SetLogSQLContext(reqDE.Context(), false)

	b.Run("NewObject_Define_FieldEmbedders", func(b *testing.B) {
		proto := &embedTestArticle{}
		b.ReportAllocs()
		for b.Loop() {
			actx, _ := attrs.AttributeContext(ctx)
			obj := attrs.NewObject[*embedTestArticle](actx, proto)
			if attrs.Define(actx, obj) == nil {
				b.Fatal("nil defs")
			}
		}
	})

	b.Run("QuerySetEmbedders_Call", func(b *testing.B) {
		proto := &embedTestArticle{}
		b.ReportAllocs()
		for b.Loop() {
			qs := queries.GetQuerySetWithContext(ctxDE, proto)
			if err := queries.QuerySetEmbedders.Call(proto, ctxDE, proto, qs); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("QuerySet_FilteredLocale_100", func(b *testing.B) {
		proto := &embedTestArticle{}
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			qs := queries.EmbeddersQuerySet(ctxDE, proto).Select("*").Limit(perLocale * 2)
			rows, err := qs.All()
			if err != nil {
				b.Fatal(err)
			}
			if len(rows) != perLocale {
				b.Fatalf("got %d rows, want %d", len(rows), perLocale)
			}
		}
	})

	b.Run("QuerySet_AllLocales_200", func(b *testing.B) {
		qs := queries.GetQuerySetWithContext(ctx, &embedTestArticle{}).Select("*").Limit(perLocale * 4)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			rows, err := qs.All()
			if err != nil {
				b.Fatal(err)
			}
			if len(rows) != perLocale*2 {
				b.Fatalf("got %d rows, want %d", len(rows), perLocale*2)
			}
		}
	})
}
