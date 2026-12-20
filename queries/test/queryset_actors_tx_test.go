//go:build test
// +build test

package queries_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Nigel2392/go-django/djester/quest"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

type QSActorModel struct {
	models.Model `table:"qs_actor_models"`
	ID           int64
	Name         string
	Value        int64

	events          []string
	beforeCreateErr error
	afterCreateErr  error
	beforeUpdateErr error
	afterUpdateErr  error
	beforeDeleteErr error
	afterDeleteErr  error
	afterQueryErr   error
}

var (
	_ queries.ActsBeforeCreate = (*QSActorModel)(nil)
	_ queries.ActsAfterCreate  = (*QSActorModel)(nil)
	_ queries.ActsBeforeUpdate = (*QSActorModel)(nil)
	_ queries.ActsAfterUpdate  = (*QSActorModel)(nil)
	_ queries.ActsBeforeSave   = (*QSActorModel)(nil)
	_ queries.ActsAfterSave    = (*QSActorModel)(nil)
	_ queries.ActsBeforeDelete = (*QSActorModel)(nil)
	_ queries.ActsAfterDelete  = (*QSActorModel)(nil)
	_ queries.ActsAfterQuery   = (*QSActorModel)(nil)
)

func (m *QSActorModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return m.Model.Define(ctx, m,
		attrs.NewField(m, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(m, "Name", &attrs.Config{}),
		attrs.NewField(m, "Value", &attrs.Config{}),
	)
}

func (m *QSActorModel) BeforeCreate(_ context.Context) error {
	m.events = append(m.events, "BeforeCreate")
	return m.beforeCreateErr
}
func (m *QSActorModel) AfterCreate(_ context.Context) error {
	m.events = append(m.events, "AfterCreate")
	return m.afterCreateErr
}
func (m *QSActorModel) BeforeUpdate(_ context.Context) error {
	m.events = append(m.events, "BeforeUpdate")
	return m.beforeUpdateErr
}
func (m *QSActorModel) AfterUpdate(_ context.Context) error {
	m.events = append(m.events, "AfterUpdate")
	return m.afterUpdateErr
}
func (m *QSActorModel) BeforeSave(_ context.Context) error {
	m.events = append(m.events, "BeforeSave")
	return nil
}
func (m *QSActorModel) AfterSave(_ context.Context) error {
	m.events = append(m.events, "AfterSave")
	return nil
}
func (m *QSActorModel) BeforeDelete(_ context.Context) error {
	m.events = append(m.events, "BeforeDelete")
	return m.beforeDeleteErr
}
func (m *QSActorModel) AfterDelete(_ context.Context) error {
	m.events = append(m.events, "AfterDelete")
	return m.afterDeleteErr
}
func (m *QSActorModel) AfterQuery(_ context.Context) error {
	m.events = append(m.events, "AfterQuery")
	return m.afterQueryErr
}

func init() {
	tables := quest.Table[*testing.T](nil, &QSActorModel{})
	tables.IfNotExists = true
	tables.Create()
}

func TestQuerySet_ObjectActorsLifecycle(t *testing.T) {
	ctx, tx, err := queries.StartTransaction(t.Context())
	if err != nil {
		t.Fatalf("StartTransaction failed: %v", err)
	}
	defer tx.Rollback(ctx)

	qs := queries.GetQuerySet(&QSActorModel{}).WithContext(ctx)

	t.Run("CreateUpdateQueryDeleteOrder", func(t *testing.T) {
		obj := &QSActorModel{Name: "alpha", Value: 1}
		created, err := qs.Create(obj)
		if err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		if !slices.Contains(created.events, "BeforeCreate") || !slices.Contains(created.events, "AfterCreate") {
			t.Errorf("Create events missing BeforeCreate/AfterCreate: %v", created.events)
		}

		// AfterQuery fires on Get().
		row, err := qs.Filter("ID", created.ID).Get()
		if err != nil {
			t.Fatalf("Get failed: %v", err)
		}
		if !slices.Equal(row.Object.events, []string{"AfterQuery"}) {
			t.Errorf("Get events = %v, want [AfterQuery]", row.Object.events)
		}

		// Update fires BeforeUpdate and AfterUpdate.
		created.events = nil
		created.Value = 42
		if _, err := qs.Filter("ID", created.ID).Select("Value").Update(created); err != nil {
			t.Fatalf("Update failed: %v", err)
		}
		if !slices.Contains(created.events, "BeforeUpdate") || !slices.Contains(created.events, "AfterUpdate") {
			t.Errorf("Update events missing BeforeUpdate/AfterUpdate: %v", created.events)
		}

		// Delete fires BeforeDelete and AfterDelete.
		created.events = nil
		if _, err := qs.Delete(created); err != nil {
			t.Fatalf("Delete failed: %v", err)
		}
		if !slices.Contains(created.events, "BeforeDelete") || !slices.Contains(created.events, "AfterDelete") {
			t.Errorf("Delete events missing BeforeDelete/AfterDelete: %v", created.events)
		}
	})

	t.Run("BeforeCreateErrorAbortsInsert", func(t *testing.T) {
		sentinel := errors.New("deny-create")
		obj := &QSActorModel{Name: "blocked", Value: 9, beforeCreateErr: sentinel}
		if _, err := qs.Create(obj); !errors.Is(err, sentinel) {
			t.Fatalf("Create err = %v, want %v", err, sentinel)
		}
		exists, err := qs.Filter("Name", "blocked").Exists()
		if err != nil {
			t.Fatalf("Exists failed: %v", err)
		}
		if exists {
			t.Errorf("row should not exist after BeforeCreate error")
		}
	})

	t.Run("BeforeDeleteErrorAbortsDelete", func(t *testing.T) {
		obj, err := qs.Create(&QSActorModel{Name: "protected", Value: 7})
		if err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		sentinel := errors.New("deny-delete")
		obj.beforeDeleteErr = sentinel
		if _, err := qs.Delete(obj); !errors.Is(err, sentinel) {
			t.Fatalf("Delete err = %v, want %v", err, sentinel)
		}
		exists, err := qs.Filter("ID", obj.ID).Exists()
		if err != nil || !exists {
			t.Errorf("row should still exist after BeforeDelete error: exists=%v err=%v", exists, err)
		}
	})

	t.Run("ActorDedupRunsOncePerContext", func(t *testing.T) {
		obj := &QSActorModel{Name: "dedup"}
		actCtx, err := queries.Actor(obj).BeforeCreate(ctx)
		if err != nil {
			t.Fatalf("first BeforeCreate failed: %v", err)
		}
		// Calling again with the returned context must be a no-op because obj is marked seen.
		if _, err := queries.Actor(obj).BeforeCreate(actCtx); err != nil {
			t.Fatalf("second BeforeCreate failed: %v", err)
		}
		if !slices.Equal(obj.events, []string{"BeforeCreate", "BeforeSave"}) {
			t.Errorf("expected actor dedup to fire once ([BeforeCreate BeforeSave]), got events=%v", obj.events)
		}
	})
}

func TestQuerySet_TransactionsSemantics(t *testing.T) {
	t.Run("IsTransactionContext", func(t *testing.T) {
		if queries.IsTransactionContext(t.Context()) {
			t.Errorf("plain context should not be a transaction context")
		}
		txCtx, tx, err := queries.StartTransaction(t.Context())
		if err != nil {
			t.Fatalf("StartTransaction failed: %v", err)
		}
		defer tx.Rollback(txCtx)

		if !queries.IsTransactionContext(txCtx) {
			t.Errorf("StartTransaction context must report IsTransactionContext == true")
		}
	})

	t.Run("RunInTransaction_RollbackOnFalseAndError", func(t *testing.T) {
		// commit=false rolls back cleanly with nil error.
		err := queries.RunInTransaction(t.Context(), func(ctx context.Context, NewQS queries.ObjectsFunc[*QSActorModel]) (bool, error) {
			if _, err := NewQS(&QSActorModel{}).Create(&QSActorModel{Name: "tx-rollback-false", Value: 1}); err != nil {
				return false, err
			}
			return false, nil
		})
		if err != nil {
			t.Fatalf("RunInTransaction(commit=false) returned unexpected err: %v", err)
		}
		exists, err := queries.GetQuerySet(&QSActorModel{}).Filter("Name", "tx-rollback-false").Exists()
		if err != nil || exists {
			t.Errorf("row persisted despite commit=false: exists=%v err=%v", exists, err)
		}

		// Non-nil error rolls back and propagates error.
		sentinel := errors.New("tx-boom")
		err = queries.RunInTransaction(t.Context(), func(ctx context.Context, NewQS queries.ObjectsFunc[*QSActorModel]) (bool, error) {
			if _, err := NewQS(&QSActorModel{}).Create(&QSActorModel{Name: "tx-rollback-err", Value: 2}); err != nil {
				return false, err
			}
			return true, sentinel
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("RunInTransaction err = %v, want %v", err, sentinel)
		}
		exists, err = queries.GetQuerySet(&QSActorModel{}).Filter("Name", "tx-rollback-err").Exists()
		if err != nil || exists {
			t.Errorf("row persisted despite error: exists=%v err=%v", exists, err)
		}
	})

	t.Run("RunInTransaction_CommitPersistsAndCleanUp", func(t *testing.T) {
		var createdID int64
		err := queries.RunInTransaction(t.Context(), func(ctx context.Context, NewQS queries.ObjectsFunc[*QSActorModel]) (bool, error) {
			obj, err := NewQS(&QSActorModel{}).Create(&QSActorModel{Name: "tx-commit-ok", Value: 3})
			if err != nil {
				return false, err
			}
			createdID = obj.ID
			return true, nil
		})
		if err != nil {
			t.Fatalf("RunInTransaction(commit=true) failed: %v", err)
		}
		defer func() {
			_, _ = queries.GetQuerySet(&QSActorModel{}).Filter("ID", createdID).Delete()
		}()

		row, err := queries.GetQuerySet(&QSActorModel{}).Filter("ID", createdID).Get()
		if err != nil || row.Object.Name != "tx-commit-ok" {
			t.Errorf("committed row not found: row=%v err=%v", row, err)
		}
	})
}
