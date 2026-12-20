// Package id provides embeddable primary-key ID mixins that automatically register
// a primary "ID" field via attrs.FieldEmbedders using zero-reflection fattrs.Field.
package id

import (
	"context"

	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
)

// ID embeds a typed primary key value and auto-registers the primary "ID" field via FieldEmbedders.
// Because embedding ID[T] introduces a field named ID of type ID[T], access the underlying value
// via model.ID.Value, model.GetID(), or model.SetID(v). For direct `model.ID` of type T, embed [Primary].
type ID[T any] struct {
	Value T
}

// GetID returns the current primary key value.
func (m *ID[T]) GetID() T {
	return m.Value
}

// SetID sets the primary key value.
func (m *ID[T]) SetID(v T) {
	m.Value = v
}

// IDFields registers the primary "ID" field backed directly by &m.Value unless already defined.
func (m *ID[T]) IDFields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	if _, exists := fields.Get("ID"); exists {
		return nil
	}
	fields.Set("ID", fattrs.Field(owner, "ID", &m.Value, fattrs.ConfPrimary[attrs.Definer, T]))
	return nil
}

// Primary embeds an ID field of type T and auto-registers it as the primary "ID" field via FieldEmbedders.
// Unlike [ID], embedding Primary[T] promotes `model.ID` directly as type T without field-name shadowing.
type Primary[T any] struct {
	ID T
}

// PrimaryFields registers the primary "ID" field backed directly by &m.ID unless already defined.
func (m *Primary[T]) PrimaryFields(ctx context.Context, owner attrs.Definer, fields *attrs.FieldsMap) error {
	if _, exists := fields.Get("ID"); exists {
		return nil
	}
	fields.Set("ID", fattrs.Field(owner, "ID", &m.ID, fattrs.ConfPrimary[attrs.Definer, T]))
	return nil
}
