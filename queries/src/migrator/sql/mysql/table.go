// Package mysql provides a MySQL implementation of the migrator.SchemaEditor interface.
package mysql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strings"
	"time"

	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/dbtype"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr/constraints"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/utils/builder"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/go-sql-driver/mysql"
)

var _ migrator.SchemaEditor = &MySQLSchemaEditor{}

func init() {
	migrator.RegisterSchemaEditor(&drivers.DriverMySQL{}, func() (migrator.SchemaEditor, error) {
		var db, ok = djangoapps.CONFIG.GetOK[drivers.Database](
			django.APPVAR_DATABASE,
		)
		if !ok {
			return nil, fmt.Errorf("migrator: mysql: no database connection found")
		}
		return NewMySQLSchemaEditor(db), nil
	})

	migrator.RegisterSchemaEditor(&drivers.DriverMariaDB{}, func() (migrator.SchemaEditor, error) {
		var db, ok = djangoapps.CONFIG.GetOK[drivers.Database](
			django.APPVAR_DATABASE,
		)
		if !ok {
			return nil, fmt.Errorf("migrator: mariadb: no database connection found")
		}
		return NewMySQLSchemaEditor(db), nil
	})
}

const (
	createTableMigrations = `CREATE TABLE IF NOT EXISTS migrations (
		id INT AUTO_INCREMENT PRIMARY KEY,
		app_name VARCHAR(255) NOT NULL,
		model_name VARCHAR(255) NOT NULL,
		migration_name VARCHAR(255) NOT NULL,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
		UNIQUE KEY unique_migration (app_name, model_name, migration_name)
	);`
	insertTableMigrations = `INSERT INTO migrations (app_name, model_name, migration_name) VALUES (?, ?, ?);`
	deleteTableMigrations = `DELETE FROM migrations WHERE app_name = ? AND model_name = ? AND migration_name = ?;`
	selectTableMigrations = `SELECT EXISTS(SELECT * FROM migrations WHERE app_name = ? AND model_name = ? AND migration_name = ? LIMIT 1);`
)

type MySQLSchemaEditor struct {
	db            drivers.Database
	tablesCreated bool
}

func NewMySQLSchemaEditor(db drivers.Database) *MySQLSchemaEditor {
	return &MySQLSchemaEditor{db: db}
}

func (m *MySQLSchemaEditor) Setup(ctx context.Context) error {
	if m.tablesCreated {
		return nil
	}
	_, err := migrator.DbFromContext(ctx, m.db).ExecContext(ctx, createTableMigrations)
	if err != nil {
		return err
	}
	m.tablesCreated = true
	return nil
}

func (m *MySQLSchemaEditor) StartTransaction(ctx context.Context) (drivers.Transaction, error) {
	return m.db.Begin(ctx)
}

func (m *MySQLSchemaEditor) StoreMigration(ctx context.Context, appName, modelName, migrationName string) error {
	_, err := m.Execute(ctx, insertTableMigrations, appName, modelName, migrationName)
	return err
}

