package drivers_test

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/Nigel2392/go-django/djester/testdb"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	sqlite3 "github.com/mattn/go-sqlite3"
)

func TestSqliteDatabaseError(t *testing.T) {
	tests := []struct {
		name     string
		code     sqlite3.ErrNoExtended
		expected errors.DatabaseError
	}{
		// Disk/IO errors
		{"ErrIoErrRead", sqlite3.ErrIoErrRead, errors.IOError},
		{"ErrIoErrShortRead", sqlite3.ErrIoErrShortRead, errors.IOError},
		{"ErrIoErrWrite", sqlite3.ErrIoErrWrite, errors.IOError},
		{"ErrIoErrFsync", sqlite3.ErrIoErrFsync, errors.IOError},
		{"ErrIoErrDirFsync", sqlite3.ErrIoErrDirFsync, errors.IOError},
		{"ErrIoErrTruncate", sqlite3.ErrIoErrTruncate, errors.IOError},
		{"ErrIoErrFstat", sqlite3.ErrIoErrFstat, errors.IOError},
		{"ErrIoErrUnlock", sqlite3.ErrIoErrUnlock, errors.PermissionDenied},
		{"ErrIoErrRDlock", sqlite3.ErrIoErrRDlock, errors.PermissionDenied},
		{"ErrIoErrDelete", sqlite3.ErrIoErrDelete, errors.IOError},
		{"ErrIoErrBlocked", sqlite3.ErrIoErrBlocked, errors.QueryTimeout},
		{"ErrIoErrNoMem", sqlite3.ErrIoErrNoMem, errors.OutOfMemory},
		{"ErrIoErrAccess", sqlite3.ErrIoErrAccess, errors.PermissionDenied},
		{"ErrIoErrCheckReservedLock", sqlite3.ErrIoErrCheckReservedLock, errors.PermissionDenied},
		{"ErrIoErrLock", sqlite3.ErrIoErrLock, errors.PermissionDenied},
		{"ErrIoErrClose", sqlite3.ErrIoErrClose, errors.IOError},
		{"ErrIoErrDirClose", sqlite3.ErrIoErrDirClose, errors.IOError},
		{"ErrIoErrSHMOpen", sqlite3.ErrIoErrSHMOpen, errors.IOError},
		{"ErrIoErrSHMSize", sqlite3.ErrIoErrSHMSize, errors.IOError},
		{"ErrIoErrSHMLock", sqlite3.ErrIoErrSHMLock, errors.IOError},
		{"ErrIoErrSHMMap", sqlite3.ErrIoErrSHMMap, errors.IOError},
		{"ErrIoErrSeek", sqlite3.ErrIoErrSeek, errors.IOError},
		{"ErrIoErrDeleteNoent", sqlite3.ErrIoErrDeleteNoent, errors.IOError},
		{"ErrIoErrMMap", sqlite3.ErrIoErrMMap, errors.IOError},
		{"ErrIoErrGetTempPath", sqlite3.ErrIoErrGetTempPath, errors.IOError},
		{"ErrIoErrConvPath", sqlite3.ErrIoErrConvPath, errors.IOError},

		// Locking / busy
		{"ErrLockedSharedCache", sqlite3.ErrLockedSharedCache, errors.DeadlockDetected},
		{"ErrBusyRecovery", sqlite3.ErrBusyRecovery, errors.DeadlockDetected},
		{"ErrBusySnapshot", sqlite3.ErrBusySnapshot, errors.DeadlockDetected},

		// Cannot open
		{"ErrCantOpenNoTempDir", sqlite3.ErrCantOpenNoTempDir, errors.InternalError},
		{"ErrCantOpenIsDir", sqlite3.ErrCantOpenIsDir, errors.InternalError},
		{"ErrCantOpenFullPath", sqlite3.ErrCantOpenFullPath, errors.InternalError},
		{"ErrCantOpenConvPath", sqlite3.ErrCantOpenConvPath, errors.InternalError},

		// Corruption / readonly
		{"ErrCorruptVTab", sqlite3.ErrCorruptVTab, errors.InternalError},
		{"ErrReadonlyRecovery", sqlite3.ErrReadonlyRecovery, errors.PermissionDenied},
		{"ErrReadonlyCantLock", sqlite3.ErrReadonlyCantLock, errors.PermissionDenied},
		{"ErrReadonlyRollback", sqlite3.ErrReadonlyRollback, errors.PermissionDenied},
		{"ErrReadonlyDbMoved", sqlite3.ErrReadonlyDbMoved, errors.PermissionDenied},

		// Transaction
		{"ErrAbortRollback", sqlite3.ErrAbortRollback, errors.RollbackFailed},

		// Constraints
		{"ErrConstraintCheck", sqlite3.ErrConstraintCheck, errors.CheckViolation},
		{"ErrConstraintCommitHook", sqlite3.ErrConstraintCommitHook, errors.ConstraintViolation},
		{"ErrConstraintForeignKey", sqlite3.ErrConstraintForeignKey, errors.ForeignKeyViolation},
		{"ErrConstraintFunction", sqlite3.ErrConstraintFunction, errors.ConstraintViolation},
		{"ErrConstraintNotNull", sqlite3.ErrConstraintNotNull, errors.NullViolation},
		{"ErrConstraintPrimaryKey", sqlite3.ErrConstraintPrimaryKey, errors.UniqueViolation},
		{"ErrConstraintTrigger", sqlite3.ErrConstraintTrigger, errors.ConstraintViolation},
		{"ErrConstraintUnique", sqlite3.ErrConstraintUnique, errors.UniqueViolation},
		{"ErrConstraintVTab", sqlite3.ErrConstraintVTab, errors.ConstraintViolation},
		{"ErrConstraintRowID", sqlite3.ErrConstraintRowID, errors.UniqueViolation},

		// Notices
		{"ErrNoticeRecoverWAL", sqlite3.ErrNoticeRecoverWAL, errors.InternalError},
		{"ErrNoticeRecoverRollback", sqlite3.ErrNoticeRecoverRollback, errors.InternalError},
		{"ErrWarningAutoIndex", sqlite3.ErrWarningAutoIndex, nil},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sqliteErr := sqlite3.Error{
				Code:         sqlite3.ErrIoErr, // general category; not used in mapping
				ExtendedCode: test.code,
			}
			var d, _ = drivers.Retrieve("sqlite3")
			var got = d.BuildDatabaseError(sqliteErr)

			if got == nil && test.expected == nil {
				return // both nil, nothing to check
			}

			if got == nil || test.expected == nil {
				t.Errorf("Expected %v, got %v", test.expected, got)
				return
			}

			if got.Code() != test.expected.Code() {
				t.Errorf("Expected %s, got %s", test.expected.Code(), got.Code())
			}
		})
	}
}

