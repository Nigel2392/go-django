package admin

import (
	"fmt"
	"net/http"
	"net/url"
	"sync"

	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	"github.com/Nigel2392/go-django/internal/forms"
	"github.com/Nigel2392/go-django/src/core"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
)

type LoginForm interface {
	forms.Form
	SetRequest(req *http.Request)
	Login() error
}

type Authentication interface {
	Logout(r *http.Request) error
}

type LoginViewAuthentication interface {
	Authentication
	HandleLogin(w http.ResponseWriter, r *http.Request)
}

type LoginFormAuthentication interface {
	Authentication
	FormLogin(r *http.Request) LoginForm
}

type FormAuthentication[T LoginForm] struct {
	LoginForm   func(r *http.Request) T
	LogoutFn    func(r *http.Request) error
	URLBuilders httputils.URLBuilders
}

func (a FormAuthentication[T]) FormLogin(r *http.Request) LoginForm {
	if a.LoginForm == nil {
		return nil
	}
	return a.LoginForm(r)
}

func (a FormAuthentication[T]) Logout(r *http.Request) error {
	if a.LogoutFn == nil {
		return nil
	}
	return a.LogoutFn(r)
}

func (a FormAuthentication[T]) BuildRouting(m mux.Multiplexer, adminSite *Admin) error {
	if a.URLBuilders == nil {
		return nil
	}
	return httputils.BuildRouting(m, a.URLBuilders, adminSite)
}

type ViewAuthentication struct {
	LoginHandler func(w http.ResponseWriter, r *http.Request)
	LogoutFn     func(r *http.Request) error
	URLBuilders  httputils.URLBuilders
}

func (a ViewAuthentication) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if a.LoginHandler != nil {
		a.LoginHandler(w, r)
	}
}

func (a ViewAuthentication) Logout(r *http.Request) error {
	if a.LogoutFn == nil {
		return nil
	}
	return a.LogoutFn(r)
}

func (a ViewAuthentication) BuildRouting(m mux.Multiplexer, adminSite *Admin) error {
	if a.URLBuilders == nil {
		return nil
	}
	return httputils.BuildRouting(m, a.URLBuilders, adminSite)
}

var (
	_ LoginFormAuthentication = FormAuthentication[LoginForm]{}
	_ LoginViewAuthentication = ViewAuthentication{}

	defaultAuthMu sync.RWMutex
	defaultAuth   Authentication
)

func ConfigureAuthentication(auth Authentication) {
	if auth != nil {
		switch auth.(type) {
		case LoginViewAuthentication, LoginFormAuthentication:
		default:
			panic(fmt.Sprintf(
				"Authentication is not of type LoginViewAuthentication or LoginFormAuthentication: %T",
				auth,
			))
		}
	}

	defaultAuthMu.Lock()
	defaultAuth = auth
	defaultAuthMu.Unlock()
}

func DefaultAuthentication() Authentication {
	defaultAuthMu.RLock()
	auth := defaultAuth
	defaultAuthMu.RUnlock()
	return auth
}

type auth struct {
	Authentication
	admin  *Admin
	handle http.Handler
}

func newAuth(admin *Admin, authenticate Authentication) *auth {
	var a = new(auth{
		Authentication: authenticate,
		admin:          admin,
	})

	switch handle := a.Authentication.(type) {
	case LoginViewAuthentication:
		a.handle = http.HandlerFunc(handle.HandleLogin)
	case LoginFormAuthentication:
		a.handle = http.HandlerFunc(a._loginHandlerView)
	default:
		panic(fmt.Sprintf(
			"Authentication is not of type LoginViewAuthentication or LoginFormAuthentication: %T",
			a.Authentication,
		))
	}

	return a
}

func (a *auth) authenticatedMiddleware(next http.Handler) http.Handler {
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

		if !permissions.HasPermission(req, a.admin.Permission(PERM_ACCESS_ADMIN)) {
			logger.Warnf(req.Context(),

				"User \"%s\" tried to access %q without permission",
				attrs.ToString(user), a.admin.name,
			)
			a.admin.Redirects.Login(w, req, req.URL.Path)
			return
		}

	serveAdmin:
		for hook := range HOOK_ADMIN_AUTH_CHECK.Iter {
			if !hook(a.admin, w, req) {
				return
			}
		}
		next.ServeHTTP(w, req)
	})
}

