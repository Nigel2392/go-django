package migrator

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/Nigel2392/go-django/queries/src/expr/constraints"
	"github.com/Nigel2392/go-django/queries/src/resolver"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/deconstruct"
	"github.com/Nigel2392/go-django/src/core/errs"
	"github.com/Nigel2392/go-django/src/core/filesystem"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/elliotchance/orderedmap/v2"
	"github.com/pkg/errors"
)

const (
	MIGRATION_FILE_SUFFIX = ".mig"

	MODEL_NAME_FILE = ".MODELNAME"

	ErrNoChanges errs.Error = "migrations not created, no changes detected."
)

type Dependency struct {
	AppName   string
	ModelName string
	Name      string
}

func (d *Dependency) MarshalJSON() ([]byte, error) {
	var s = strings.Join([]string{d.AppName, d.ModelName, d.Name}, ":")
	return json.Marshal(s)
}

func (d *Dependency) UnmarshalJSON(data []byte) error {
	var str string
	if err := json.Unmarshal(data, &str); err != nil {
		return errors.Wrap(err, "failed to unmarshal dependency")
	}

	var parts = strings.SplitN(str, ":", 3)
	if len(parts) != 3 {
		return fmt.Errorf("invalid dependency format: %q", str)
	}

	d.AppName = parts[0]
	d.ModelName = parts[1]
	d.Name = parts[2]
	return nil
}

type MigrationFile struct {
	Prev *MigrationFile `json:"-"`

	fileName string `json:"-"` // migration's file name
	dirName  string `json:"-"` // migration directory name under the app dir

	// The name of the application for this migration.
	//
	// This is used to identify the application that the migration is for.
	AppName string `json:"-"`

	// The name of the model for this migration.
	//
	// This is used to identify the model that the migration is for.
	ModelName string `json:"-"`

	// The name of the migration file.
	//
	// This is used to identify the migration and apply it in the correct order.
	Name string `json:"-"`

	// The order of the migration file.
	//
	// This is used to ensure that the migrations are applied in the correct order.
	Order int `json:"-"`

	// ContentType is the content type for the model of this migration.
	//
	// This is used to identify the model that the migration is for.
	ContentType *contenttypes.BaseContentType[attrs.Definer] `json:"-"`

	// Dependencies are the migration files that this migration depends on.
	//
	// This is used to ensure that the migrations are applied in the correct order.
	// If a migration file has dependencies, it will not be applied until all of its dependencies have been applied.
	Dependencies []Dependency `json:"dependencies,omitempty"`

	// Lazy dependencies exist in case a relation is lazy loaded - these get special handling to ensure
	// proper dependency management, as the model should be considered "generic", i.e. for defining 2 separate user models,
	// but maintaining the same relation.
	//
	// These lazy dependencies will be loaded using contenttypes.LoadModel().
	LazyDependencies []string `json:"lazy_dependencies,omitempty"`

	// The SQL commands to be executed in the
	// migration file.
	//
	// This is used to apply the migration to the database.
	Table *ModelTable `json:"table"`

	//	// AppData is a custom data field which apps can use to determine if custom migration actions need to be made
	//	//
	//	// This can be useful for initializing required models in the database
	//	//
	//	// <app_name>: <custom_app_data>
	//	AppData map[string]any `json:"app_data,omitempty"`

	// Actions are the actions that have been taken in this migration file.
	//
	// This is used to keep track of the actions that have been taken in the migration file.
	// These actions are used to generate the migration file name, and can be used to
	// migrate the database to a different state.
	Actions []MigrationAction `json:"actions"`
}

func (m *MigrationFile) String() string {
	return fmt.Sprintf("%s:%s:%s", m.AppName, m.ModelName, m.FileName())
}

func (m *MigrationFile) GoString() string {
	return fmt.Sprintf("%s:%s:%s", m.AppName, m.ModelName, m.FileName())
}

func (m *MigrationFile) addDependency(appName, modelName, name string) {
	if m.Dependencies == nil {
		m.Dependencies = make([]Dependency, 0)
	}
	m.Dependencies = append(m.Dependencies, Dependency{
		AppName:   appName,
		ModelName: modelName,
		Name:      name,
	})
}

func (m *MigrationFile) addLazyDependency(modelKey string) {
	if m.LazyDependencies == nil {
		m.LazyDependencies = make([]string, 0)
	}
	if !slices.Contains(m.LazyDependencies, modelKey) {
		m.LazyDependencies = append(m.LazyDependencies, modelKey)
	}
}

func (m *MigrationFile) addAction(actionType ActionType, table *Changed[*ModelTable], column *Changed[*Column], index *Changed[*Index], constraint *Changed[constraints.Constraint]) {
	if m.Actions == nil {
		m.Actions = make([]MigrationAction, 0)
	}
	m.Actions = append(m.Actions, MigrationAction{
		ActionType: actionType,
		Table:      table,
		Field:      column,
		Index:      index,
		Constraint: constraint,
	})
}

func (m *MigrationFile) FileName() string {
	if m.fileName != "" {
		return m.fileName
	}
	return generateMigrationFileName(m)
}

type MigrationLog interface {
	Log(action ActionType, file *MigrationFile, table *Changed[*ModelTable], column *Changed[*Column], index *Changed[*Index], constraint *Changed[constraints.Constraint])
}

type MigrationEngine struct {
	// BasePath is the path to the migration directory where migration files are stored.
	//
	// This is used to read and write migration files.
	BasePath string

	// Fake indicates whether the migration engine is in fake mode.
	//
	// If true, the migration engine will not apply any migrations to the database,
	// nor will it write any migration files.
	//
	// It is useful for testing purposes or when you want to see what migrations would be applied without actually applying them.
	Fake bool

	// The path to the directory where the migration files are stored.
	//
	// This is used to load the migration files and apply them to the database.
	Paths []string

	// SchemaEditor is the schema editor used to apply the migrations to the database.
	//
	// This is used to execute SQL commands for creating, modifying, and deleting tables and columns.
	SchemaEditor SchemaEditor

	// MigrationFilesystems is the list of migration filesystems used to load the migration files.
	//
	// It is a map of application names to a slice of fs.FileSystem interfaces.
	MigrationFilesystems map[string]fs.FS

	// Migrations is the list of migration files that have been applied to the database.
	//
	// This is used to keep track of the migrations that have been applied and ensure that they are not applied again.
	Migrations map[string]map[string][]*MigrationFile

	// MigrationLog is the migration log used to log the actions taken by the migration engine.
	//
	// This is used to log the actions taken by the migration engine for debugging and auditing purposes.
	MigrationLog MigrationLog

	// dependencies is a map of migration files used for dependency resolution.
	//
	// This is used to ensure that the migrations are applied in the correct order.
	dependencies map[string]map[string][]*MigrationFile

	// apps is an ordered map of applications used for dependency resolution and migrations.
	//
	// The apps contain a slice of models that are used to generate the migration files.
	apps *orderedmap.OrderedMap[string, django.AppConfig]
}