func TestMySQLDatabaseError(t *testing.T) {
	tests := []struct {
		name     string
		mysqlErr *mysql.MySQLError
		expected errors.DatabaseError
	}{
		{"DuplicateEntry", &mysql.MySQLError{Number: 1062, Message: "Duplicate entry"}, errors.UniqueViolation},
		{"BadNull", &mysql.MySQLError{Number: 1048, Message: "Column cannot be null"}, errors.NullViolation},
		{"NoReferencedRow", &mysql.MySQLError{Number: 1216}, errors.ForeignKeyViolation},
		{"RowIsReferenced", &mysql.MySQLError{Number: 1451}, errors.ForeignKeyViolation},
		{"CheckViolation", &mysql.MySQLError{Number: 3819}, errors.CheckViolation},
		{"SyntaxError", &mysql.MySQLError{Number: 1064}, errors.SyntaxError},
		{"InvalidColumn", &mysql.MySQLError{Number: 1054}, errors.InvalidColumn},
		{"InvalidTable", &mysql.MySQLError{Number: 1146}, errors.InvalidTable},
		{"DivisionByZero", &mysql.MySQLError{Number: 1365}, errors.DivisionByZero},
		{"TypeMismatch", &mysql.MySQLError{Number: 1264}, errors.DBTypeMismatch},
		{"QueryTimeout", &mysql.MySQLError{Number: 1205}, errors.QueryTimeout},
		{"Deadlock", &mysql.MySQLError{Number: 1213}, errors.DeadlockDetected},
		{"ConnectionFailed", &mysql.MySQLError{Number: 2002}, errors.ConnectionFailed},
		{"ConnectionLost", &mysql.MySQLError{Number: 2013}, errors.ConnectionLost},
		{"ConnectionClosed", &mysql.MySQLError{Number: 2006}, errors.ConnectionClosed},
		{"AuthFailed", &mysql.MySQLError{Number: 1045}, errors.AuthenticationFailed},
		{"PermissionDenied", &mysql.MySQLError{Number: 1044}, errors.PermissionDenied},
		{"TooManyConnections", &mysql.MySQLError{Number: 1040}, errors.TooManyConnections},
		{"OutOfMemory", &mysql.MySQLError{Number: 1037}, errors.OutOfMemory},
		{"DiskFull", &mysql.MySQLError{Number: 1021}, errors.DiskFull},

		// Fallback case: unknown code but "syntax" in message
		{"Fallback_Syntax", &mysql.MySQLError{Number: 9999, Message: "some syntax error"}, errors.SyntaxError},
		// Unknown error: should return InternalError
		{"UnknownError", &mysql.MySQLError{Number: 9999, Message: "some unknown error"}, errors.InternalError},
	}

	d, _ := drivers.Retrieve("mysql")

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := d.BuildDatabaseError(test.mysqlErr)

			if got == nil {
				t.Errorf("Expected %v, got nil", test.expected)
				return
			}
			if got.Code() != test.expected.Code() {
				t.Errorf("Expected code %s, got %s", test.expected.Code(), got.Code())
			}
		})
	}
}

