package drivers

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/jackc/pgx/v5"
)

var (
	LOG_SQL_QUERIES        = true
	LOG_SQL_NAMESPACE      = "SQL"
	LOG_SQL_SLOW_THRESHOLD time.Duration
)

var canLogContextKey = dbContextKey{"db.canLogSQL"}

func canLogSQL(ctx context.Context) bool {
	if ctx == nil {
		return LOG_SQL_QUERIES
	}
	var value = ctx.Value(canLogContextKey)
	if value == nil {
		return LOG_SQL_QUERIES
	}

	var boolean, ok = value.(bool)
	if !ok {
		return LOG_SQL_QUERIES
	}

	return boolean
}

func getLogger() logger.Log {
	return logger.NameSpace(LOG_SQL_NAMESPACE)
}

func wasLogged(level logger.LogLevel) bool {
	return getLogger().GetLevel() <= level
}

func shouldTimeSQL(ctx context.Context) bool {
	if !canLogSQL(ctx) {
		return false
	}
	lvl := getLogger().GetLevel()
	if lvl <= logger.DBG {
		return true
	}
	return LOG_SQL_SLOW_THRESHOLD > 0 && lvl <= logger.WRN
}

func shouldCaptureQuery(ctx context.Context) bool {
	if _, ok := ContextQueryInfo(ctx); ok {
		return true
	}
	return canLogSQL(ctx) && getLogger().GetLevel() <= logger.ERR
}

func isIgnoredRollbackErr(flags QueryFlag, err error) bool {
	if flags != Q_TROLLBACK || err == nil {
		return false
	}
	return errors.Is(err, sql.ErrTxDone) || errors.Is(err, pgx.ErrTxClosed)
}

func ContextLogIsTx(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	b, ok := ctx.Value(txContextKey).(*bool)
	return (b != nil && ok && *b)
}

func ContextLogMarkTx(ctx context.Context, mark *bool) context.Context {
	return context.WithValue(ctx, txContextKey, mark)
}

func logQuery(
	ctx context.Context,
	driver string,
	flags QueryFlag,
	duration time.Duration,
	err error,
	query string,
	args ...any,
) (logged bool) {
	if isIgnoredRollbackErr(flags, err) {
		return false
	}
	if !canLogSQL(ctx) {
		return false
	}

	level := logger.DBG
	switch {
	case err != nil:
		level = logger.ERR
	case LOG_SQL_SLOW_THRESHOLD > 0 && duration >= LOG_SQL_SLOW_THRESHOLD:
		level = logger.WRN
	}

	log := getLogger()
	if log == nil || log.GetLevel() > level {
		return false
	}

	attrs := make([]any, 0, 12)
	if driver != "" {
		attrs = append(attrs, "driver", driver)
	}
	if flags != Q_UNKNOWN {
		attrs = append(attrs, "op", flags.String())
	}
	if duration > 0 {
		attrs = append(attrs, "duration", duration)
	}
	if ContextLogIsTx(ctx) {
		attrs = append(attrs, "tx", true)
	}
	if len(args) > 0 {
		attrs = append(attrs, "args", args)
	}
	if err != nil {
		attrs = append(attrs, "err", err)
	}

	log.With(attrs...).
		Log(ctx, level, query)
	return true
}

// LogSQL logs a SQL query and its arguments if SQL logging is enabled for ctx.
// If err is non-nil it logs at ERR; otherwise at DBG.
func LogSQL(ctx context.Context, from string, err error, query string, args ...any) (logged bool) {
	return logQuery(ctx, from, Q_UNKNOWN, 0, err, query, args...)
}

// SetLogSQLContext sets the logging flag for SQL queries in the context.
//
// It allows you to enable or disable SQL query logging for the current context.
func SetLogSQLContext(ctx context.Context, log bool) context.Context {
	return context.WithValue(ctx, canLogContextKey, log)
}

// LogSQLScope takes a context, a bool and a function, and returns a new context
// with SQL logging enabled or disabled based on the bool value.
//
// It returns three values:
// - A new context with the SQL logging flag set.
// - A possible error returned by the function.
// - A boolean indicating whether the SQL query was logged or not.
func LogSQLScope(ctx context.Context, log bool, fn func(context.Context) error) (context.Context, error, bool) {
	var newCtx = SetLogSQLContext(ctx, log)
	var err = fn(newCtx)
	var logged = canLogSQL(newCtx) && wasLogged(logger.DBG)

	if err != nil && log && logged {
		if w := getLogger(); w != nil {
			w.With("err", err).
				Error(newCtx, "error in LogSQLScope")
		}
	}

	return newCtx, err, logged
}
