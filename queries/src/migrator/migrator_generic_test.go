package migrator_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Nigel2392/go-django/queries/src/migrator"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/apps"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
)

type genAlpha struct {
	ID int64
}

type genBeta struct {
	ID int64
}

type genGamma struct {
	ID int64
}

// genericImport simulates a generic model instantiated multiple times in the
// same Django app (like shop/models/products/imports.imported[T]).
var (
	genAlphaExtraField bool
	genGammaExtraField bool
)

type genericImport[T any] struct {
	ID        int64  `attrs:"primary"`
	Reference string `attrs:"max_length=128"`
	Extra     string `attrs:"max_length=64;blank"`
}

func (g *genericImport[T]) TableName() string {
	rt := reflect.TypeFor[T]()
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	return "gen_" + strings.ToLower(rt.Name()) + "_imports"
}

func (g *genericImport[T]) FieldDefs(ctx context.Context) attrs.Definitions {
	fields := []any{
		attrs.NewField(g, "ID"),
		attrs.NewField(g, "Reference"),
	}
	rt := reflect.TypeFor[T]()
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	if (rt == reflect.TypeFor[genAlpha]() && genAlphaExtraField) ||
		(rt == reflect.TypeFor[genGamma]() && genGammaExtraField) {
		fields = append(fields, attrs.NewField(g, "Extra"))
	}
	return attrs.Make(ctx, g, fields...)
}

type genericPair[A, B any] struct {
	ID   int64  `attrs:"primary"`
	Note string `attrs:"max_length=64"`
}

func (g *genericPair[A, B]) TableName() string {
	return "gen_pair_alpha_beta"
}

func (g *genericPair[A, B]) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, g,
		attrs.NewField(g, "ID"),
		attrs.NewField(g, "Note"),
	)
}

