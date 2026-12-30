package drivers

import (
	"context"
	"time"
)

var (
	databaseContextKey = dbContextKey{"db"}
	queryContextKey    = dbContextKey{"db.query.context"}
	txContextKey       = dbContextKey{"db.query.tx.mark"}
)

func ContextWithDatabase(ctx context.Context, db DB) context.Context {
	return context.WithValue(ctx, databaseContextKey, db)
}

func ContextDatabase(ctx context.Context, defaultDb ...DB) DB {
	var db, ok = ctx.Value(databaseContextKey).(DB)
	if ok {
		return db
	}
	if len(defaultDb) > 0 {
		return defaultDb[0]
	}
	return nil
}

func ContextWithQueryInfo(ctx context.Context) (context.Context, *QueryInformation) {
	var qi = &QueryInformation{
		Queries: make([]*Query, 0),
		Start:   time.Now(),
	}
	return context.WithValue(ctx, queryContextKey, qi), qi
}

func ContextQueryInfo(ctx context.Context) (*QueryInformation, bool) {
	var v = ctx.Value(queryContextKey)
	if v == nil {
		return nil, false
	}

	q, ok := v.(*QueryInformation)
	return q, ok
}

func ContextQueryExec[T any](ctx context.Context, driver string, query string, args []any, flags QueryFlag, fn func(ctx context.Context, query string, args ...any) (T, error)) (T, error) {
	var qi, trackInfo = ContextQueryInfo(ctx)
	var needTiming = trackInfo || shouldTimeSQL(ctx)

	var start time.Time
	if needTiming {
		start = time.Now()
	}

	var result, err = fn(ctx, query, args...)

	var duration time.Duration
	if needTiming {
		duration = time.Since(start)
	}

	if trackInfo {
		qi.Queries = append(qi.Queries, &Query{
			Context:   qi,
			Driver:    driver,
			Query:     query,
			Args:      args,
			Error:     err,
			Start:     start,
			TimeTaken: duration,
			Flags:     flags,
		})
	}

	logQuery(ctx, driver, flags, duration, err, query, args...)
	return result, err
}