func (m *MySQLSchemaEditor) HasMigration(ctx context.Context, appName, modelName, migrationName string) (bool, error) {
	var count int
	err := m.queryRow(ctx, selectTableMigrations, appName, modelName, migrationName).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func (m *MySQLSchemaEditor) RemoveMigration(ctx context.Context, appName, modelName, migrationName string) error {
	_, err := m.Execute(ctx, deleteTableMigrations, appName, modelName, migrationName)
	return err
}

func (m *MySQLSchemaEditor) queryRow(ctx context.Context, query string, args ...any) drivers.SQLRow {
	// logger.Debugf("MySQLSchemaEditor.QueryRowContext:\n%s", query)
	return migrator.DbFromContext(ctx, m.db).QueryRowContext(ctx, query, args...)
}

func (m *MySQLSchemaEditor) Execute(ctx context.Context, query string, args ...any) (sql.Result, error) {
	// logger.Debugf("MySQLSchemaEditor.ExecContext:\n%s", query)
	result, err := migrator.DbFromContext(ctx, m.db).ExecContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (m *MySQLSchemaEditor) CreateTable(ctx context.Context, table migrator.Table, ifNotExists bool) error {
	var w strings.Builder
	w.WriteString("CREATE TABLE ")
	if ifNotExists {
		w.WriteString("IF NOT EXISTS ")
	}
	w.WriteString("`")
	w.WriteString(table.TableName())
	w.WriteString("` (")

	var written bool
	var relCols []migrator.Column
	for _, col := range table.Columns() {
		if !col.UseInDB {
			continue
		}
		if written {
			w.WriteString(",\n")
		}
		w.WriteString("  ")
		writeColumn(&w, *col, false)
		if col.Rel != nil && col.Rel.Through == nil {
			hasExplicitFK := false
			for _, c := range table.Constraints() {
				if c != nil && c.Type() == constraints.C_FOREIGN_KEY {
					if fk, ok := c.(interface{ ForeignKeyField() string }); ok {
						if name := fk.ForeignKeyField(); name != "" && (name == col.Name || name == col.Column) {
							hasExplicitFK = true
							break
						}
					}
				}
			}
			if !hasExplicitFK {
				relCols = append(relCols, *col)
			}
		}
		written = true
	}
	for _, col := range relCols {
		relField := col.Rel.Field()
		if relField == nil {
			relField = attrs.GetModelMeta(col.Rel.Model()).Definitions().Primary()
		}
		fmt.Fprintf(&w, ",\n  FOREIGN KEY (`%s`) REFERENCES `%s`(`%s`)",
			col.Column,
			attrs.GetModelMeta(col.Rel.Model()).Definitions().TableName(),
			relField.ColumnName(),
		)

		var (
			onDelete = col.Rel.OnDelete
			onUpdate = col.Rel.OnUpdate
		)

		if onDelete == 0 {
			if col.Nullable {
				onDelete = constraints.A_SET_NULL
			}
		}

		if onUpdate == 0 {
			if col.Nullable {
				onUpdate = constraints.A_SET_NULL
			}
		}

		w.WriteString(" ON DELETE ")
		w.WriteString(col.Rel.OnDelete.String())

		w.WriteString(" ON UPDATE ")
		w.WriteString(col.Rel.OnUpdate.String())

	}
	w.WriteString("\n);")
	_, err := m.Execute(ctx, w.String())
	return err
}

func (m *MySQLSchemaEditor) DropTable(ctx context.Context, table migrator.Table, ifExists bool) error {
	var w strings.Builder
	w.WriteString("DROP TABLE ")
	if ifExists {
		w.WriteString("IF EXISTS ")
	}
	w.WriteString("`")
	w.WriteString(table.TableName())
	w.WriteString("`;")
	_, err := m.Execute(ctx, w.String())
	return err
}

func (m *MySQLSchemaEditor) RenameTable(ctx context.Context, table migrator.Table, newName string) error {
	query := fmt.Sprintf("RENAME TABLE `%s` TO `%s`;", table.TableName(), newName)
	_, err := m.Execute(ctx, query)
	return err
}

func (m *MySQLSchemaEditor) AddIndex(ctx context.Context, table migrator.Table, index migrator.Index, ifNotExists bool) error {

	if ifNotExists {
		// MySQL does not support IF NOT EXISTS for CREATE INDEX, so we need to check manually.
		var exists bool
		err := m.queryRow(ctx,
			"SELECT COUNT(*) FROM information_schema.statistics WHERE table_schema = DATABASE() AND table_name = ? AND index_name = ?",
			table.TableName(), index.Name(),
		).Scan(&exists)
		if err != nil {
			return fmt.Errorf("failed to check if index exists: %w", err)
		}
		if exists {
			// Index already exists, nothing to do
			logger.Debugf(ctx,

				"Index `%s` on table `%s` already exists, skipping creation.", index.Name(), table.TableName())
			return nil
		}
	}

	var w strings.Builder
	if index.Unique {
		w.WriteString("CREATE UNIQUE INDEX")
	} else {
		w.WriteString("CREATE INDEX")
	}
	w.WriteString(" `")
	w.WriteString(index.Name())
	w.WriteString("` ON `")
	w.WriteString(table.TableName())
	w.WriteString("` (")
	for i, col := range index.Columns() {
		if i > 0 {
			w.WriteString(", ")
		}
		w.WriteString("`")
		w.WriteString(col.Column)
		w.WriteString("`")
		var fieldType = col.DBType()
		switch {
		case fieldType == dbtype.String || fieldType == dbtype.Text || fieldType == dbtype.Char:
			// MySQL requires a length for VARCHAR, CHAR, and TEXT types in indexes.

			if col.MaxLength > 0 {
				w.WriteString("(")
				w.WriteString(fmt.Sprintf("%d", col.MaxLength))
				w.WriteString(")")
			} else {
				// MySQL does not support VARCHAR without length, so we assume a default length
				w.WriteString("(255)")
			}
		}
	}
	w.WriteString(");")
	_, err := m.Execute(ctx, w.String())
	return err
}

func (m *MySQLSchemaEditor) DropIndex(ctx context.Context, table migrator.Table, index migrator.Index, ifExists bool) error {
	// MySQL does not support IF EXISTS for DROP INDEX, so we just drop it
	// without checking if it exists.
	// If you want to check before dropping, you would need to query the information_schema.
	// This is a workaround, as MySQL does not support IF EXISTS for DROP INDEX.
	if ifExists {
		var count int
		var err = m.queryRow(ctx,
			"SELECT COUNT(*) FROM information_schema.statistics WHERE table_schema = DATABASE() AND table_name = ? AND index_name = ?",
			table.TableName(), index.Name(),
		).Scan(&count)
		if err != nil {
			return fmt.Errorf("failed to check if index exists: %w", err)
		}
		if count == 0 {
			return nil
		}
	}
	query := fmt.Sprintf("DROP INDEX `%s` ON `%s`;", index.Name(), table.TableName())
	_, err := m.Execute(ctx, query)
	return err
}

func (m *MySQLSchemaEditor) RenameIndex(ctx context.Context, table migrator.Table, oldName, newName string) error {
	// MySQL does not support RENAME INDEX directly, workaround required
	return fmt.Errorf("mysql does not support RENAME INDEX directly, please drop and recreate")
}

func (m *MySQLSchemaEditor) AddField(ctx context.Context, table migrator.Table, col migrator.Column) error {
	var w strings.Builder
	w.WriteString("ALTER TABLE `")
	w.WriteString(table.TableName())
	w.WriteString("` ADD COLUMN ")
	WriteColumn(&w, col)
	_, err := m.Execute(ctx, w.String())
	return err
}

func (m *MySQLSchemaEditor) RemoveField(ctx context.Context, table migrator.Table, col migrator.Column) error {
	query := fmt.Sprintf("ALTER TABLE `%s` DROP COLUMN `%s`;", table.TableName(), col.Column)
	_, err := m.Execute(ctx, query)
	return err
}

func (m *MySQLSchemaEditor) AlterField(ctx context.Context, table migrator.Table, oldCol, newCol migrator.Column) error {
	var w strings.Builder
	if oldCol.Column != newCol.Column {
		fmt.Fprintf(&w, "ALTER TABLE `%s` CHANGE COLUMN `%s` ", table.TableName(), oldCol.Column)
	} else {
		fmt.Fprintf(&w, "ALTER TABLE `%s` MODIFY COLUMN ", table.TableName())
	}
	WriteColumn(&w, newCol)
	_, err := m.Execute(ctx, w.String())
	return err
}

func (m *MySQLSchemaEditor) AddConstraint(ctx context.Context, table migrator.Table, constraint constraints.Constraint) error {
	if constraint == nil {
		return errors.NilPointer.Wrap("constraint is nil")
	}
	var sb builder.BaseBuilder
	constraint.SQL(&sb)
	if err := sb.GetError(); err != nil {
		return err
	}
	if len(sb.Vars) > 0 {
		return fmt.Errorf("constraint %q cannot use bound parameters in DDL", constraint.ID())
	}
	sqlStr := strings.TrimSpace(sb.String())
	if sqlStr == "" {
		return fmt.Errorf("constraint %q generated empty SQL", constraint.ID())
	}
	_, err := m.Execute(ctx, fmt.Sprintf("ALTER TABLE `%s` ADD %s;", table.TableName(), sqlStr))
	return err
}

func (m *MySQLSchemaEditor) DropConstraint(ctx context.Context, table migrator.Table, constraint constraints.Constraint) error {
	if constraint == nil {
		return errors.NilPointer.Wrap("constraint is nil")
	}
	switch constraint.Type() {
	case constraints.C_PRIMARY_KEY:
		_, err := m.Execute(ctx, fmt.Sprintf("ALTER TABLE `%s` DROP PRIMARY KEY;", table.TableName()))
		return err
	}
	if constraint.ID() == "" {
		return errors.ValueError.Wrap("constraint ID cannot be empty")
	}
	var stmt string
	switch constraint.Type() {
	case constraints.C_FOREIGN_KEY:
		stmt = fmt.Sprintf("ALTER TABLE `%s` DROP FOREIGN KEY `%s`;", table.TableName(), constraint.ID())
	case constraints.C_UNIQUE:
		stmt = fmt.Sprintf("ALTER TABLE `%s` DROP INDEX `%s`;", table.TableName(), constraint.ID())
	case constraints.C_CHECK:
		if m.db != nil {
			if _, isMariaDB := m.db.Driver().(*drivers.DriverMariaDB); isMariaDB {
				stmt = fmt.Sprintf("ALTER TABLE `%s` DROP CONSTRAINT `%s`;", table.TableName(), constraint.ID())
				break
			}
		}
		stmt = fmt.Sprintf("ALTER TABLE `%s` DROP CHECK `%s`;", table.TableName(), constraint.ID())
	default:
		stmt = fmt.Sprintf("ALTER TABLE `%s` DROP CONSTRAINT `%s`;", table.TableName(), constraint.ID())
	}
	_, err := m.Execute(ctx, stmt)
	return err
}

func WriteColumn(w *strings.Builder, col migrator.Column) {
	writeColumn(w, col, true)
}

func writeColumn(w *strings.Builder, col migrator.Column, includeRel bool) {
	fieldType := migrator.GetFieldType(
		&mysql.MySQLDriver{}, &col,
	)
	w.WriteString("`")
	w.WriteString(col.Column)
	w.WriteString("` ")
	w.WriteString(fieldType)

	if !col.Nullable {
		w.WriteString(" NOT NULL")
	}

	if col.Primary {
		w.WriteString(" PRIMARY KEY")
	}

	if col.Auto {
		w.WriteString(" AUTO_INCREMENT")
	}

	if col.Unique {
		w.WriteString(" UNIQUE")
	}

	if col.HasDefault() && fieldType != "TEXT" && fieldType != "BLOB" && fieldType != "JSON" && fieldType != "GEOMETRY" {
		if valuer, ok := col.Default.V.(driver.Valuer); ok {
			// If the default value is a driver.Valuer, we need to call it to get the actual value.
			val, err := valuer.Value()
			if err != nil {
				panic(fmt.Errorf("failed to get value from driver.Valuer: %w", err))
			}
			col.Default.V = val
		}

		if col.Default.V == nil && !col.Nullable {
			goto checkRels
		}

		w.WriteString(" DEFAULT ")

		switch v := col.Default.V.(type) {
		case string:
			w.WriteString("'")
			w.WriteString(strings.ReplaceAll(v, "'", "''"))
			w.WriteString("'")
		case int, int8, int16, int32, int64,
			uint, uint8, uint16, uint32, uint64:
			w.WriteString(fmt.Sprintf("%d", v))
		case float64, float32:
			w.WriteString(fmt.Sprintf("%f", v))
		case bool:
			if v {
				w.WriteString("1")
			} else {
				w.WriteString("0")
			}
		case time.Time:
			if v.IsZero() {
				w.WriteString("CURRENT_TIMESTAMP")
			} else {
				w.WriteString("'")
				w.WriteString(v.Format("2006-01-02 15:04:05"))
				w.WriteString("'")
			}
		case nil:
			w.WriteString("NULL")
		default:
			panic(fmt.Errorf(
				"unsupported default value type %T (%v)", v, v,
			))
		}
	}

checkRels:
	if includeRel && col.Rel != nil {
		relField := col.Rel.Field()
		if relField == nil {
			relField = attrs.GetModelMeta(col.Rel.Model()).Definitions().Primary()
		}
		w.WriteString(" REFERENCES `")
		w.WriteString(attrs.GetModelMeta(col.Rel.Model()).Definitions().TableName())
		w.WriteString("`(`")
		w.WriteString(relField.ColumnName())
		w.WriteString("`)")

		var (
			onDelete = col.Rel.OnDelete
			onUpdate = col.Rel.OnUpdate
		)

		if onDelete == 0 {
			if col.Nullable {
				onDelete = constraints.A_SET_NULL
			}
		}

		if onUpdate == 0 {
			if col.Nullable {
				onUpdate = constraints.A_SET_NULL
			}
		}

		w.WriteString(" ON DELETE ")
		w.WriteString(col.Rel.OnDelete.String())

		w.WriteString(" ON UPDATE ")
		w.WriteString(col.Rel.OnUpdate.String())
	}
}
