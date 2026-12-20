package migrator

import (
	"context"
	"reflect"

	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-signals"
)

var modelMap = make(map[reflect.Type]django.AppConfig)
var modelsByApp = make(map[string]map[string]attrs.Definer)

func getModelApp(model any) django.AppConfig {
	var typ = reflect.TypeOf(model)
	if typ.Kind() == reflect.Ptr {
		typ = typ.Elem()
	}
	if app, ok := modelMap[typ]; ok {
		return app
	}
	return nil
}

func getModelByApp(appName, modelName string) (attrs.Definer, bool) {
	var models, ok = modelsByApp[appName]
	if !ok {
		return nil, false
	}
	model, ok := models[modelName]
	return model, ok
}

var _, _ = core.OnModelsReady.Listen(context.Background(), func(ctx context.Context, s signals.Signal[any], a any) error {
	var app = a.(*django.Application)
	var apps = app.Apps
	clear(modelMap)
	clear(modelsByApp)

	for appName, app := range apps.Iter {

		var models = app.Models()
		for _, model := range models {
			var typ = reflect.TypeOf(model)
			if typ.Kind() == reflect.Ptr {
				typ = typ.Elem()
			}
			if _, ok := modelMap[typ]; !ok {
				modelMap[typ] = app
			}

			if _, ok := modelsByApp[appName]; !ok {
				modelsByApp[appName] = make(map[string]attrs.Definer)
			}

			if _, ok := modelsByApp[appName][typ.Name()]; !ok {
				modelsByApp[appName][typ.Name()] = model
			}

			MigratorIndexEmbedders.Register(model)
			MigratorConstraintEmbedders.Register(model)
			MigratorUniqueTogetherEmbedders.Register(model)
		}
	}
	return nil
})
