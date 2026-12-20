// Package timestamps provides an embeddable CreatedAt/UpdatedAt mixin that registers
// both fields via attrs.FieldEmbedders with AutoNowAdd and AutoNow enabled.
package timestamps

import (
	"context"
	"time"

	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
)

func confCreatedAt() fattrs.PtrFieldConfig[attrs.Definer, time.Time] {
	return fattrs.PtrFieldConfig[attrs.Definer, time.Time]{
		Config: attrs.Config{
			AutoNowAdd: true,
		},
	}
}

func confUpdatedAt() fattrs.PtrFieldConfig[attrs.Definer, time.Time] {
	return fattrs.PtrFieldConfig[attrs.Definer, time.Time]{
		Config: attrs.Config{
			AutoNow: true,
		},
	}
}

// Timestamps embeds CreatedAt and UpdatedAt fields maintained via AutoNowAdd and AutoNow.
type Timestamps struct {
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TimestampsFields registers CreatedAt (AutoNowAdd) and UpdatedAt (AutoNow) via zero-reflection fattrs.Field.
func (t *Timestamps) TimestampsFields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	if _, exists := fields.Get("CreatedAt"); !exists {
		fields.Set("CreatedAt", fattrs.Field(owner, "CreatedAt", &t.CreatedAt, confCreatedAt))
	}
	if _, exists := fields.Get("UpdatedAt"); !exists {
		fields.Set("UpdatedAt", fattrs.Field(owner, "UpdatedAt", &t.UpdatedAt, confUpdatedAt))
	}
	return nil
}
