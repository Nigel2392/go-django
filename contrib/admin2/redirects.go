package admin2

import (
	"fmt"
	"net/http"
	"net/url"

	"github.com/Nigel2392/go-django/contrib/messages"
	django "github.com/Nigel2392/go-django/src"
)

type redirects struct {
	admin *Admin
}

func (r *redirects) Login(w http.ResponseWriter, req *http.Request, nextURL ...string) {
	var redirectURL = django.Reverse(fmt.Sprintf("%s:relogin", r.admin.name))
	if len(nextURL) > 0 {
		redirectURL = fmt.Sprintf(
			"%s?next=%s",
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
	var redirectURL = django.Reverse(r.admin.name)
	http.Redirect(
		w, req,
		redirectURL,
		http.StatusSeeOther,
	)
}
