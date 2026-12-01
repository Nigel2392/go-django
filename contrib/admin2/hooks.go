package admin2

import (
	"fmt"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/goldcrest"
	"github.com/Nigel2392/mux/v2"
)

type (
	HookAdminInitialized     = func(*Admin)
	HookAdminCheck           = func(*Admin) []checks.Message
	HookAdminRoute           = func(*Admin, mux.Multiplexer)
	HookAdminRouteContext    = func(*Admin, http.ResponseWriter, *http.Request, http.Handler) (w http.ResponseWriter, r *http.Request, next http.Handler)
	HookAdminAppRegistered   = func(*Admin, App) error
	HookAdminModelRegistered = func(*Admin, App, Model) error
	HookTemplateMainMenu     = func(*http.Request, *Admin, components.Items[menu.MenuItem])
	HookTemplateFooterMenu   = func(*http.Request, *Admin, components.Items[menu.MenuItem])
	HookTemplateMedia        = func(*Admin) media.Media
)

const (
	HOOK_ADMIN_INIT             hook[HookAdminInitialized]     = "core:initialized"      // `admin2:hooks:core:initialized`
	HOOK_ADMIN_CHECK            hook[HookAdminCheck]           = "core:checks"           // `admin2:hooks:core:checks`
	HOOK_ADMIN_ROUTE            hook[HookAdminRoute]           = "core:route"            // `admin2:hooks:core:route`
	HOOK_ADMIN_ROUTE_CONTEXT    hook[HookAdminRouteContext]    = "core:route_context"    // `admin2:hooks:core:route_context`
	HOOK_ADMIN_APP_REGISTERED   hook[HookAdminAppRegistered]   = "core:app_registered"   // `admin2:hooks:core:app_registered`
	HOOK_ADMIN_MODEL_REGISTERED hook[HookAdminModelRegistered] = "core:model_registered" // `admin2:hooks:core:model_registered
	HOOK_TPL_MAIN_MENU          hook[HookTemplateMainMenu]     = "tpl:main_menu"         // `admin2:hooks:tpl:main_menu`
	HOOK_TPL_FOOTER_MENU        hook[HookTemplateFooterMenu]   = "tpl:footer_menu"       // `admin2:hooks:tpl:footer_menu`
	HOOK_TPL_MEDIA              hook[HookTemplateMedia]        = "tpl:media"             // `admin2:hooks:tpl:media`
)

var admin2Hooks = make(goldcrest.HookRegistry)

type hook[T any] string

func hookName[T ~string](name T) string {
	return fmt.Sprintf("admin2:hooks:%s", name)
}

func (h hook[T]) Iter(yield func(T) bool) {
	_, i := admin2Hooks.GetIter[T](hookName(h))
	i(yield)
}

func (h hook[T]) RegisterHook(ordering int, fn T) {
	admin2Hooks.Register(hookName(h), ordering, fn)
}
