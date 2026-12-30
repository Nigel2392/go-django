package admin

import (
	"context"
	"html/template"
	"runtime/debug"
	"slices"

	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/forms/media"
)

func sortComponents[T interface{ Ordering() int }](components []T) []T {
	slices.SortStableFunc(components, func(i, j T) int {
		if i.Ordering() < j.Ordering() {
			return -1
		} else if i.Ordering() > j.Ordering() {
			return 1
		}
		return 0
	})
	return components
}

// AdminPageComponent is an interface for custom page components
//
// It allows for custom page components to be added to the page
// dynamically. The ordering of the components is determined by the
// Ordering method.
type AdminPageComponent interface {
	HTML() template.HTML
	Ordering() int
	Media() media.Media
}

type componentWrapper struct {
	AdminPageComponent
}

func (c *componentWrapper) HTML() template.HTML {
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf(context.Background(),

				"Recovered from panic in AdminPageComponent: %v\n%s", r, debug.Stack())
		}
	}()
	return c.AdminPageComponent.HTML()
}
