package models_test

import (
	"context"
	"errors"
	"testing"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-signals"
)

func TestModelSetupSignalDispatch(t *testing.T) {
	ctx := t.Context()

	t.Run("SIGNAL_MODEL_SETUP", func(t *testing.T) {
		var calls int
		recv, err := models.SIGNAL_MODEL_SETUP.Listen(ctx, func(_ context.Context, _ signals.Signal[models.ModelSignal], ms models.ModelSignal) error {
			if _, ok := ms.Object.(*TestModel); ok {
				calls++
			}
			return nil
		})
		if err != nil {
			t.Fatalf("failed to listen on SIGNAL_MODEL_SETUP: %v", err)
		}
		defer models.SIGNAL_MODEL_SETUP.Disconnect(ctx, recv)

		m := models.Setup(ctx, &TestModel{Title: "A"})
		if calls != 1 {
			t.Fatalf("expected 1 SIGNAL_MODEL_SETUP call, got %d", calls)
		}
		// Repeat Setup on the same object must be a no-op.
		if err := m.Setup(ctx, m); err != nil {
			t.Fatalf("repeat Setup failed: %v", err)
		}
		if calls != 1 {
			t.Fatalf("expected repeat Setup not to re-fire signal, got %d", calls)
		}
	})

	t.Run("SignalModelInit", func(t *testing.T) {
		var calls int
		recv, err := queries.SignalModelInit.Listen(ctx, func(_ context.Context, _ signals.Signal[queries.ModelSignal], ms queries.ModelSignal) error {
			if _, ok := ms.Instance.(*TestModel); ok {
				calls++
			}
			return nil
		})
		if err != nil {
			t.Fatalf("failed to listen on SignalModelInit: %v", err)
		}
		defer queries.SignalModelInit.Disconnect(ctx, recv)

		_ = models.Setup(ctx, &TestModel{Title: "B"})
		if calls != 1 {
			t.Fatalf("expected 1 SignalModelInit call, got %d", calls)
		}
	})

	t.Run("PerModelListen", func(t *testing.T) {
		var calls int
		cancel := queries.Listen(&TestModel{}, queries.SignalModelInit, func(_ context.Context, _ signals.Signal[queries.ModelSignal], _ queries.ModelSignal) error {
			calls++
			return nil
		})
		defer cancel(ctx)

		if !queries.HasModelInitListeners() {
			t.Fatal("expected HasModelInitListeners() to be true while listener is active")
		}

		_ = models.Setup(ctx, &TestModel{Title: "C"})
		if calls != 1 {
			t.Fatalf("expected 1 per-model init call, got %d", calls)
		}

		cancel(ctx)
		cancel(ctx) // idempotent cancel must not underflow
		if queries.HasModelInitListeners() {
			t.Fatal("expected HasModelInitListeners() to be false after cancel")
		}
	})
}

func TestOptionsFromModelReflectValue(t *testing.T) {
	ctx := t.Context()

	uninit := &TestModel{}
	if _, err := models.OptionsFromModel(uninit); !errors.Is(err, models.ErrModelInitialized) {
		t.Fatalf("expected ErrModelInitialized for uninitialized model, got %v", err)
	}

	m := models.Setup(ctx, &TestModel{Title: "Hello"})
	opts, err := models.OptionsFromModel(m)
	if err != nil {
		t.Fatalf("OptionsFromModel failed: %v", err)
	}
	if opts.ReflectValue == nil || opts.ReflectValue.Interface() != m {
		t.Fatalf("expected ReflectValue to point to model instance, got %v", opts.ReflectValue)
	}
}

func TestModelStateInlineAndDirectExtract(t *testing.T) {
	ctx := t.Context()

	// Small model (2 fields <= inline buffer) exercises lazy m.changed direct onChange + inline ModelState.
	m := models.Setup(ctx, &TestModel{Title: "Initial", Description: "Desc"})
	defs := attrs.Define(ctx, m)
	st := m.State()

	if st.Changed(true) {
		t.Fatal("expected initial state to be unchanged")
	}
	if v, ok := st.InitialValue("Title"); !ok || v != "Initial" {
		t.Fatalf("expected InitialValue(Title) = 'Initial', got %v (%v)", v, ok)
	}

	// Mutate via FieldDefs -> exercises SignalChange -> direct onChange (m.changed == nil).
	if err := defs.Set("Title", "Changed"); err != nil {
		t.Fatalf("defs.Set failed: %v", err)
	}
	if !st.Changed(false) || !st.FieldChanged("Title") || st.FieldChanged("Description") {
		t.Fatal("expected only Title to be marked changed")
	}

	// Reset field via SignalReset -> direct onChange FlagFieldReset.
	f, _ := defs.Field("Title")
	m.SignalReset(f)
	if st.Changed(false) {
		t.Fatal("expected state unchanged after SignalReset")
	}
	if v, ok := st.InitialValue("Title"); !ok || v != "Changed" {
		t.Fatalf("expected updated InitialValue(Title) = 'Changed', got %v (%v)", v, ok)
	}

	// Direct struct field mutation without SignalChange -> detected by Changed(true).
	m.Description = "MutatedDirect"
	if !st.Changed(true) || !st.FieldChanged("Description") {
		t.Fatal("expected direct struct mutation to be detected by Changed(true)")
	}

	st.Reset()
	if st.Changed(true) {
		t.Fatal("expected state unchanged after Reset")
	}

	// Direct and nested value-embedded ExtractModel checks.
	extracted, err := models.ExtractModel(m)
	if err != nil || extracted != &m.Model {
		t.Fatalf("ExtractModel(TestModel) failed: ptr=%p want=%p err=%v", extracted, &m.Model, err)
	}
	p := models.Setup(ctx, &Page{Title: "Nested"})
	extractedPage, err := models.ExtractModel(p)
	if err != nil || extractedPage != &p.BasePage.Model {
		t.Fatalf("ExtractModel(Page) failed: ptr=%p want=%p err=%v", extractedPage, &p.BasePage.Model, err)
	}
}
