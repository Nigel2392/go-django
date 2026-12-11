package translations

import (
	"context"

	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
	"github.com/Nigel2392/go-django/src/core/trans"
)

type Locale struct {
	LanguageTag trans.Tag
}

func (m *Locale) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		fattrs.Field(m, "LanguageTag", &m.LanguageTag, func() fattrs.PtrFieldConfig[*Locale, trans.Tag] {
			return fattrs.PtrFieldConfig[*Locale, trans.Tag]{
				Column:    "language_id",
				Primary:   true,
				MaxLength: 255,
			}
		}),
	)
}
