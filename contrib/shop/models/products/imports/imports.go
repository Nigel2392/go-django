package imports

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/Nigel2392/go-django/contrib/revisions"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
)

type Import = imported

type imported struct {
	id                  uint64
	reference           string
	data                string
	specificID          string
	specificContentType *contenttypes.BaseContentType[attrs.Definer]
	createdAt           time.Time
}

func (r *imported) ID() uint64 {
	return r.id
}

func (r *imported) Reference() string {
	return r.reference
}

func (r *imported) CreatedAt() time.Time {
	return r.createdAt
}

// ObjectFromDB will return the object that this revision is for.
//
// It will NOT populate the object with the data from the revision.
func (r *imported) ObjectFromDB(ctx context.Context) (attrs.Definer, error) {
	if r.specificID == "" {
		return nil, errors.FieldNull.Wrapf("specific ID is not provided for revision %q", r.specificContentType)
	}

	var meta = attrs.GetModelMeta(r.specificContentType.New())
	var primary = meta.Primary()
	var primaryType = primary.Type()
	var newPrimaryKeyV = reflect.New(primaryType)
	var newPrimaryKey = newPrimaryKeyV.Interface()
	err := json.Unmarshal([]byte(r.specificID), newPrimaryKey)
	if err != nil {
		return nil, err
	}

	cTypeDef := contenttypes.DefinitionForType(r.specificContentType.TypeName())
	objInstance, err := cTypeDef.Instance(ctx, newPrimaryKey)
	if err != nil {
		return nil, err
	}

	return objInstance.(attrs.Definer), nil
}

// AsObject will return the object that this revision is for.
//
// It will populate the object with the data from the revision.
//
// If the context does not return true when passed to [queries.IsCommitContext]
// the object will not be fetched from the database.
func (r *imported) AsObject(ctx context.Context) (definer attrs.Definer, err error) {
	var cTypeDef = contenttypes.DefinitionForType(r.specificContentType.TypeName())
	if cTypeDef == nil {
		return nil, errors.TypeMismatch.Wrapf(
			"content type %q not found", r.specificContentType,
		)
	}

	if r.specificID != "" && queries.IsCommitContext(ctx) {
		definer, err = r.ObjectFromDB(ctx)
		if err != nil {
			return nil, errors.Wrap(err, "getting object from db")
		}
	} else {
		definer = attrs.NewObject[attrs.Definer](
			ctx, r.specificContentType.New(),
		)
	}

	err = revisions.UnmarshalRevisionData(definer, []byte(r.data))
	if err != nil {
		return nil, errors.Wrap(err, "unmarshaling revision data into object")
	}

	return definer, nil
}

func (m *imported) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make[*imported, any](ctx, m,
		fattrs.Field(m, "id", &m.id, func() fattrs.Config[*imported, uint64] {
			return fattrs.Config[*imported, uint64]{
				Primary:  true,
				ReadOnly: true,
			}
		}),
		fattrs.Field(m, "reference", &m.reference, func() fattrs.Config[*imported, string] {
			return fattrs.Config[*imported, string]{
				Null:     false,
				Blank:    false,
				ReadOnly: true,
			}
		}),
		fattrs.Field(m, "data", &m.data, func() fattrs.Config[*imported, string] {
			return fattrs.Config[*imported, string]{
				Null:     false,
				Blank:    false,
				ReadOnly: true,
			}
		}),
		fattrs.Field(m, "specificID", &m.specificID, func() fattrs.Config[*imported, string] {
			return fattrs.Config[*imported, string]{
				Null:     true,
				ReadOnly: true,
			}
		}),
		fattrs.Field(m, "specificContentType", &m.specificContentType, func() fattrs.Config[*imported, *contenttypes.BaseContentType[attrs.Definer]] {
			return fattrs.Config[*imported, *contenttypes.BaseContentType[attrs.Definer]]{
				Null:     false,
				ReadOnly: true,
			}
		}),
		fattrs.Field(m, "createdAt", &m.createdAt, func() fattrs.Config[*imported, time.Time] {
			return fattrs.Config[*imported, time.Time]{
				AutoNowAdd: true,
				ReadOnly:   true,
			}
		}),
	)
}
