//go:build test

package django_test

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"testing"

	django "github.com/Nigel2392/go-django/src"
	"github.com/justinas/nosurf"
)

func TestNosurfCookieScopedToRoot(t *testing.T) {
	previousGlobal := django.Global
	t.Cleanup(func() {
		django.Global = previousGlobal
	})

	django.Global = nil
	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_ALLOWED_HOSTS: []string{"*"},
		}),
		django.Flag(
			django.FlagSkipDepsCheck,
			django.FlagSkipChecks,
			django.FlagSkipCmds,
		),
	)
	if err := app.Initialize(); err != nil {
		t.Fatalf("app.Initialize: %v", err)
	}

	app.Mux.Get("/auth/login", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(nosurf.Token(r)))
	}), "login")
	app.Mux.Get("/api/carts", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), "carts")
	app.Mux.Post("/api/carts/items/add", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), "add_item")

	srv, err := app.TestServe(true)
	if err != nil {
		t.Fatalf("app.TestServe: %v", err)
	}
	t.Cleanup(func() { _ = app.Quit() })

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New: %v", err)
	}
	client := &http.Client{Jar: jar}

	// Landing on a subpath must set csrf_token with Path="/", HttpOnly, SameSite=Lax.
	loginResp, err := client.Get(srv.URL + "/auth/login")
	if err != nil {
		t.Fatalf("GET /auth/login: %v", err)
	}
	tokenBytes, err := io.ReadAll(loginResp.Body)
	loginResp.Body.Close()
	if err != nil {
		t.Fatalf("read login token: %v", err)
	}

	var csrfCookie *http.Cookie
	for _, ck := range loginResp.Cookies() {
		if ck.Name == nosurf.CookieName {
			csrfCookie = ck
		}
	}
	if csrfCookie == nil {
		t.Fatalf("expected %q cookie on GET /auth/login", nosurf.CookieName)
	}
	if csrfCookie.Path != "/" {
		t.Fatalf("csrf cookie Path = %q, want %q", csrfCookie.Path, "/")
	}
	if !csrfCookie.HttpOnly {
		t.Fatalf("expected csrf cookie HttpOnly=true")
	}
	if csrfCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("csrf cookie SameSite = %v, want Lax", csrfCookie.SameSite)
	}

	// A GET on another prefix (/api/carts) must reuse the root cookie and not emit a shadow cookie.
	cartResp, err := client.Get(srv.URL + "/api/carts")
	if err != nil {
		t.Fatalf("GET /api/carts: %v", err)
	}
	cartResp.Body.Close()
	for _, ck := range cartResp.Cookies() {
		if ck.Name == nosurf.CookieName {
			t.Fatalf("GET /api/carts unexpectedly set a second %q cookie: %+v", nosurf.CookieName, ck)
		}
	}

	// A POST to /api/carts/items/add using the token rendered on /auth/login must succeed.
	postReq, err := http.NewRequest(http.MethodPost, srv.URL+"/api/carts/items/add", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	postReq.Header.Set("X-CSRF-Token", string(tokenBytes))
	postReq.Header.Set("Sec-Fetch-Site", "same-origin")
	postResp, err := client.Do(postReq)
	if err != nil {
		t.Fatalf("POST /api/carts/items/add: %v", err)
	}
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/carts/items/add status = %d, want %d", postResp.StatusCode, http.StatusOK)
	}
}
