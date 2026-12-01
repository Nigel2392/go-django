package admin2

import (
	"context"
	"net/http"
	"reflect"

	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/mux/v2"
)

type ModelOptions struct {
	// Name is the name of the model.
	//
	// This is used for the model's name in the admin.
	Name string

	// MenuIcon is a function that returns the icon for the model in the admin menu.
	//
	// This should return an HTML element, I.E. "<svg>...</svg>".
	MenuIcon func(ctx context.Context) string

	// MenuOrder is the order of the model in the admin menu.
	MenuOrder int

	// MenuLabel is the label for the model in the admin menu.
	//
	// This is used for the model's label in the admin.
	MenuLabel func(ctx context.Context) string

	// MenuItem is a function to retrieve a menu item for model options
	MenuItem func(r *http.Request, adminSite *AdminApplication, app *AppDefinition, model *ModelDefinition) menu.MenuItem

	// DisallowList is a flag that determines if the model should be disallowed from being listed.
	//
	// This is used to prevent the model from being listed in the admin.
	DisallowList bool

	// DisallowCreate is a flag that determines if the model should be disallowed from being created.
	//
	// This is used to prevent the model from being created in the admin.
	DisallowCreate bool

	// DisallowEdit is a flag that determines if the model should be disallowed from being edited.
	//
	// This is used to prevent the model from being edited in the admin.
	DisallowEdit bool

	// DisallowDelete is a flag that determines if the model should be disallowed from being deleted.
	//
	// This is used to prevent the model from being deleted in the admin.
	DisallowDelete bool

	// AddView is the options for the add view of the model.
	//
	// This allows for custom creation logic and formatting form fields / layout.
	AddView FormViewOptions

	// EditView is the options for the edit view of the model.
	//
	// This allows for custom editing logic and formatting form fields / layout.
	EditView FormViewOptions

	// ListView is the options for the list view of the model.
	//
	// This allows for custom listing logic and formatting list columns.
	ListView ListViewOptions

	// DeleteView is the options for the delete view of the model.
	//
	// Any custom logic for deleting the model should be implemented here.
	DeleteView DeleteViewOptions

	// RegisterToAdminMenu is a flag that determines if the model should be automatically registered to the admin menu.
	RegisterToAdminMenu any

	// Search are options to configure the search functionality for the list view.
	Search *searches.SearchOptions

	Routing func(mux.Multiplexer, *AdminApplication, *AppDefinition, *ModelDefinition)

	// Labels for the fields in the model.
	//
	// This provides a simple top- level override for the labels of the fields in the model.
	//
	// Any custom labels for fields implemented in the AddView, EditView or ListView will take precedence over these labels.
	Labels map[string]func(ctx context.Context) string

	// Model is the object that the above- defined options are for.
	Model attrs.Definer
}

func (m ModelOptions) Bind(ad *AdminApplication, app *AppDefinition) (Model, error) {
	if m.Model == nil {
		logger.Warnf(
			"Model is nil, cannot register model %q",
			m.Name,
		)
		return nil, nil
	}

	var rTyp = reflect.TypeOf(m.Model)
	if rTyp.Kind() == reflect.Ptr {
		rTyp = rTyp.Elem()
	}

	if rTyp.Kind() != reflect.Struct || rTyp.NumField() == 0 {
		return nil, errors.TypeMismatch.Wrap("Model must be a valid struct type with fields defined")
	}

	var cType = contenttypes.DefinitionForObject(
		m.Model,
	)

	if cType == nil {
		return nil, errors.InvalidContentType.Wrapf(
			"Model %T must have a registered content type definition",
			m.Model,
		)
	}

	var model = &ModelDefinition{
		ModelOptions: m,
		_admin:       ad,
		_app:         app,
		_rModel:      rTyp,
		_cType:       cType,
	}

	assert.True(
		model.GetName() != "",
		"Model must have a name")

	assert.True(
		nameRegex.MatchString(model.GetName()),
		"Model name must match regex %v",
		nameRegex,
	)

	return model, nil
}
