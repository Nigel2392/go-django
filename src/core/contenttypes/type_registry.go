package contenttypes

import (
	"maps"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
)

// TypeRegistry caches immutable contentType metadata keyed by reflect.Type for lock-free reuse.
type TypeRegistry struct {
	mu    sync.Mutex
	cache atomic.Pointer[map[reflect.Type]*contentType]
}

// NewTypeRegistry creates an empty, concurrency-safe TypeRegistry.
func NewTypeRegistry() *TypeRegistry {
	return &TypeRegistry{}
}

// buildContentType constructs an immutable cached contentType with precomputed name strings.
func buildContentType(typ reflect.Type) *contentType {
	rTypeElem := typ
	if typ.Kind() == reflect.Ptr {
		rTypeElem = typ.Elem()
	}

	pkgPath := rTypeElem.PkgPath()
	modelName := rTypeElem.Name()

	appLabel := pkgPath
	if lastSlash := strings.LastIndexByte(pkgPath, '/'); lastSlash >= 0 {
		appLabel = pkgPath[lastSlash+1:]
	}

	return &contentType{
		rType:         typ,
		rTypeElem:     rTypeElem,
		pkgPath:       pkgPath,
		appLabel:      appLabel,
		modelName:     modelName,
		typeName:      pkgPath + "." + modelName,
		shortTypeName: appLabel + "." + modelName,
		cached:        true,
	}
}

// getOrCreate returns the cached contentType for typ, creating and publishing it once on cache miss.
func (r *TypeRegistry) getOrCreate(typ reflect.Type) *contentType {
	if typ == nil {
		return nil
	}

	if snap := r.cache.Load(); snap != nil {
		if ct, ok := (*snap)[typ]; ok {
			return ct
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	snap := r.cache.Load()
	if snap != nil {
		if ct, ok := (*snap)[typ]; ok {
			return ct
		}
	}

	ct := buildContentType(typ)
	var next map[reflect.Type]*contentType
	if snap == nil {
		next = make(map[reflect.Type]*contentType, 8)
	} else {
		next = maps.Clone(*snap)
	}
	next[typ] = ct
	r.cache.Store(&next)
	return ct
}

// NewContentType returns the cached BaseContentType for p's runtime type.
func (r *TypeRegistry) NewContentType[T any](p T) *BaseContentType[T] {
	return (*BaseContentType[T])(r.getOrCreate(reflect.TypeOf(p)))
}

// NewRContentType returns the cached BaseContentType for the given reflect.Type.
func (r *TypeRegistry) NewRContentType[T any](typ reflect.Type) *BaseContentType[T] {
	return (*BaseContentType[T])(r.getOrCreate(typ))
}

// Get returns the cached ContentType for p's runtime type.
func (r *TypeRegistry) Get(p any) ContentType {
	ct := r.getOrCreate(reflect.TypeOf(p))
	if ct == nil {
		return nil
	}
	return (*BaseContentType[any])(ct)
}

// ForType returns the cached ContentType for the given reflect.Type.
func (r *TypeRegistry) ForType(typ reflect.Type) ContentType {
	ct := r.getOrCreate(typ)
	if ct == nil {
		return nil
	}
	return (*BaseContentType[any])(ct)
}
