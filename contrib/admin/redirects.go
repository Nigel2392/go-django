package admin

import (
	"fmt"
	"net/http"
	"net/url"

	"github.com/Nigel2392/go-django/contrib/messages"
)

type redirects struct {
	admin *Admin
}

func (r *redirects) Login(w http.ResponseWriter, req *http.Request, nextURL ...string) {
	var redirectURL = r.admin.Reverse("relogin")
	if len(nextURL) > 0 {
		redirectURL = fmt.Sprintf(
			"%s?_next=%s",
			redirectURL,
			url.QueryEscape(nextURL[0]),
		)
	}
	http.Redirect(
		w, req,
		redirectURL,
		http.StatusSeeOther,
	)

}

func (r *redirects) Home(w http.ResponseWriter, req *http.Request, errorMessage ...string) {
	if len(errorMessage) > 0 {
		messages.Error(req, errorMessage[0])
	}
	var redirectURL = r.admin.Reverse("home")
	http.Redirect(
		w, req,
		redirectURL,
		http.StatusSeeOther,
	)
}
