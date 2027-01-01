package openauth2

import (
	"context"
	"net/http"
	"sync/atomic"

	"github.com/Nigel2392/go-django/contrib/auth/users"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/mux/v2/middleware"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/Nigel2392/mux/v2/middleware/sessions"
)

func UnauthenticatedUser() *User {
	return &User{
		Base: users.Base{
			IsLoggedIn: false,
		},
	}
}

// Get the user from a request.
func UserFromRequest(r *http.Request) *User {
	var u = authentication.Retrieve(r)
	if u != nil {
		return u.(*User)
	}

	return loadUserFromRequest(r)
}

// Get the user from a request.
func loadUserFromRequest(r *http.Request) *User {
	var session = sessions.Retrieve(r)
	except.Assert(
		session != nil,
		http.StatusInternalServerError,
		"Session must exist in the request",
	)

	var userID = session.Get(USER_ID_SESSION_KEY)
	if userID == nil {
		return UnauthenticatedUser()
	}

	var userRow, err = queries.GetQuerySet(&User{}).
		Filter("ID", userID).
		Filter("IsActive", true).
		Get()
	if err != nil && errors.Is(err, errors.NoRows) {
		return UnauthenticatedUser()
	} else if err != nil {
		except.Fail(
			http.StatusInternalServerError,
			"Failed to retrieve user from database",
		)
		return UnauthenticatedUser()
	}

	userRow.Object.IsLoggedIn = true
	return userRow.Object
}

func userFromRequestPure(r *http.Request) authentication.User {
	return loadUserFromRequest(r)
}

type openAuth2LogUserIDKey struct{}

func setLogUserID(ctx context.Context, uid uint64) {
	if cell, ok := ctx.Value(openAuth2LogUserIDKey{}).(*atomic.Uint64); ok && cell != nil {
		cell.Store(uid)
	}
}

func logUserIDFromContext(ctx context.Context) uint64 {
	if cell, ok := ctx.Value(openAuth2LogUserIDKey{}).(*atomic.Uint64); ok && cell != nil {
		return cell.Load()
	}
	return 0
}

// Add a user to a request, if one exists in the session.
func AddUserMiddleware() middleware.Middleware {
	userMW := authentication.AddUserMiddleware(userFromRequestPure)
	return func(next http.Handler) http.Handler {
		wrapped := userMW(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cell := &atomic.Uint64{}
			if s := sessions.Retrieve(r); s != nil {
				if uid, ok := s.Get(USER_ID_SESSION_KEY).(uint64); ok && uid > 0 {
					cell.Store(uid)
				}
			}
			r = r.WithContext(context.WithValue(r.Context(), openAuth2LogUserIDKey{}, cell))
			wrapped.ServeHTTP(w, r)
		})
	}
}
