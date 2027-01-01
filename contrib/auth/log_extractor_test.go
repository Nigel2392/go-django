package auth_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/contrib/auth"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/mux/v2/middleware/sessions"
)

// TestAuthLogExtractorNoDeadlockOnSessionCommit verifies that logging while SCS
// commits/renews/destroys a QueryStore-backed session does not re-enter scs
// sessionData.mu and properly emits user_id via the lock-free context cell.
func TestAuthLogExtractorNoDeadlockOnSessionCommit(t *testing.T) {
	u := createTestUser(t, t.Context(), "logext@example.com", "logext_u", "StrongPass!1", true, false)

	var buf bytes.Buffer
	prev := logger.Default()
	testLog := &logger.Logger{
		Level:       logger.DBG,
		OutputDebug: &buf,
		OutputInfo:  &buf,
		OutputWarn:  &buf,
		OutputError: &buf,
	}
	logger.Setup(testLog)
	t.Cleanup(func() { logger.Setup(prev) })

	chain := sessions.SessionMiddleware(auth.Auth.Session)(
		auth.AddUserMiddleware()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := auth.Login(r, u); err != nil {
				t.Errorf("auth.Login: %v", err)
				return
			}
			logger.Info(r.Context(), "logged in request")
			w.WriteHeader(http.StatusOK)
		})),
	)

	req := httptest.NewRequest(http.MethodPost, "/login-test", nil)
	rec := httptest.NewRecorder()
	chain.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	out := buf.String()
	if !strings.Contains(out, "logged in request") {
		t.Fatalf("expected log message in output, got: %s", out)
	}
	if !strings.Contains(out, "user_id=") {
		t.Fatalf("expected user_id attr in log output, got: %s", out)
	}
}
