package omap

import (
	"cmp"
	"iter"
)

type OrderedMapIter[K cmp.Ordered, V any] iter.Seq2[K, V]

func (o OrderedMapIter[K, V]) CollectValues() []V {
	vals := make([]V, 0)
	for _, v := range o {
		vals = append(vals, v)
	}
	return vals
}

type OrderedMap[K cmp.Ordered, V any] struct {
	entries   []V
	index     map[K]int
	overwrite bool
}

func NewOrderedMap[K cmp.Ordered, V any](overwritable bool, cap int) *OrderedMap[K, V] {
	return &OrderedMap[K, V]{
		overwrite: overwritable,
		entries:   make([]V, 0, cap),
		index:     make(map[K]int, cap),
	}
}

func (s *OrderedMap[K, V]) GetDefault(key K, _default ...V) V {
	var d, ok = s.Get(key)
	if !ok && len(_default) > 0 {
		d = _default[0]
	}
	return d
}

func (s *OrderedMap[K, V]) Get(key K) (V, bool) {
	idx, ok := s.index[key]
	if !ok {
		var zero V
		return zero, false
	}
	return s.entries[idx], true
}

func (s *OrderedMap[K, V]) Set(key K, value V) bool {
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

func (s *OrderedMap[K, V]) Items() OrderedMapIter[K, V] {
	return func(yield func(K, V) bool) {
		keys := make(map[int]K, len(s.index))
		for k, i := range s.index {
			keys[i] = k
		}
		for idx, entry := range s.entries {
			if !yield(keys[idx], entry) {
				break
			}
		}
	}
}

func (s *OrderedMap[K, V]) Length() int {
	return len(s.entries)
}
