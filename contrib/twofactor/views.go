package twofactor

import (
	"context"
	"errors"
	"net/http"

	"github.com/Nigel2392/go-django/contrib/admin"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/src/core/ctx"
	"github.com/Nigel2392/go-django/src/core/filesystem/tpl"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/core/trans"
	"github.com/Nigel2392/go-django/src/permissions"
	"github.com/Nigel2392/go-django/src/utils/httputils"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/Nigel2392/mux/v2/middleware/sessions"
	"github.com/Nigel2392/rate"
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

func (a *App) markSessionVerified(r *http.Request, userKey string) error {
	var sess = sessions.Retrieve(r)
	if sess == nil {
		return errors.New("twofactor: session middleware not configured")
	}
	if err := sess.RenewToken(); err != nil {
		return err
	}
	sess.Set(sessionKeyVerified, userKey)
	return nil
}

func (a *App) checkRateLimit(r *http.Request, userKey string) error {
	if a.rateLimiter == nil {
		return nil
	}
	if err := a.rateLimiter.Check(r.Context(), userKey); err != nil {
		if errors.Is(err, rate.ErrRateLimit) {
			return errors.New(trans.T(r.Context(), "Too many failed attempts. Please try again later."))
		}
		logger.Errorf("twofactor: rate limit check failed: %v", err)
		return errors.New(trans.T(r.Context(), "Two-factor authentication error"))
	}
	return nil
}

func (a *App) verifyDeviceCode(r *http.Request, userKey, code string) error {
	var primary, fallbacks = a.secretKeys()
	return queries.RunInTransaction(r.Context(), func(txCtx context.Context, newQS queries.ObjectsFunc[*TOTPDevice]) (bool, error) {
		var row, err = newQS(&TOTPDevice{}).
			Filter("UserKey", userKey).
			Get()
		if err != nil {
			return false, errors.New(trans.T(txCtx, "Invalid verification code"))
		}
		var device = row.Object
		if device == nil || !device.Confirmed {
			return false, errors.New(trans.T(txCtx, "Invalid verification code"))
		}

		var secret string
		secret, err = DecryptSecret(primary, fallbacks, device.UserKey, device.Secret)
		if err != nil {
			return false, err
		}

		if step, ok := VerifyTOTP(secret, code, a.now(), device.LastUsedStep); ok {
			device.LastUsedStep = step
			var updated, uErr = newQS(&TOTPDevice{}).
				Select("LastUsedStep", "UpdatedAt").
				Filter("ID", device.ID).
				Filter("LastUsedStep__lt", step).
				Update(device)
			if uErr != nil {
				return false, uErr
			}
			if updated == 0 {
				return false, errors.New(trans.T(txCtx, "Invalid verification code"))
			}
			return true, nil
		}

		if remaining, ok := RedeemRecoveryCode(primary, fallbacks, device.UserKey, device.RecoveryCodes.Data, code); ok {
			var prevCodes = device.RecoveryCodes
			device.RecoveryCodes = drivers.JSON[[]string]{Data: remaining}
			var updated, uErr = newQS(&TOTPDevice{}).
				Select("RecoveryCodes", "UpdatedAt").
				Filter("ID", device.ID).
				Filter("RecoveryCodes", prevCodes).
				Update(device)
			if uErr != nil {
				return false, uErr
			}
			if updated == 0 {
				return false, errors.New(trans.T(txCtx, "Invalid verification code"))
			}
			return true, nil
		}

		return false, errors.New(trans.T(txCtx, "Invalid verification code"))
	})
}

func (a *App) verifyHandler(w http.ResponseWriter, r *http.Request) {
	var adm, _, userKey, ok = a.requireAdminAuth(w, r)
	if !ok {
		return
	}

	var next = httputils.SanitizeRedirectURL(r.URL.Query().Get("_next"), adm.Reverse("home"))
	if IsSessionVerified(r, userKey) {
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}

	var device, err = DeviceForUser(r.Context(), userKey)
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
		GetFormFn: func(req *http.Request) *CodeForm {
			return newCodeForm(
				req,
				trans.S("Verification code"),
				trans.S("Enter the 6-digit code from your authenticator app or a recovery code"),
			)
		},
		ValidFn: func(req *http.Request, form *CodeForm) error {
			if err := a.checkRateLimit(req, userKey); err != nil {
				return err
			}
			if err := a.verifyDeviceCode(req, userKey, form.Code()); err != nil {
				return err
			}
			if a.rateLimiter != nil {
				_ = a.rateLimiter.Reset(req.Context(), userKey)
			}
			return a.markSessionVerified(req, userKey)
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

	var device, err = DeviceForUser(r.Context(), userKey)
	if err != nil {
		logger.Errorf("twofactor: failed to load device: %v", err)
		http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
		return
	}

	// Protect already-enrolled users: require an active 2FA-verified session before viewing management page.
	if device != nil && device.Confirmed {
		if !IsSessionVerified(r, userKey) {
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

	var primary, fallbacks = a.secretKeys()
	var plainSecret string
	if device == nil {
		plainSecret, err = GenerateSecret()
		if err != nil {
			logger.Errorf("twofactor: generate secret: %v", err)
			http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
			return
		}
		var encSecret, encErr = EncryptSecret(primary, userKey, plainSecret)
		if encErr != nil {
			logger.Errorf("twofactor: encrypt secret: %v", encErr)
			http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
			return
		}
		device = &TOTPDevice{
			UserKey:   userKey,
			Secret:    encSecret,
			Confirmed: false,
		}
		device, err = queries.GetQuerySet(&TOTPDevice{}).
			WithContext(r.Context()).
			Create(device)
		if err != nil {
			// Handle concurrent initial setup requests racing on the unique UserKey index.
			var existing, fetchErr = DeviceForUser(r.Context(), userKey)
			if fetchErr != nil || existing == nil {
				logger.Errorf("twofactor: create pending device: %v", err)
				http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
				return
			}
			if existing.Confirmed {
				http.Redirect(w, r, withNextParam(adm.Reverse(RouteVerify), adm.Reverse(RouteSetup)), http.StatusSeeOther)
				return
			}
			device = existing
			plainSecret, err = DecryptSecret(primary, fallbacks, userKey, device.Secret)
			if err != nil {
				logger.Errorf("twofactor: decrypt pending secret: %v", err)
				http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
				return
			}
		}
	} else {
		plainSecret, err = DecryptSecret(primary, fallbacks, userKey, device.Secret)
		if err != nil {
			logger.Errorf("twofactor: decrypt pending secret: %v", err)
			http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
			return
		}
	}

	var uri = ProvisioningURI(a.issuer, a.UserLabel(r.Context(), user), plainSecret)
	var generatedCodes []string

	var handler = &views.FormView[*CodeForm]{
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
		GetFormFn: func(req *http.Request) *CodeForm {
			return newCodeForm(
				req,
				trans.S("Authenticator code"),
				trans.S("Enter the 6-digit code generated by your authenticator app to confirm setup"),
			)
		},
		ValidFn: func(req *http.Request, form *CodeForm) error {
			if err := a.checkRateLimit(req, userKey); err != nil {
				return err
			}

			var codes []string
			var txErr = queries.RunInTransaction(req.Context(), func(txCtx context.Context, newQS queries.ObjectsFunc[*TOTPDevice]) (bool, error) {
				var row, err = newQS(&TOTPDevice{}).
					Filter("ID", device.ID).
					Get()
				if err != nil {
					return false, err
				}
				var current = row.Object
				if current.Confirmed {
					return false, errors.New(trans.T(txCtx, "Two-factor authentication is already enabled"))
				}

				var step, valid = VerifyTOTP(plainSecret, form.Code(), a.now(), current.LastUsedStep)
				if !valid {
					return false, errors.New(trans.T(txCtx, "Invalid verification code"))
				}

				var cErr error
				codes, cErr = GenerateRecoveryCodes(recoveryCodeCnt)
				if cErr != nil {
					return false, cErr
				}
				var hashed = make([]string, len(codes))
				for i, code := range codes {
					hashed[i] = HashRecoveryCode(primary, userKey, code)
				}

				current.Confirmed = true
				current.LastUsedStep = step
				current.RecoveryCodes = drivers.JSON[[]string]{Data: hashed}
				var updated, uErr = newQS(&TOTPDevice{}).
					Select("Confirmed", "LastUsedStep", "RecoveryCodes", "UpdatedAt").
					Filter("ID", current.ID).
					Filter("Confirmed", false).
					Update(current)
				if uErr != nil {
					return false, uErr
				}
				if updated == 0 {
					return false, errors.New(trans.T(txCtx, "Two-factor authentication is already enabled"))
				}
				return true, nil
			})
			if txErr != nil {
				return txErr
			}

			if a.rateLimiter != nil {
				_ = a.rateLimiter.Reset(req.Context(), userKey)
			}
			if err := a.markSessionVerified(req, userKey); err != nil {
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

	var device, err = DeviceForUser(r.Context(), userKey)
	if err != nil {
		logger.Errorf("twofactor: failed to load device: %v", err)
		http.Error(w, trans.T(r.Context(), "Two-factor authentication error"), http.StatusInternalServerError)
		return
	}
	if device == nil || !device.Confirmed {
		http.Redirect(w, r, adm.Reverse("home"), http.StatusSeeOther)
		return
	}
	if !IsSessionVerified(r, userKey) {
		http.Redirect(w, r, withNextParam(adm.Reverse(RouteVerify), adm.Reverse(RouteDisable)), http.StatusSeeOther)
		return
	}

	var handler = &views.FormView[*CodeForm]{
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
		GetFormFn: func(req *http.Request) *CodeForm {
			return newCodeForm(
				req,
				trans.S("Verification code"),
				trans.S("Enter your current 6-digit code or a recovery code to disable two-factor authentication"),
			)
		},
		ValidFn: func(req *http.Request, form *CodeForm) error {
			if err := a.checkRateLimit(req, userKey); err != nil {
				return err
			}
			if err := a.verifyDeviceCode(req, userKey, form.Code()); err != nil {
				return err
			}
			if a.rateLimiter != nil {
				_ = a.rateLimiter.Reset(req.Context(), userKey)
			}
			if _, err := queries.GetQuerySet(&TOTPDevice{}).
				WithContext(req.Context()).
				Filter("ID", device.ID).
				Delete(); err != nil {
				return err
			}
			ClearSession(req)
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
