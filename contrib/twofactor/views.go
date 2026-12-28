package twofactor

import (
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
)

// requireAdminAuth ensures the caller is an authenticated user allowed to enter the admin site.
// Since 2FA routes are mounted before admin's authenticatedMiddleware, each handler enforces this itself.
func (a *App) requireAdminAuth(w http.ResponseWriter, r *http.Request) (*admin.Admin, authentication.User, string, bool) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")

	var adm = admin.AdminFromContext(r.Context())
	if adm == nil {
		http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
		return nil, nil, "", false
	}

	var user = authentication.Retrieve(r)
	var next = httputils.SanitizeRedirectURL(r.URL.Query().Get("_next"))
	if user == nil || !user.IsAuthenticated() {
		var loginTarget = next
		if loginTarget == "" {
			loginTarget = r.URL.RequestURI()
		}
		http.Redirect(w, r, withNextParam(adm.Reverse("login"), loginTarget), http.StatusFound)
		return nil, nil, "", false
	}

	if !user.IsAdmin() && !permissions.HasPermission(r, adm.Permission(admin.PERM_ACCESS_ADMIN)) {
		var target = next
		if target == "" {
			target = r.URL.Path
		}
		adm.Redirects.Login(w, r, target)
		return nil, nil, "", false
	}

	var userKey, err = a.UserKey(r.Context(), user)
	if err != nil {
		logger.Errorf("twofactor: failed to resolve user key: %v", err)
		http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
		return nil, nil, "", false
	}

	return adm, user, userKey, true
}

func (a *App) verifyHandler(w http.ResponseWriter, r *http.Request) {
	var adm, _, userKey, ok = a.requireAdminAuth(w, r)
	if !ok {
		return
	}

	var scope = adm.Name()
	var next = httputils.SanitizeRedirectURL(r.URL.Query().Get("_next"), adm.Reverse("home"))
	if IsSessionVerified(r, scope, userKey) {
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}

	var device, err = DeviceForUser(r.Context(), scope, userKey)
	if err != nil {
		logger.Errorf("twofactor: failed to load device: %v", err)
		http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
		return
	}
	if device == nil || !device.Confirmed {
		if a.EnforceAdmin {
			var rawNext = httputils.SanitizeRedirectURL(r.URL.Query().Get("_next"))
			http.Redirect(w, r, withNextParam(adm.Reverse(RouteSetup), rawNext), http.StatusSeeOther)
		} else {
			http.Redirect(w, r, next, http.StatusSeeOther)
		}
		return
	}

	var handler = &views.FormView[*CodeForm]{
		BaseView: views.BaseView{
			AllowedMethods:  []string{http.MethodGet, http.MethodPost},
			BaseTemplateKey: templateKey(adm),
			TemplateName:    "twofactor/verify.tmpl",
			GetContextFn: func(req *http.Request) (ctx.Context, error) {
				var c = ctx.RequestContext(req)
				var rawNext = httputils.SanitizeRedirectURL(req.URL.Query().Get("_next"))
				c.Set("ActionURL", withNextParam(adm.Reverse(RouteVerify), rawNext))
				c.Set("LogoutURL", withNextParam(adm.Reverse("logout"), adm.Reverse("login")))
				return c, nil
			},
		},
		GetFormFn: func(req *http.Request) *CodeForm {
			return newCodeForm(
				req,
				trans.S("Verification code"),
				trans.S("Enter the 6-digit code from your authenticator app or a recovery code"),
			)
		},
		ValidFn: func(req *http.Request, form *CodeForm) error {
			if err := a.VerifyCode(req.Context(), scope, userKey, form.Code()); err != nil {
				return err
			}
			return MarkSessionVerified(req, scope, userKey)
		},
		SuccessFn: func(w http.ResponseWriter, req *http.Request, _ *CodeForm) {
			var target = httputils.SanitizeRedirectURL(req.URL.Query().Get("_next"), adm.Reverse("home"))
			http.Redirect(w, req, target, http.StatusSeeOther)
		},
	}

	views.Invoke(handler, w, r)
}

