package drivers

import (
	"context"
	"strings"

	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/jackc/pgx/v5/pgconn"
	pg_stdlib "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

type DriverPostgres = pg_stdlib.Driver

const POSTGRES_DRIVER_NAME = "postgres"

func postgresDatabaseError(err error) errors.DatabaseError {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return errors.InvalidDatabaseError(err)
	}

	switch pgErr.Code {
	// --- Constraint Violations (Class 23) ---
	case "23505": // unique_violation
		return errors.UniqueViolation.WithCause(err)

	case "23503": // foreign_key_violation
		return errors.ForeignKeyViolation.WithCause(err)

	case "23502", // not_null_violation
		"22004": // null_value_not_allowed
		return errors.NullViolation.WithCause(err)

	case "23514": // check_violation
		return errors.CheckViolation.WithCause(err)

	case "23000", // integrity_constraint_violation
		"23001", // restrict_violation
		"23P01": // exclusion_violation
		return errors.ConstraintViolation.WithCause(err)

	// --- Data & Type Errors (Class 22) ---
	case "22P02", // invalid_text_representation
		"22P03", // invalid_binary_representation
		"22003", // numeric_value_out_of_range
		"22023", // invalid_parameter_value
		"42804": // datatype_mismatch
		return errors.DBTypeMismatch.WithCause(err)

	case "42846": // cannot_coerce
		return errors.InvalidCast.WithCause(err)

	case "22001": // string_data_right_truncation
		return errors.StringTooLong.WithCause(err)

	case "22007", // invalid_datetime_format
		"22008": // datetime_field_overflow
		return errors.DateOutOfRange.WithCause(err)

	case "22012": // division_by_zero
		return errors.DivisionByZero.WithCause(err)

	case "22021", // character_not_in_repertoire
		"22P05": // untranslatable_character
		return errors.EncodingError.WithCause(err)

	// --- DDL / Schema / Syntax / Planning (Class 42, 0A) ---
	case "42601": // syntax_error
		return errors.SyntaxError.WithCause(err)

	case "42P01": // undefined_table
		return errors.InvalidTable.WithCause(err)

	case "42P07": // duplicate_table
		return errors.TableExists.WithCause(err)

	case "42703": // undefined_column
		return errors.InvalidColumn.WithCause(err)

	case "42701": // duplicate_column
		return errors.ColumnExists.WithCause(err)

	case "42702": // ambiguous_column
		return errors.AmbiguousColumn.WithCause(err)

	case "42704": // undefined_object
		return errors.NotExists.WithCause(err)

	case "42710": // duplicate_object
		return errors.Exists.WithCause(err)

	case "42883": // undefined_function
		return errors.FunctionNotImplemented.WithCause(err)

	case "42501": // insufficient_privilege
		return errors.PermissionDenied.WithCause(err)

	case "0A000": // feature_not_supported
		return errors.UnsupportedFeature.WithCause(err)

	// --- Transaction / Locking (Class 25, 3B, 40, 55) ---
	case "40P01": // deadlock_detected
		return errors.DeadlockDetected.WithCause(err)

	case "40001": // serialization_failure
		return errors.SerializationFailure.WithCause(err)

	case "25P01": // no_active_sql_transaction
		return errors.NoTransaction.WithCause(err)

	case "25001": // active_sql_transaction
		return errors.TransactionStarted.WithCause(err)

	case "3B001": // invalid_savepoint_specification
		return errors.SavepointFailed.WithCause(err)

	case "55P03": // lock_not_available
		return errors.QueryTimeout.WithCause(err)

	// --- Query Cancellation / Resources (Class 53, 57, 58) ---
	case "57014": // query_canceled
		return errors.QueryCanceled.WithCause(err)

	case "53300": // too_many_connections
		return errors.TooManyConnections.WithCause(err)

	case "53200": // out_of_memory
		return errors.OutOfMemory.WithCause(err)

	case "53100": // disk_full
		return errors.DiskFull.WithCause(err)

	case "58030": // io_error
		return errors.IOError.WithCause(err)

	// --- Connection / Auth / Protocol / Internal (Class 08, 28, XX) ---
	case "08000", // connection_exception
		"08001", // sqlclient_unable_to_establish_sqlconnection
		"08004": // sqlserver_rejected_establishment_of_sqlconnection
		return errors.ConnectionFailed.WithCause(err)

	case "08003": // connection_does_not_exist
		return errors.ConnectionClosed.WithCause(err)

	case "08006": // connection_failure
		return errors.ConnectionLost.WithCause(err)

	case "08P01": // protocol_violation
		return errors.ProtocolError.WithCause(err)

	case "28000", // invalid_authorization_specification
		"28P01": // invalid_password
		return errors.AuthenticationFailed.WithCause(err)

	case "XX001", // data_corrupted
		"XX002": // index_corrupted
		return errors.CorruptedData.WithCause(err)

	case "XX000": // internal_error
		return errors.InternalError.WithCause(err)
	}

	var lowerMsg = strings.ToLower(pgErr.Message)
	switch {
	case strings.Contains(lowerMsg, "syntax"):
		return errors.SyntaxError.WithCause(err)

	case strings.Contains(lowerMsg, "permission denied"):
		return errors.PermissionDenied.WithCause(err)
	}

	return errors.InternalError.WithCause(err)
}

func init() {
	Register(POSTGRES_DRIVER_NAME, Driver{
		SupportsReturning: SupportsReturningColumns,
		Driver:            &DriverPostgres{},
		Dialect: &SQLDialect{
			QuoteFront: `"`,
			QuoteBack:  `"`,
			RebindFn: func(_ context.Context, query string) string {
				return sqlx.Rebind(sqlx.DOLLAR, query)
			},
			LookupOps: map[string]string{
				"iexact":      "= %s",
				"contains":    "LIKE %s",
				"icontains":   "LIKE %s",
				"regex":       "~ %s",
				"startswith":  "LIKE %s",
				"endswith":    "LIKE %s",
				"istartswith": "LIKE %s",
				"iendswith":   "LIKE %s",
			},
			PatternOps: map[string]string{
				"contains":    "LIKE '%%' || %s || '%%'",
				"icontains":   "LIKE '%%' || LOWER(%s) || '%%'",
				"startswith":  "LIKE %s || '%%'",
				"istartswith": "LIKE LOWER(%s) || '%%'",
				"endswith":    "LIKE '%%' || %s",
				"iendswith":   "LIKE '%%' || LOWER(%s)",
			},
		},
		Open: func(ctx context.Context, drv *Driver, dsn string, opts ...OpenOption) (Database, error) {
			return OpenPGX(ctx, drv, dsn, opts...)
		},
		BuildDatabaseError: postgresDatabaseError,
		ExplainQuery: func(ctx context.Context, q DB, query string, args []any) (string, error) {
			query = "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) " + query
			var rows, err = q.QueryContext(ctx, query, args...)
			if err != nil {
				return "", err
			}
			defer rows.Close()
			var sb strings.Builder
			if rows.Next() {
				var result string
				if err := rows.Scan(&result); err != nil {
					return "", err
				}
				sb.WriteString(result)
			}
			return sb.String(), nil
		},
	})
}
