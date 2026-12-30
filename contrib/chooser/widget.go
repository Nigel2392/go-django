package chooser

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime/debug"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/versatile"
)

var _ widgets.Widget = (*ChooserWidget[attrs.Definer])(nil)

type ChooserWidget[T attrs.Definer] struct {
	*widgets.BaseWidget
	TemplateKey string
	Templates   []string

	Definition  *ChooserDefinition[T]
	ContentType *contenttypes.BaseContentType[attrs.Definer]
}

func (c *ChooserDefinition[T]) NewChooserWidget(widgetAttrs map[string]string) *ChooserWidget[T] {
	return &ChooserWidget[T]{
		BaseWidget: widgets.NewBaseWidget(
			"text", "", widgetAttrs,
		),
		TemplateKey: "",
		Templates: []string{
			"chooser/widget/widget.tmpl",
		},
		Definition: c,
		ContentType: contenttypes.NewContentType[attrs.Definer](
			c.Model,
		),
	}
}

func (w *ChooserWidget[T]) Media() media.Media {
	var m media.Media = media.NewMedia()
	m.AddCSS(media.CSS(django.Static("chooser/css/index.css")))
	m.AddJS(&media.JSAsset{
		URL: django.Static("chooser/js/index.js"),
	})
	if w.Definition != nil {
		m = m.Merge(w.Definition.Media())
	}
	return m
}

func (w *ChooserWidget[T]) ValueToForm(value interface{}) interface{} {
	return value
}

func isChooserValueZero(ctx context.Context, value interface{}) bool {
	if value == nil || versatile.IsZero(value) || attrs.IsZero(value) {
		return true
	}
	if def, ok := value.(attrs.Definer); ok {
		var pk = attrs.PrimaryKey(ctx, def)
		return pk == nil || versatile.IsZero(pk) || attrs.IsZero(pk)
	}
	return false
}

func (w *ChooserWidget[T]) ValueToGo(value interface{}) (interface{}, error) {
	if isChooserValueZero(context.Background(), value) {
		return nil, nil
	}

	if _, ok := value.(attrs.Definer); ok {
		return value, nil
	}

	var newObj = attrs.NewObject[attrs.Definer](context.Background(), w.Definition.Model)
	var defs = attrs.Define(context.Background(), newObj)
	var prim = defs.Primary()
	if err := prim.Scan(value); err != nil {
		return nil, errors.Wrapf(
			err, "failed to scan value into primary key field %q",
			prim.Name(),
		)
	}

	return newObj, nil
}

func (w *ChooserWidget[T]) Validate(ctx context.Context, value interface{}) []error {
	var errs = w.BaseWidget.Validate(ctx, value)
	if len(errs) > 0 {
		return errs
	}

	if !isChooserValueZero(ctx, value) {
		var meta = attrs.GetModelMeta(w.Definition.Model)
		var defs = meta.Definitions()
		var primDef = defs.Primary()
		var exists, err = queries.GetQuerySetWithContext(ctx, w.Definition.Model).
			Filter(primDef.Name(), value).
			Exists()
		if err != nil {
			return append(errs, errors.Wrapf(
				err, "failed to check if model row exists for value %v", value,
			))
		}

		if !exists {
			return append(errs, errors.NoRows.Wrapf(
				"model row does not exist for value %v", value,
			))
		}
	}

	return nil
}

func (b *ChooserWidget[T]) GetContextData(c context.Context, id, name string, value interface{}, widgetAttrs map[string]string) ctx.Context {
	ctx := b.BaseWidget.GetContextData(c, id, name, value, widgetAttrs)
	listUrl, err := b.Definition.FindUrl(c, "list")
	if err != nil {
		logger.Errorf(c,

			"error during choosers' list route path reversal: %v", err)
		except.Fail(http.StatusInternalServerError, "error retrieving list model URL")
		return nil
	}

	newURL := url.URL{Path: listUrl, RawPath: listUrl}
	params, ok := httputils.RequestParametersFromContext(c)
	if ok {
		newURL.RawQuery = params.Encode()
	}

	urlMap := map[string]string{
		"choose": newURL.String(),
	}

	if b.Definition.CanCreate() {
		createUrl, err := b.Definition.FindUrl(c, "create")
		if err != nil {
			logger.Errorf(c,

				"error during choosers' create route path reversal: %v", err)
			except.Fail(http.StatusInternalServerError, "error retrieving create model URL")
			return nil
		}

		newURL := url.URL{Path: createUrl, RawPath: createUrl}
		params, ok := httputils.RequestParametersFromContext(c)
		if ok {
			newURL.RawQuery = params.Encode()
		}

		urlMap["create"] = newURL.String()
	}

	ctx.Set("urls", urlMap)
	ctx.Set("title", b.Definition.GetTitle(c))

	if isChooserValueZero(c, value) {
		ctx.Set("value", nil)
		ctx.Set("preview", nil)
	} else {

		var meta = attrs.GetModelMeta(b.Definition.Model)
		var defs = meta.Definitions()
		var primDef = defs.Primary()

		var modelRow, err = queries.GetQuerySet(b.Definition.Model).
			WithContext(c).
			Filter(primDef.Name(), value).
			Get()

		if err != nil && !errors.Is(err, errors.NoRows) {
			except.Fail(
				http.StatusInternalServerError,
				err,
			)
			return ctx
		}

		if err == nil {
			ctx.Set("value", attrs.PrimaryKey(c, modelRow.Object))
			ctx.Set("preview", b.Definition.GetPreviewString(c, modelRow.Object))
		} else {
			ctx.Set("value", nil)
			ctx.Set("preview", nil)
		}
	}

	return ctx
}

func (b *ChooserWidget[T]) RenderWithErrors(ctx context.Context, w io.Writer, id, name string, value interface{}, errors []error, attrs map[string]string, context ctx.Context) error {
	defer func() {
		if r := recover(); r != nil {
			if err, ok := r.(error); ok {
				logger.Error(ctx,

					fmt.Errorf("error rendering chooser widget: %w: %s", err, debug.Stack()))
				return
			}
			logger.Error(ctx,

				fmt.Errorf("error rendering chooser widget: %v: %s", r, debug.Stack()))
		}
	}()

	return tpl.FRender(w, context, b.TemplateKey, b.Templates...)
}

func (b *ChooserWidget[T]) Render(ctx context.Context, w io.Writer, id, name string, value interface{}, attrs map[string]string) error {
	return b.RenderWithErrors(ctx, w, id, name, value, nil, attrs, b.GetContextData(ctx, id, name, value, attrs))
}