func (m *MigrationEngine) Dirs() []string {
	var dirs = make([]string, 0, len(m.Paths)+1)
	dirs = append(dirs, m.BasePath)
	dirs = append(dirs, m.Paths...)
	return dirs
}

func defaultOptions(options []EngineOption) []EngineOption {
	if len(options) == 0 {
		return []EngineOption{
			EngineOptionApps(),
		}
	}
	return options
}

func NewMigrationEngine(path string, schemaEditor SchemaEditor, opts ...EngineOption) *MigrationEngine {

	var engine = &MigrationEngine{
		BasePath:     path,
		SchemaEditor: schemaEditor,
	}

	for _, opt := range defaultOptions(opts) {
		opt(engine)
	}

	return engine
}

func (m *MigrationEngine) Log(action ActionType, file *MigrationFile, table *Changed[*ModelTable], column *Changed[*Column], index *Changed[*Index], constraint *Changed[constraints.Constraint]) {
	if m.MigrationLog == nil {
		return
	}
	m.MigrationLog.Log(action, file, table, column, index, constraint)
}

// GetLastMigration returns the last applied migration for the given app and model.
func (m *MigrationEngine) GetLastMigration(appName, modelName string) *MigrationFile {
	return latestFromMap(m.Migrations, appName, modelName)
}

func (m *MigrationEngine) Migrate(ctx context.Context, apps ...string) error {

	if err := m.SchemaEditor.Setup(ctx); err != nil {
		return errors.Wrap(err, "failed to setup schema editor")
	}

	var migrations, err = m.ReadMigrations(apps...)
	if err != nil {
		return errors.Wrap(err, "failed to read migrations")
	}

	var migrationInfos = make([]*migrationFileInfo, 0, len(migrations))
	var wereApplied int
	for _, migration := range migrations {
		var hasApplied, err = m.SchemaEditor.HasMigration(
			ctx,
			migration.AppName,
			migration.ModelName,
			migration.FileName(),
		)

		if err != nil {
			return errors.Wrapf(
				err, "failed to check if migration %q has been applied", migration.Name,
			)
		}

		migrationInfos = append(migrationInfos, &migrationFileInfo{
			MigrationFile: migration,
			migrated:      hasApplied,
		})

		if hasApplied {
			wereApplied++
		}
	}

	if wereApplied == len(migrationInfos) {
		return ErrNoChanges
	}

	logger.Debugf(ctx,

		"Found %d migrations to apply", len(migrationInfos)-wereApplied)

	m.Migrations = make(map[string]map[string][]*MigrationFile)
	m.dependencies = make(map[string]map[string][]*MigrationFile)
	for _, migration := range migrations {
		m.storeMigration(migration)
	}

	graph, err := m.buildDependencyGraph(migrationInfos)
	if err != nil {
		return err
	}

	transaction, err := m.SchemaEditor.StartTransaction(ctx)
	if err != nil {
		return errors.Wrap(err, "failed to begin transaction")
	}
	defer transaction.Rollback(ctx)

	ctx = ContextWithDb(ctx, transaction)

	for _, n := range graph {
		if n.mig.migrated {
			logger.Debugf(ctx,

				"migration %s:%s:%s has already been applied, skipping", n.mig.AppName, n.mig.ModelName, n.mig.FileName())
			continue
		}

		var defs = attrs.Define(ctx, n.mig.Table.Object)

		if m.Fake {
			logger.Debugf(ctx,

				"Skipping migration %q for model %s.%s in fake mode",
				n.mig.FileName(), n.mig.AppName, n.mig.ModelName,
			)
			continue
		}

		var working *ModelTable
		if n.mig.Prev != nil && n.mig.Prev.Table != nil {
			working = &ModelTable{
				Object:     n.mig.Prev.Table.Object,
				Table:      n.mig.Prev.Table.Table,
				Desc:       n.mig.Prev.Table.Desc,
				Fields:     orderedmap.NewOrderedMap[string, Column](),
				Index:      slices.Clone(n.mig.Prev.Table.Index),
				Constraint: slices.Clone(n.mig.Prev.Table.Constraint),
			}
			for head := n.mig.Prev.Table.Fields.Front(); head != nil; head = head.Next() {
				working.Fields.Set(head.Key, head.Value)
			}
		}

		var res *resolver.Resolver
		resolveConstraint := func(action MigrationAction) (resolved constraints.Constraint, err error) {
			if action.Constraint == nil || action.Constraint.New == nil {
				return nil, fmt.Errorf("add_constraint action has nil constraint")
			}
			if res == nil {
				if CompilerForModel == nil {
					return nil, fmt.Errorf("migrator.CompilerForModel is not registered")
				}
				res = resolver.New(ctx, n.mig.Table.Object, CompilerForModel(n.mig.Table.Object))
			}
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("failed to resolve constraint %q: %v", action.Constraint.New.ID(), r)
				}
			}()
			return res.ResolveExpression(action.Constraint.New).(constraints.Constraint), nil
		}

		var inlineUntil int
		for i, action := range n.mig.Actions {
			var err error

			switch action.ActionType {
			case ActionCreateTable:
				var inline []constraints.Constraint
				if editor, ok := m.SchemaEditor.(interface {
					CreateTableWithConstraints(context.Context, Table, []constraints.Constraint, bool) error
				}); ok && i == 0 && working == nil {
					// A new table can include constraints before its indexes are added.
					// Stop at any action that could depend on the earlier schema.
					for inlineUntil = i + 1; inlineUntil < len(n.mig.Actions); inlineUntil++ {
						next := n.mig.Actions[inlineUntil]
						if next.ActionType == ActionAddIndex {
							continue
						}
						if next.ActionType != ActionAddConstraint {
							break
						}
						var resolved constraints.Constraint
						resolved, err = resolveConstraint(next)
						if err != nil {
							break
						}
						inline = append(inline, resolved)
					}
					if err != nil {
						break
					}
					if len(inline) > 0 {
						err = editor.CreateTableWithConstraints(ctx, n.mig.Table, inline, false)
						break
					}
				}
				err = m.SchemaEditor.CreateTable(ctx, n.mig.Table, false)

			case ActionDropTable:
				err = m.SchemaEditor.DropTable(ctx, action.Table.Old, false)

			case ActionRenameTable:
				err = m.SchemaEditor.RenameTable(ctx, action.Table.Old, action.Table.New.TableName())
				if working != nil {
					working.Table = action.Table.New.TableName()
				}

			case ActionAddField:
				if !action.Field.New.UseInDB {
					continue
				}

				action.Field.New.Table = n.mig.Table
				action.Field.New.Field, _ = defs.Field(action.Field.New.Name)
				err = m.SchemaEditor.AddField(ctx, n.mig.Table, *action.Field.New)
				if working != nil {
					working.Fields.Set(action.Field.New.Name, *action.Field.New)
				}

			case ActionAlterField:
				if !(action.Field.New.UseInDB && action.Field.Old.UseInDB) {
					continue
				}

				action.Field.Old.Table = n.mig.Prev.Table
				action.Field.Old.Field, _ = defs.Field(action.Field.Old.Name)

				action.Field.New.Table = n.mig.Table
				action.Field.New.Field, _ = defs.Field(action.Field.New.Name)

				var alterTable Table = n.mig.Table
				if working != nil {
					alterTable = working
				}
				err = m.SchemaEditor.AlterField(ctx, alterTable, *action.Field.Old, *action.Field.New)
				if working != nil {
					working.Fields.Set(action.Field.New.Name, *action.Field.New)
				}
			case ActionAddConstraint:
				if i < inlineUntil {
					continue
				}
				var resolved constraints.Constraint
				resolved, err = resolveConstraint(action)
				if err != nil {
					break
				}
				var targetTable = n.mig.Table
				if working != nil {
					targetTable = working
				}
				err = m.SchemaEditor.AddConstraint(ctx, targetTable, resolved)
				if err == nil && working != nil {
					working.Constraint = append(working.Constraint, resolved)
				}

			case ActionDropConstraint:
				if action.Constraint == nil || action.Constraint.Old == nil {
					return fmt.Errorf("failed to apply migration %q: drop_constraint action has nil constraint", n.mig.FileName())
				}
				if res == nil && CompilerForModel != nil {
					res = resolver.New(ctx, n.mig.Table.Object, CompilerForModel(n.mig.Table.Object))
				}
				var targetTable = n.mig.Table
				if working != nil {
					targetTable = working
				}
				var toDrop = action.Constraint.Old
				if res != nil {
					func() {
						defer func() { _ = recover() }()
						toDrop = res.ResolveExpression(action.Constraint.Old).(constraints.Constraint)
					}()
				}
				err = m.SchemaEditor.DropConstraint(ctx, targetTable, toDrop)
				if err == nil && working != nil {
					dropID := action.Constraint.Old.ID()
					working.Constraint = slices.DeleteFunc(working.Constraint, func(c constraints.Constraint) bool {
						return c != nil && c.ID() == dropID
					})
				}

			case ActionRemoveField:
				if !action.Field.Old.UseInDB {
					continue
				}
				action.Field.Old.Table = n.mig.Table
				action.Field.Old.Field, _ = defs.Field(action.Field.Old.Name)
				err = m.SchemaEditor.RemoveField(ctx, n.mig.Table, *action.Field.Old)
				if working != nil {
					working.Fields.Delete(action.Field.Old.Name)
				}
			case ActionAddIndex:
				action.Index.New.table = n.mig.Table
				err = m.SchemaEditor.AddIndex(ctx, n.mig.Table, *action.Index.New, false)
			case ActionDropIndex:
				action.Index.Old.table = n.mig.Table
				err = m.SchemaEditor.DropIndex(ctx, n.mig.Table, *action.Index.Old, false)
			case ActionRenameIndex:
				action.Index.Old.table = n.mig.Table
				action.Index.New.table = n.mig.Table
				err = m.SchemaEditor.RenameIndex(ctx, n.mig.Table, action.Index.Old.Name(), action.Index.New.Name())
			case ActionExecGoCode:
				err = ExecMigrateFunc(ctx, m, n.mig.fileName, n.mig.Table)
			// case ActionAlterUniqueTogether:
			// 	err = m.SchemaEditor.AlterUniqueTogether(action.Table.New, action.Field.New.Unique)
			// case ActionAlterIndexTogether:
			// 	err = m.SchemaEditor.AlterIndexTogether(action.Table.New, action.Field.New.Index)
			default:
				return fmt.Errorf("unknown action type %d", action.ActionType)
			}

			if err != nil {
				return errors.Wrapf(
					err, "failed to apply migration %q", n.mig.FileName(),
				)
			}
		}
		err = m.SchemaEditor.StoreMigration(
			ctx,
			n.mig.AppName,
			n.mig.ModelName,
			n.mig.FileName(),
		)
		if err != nil {
			return errors.Wrapf(
				err, "failed to store migration %q", n.mig.Name,
			)
		}
	}

	if err := transaction.Commit(ctx); err != nil {
		return errors.Wrap(err, "failed to commit transaction")
	}

	return nil
}