func (a *App) setupHandler(w http.ResponseWriter, r *http.Request) {
	var adm, user, userKey, ok = a.requireAdminAuth(w, r)
	if !ok {
		return
	}

	var scope = adm.Name()
	var device, plainSecret, err = a.BeginSetup(r.Context(), scope, userKey)
	if err != nil {
		logger.Errorf("twofactor: begin setup: %v", err)
		http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
		return
	}

	// Protect already-enrolled users: require an active 2FA-verified session before viewing management page.
	if device != nil && device.Confirmed {
		if !IsSessionVerified(r, scope, userKey) {
			http.Redirect(w, r, withNextParam(adm.Reverse(RouteVerify), adm.Reverse(RouteSetup)), http.StatusSeeOther)
			return
		}
		var c = adm.NewContext(r, nil)
		c.SetPage(admin.PageOptions{
			TitleFn:    trans.S("Two-Factor Authentication"),
			SubtitleFn: trans.S("Manage two-factor authentication for your account"),
			BreadCrumbs: []admin.BreadCrumb{
				{Title: trans.T(r.Context(), "Home"), URL: adm.Reverse("home")},
				{Title: trans.T(r.Context(), "Two-Factor Authentication")},
			},
		})
		c.Set("RecoveryCodesRemaining", len(device.RecoveryCodes.Data))
		c.Set("DisableURL", adm.Reverse(RouteDisable))
		c.Set("HomeURL", adm.Reverse("home"))
		if err := tpl.FRender(w, c, templateKey(adm), "twofactor/manage.tmpl"); err != nil {
			logger.Errorf("twofactor: render manage template: %v", err)
			http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
		}
		return
	}

	var uri = ProvisioningURI(a.issuer, a.UserLabel(r.Context(), user), plainSecret)
	var generatedCodes []string

	var handler = &views.FormView[*CodeForm]{
		BaseView: views.BaseView{
			AllowedMethods:  []string{http.MethodGet, http.MethodPost},
			BaseTemplateKey: templateKey(adm),
			TemplateName:    "twofactor/setup.tmpl",
			GetContextFn: func(req *http.Request) (ctx.Context, error) {
				var c = ctx.RequestContext(req)
				var rawNext = httputils.SanitizeRedirectURL(req.URL.Query().Get("_next"))
				c.Set("ActionURL", withNextParam(adm.Reverse(RouteSetup), rawNext))
				c.Set("Secret", FormatSecret(plainSecret))
				c.Set("ProvisioningURI", uri)
				if a.qrCodeFn != nil {
					c.Set("QRCodeHTML", a.qrCodeFn(uri))
				}
				c.Set("LogoutURL", withNextParam(adm.Reverse("logout"), adm.Reverse("login")))
				if !a.EnforceAdmin {
					c.Set("CancelURL", adm.Reverse("home"))
				}
				return c, nil
			},
		},
		GetFormFn: func(req *http.Request) *CodeForm {
			return newCodeForm(
				req,
				trans.S("Authenticator code"),
				trans.S("Enter the 6-digit code generated by your authenticator app to confirm setup"),
			)
		},
		ValidFn: func(req *http.Request, form *CodeForm) error {
			var codes, cErr = a.ConfirmSetup(req.Context(), scope, userKey, form.Code())
			if cErr != nil {
				return cErr
			}
			if err := MarkSessionVerified(req, scope, userKey); err != nil {
				return err
			}
			generatedCodes = codes
			return nil
		},
		SuccessFn: func(w http.ResponseWriter, req *http.Request, _ *CodeForm) {
			var c = ctx.RequestContext(req)
			c.Set("RecoveryCodes", generatedCodes)
			c.Set("ContinueURL", httputils.SanitizeRedirectURL(req.URL.Query().Get("_next"), adm.Reverse("home")))
			if err := tpl.FRender(w, c, templateKey(adm), "twofactor/recovery_codes.tmpl"); err != nil {
				logger.Errorf("twofactor: render recovery codes template: %v", err)
				http.Error(w, trans.T(req.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
			}
		},
	}

	views.Invoke(handler, w, r)
}

func (a *App) disableHandler(w http.ResponseWriter, r *http.Request) {
	var adm, _, userKey, ok = a.requireAdminAuth(w, r)
	if !ok {
		return
	}

	var scope = adm.Name()
	var device, err = DeviceForUser(r.Context(), scope, userKey)
	if err != nil {
		logger.Errorf("twofactor: failed to load device: %v", err)
		http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
		return
	}
	if device == nil || !device.Confirmed {
		http.Redirect(w, r, adm.Reverse("home"), http.StatusSeeOther)
		return
	}
	if !IsSessionVerified(r, scope, userKey) {
		http.Redirect(w, r, withNextParam(adm.Reverse(RouteVerify), adm.Reverse(RouteDisable)), http.StatusSeeOther)
		return
	}

	var handler = &views.FormView[*CodeForm]{
		BaseView: views.BaseView{
			AllowedMethods:  []string{http.MethodGet, http.MethodPost},
			BaseTemplateKey: templateKey(adm),
			TemplateName:    "twofactor/disable.tmpl",
			GetContextFn: func(req *http.Request) (ctx.Context, error) {
				var c = adm.NewContext(req, nil)
				c.SetPage(admin.PageOptions{
					TitleFn:    trans.S("Disable Two-Factor Authentication"),
					SubtitleFn: trans.S("Confirm your code to remove two-factor authentication"),
					BreadCrumbs: []admin.BreadCrumb{
						{Title: trans.T(req.Context(), "Home"), URL: adm.Reverse("home")},
						{Title: trans.T(req.Context(), "Two-Factor Authentication"), URL: adm.Reverse(RouteSetup)},
						{Title: trans.T(req.Context(), "Disable")},
					},
				})
				c.Set("ActionURL", adm.Reverse(RouteDisable))
				c.Set("CancelURL", adm.Reverse(RouteSetup))
				return c, nil
			},
		},
		GetFormFn: func(req *http.Request) *CodeForm {
			return newCodeForm(
				req,
				trans.S("Verification code"),
				trans.S("Enter your current 6-digit code or a recovery code to disable two-factor authentication"),
			)
		},
		ValidFn: func(req *http.Request, form *CodeForm) error {
			if err := a.Disable(req.Context(), scope, userKey, form.Code()); err != nil {
				return err
			}
			ClearSession(req, scope)
			return nil
		},
		SuccessFn: func(w http.ResponseWriter, req *http.Request, _ *CodeForm) {
			if a.EnforceAdmin {
				http.Redirect(w, req, adm.Reverse(RouteSetup), http.StatusSeeOther)
				return
			}
			http.Redirect(w, req, adm.Reverse("home"), http.StatusSeeOther)
		},
	}

	views.Invoke(handler, w, r)
}