func TestPostgresDatabaseError(t *testing.T) {
	tests := []struct {
		name     string
		pgErr    *pgconn.PgError
		expected errors.DatabaseError
	}{
		{"UniqueViolation", &pgconn.PgError{Code: "23505"}, errors.UniqueViolation},
		{"ForeignKeyViolation", &pgconn.PgError{Code: "23503"}, errors.ForeignKeyViolation},
		{"NotNullViolation", &pgconn.PgError{Code: "23502"}, errors.NullViolation},
		{"CheckViolation", &pgconn.PgError{Code: "23514"}, errors.CheckViolation},
		{"ExclusionViolation", &pgconn.PgError{Code: "23P01"}, errors.ConstraintViolation},
		{"InvalidTextRepresentation", &pgconn.PgError{Code: "22P02"}, errors.DBTypeMismatch},
		{"NumericOutOfRange", &pgconn.PgError{Code: "22003"}, errors.DBTypeMismatch},
		{"CannotCoerce", &pgconn.PgError{Code: "42846"}, errors.InvalidCast},
		{"StringTooLong", &pgconn.PgError{Code: "22001"}, errors.StringTooLong},
		{"DateOutOfRange", &pgconn.PgError{Code: "22008"}, errors.DateOutOfRange},
		{"DivisionByZero", &pgconn.PgError{Code: "22012"}, errors.DivisionByZero},
		{"EncodingError", &pgconn.PgError{Code: "22021"}, errors.EncodingError},
		{"SyntaxError", &pgconn.PgError{Code: "42601"}, errors.SyntaxError},
		{"UndefinedTable", &pgconn.PgError{Code: "42P01"}, errors.InvalidTable},
		{"DuplicateTable", &pgconn.PgError{Code: "42P07"}, errors.TableExists},
		{"UndefinedColumn", &pgconn.PgError{Code: "42703"}, errors.InvalidColumn},
		{"DuplicateColumn", &pgconn.PgError{Code: "42701"}, errors.ColumnExists},
		{"AmbiguousColumn", &pgconn.PgError{Code: "42702"}, errors.AmbiguousColumn},
		{"UndefinedFunction", &pgconn.PgError{Code: "42883"}, errors.FunctionNotImplemented},
		{"PermissionDenied", &pgconn.PgError{Code: "42501"}, errors.PermissionDenied},
		{"UnsupportedFeature", &pgconn.PgError{Code: "0A000"}, errors.UnsupportedFeature},
		{"Deadlock", &pgconn.PgError{Code: "40P01"}, errors.DeadlockDetected},
		{"SerializationFailure", &pgconn.PgError{Code: "40001"}, errors.SerializationFailure},
		{"NoTransaction", &pgconn.PgError{Code: "25P01"}, errors.NoTransaction},
		{"TransactionStarted", &pgconn.PgError{Code: "25001"}, errors.TransactionStarted},
		{"SavepointFailed", &pgconn.PgError{Code: "3B001"}, errors.SavepointFailed},
		{"LockNotAvailable", &pgconn.PgError{Code: "55P03"}, errors.QueryTimeout},
		{"QueryCanceled", &pgconn.PgError{Code: "57014"}, errors.QueryCanceled},
		{"TooManyConnections", &pgconn.PgError{Code: "53300"}, errors.TooManyConnections},
		{"OutOfMemory", &pgconn.PgError{Code: "53200"}, errors.OutOfMemory},
		{"DiskFull", &pgconn.PgError{Code: "53100"}, errors.DiskFull},
		{"IOError", &pgconn.PgError{Code: "58030"}, errors.IOError},
		{"ConnectionFailed", &pgconn.PgError{Code: "08001"}, errors.ConnectionFailed},
		{"ConnectionClosed", &pgconn.PgError{Code: "08003"}, errors.ConnectionClosed},
		{"ConnectionLost", &pgconn.PgError{Code: "08006"}, errors.ConnectionLost},
		{"ProtocolError", &pgconn.PgError{Code: "08P01"}, errors.ProtocolError},
		{"AuthFailed", &pgconn.PgError{Code: "28P01"}, errors.AuthenticationFailed},
		{"DataCorrupted", &pgconn.PgError{Code: "XX001"}, errors.CorruptedData},
		{"Fallback_Syntax", &pgconn.PgError{Code: "99999", Message: "some syntax error"}, errors.SyntaxError},
		{"UnknownError", &pgconn.PgError{Code: "99999", Message: "some unknown error"}, errors.InternalError},
	}

	d, _ := drivers.Retrieve(drivers.POSTGRES_DRIVER_NAME)

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := d.BuildDatabaseError(test.pgErr)
			if got == nil {
				t.Errorf("Expected %v, got nil", test.expected)
				return
			}
			if got.Code() != test.expected.Code() {
				t.Errorf("Expected code %s, got %s", test.expected.Code(), got.Code())
			}
		})
	}
}

