// Package annotator provides an embeddable mixin implementing queries.Annotator.
package annotator

import (
	"context"
	"maps"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

var _ queries.Annotator = (*Annotator)(nil)

// Annotator stores query annotations and mirrors matching keys onto the owning model's fields.
type Annotator struct {
	owner       attrs.Definer
	Annotations map[string]any
}

// SetupEmbedded binds the owning Definer so Annotate can apply matching fields directly.
func (a *Annotator) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	a.owner = owner
	return nil
}

// Annotate stores database annotation key-value pairs and populates any matching fields on the owner.
func (a *Annotator) Annotate(annotations map[string]any) {
	if a.Annotations == nil {
		a.Annotations = make(map[string]any, len(annotations))
	}

	if a.owner != nil {
		defs := attrs.Define(context.Background(), a.owner)
		for fieldName, value := range annotations {
			if f, ok := defs.Field(fieldName); ok {
				_ = f.SetValue(value, true)
			}
		}
	}

	maps.Copy(a.Annotations, annotations)
}
