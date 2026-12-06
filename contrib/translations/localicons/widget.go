package localicons

import (
	"context"
	"io"

	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/errs"
	"github.com/Nigel2392/go-django/src/forms/widgets"
	"golang.org/x/text/language"
)

type LocaleIconWidget struct {
	widgets.BaseWidget
	AllowedLocales func(context.Context) []language.Tag
}

type LocaleOption struct {
	Icon     LocaleIcon
	Label    string
	Value    string
	Locale   language.Tag
	Selected bool
}

func (o *LocaleIconWidget) GetContextData(ctx context.Context, id, name string, value interface{}, attrs map[string]string) ctx.Context {
	var base_context = o.BaseWidget.GetContextData(ctx, id, name, value, attrs)

	var values []string
	if value != nil {
		switch v := value.(type) {
		case string:
			values = []string{v}
		case []string:
			values = v
		}
	}

	choices := Choices(ctx, o.AllowedLocales(ctx), values...)
	base_context.Set(
		"choices",
		choices,
	)

	return base_context
}

func (o *LocaleIconWidget) Validate(ctx context.Context, value interface{}) []error {
	if value == nil {
		return nil
	}

	var (
		errors  []error
		choices = Choices(ctx, o.AllowedLocales(ctx))
		values  []string
	)

	switch v := value.(type) {
	case string:
		values = []string{v}
	case []string:
		values = v
	}

	if len(values) == 0 || len(values) == 1 && values[0] == "" {
		return nil
	}

	for _, valueStr := range values {
		var found bool
		for _, choice := range choices {
			if choice.Icon.Key() == valueStr {
				found = true
				break
			}
		}

		if !found {
			errors = append(errors, errs.ErrInvalidValue)
		}
	}

	return errors
}

func (b *LocaleIconWidget) Render(ctx context.Context, w io.Writer, id, name string, value interface{}, attrs map[string]string) error {
	return b.RenderWithErrors(ctx, w, id, name, value, nil, attrs, b.GetContextData(ctx, id, name, value, attrs))
}
