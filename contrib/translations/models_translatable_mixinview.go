package translations

import (
	"net/http"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

type TranslatableAdminMixin[T attrs.Definer] struct {
	EmbeddedTranslatableMixin
	LocaleFieldName string
}

func (t TranslatableAdminMixin[T]) ServeXXX(http.ResponseWriter, *http.Request) {}

func (t TranslatableAdminMixin[T]) FilterQuerySet(r *http.Request, qs *queries.QuerySet[T]) (*queries.QuerySet[T], error) {
	tag, err := t.EmbeddedTranslatableMixin.TagFromRequest(r)
	if err != nil {
		return qs, err
	}

	return qs.Filter(t.LocaleFieldName, tag), nil
}
