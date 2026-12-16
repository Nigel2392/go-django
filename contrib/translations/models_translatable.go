package translations

import (
	"context"
	"fmt"
	"net/http"
	"reflect"

	auditlogs "github.com/Nigel2392/go-django/contrib/reports/audit_logs"
	"github.com/Nigel2392/go-django/contrib/treenode"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/a-h/templ"
)

const LOCALE_PARAM = "__loc"

type Model interface {
	attrs.Definer
	TranslatableModelObject() *TranslatableMixin[Model]
}

type TranslatableMixin[EMBEDDER Model] struct {
	TranslationKey drivers.ULID
	Locale         *Locale
}

func (m *TranslatableMixin[E]) TranslatableMixinMigratorIndex(obj attrs.Definer, index *[]migrator.Index) {
	if !trans.Enabled(context.Background()) {
		return
	}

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
	if !trans.Enabled(ctx) {
		return nil
	}
	if attrs.IsZero(n.TranslationKey) {
		n.TranslationKey = drivers.NewULID()
	}
	if n.Locale == nil {
		tag := trans.LocaleFromContext(ctx)
		if tag == trans.Und {
			tag = trans.DefaultLocale()
		}
		n.Locale = &Locale{
			LanguageTag: trans.ResolveConfiguredLocale(tag),
		}
	}
	return nil
}

func isPersistedModel(ctx context.Context, model attrs.Definer) bool {
	if attrs.IsZero(model) {
		return false
	}
	return !attrs.IsZero(attrs.PrimaryKey(ctx, model))
}

// treeRootLocale loads the root ancestor's locale for non-root tree nodes to prevent locale drift within a subtree.
func treeRootLocale[E Model](ctx context.Context, node attrs.Definer) (*Locale, error) {
	treeNode, ok := node.(treenode.Model)
	if !ok {
		return nil, nil
	}

	tn := treeNode.TreeNodeObject()
	if tn == nil || tn.Path == "" {
		return nil, nil
	}

	cfg := treenode.TreePathConfig(treeNode)
	if len(tn.Path) <= cfg.StepLen {
		return nil, nil
	}

	rootPath, err := cfg.AncestorPath(tn.Path, int64(len(tn.Path)/cfg.StepLen)-1)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve root ancestor path for %q: %w", tn.Path, err)
	}

	typedNode, ok := node.(E)
	if !ok {
		return nil, nil
	}

	row, err := queries.GetQuerySetWithContext(ctx, typedNode).
		Filter("Path", rootPath).
		Get()
	if err != nil {
		return nil, fmt.Errorf("failed to load root ancestor %q: %w", rootPath, err)
	}

	rootLocale := row.Object.TranslatableModelObject().Locale
	if rootLocale == nil || rootLocale.LanguageTag == trans.Und {
		return nil, nil
	}
	return rootLocale, nil
}

func (n *TranslatableMixin[E]) TranslatableMixinBeforeAddChild(ctx context.Context, parent attrs.Definer, child attrs.Definer) error {
	if !trans.Enabled(ctx) {
		return nil
	}

	p, ok := parent.(Model)
	if !ok {
		return nil
	}

	pMixin := p.TranslatableModelObject()
	rootLocale, err := treeRootLocale[E](ctx, parent)
	if err != nil {
		return err
	}

	targetLocale := pMixin.Locale
	if rootLocale != nil {
		// Reject child creation when the immediate parent's locale already disagrees with its root ancestor.
		if pMixin.Locale != nil && pMixin.Locale.LanguageTag != trans.Und && pMixin.Locale.LanguageTag != rootLocale.LanguageTag {
			return fmt.Errorf(
				"cannot add child under parent with locale %q whose root ancestor has locale %q",
				pMixin.Locale.LanguageTag, rootLocale.LanguageTag,
			)
		}
		targetLocale = rootLocale
	}

	if targetLocale == nil || targetLocale.LanguageTag == trans.Und {
		return nil
	}

	if n.Locale != nil && n.Locale.LanguageTag != targetLocale.LanguageTag {
		return fmt.Errorf(
			"cannot add child with locale %q under parent with locale %q",
			n.Locale.LanguageTag, targetLocale.LanguageTag,
		)
	}

	n.Locale = &Locale{LanguageTag: targetLocale.LanguageTag}
	return nil
}

func (n *TranslatableMixin[E]) TranslatableMixinBeforeMoveNode(ctx context.Context, node attrs.Definer, newParent attrs.Definer) error {
	if !trans.Enabled(ctx) {
		return nil
	}

	p, ok := newParent.(Model)
	if !ok {
		return nil
	}

	pMixin := p.TranslatableModelObject()
	rootLocale, err := treeRootLocale[E](ctx, newParent)
	if err != nil {
		return err
	}

	targetLocale := pMixin.Locale
	if rootLocale != nil {
		// Reject moving a node under a target parent whose locale disagrees with its root ancestor.
		if pMixin.Locale != nil && pMixin.Locale.LanguageTag != trans.Und && pMixin.Locale.LanguageTag != rootLocale.LanguageTag {
			return fmt.Errorf(
				"cannot move node under parent with locale %q whose root ancestor has locale %q",
				pMixin.Locale.LanguageTag, rootLocale.LanguageTag,
			)
		}
		targetLocale = rootLocale
	}

	if n.Locale != nil && targetLocale != nil && targetLocale.LanguageTag != trans.Und && n.Locale.LanguageTag != targetLocale.LanguageTag {
		return fmt.Errorf(
			"cannot move node with locale %q under parent with locale %q",
			n.Locale.LanguageTag, targetLocale.LanguageTag,
		)
	}
	return nil
}

