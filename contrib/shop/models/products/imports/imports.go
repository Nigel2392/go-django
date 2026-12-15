package imports

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"time"

	"github.com/Nigel2392/go-django/contrib/revisions"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/go-django/src/core/except"
)

var _ Import[attrs.Definer] = (*imported[attrs.Definer])(nil)

type imported[IMPORTED attrs.Definer] struct {
	core *importCore[IMPORTED]

	id                  uint64
	reference           string
	data                string
	step                string
	specificID          string
	specificContentType *contenttypes.BaseContentType[attrs.Definer]
	createdAt           time.Time
}

func (r *imported[I]) ensureCore() {
	if r.core == nil {
		r.core = _globalCores.get[I]()
	}
}

func (r *imported[I]) CreateObject(ctx context.Context, object attrs.Definer) attrs.Definer {
	o, ok := object.(*imported[I])
	if !ok {
		except.Fail(
			http.StatusInternalServerError,
			"received object of type %T in %T.CreateObject",
		)
	}

	core := r.core
	if r.core == nil {
		core = o.core
	}

	if core == nil {
		r.ensureCore()
		core = r.core
	}

	return &imported[I]{core: core}
}

func (r *imported[I]) ID() uint64 {
	return r.id
}

func (r *imported[I]) Reference() string {
	r.ensureCore()
	return r.reference
}

func (r *imported[I]) Step() (Step, bool) {
	r.ensureCore()
	return r.core.stepForRef(r.step)
}

func (r *imported[I]) IsImported() bool {
	r.ensureCore()
	return r.specificID != ""
}

func (r *imported[I]) CreatedAt() time.Time {
	r.ensureCore()
	return r.createdAt
}

// ObjectFromDB will return the object that this revision is for.
//
// It will NOT populate the object with the data from the revision.
func (r *imported[I]) ObjectFromDB(ctx context.Context) (zero I, err error) {
	r.ensureCore()
	if r.specificID == "" {
		return zero, errors.FieldNull.Wrapf("specific ID is not provided for revision %q", r.specificContentType)
	}

	var (
		meta           = attrs.GetModelMeta(r.specificContentType.New())
		primary        = meta.Primary()
		primaryType    = primary.Type()
		newPrimaryKeyV = reflect.New(primaryType)
		newPrimaryKey  = newPrimaryKeyV.Interface()
	)

	err = json.Unmarshal([]byte(r.specificID), newPrimaryKey)
	if err != nil {
		return zero, err
	}

	cTypeDef := contenttypes.DefinitionForType(r.specificContentType.TypeName())
	objInstance, err := cTypeDef.Instance(ctx, newPrimaryKey)
	if err != nil {
		return zero, err
	}

	return objInstance.(I), nil
}

// AsObject will return the object that this revision is for.
//
// It will populate the object with the data from the revision.
//
// If the context does not return true when passed to [queries.IsCommitContext]
// the object will not be fetched from the database.
func (r *imported[I]) AsObject(ctx context.Context) (definer I, err error) {
	r.ensureCore()
	var zero I
	var cTypeDef = contenttypes.DefinitionForType(r.specificContentType.TypeName())
	if cTypeDef == nil {
		return zero, errors.TypeMismatch.Wrapf(
			"content type %q not found", r.specificContentType,
		)
	}

	if r.specificID != "" && queries.IsCommitContext(ctx) {
		definer, err = r.ObjectFromDB(ctx)
		if err != nil {
			return zero, errors.Wrap(err, "getting object from db")
		}
	} else {
		definer = attrs.NewObject[I](
			ctx, r.specificContentType.New(),
		)
	}

	err = revisions.UnmarshalRevisionData(definer, []byte(r.data))
	if err != nil {
		return zero, errors.Wrap(err, "unmarshaling revision data into object")
	}

	return definer, nil
}

func (m *imported[IMPORTED]) TableName() string {
	return m.core.tableName
}

func (m *imported[I]) FieldDefs(ctx context.Context) attrs.Definitions {
	m.ensureCore()

	return attrs.Make[*imported[I], attrs.Field](ctx, m,
		fattrs.Field(m, "id", &m.id, func() fattrs.Config[*imported[I], uint64] {
			return fattrs.Config[*imported[I], uint64]{
				Primary:  true,
				ReadOnly: true,
			}
		}),
		fattrs.Field(m, "reference", &m.reference, func() fattrs.Config[*imported[I], string] {
			return fattrs.Config[*imported[I], string]{
				Null:     false,
				Blank:    false,
				ReadOnly: true,
			}
		}),
		fattrs.Field(m, "step", &m.step, func() fattrs.Config[*imported[I], string] {
			return fattrs.Config[*imported[I], string]{
				Null:     false,
				Blank:    false,
				ReadOnly: true,
				Attributes: map[string]any{
					migrator.AttrUseInDBKey: m.core.finalStep != nil,
				},
			}
		}),
		fattrs.Field(m, "data", &m.data, func() fattrs.Config[*imported[I], string] {
			return fattrs.Config[*imported[I], string]{
				Null:     false,
				Blank:    false,
				ReadOnly: true,
			}
		}),
		fattrs.Field(m, "specificID", &m.specificID, func() fattrs.Config[*imported[I], string] {
			return fattrs.Config[*imported[I], string]{
				Null:     true,
				ReadOnly: true,
			}
		}),
		fattrs.Field(m, "specificContentType", &m.specificContentType, func() fattrs.Config[*imported[I], *contenttypes.BaseContentType[attrs.Definer]] {
			return fattrs.Config[*imported[I], *contenttypes.BaseContentType[attrs.Definer]]{
				Null:     false,
				ReadOnly: true,
			}
		}),
		fattrs.Field(m, "createdAt", &m.createdAt, func() fattrs.Config[*imported[I], time.Time] {
			return fattrs.Config[*imported[I], time.Time]{
				AutoNowAdd: true,
				ReadOnly:   true,
			}
		}),
	)
}