type NeedsToMigrateInfo struct {
	model *contenttypes.BaseContentType[attrs.Definer]
	mig   *MigrationFile
	app   django.AppConfig
}

func (n *NeedsToMigrateInfo) Model() attrs.Definer {
	if n.model == nil {
		return nil
	}
	return n.model.New()
}

func (n *NeedsToMigrateInfo) Migration() *MigrationFile {
	return n.mig
}

func (n *NeedsToMigrateInfo) App() django.AppConfig {
	return n.app
}

func (m *MigrationEngine) NeedsToMigrate(ctx context.Context, apps ...string) ([]NeedsToMigrateInfo, error) {

	if len(apps) == 0 {
		apps = m.apps.Keys()
	}

	if err := m.SchemaEditor.Setup(ctx); err != nil {
		return nil, errors.Wrap(err, "failed to setup schema editor")
	}

	var migrations, err = m.ReadMigrations(apps...)
	if err != nil {
		return nil, errors.Wrap(err, "failed to read migrations")
	}

	m.Migrations = make(map[string]map[string][]*MigrationFile)
	m.dependencies = make(map[string]map[string][]*MigrationFile)
	for _, migration := range migrations {
		m.storeMigration(migration)
	}

	var needsToMigrate = make([]NeedsToMigrateInfo, 0)
	for _, appName := range apps {
		var app, ok = m.apps.Get(appName)
		if !ok || app == nil {
			return nil, fmt.Errorf("app %q not found in migration engines' apps list", appName)
		}

		for _, model := range app.Models() {
			var cType = contenttypes.NewContentType(model)
			var modelName = cType.Model()

			var last = m.GetLastMigration(appName, modelName)
			if last == nil {
				logger.Debugf(ctx,

					"No migrations found for %s.%s in %v", appName, modelName, m.Migrations)
				continue
			}

			var hasApplied, err = m.SchemaEditor.HasMigration(
				ctx,
				last.AppName,
				last.ModelName,
				last.FileName(),
			)
			if err != nil {
				return nil, errors.Wrapf(
					err, "failed to check if migration %q has been applied", last.Name,
				)
			}

			if !hasApplied {
				needsToMigrate = append(needsToMigrate, NeedsToMigrateInfo{
					model: cType,
					mig:   last,
					app:   app,
				})
			}
		}
	}

	return needsToMigrate, nil
}

