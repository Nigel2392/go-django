package admin

import (
	"fmt"
	"iter"
	"net/http"
	"strings"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/goldcrest"
	"github.com/Nigel2392/mux/v2"
)

type Hook[T any] = hook[T]

type (
	HookAdminInitialized      = func(*Admin)
	HookAdminCheck            = func(*Admin) []checks.Message
	HookAdminRoute            = func(*Admin, mux.Multiplexer)
	HookAdminAuthRoute        = func(*Admin) httputils.URLBuilders
	HookAdminAuthCheck        = func(*Admin, http.ResponseWriter, *http.Request) bool
	HookAdminRouteContext     = func(*Admin, http.ResponseWriter, *http.Request, http.Handler) (w http.ResponseWriter, r *http.Request, next http.Handler)
	HookAdminAppRegistered    = func(*Admin, App) error
	HookAdminModelRegistered  = func(*Admin, App, Model) error
	HookHomeBreadcrumbs       = func(*http.Request, *Admin, []BreadCrumb) []BreadCrumb
	HookHomeActions           = func(*http.Request, *Admin, []Action) []Action
	HookHomeComponents        = func(*http.Request, *Admin) AdminPageComponent
	HookHomeDisplayPanels     = func(*http.Request, *Admin) []DisplayPanel
	HookPageBreadCrumbs       = func(*Admin, *http.Request) []BreadCrumb
	HookPageActions           = func(*Admin, *http.Request) []Action
	HookTemplateAppMenu       = func(*Admin, *http.Request, App) []menu.MenuItem
	HookTemplateAppComponents = func(*Admin, *http.Request, App) AdminPageComponent
	HookTemplateMainMenu      = func(*Admin, *http.Request, components.Items[menu.MenuItem])
	HookTemplateFooterMenu    = func(*Admin, *http.Request, components.Items[menu.MenuItem])
	HookTemplateMedia         = func(*Admin, *http.Request) media.Media
	HookModelAdd              = func(*Admin, *http.Request, Model, attrs.Definer)
	HookModelEdit             = func(*Admin, *http.Request, Model, attrs.Definer)
	HookModelDelete           = func(*Admin, *http.Request, Model, []attrs.Definer)
)

const (
	HOOK_ADMIN_INIT             hook[HookAdminInitialized]      = "core:initialized"         // `admin:hooks:core:initialized`
	HOOK_ADMIN_CHECK            hook[HookAdminCheck]            = "core:checks"              // `admin:hooks:core:checks`
	HOOK_ADMIN_ROUTE            hook[HookAdminRoute]            = "core:route"               // `admin:hooks:core:route`
	HOOK_ADMIN_AUTH_ROUTE       hook[HookAdminAuthRoute]        = "core:auth:route"          // `admin:hooks:core:auth:route`
	HOOK_ADMIN_AUTH_CHECK       hook[HookAdminAuthCheck]        = "core:auth:check"          // `admin:hooks:core:auth:check`
	HOOK_ADMIN_ROUTE_CONTEXT    hook[HookAdminRouteContext]     = "core:route_context"       // `admin:hooks:core:route_context`
	HOOK_ADMIN_APP_REGISTERED   hook[HookAdminAppRegistered]    = "core:app_registered"      // `admin:hooks:core:app_registered`
	HOOK_ADMIN_MODEL_REGISTERED hook[HookAdminModelRegistered]  = "core:model_registered"    // `admin:hooks:core:model_registered`
	HOOK_PAGE_BREADCRUMBS       hook[HookPageBreadCrumbs]       = "context:page:breadcrumbs" // `admin:hooks:context:page:breadcrumbs`
	HOOK_PAGE_ACTIONS           hook[HookPageActions]           = "context:page:actions"     // `admin:hooks:context:page:actions`
	HOOK_HOME_BREADCRUMBS       hook[HookHomeBreadcrumbs]       = "home:page:breadcrumbs"    // `admin:hooks:home:page:breadcrumbs`
	HOOK_HOME_ACTIONS           hook[HookHomeActions]           = "home:page:actions"        // `admin:hooks:home:page:actions`
	HOOK_HOME_COMPONENTS        hook[HookHomeComponents]        = "home:page:components"     // `admin:hooks:home:page:components`
	HOOK_HOME_DISPLAY_PANELS    hook[HookHomeDisplayPanels]     = "home:page:display_panels" // `admin:hooks:home:page:display_panels`
	HOOK_TPL_APP_MENU           hook[HookTemplateAppMenu]       = "tpl:app:menu"             // `admin:hooks:tpl:app:menu:...` [VARIABLE]
	HOOK_TPL_APP_COMPONENTS     hook[HookTemplateAppComponents] = "tpl:app:components"       // `admin:hooks:tpl:app:components:...` [VARIABLE]
	HOOK_TPL_MAIN_MENU          hook[HookTemplateMainMenu]      = "tpl:main_menu"            // `admin:hooks:tpl:main_menu`
	HOOK_TPL_FOOTER_MENU        hook[HookTemplateFooterMenu]    = "tpl:footer_menu"          // `admin:hooks:tpl:footer_menu`
	HOOK_TPL_MEDIA              hook[HookTemplateMedia]         = "tpl:media"                // `admin:hooks:tpl:media`
	HOOK_MODEL_ADD              hook[HookModelAdd]              = "model:add"                // `admin:hooks:model:add`
	HOOK_MODEL_EDIT             hook[HookModelEdit]             = "model:edit"               // `admin:hooks:model:edit`
	HOOK_MODEL_DELETE           hook[HookModelDelete]           = "model:delete"             // `admin:hooks:model:delete`
)

var adminHooks = make(goldcrest.HookRegistry)

type hook[T any] string

func variableHook[T any](h hook[T], extra ...string) hook[T] {
	return hook[T](strings.Join(append([]string{string(h)}, extra...), ":"))
}

func hookName[T ~string](name T) string {
	return fmt.Sprintf("admin:hooks:%s", name)
}

func (h hook[T]) RegisterHook(ordering int, fn T) {
	adminHooks.Register(hookName(h), ordering, fn)
}

func (h hook[T]) RegisterVariableHook(extra []string, ordering int, fn T) {
	adminHooks.Register(hookName(variableHook(h, extra...)), ordering, fn)
}

func (h hook[T]) Iter(yield func(T) bool) {
	_, i := adminHooks.GetIter[T](hookName(h))
	i(yield)
}

func (h hook[T]) VariableIter(extra ...string) iter.Seq[T] {
	return variableHook(h, extra...).Iter
}
