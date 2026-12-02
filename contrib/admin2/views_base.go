package admin2

import (
	"context"

	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

type BaseAdminView[MODEL Model] struct {
	Admin       *Admin
	Model       MODEL
	Permissions []string
}

type FieldsView struct {
	// Fields to include for the model in the view
	Fields []string

	// Fields to exclude from the model in the view
	Exclude []string

	// Labels for the fields in the view
	//
	// This is a map of field name to a function that returns the label for the field.
	//
	// Allowing for custom labels for fields in the view.
	Labels map[string]func(ctx context.Context) string
}

func FieldsViewDefaults(o FieldsView, mdl any, check func(attrs.FieldDefinition, attrs.Definer) bool) FieldsView {
	if len(o.Fields) > 0 && len(o.Exclude) > 0 {
		assert.Fail("Fields and Exclude cannot be used together")
	}
	if len(o.Fields) == 0 {
		var exclMap = make(map[string]struct{}, len(o.Exclude))
		for _, field := range o.Exclude {
			exclMap[field] = struct{}{}
		}

		var meta = attrs.GetModelMeta(mdl)
		var defs = meta.Definitions()
		var fields = defs.Fields()
		o.Fields = make([]string, 0, len(fields))
		for _, field := range fields {
			if _, ok := exclMap[field.Name()]; ok {
				continue
			}

			if check != nil && !check(field, mdl.(attrs.Definer)) {
				continue
			}

			o.Fields = append(
				o.Fields,
				field.Name(),
			)
		}
	}
	return o
}
