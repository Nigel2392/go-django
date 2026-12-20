package state

import (
	"reflect"

	"github.com/Nigel2392/go-django/src/core/assert"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

// initialEntry stores a field's snapshot value in a compact slice to avoid per-row map allocations.
type initialEntry struct {
	name  string
	value interface{}
}

// ModelState represents the state of a model instance,
// tracking which fields have been changed since the last reset.
//
// A nil *ModelState is considered a valid state,
// meaning that the model has no state to track, the model is
// considered new and fully 'changed'.
type ModelState struct {
	// model is a pointer back to the model instance
	// which this state belongs to.
	model *attrs.ObjectDefinitions

	// changed fields, lazily allocated on first mutation or diff.
	changed map[string]struct{}

	// initial stores field snapshot values in a flat slice backed by initialBuf for small models.
	initial    []initialEntry
	initialBuf [4]initialEntry
}

// initState initializes the model state for the given model.
func New(model *attrs.ObjectDefinitions) *ModelState {
	if model == nil {
		return nil
	}

	var state = &ModelState{}
	state.Init(model)
	return state
}

// Init initializes an existing ModelState value in place for the given model definitions.
func (m *ModelState) Init(model *attrs.ObjectDefinitions) {
	if m == nil || model == nil {
		return
	}
	m.model = model
	m.Reset()
}

func (m *ModelState) findInitial(fieldName string) int {
	for i := range m.initial {
		if m.initial[i].name == fieldName {
			return i
		}
	}
	return -1
}

// checkState checks if the model's state is changed,
// and if so, it updates the model's state to reflect the changes.
func (m *ModelState) checkState() {
	if m == nil {
		return
	}
	if m.model == nil {
		panic("model state is not properly initialized: model is nil")
	}

	// Compare fields against their initial snapshots using positional fast path before fallback scan.
	i := 0
	for name, field := range m.model.ObjectFields.Iter() {
		var value = field.GetValue()

		var idx = -1
		if i < len(m.initial) && m.initial[i].name == name {
			idx = i
		} else {
			idx = m.findInitial(name)
		}
		i++

		if idx < 0 || !reflect.DeepEqual(value, m.initial[idx].value) {
			if m.changed == nil {
				m.changed = make(map[string]struct{}, 4)
			}
			m.changed[name] = struct{}{}
		} else if m.changed != nil {
			delete(m.changed, name)
		}
	}
}

// Mark a field as changed in the model's state.
// It will also check the state to ensure that the changed fields
// are up to date before marking the field as changed.
func (m *ModelState) Mark(fieldName string) {
	if m == nil {
		return
	}

	if m.model == nil {
		panic("model state is not properly initialized: model is nil")
	}

	// Lazily allocate the changed set on first marked field.
	if m.changed == nil {
		m.changed = make(map[string]struct{}, 4)
	}
	m.changed[fieldName] = struct{}{}
}

// Changed returns true if the model's state has changed,
// meaning that at least one field has been modified
// since the last time the state was checked or reset.
//
// If checkState is true, it will first check the state
// to ensure that the changed fields are up to date.
func (m *ModelState) Changed(checkState bool) bool {
	if m == nil {
		return true
	}

	if checkState {
		m.checkState()
	}

	return len(m.changed) > 0
}

// HasChanged checks if a specific field has been changed
// in the model's state.
func (m *ModelState) FieldChanged(fieldName string) bool {
	if m == nil {
		return true
	}

	if m.model == nil {
		panic("model state is not properly initialized: model is nil")
	}

	if _, ok := m.changed[fieldName]; ok {
		return true
	}

	// if the field is not in the changed map,
	// we need to check if it has an initial value
	if idx := m.findInitial(fieldName); idx >= 0 {
		var field, ok = m.model.Field(fieldName)
		if !ok {
			return false // field does not exist in the model
		}

		var value = field.GetValue()
		return !reflect.DeepEqual(value, m.initial[idx].value)
	}

	return false
}

// InitialValue returns the initial value of a field in the model's state.
func (m *ModelState) InitialValue(fieldName string) (interface{}, bool) {
	if m == nil {
		return nil, false
	}

	if m.model == nil {
		panic("model state is not properly initialized: model is nil")
	}

	idx := m.findInitial(fieldName)
	if idx < 0 {
		return nil, false // field does not have an initial value
	}

	return m.initial[idx].value, true
}

// Reset clears the changed fields and initial values and
// reinitializes the initial values from the model's definitions.
// This is useful when the model is saved or reset.
func (m *ModelState) Reset() {
	if m == nil {
		return
	}

	if m.model == nil {
		panic("model state is not properly initialized: model is nil")
	}

	// Clear changed map in place without allocating when no fields have been marked.
	if len(m.changed) > 0 {
		clear(m.changed)
	}

	n := m.model.ObjectFields.Len()
	switch {
	case n == 0:
		m.initial = m.initialBuf[:0]
	case cap(m.initial) >= n:
		m.initial = m.initial[:0]
	case n <= len(m.initialBuf):
		m.initial = m.initialBuf[:0]
	default:
		m.initial = make([]initialEntry, 0, n)
	}

	for name, field := range m.model.ObjectFields.Iter() {
		m.initial = append(m.initial, initialEntry{
			name:  name,
			value: field.GetValue(),
		})
	}
}

// reset marks the given field as unchanged in the model's state.
func (m *ModelState) ResetFieldState(fieldName string) {
	if m == nil {
		return
	}

	var field, ok = m.model.Field(fieldName)
	if !ok {
		assert.Fail("field %q does not exist in model %T", fieldName, m.model)
	}

	delete(m.changed, fieldName)
	val := field.GetValue()
	if idx := m.findInitial(fieldName); idx >= 0 {
		m.initial[idx].value = val
		return
	}
	m.initial = append(m.initial, initialEntry{
		name:  fieldName,
		value: val,
	})
}