type testDatabaseError struct {
	execStr         string
	exec            func(ctx context.Context, which string, db drivers.Database) (any, error)
	expected        errors.DatabaseError
	whichExclusions []string
}

func whichIs(which string, exclusions []string) bool {
	for _, exclusion := range exclusions {
		if exclusion == which {
			return true
		}
	}
	return false
}

func TestDatabaseErrors(t *testing.T) {
	var which, db = testdb.Open()
	if which == "mysql_local" {
		t.Skip("Skipping database error tests for MySQL Local (unsupported)")
		return
	}

	logger.Setup(&logger.Logger{
		Level:       logger.DBG,
		WrapPrefix:  logger.ColoredLogWrapper,
		OutputDebug: os.Stdout,
	})

	var tests = []testDatabaseError{
		{
			execStr:  "SELECT ABC FROM DELETE SELECT WHERE 1 = AND 2 = 3",
			expected: errors.SyntaxError,
		},
		{execStr: "SELECT * FROM non_existent_table", expected: errors.InvalidTable},
		{
			exec: func(ctx context.Context, which string, db drivers.Database) (any, error) {
				if whichIs(which, []string{"mysql", "mariadb"}) {
					return db.ExecContext(ctx, "CREATE TEMPORARY TABLE tmp_test (id INT NOT NULL); INSERT INTO tmp_test (id) VALUES (1 / 0)")
				}
				return db.ExecContext(ctx, "SELECT 1 / 0")
			},
			expected:        errors.DivisionByZero,
			whichExclusions: []string{"sqlite3"},
		},
	}

	var ctx = context.Background()
	for _, test := range tests {
		var err error
		var skip = false
		for _, exclusion := range test.whichExclusions {
			if exclusion == which {
				skip = true
				break
			}
		}

		if skip {
			t.Skipf("Skipping test for %s (%v)", which, test.expected.Code())
			continue
		}

		t.Run(string(test.expected.Code()), func(t *testing.T) {

			if test.execStr != "" {
				_, err = db.ExecContext(ctx, test.execStr)
			} else {
				_, err = test.exec(ctx, which, db)
			}
			if !errors.Is(err, test.expected) {
				t.Errorf("Expected %v, got %v", test.expected, err)
				return
			}

			t.Log(err)
		})
	}
}

func TestUnwrap(t *testing.T) {
	var db, err = drivers.Open(context.Background(), "sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}

	var unwrapped = db.Unwrap()
	if unwrapped == nil {
		t.Fatal("Unwrapped database is nil")
	}

	if _, ok := unwrapped.(*sql.DB); !ok {
		t.Fatalf("Expected unwrapped type *sql.DB, got %T", unwrapped)
	}

	tx, err := db.Begin(context.Background())
	if err != nil {
		t.Fatalf("Failed to begin transaction: %v", err)
	}

	tx.Rollback(context.Background())

	var unwrappedTx = tx.Unwrap()
	if unwrappedTx == nil {
		t.Fatal("Unwrapped transaction is nil")
	}

	if _, ok := unwrappedTx.(*sql.Tx); !ok {
		t.Fatalf("Expected unwrapped transaction type *sql.Tx, got %T", unwrappedTx)
	}

	t.Logf("Unwrapped database: %T, Unwrapped transaction: %T", unwrapped, unwrappedTx)
}
