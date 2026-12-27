package drivers

import (
	"context"
	"database/sql"
	"database/sql/driver"

	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
)

type stdlibQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func OpenSQL(driverName string, drv *Driver, dsn string, opts ...OpenOption) (Database, error) {
	db, err := sql.Open(driverName, dsn)
	if err != nil {
		return nil, err
	}

	for _, opt := range opts {
		if err := opt(driverName, db); err != nil && !errors.Is(err, errors.NotImplemented) {
			return nil, err
		}
	}

	return &dbWrapper{queryWrapper: queryWrapper[*sql.DB]{conn: db, d: drv}}, nil
}

func SQLDBOption(opt func(driverName string, db *sql.DB) error) OpenOption {
	return func(driverName string, db any) error {
		if sqlDB, ok := db.(*sql.DB); ok {
			return opt(driverName, sqlDB)
		}
		return errors.NotImplemented
	}
}

type queryWrapper[T stdlibQuerier] struct {
	conn T
	d    *Driver
}

func (r *queryWrapper[T]) Driver() *Driver {
	return r.d
}

func (d *queryWrapper[T]) Unwrap() any {
	if unwrapper, ok := any(d.conn).(Unwrapper); ok {
		return unwrapper.Unwrap()
	}
	return d.conn
}

func (d *queryWrapper[T]) QueryContext(ctx context.Context, query string, args ...any) (SQLRows, error) {
	var res, err = ContextQueryExec(ctx, d.d.Name, query, args, Q_QUERY, d.conn.QueryContext)
	LogSQL(ctx, "sql.DB", err, query, args...)
	return &sqlRowsWrapper{Rows: res, d: d.d}, databaseError(d.d, err)
}

func (d *queryWrapper[T]) QueryRowContext(ctx context.Context, query string, args ...any) SQLRow {
	var res, err = ContextQueryExec(ctx, d.d.Name, query, args, Q_QUERYROW, func(ctx context.Context, query string, args ...any) (*sql.Row, error) {
		r := d.conn.QueryRowContext(ctx, query, args...)
		return r, databaseError(d.d, r.Err())
	})
	LogSQL(ctx, "sql.DB", err, query, args...)
	return &sqlRowWrapper{
		Row: res,
		d:   d.d,
	}
}

func (d *queryWrapper[T]) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	var res, err = ContextQueryExec(ctx, d.d.Name, query, args, Q_EXEC, d.conn.ExecContext)
	LogSQL(ctx, "sql.DB", err, query, args...)
	return res, databaseError(d.d, err)
}

type dbWrapper struct {
	queryWrapper[*sql.DB]
}

func (d *dbWrapper) Begin(ctx context.Context) (Transaction, error) {
	var tx, err = ContextQueryExec(ctx, d.d.Name, "BEGIN", nil, Q_TSTART, func(ctx context.Context, query string, args ...any) (*sql.Tx, error) {
		return d.queryWrapper.conn.BeginTx(ctx, nil)
	})
	LogSQL(ctx, "sql.DB", err, "BEGIN")
	if err != nil {
		return nil, databaseError(d.d, err)
	}
	return &txWrapper{
		inTx: true,
		conn: tx,
		d:    d.d,
	}, nil
}

func (d *dbWrapper) Ping(ctx context.Context) error {
	_, err := ContextQueryExec(ctx, d.d.Name, "PING", nil, Q_PING, func(ctx context.Context, query string, args ...any) (any, error) {
		return nil, d.queryWrapper.conn.PingContext(ctx)
	})
	LogSQL(ctx, "sql.DB", err, "PING")
	return databaseError(d.d, err)
}

func (d *dbWrapper) Driver() driver.Driver {
	return d.queryWrapper.conn.Driver()
}

func (d *dbWrapper) Close() error {
	return databaseError(d.d, d.queryWrapper.conn.Close())
}

type txWrapper struct {
	queryWrapper[*sql.Tx]
	inTx bool
}

func (p *txWrapper) Driver() driver.Driver {
	return p.queryWrapper.d.Driver
}

func (p *txWrapper) Finished() bool {
	return !p.inTx
}

func (d *txWrapper) QueryContext(ctx context.Context, query string, args ...any) (SQLRows, error) {
	return d.queryWrapper.QueryContext(ContextLogMarkTx(ctx, &d.inTx), query, args...)
}

func (d *txWrapper) QueryRowContext(ctx context.Context, query string, args ...any) SQLRow {
	return d.queryWrapper.QueryRowContext(ContextLogMarkTx(ctx, &d.inTx), query, args...)
}

func (d *txWrapper) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return d.queryWrapper.ExecContext(ContextLogMarkTx(ctx, &d.inTx), query, args...)
}

func (t *txWrapper) Commit(ctx context.Context) error {
	defer func() { t.inTx = false }()
	var _, err = ContextQueryExec(ctx, t.d.Name, "COMMIT", nil, Q_TCOMMIT, func(ctx context.Context, query string, args ...any) (any, error) {
		return nil, t.queryWrapper.conn.Commit()
	})
	LogSQL(ctx, "sql.Tx", err, "COMMIT")
	return databaseError(t.d, err)
}

func (t *txWrapper) Rollback(ctx context.Context) error {
	defer func() { t.inTx = false }()
	var _, err = ContextQueryExec(ctx, t.d.Name, "ROLLBACK", nil, Q_TROLLBACK, func(ctx context.Context, query string, args ...any) (any, error) {
		return nil, t.queryWrapper.conn.Rollback()
	})
	if err == nil || !errors.Is(err, sql.ErrTxDone) {
		LogSQL(ctx, "sql.Tx", err, "ROLLBACK")
	}
	return databaseError(t.d, err)
}

type sqlRowWrapper struct {
	*sql.Row
	d *Driver
}

func (r *sqlRowWrapper) Scan(dest ...any) error {
	err := r.Row.Scan(dest...)
	return databaseError(r.d, err)
}

func (r *sqlRowWrapper) Err() error {
	return databaseError(r.d, r.Row.Err())
}

func (r *sqlRowWrapper) Driver() *Driver {
	return r.d
}

type sqlRowsWrapper struct {
	*sql.Rows
	d *Driver
}

func (r *sqlRowsWrapper) Driver() *Driver {
	return r.d
}

func (r *sqlRowsWrapper) Scan(dest ...any) error {
	err := r.Rows.Scan(dest...)
	return databaseError(r.d, err)
}

func (r *sqlRowsWrapper) Err() error {
	err := r.Rows.Err()
	return databaseError(r.d, err)
}
