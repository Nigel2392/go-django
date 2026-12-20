package state

import (
	"context"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

var (
	_ attrs.CanSignalChanged = (*Tracker)(nil)
	_ queries.ActsAfterQuery = (*Tracker)(nil)
	_ queries.ActsAfterSave  = (*Tracker)(nil)
)

// Tracker is an embeddable dirty-state mixin that keeps an inline ModelState
// and promotes State(), SignalChange, SignalReset, AfterQuery, and AfterSave
// without requiring models.Model.
type Tracker struct {
	owner       attrs.Definer
	state       ModelState
	initialized bool
	fromDB      bool
}

// SetupEmbedded binds the owning Definer so state can resolve its ObjectDefinitions.
func (t *Tracker) SetupEmbedded(ctx context.Context, owner attrs.Definer) error {
	if t.owner != owner {
		t.owner = owner
		t.initialized = false
		t.fromDB = false
	}
	return nil
}

// initState resolves the owner's ObjectDefinitions and initializes the inline ModelState.
func (t *Tracker) initState(ctx context.Context) bool {
	if t.owner == nil {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	defs, ok := attrs.Define(ctx, t.owner).(*attrs.ObjectDefinitions)
	if !ok || defs == nil {
		return false
	}
	t.state.Init(defs)
	t.initialized = true
	return true
}

// State returns the embedded ModelState, lazily initializing it from the owner's definitions.
func (t *Tracker) State() *ModelState {
	if !t.initialized {
		if !t.initState(context.Background()) {
			return nil
		}
	}
	return &t.state
}

// FromDB reports whether the owning model was loaded from or saved to the database.
func (t *Tracker) FromDB() bool {
	return t.fromDB
}

// SignalChange marks the modified field dirty when signal deferral is not active.
func (t *Tracker) SignalChange(fa attrs.Field, value any) {
	if fa == nil {
		return
	}
	if defs := fa.FieldDefinitions(); defs != nil && attrs.ContextHasFlag(defs.Context(), attrs.CtxFlagDeferSignals) {
		return
	}
	if st := t.State(); st != nil {
		st.Mark(fa.Name())
	}
}

// SignalReset resets the field's tracked initial value and clears its dirty flag.
func (t *Tracker) SignalReset(fa attrs.Field) {
	if fa == nil {
		return
	}
	if defs := fa.FieldDefinitions(); defs != nil && attrs.ContextHasFlag(defs.Context(), attrs.CtxFlagDeferSignals) {
		return
	}
	if st := t.State(); st != nil {
		st.ResetFieldState(fa.Name())
	}
}

// AfterQuery snapshots initial field values after loading from the database.
func (t *Tracker) AfterQuery(ctx context.Context) error {
	t.initState(ctx)
	t.fromDB = true
	return nil
}

// AfterSave resets dirty tracking and marks the instance as persisted.
func (t *Tracker) AfterSave(ctx context.Context) error {
	if t.initialized {
		t.state.Reset()
	} else {
		t.initState(ctx)
	}
	t.fromDB = true
	return nil
}