func (a *auth) LogInHandler(w http.ResponseWriter, r *http.Request) {

	// Check if the user is already authenticated
	var user = authentication.Retrieve(r)
	// Sanitize the _next query parameter to prevent open redirects after login.
	var next = httputils.SanitizeRedirectURL(r.URL.Query().Get("_next"))
	if user != nil && user.IsAuthenticated() {
		// See if the user already has permissions to access the admin interface
		if user.IsAdmin() || permissions.HasPermission(r, a.admin.Permission(PERM_ACCESS_ADMIN)) {
			if next == "" {
				next = a.admin.Reverse("home")
			}
			http.Redirect(
				w, r, next,
				http.StatusSeeOther,
			)
			return
		}

		// If the user is not an admin, but is authenticated, redirect to the relogin page
		// and pass the next URL as a query parameter
		var nextTarget = next
		if nextTarget == "" {
			nextTarget = r.URL.Path
		}
		a.admin.Redirects.Login(w, r, nextTarget)
		return
	}

	a.handle.ServeHTTP(w, r)
}

func (a *auth) ReLogInHandler(w http.ResponseWriter, req *http.Request) {
	var user = authentication.Retrieve(req)
	// Sanitize the _next query parameter to prevent open redirects after re-login.
	var next = httputils.SanitizeRedirectURL(req.URL.Query().Get("_next"))

	if user == nil || !user.IsAuthenticated() {
		autherrors.Fail(
			http.StatusUnauthorized,
			trans.T(req.Context(), "You need to login"),
			next,
		)
		return
	}

	if user.IsAuthenticated() && user.IsAdmin() {
		if next == "" {
			next = a.admin.Reverse("home")
		}
		http.Redirect(w, req, next, http.StatusSeeOther)
		return
	}

	var context = ctx.RequestContext(req)
	if next != "" {
		context.Set("_next", next)
	}

	tpl.FRender(
		w, context,
		a.admin.name, "admin/views/auth/relogin.tmpl",
	)
}

func (a *auth) LogoutHandler(w http.ResponseWriter, req *http.Request) {
	// Sanitize the _next query parameter and fall back to the login URL to prevent open redirects on logout.
	var redirectURL = httputils.SanitizeRedirectURL(req.URL.Query().Get("_next"), a.admin.Reverse("login"))

	var user = authentication.Retrieve(req)
	if user == nil || !user.IsAuthenticated() {
		autherrors.Fail(http.StatusUnauthorized, "You are already logged out", redirectURL)
	}

	if err := a.Logout(req); err != nil {
		except.Fail(
			http.StatusInternalServerError,
			trans.T(req.Context(), "Failed to logout due to unexpected error"),
		)
		return
	}

	http.Redirect(
		w, req,
		redirectURL,
		http.StatusSeeOther,
	)
}

func (a *auth) _loginHandlerView(w http.ResponseWriter, r *http.Request) {
	var handler = &views.FormView[LoginForm]{
		AllowedMethods:  []string{http.MethodGet, http.MethodPost},
		BaseTemplateKey: a.admin.name,
		TemplateName:    "admin/views/auth/login.tmpl",
		GetContextFn: func(req *http.Request) (ctx.Context, error) {
			var context = ctx.RequestContext(req)
			// context.Set("_next", req.URL.Query().Get"_next"t"))
			var loginURL = a.admin.Reverse("login")
			// Sanitize the _next query parameter before forwarding it in the login form action URL to prevent open redirects.
			var nextURL = httputils.SanitizeRedirectURL(req.URL.Query().Get("_next"))
			if nextURL != "" {
				var u, err = url.Parse(loginURL)
				if err != nil {
					goto returnContext
				}

				q := u.Query()
				q.Set("_next", nextURL)
				u.RawQuery = q.Encode()
				loginURL = u.String()
			}

		returnContext:
			context.Set("LoginURL", loginURL)
			return context, nil
		},
		GetFormFn: func(req *http.Request) LoginForm {
			return a.Authentication.(LoginFormAuthentication).FormLogin(
				req,
			)
		},
		InvalidFn: func(req *http.Request, form LoginForm) error {
			core.SIGNAL_LOGIN_FAILED.Send(req.Context(), req)
			return nil
		},
		ValidFn: func(req *http.Request, form LoginForm) error {
			form.SetRequest(req)
			return form.Login()
		},
		SuccessFn: func(w http.ResponseWriter, req *http.Request, form LoginForm) {
			// Sanitize the _next query parameter and fall back to admin home to prevent open redirects after authentication.
			var nextURL = httputils.SanitizeRedirectURL(req.URL.Query().Get("_next"), a.admin.Reverse("home"))

			http.Redirect(w, req, nextURL, http.StatusSeeOther)
		},
	}

	views.Invoke(handler, w, r)
}