func (m *MigrationEngine) NeedsToMakeMigrations(ctx context.Context, apps ...string) ([]*contenttypes.BaseContentType[attrs.Definer], error) {

	if len(apps) == 0 {
		apps = m.apps.Keys()
	}

	if err := m.SchemaEditor.Setup(ctx); err != nil {
		return nil, errors.Wrap(err, "failed to setup schema editor")
	}

	var migrations, err = m.ReadMigrations(apps...)
	if err != nil {
		return nil, errors.Wrap(err, "failed to read migrations")
	}

	m.Migrations = make(map[string]map[string][]*MigrationFile)
	m.dependencies = make(map[string]map[string][]*MigrationFile)
	for _, migration := range migrations {
		m.storeMigration(migration)
	}

	var needsToMigrate = make([]*contenttypes.BaseContentType[attrs.Definer], 0)
	for _, appName := range apps {
		var app, ok = m.apps.Get(appName)
		if !ok || app == nil {
			return nil, fmt.Errorf("app %q not found in migration engines' apps list", appName)
		}

		for _, model := range app.Models() {
			if !CheckCanMigrate(model) {
				continue
			}
			var cType = contenttypes.NewContentType(model)
			var modelName = cType.Model()

			// Build current table state
			var currTable = NewModelTable(cType.New())

			// Compare to last migration
			var mig, err = m.NewMigration(appName, modelName, currTable, cType)
			if err != nil {
				return nil, fmt.Errorf("MakeMigrations: failed to generate migration for %s: %w", modelName, err)
			}

			var last = m.GetLastMigration(
				mig.AppName, mig.ModelName,
			)
			var newMigrationNeeded bool = true
			newMigrationNeeded = m.makeMigrationDiff(
				mig, last, mig.Table,
			)

			if newMigrationNeeded {
				needsToMigrate = append(needsToMigrate, cType)
			}
		}
	}

	return needsToMigrate, nil
}

func (m *MigrationEngine) MakeMigrations(ctx context.Context, apps ...string) error {

	if len(apps) == 0 {
		apps = m.apps.Keys()
	}

	if err := m.SchemaEditor.Setup(ctx); err != nil {
		return errors.Wrap(err, "failed to setup schema editor")
	}

	var migrations, err = m.ReadMigrations(apps...)
	if err != nil {
		return errors.Wrap(err, "failed to read migrations")
	}

	m.Migrations = make(map[string]map[string][]*MigrationFile)
	m.dependencies = make(map[string]map[string][]*MigrationFile)
	for _, migration := range migrations {
		m.storeMigration(migration)
	}

	var (
		migrationList   = make([]*MigrationFile, 0)
		dependencies    = make(map[string]map[string]*MigrationFile)
		migrationsFound = false
	)

	for _, appName := range apps {
		var app, ok = m.apps.Get(appName)
		if !ok || app == nil {
			return fmt.Errorf("app %q not found in migration engines' apps list", appName)
		}

		for _, model := range app.Models() {

			if !CheckCanMigrate(model) {
				logger.Debugf(ctx,

					"Skipping model %T, migrations are disabled", model)
				continue
			}

			var cType = contenttypes.NewContentType(model)
			var modelName = cType.Model()

			var appLabel = appName
			var model = modelName

			// Build current table state
			var currTable = NewModelTable(cType.New())

			// Compare to last migration
			var mig, err = m.NewMigration(appLabel, model, currTable, cType)
			if err != nil {
				return fmt.Errorf("MakeMigrations: failed to generate migration for %s: %w", modelName, err)
			}

			var last = m.GetLastMigration(mig.AppName, mig.ModelName)
			if !m.makeMigrationDiff(mig, last, mig.Table) {
				logger.Debugf(ctx,

					"No changes detected for model %s.%s, (checked %s), skipping migration",
					mig.AppName, mig.ModelName, last.FileName(),
				)
				continue
			}

			migrationsFound = true

			mig.Name = generateMigrationFileName(mig)

			logger.Debugf(ctx,

				"Creating migration file %q for model \"%s.%s\"",
				mig.FileName(), mig.AppName, mig.ModelName,
			)

			m.storeDependency(mig)

			migrationList = append(migrationList, mig)
			if dependencies[mig.AppName] == nil {
				dependencies[mig.AppName] = make(map[string]*MigrationFile)
			}
			dependencies[mig.AppName][mig.ModelName] = mig
		}
	}

	if !migrationsFound {
		return ErrNoChanges
	}

	// Check for dependencies and write migration files
	for _, mig := range migrationList {

		var cols = mig.Table.Columns()
		if len(cols) == 0 && len(mig.Actions) == 0 {
			continue
		}

		// Check for dependencies
	colLoop:
		for _, col := range cols {

			if col.Rel != nil {

				if col.Rel.IsLazy() { // translates to `m.TargetModel.LazyModelKey != ""`
					var relModelKey = col.Rel.TargetModel.LazyModelKey
					mig.addLazyDependency(relModelKey)
				} else {
					var relApp = getModelApp(col.Rel.TargetModel.Object())
					if relApp == nil {
						//	logger.Warnf(
						//		"Could not find app for model %T, related to migration %q/%q",
						//		col.Rel.TargetModel.New(), mig.AppName, mig.ModelName,
						//	)
						//	continue colLoop
						return fmt.Errorf(
							"could not find app for model %T, related to migration %q/%q",
							col.Rel.TargetModel.Object(), mig.AppName, mig.ModelName,
						)
					}

					var (
						relAppName  = relApp.Name()
						relModel    = col.Rel.TargetModel.ContentType().Model()
						depMigs, ok = m.dependencies[relAppName][relModel]
						// depMig, ok = dependencies[relAppName][relModel]
					)
					if !ok || len(depMigs) == 0 {
						logger.Warnf(ctx,

							"Dependency %q/%q not found for migration %q/%q",
							relAppName, relModel, mig.AppName, mig.ModelName,
						)
						continue
					}

					// walk old migrations and check if the latest dependency
					// migration is already in the list of dependencies of
					// one of the older migrations
					var (
						depMig    = depMigs[len(depMigs)-1]
						appMigs   map[string][]*MigrationFile
						modelMigs []*MigrationFile
					)

					appMigs, ok = m.dependencies[mig.AppName]
					if !ok {
						goto addDep
					}

					modelMigs, ok = appMigs[mig.ModelName]
					if !ok {
						goto addDep
					}

					// check if the dependency migration is already in the list of dependencies
					// of the current models' migration files
					if len(modelMigs) >= 2 {
						var modelMigs = modelMigs[:len(modelMigs)-1]
						for i := len(modelMigs) - 1; i >= 0; i-- {
							var mig = modelMigs[i]
							for _, oldDep := range mig.Dependencies {
								if oldDep.AppName == relAppName && oldDep.ModelName == relModel && oldDep.Name == depMig.FileName() {
									continue colLoop
								}
							}
						}
					}

					// add dependency to the migration file
				addDep:
					logger.Debugf(ctx,

						"Adding dependency \"%s/%s\" to migration \"%s/%s\"",
						depMig.ModelName, depMig.FileName(), mig.ModelName, mig.FileName(),
					)

					if relAppName != mig.AppName || relModel != mig.ModelName {
						mig.addDependency(relAppName, relModel, depMig.FileName())
					}
				}
			}
		}

		// Write the migration file
		if m.Fake {
			logger.Debugf(ctx,

				"Skipping writing migration file %q for model %s.%s in fake mode",
				mig.FileName(), mig.AppName, mig.ModelName,
			)
			continue
		}

		if err := m.WriteMigration(mig); err != nil {
			return err
		}
	}

	return nil
}

