package admin2

import (
	"fmt"

	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
)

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
