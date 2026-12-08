package openauth2

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	"github.com/Nigel2392/go-django/contrib/auth/users"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/views"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"golang.org/x/oauth2"
)

const (
	redirectCookieName = "openauth2.redirectURL"
	// Store the OAuth2 CSRF state token in a dedicated cookie for callback verification.
	stateCookieName = "openauth2.oauthState"
)

// isSafeRedirectURL validates that a redirect target is a relative path to prevent open redirect attacks.
func isSafeRedirectURL(raw string) bool {
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '\\' || c < 0x20 || c == 0x7f {
			return false
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return u.Scheme == "" && u.Host == "" && u.Opaque == "" &&
		strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "//")
}

// generateOAuthState creates a cryptographically random state token to protect OAuth2 logins against CSRF.
func generateOAuthState() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		except.Fail(http.StatusInternalServerError, "Failed to generate OAuth2 state")
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// setOAuthStateCookie persists or clears the OAuth2 state token in an HttpOnly SameSite=Lax cookie.
func setOAuthStateCookie(w http.ResponseWriter, r *http.Request, state string, delete bool) {
	var maxAge = 60 * 10 // 10 minutes
	if delete {
		state = ""
		maxAge = -1
	}
	http.SetCookie(w, &http.Cookie{
		Name:     stateCookieName,
		Value:    state,
		Path:     "/auth2",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   r.TLS != nil || r.URL.Scheme == "https",
		SameSite: http.SameSiteLaxMode,
	})
}

// getOAuthStateCookie retrieves the expected OAuth2 state token from the request cookie for callback validation.
func getOAuthStateCookie(r *http.Request) string {
	var cookie, err = r.Cookie(stateCookieName)
	if err != nil || cookie == nil {
		return ""
	}
	return cookie.Value
}

