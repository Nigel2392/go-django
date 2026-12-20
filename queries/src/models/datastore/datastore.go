// Package datastore provides an embeddable mixin implementing queries.DataModel
// with a lazily initialized in-memory map store.
package datastore

import (
	"fmt"
	"strings"

	queries "github.com/Nigel2392/go-django/queries/src"
)

var (
	_ queries.DataModel      = (*Store)(nil)
	_ queries.ModelDataStore = MapDataStore(nil)
)

// MapDataStore is a simple map-backed implementation of queries.ModelDataStore.
type MapDataStore map[string]any

func (m MapDataStore) String() string {
	var sb strings.Builder
	sb.WriteString("[")
	i := 0
	for k, v := range m {
		if i > 0 {
			sb.WriteString(", ")
		}
		fmt.Fprintf(&sb, "%q: %v", k, v)
		i++
	}
	sb.WriteString("]")
	return sb.String()
}

func (m MapDataStore) HasValue(key string) bool {
	_, ok := m[key]
	return ok
}

func (m MapDataStore) SetValue(key string, value any) error {
	m[key] = value
	return nil
}

func (m MapDataStore) GetValue(key string) (any, bool) {
	v, ok := m[key]
	return v, ok
}

func (m MapDataStore) DeleteValue(key string) error {
	delete(m, key)
	return nil
}

// Store embeds a lazily initialized queries.ModelDataStore and promotes DataStore()
// to satisfy queries.DataModel without field/method name shadowing.
type Store struct {
	data queries.ModelDataStore
}

// DataStore returns the model's data store, allocating a MapDataStore on first access.
func (s *Store) DataStore() queries.ModelDataStore {
	if s.data == nil {
		s.data = make(MapDataStore)
	}
	return s.data
}