type node struct {
	mig      *migrationFileInfo
	deps     []*node
	visited  bool
	visiting bool
}

type migrationFileInfo struct {
	*MigrationFile
	migrated bool
}

func (m *MigrationEngine) buildDependencyGraph(migrations []*migrationFileInfo) ([]*node, error) {
	var nodeMap = make(map[string]*node)

	// helper to create a unique key for lookup
	var key = func(m *migrationFileInfo) string {
		return fmt.Sprintf("%s:%s:%s", m.AppName, m.ModelName, m.FileName())
	}

	// Step 1: Create node for each migration
	for _, m := range migrations {
		nodeMap[key(m)] = &node{mig: m}
	}

	// Step 2: Link dependencies
	for _, n := range nodeMap {
		// dependencyLoop:
		for _, dep := range n.mig.Dependencies {
			depKey := fmt.Sprintf("%s:%s:%s", dep.AppName, dep.ModelName, dep.Name)
			depNode, ok := nodeMap[depKey]
			if !ok {

				//var appMigs, ok = m.dependencies[n.mig.AppName]
				//if !ok {
				//	return nil, fmt.Errorf("dependency %q not found", depKey)
				//}

				//modelMigs, ok := appMigs[n.mig.ModelName]
				//if ok && len(modelMigs) >= 2 {
				//	var modelMigs = modelMigs[:len(modelMigs)-1]
				//	for i := len(modelMigs) - 1; i >= 0; i-- {
				//		var mig = modelMigs[i]
				//		for _, oldDep := range mig.Dependencies {
				//			if oldDep.AppName == dep.AppName && oldDep.ModelName == dep.ModelName {
				//				continue dependencyLoop
				//			}
				//		}
				//	}
				//}

				// ------- comment this out to ignore missing dependencies
				//deps, ok := m.dependencies[dep.AppName]
				//if !ok {
				//	return nil, fmt.Errorf("dependency %q not found", depKey)
				//}
				//depMigs, ok := deps[dep.ModelName]
				//if !ok || len(depMigs) == 0 {
				return nil, fmt.Errorf("dependency %q not found for migration %q/%q: %+v", depKey, n.mig.AppName, n.mig.ModelName, nodeMap)
				//}
				//depNode = &node{mig: depMigs[len(depMigs)-1]}
				// ------- comment this out to ignore missing dependencies
			}
			n.deps = append(n.deps, depNode)
		}

		if prev := n.mig.Prev; prev != nil {
			if prevNode, ok := nodeMap[fmt.Sprintf("%s:%s:%s", prev.AppName, prev.ModelName, prev.FileName())]; ok {
				n.deps = append(n.deps, prevNode)
			}
		}

		for _, lazyDep := range n.mig.LazyDependencies {
			// lazy dependencies are loaded using contenttypes.LoadModel()
			var lazyModel = contenttypes.LoadModel(lazyDep)
			var app = getModelApp(lazyModel.Object())
			if app == nil {
				return nil, fmt.Errorf("could not find app for lazy model %T, related to migration %q/%q", lazyModel.Object(), n.mig.AppName, n.mig.ModelName)
			}

			var cType = contenttypes.NewContentType(lazyModel.Object())
			if cType == nil {
				return nil, fmt.Errorf("could not create content type for lazy model %T, related to migration %q/%q", lazyModel.Object(), n.mig.AppName, n.mig.ModelName)
			}

			var lastMigration = m.GetLastMigration(app.Name(), cType.Model())
			if lastMigration == nil {
				return nil, fmt.Errorf("lazy dependency %q has no migrations for migration %q/%q", lazyDep, n.mig.AppName, n.mig.ModelName)
			}
			var depKey = fmt.Sprintf("%s:%s:%s", app.Name(), cType.Model(), lastMigration.FileName())
			depNode, ok := nodeMap[depKey]
			if !ok {
				return nil, fmt.Errorf("lazy dependency %q not found for migration %q/%q", depKey, n.mig.AppName, n.mig.ModelName)
			}
			n.deps = append(n.deps, depNode)
		}
	}

	// Step 3: Topological sort
	var ordered []*node
	var visit func(n *node) error
	visit = func(n *node) error {
		if n.visited {
			return nil
		}
		if n.visiting {
			// return nil
			return fmt.Errorf("cyclic dependency detected for migration: %s", key(n.mig))
		}
		n.visiting = true
		for _, dep := range n.deps {
			if err := visit(dep); err != nil {
				return err
			}
		}
		n.visited = true
		n.visiting = false
		ordered = append(ordered, n)
		return nil
	}

	for _, n := range nodeMap {
		if !n.visited {
			if err := visit(n); err != nil {
				return nil, err
			}
		}
	}

	return ordered, nil
}

