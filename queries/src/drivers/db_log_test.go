package drivers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Nigel2392/go-django/src/core/logger"
)

func TestStructuredSQLLogging(t *testing.T) {
	prevLogger := logger.Default()
	prevSlow := LOG_SQL_SLOW_THRESHOLD
	prevEnabled := LOG_SQL_QUERIES
	t.Cleanup(func() {
		logger.Setup(prevLogger)
		LOG_SQL_SLOW_THRESHOLD = prevSlow
		LOG_SQL_QUERIES = prevEnabled
	})

	var buf bytes.Buffer
	// Root is INF, but "SQL" namespace override is DBG — must still log SQL DEBUG records.
	logger.SetupSlog(
		slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}),
		logger.WithLevel(logger.INF),
		logger.WithPrefix("app"),
		logger.WithNamespaceLevel(LOG_SQL_NAMESPACE, logger.DBG),
	)
	LOG_SQL_QUERIES = true
	LOG_SQL_SLOW_THRESHOLD = 0

	// 1. Exec inside transaction logs driver, op, tx, duration, args.
	inTx := true
	txCtx := ContextLogMarkTx(t.Context(), &inTx)
	_, err := ContextQueryExec(txCtx, "sqlite3", "UPDATE orders SET status = ? WHERE id = ?", []any{"paid", 42}, Q_EXEC, func(ctx context.Context, query string, args ...any) (any, error) {
		time.Sleep(time.Millisecond)
		return nil, nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var entry map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &entry); err != nil {
		t.Fatalf("invalid JSON: %v (%s)", err, buf.String())
	}
	if entry["level"] != "DEBUG" || entry["namespace"] != "app / SQL" {
		t.Fatalf("unexpected level/namespace: %+v", entry)
	}
	if entry["msg"] != "UPDATE orders SET status = ? WHERE id = ?" {
		t.Fatalf("unexpected msg: %v", entry["msg"])
	}
	if entry["driver"] != "sqlite3" || entry["op"] != "EXEC" || entry["tx"] != true {
		t.Fatalf("unexpected driver/op/tx: %+v", entry)
	}
	if dur, _ := entry["duration"].(float64); dur <= 0 {
		t.Fatalf("expected positive duration, got %v", entry["duration"])
	}

	// 2. Slow-query threshold logs at WARN even when "SQL" namespace is at WRN.
	buf.Reset()
	logger.SetNamespaceLevel(LOG_SQL_NAMESPACE, logger.WRN)
	LOG_SQL_SLOW_THRESHOLD = time.Millisecond

	_, _ = ContextQueryExec(t.Context(), "postgres", "SELECT pg_sleep(0.01)", nil, Q_QUERY, func(ctx context.Context, query string, args ...any) (int, error) {
		time.Sleep(3 * time.Millisecond)
		return 1, nil
	})
	entry = nil
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &entry); err != nil {
		t.Fatalf("expected slow query WARN JSON, got %q: %v", buf.String(), err)
	}
	if entry["level"] != "WARN" || entry["driver"] != "postgres" || entry["op"] != "QUERY" {
		t.Fatalf("unexpected slow query entry: %+v", entry)
	}

	// 3. Query error logs at ERROR with err attr.
	buf.Reset()
	wantErr := errors.New("syntax error near SELECT")
	_, _ = ContextQueryExec(t.Context(), "sqlite3", "SELECT ???", nil, Q_QUERY, func(ctx context.Context, query string, args ...any) (int, error) {
		return 0, wantErr
	})
	entry = nil
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &entry); err != nil {
		t.Fatalf("expected error JSON, got %q: %v", buf.String(), err)
	}
	if entry["level"] != "ERROR" || !strings.Contains(entry["err"].(string), "syntax error") {
		t.Fatalf("unexpected error entry: %+v", entry)
	}

	// 4. Ignored rollback sql.ErrTxDone is not logged.
	buf.Reset()
	_, _ = ContextQueryExec(t.Context(), "sqlite3", "ROLLBACK", nil, Q_TROLLBACK, func(ctx context.Context, query string, args ...any) (any, error) {
		return nil, sql.ErrTxDone
	})
	if buf.Len() != 0 {
		t.Fatalf("expected sql.ErrTxDone rollback to be ignored, got %q", buf.String())
	}

	// 5. SetLogSQLContext(ctx, false) suppresses logging.
	buf.Reset()
	logger.SetNamespaceLevel(LOG_SQL_NAMESPACE, logger.DBG)
	quietCtx := SetLogSQLContext(t.Context(), false)
	_, _ = ContextQueryExec(quietCtx, "sqlite3", "SELECT 1", nil, Q_QUERY, func(ctx context.Context, query string, args ...any) (int, error) {
		return 1, nil
	})
	if buf.Len() != 0 {
		t.Fatalf("expected SetLogSQLContext(false) to suppress log, got %q", buf.String())
	}
}
