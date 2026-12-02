package admin

import (
	"maps"
	"net/http"

	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
)

// The literal routes still expose the captures that admin middleware and views use.
func restoreAdminRouteVars(route *mux.Route, appName, modelName string) {
	route.Preprocess(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			vars := maps.Clone(mux.Vars(r))
			if vars == nil {
				vars = make(mux.Variables, 2)
			}
			vars["app_name"] = append([]string{appName}, vars["app_name"]...)
			if modelName != "" {
				vars["model_name"] = append([]string{modelName}, vars["model_name"]...)
			}
			next.ServeHTTP(w, mux.SetContextVars(r, vars))
		})
	})

	// Mux preprocessing runs on the matched route.
	for _, child := range route.Children {
		childModelName := modelName
		if childModelName == "" {
			childModelName = child.Name
		}
		restoreAdminRouteVars(child, appName, childModelName)
	}
}

func AppMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var vars = mux.Vars(r)
		var appNameSlice = vars["app_name"]
		var appName string
		if len(appNameSlice) == 0 || appNameSlice[0] == "" {
			appName = "admin"
		} else {
			appName = appNameSlice[0]
		}

		var djangoApp, ok = djangoapps.GetAppForName(appName)
		if !ok {
			logger.Errorf(
				"AdminSite.Route.Use: app %q not found in django.Global.Apps, falling back to AdminSite",
				appName,
			)
			djangoApp = AdminSite
		}

		next.ServeHTTP(w, r.WithContext(djangoapps.ContextWithApp(
			r.Context(), djangoApp,
		)))
	})
}

func RequiredMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var user = authentication.Retrieve(req)

		if user == nil || !user.IsAuthenticated() {
			autherrors.Fail(
				http.StatusUnauthorized,
				trans.T(req.Context(), "You need to login"),
				req.URL.Path,
			)
		}

		if user.IsAdmin() {
			goto serveAdmin
		}

		if !permissions.HasPermission(req, "admin:access_admin") {
			logger.Warnf(
				"User \"%s\" tried to access admin without permission",
				attrs.ToString(user),
			)
			ReLogin(w, req, req.URL.Path)
			return
		}

	serveAdmin:
		next.ServeHTTP(w, req)
	})
}
