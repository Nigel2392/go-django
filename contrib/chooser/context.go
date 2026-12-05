package chooser

import (
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/views"
)

type ModalContext[T attrs.Definer] struct {
	ctx.ContextWithRequest
	Definition *ChooserDefinition[T]
	Title      any
	Errors     []error
	View       views.View
}

func (c *ModalContext[T]) GetTitle() string {
	var t, _ = trans.GetText(c.Request().Context(), c.Title)
	return t
}
