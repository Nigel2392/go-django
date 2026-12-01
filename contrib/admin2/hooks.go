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
	hookString[T any]        string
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
	HOOK_ADMIN_INIT             hookString[HookAdminInitialized]     = "core:initialized"      // [HookAdminInitialized]
	HOOK_ADMIN_CHECK            hookString[HookAdminCheck]           = "core:checks"           // [HookAdminCheck]
	HOOK_ADMIN_ROUTE            hookString[HookAdminRoute]           = "core:route"            // [HookAdminRoute]
	HOOK_ADMIN_ROUTE_CONTEXT    hookString[HookAdminRouteContext]    = "core:route_context"    // [HookAdminRouteContext]
	HOOK_ADMIN_APP_REGISTERED   hookString[HookAdminAppRegistered]   = "core:app_registered"   // [HookAdminAppRegistered]
	HOOK_ADMIN_MODEL_REGISTERED hookString[HookAdminModelRegistered] = "core:model_registered" // [HookAdminModelRegistered]
	HOOK_TPL_MAIN_MENU          hookString[HookTemplateMainMenu]     = "tpl:main_menu"         // [HookTemplateMainMenu]
	HOOK_TPL_FOOTER_MENU        hookString[HookTemplateFooterMenu]   = "tpl:footer_menu"       // [HookTemplateFooterMenu]
	HOOK_TPL_MEDIA              hookString[HookTemplateMedia]        = "tpl:media"             // [HookTemplateMedia]
)

func hookName[T ~string](name T) string {
	return fmt.Sprintf("admin2:hooks:%s", name)
}

func (h hookString[T]) Iter(yield func(T) bool) {
	_, i := goldcrest.GetIter[T](hookName(h))
	i(yield)
}

func (h hookString[T]) RegisterHook(ordering int, fn T) {
	goldcrest.Register(hookName(h), ordering, fn)
}
