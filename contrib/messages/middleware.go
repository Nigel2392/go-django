package messages

import (
	"net/http"
)

func MessagesMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if app.initBackend == nil {
			next.ServeHTTP(w, r)
			return
		}

		var logger = app.Logger()
		backend, err := app.initBackend(r)
		if backend == nil || err != nil {
			if err != nil {
				logger.Errorf(r.Context(), "Error initializing messages backend: %v", err)
			}

			logger.Warn(r.Context(), "Messages backend not configured, skipping messages middleware")
			next.ServeHTTP(w, r)
			return
		}

		r = setBackend(r, backend)
		next.ServeHTTP(w, r)

		if err := backend.Finalize(w, r); err != nil {
			logger.Errorf(r.Context(), "Error finalizing messages backend: %v", err)
		}
	})
}
