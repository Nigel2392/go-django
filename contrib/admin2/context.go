package admin2

import (
	"context"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/a-h/templ"
	"github.com/justinas/nosurf"
)

type contextKey struct{}

func AdminFromContext(ctx context.Context) *Admin {
	v := ctx.Value(contextKey{})
	if v == nil {
		return nil
	}

	a, ok := v.(*Admin)
	if !ok {
		return nil
	}

	return a
}

var _ ctx.Context = (*adminContext)(nil)
var _ ctx.ContextWithRequest = (*adminContext)(nil)

type BreadCrumb struct {
	Title string
	URL   string
}

type Action struct {
	Icon   string
	Target string
	Title  string
	URL    string
}

type boundSidePanel struct {
	request *http.Request
	icon    func(ctx context.Context) string
	title   func(ctx context.Context) string
	content templ.Component
	media   func() media.Media
}

type PageOptions struct {
	Admin         *Admin
	Request       *http.Request
	TitleFn       func(ctx context.Context) string
	SubtitleFn    func(ctx context.Context) string
	MediaFn       func() media.Media
	BreadCrumbs   []BreadCrumb
	Actions       []Action
	HeaderActions []components.ShowableComponent
	SidePanels    *menu.SidePanels
}

func (p *PageOptions) Title() string {
	if p.TitleFn == nil {
		return ""
	}
	return p.TitleFn(p.Request.Context())
}

func (p *PageOptions) Subtitle() string {
	if p.SubtitleFn == nil {
		return ""
	}
	return p.SubtitleFn(p.Request.Context())
}

func (p *PageOptions) Media() media.Media {
	var media media.Media = media.NewMedia()
	if p.MediaFn != nil {
		media = media.Merge(p.MediaFn())
	}
	for _, panel := range p.GetSidePanels().Panels {
		media = media.Merge(panel.Media())
	}
	return media
}

func (p *PageOptions) GetBreadCrumbs() []BreadCrumb {
	var breadCrumbs = p.BreadCrumbs
	if breadCrumbs == nil {
		breadCrumbs = make([]BreadCrumb, 0)
	}

	for hook := range HOOK_PAGE_BREADCRUMBS.Iter {
		var crumbs = hook(p.Admin, p.Request)
		breadCrumbs = append(breadCrumbs, crumbs...)
	}

	return breadCrumbs
}

func (p *PageOptions) GetActions() []Action {
	var actions = p.Actions
	if actions == nil {
		actions = make([]Action, 0)
	}

	for hook := range HOOK_PAGE_ACTIONS.Iter {
		var acts = hook(p.Admin, p.Request)
		actions = append(actions, acts...)
	}

	return actions
}

func (p *PageOptions) GetSidePanels() *menu.SidePanels {
	var sidePanels = p.SidePanels
	if sidePanels == nil {
		sidePanels = &menu.SidePanels{
			Panels: make([]menu.SidePanel, 0),
		}
	}
	return sidePanels
}

func (p *PageOptions) GetHeaderComponents() []templ.Component {
	var comps = make([]templ.Component, 0, len(p.HeaderActions))
	for _, btn := range p.HeaderActions {
		if btn.IsShown() {
			comps = append(comps, btn)
		}
	}
	return comps
}

type adminContext struct {
	Page    *PageOptions
	Site    *Admin
	request *http.Request
	Context ctx.Context
}

func (a *Admin) NewContext(request *http.Request, context ctx.Context) *adminContext {
	if context == nil {
		context = ctx.RequestContext(request)
	}

	var c = &adminContext{
		Context: context,
		Site:    a,
		request: request,
	}

	return c
}

func (c *adminContext) Get(key string) interface{} {
	switch key {
	case "site", "Site":
		return c.Site
	case "page", "Page":
		return c.Page
	}

	return c.Context.Get(key)
}

func (c *adminContext) Set(key string, value interface{}) {
	if v, ok := value.(ctx.Editor); ok {
		v.EditContext(key, c)
		return
	}

	switch key {
	case "site", "Site":
		c.Site = value.(*Admin)
		return
	case "page", "Page":
		c.Page = value.(*PageOptions)
	}

	c.Context.Set(key, value)
}

func (c *adminContext) Data() map[string]interface{} {
	var data = c.Context.Data()
	if c.Page != nil {
		data["page"] = c.Page
	}
	if c.Site != nil {
		data["site"] = c.Site
	}
	return data
}

func (c *adminContext) SetPage(page PageOptions) {
	page.Admin = c.Site
	c.Page = &page
	c.Page.Request = c.request
}

func (c *adminContext) Request() *http.Request {
	return c.request
}

func (c *adminContext) CsrfToken() string {
	return nosurf.Token(c.request)
}

func (c *adminContext) Clone(values ...interface{}) (ctx.Context, error) {
	var subCopy, _ = c.Context.Clone()
	var copy = &adminContext{
		Page:    c.Page,
		Site:    c.Site,
		request: c.request,
		Context: subCopy,
	}

	var other, err = ctx.TemplateDictFunc(values...)
	if err != nil {
		return nil, errors.Wrap(err, "adminContext")
	}

	for k, v := range other {
		copy.Set(k, v)
	}

	return copy, nil
}
