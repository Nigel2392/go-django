package models_test

import (
	"context"
	"testing"
	"time"

	"github.com/Nigel2392/go-django/djester/quest"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/models/annotator"
	"github.com/Nigel2392/go-django/queries/src/models/datastore"
	"github.com/Nigel2392/go-django/queries/src/models/id"
	"github.com/Nigel2392/go-django/queries/src/models/state"
	"github.com/Nigel2392/go-django/queries/src/models/timestamps"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

// ComposedArticle composes all 5 base embeddables with a standard AutoDefinitions FieldDefs method.
type ComposedArticle struct {
	id.ID[int64]
	timestamps.Timestamps
	state.Tracker
	annotator.Annotator
	datastore.Store

	Title string
	Body  string
}

func (a *ComposedArticle) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions(ctx, a)
}

// PrimaryIDItem demonstrates id.Primary[T] promoting model.ID directly as int64.
type PrimaryIDItem struct {
	id.Primary[int64]

	Label string
}

func (p *PrimaryIDItem) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.AutoDefinitions(ctx, p)
}

func TestBaseModelEmbeddablesComposed(t *testing.T) {
	ctx := t.Context()

	tables := quest.Table(t, &ComposedArticle{}, &PrimaryIDItem{})
	tables.Create()
	defer tables.Drop()

	t.Run("DefinitionsAndIDPrimaryField", func(t *testing.T) {
		a := attrs.NewObject[*ComposedArticle](ctx, &ComposedArticle{})
		defs := attrs.Define(ctx, a)
		pk := defs.Primary()
		if pk == nil || pk.Name() != "ID" {
			t.Fatalf("expected primary field ID, got %v", pk)
		}
		for _, want := range []string{"ID", "Title", "Body", "CreatedAt", "UpdatedAt"} {
			if _, ok := defs.Field(want); !ok {
				t.Fatalf("expected field %q on ComposedArticle", want)
			}
		}
	})

	t.Run("CreateQueryUpdateTimestampsAndState", func(t *testing.T) {
		a := attrs.NewObject[*ComposedArticle](ctx, &ComposedArticle{})
		a.Title = "Hello"
		a.Body = "World"

		created, err := queries.GetQuerySet(&ComposedArticle{}).WithContext(ctx).Create(a)
		if err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		if created.GetID() == 0 {
			t.Fatal("expected auto-assigned ID > 0")
		}
		if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
			t.Fatalf("expected CreatedAt and UpdatedAt stamped, got created=%v updated=%v", created.CreatedAt, created.UpdatedAt)
		}

		row, err := queries.GetQuerySet(&ComposedArticle{}).WithContext(ctx).Filter("ID", created.GetID()).Get()
		if err != nil {
			t.Fatalf("Get failed: %v", err)
		}
		loaded := row.Object
		if loaded.GetID() != created.GetID() || loaded.Title != "Hello" || loaded.Body != "World" {
			t.Fatalf("unexpected loaded row: %+v", loaded)
		}
		if !loaded.FromDB() {
			t.Fatal("expected state.Tracker FromDB() == true after query")
		}
		if loaded.State().Changed(true) {
			t.Fatal("expected freshly loaded state to be unchanged")
		}

		// SignalChange via defs.Set marks field dirty; SignalReset clears it.
		defs := attrs.Define(ctx, loaded)
		if err := defs.Set("Title", "Updated"); err != nil {
			t.Fatalf("defs.Set failed: %v", err)
		}
		if !loaded.State().Changed(false) || !loaded.State().FieldChanged("Title") {
			t.Fatal("expected Title to be marked dirty by SignalChange")
		}
		f, _ := defs.Field("Title")
		loaded.SignalReset(f)
		if loaded.State().Changed(false) {
			t.Fatal("expected state clean after SignalReset")
		}

		// Direct mutation + Update advances UpdatedAt while preserving CreatedAt.
		prevCreated := loaded.CreatedAt
		prevUpdated := loaded.UpdatedAt
		time.Sleep(2 * time.Millisecond)
		loaded.Body = "Updated Body"
		if !loaded.State().Changed(true) || !loaded.State().FieldChanged("Body") {
			t.Fatal("expected direct Body mutation detected by State().Changed(true)")
		}
		if _, err := queries.GetQuerySet(&ComposedArticle{}).WithContext(ctx).Filter("ID", loaded.GetID()).Update(loaded); err != nil {
			t.Fatalf("Update failed: %v", err)
		}
		if !loaded.CreatedAt.Equal(prevCreated) {
			t.Fatalf("expected CreatedAt preserved (%v), got %v", prevCreated, loaded.CreatedAt)
		}
		if !loaded.UpdatedAt.After(prevUpdated) {
			t.Fatalf("expected UpdatedAt (%v) after previous (%v)", loaded.UpdatedAt, prevUpdated)
		}
	})

	t.Run("AnnotatorAndDataStore", func(t *testing.T) {
		a := attrs.NewObject[*ComposedArticle](ctx, &ComposedArticle{})
		a.Annotate(map[string]any{
			"Title": "FromAnnotation",
			"score": 99,
		})
		if a.Title != "FromAnnotation" {
			t.Fatalf("expected Title updated from annotation, got %q", a.Title)
		}
		if a.Annotations["score"] != 99 {
			t.Fatalf("expected Annotations[score]=99, got %v", a.Annotations["score"])
		}

		ds := a.DataStore()
		if err := ds.SetValue("k", "v"); err != nil {
			t.Fatalf("DataStore.SetValue failed: %v", err)
		}
		if !ds.HasValue("k") {
			t.Fatal("expected DataStore.HasValue(k) == true")
		}
		if v, ok := ds.GetValue("k"); !ok || v != "v" {
			t.Fatalf("expected DataStore.GetValue(k) = 'v', got %v (%v)", v, ok)
		}
		if err := ds.DeleteValue("k"); err != nil || ds.HasValue("k") {
			t.Fatalf("DataStore.DeleteValue failed: err=%v has=%v", err, ds.HasValue("k"))
		}
	})

	t.Run("PrimaryIDPromotedField", func(t *testing.T) {
		item := attrs.NewObject[*PrimaryIDItem](ctx, &PrimaryIDItem{})
		item.Label = "DirectID"

		created, err := queries.GetQuerySet(&PrimaryIDItem{}).WithContext(ctx).Create(item)
		if err != nil {
			t.Fatalf("Create PrimaryIDItem failed: %v", err)
		}
		if created.ID == 0 {
			t.Fatal("expected direct promoted item.ID > 0")
		}

		row, err := queries.GetQuerySet(&PrimaryIDItem{}).WithContext(ctx).Filter("ID", created.ID).Get()
		if err != nil {
			t.Fatalf("Get PrimaryIDItem failed: %v", err)
		}
		if row.Object.ID != created.ID || row.Object.Label != "DirectID" {
			t.Fatalf("unexpected PrimaryIDItem: %+v", row.Object)
		}
	})
}