// makeMigrationDiff diffs the last migration with the current table state and returns true if a migration is needed.
func (m *MigrationEngine) makeMigrationDiff(migration *MigrationFile, last *MigrationFile, table *ModelTable) (shouldMigrate bool) {
	if last == nil || last.Table == nil {
		migration.addAction(ActionCreateTable, nil, nil, nil, nil)
		m.Log(ActionCreateTable, migration, unchanged(table), nil, nil, nil)

		for _, idx := range table.Indexes() {
			migration.addAction(ActionAddIndex, nil, nil, changed(nil, &idx), nil)
			m.Log(ActionAddIndex, migration, unchanged(table), nil, unchanged(&idx), nil)
		}

		for _, c := range table.Constraints() {
			migration.addAction(ActionAddConstraint, nil, nil, nil, changed(nil, c))
			m.Log(ActionAddConstraint, migration, unchanged(table), nil, nil, unchanged(c))
		}

		return true
	}

	var lastAppliedTable = last.Table
	if table == nil {
		migration.addAction(ActionDropTable, changed(lastAppliedTable, nil), nil, nil, nil)
		m.Log(ActionDropTable, migration, unchanged(lastAppliedTable), nil, nil, nil)
		return true
	}

	if lastAppliedTable.TableName() != table.TableName() {
		migration.addAction(ActionRenameTable, changed(lastAppliedTable, table), nil, nil, nil)
		m.Log(ActionRenameTable, migration, changed(lastAppliedTable, table), nil, nil, nil)
		shouldMigrate = true
	}

	var (
		oldConstraints   = lastAppliedTable.Constraints()
		newConstraints   = table.Constraints()
		oldConstraintMap = make(map[string]constraints.Constraint, len(oldConstraints))
		newConstraintMap = make(map[string]constraints.Constraint, len(newConstraints))
	)
	for _, c := range oldConstraints {
		if c != nil {
			oldConstraintMap[c.ID()] = c
		}
	}
	for _, c := range newConstraints {
		if c != nil {
			newConstraintMap[c.ID()] = c
		}
	}

	for _, oldC := range oldConstraints {
		if oldC == nil {
			continue
		}
		var newC, exists = newConstraintMap[oldC.ID()]
		if !exists || !constraintsEqual(oldC, newC) {
			migration.addAction(ActionDropConstraint, nil, nil, nil, changed(oldC, constraints.Constraint(nil)))
			m.Log(ActionDropConstraint, migration, unchanged(table), nil, nil, changed(oldC, constraints.Constraint(nil)))
			shouldMigrate = true
		}
	}

	var added, removed, diffs = table.Diff(lastAppliedTable)

	for _, col := range added {
		migration.addAction(ActionAddField, nil, unchanged(&col), nil, nil)
		m.Log(ActionAddField, migration, unchanged(table), unchanged(&col), nil, nil)
		shouldMigrate = true
	}

	for _, col := range removed {
		migration.addAction(ActionRemoveField, nil, changed(&col, nil), nil, nil)
		m.Log(ActionRemoveField, migration, unchanged(table), changed(&col, nil), nil, nil)
		shouldMigrate = true
	}

	for _, col := range diffs {
		migration.addAction(ActionAlterField, nil, changed(&col.Old, &col.New), nil, nil)
		m.Log(ActionAlterField, migration, unchanged(table), changed(&col.Old, &col.New), nil, nil)
		shouldMigrate = true
	}

	var (
		oldIndexes  = lastAppliedTable.Indexes()
		newIndexes  = table.Indexes()
		oldIndexMap = make(map[string]Index, len(oldIndexes))
		newIndexMap = make(map[string]Index, len(newIndexes))
	)

	for _, idx := range oldIndexes {
		oldIndexMap[idx.Name()] = idx
	}

	for _, idx := range newIndexes {
		newIndexMap[idx.Name()] = idx
	}

	// Detect and rename matching indexes with different names
	for oldName, oldIdx := range oldIndexMap {
		if _, ok := newIndexMap[oldName]; ok {
			continue
		}
		for newName, candidate := range newIndexMap {
			if _, ok := oldIndexMap[newName]; ok {
				continue
			}
			if indexesEqual(oldIdx, candidate) {
				delete(oldIndexMap, oldName)
				delete(newIndexMap, newName)
				migration.addAction(ActionRenameIndex, nil, nil, changed(&oldIdx, &candidate), nil)
				m.Log(ActionRenameIndex, migration, unchanged(table), nil, changed(&oldIdx, &candidate), nil)
				shouldMigrate = true
				break
			}
		}
	}

	// Drop removed or changed indexes
	for name, oldIdx := range oldIndexMap {
		var newIdx, exists = newIndexMap[name]
		if !exists || !indexesEqual(oldIdx, newIdx) {
			migration.addAction(ActionDropIndex, nil, nil, changed(&oldIdx, nil), nil)
			m.Log(ActionDropIndex, migration, unchanged(table), nil, changed(&oldIdx, nil), nil)
			shouldMigrate = true
		}
	}

	// Add new or changed indexes
	for name, newIdx := range newIndexMap {
		var oldIdx, exists = oldIndexMap[name]
		if !exists || !indexesEqual(oldIdx, newIdx) {
			migration.addAction(ActionAddIndex, nil, nil, changed(nil, &newIdx), nil)
			m.Log(ActionAddIndex, migration, unchanged(table), nil, unchanged(&newIdx), nil)
			shouldMigrate = true
		}
	}

	for _, newC := range newConstraints {
		if newC == nil {
			continue
		}
		var oldC, exists = oldConstraintMap[newC.ID()]
		if !exists || !constraintsEqual(oldC, newC) {
			migration.addAction(ActionAddConstraint, nil, nil, nil, changed(constraints.Constraint(nil), newC))
			m.Log(ActionAddConstraint, migration, unchanged(table), nil, nil, unchanged(newC))
			shouldMigrate = true
		}
	}

	return shouldMigrate
}

func (e *MigrationEngine) NewMigration(appName, modelName string, newTable *ModelTable, def *contenttypes.BaseContentType[attrs.Definer]) (*MigrationFile, error) {
	// load latest applied migration if it exists
	var last = e.GetLastMigration(appName, modelName)

	// Get last order
	var nextOrder = 1
	if last != nil {
		nextOrder = last.Order + 1
	}

	// Name this migration something useful later on
	var name = "auto_generated"

	// Build tables map
	return &MigrationFile{
		AppName:     appName,
		ModelName:   modelName,
		ContentType: def,
		Name:        name,
		Order:       nextOrder,
		Table:       newTable,
	}, nil
}

// store a dependency in the migration map
//
// this is used to keep track of the dependencies between migration files
// so that they can be applied in the correct order
func (m *MigrationEngine) storeDependency(mig *MigrationFile) {
	if m.dependencies == nil {
		m.dependencies = make(map[string]map[string][]*MigrationFile)
	}

	storeInMap(m.dependencies, mig)
}

// storeMigration stores the migration file in the migration map.
//
// it will also automatically store a copy of the migration file in the dependencies
func (m *MigrationEngine) storeMigration(mig *MigrationFile) {
	if m.Migrations == nil {
		m.Migrations = make(map[string]map[string][]*MigrationFile)
	}

	storeInMap(m.Migrations, mig)

	m.storeDependency(mig)
}

func latestFromMap(m map[string]map[string][]*MigrationFile, appName, modelName string) (file *MigrationFile) {
	if m == nil {
		return nil
	}

	var appMigrations, ok = m[appName]
	if !ok {
		return nil
	}

	modelMigrations, ok := appMigrations[modelName]
	if !ok || len(modelMigrations) == 0 {
		return nil
	}

	var (
		firstTableIndex int
		_firstTable     *ModelTable
		_latestTable    *ModelTable
	)

	for i, mig := range modelMigrations {
		if mig.Table == nil {
			mig.Table = _latestTable
		} else {
			_latestTable = mig.Table
		}

		if _firstTable == nil && _latestTable != nil {
			firstTableIndex = i
			_firstTable = _latestTable
		}
	}

	if firstTableIndex != 0 && firstTableIndex < len(modelMigrations) {
		for i := firstTableIndex; i >= 0; i-- {
			modelMigrations[i].Table = _firstTable
		}
	}

	return modelMigrations[len(modelMigrations)-1]
}

func storeInMap(m map[string]map[string][]*MigrationFile, mig *MigrationFile) {
	var appMigrations, ok = m[mig.AppName]
	if !ok {
		appMigrations = make(map[string][]*MigrationFile)
		m[mig.AppName] = appMigrations
	}

	modelMigrations, ok := appMigrations[mig.ModelName]
	if !ok {
		modelMigrations = make([]*MigrationFile, 0)
		appMigrations[mig.ModelName] = modelMigrations
	}

	modelMigrations = append(modelMigrations, mig)
	appMigrations[mig.ModelName] = modelMigrations
}

