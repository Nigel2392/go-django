package admin2

import (
	"fmt"
	"strings"

	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/utils/builder"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/mux/v2"
)

func (a *Admin) CanModelURL(model any, viewName string) bool {
	modelObj := a.FindDefinition(model)
	appObj := modelObj.App()
	return appObj.CanBuildURL() && modelObj.CanBuildModelURL(model, viewName)
}

func (a *Admin) ModelURL(model any, viewName string, args ...any) (url string, implemented bool, err error) {
	builder := &builder.BaseBuilder{}

	a.BuildModelURL(builder, model, viewName, args...)

	err = builder.GetError()
	if err != nil {
		if errors.Is(err, errors.NotImplemented) {
			return "", false, nil
		}
		return "", false, err
	}

	names := strings.Split(builder.String(), mux.NAME_SEPARATOR)
	route, ok := a.route.Find(names)
	if !ok {
		return "", false, mux.ErrRouteNotFound
	}

	url, err = route.Path.Reverse(builder.Vars...)
	return url, true, err
}

func (a *Admin) BuildModelURL(builder builder.Builder, model any, viewName string, args ...any) {
	modelObj := a.FindDefinition(model)
	appObj := modelObj.App()

	// write base admin route part
	builder.WriteString(a.name)
	builder.WriteString(mux.NAME_SEPARATOR)

	// check if app actually writes a URL part
	builderLen := builder.Len()
	appObj.BuildURL(builder)

	// if app has written a URL part, a separator is required.
	if builder.Len() > builderLen {
		builder.WriteString(mux.NAME_SEPARATOR)
	}

	// write the models URL part to the builder
	modelObj.BuildModelURL(builder, model, viewName, args...)
}

func (a *Admin) FindDefinition(model any, appName ...string) Model {
	var app = ""
	if len(appName) > 0 {
		app = appName[0]
	}

	var modelTypeName string
	switch m := model.(type) {
	case attrs.Definer:
		a, ok := djangoapps.GetAppForModel(model)
		if !ok {
			return nil
		}

		app = a.Name()

		cType := contenttypes.NewContentType(m)
		modelTypeName = cType.Model()

	case string:
		modelTypeName = m

	case contenttypes.GenericContentType:
		if app == "" {
			app = m.AppLabel()
		}

		modelTypeName = m.Model()
	default:
		panic(fmt.Sprintf(
			"FindDefinition requires a model of type attrs.Definer or string, got %T",
			model,
		))
	}

	if app != "" {
		app, ok := a.apps.Get(app)
		if !ok {
			goto slowFind
		}

		m, ok := app.modelsByType.Get(modelTypeName)
		if !ok {
			return nil
		}

		return m
	}

slowFind:
	for head := a.apps.Front(); head != nil; head = head.Next() {
		var app = head.Value

		var m, ok = app.modelsByType.Get(modelTypeName)
		if ok {
			return m
		}
	}

	return nil
}
