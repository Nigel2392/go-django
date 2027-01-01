package auth

import (
	"context"
	"net/http"
	"sync/atomic"

	"github.com/Nigel2392/go-django/contrib/auth/users"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/core/filesystem/static"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/mux/v2/middleware"
	"github.com/Nigel2392/mux/v2/middleware/authentication"
	"github.com/Nigel2392/mux/v2/middleware/sessions"
)

const SESSION_COOKIE_NAME = "user_authentication"

func UnAuthenticatedUser() *User {
	return &User{
		Username: "AnonymousUser",
		Email:    &drivers.Email{Address: "<unknown>"},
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

func loadUserFromRequest(r *http.Request) *User {
	var session = sessions.Retrieve(r)
	except.Assert(
		session != nil,
		http.StatusInternalServerError,
		"Session must exist in the request",
	)

	var userID = session.Get(SESSION_COOKIE_NAME)
	if userID == nil {
		return UnAuthenticatedUser()
	}

	var uidInt, ok = userID.(uint64)
	if !ok {
		return UnAuthenticatedUser()
	}
	var userRow, err = GetUserQuerySet().
		WithContext(r.Context()).
		Select("*").
		Preload(
			queries.NoJoins("Permissions"),
			queries.NoJoins("Groups.Permissions"),
		).
		Filter("ID", uidInt).
		Get()
	if err != nil {
		if !errors.Is(err, errors.NoRows) {
			logger.Errorf(r.Context(),

				"Failed to get user from session: %v", err)
		}
		return UnAuthenticatedUser()
	}

	user := userRow.Object
	user.IsLoggedIn = true
	return user
}

func userFromRequestPure(r *http.Request) authentication.User {
	return loadUserFromRequest(r)
}

type authLogUserIDKey struct{}

func setLogUserID(ctx context.Context, uid uint64) {
	if cell, ok := ctx.Value(authLogUserIDKey{}).(*atomic.Uint64); ok && cell != nil {
		cell.Store(uid)
	}
}

func logUserIDFromContext(ctx context.Context) uint64 {
	if cell, ok := ctx.Value(authLogUserIDKey{}).(*atomic.Uint64); ok && cell != nil {
		return cell.Load()
	}
	return 0
}

// Add a user to a request, if one exists in the session.
func AddUserMiddleware() middleware.Middleware {
	userMW := authentication.AddUserMiddleware(userFromRequestPure)
	return static.NonStaticMiddleware(func(next http.Handler) http.Handler {
		wrapped := userMW(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cell := &atomic.Uint64{}
			if s := sessions.Retrieve(r); s != nil {
				if uid, ok := s.Get(SESSION_COOKIE_NAME).(uint64); ok && uid > 0 {
					cell.Store(uid)
				}
			}
			r = r.WithContext(context.WithValue(r.Context(), authLogUserIDKey{}, cell))
			wrapped.ServeHTTP(w, r)
		})
	})
}