func indexesEqual(a, b Index) bool {
	if a.Unique != b.Unique || a.Type != b.Type {
		return false
	}

	if len(a.Fields) != len(b.Fields) {
		return false
	}

	for i := range a.Fields {
		if a.Fields[i] != b.Fields[i] {
			return false
		}
	}

	return true
}

func constraintsEqual(a, b constraints.Constraint) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if a.ID() != b.ID() || a.Type() != b.Type() || a.ErrorMessage() != b.ErrorMessage() {
		return false
	}
	opts := deconstruct.Constructors.JSONOptions()
	ba, errA := json.Marshal(a, opts, json.Deterministic(true))
	bb, errB := json.Marshal(b, opts, json.Deterministic(true))
	if errA == nil && errB == nil {
		return string(ba) == string(bb)
	}
	return reflect.DeepEqual(a, b)
}

// WriteMigration writes the migration file to the specified path.
//
// The migration file is used to apply the migrations to the database.
func (e *MigrationEngine) WriteMigration(migration *MigrationFile) error {
	var dirName string
	if migration.Prev != nil && migration.Prev.dirName != "" {
		dirName = migration.Prev.dirName
	} else if last := e.GetLastMigration(migration.AppName, migration.ModelName); last != nil && last.dirName != "" {
		dirName = last.dirName
	}

	if dirName == "" {
		dirName = migration.ModelName
		if idx := strings.IndexByte(dirName, '['); idx > 0 {
			var sb strings.Builder
			sb.WriteString(dirName[:idx])
			args := strings.TrimSuffix(dirName[idx+1:], "]")
			for _, rawTok := range strings.FieldsFunc(args, func(r rune) bool {
				return r == '[' || r == ']' || r == ',' || r == ';' || r == ' ' || r == '\t'
			}) {
				tok := strings.TrimLeft(rawTok, "*")
				if slash := strings.LastIndexByte(tok, '/'); slash >= 0 {
					tok = tok[slash+1:]
				}
				var cleaned strings.Builder
				prevUnderscore := false
				for _, r := range tok {
					if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
						cleaned.WriteRune(r)
						prevUnderscore = false
					} else if !prevUnderscore && cleaned.Len() > 0 {
						cleaned.WriteByte('_')
						prevUnderscore = true
					}
				}
				if s := strings.TrimRight(cleaned.String(), "_"); s != "" {
					sb.WriteByte('_')
					sb.WriteString(s)
				}
			}
			dirName = sb.String()
		}
	}

	if migration.ModelName != dirName {
		canonicalName := migration.ModelName
		if migration.ContentType != nil && migration.ContentType.TypeName() != "" {
			canonicalName = migration.ContentType.TypeName()
		}

		nameFilePath := filepath.Join(e.BasePath, migration.AppName, dirName, MODEL_NAME_FILE)
		existingBytes, err := os.ReadFile(nameFilePath)
		switch {
		case errors.Is(err, os.ErrNotExist):
			if err := os.MkdirAll(filepath.Dir(nameFilePath), 0755); err != nil {
				return errors.Wrapf(err, "failed to create directory %q", filepath.Dir(nameFilePath))
			}
			if err := os.WriteFile(nameFilePath, []byte(canonicalName), 0644); err != nil {
				return errors.Wrapf(err, "failed to write migration model file name %q", nameFilePath)
			}
		case err != nil:
			return errors.Wrapf(err, "failed to read migration model name file %q", nameFilePath)
		default:
			existing := strings.TrimSpace(string(existingBytes))
			sameModel := existing == canonicalName || existing == migration.ModelName
			if !sameModel {
				def := contenttypes.DefinitionForType(existing)
				if def == nil {
					def = contenttypes.DefinitionForType(migration.AppName + "." + existing)
				}
				if def != nil {
					sameModel = def.ContentType().TypeName() == canonicalName || def.ContentType().Model() == migration.ModelName
				}
			}
			if !sameModel {
				return fmt.Errorf(
					"migration directory %q belongs to model %q, cannot write migration for %q",
					filepath.Dir(nameFilePath), existing, canonicalName,
				)
			}
		}
	}

	var filePath = filepath.Join(e.BasePath, migration.AppName, dirName, migration.FileName())
	if _, err := os.Stat(filePath); err == nil {
		return fmt.Errorf("migration file %q already exists", filePath)
	}

	var data, err = json.Marshal(migration, deconstruct.Constructors.JSONOptions(), jsontext.WithIndent("  "))
	if err != nil {
		return errors.Wrapf(err, "failed to marshal migration file %q", filePath)
	}

	if err := os.MkdirAll(filepath.Dir(filePath), 0755); err != nil {
		return errors.Wrapf(err, "failed to create directory %q", filepath.Dir(filePath))
	}

	if err := os.WriteFile(filePath, data, 0644); err != nil {
		return errors.Wrapf(err, "failed to write migration file %q", filePath)
	}

	migration.dirName = dirName
	return nil
}

