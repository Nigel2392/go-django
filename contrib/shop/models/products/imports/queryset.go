package imports

import (
	"context"
	"fmt"
	"time"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
)

// An ImportsQuerySetQuerySet is a collection of queries that can be executed against a database.
type ImportsQuerySetQuerySet[IMPORTED attrs.Definer, QS ImportsQuerySetQuerySet[IMPORTED, QS]] interface {
	queries.BaseReadQuerySet[Import[IMPORTED], QS]
	queries.BaseValuesQuerySet[Import[IMPORTED], QS]
	queries.BaseRawQuerySet[Import[IMPORTED], QS]
	queries.BaseValuesQuerySet[Import[IMPORTED], QS]
	queries.BaseBulkQuerySet[Import[IMPORTED], QS]

	Imported(done bool) QS
	References(refs ...string) QS
	Since(t time.Time) QS
	Types(types ...any) QS
	ReferenceMap() (map[string]Import[IMPORTED], error)
	Create(objects ...IMPORTED) ([]Import[IMPORTED], error)
}

type wrappedQuerySet[IMPORTED attrs.Definer, QS ImportsQuerySetQuerySet[IMPORTED, QS]] = queries.WrappedQuerySet[Import[IMPORTED], QS, *queries.QuerySet[Import[IMPORTED]]]

type QuerySet[IMPORTED attrs.Definer] struct {
	core *importCore[IMPORTED]
	*wrappedQuerySet[IMPORTED, *QuerySet[IMPORTED]]
}

func getQuerySet[IMPORTED attrs.Definer](ctx context.Context, core *importCore[IMPORTED]) ImportsQuerySetQuerySet[IMPORTED, *QuerySet[IMPORTED]] {
	qs := &QuerySet[IMPORTED]{core: core}
	qs.wrappedQuerySet = queries.WrapQuerySet[Import[IMPORTED]](
		queries.GetQuerySet[Import[IMPORTED]](&imported[IMPORTED]{}),
		qs,
	)
	return qs.WithContext(ctx)
}

func (qs *QuerySet[I]) CloneQuerySet(wrapped *queries.WrappedQuerySet[Import[I], *QuerySet[I], *queries.QuerySet[Import[I]]]) *QuerySet[I] {
	return &QuerySet[I]{
		wrappedQuerySet: wrapped,
		core:            qs.core,
	}
}

func (qs *QuerySet[I]) Imported(done bool) *QuerySet[I] {

	if qs.core.finalStep != nil {
		if done {
			return qs.Filter("step", qs.core.finalStep.ID())
		} else {
			return qs.Filter("step__not", qs.core.finalStep.ID())
		}
	}

	if done {
		return qs.Filter("specificID__not", "")
	} else {
		return qs.Filter("specificID", "")
	}
}

func (qs *QuerySet[I]) References(refs ...string) *QuerySet[I] {
	return qs.Filter("reference__in", refs)
}

func (qs *QuerySet[I]) Since(t time.Time) *QuerySet[I] {
	return qs.Filter("createdAt__gte", t)
}

func (qs *QuerySet[I]) Types(types ...any) *QuerySet[I] {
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

func (qs *QuerySet[I]) ReferenceMap() (map[string]Import[I], error) {
	n, rowIter, err := qs.IterAll()
	if err != nil {
		return map[string]Import[I]{}, err
	}

	var m = make(map[string]Import[I], n)
	for row, err := range rowIter {
		if err != nil {
			return map[string]Import[I]{}, err
		}

		m[row.Object.Reference()] = row.Object
	}

	return m, nil
}

func (qs *QuerySet[I]) Create(objects ...I) ([]Import[I], error) {
	var imports = make([]Import[I], 0, len(objects))
	for _, object := range objects {

		newImport, err := qs.core.reference.Create(qs.Context(), object)
		if err != nil {
			return nil, errors.Wrapf(err, "%T", qs)
		}

		imports = append(imports, newImport)
	}

	return qs.BulkCreate(imports)
}

// type ImportRow struct {
// 	queries.Row[Import]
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
