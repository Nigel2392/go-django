//go:build test
// +build test

package django

import (
	goErrs "errors"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
)

type HTTPTestClient struct {
	*http.Client
	Server *HTTPTestServer
}

type HTTPTestServer struct {
	*httptest.Server
	App *Application
}

func (s *HTTPTestServer) Client() *HTTPTestClient {
	var cli = &HTTPTestClient{s.Server.Client(), s}
	if cli.Jar == nil {
		var jar, _ = cookiejar.New(&cookiejar.Options{})
		cli.Jar = jar
	}
	return cli
}

func (a *Application) TestServe(autoStart bool) (*HTTPTestServer, error) {
	if !a.initialized.Load() {
		if err := a.Initialize(); err != nil {
			return nil, err
		}
	}

	var httpHandler http.Handler = a.Mux
	for _, mw := range a.middlewareBuiltins() {
		httpHandler = mw(httpHandler)
	}

	var server *httptest.Server

	if autoStart {
		server = httptest.NewServer(
			httpHandler,
		)
	} else {
		server = httptest.NewUnstartedServer(
			httpHandler,
		)
	}

	for h := range HOOK_SERVER_STARTUP.GetIter {
		if err := h(a); err != nil {
			return nil, err
		}
	}

	a.quitter = func() (err error) {

		for hook := range HOOK_SERVER_SHUTDOWN.GetIter {
			e := hook(a) // func(*Application) error
			if e != nil {
				if err != nil {
					err = goErrs.Join(err, e)
				} else {
					err = e
				}
			}
		}

		server.Close()
		a.quitter = nil
		return nil
	}

	var s = &HTTPTestServer{
		Server: server,
		App:    a,
	}

	return s, nil
}