// ReadMigrations reads the migration files from the specified path and returns a list of migration files.
//
// These migration files are used to apply the migrations to the database.
func (e *MigrationEngine) ReadMigrations(apps ...string) ([]*MigrationFile, error) {

	os.MkdirAll(e.BasePath, 0755)

	if len(apps) == 0 {
		apps = e.apps.Keys()
	}

	var (
		migrations   = make([]*MigrationFile, 0)
		lastTableMap = make(map[reflect.Type]*ModelTable)
		lastMigMap   = make(map[reflect.Type]*MigrationFile)
	)
	for _, appName := range apps {
		app, ok := e.apps.Get(appName)
		if !ok || app == nil {
			return nil, fmt.Errorf("app %q not found in migration engines' apps list", appName)
		}

		fSys, ok := e.MigrationFilesystems[appName]
		if !ok {
			// no actual issue, just means no special filesystem for this app
			//	logger.Debugf(
			//		"Skip reading migrations FS for app %q, no migration filesystem found", appName,
			//	)
			continue
		}

		entries, err := fs.ReadDir(fSys, ".")
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, errors.Wrapf(
				err, "failed to read migration filesystem for app %q", appName,
			)
		} else if err != nil {
			continue
		}

		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}

			model, modelName, err := resolveModelMigrationDir(fSys, app, entry.Name(), entry.Name())
			if err != nil {
				return nil, err
			}
			if model == nil {
				logger.Warnf(context.Background(),

					"Skip reading migrations for model %q.%q, not found in migration engines' apps list",
					appName, modelName,
				)
				continue
			}

			migrationFiles, err := e.readMigrationDirFS(
				fSys, entry.Name(),
				appName, modelName,
				reflect.TypeOf(model),
				lastMigMap, lastTableMap,
			)
			if err != nil {
				return nil, errors.Wrapf(
					err, "failed to read app's migration directory %q", entry.Name(),
				)
			}

			migrations = append(migrations, migrationFiles...)
		}
	}

	var mfs = filesystem.NewMultiFS()
	for _, dir := range e.Dirs() {
		var path = filepath.FromSlash(dir)
		path = filepath.ToSlash(path)
		mfs.Add(os.DirFS(path), nil)
	}

	var directories, err = fs.ReadDir(mfs, ".")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return []*MigrationFile{}, nil
	} else if err != nil {
		return nil, errors.Wrapf(
			err, "failed to read migration directories %v", e.Dirs(),
		)
	}

	for _, appMigrationDir := range directories {
		if !appMigrationDir.IsDir() {
			continue
		}

		var workingPath = appMigrationDir.Name()
		if _, err = fs.Stat(mfs, workingPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, errors.Wrapf(
				err, "failed to stat migration directory %q", workingPath,
			)
		}

		var files, err = fs.ReadDir(mfs, workingPath)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, errors.Wrapf(
				err, "failed to read migration directory %q", workingPath,
			)
		}

		app, ok := e.apps.Get(appMigrationDir.Name())
		if !ok || app == nil || !slices.Contains(apps, appMigrationDir.Name()) {
			logger.Warnf(context.Background(),

				"Skip reading migrations for app %q, not found in migration engines' apps list", appMigrationDir.Name(),
			)
			// no actual issue, just means no migrations for this app, or the app is currently not registered
			// in the migration engine, so we skip it
			continue
			// panic(fmt.Sprintf("app %q not found in migration engines' apps list", appMigrationDir.Name()))
		}

		for _, modelMigrationDir := range files {
			if !modelMigrationDir.IsDir() {
				continue
			}

			filesDir := filepath.Join(workingPath, modelMigrationDir.Name())
			model, modelName, err := resolveModelMigrationDir(mfs, app, filesDir, modelMigrationDir.Name())
			if err != nil {
				return nil, err
			}
			if model == nil {
				logger.Warnf(context.Background(),

					"Skip reading migrations for model %q.%q, not found in migration engines' apps list",
					appMigrationDir.Name(), modelName,
				)
				continue
			}

			migrationFiles, err := e.readMigrationDirFS(
				mfs, filesDir,
				appMigrationDir.Name(), modelName,
				reflect.TypeOf(model),
				lastMigMap, lastTableMap,
			)
			if err != nil {
				return nil, errors.Wrapf(
					err, "failed to read migration directory %q for app %q", filesDir,
					appMigrationDir.Name(),
				)
			}

			migrations = append(migrations, migrationFiles...)
		}
	}

	slices.SortStableFunc(migrations, func(a, b *MigrationFile) int {
		if a.Order < b.Order {
			return -1
		}
		if a.Order > b.Order {
			return 1
		}
		return 0
	})

	return migrations, nil
}

func resolveModelMigrationDir(mfs fs.FS, app django.AppConfig, dirPath, dirName string) (attrs.Definer, string, error) {
	appName := app.Name()
	rawName := dirName
	modelNameBytes, err := fs.ReadFile(mfs, filepath.ToSlash(filepath.Join(dirPath, MODEL_NAME_FILE)))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, "", errors.Wrapf(
			err, "failed to read migration model name file in directory %q for app %q", dirPath, appName,
		)
	default:
		if trimmed := strings.TrimSpace(string(modelNameBytes)); trimmed != "" {
			rawName = trimmed
		}
	}

	findModel := func(name string) (attrs.Definer, bool) {
		if model, ok := getModelByApp(appName, name); ok && model != nil {
			return model, true
		}
		for _, m := range app.Models() {
			if contenttypes.NewContentType(m).Model() == name {
				return m, true
			}
		}
		return nil, false
	}

	if model, ok := findModel(rawName); ok {
		return model, rawName, nil
	}

	def := contenttypes.DefinitionForType(rawName)
	if def == nil {
		def = contenttypes.DefinitionForType(appName + "." + rawName)
	}
	if def != nil {
		canonicalModel := def.ContentType().Model()
		if model, ok := findModel(canonicalModel); ok {
			return model, canonicalModel, nil
		}
	}

	return nil, rawName, nil
}

func (e *MigrationEngine) readMigrationDirFS(dir fs.FS, dirPath, appName, modelName string, typ reflect.Type, lastMigMap map[reflect.Type]*MigrationFile, lastTableMap map[reflect.Type]*ModelTable) ([]*MigrationFile, error) {
	dirPath = filepath.FromSlash(dirPath)
	dirPath = filepath.ToSlash(dirPath)

	var files, err = fs.ReadDir(dir, dirPath)
	if err != nil && errors.Is(err, fs.ErrNotExist) {
		return []*MigrationFile{}, nil
	} else if err != nil {
		return nil, errors.Wrapf(
			err, "failed to read migration directory %q", dirPath,
		)
	}

	var migrations = make([]*MigrationFile, 0)
	for _, file := range files {
		var filePath = filepath.Join(
			dirPath, file.Name(),
		)

		if file.IsDir() || filepath.Ext(file.Name()) != MIGRATION_FILE_SUFFIX {
			continue
		}

		filePath = filepath.FromSlash(filePath)
		filePath = filepath.ToSlash(filePath)

		if _, err = fs.Stat(dir, filePath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			continue
		}

		var migrationFile = new(MigrationFile)
		orderNum, name, err := parseMigrationFileName(file.Name())
		if err != nil {
			return nil, errors.Wrapf(
				err, "failed to parse migration file name %q", file.Name(),
			)
		}

		migrationFile.fileName = file.Name()
		migrationFile.dirName = path.Base(dirPath)
		migrationFile.Name = name
		migrationFile.AppName = appName
		migrationFile.ModelName = modelName
		migrationFile.Order = orderNum

		if last, ok := lastMigMap[typ]; ok {
			migrationFile.Prev = last
		}

		migrationFileBytes, err := fs.ReadFile(dir, filePath)
		if err != nil {
			return nil, errors.Wrapf(
				err, "failed to read migration file %q", filePath,
			)
		}

		if err := json.Unmarshal(migrationFileBytes, &migrationFile, deconstruct.Constructors.JSONOptions()); err != nil {
			return nil, errors.Wrapf(
				err, "failed to unmarshal migration file %q", filePath,
			)
		}

		switch {
		case migrationFile.Table == nil:
			migrationFile.Table = lastTableMap[typ]
		case migrationFile.Table != nil && migrationFile.Table.Object != nil:
			lastTableMap[typ] = migrationFile.Table
		}

		if migrationFile.Table == nil {
			return nil, fmt.Errorf("Table is nil for migration %q", migrationFile.fileName)
		}

		migrationFile.ContentType = contenttypes.NewContentType(
			migrationFile.Table.Object,
		)

		lastMigMap[typ] = migrationFile
		migrations = append(migrations, migrationFile)
	}

	return migrations, nil
}