func setCallbackHandlerRedirect(w http.ResponseWriter, redirectURL string, delete bool) {
	var maxAge = -1
	if delete {
		redirectURL = ""
	} else {
		maxAge = 60 * 10 // 10 minutes
	}
	http.SetCookie(w, &http.Cookie{
		Name:     redirectCookieName,
		Value:    redirectURL,
		MaxAge:   maxAge, // 10 minutes
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

func getCallbackHandlerRedirect(r *http.Request) string {
	var cookie, err = r.Cookie(redirectCookieName)
	if err != nil {
		return ""
	}
	if cookie == nil {
		return ""
	}
	return cookie.Value
}

func (oa *OpenAuth2AppConfig) AuthHandler(w http.ResponseWriter, r *http.Request, a *AuthConfig) {
	var user = authentication.Retrieve(r)
	var redirectURL = r.URL.Query().Get(
		"_next",
	)
	// Discard unsafe _next query redirects to prevent open redirects after OAuth2 authentication.
	if !isSafeRedirectURL(redirectURL) {
		redirectURL = ""
	}
	if user != nil && user.IsAuthenticated() {
		if redirectURL == "" {
			redirectURL = "/"
		}
		http.Redirect(
			w, r,
			redirectURL,
			http.StatusSeeOther,
		)
		return
	}

	if redirectURL != "" {
		setCallbackHandlerRedirect(w, redirectURL, false)
	}

	// Handle the authentication logic here
	// Generate a random per-request OAuth2 state when unconfigured and store it in a cookie to prevent login CSRF.
	var state = a.State
	if state == "" {
		state = generateOAuthState()
	}
	setOAuthStateCookie(w, r, state, false)

	var accessType = oauth2.AccessTypeOffline
	if a.AccessType != nil {
		accessType = a.AccessType
	}

	var opts = make([]oauth2.AuthCodeOption, 0)
	opts = append(opts, accessType)

	// Set any extra parameters that may be needed for the provider
	if a.ExtraParams != nil {
		for k, v := range a.ExtraParams {
			opts = append(opts, oauth2.SetAuthURLParam(k, v))
		}
	}

	// Generate the URL for the provider's authentication page
	var oauthURL = a.Oauth2.AuthCodeURL(
		state,
		opts...,
	)
	http.Redirect(w, r, oauthURL, http.StatusFound)
}

func (oa *OpenAuth2AppConfig) CallbackHandler(w http.ResponseWriter, r *http.Request, a *AuthConfig) {
	// Verify the callback state against the cookie in constant time and clear the cookie to block OAuth2 CSRF.
	var state = r.URL.Query().Get("state")
	var expectedState = getOAuthStateCookie(r)
	setOAuthStateCookie(w, r, "", true)
	except.Assert(
		state != "" && expectedState != "" && subtle.ConstantTimeCompare([]byte(state), []byte(expectedState)) == 1,
		http.StatusBadRequest,
		"Invalid or missing OAuth2 state",
	)

	var code = r.URL.Query().Get("code")
	except.Assert(
		code != "", http.StatusBadRequest,
		"Missing code in URL",
	)

	// Exchange the access code for a token
	token, err := a.Oauth2.Exchange(r.Context(), code)
	except.AssertNil(
		err, http.StatusInternalServerError,
		"Failed to exchange code for authentication token",
	)

	if a.DataConfig.DetailsURL == "" {
		logger.Errorf("DataConfig.DetailsURL was not provided, incomplete Oauth2 flow")
		except.Fail(
			http.StatusInternalServerError,
			"Internal server error",
		)
		return
	}

	// Use the token to get the user's data from the provider
	client := a.Oauth2.Client(r.Context(), token)
	resp, err := client.Get(a.DataConfig.DetailsURL)
	except.AssertNil(
		err, http.StatusInternalServerError,
		"Failed to get data from provider",
	)

	defer resp.Body.Close()

	except.Assert(
		resp.StatusCode == http.StatusOK,
		http.StatusInternalServerError,
		"Failed to get data from provider",
	)

	// Scan the response body into the data struct
	data, err := a.ScanContentObject(resp.Body)
	except.AssertNil(
		err, http.StatusInternalServerError,
		"Failed to scan data into struct",
	)

	// Retrieve the identifier from the data struct
	// This is used to identify the user in the database
	identifier, err := a.DataConfig.GetUniqueIdentifier(token, data)
	except.AssertNil(
		err, http.StatusInternalServerError,
		"Failed to get identifier from data struct",
	)

	except.Assert(
		identifier != "",
		http.StatusInternalServerError,
		"Identifier from data struct is empty",
	)

	// Serialize raw data into JSON
	// This is used to store the data in the database
	// on a per- provider basis
	rawData, err := json.Marshal(data)
	except.AssertNil(
		err, http.StatusInternalServerError,
		"Failed to marshal data into JSON",
	)

	logger.Debugf("Identifier from data struct: %s", identifier)

	// Check if the user already exists in the database
	user, err := GetUserByIdentifier(r.Context(), a.ProviderInfo.Provider, identifier)
	if err != nil && !errors.Is(err, errors.NoRows) {
		// An error occurred while retrieving the user from the database
		// Log the error and return a 500 status code
		logger.Errorf("Failed to retrieve user from database: %s", err)
		except.Fail(
			http.StatusInternalServerError,
			"Failed to retrieve user from database",
		)
		return
	} else if err != nil && errors.Is(err, errors.NoRows) {
		logger.Debug("User not found in database, creating new user")
		// User not found, create a new user in the database
		user, err = queries.GetQuerySetWithContext(r.Context(), &User{}).Create(&User{
			UniqueIdentifier: identifier,
			ProviderName:     a.ProviderInfo.Provider,
			Data:             rawData,
			AccessToken:      drivers.Text(token.AccessToken),
			RefreshToken:     drivers.Text(token.RefreshToken),
			TokenType:        token.TokenType,
			ExpiresAt:        drivers.Timestamp(token.Expiry),
			Base: users.Base{
				IsAdministrator: false,
				IsActive:        !oa.Config.UserDefaultIsDisabled,
			},
		})
		except.AssertNil(
			err, http.StatusInternalServerError,
			"Failed to create user in database",
		)

	} else if err == nil {
		logger.Debug("User found in database, updating user")
		// User found, update user token information in the database
		_, err = queries.GetQuerySetWithContext(r.Context(), &User{}).
			ExplicitSave().
			Select("Data", "AccessToken", "RefreshToken", "TokenType", "ExpiresAt").
			Filter("ID", user.ID).
			Update(user)

		except.AssertNil(
			err, http.StatusInternalServerError,
			"Failed to update user in database",
		)
	}

	_, err = Login(r, user)
	if err != nil {
		logger.Errorf("Failed to log user in: %s", err)
		except.Fail(
			http.StatusInternalServerError,
			"Failed to log user in",
		)
		return
	}

	// Clear the redirect cookie and only honor its value if it passes safe relative URL validation.
	var cookieRedirect = getCallbackHandlerRedirect(r)
	var redirectURL string
	if cookieRedirect != "" {
		setCallbackHandlerRedirect(w, "", true)
		if isSafeRedirectURL(cookieRedirect) {
			redirectURL = cookieRedirect
		}
	}
	if redirectURL == "" {
		if oa.Config.RedirectAfterLogin != nil {
			redirectURL = oa.Config.RedirectAfterLogin(user, data, r)
		}
		if redirectURL == "" {
			redirectURL = "/"
		}
	}

	logger.Debugf(
		"User logged in successfully, redirecting to: %s",
		redirectURL,
	)

	http.Redirect(
		w, r,
		redirectURL,
		http.StatusSeeOther,
	)
}

func (oa *OpenAuth2AppConfig) LoginHandler(w http.ResponseWriter, r *http.Request) {
	// Handle the authentication logic here
	var v = &views.BaseView{
		BaseTemplateKey: "oauth2",
		TemplateName:    "oauth2/login.tmpl",
	}
	views.Invoke(v, w, r)
}

func (oa *OpenAuth2AppConfig) LogoutHandler(w http.ResponseWriter, r *http.Request) {
	var redirectURL = r.URL.Query().Get("_next")
	// Reject unsafe _next redirect targets on logout to prevent open redirects.
	if !isSafeRedirectURL(redirectURL) {
		redirectURL = ""
	}
	if redirectURL == "" {
		if oa.Config.RedirectAfterLogout != nil {
			redirectURL = oa.Config.RedirectAfterLogout(r)
		}
		// Fall back to the root path when no safe logout redirect URL is configured.
		if redirectURL == "" {
			redirectURL = "/"
		}
	}

	var u = authentication.Retrieve(r)
	if u == nil || !u.IsAuthenticated() {
		http.Redirect(
			w, r,
			redirectURL,
			http.StatusSeeOther,
		)
		return
	}

	if err := Logout(r); err != nil && !errors.Is(err, autherrors.ErrNoSession) {
		logger.Errorf(
			"Failed to log user out: %v", err,
		)
		except.Fail(
			500, "Failed to log out",
		)
		return
	}

	http.Redirect(
		w, r,
		redirectURL,
		http.StatusSeeOther,
	)
}