//	// Admin%sBulkActions
//	func (t *TranslatableMixin[T]) AdminTranslatableMixinBulkActions(r *http.Request, model T, items *[]admin.BulkAction[T]) {
//
//	}

// %sLogEntryTitle
func (t *TranslatableMixin[T]) TranslatableMixinLogEntryTitle(r *http.Request, def auditlogs.Definition, log auditlogs.LogEntry, title *[]string) {
	if !trans.Enabled(r.Context()) || t.Locale == nil || t.Locale.LanguageTag == trans.Und {
		return
	}

	*title = append(*title, fmt.Sprintf("(%s)", t.Locale.LanguageTag.String()))
}

// DjangoRequestParameters_For_%s
func (t *TranslatableMixin[T]) DjangoRequestParameters_For_TranslatableMixin(r *http.Request, model attrs.Definer, params httputils.RequestParameters) {
	if !trans.Enabled(r.Context()) {
		return
	}

	_, ok := model.(T)
	if !ok {
		return
	}

	if isPersistedModel(r.Context(), model) && t.Locale != nil && t.Locale.LanguageTag != trans.Und {
		params[LOCALE_PARAM] = []string{t.Locale.LanguageTag.String()}
		return
	}

	if r.URL.Query().Get(LOCALE_PARAM) != "" {
		locale, _ := TagFromRequest(LOCALE_PARAM, r)
		if locale != trans.Und {
			params[LOCALE_PARAM] = []string{locale.String()}
			return
		}
	}

	if t.Locale != nil && t.Locale.LanguageTag != trans.Und {
		params[LOCALE_PARAM] = []string{t.Locale.LanguageTag.String()}
		return
	}

	locale, _ := TagFromRequest(LOCALE_PARAM, r)
	if locale != trans.Und {
		params[LOCALE_PARAM] = []string{locale.String()}
	}

}

// Setup%sQuerySet
func (t *TranslatableMixin[T]) SetupTranslatableMixinQuerySet(ctx context.Context, model attrs.Definer, _qs queries.AbstractBaseQuerySet) {
	if !trans.Enabled(ctx) {
		return
	}

	qs, ok := _qs.(*queries.QuerySet[T])
	if !ok {
		return
	}

	params, ok := httputils.RequestParametersFromContext(ctx)
	if !ok {
		return
	}

	loc, ok := params[LOCALE_PARAM]
	if !ok || len(loc) != 1 {
		return
	}

	*qs = *qs.Filter("Locale", loc[0])
}

// AdminAdd%sInitialData
func (t *TranslatableMixin[T]) AdminAddTranslatableMixinInitialData(r *http.Request, model attrs.Definer, initial map[string]any) {
	if !trans.Enabled(r.Context()) {
		return
	}

	defs := attrs.Define(r.Context(), model)

	translationKey := drivers.NewULID()
	defs.Set("TranslationKey", translationKey)
	initial["TranslationKey"] = translationKey

	if r.URL.Query().Get(LOCALE_PARAM) != "" {
		locale, _ := TagFromRequest(LOCALE_PARAM, r)
		defs.Set("Locale", locale)
		initial["Locale"] = locale
	}
}

func (t *TranslatableMixin[T]) LocaleFromRequest(r *http.Request) (string, bool) {
	if !trans.Enabled(r.Context()) {
		return "", false
	}

	locale := r.URL.Query().Get(LOCALE_PARAM)
	if locale == "" {
		if t.Locale == nil || t.Locale.LanguageTag == trans.Und {
			return "", false
		}

		locale = t.Locale.LanguageTag.String()
	}

	return locale, true
}

// Admin%sMixins
func (t *TranslatableMixin[T]) AdminTranslatableMixinMixins(r *http.Request, model T, items *[]views.View) {
	if !trans.Enabled(r.Context()) {
		return
	}

	if isPersistedModel(r.Context(), model) {
		return
	}

	*items = append(*items, TranslatableAdminMixin[T]{LocaleFieldName: "Locale", QueryParam: LOCALE_PARAM})
}

// Admin%sHeaderActions
func (t *TranslatableMixin[T]) AdminTranslatableMixinHeaderActions(r *http.Request, model T, items *[]templ.Component) {
	if !trans.Enabled(r.Context()) {
		return
	}

	if isPersistedModel(r.Context(), model) {
		t := model.TranslatableModelObject()
		if t.Locale == nil || t.Locale.LanguageTag == trans.Und {
			return
		}

		*items = append(*items, TranslatableAdminHeaderDisplay{Language: t.Locale.LanguageTag})
		return
	}

	*items = append(*items, TranslatableAdminHeaderComponent{Request: r, QueryParam: LOCALE_PARAM})
}

func (n *TranslatableMixin[E]) TranslatableMixinFields(ctx context.Context, obj E, m *attrs.FieldsMap) error {
	if !trans.Enabled(ctx) {
		return nil
	}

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
		return nil, fmt.Errorf("cannot bind translatable fields to %T", obj)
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
				MaxLength:  255,
				RelForeignKey: attrs.Relate(
					&Locale{}, "", nil,
				),
				Null:     false,
				ReadOnly: true,
			}
		}),
	}, nil
}
