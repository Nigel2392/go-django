package queries

import (
	"github.com/Nigel2392/versatile"
)

func isZeroPK(v any) bool {
	switch k := v.(type) {
	case nil:
		return true
	case uint64:
		return k == 0
	case int64:
		return k == 0
	case int:
		return k == 0
	case uint:
		return k == 0
	case int32:
		return k == 0
	case uint32:
		return k == 0
	case string:
		return k == ""
	case bool:
		return !k
	case versatile.IsZeroer:
		return k.IsZero()
	default:
		return versatile.IsZero(v)
	}
}

const orderedMapHashThreshold = 16

type keyed interface {
	uniqueKey() any
}

// orderedMap is a lightweight ordered unique collection.
// It preserves insertion order via a slice and uses linear search over entries
// before promoting to a map once the entry count reaches orderedMapHashThreshold.
type orderedMap[V keyed] struct {
	entries   []V
	index     map[any]int
	overwrite bool
}

func (s *orderedMap[V]) get(key any) (V, bool) {
	if s.index != nil {
		idx, ok := s.index[key]
		if !ok {
			var zero V
			return zero, false
		}
		return s.entries[idx], true
	}
	for _, e := range s.entries {
		if e.uniqueKey() == key {
			return e, true
		}
	}
	var zero V
	return zero, false
}

func (s *orderedMap[V]) set(key any, value V) bool {
	if s.index != nil {
		if idx, ok := s.index[key]; ok {
			if s.overwrite {
				s.entries[idx] = value
				return true
			}
			return false
		}
		s.index[key] = len(s.entries)
		s.entries = append(s.entries, value)
		return true
	}

	for i, e := range s.entries {
		if e.uniqueKey() == key {
			if s.overwrite {
				s.entries[i] = value
				return true
			}
			return false
		}
	}

	if len(s.entries) >= orderedMapHashThreshold {
		s.index = make(map[any]int, len(s.entries)*2)
		for i, e := range s.entries {
			s.index[e.uniqueKey()] = i
		}
		s.index[key] = len(s.entries)
		s.entries = append(s.entries, value)
		return true
	}

	s.entries = append(s.entries, value)
	return true
}

func (s *orderedMap[V]) length() int {
	return len(s.entries)
}

func (s *orderedMap[V]) reset(capHint int, overwrite bool) {
	s.overwrite = overwrite
	if capHint > 0 && cap(s.entries) < capHint {
		s.entries = make([]V, 0, capHint)
	} else {
		s.entries = s.entries[:0]
	}
	if s.index != nil {
		clear(s.index)
		if capHint < orderedMapHashThreshold {
			s.index = nil
		}
	}
}

type orderedSet[V comparable] struct {
	entries []V
	index   map[V]int
}

func newOrderedSet[V comparable](capHint int) *orderedSet[V] {
	s := &orderedSet[V]{}
	if capHint > 0 {
		s.entries = make([]V, 0, capHint)
		if capHint >= orderedMapHashThreshold {
			s.index = make(map[V]int, capHint)
		}
	}
	return s
}

func (s *orderedSet[V]) set(key V) bool {
	if s.index != nil {
		if _, ok := s.index[key]; ok {
			return false
		}
		s.index[key] = len(s.entries)
		s.entries = append(s.entries, key)
		return true
	}

	for _, e := range s.entries {
		if e == key {
			return false
		}
	}

	if len(s.entries) >= orderedMapHashThreshold {
		s.index = make(map[V]int, len(s.entries)*2)
		for i, e := range s.entries {
			s.index[e] = i
		}
		s.index[key] = len(s.entries)
		s.entries = append(s.entries, key)
		return true
	}

	s.entries = append(s.entries, key)
	return true
}

func (s *orderedSet[V]) length() int {
	return len(s.entries)
}
