package admin

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/utils/builder"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/mux/v2"
)

func (a *Admin) ReverseErr(subName string, args ...any) (string, error) {
	if a == nil || a.route == nil {
		return "", mux.ErrRouteNotFound
	}

	var names []string
	if subName == "" {
		names = []string{a.name}
	} else {
		subParts := strings.Split(subName, mux.NAME_SEPARATOR)
		names = make([]string, 0, 1+len(subParts))
		names = append(names, a.name)
		names = append(names, subParts...)
	}

	route, ok := a.route.Find(names)
	if !ok {
		return "", mux.ErrRouteNotFound
	}

	return route.Path.Reverse(args...)
}

func (a *Admin) Reverse(subName string, args ...any) string {
	rt, err := a.ReverseErr(subName, args...)
	if err != nil {
		assert.Fail("Error reversing URL %s:%s: %s", a.name, subName, err)
	}
	if len(rt) == 0 {
		assert.Fail("Reversed URL is empty for route %q:%q", a.name, subName)
	}
	return rt
}

func (a *Admin) CanModelURL(model any, viewName string) bool {
	modelObj := a.FindDefinition(model)
	if modelObj == nil {
		return false
	}
	appObj := modelObj.App()
	if appObj == nil {
		return false
	}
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
	if modelObj == nil {
		builder.AddError(errors.NotImplemented)
		return
	}
	appObj := modelObj.App()
	if appObj == nil || !appObj.CanBuildURL() {
		builder.AddError(errors.NotImplemented)
		return
	}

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
	if model == nil {
		return nil
	}

	var app = ""
	if len(appName) > 0 {
		app = appName[0]
	}

	var modelTypeName string
	switch m := model.(type) {
	case Model:
		if rv := reflect.ValueOf(m); rv.Kind() == reflect.Ptr && rv.IsNil() {
			return nil
		}
		return m

	case attrs.Definer:
		if rv := reflect.ValueOf(m); rv.Kind() == reflect.Ptr && rv.IsNil() {
			return nil
		}
		if app == "" {
			if djangoApp, ok := djangoapps.GetAppForModel(model); ok {
				app = djangoApp.Name()
			}
		}

		cType := contenttypes.NewContentType(m)
		if app == "" {
			app = cType.AppLabel()
		}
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
			"FindDefinition requires a model of type attrs.Definer, Model, contenttypes.GenericContentType, or string, got %T",
			model,
		))
	}

	if app != "" {
		appNode, ok := a.apps.Get(app)
		if !ok {
			goto slowFind
		}

		if m, ok := appNode.modelsByType.Get(modelTypeName); ok {
			return m
		}

		if m, ok := appNode.modelsByName[modelTypeName]; ok {
			return m
		}

		if len(appName) > 0 {
			return nil
		}
	}

slowFind:
	for head := a.apps.Front(); head != nil; head = head.Next() {
		var appNode = head.Value

		if m, ok := appNode.modelsByType.Get(modelTypeName); ok {
			return m
		}

		if m, ok := appNode.modelsByName[modelTypeName]; ok {
			return m
		}
	}

	return nil
}
