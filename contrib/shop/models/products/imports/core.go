package imports

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/Nigel2392/go-django/contrib/revisions"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/except"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/Nigel2392/mux/v2"
	"github.com/Nigel2392/versatile"
)

type ImportReferencer interface {
	ReferenceID() string
}

type Step interface {
	ID() string
}

type Import[IMPORTABLE attrs.Definer] interface {
	attrs.Definer
	ID() uint64
	AsObject(ctx context.Context) (definer IMPORTABLE, err error)
	ObjectFromDB(ctx context.Context) (IMPORTABLE, error)
	IsImported() bool
	Reference() string
	CreatedAt() time.Time
}

type ModelReference[IMPORTABLE attrs.Definer] interface {
	Zero() Import[IMPORTABLE]
	Create(context.Context, IMPORTABLE) (Import[IMPORTABLE], error)
}

type Core[IMPORTABLE attrs.Definer] interface {
	Model() ModelReference[IMPORTABLE]
	BuildRouting(mux.Multiplexer) error
	GetQuerySet(ctx context.Context) ImportsQuerySetQuerySet[IMPORTABLE, *QuerySet[IMPORTABLE]]
}

type globalCoreRegistry struct {
	mu sync.RWMutex
	m  map[reflect.Type]any
}

func (i *globalCoreRegistry) get[I attrs.Definer]() *importCore[I] {
	i.mu.RLock()
	defer i.mu.RUnlock()

	rt := reflect.TypeFor[I]()
	ci, ok := i.m[rt]
	if !ok {
		except.Fail(
			http.StatusInternalServerError,
			"internal state incomplete or corrupted, core not found",
		)
	}

	c, ok := ci.(*importCore[I])
	if !ok {
		except.Fail(
			http.StatusInternalServerError,
			"internal state incomplete or corrupted, core is of type %T",
			ci,
		)
	}

	return c
}

var _globalCores = new(globalCoreRegistry{
	m: make(map[reflect.Type]any),
})

type importModelReference[I attrs.Definer] struct{ core *importCore[I] }

func (i *importModelReference[I]) Zero() Import[I] {
	return &imported[I]{core: i.core}
}

func (i *importModelReference[I]) Create(ctx context.Context, object I) (Import[I], error) {
	data, err := revisions.MarshalRevisionData(
		object,
		revisions.MarshallerSkipProxyFields(false),
		revisions.MarshallerAllowReadOnlyFields(true),
	)
	if err != nil {
		return nil, errors.Wrapf(err, "marshal revision data for %T", object)
	}

	defs := attrs.Define(ctx, object)
	prim := defs.Primary()

	primaryValue, err := prim.Value()
	if err != nil {
		return nil, errors.Wrapf(err, "primary field driver value for %T", object)
	}

	var primaryEncoded []byte
	if !versatile.IsZero(primaryValue) {
		primaryEncoded, err = json.Marshal(primaryValue)
		if err != nil {
			return nil, errors.Wrapf(err, "marshal primary field value for %T", object)
		}
	}

	var reference string
	if ref, ok := any(object).(ImportReferencer); ok {
		reference = ref.ReferenceID()
	} else {
		sum := sha512.Sum512(data)
		reference = base64.RawURLEncoding.EncodeToString(sum[:])
	}

	var obj = &imported[I]{
		core:                i.core,
		reference:           reference,
		data:                string(data),
		specificID:          string(primaryEncoded),
		specificContentType: contenttypes.NewContentType[attrs.Definer](object),
	}

	return obj, nil
}

type importCore[IMPORTABLE attrs.Definer] struct {
	tablePrefix string
	tableName   string
	reference   *importModelReference[IMPORTABLE]
	finalStep   Step
	steps       map[string]Step
	route       *mux.Route
}

func (i *importCore[I]) Model() ModelReference[I] {
	return i.reference
}
func (i *importCore[I]) GetQuerySet(ctx context.Context) ImportsQuerySetQuerySet[I, *QuerySet[I]] {
	return getQuerySet(ctx, i)
}
func (i *importCore[I]) BuildRouting(rt mux.Multiplexer) error {
	return nil
}
func (i *importCore[I]) stepForRef(stepName string) (Step, bool) {
	if i.finalStep != nil && stepName == i.finalStep.ID() {
		return i.finalStep, true
	}
	s, ok := i.steps[stepName]
	return s, ok
}
func (i *importCore[I]) setTablePrefix(s string) {
	i.tablePrefix = s
}
func (i *importCore[I]) setTable(s string) {
	i.tableName = s
}

type (
	tablePrefixer interface{ setTablePrefix(s string) }
	tableSetter   interface{ setTable(s string) }
)

func WithTablePrefix(s string) func(any) {
	return func(ic any) {
		ic.(tablePrefixer).setTablePrefix(s)
	}
}

func WithTableName(s string) func(any) {
	return func(ic any) {
		ic.(tableSetter).setTable(s)
	}
}

func CoreForModel[IMPORTABLE attrs.Definer](opts ...func(any)) Core[IMPORTABLE] {
	_globalCores.mu.Lock()
	defer _globalCores.mu.Unlock()

	rt := reflect.TypeFor[IMPORTABLE]()
	core, ok := _globalCores.m[rt]
	if ok {
		if len(opts) > 0 {
			except.Fail(
				http.StatusInternalServerError,
				"received options in CoreForModel when a Core for type %s was already registered",
				rt.Name(),
			)
		}

		return core.(Core[IMPORTABLE])
	}

	c := &importCore[IMPORTABLE]{}
	c.reference = &importModelReference[IMPORTABLE]{
		core: c,
	}

	for _, opt := range opts {
		opt(c)
	}

	if c.tablePrefix != "" && c.tableName != "" {
		panic("cannot provide both table prefix and table name")
	}

	if c.tableName == "" {
		c.tableName = newCoreTable[IMPORTABLE](c.tablePrefix)
	}

	_globalCores.m[rt] = c
	return c
}

func newCoreTable[IMPORTABLE attrs.Definer](tablePrefix string) string {
	var sb strings.Builder
	var typ = reflect.TypeFor[IMPORTABLE]()

	if tablePrefix != "" {
		sb.WriteString(tablePrefix)
		sb.WriteRune('_')
	}

	switch typ.Kind() {
	case reflect.Interface:
	default:
		var app, ok = djangoapps.GetAppForModel(typ)
		if ok {
			sb.WriteString(app.Name())
			sb.WriteRune('_')
		}
	}

	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}

	sb.WriteString(attrs.ColumnName(typ.Name()))
	sb.WriteString("_imports")
	return sb.String()
}
