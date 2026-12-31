package drivers

import (
	"context"
	"database/sql/driver"
	"fmt"
	"time"
	"unsafe"

	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/versatile/scan"

	"reflect"
)

type Driver struct {
	Name               string
	SupportsReturning  SupportsReturningType
	Driver             driver.Driver
	Open               func(ctx context.Context, drv *Driver, dsn string, opts ...OpenOption) (Database, error)
	BuildDatabaseError func(err error) errors.DatabaseError
	ExplainQuery       func(ctx context.Context, q DB, query string, args []any) (string, error)
	Dialect            Dialect
}

type driverRegistry struct {
	byName map[string]*Driver
	byType map[reflect.Type]*Driver
}

var drivers = &driverRegistry{
	byName: make(map[string]*Driver),
	byType: make(map[reflect.Type]*Driver),
}

type OpenOption func(driverName string, db any) error

/*
Package drivers provides a shortcut to access the registered drivers
and their capabilities. It allows you to check if a driver supports
returning values, and to get the name of the driver for a given SQL database.
*/

type SupportsReturningType string

const (
	SupportsReturningNone         SupportsReturningType = ""
	SupportsReturningLastInsertId SupportsReturningType = "last_insert_id"
	SupportsReturningColumns      SupportsReturningType = "columns"
)

// SupportsReturning returns the type of returning supported by the database.
// It can be one of the following:
//
// - SupportsReturningNone: no returning supported
// - SupportsReturningLastInsertId: last insert id supported
// - SupportsReturningColumns: returning columns supported
func SupportsReturning(db interface{ Driver() driver.Driver }) SupportsReturningType {
	var d, ok = Retrieve(db.Driver())
	if !ok {
		return SupportsReturningNone
	}
	return d.SupportsReturning
}

// Change allows you to change a driver's properties within a function.
//
// This is only really useful for testing purposes, where you might want to
// change the behavior of a driver during tests.
func Change(name string, fn func(driver *Driver)) {
	if driver, exists := drivers.byName[name]; exists {
		fn(driver)
	} else {
		panic("driver not found: " + name)
	}
}

// Register registers a driver with the given database name.
//
// This is used to:
// - determine the proper returning support for the driver
// - open a database connection using the registered opener
//
// If your driver is not one of:
// - github.com/go-django/queries/src/drivers.DriverMariaDB
// - github.com/go-sql-driver/mysql.MySQLDriver
// - github.com/mattn/go-sqlite3.SQLiteDriver
// - github.com/jackc/pgx/v5/stdlib.Driver
//
// Then it explicitly needs to be registered here.
func Register(name string, driver Driver) {
	switch {
	case (name == "" && driver.Name == ""):
		panic("name or driver cannot be empty")
	case name != "" && driver.Name != "" && name != driver.Name:
		panic("name and driver.Name must match")
	case driver.Driver == nil:
		panic("driver.Driver cannot be nil")
	case name != "" || driver.Name != "":
		if name == "" {
			name = driver.Name
		}
		driver.Name = name
	}

	if driver.Dialect == nil {
		if d, ok := driver.Driver.(Dialect); ok {
			driver.Dialect = d
		}
	}

	drivers.byName[name] = &driver
	drivers.byType[reflect.TypeOf(driver.Driver)] = &driver

	//	deconstruct.Constructors.Register(fmt.Sprintf("queries.drivers.%s.Driver", name), func(args []jsontext.Value, kwargs deconstruct.Kwargs, options ...jsontext.Options) (any, error) {
	//		d, ok := Retrieve(name)
	//		if !ok {
	//			return nil, errors.UnknownDriver
	//		}
	//		return d, nil
	//	})

}

// Retrieve retrieves the driver by name or type.
func Retrieve(nameOrType any) (*Driver, bool) {
	switch v := nameOrType.(type) {
	case string:
		driver, exists := drivers.byName[v]
		return driver, exists
	case reflect.Type:
		driver, exists := drivers.byType[v]
		return driver, exists
	case driver.Driver:
		return Retrieve(reflect.TypeOf(v))
	case *Driver:
		return v, true
	case interface{ Driver() driver.Driver }:
		return Retrieve(reflect.TypeOf(v.Driver()))
	case interface{ Driver() *Driver }:
		return v.Driver(), true
	}
	panic("nameOrType must be a string, reflect.Type, or driver.Driver")
}

