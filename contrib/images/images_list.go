package images

import (
	"github.com/Nigel2392/go-django/contrib/admin/searches"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/views/list"
)

var _ list.StringRenderer = &SearchComponent{}

type SearchComponent struct {
	View    *searches.BoundSearchView
	Objects []attrs.Definer
}

func (c *SearchComponent) Media() media.Media {
	var m = media.NewMedia()
	m.AddCSS(media.CSS(django.Static("images/css/admin.css")))
	return m
}

func (c *SearchComponent) Render() string {
	var context = ctx.RequestContext(c.View.R)
	context.Set("view", c.View)
	context.Set("instances", c.Objects)
	var html, err = tpl.Render(context, "images/image_search_list.tmpl")
	if err != nil {
		logger.Errorf(c.View.R.Context(), "Failed to render image search list template: %v", err)
		assert.Fail("Failed to render image search list template: %v", err)
	}
	return string(html)
}

//
//	type ImageListComponent struct {
//		R         *http.Request
//		AdminSite *admin.AdminApplication
//		App       *admin.AppDefinition
//		Model     *admin.ModelDefinition
//		Results   []attrs.Definer
//	}
//
//	func (c *ImageListComponent) Media() media.Media {
//		var m = media.NewMedia()
//		m.AddCSS(media.CSS(django.Static("images/css/admin.css")))
//		return m
//	}
//
//	func (c *ImageListComponent) Render() string {
//		var context = ctx.RequestContext(c.R)
//		context.Set("view", c)
//		context.Set("instances", c.Results)
//		context.Set("admin_site", c.AdminSite)
//		context.Set("app", c.App)
//		context.Set("model", c.Model)
//		var html, err = tpl.Render(context, "images/image_list.tmpl")
//		if err != nil {
//			logger.Errorf("Failed to render image list template: %v", err)
//			assert.Fail("Failed to render image list template: %v", err)
//		}
//		return string(html)
//	}
//
