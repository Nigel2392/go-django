package admin2

import (
	"fmt"
	"iter"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin/components"
	"github.com/Nigel2392/go-django/contrib/admin/components/menu"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/forms/media"
	"github.com/Nigel2392/goldcrest"
	"github.com/Nigel2392/mux/v2"
)

type (
	hookString               string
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
	ADMIN_INIT             hookString = "initialized"      // [HookAdminInitialized]
	ADMIN_CHECK            hookString = "checks"           // [HookAdminCheck]
	ADMIN_ROUTE            hookString = "route"            // [HookAdminRoute]
	ADMIN_ROUTE_CONTEXT    hookString = "route_context"    // [HookAdminRouteContext]
	ADMIN_APP_REGISTERED   hookString = "app_registered"   // [HookAdminAppRegistered]
	ADMIN_MODEL_REGISTERED hookString = "model_registered" // [HookAdminModelRegistered]
	ADMIN_TPL_MAIN_MENU    hookString = "tpl:main_menu"    // [HookTemplateMainMenu]
	ADMIN_TPL_FOOTER_MENU  hookString = "tpl:footer_menu"  // [HookTemplateFooterMenu]
	ADMIN_TPL_MEDIA        hookString = "tpl:media"        // [HookTemplateMedia]
)

func hookName(name hookString) string {
	return fmt.Sprintf("admin2:hooks:%s", name)
}

func HooksOf[T any](name hookString) iter.Seq[T] {
	_, i := goldcrest.GetIter[T](hookName(name))
	return i
}
