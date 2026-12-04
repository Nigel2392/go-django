package configure

import (
	"fmt"
	"reflect"
	"sync"
)

var CONFIGS = NewRegistry()

type (
	ConfigKey      = string
	KeyType[T any] interface {
		ConfigKey() ConfigKey
		FindConfig(obj any) (v T, found bool)
		RegisterFinder(func(object any) (T, bool))
	}
	finder[T any] struct {
		cnfKey ConfigKey
		find   func(object any) (T, bool) // <func(...any) MODEL_CONFIG_OPTIONS>
	}
	finderObj interface {
		key() ConfigKey
		matches(ret any) bool
		findForObj(obj any) (any, bool)
	}
)

func (f finder[T]) key() ConfigKey {
	return f.cnfKey
}

func (f finder[T]) matches(ret any) bool {
	if ret == nil {
		return false
	}

	_, ok := ret.(T)
	return ok
}

func (f finder[T]) findForObj(obj any) (any, bool) {
	return f.find(obj)
}

type registry struct {
	mu        sync.Mutex
	_finders  map[ConfigKey]struct{}
	finders   []finderObj
	libKeys   []string
	libs      map[string][]func() []any
	found     map[ConfigKey]map[reflect.Type]any
	onceSetup sync.Once
	ready     bool
}

func NewRegistry() *registry {
	return new(registry{
		_finders: make(map[ConfigKey]struct{}),
		finders:  make([]finderObj, 0),
		libKeys:  make([]string, 0),
		libs:     make(map[string][]func() []any),
		found:    make(map[ConfigKey]map[reflect.Type]any),
	})
}

func (r *registry) NewKey[T any](keyname string) KeyType[T] {
	return &keyType[T]{
		reg: r,
		key: ConfigKey(keyname),
	}
}

func (r *registry) FindConfig[T any](key ConfigKey, obj any) (v T, found bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.ready {
		r.onceSetup.Do(r.makeReady)
	}

	typMap, ok := r.found[key]
	if !ok {
		return v, false
	}

	rt := reflect.TypeOf(obj)
	fnv, ok := typMap[rt]
	if !ok {
		return v, false
	}

	fn, ok := fnv.(T)
	if !ok {
		return v, false
	}

	return fn, true
}

func (r *registry) makeReady() {
	type info struct {
		typ reflect.Type
		obj any
	}

	r.found = make(map[ConfigKey]map[reflect.Type]any)
	_found := make(map[reflect.Type]struct{})
	found := make([]info, 0)

	for _, libkey := range r.libKeys {
		for _, fn := range r.libs[libkey] {
			for _, obj := range fn() {
				rt := reflect.TypeOf(obj)
				_, ok := _found[rt]
				if ok {
					continue
				}

				_found[rt] = struct{}{}
				found = append(found, info{
					typ: rt,
					obj: obj,
				})
			}
		}
	}

	for _, finder := range r.finders {
		findersTypes, ok := r.found[finder.key()]
		if !ok {
			findersTypes = make(map[reflect.Type]any)
			r.found[finder.key()] = findersTypes
		}

	foundloop:
		for _, info := range found {
			fn, ok := finder.findForObj(info.obj)
			if !ok {
				continue foundloop
			}

			if !finder.matches(fn) {
				continue foundloop
			}

			findersTypes[info.typ] = fn
		}
	}

	r.ready = true
}

func (r *registry) registerFinder[T any](configKey ConfigKey, f func(object any) (T, bool)) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.ready {
		panic("cannot register configuration finders at runtime")
	}

	if _, found := r._finders[configKey]; found {
		panic(fmt.Sprintf(
			"cannot register config finder with key %q twice", configKey))
	}

	r.finders = append(r.finders, finder[T]{
		cnfKey: configKey,
		find:   f,
	})

	r._finders[configKey] = struct{}{}
}

func (r *registry) RegisterSearchLibrary(libKey string, lib ...func() []any) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.ready {
		panic("cannot register configuration finders at runtime")
	}

	_, found := r.libs[libKey]
	if found {
		panic(fmt.Sprintf(
			"cannot register config library with key %q twice", libKey))
	}

	r.libKeys = append(r.libKeys, libKey)
	r.libs[libKey] = lib
}
