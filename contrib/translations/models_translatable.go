package translations

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"reflect"

	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/a-h/templ"
	"golang.org/x/text/language"
)

type Model interface {
	attrs.Definer
	TranslatableModelObject() *TranslatableMixin[Model]
}

type TranslatableMixin[EMBEDDER Model] struct {
	TranslationKey drivers.ULID
	Locale         *Locale
}

func (m *TranslatableMixin[E]) TranslatableMixinMigratorIndex(obj attrs.Definer, index *[]migrator.Index) {
	*index = append(*index,
		migrator.Index{
			Identifier: fmt.Sprintf("%s_translations_locale_key_unique_idx", attrs.ColumnName(reflect.TypeOf(obj).Elem().Name())),
			Fields:     []string{"TranslationKey", "Locale"},
			Unique:     true,
		},
	)
}

func (n *TranslatableMixin[E]) TranslatableModelObject() *TranslatableMixin[Model] {
	return (*TranslatableMixin[Model])(n)
}

func (n *TranslatableMixin[E]) BeforeCreate(ctx context.Context) error {
	if attrs.IsZero(n.TranslationKey) {
		n.TranslationKey = drivers.NewULID()
	}
	if n.Locale == nil {
		tag := trans.LocaleFromContext(ctx)
		if tag == language.Und {
			tag = trans.DefaultLocale()
		}
		n.Locale = &Locale{
			LanguageTag: LanguageTag(tag),
		}
	}
	return nil
}

//	// Admin%sBulkActions
//	func (t *TranslatableMixin[T]) AdminTranslatableMixinBulkActions(r *http.Request, model T, items *[]admin.BulkAction[T]) {
//
//	}

// AdminAdd%sInitialData
func (t *TranslatableMixin[T]) AdminAddTranslatableMixinInitialData(r *http.Request, model T, initial map[string]any) {
	defs := attrs.Define(r.Context(), model)

	translationKey := drivers.NewULID()
	defs.Set("TranslationKey", translationKey)
	initial["TranslationKey"] = translationKey

	locale, _ := TagFromRequest("translatable_mixin_locale", r)
	defs.Set("Locale", locale)
	initial["Locale"] = locale
}

// Admin%sMutationURL
func (t *TranslatableMixin[T]) AdminTranslatableMixinMutationURL(r *http.Request, model T, url *url.URL) {
	locale := r.URL.Query().Get("translatable_mixin_locale")
	if locale == "" {
		return
	}
	query := url.Query()
	query.Set("translatable_mixin_locale", locale)
	url.RawQuery = query.Encode()
}

// Admin%sMixins
func (t *TranslatableMixin[T]) AdminTranslatableMixinMixins(r *http.Request, model T, items *[]views.View) {
	*items = append(*items, TranslatableAdminMixin[T]{LocaleFieldName: "Locale", QueryParam: "translatable_mixin_locale"})
}

// Admin%sHeaderActions
func (t *TranslatableMixin[T]) AdminTranslatableMixinHeaderActions(r *http.Request, model T, items *[]templ.Component) {
	*items = append(*items, TranslatableAdminHeaderComponent{Request: r, QueryParam: "translatable_mixin_locale"})
}

func (n *TranslatableMixin[E]) TranslatableMixinFields(ctx context.Context, obj E, m *attrs.FieldsMap) error {
	fields, err := n.Fields(ctx, obj)
	if err != nil {
		return err
	}

	for _, field := range fields {
		name := field.Name()
		_, ok := m.Get(name)
		if !ok {
			m.Set(name, field)
		}
	}

	return nil
}

func (n *TranslatableMixin[E]) Fields(ctx context.Context, obj attrs.Definer) ([]attrs.Field, error) {
	var owner, ok = obj.(E)
	if !ok {
		return nil, fmt.Errorf("cannot bind tree node fields to %T", obj)
	}

	embedded := attrs.ContextHasFlag(ctx, attrs.CtxFlagEmbedded)
	if embedded {
		return []attrs.Field{}, nil
	}

	return []attrs.Field{
		fattrs.Field(owner, "TranslationKey", &n.TranslationKey, func() fattrs.PtrFieldConfig[E, drivers.ULID] {
			return fattrs.PtrFieldConfig[E, drivers.ULID]{
				IsEmbedded: embedded,
				Column:     "translation_key",
				Null:       false,
				ReadOnly:   true,
			}
		}),
		fattrs.Field(owner, "Locale", &n.Locale, func() fattrs.PtrFieldConfig[E, *Locale] {
			return fattrs.PtrFieldConfig[E, *Locale]{
				IsEmbedded: embedded,
				Column:     "locale_id",
				MaxLength:  maxLanguageTagLength,
				RelForeignKey: attrs.Relate(
					&Locale{}, "", nil,
				),
				Null:     false,
				ReadOnly: true,
			}
		}),
	}, nil
}
