package django_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/checks"
	"github.com/Nigel2392/go-django/src/core/logger"
)

func TestAppRootLogSettings(t *testing.T) {
	prevGlobal := django.Global
	prevLogger := logger.Default()
	t.Cleanup(func() {
		django.Global = prevGlobal
		logger.Setup(prevLogger)
	})
	if dbtype.IsLocked() {
		dbtype.TYPES.Unlock()
	}
	django.Global = nil

	var buf bytes.Buffer
	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_ALLOWED_HOSTS:         []string{"*"},
			django.APPVAR_ROUTE_LOGGING_ENABLED: true,
			django.APPVAR_LOG_LEVEL:             logger.WRN,
			django.APPVAR_LOG_PREFIX:            "myshop",
			django.APPVAR_LOG_HANDLER:           slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}),
			django.APPVAR_LOG_NAMESPACE_LEVELS: map[string]logger.LogLevel{
				"HTTP": logger.INF,
				"SQL":  logger.ERR,
			},
		}),
		django.Flag(
			django.FlagSkipCmds,
			django.FlagSkipChecks,
			django.FlagSkipDepsCheck,
		),
	)
	if err := app.Initialize(); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	// Root INFO is suppressed by APPVAR_LOG_LEVEL=WRN.
	logger.Infof(t.Context(), "hidden root info")
	// SQL WARN is suppressed by APPVAR_LOG_NAMESPACE_LEVELS["SQL"]=ERR.
	logger.NameSpace("SQL").Warnf(t.Context(), "hidden sql warn")
	if buf.Len() != 0 {
		t.Fatalf("expected suppressed logs, got %q", buf.String())
	}

	// HTTP namespace override (INF) logs structured slog JSON without ANSI escapes.
	app.Mux.Get("/ping", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/ping?foo=bar", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	app.Mux.ServeHTTP(rec, req)

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 JSON log line, got %d: %q", len(lines), buf.String())
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatalf("invalid JSON log: %v (%s)", err, lines[0])
	}
	if entry["namespace"] != "myshop / HTTP" || entry["method"] != "GET" || entry["path"] != "/ping?foo=bar" || entry["ip"] != "127.0.0.1" {
		t.Fatalf("unexpected HTTP slog entry: %+v", entry)
	}
	if strings.Contains(lines[0], "\u001b[") {
		t.Fatalf("ANSI escape codes leaked into JSON slog handler: %s", lines[0])
	}
}

func TestAppNamespaceHandlersSetting(t *testing.T) {
	prevGlobal := django.Global
	prevLogger := logger.Default()
	prevSlow := drivers.LOG_SQL_SLOW_THRESHOLD
	t.Cleanup(func() {
		django.Global = prevGlobal
		logger.Setup(prevLogger)
		drivers.LOG_SQL_SLOW_THRESHOLD = prevSlow
	})
	if dbtype.IsLocked() {
		dbtype.TYPES.Unlock()
	}
	django.Global = nil

	var consoleBuf, shopBuf bytes.Buffer
	app := django.App(
		django.Configure(map[string]any{
			django.APPVAR_ALLOWED_HOSTS:          []string{"*"},
			django.APPVAR_LOG_LEVEL:              logger.INF,
			django.APPVAR_LOG_PREFIX:             "gcd",
			django.APPVAR_LOG_OUTPUT:             &consoleBuf,
			django.APPVAR_LOG_SQL_SLOW_THRESHOLD: 250 * time.Millisecond,
			django.APPVAR_LOG_NAMESPACE_HANDLERS: map[string]slog.Handler{
				"shop": slog.NewJSONHandler(&shopBuf, &slog.HandlerOptions{Level: slog.LevelDebug}),
			},
		}),
		django.Flag(
			django.FlagSkipCmds,
			django.FlagSkipChecks,
			django.FlagSkipDepsCheck,
		),
	)
	if err := app.Initialize(); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	if drivers.LOG_SQL_SLOW_THRESHOLD != 250*time.Millisecond {
		t.Fatalf("LOG_SQL_SLOW_THRESHOLD = %v, want 250ms", drivers.LOG_SQL_SLOW_THRESHOLD)
	}

	if msgs := checks.RunCheck(t.Context(), checks.TagSettings, app, app.Settings); len(msgs) != 0 {
		t.Fatalf("expected settings checks to pass for APPVAR_LOG_NAMESPACE_HANDLERS, got: %+v", msgs)
	}

	logger.NameSpace("auth").Infof(t.Context(), "login ok")
	logger.NameSpace("shop").
		NameSpace("checkout").
		With("order_id", "ORD-99", "api_token", "top-secret").
		Infof(t.Context(), "order placed")

	if !strings.Contains(consoleBuf.String(), "login ok") || !strings.Contains(consoleBuf.String(), "order placed") {
		t.Fatalf("expected console output to receive both logs, got %q", consoleBuf.String())
	}

	lines := strings.Split(strings.TrimSpace(shopBuf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 shop JSON log line, got %d: %q", len(lines), shopBuf.String())
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatalf("invalid shop JSON log: %v (%s)", err, lines[0])
	}
	if entry["namespace"] != "gcd / shop / checkout" || entry["order_id"] != "ORD-99" || entry["api_token"] != "REDACTED" {
		t.Fatalf("unexpected shop JSON entry: %+v", entry)
	}
}
