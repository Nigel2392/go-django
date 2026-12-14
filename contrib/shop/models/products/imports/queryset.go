package imports

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Nigel2392/go-django/contrib/revisions"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
	"github.com/Nigel2392/versatile"
)

type ImportReferencer interface {
	ReferenceID() string
}

type wrappedQuerySet = queries.WrappedQuerySet[*Import, *QuerySet, *queries.QuerySet[*Import]]

type QuerySet struct {
	*wrappedQuerySet
}

func GetQuerySet(ctx context.Context) *QuerySet {
	qs := &QuerySet{}
	qs.wrappedQuerySet = queries.WrapQuerySet[*Import](
		queries.GetQuerySet(&Import{}),
		qs,
	)
	return qs.WithContext(ctx)
}

func (qs *QuerySet) CloneQuerySet(wrapped *queries.WrappedQuerySet[*Import, *QuerySet, *queries.QuerySet[*Import]]) *QuerySet {
	return &QuerySet{
		wrappedQuerySet: wrapped,
	}
}

func (qs *QuerySet) Imported(done bool) *QuerySet {
	if done {
		return qs.Filter("specificID__not", "")
	}
	return qs.Filter("specificID", "")
}

func (qs *QuerySet) References(refs ...string) *QuerySet {
	return qs.Filter("reference__in", refs)
}

func (qs *QuerySet) Since(t time.Time) *QuerySet {
	return qs.Filter("createdAt__gte", t)
}

func (qs *QuerySet) Types(types ...any) *QuerySet {
	if len(types) == 0 {
		return qs
	}

	var typeNames = make([]string, len(types))
	for i, t := range types {
		switch v := t.(type) {
		case string:
			typeNames[i] = contenttypes.ReverseAlias(v)
		case attrs.Definer:
			typeNames[i] = contenttypes.NewContentType(v).TypeName()
		case contenttypes.ContentType:
			typeNames[i] = v.TypeName()
		default:
			panic(fmt.Errorf(
				"invalid type %T for ForTypes, expected string, attrs.Definer or contenttypes.ContentType", t,
			))
		}
	}

	if len(typeNames) == 1 {
		return qs.Filter("specificContentType", typeNames[0])
	}

	return qs.Filter("specificContentType__in", typeNames)
}

func (qs *QuerySet) ReferenceMap() (map[string]*Import, error) {
	n, rowIter, err := qs.IterAll()
	if err != nil {
		return map[string]*Import{}, err
	}

	var m = make(map[string]*Import, n)
	for row, err := range rowIter {
		if err != nil {
			return map[string]*Import{}, err
		}

		m[row.Object.reference] = row.Object
	}

	return m, nil
}

func (qs *QuerySet) Create[IMPORTABLE attrs.Definer](objects ...IMPORTABLE) ([]*Import, error) {
	var imports = make([]*Import, 0, len(objects))
	for _, object := range objects {
		data, err := revisions.MarshalRevisionData(
			object,
			revisions.MarshallerSkipProxyFields(false),
			revisions.MarshallerAllowReadOnlyFields(true),
		)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to marshal revision data for object %T", object)
		}

		defs := attrs.Define(qs.Context(), object)
		prim := defs.Primary()

		primaryValue, err := prim.Value()
		if err != nil {
			return nil, errors.Wrapf(err, "failed to retrieve primary field driver value for object %T", object)
		}

		var primaryEncoded []byte
		if !versatile.IsZero(primaryValue) {
			primaryEncoded, err = json.Marshal(primaryValue)
			if err != nil {
				return nil, errors.Wrapf(err, "failed to marshal primary field value for object %T", object)
			}
		}

		var reference string
		if ref, ok := any(object).(ImportReferencer); ok {
			reference = ref.ReferenceID()
		} else {
			sum := sha512.Sum512(data)
			reference = base64.RawURLEncoding.EncodeToString(sum[:])
		}

		imports = append(imports, &Import{
			reference:           reference,
			data:                string(data),
			specificID:          string(primaryEncoded),
			specificContentType: contenttypes.NewContentType[attrs.Definer](object),
		})
	}

	return qs.BulkCreate(imports)
}

// type ImportRow struct {
// 	queries.Row[*Import]
// 	Specific attrs.Definer
// }

// func (qs *QuerySet) Iter() (int, iter.Seq2[*ImportRow, error], error) {

// 	n, rowIter, err := qs.IterAll()
// 	if err != nil {
// 		return n, nil, err
// 	}

// 	iter := func(yield func(*ImportRow, error) bool) {

// 	}

// 	return n, iter, nil
// }
