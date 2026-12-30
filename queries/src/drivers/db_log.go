package drivers

import (
	"context"
	"sync"

	"github.com/Nigel2392/go-django/src/core/logger"
)

var (
	LOG_SQL_QUERIES   = true
	LOG_SQL_NAMESPACE = "SQL"
)

var canLogContextKey = dbContextKey{"db.canLogSQL"}

func canLogSQL(ctx context.Context) bool {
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

func wasLogged(level logger.LogLevel) bool {
	return logger.GetLevel() <= level
}

var (
	_getLogger func() logger.Log = sync.OnceValue(func() logger.Log {
		return logger.NameSpace(LOG_SQL_NAMESPACE)
	})
)

func getLogger() logger.Log {
	if log := _getLogger(); log != nil {
		return log
	}

	return &logger.Logger{}
}

func ContextLogIsTx(ctx context.Context) bool {
	b, ok := ctx.Value(txContextKey).(*bool)
	return (b != nil && ok && *b)
}

func ContextLogMarkTx(ctx context.Context, mark *bool) context.Context {
	return context.WithValue(ctx, txContextKey, mark)
}

// LogSQL logs the SQL query and its arguments if logging is enabled in the context.
//
// It logs the query with the source of the query (from) and the error if it exists.
//
// If the error is not nil, it logs an error message; otherwise, it logs a debug message.
func LogSQL(ctx context.Context, from string, err error, query string, args ...any) (logged bool) {
	if err != nil {
		if !wasLogged(logger.ERR) {
			return false
		}
	} else if !wasLogged(logger.DBG) {
		return false
	}

	if !canLogSQL(ctx) {
		return false
	}

	log := getLogger()
	if log == nil {
		return false
	}

	var txStr string
	if ContextLogIsTx(ctx) {
		txStr = "TX."
	}

	if err != nil {
		log.Errorf(ctx, "[%s%s.Query]: %s: %s %v", txStr, from, err.Error(), query, args)
		return true
	}

	log.Debugf(ctx, "[%s%s.Query]: %s %v", txStr, from, query, args)
	return true
}

// SetLogSQL sets the logging flag for SQL queries in the context.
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

	// probably should do this only when query could be logged? right?
	if err != nil && log && logged {
		if w := getLogger(); w != nil {
			w.Errorf(newCtx, "Error in LogSQLScope: %v", err)
		}
	}

	return newCtx, err, logged
}
