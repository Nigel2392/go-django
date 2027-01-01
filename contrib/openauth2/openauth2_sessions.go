package openauth2

import (
	"net/http"

	autherrors "github.com/Nigel2392/go-django/contrib/auth/auth_errors"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/mux/v2/middleware/sessions"
)

func Login(r *http.Request, u *User) (*User, error) {
	var session = sessions.Retrieve(r)
	except.Assert(session != nil, 500, "session is nil")

	var err = session.RenewToken()
	if err != nil {
		return nil, err
	}

	u.IsLoggedIn = true

	session.Set(USER_ID_SESSION_KEY, u.ID)
	setLogUserID(r.Context(), u.ID)

	core.SIGNAL_USER_LOGGED_IN.Send(r.Context(), core.UserWithRequest{
		User: u,
		Req:  r,
	})

	_, err = queries.GetQuerySet(&User{}).
		WithContext(r.Context()).
		ExplicitSave().
		Select("LastLogin").
		Filter("ID", u.ID).
		Update(u)

	return u, err
}

func Logout(r *http.Request) error {
	var session = sessions.Retrieve(r)
	// except.Assert(session != nil, 500, "session is nil")
	if session == nil {
		return autherrors.ErrNoSession
	}

	if err := session.Destroy(); err != nil {
		return err
	}
	setLogUserID(r.Context(), 0)

	return core.SIGNAL_USER_LOGGED_OUT.Send(r.Context(), core.UserWithRequest{
		User: nil,
		Req:  r,
	})
}