func TestMigrator_MultipleGenericModelsInSameApp(t *testing.T) {
	genAlphaExtraField = false
	t.Cleanup(func() { genAlphaExtraField = false })

	mAlpha := &genericImport[*genAlpha]{}
	mBeta := &genericImport[*genBeta]{}
	mPair := &genericPair[*genAlpha, *genBeta]{}
	registerModelsContentTypes(mAlpha, mBeta, mPair)

	db, editor := openTestSQLite(t)
	initMigTestApp(t, db, func() django.AppConfig {
		cfg := apps.NewAppConfig("genapp")
		cfg.ModelObjects = []attrs.Definer{mAlpha, mBeta, mPair}
		return cfg
	})

	tmpDir := t.TempDir()
	engine := migrator.NewMigrationEngine(tmpDir, editor)
	ctx := context.Background()

	// 1. MakeMigrations creates distinct readable directories with .MODELNAME.
	if err := engine.MakeMigrations(ctx); err != nil {
		t.Fatalf("MakeMigrations failed: %v", err)
	}

	alphaDir := filepath.Join(tmpDir, "genapp", "genericImport_migrator_test_genAlpha")
	betaDir := filepath.Join(tmpDir, "genapp", "genericImport_migrator_test_genBeta")
	pairDir := filepath.Join(tmpDir, "genapp", "genericPair_migrator_test_genAlpha_migrator_test_genBeta")

	for _, tc := range []struct {
		dir      string
		wantType string
	}{
		{alphaDir, contenttypes.NewContentType(mAlpha).TypeName()},
		{betaDir, contenttypes.NewContentType(mBeta).TypeName()},
		{pairDir, contenttypes.NewContentType(mPair).TypeName()},
	} {
		b, err := os.ReadFile(filepath.Join(tc.dir, migrator.MODEL_NAME_FILE))
		if err != nil {
			t.Fatalf("expected %s in %s: %v", migrator.MODEL_NAME_FILE, tc.dir, err)
		}
		if got := strings.TrimSpace(string(b)); got != tc.wantType {
			t.Fatalf("%s/.MODELNAME = %q, want %q", tc.dir, got, tc.wantType)
		}
		if _, err := os.Stat(filepath.Join(tc.dir, "0001_create_table.mig")); err != nil {
			t.Fatalf("expected 0001_create_table.mig in %s: %v", tc.dir, err)
		}
	}

	// 2. Re-running MakeMigrations detects no changes; NeedsToMakeMigrations is empty.
	if err := engine.MakeMigrations(ctx); !errors.Is(err, migrator.ErrNoChanges) {
		t.Fatalf("second MakeMigrations = %v, want ErrNoChanges", err)
	}
	if pendingMake, err := engine.NeedsToMakeMigrations(ctx); err != nil {
		t.Fatalf("NeedsToMakeMigrations failed: %v", err)
	} else if len(pendingMake) != 0 {
		t.Fatalf("NeedsToMakeMigrations = %d, want 0", len(pendingMake))
	}

	// 3. NeedsToMigrate reports all 3 generic models before Migrate.
	pendingApply, err := engine.NeedsToMigrate(ctx)
	if err != nil {
		t.Fatalf("NeedsToMigrate failed: %v", err)
	}
	if len(pendingApply) != 3 {
		t.Fatalf("NeedsToMigrate = %d, want 3", len(pendingApply))
	}

	// 4. Migrate applies all 3 tables cleanly, then NeedsToMigrate is empty.
	if err := engine.Migrate(ctx); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	for _, tbl := range []string{"gen_genalpha_imports", "gen_genbeta_imports", "gen_pair_alpha_beta"} {
		var name string
		if err := db.QueryRowContext(ctx, "SELECT name FROM sqlite_master WHERE type='table' AND name=?", tbl).Scan(&name); err != nil {
			t.Fatalf("expected table %q to exist after Migrate: %v", tbl, err)
		}
	}
	if pendingAfter, err := engine.NeedsToMigrate(ctx); err != nil {
		t.Fatalf("NeedsToMigrate after Migrate failed: %v", err)
	} else if len(pendingAfter) != 0 {
		t.Fatalf("NeedsToMigrate after Migrate = %d, want 0", len(pendingAfter))
	}

	// 5. Add a field ONLY to genAlpha -> generates 0002 ONLY in alphaDir, leaves betaDir untouched.
	genAlphaExtraField = true
	_ = attrs.ResetDefinitions.Send(ctx, nil)

	if err := engine.MakeMigrations(ctx); err != nil {
		t.Fatalf("incremental MakeMigrations failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(alphaDir, "0002_add_field_extra.mig")); err != nil {
		t.Fatalf("expected 0002_add_field_extra.mig in %s: %v", alphaDir, err)
	}
	if entries, err := os.ReadDir(betaDir); err != nil {
		t.Fatal(err)
	} else if len(entries) != 2 { // .MODELNAME + 0001_create_table.mig
		t.Fatalf("expected betaDir to remain untouched (2 entries), got %d", len(entries))
	}

	pendingStep2, err := engine.NeedsToMigrate(ctx)
	if err != nil {
		t.Fatalf("NeedsToMigrate before step 2 failed: %v", err)
	}
	if len(pendingStep2) != 1 || pendingStep2[0].Migration().ModelName != contenttypes.NewContentType(mAlpha).Model() {
		t.Fatalf("expected only genAlpha pending, got %d", len(pendingStep2))
	}
	if err := engine.Migrate(ctx); err != nil {
		t.Fatalf("step 2 Migrate failed: %v", err)
	}

	// 6. Embedded MigrationFilesystems reads each generic instantiation into its own ModelName.
	mapFS := fstest.MapFS{}
	appRoot := filepath.Join(tmpDir, "genapp")
	if err := filepath.WalkDir(appRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		rel, err := filepath.Rel(appRoot, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		mapFS[filepath.ToSlash(rel)] = &fstest.MapFile{Data: data}
		return nil
	}); err != nil {
		t.Fatalf("build embedded FS: %v", err)
	}

	db2, editor2 := openTestSQLite(t)
	initMigTestApp(t, db2, func() django.AppConfig {
		cfg := apps.NewAppConfig("genapp")
		cfg.ModelObjects = []attrs.Definer{mAlpha, mBeta, mPair}
		return &migrator.MigratorAppConfig{
			AppConfig:   cfg,
			MigrationFS: mapFS,
		}
	})
	embEngine := migrator.NewMigrationEngine(t.TempDir(), editor2)

	embPending, err := embEngine.NeedsToMigrate(ctx)
	if err != nil {
		t.Fatalf("embedded NeedsToMigrate failed: %v", err)
	}
	if len(embPending) != 3 {
		t.Fatalf("embedded NeedsToMigrate = %d, want 3", len(embPending))
	}
	if err := embEngine.Migrate(ctx); err != nil {
		t.Fatalf("embedded Migrate failed: %v", err)
	}
	for _, tbl := range []string{"gen_genalpha_imports", "gen_genbeta_imports", "gen_pair_alpha_beta"} {
		var name string
		if err := db2.QueryRowContext(ctx, "SELECT name FROM sqlite_master WHERE type='table' AND name=?", tbl).Scan(&name); err != nil {
			t.Fatalf("expected embedded table %q to exist: %v", tbl, err)
		}
	}
}

func TestMigrator_GenericModelAliasAndLegacyDir(t *testing.T) {
	genAlphaExtraField = false
	genGammaExtraField = false
	t.Cleanup(func() {
		genAlphaExtraField = false
		genGammaExtraField = false
	})

	mAlpha := &genericImport[*genAlpha]{}
	mBeta := &genericImport[*genBeta]{}
	mGamma := &genericImport[*genGamma]{}
	registerModelsContentTypes(mAlpha, mBeta, mGamma)

	// 1. Legacy bare directory (<app>/genericImport/.MODELNAME storing cType.Model()) coexists with a new generic model.
	t.Run("LegacyDirCoexistsWithSecondGeneric", func(t *testing.T) {
		db, editor := openTestSQLite(t)
		initMigTestApp(t, db, func() django.AppConfig {
			cfg := apps.NewAppConfig("genlegacy")
			cfg.ModelObjects = []attrs.Definer{mAlpha, mBeta}
			return cfg
		})

		tmpDir := t.TempDir()
		engine := migrator.NewMigrationEngine(tmpDir, editor)
		ctx := context.Background()

		// Generate initial migrations, then move alpha's into legacy "genericImport" dir with bare Model() in .MODELNAME and remove beta's.
		if err := engine.MakeMigrations(ctx); err != nil {
			t.Fatalf("initial MakeMigrations failed: %v", err)
		}
		legacyDir := filepath.Join(tmpDir, "genlegacy", "genericImport")
		if err := os.Rename(filepath.Join(tmpDir, "genlegacy", "genericImport_migrator_test_genAlpha"), legacyDir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(legacyDir, migrator.MODEL_NAME_FILE), []byte(contenttypes.NewContentType(mAlpha).Model()+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(tmpDir, "genlegacy", "genericImport_migrator_test_genBeta")); err != nil {
			t.Fatal(err)
		}

		// Now add Extra to alpha and run MakeMigrations: alpha writes 0002 into legacyDir, beta gets its own new dir.
		genAlphaExtraField = true
		_ = attrs.ResetDefinitions.Send(ctx, nil)
		if err := engine.MakeMigrations(ctx); err != nil {
			t.Fatalf("MakeMigrations with legacy dir failed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(legacyDir, "0002_add_field_extra.mig")); err != nil {
			t.Fatalf("expected 0002 in legacyDir %s: %v", legacyDir, err)
		}
		if _, err := os.Stat(filepath.Join(tmpDir, "genlegacy", "genericImport_migrator_test_genAlpha")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected alpha NOT to create a duplicate directory alongside legacyDir")
		}
		betaDir := filepath.Join(tmpDir, "genlegacy", "genericImport_migrator_test_genBeta")
		if _, err := os.Stat(filepath.Join(betaDir, "0001_create_table.mig")); err != nil {
			t.Fatalf("expected beta 0001 in %s: %v", betaDir, err)
		}
		if err := engine.Migrate(ctx); err != nil {
			t.Fatalf("Migrate with legacy + new generic dirs failed: %v", err)
		}
	})

	// 2. Contenttypes alias resolves a moved/renamed generic model's .MODELNAME & .mig files and keeps writing to its dir.
	t.Run("ContentTypeAliasResolvesRenamedGeneric", func(t *testing.T) {
		oldTypeName := "github.com/example/oldpkg.oldImport[github.com/example/oldpkg.OldGamma]"
		newTypeName := contenttypes.NewContentType(mGamma).TypeName()
		contenttypes.RegisterAlias(oldTypeName, newTypeName)

		db, editor := openTestSQLite(t)
		initMigTestApp(t, db, func() django.AppConfig {
			cfg := apps.NewAppConfig("genalias")
			cfg.ModelObjects = []attrs.Definer{mGamma}
			return cfg
		})

		tmpDir := t.TempDir()
		engine := migrator.NewMigrationEngine(tmpDir, editor)
		ctx := context.Background()

		// Generate 0001 for gamma, then simulate an older package/type name on disk.
		if err := engine.MakeMigrations(ctx); err != nil {
			t.Fatalf("initial MakeMigrations failed: %v", err)
		}
		origDir := filepath.Join(tmpDir, "genalias", "genericImport_migrator_test_genGamma")
		oldDir := filepath.Join(tmpDir, "genalias", "oldImport_oldpkg_OldGamma")
		if err := os.Rename(origDir, oldDir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(oldDir, migrator.MODEL_NAME_FILE), []byte(oldTypeName), 0644); err != nil {
			t.Fatal(err)
		}
		migPath := filepath.Join(oldDir, "0001_create_table.mig")
		migBytes, err := os.ReadFile(migPath)
		if err != nil {
			t.Fatal(err)
		}
		replaced := strings.ReplaceAll(string(migBytes), newTypeName, oldTypeName)
		if err := os.WriteFile(migPath, []byte(replaced), 0644); err != nil {
			t.Fatal(err)
		}

		// With no schema change, MakeMigrations sees ErrNoChanges via the alias.
		if err := engine.MakeMigrations(ctx); !errors.Is(err, migrator.ErrNoChanges) {
			t.Fatalf("MakeMigrations after alias = %v, want ErrNoChanges", err)
		}

		// Add Extra column: MakeMigrations writes 0002 inside oldDir (no duplicate dir!).
		genGammaExtraField = true
		_ = attrs.ResetDefinitions.Send(ctx, nil)
		if err := engine.MakeMigrations(ctx); err != nil {
			t.Fatalf("incremental MakeMigrations after alias failed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(oldDir, "0002_add_field_extra.mig")); err != nil {
			t.Fatalf("expected 0002 in aliased dir %s: %v", oldDir, err)
		}
		if _, err := os.Stat(origDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected aliased model NOT to create new dir %s", origDir)
		}
		if err := engine.Migrate(ctx); err != nil {
			t.Fatalf("Migrate after alias failed: %v", err)
		}
	})

	// 3. Conflicting .MODELNAME in target directory errors clearly instead of clobbering.
	t.Run("ConflictingModelNameFileErrors", func(t *testing.T) {
		db, editor := openTestSQLite(t)
		initMigTestApp(t, db, func() django.AppConfig {
			cfg := apps.NewAppConfig("genconflict")
			cfg.ModelObjects = []attrs.Definer{mBeta}
			return cfg
		})

		tmpDir := t.TempDir()
		conflictDir := filepath.Join(tmpDir, "genconflict", "genericImport_migrator_test_genBeta")
		if err := os.MkdirAll(conflictDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(conflictDir, migrator.MODEL_NAME_FILE), []byte("github.com/other/pkg.SomeOtherModel"), 0644); err != nil {
			t.Fatal(err)
		}

		engine := migrator.NewMigrationEngine(tmpDir, editor)
		err := engine.MakeMigrations(context.Background())
		if err == nil || !strings.Contains(err.Error(), "belongs to model") {
			t.Fatalf("expected directory ownership conflict error, got %v", err)
		}
	})
}