// Open opens a database connection using the registered opener for the given driver name.
//
// This should always be used instead of directly using sql.Open or pgx.Connect.
func Open(ctx context.Context, driverName, dsn string, opts ...OpenOption) (Database, error) {
	driver, exists := drivers.byName[driverName]
	if !exists {
		return nil, errors.UnknownDriver.WithCause(fmt.Errorf(
			"driver not found: %s", driverName,
		))
	}

	if driver.Open == nil {
		return nil, errors.NotImplemented.WithCause(fmt.Errorf(
			"driver %q does not support Open", driverName,
		))
	}

	var db, err = driver.Open(ctx, driver, dsn, opts...)
	if err != nil {
		return nil, err
	}
	return db, nil
}

// DatabaseError converts a driver error to a [errors.DatabaseError] and a boolean indicating
// whether the driver was able to convert the error.
func DatabaseError(driverOrName any, err error) (errors.DatabaseError, error) {
	var d, ok = Retrieve(driverOrName)
	if !ok || d == nil || d.BuildDatabaseError == nil {
		return nil, err
	}

	return d.BuildDatabaseError(err), nil
}

// databaseError is used internally to convert a driver error to a
// [errors.DatabaseError]
func databaseError(d *Driver, err error) error {
	if d == nil || d.BuildDatabaseError == nil || err == nil {
		return err
	}
	return d.BuildDatabaseError(err)
}

// driverValue prepares the value for the driver to be used in a query.
// it makes sure that the value adheres to the [driver.Value] interface.
func GetValue(arg any) (driver.Value, error) {

	var rVal = reflect.ValueOf(arg)
	if !rVal.IsValid() || rVal.Kind() == reflect.Pointer && rVal.IsNil() {
		return nil, nil
	}

	switch v := arg.(type) {
	case nil:
		return nil, nil

	case driver.Valuer:
		var err error
		arg, err = v.Value()
		if err != nil {
			return nil, fmt.Errorf(
				"failed to get value from driver.Valuer: %w", err,
			)
		}

		return GetValue(arg)

	case attrs.Definer:
		return GetValue(attrs.PrimaryKey(context.Background(), v))

	case time.Time, string, []byte, int64, uint64, float64, bool:
		// these types are already compatible with driver.Value
		return v, nil
	}

	switch rVal.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		arg = rVal.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		arg = rVal.Uint()
	case reflect.Float32, reflect.Float64:
		arg = rVal.Float()
	case reflect.String:
		arg = rVal.String()
	case reflect.Bool:
		arg = rVal.Bool()
	case reflect.Slice, reflect.Array:
		var typElem = rVal.Type().Elem()
		switch typElem.Kind() {
		case reflect.Uint8:
			arg = rVal.Bytes()
		case reflect.Int32:
			arg = unsafe.Slice((*rune)(rVal.UnsafePointer()), rVal.Len())
		default:
			return nil, errors.TypeMismatch.WithCause(fmt.Errorf(
				"unsupported slice type for driver.Value: %s (%T)",
				typElem.Kind(), arg,
			))
		}
	default:
		return nil, errors.TypeMismatch.WithCause(fmt.Errorf(
			"unsupported type for driver.Value: %s (%T)",
			rVal.Kind(), arg,
		))
	}

	return arg, nil
}

type ScanFlag = scan.ScanFlag

const (
	SF_NONE        = scan.SF_NONE
	SF_SQL_SCANNER = scan.SF_SQL_SCANNER
	SF_STRCONV     = scan.SF_STRCONV
	SF_REFLECTCONV = scan.SF_REFLECTCONV
	SF_COPY        = scan.SF_COPY
	SF_CONVS       = scan.SF_CONVS
	SF_DEFAULT     = scan.SF_DEFAULT
)

// ScanTo scans value src into dst, doing so without reflect where it deems possible.
func ScanTo[T any](dst *T, src any, opts ScanFlag) (wasSet bool, err error) {
	return scan.Scan(dst, src, opts)
}
