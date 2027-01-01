package queries

import (
	"context"
	"database/sql"
	"iter"
	"reflect"

	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

var (
	_ BaseReadQuerySet[attrs.Definer, *QuerySet[attrs.Definer]] = (*WrappedQuerySet[attrs.Definer, *GenericQuerySet, *QuerySet[attrs.Definer]])(nil)
	_ BaseQuerySet[attrs.Definer, *QuerySet[attrs.Definer]]     = (*WrappedQuerySet[attrs.Definer, *GenericQuerySet, *QuerySet[attrs.Definer]])(nil)
)

type WrappedQuerySet[T any, CONV AbstractQuerySet[T, CONV], ORIG AbstractQuerySet[T, ORIG]] struct {
	AbstractQuerySet[T, ORIG]
	embedder CONV
}

func WrapQuerySet[T any, CONV AbstractQuerySet[T, CONV], ORIG AbstractQuerySet[T, ORIG]](qs ORIG, embedder CONV) *WrappedQuerySet[T, CONV, ORIG] {
	if _, ok := any(embedder).(QuerySetCanClone[T, CONV, ORIG]); !ok {
		panic("embedder must implement QuerySetCanClone[T, CONV, ORIG]")
	}

	return &WrappedQuerySet[T, CONV, ORIG]{
		AbstractQuerySet: qs,
		embedder:         embedder,
	}
}

type (
	QuerySetCanSetup interface {
		Setup()
	}
	QuerySetCanBeforeExec interface {
		BeforeExec() error
	}
	QuerySetCanAfterExec interface {
		AfterExec(res any) error
	}
	QuerySetCanClone[T any, CONV AbstractQuerySet[T, CONV], ORIG AbstractQuerySet[T, ORIG]] interface {
		/*
			Your custom queryset must implement the following method to preserve immutability across the queryset.
			this is **REQUIRED**.

			func (qs *SpecificQuerySet[ORIGINAL, SPECIFIC, QS]) CloneQuerySet(wrapped *queries.WrappedQuerySet[ORIGINAL, *SpecificQuerySet[ORIGINAL, SPECIFIC, QS], QS]) *SpecificQuerySet[ORIGINAL, SPECIFIC, QS] {
				return &SpecificQuerySet[ORIGINAL, SPECIFIC, QS]{
					WrappedQuerySet: wrapped,
					opts:            qs.opts,
				}
			}
		*/
		CloneQuerySet(*WrappedQuerySet[T, CONV, ORIG]) CONV
	}
)

func (w *WrappedQuerySet[T, CONV, ORIG]) Base() ORIG {
	return w.AbstractQuerySet.Clone()
}

func (w *WrappedQuerySet[T, CONV, ORIG]) setup() {
	if canSetup, ok := any(w.embedder).(attrs.CanSetup); ok {
		canSetup.Setup(w.Context())
	}
}

func (w *WrappedQuerySet[T, CONV, ORIG]) beforeReadExec() error {
	if canBeforeExec, ok := any(w.embedder).(QuerySetCanBeforeExec); ok {
		return canBeforeExec.BeforeExec()
	}
	return nil
}

func (w *WrappedQuerySet[T, CONV, ORIG]) afterReadExec(res any) error {
	if canAfterExec, ok := any(w.embedder).(QuerySetCanAfterExec); ok {
		return canAfterExec.AfterExec(res)
	}
	return nil
}

func (w *WrappedQuerySet[T, CONV, ORIG]) WithContext(ctx context.Context) CONV {
	w = w.clone()
	w.AbstractQuerySet = w.AbstractQuerySet.WithContext(ctx)
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) WithExt(ext any) CONV {
	w = w.clone()
	w.AbstractQuerySet = w.AbstractQuerySet.WithExt(ext)
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) With(mods ...QueryModifier) CONV {
	w = w.clone()
	w.AbstractQuerySet = w.AbstractQuerySet.With(mods...)
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Ext(t reflect.Type) (any, bool) {
	if w == nil || w.AbstractQuerySet == nil {
		return nil, false
	}
	return w.AbstractQuerySet.Ext(t)
}

func (w *WrappedQuerySet[T, CONV, ORIG]) BuildExpression() expr.Expression {
	w.setup()
	return w.AbstractQuerySet.BuildExpression()
}

func (w *WrappedQuerySet[T, CONV, ORIG]) clone() *WrappedQuerySet[T, CONV, ORIG] {
	var wrapped = &WrappedQuerySet[T, CONV, ORIG]{
		AbstractQuerySet: w.AbstractQuerySet.Clone(),
	}
	var cloner = any(w.embedder).(QuerySetCanClone[T, CONV, ORIG])
	wrapped.embedder = cloner.CloneQuerySet(wrapped)
	return wrapped
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Clone() CONV {
	w = w.clone()
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Distinct() CONV {
	w = w.clone()
	w.AbstractQuerySet = w.AbstractQuerySet.Distinct()
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Select(fields ...any) CONV {
	w = w.clone()
	w.setup()
	w.AbstractQuerySet = w.AbstractQuerySet.Select(fields...)
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Preload(fields ...any) CONV {
	w = w.clone()
	w.setup()
	w.AbstractQuerySet = w.AbstractQuerySet.Preload(fields...)
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) SelectRelated(fields ...string) CONV {
	w = w.clone()
	w.setup()
	w.AbstractQuerySet = w.AbstractQuerySet.SelectRelated(fields...)
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Filter(key interface{}, vals ...interface{}) CONV {
	w = w.clone()
	w.setup()
	w.AbstractQuerySet = w.AbstractQuerySet.Filter(key, vals...)
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) GroupBy(fields ...any) CONV {
	w = w.clone()
	w.setup()
	w.AbstractQuerySet = w.AbstractQuerySet.GroupBy(fields...)
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Limit(n int) CONV {
	w = w.clone()
	w.AbstractQuerySet = w.AbstractQuerySet.Limit(n)
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Offset(n int) CONV {
	w = w.clone()
	w.AbstractQuerySet = w.AbstractQuerySet.Offset(n)
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) OrderBy(fields ...string) CONV {
	w = w.clone()
	w.setup()
	// w.BaseQuerySet = w.BaseQuerySet.OrderBy(fields...)
	w.AbstractQuerySet = w.AbstractQuerySet.OrderBy(fields...)
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Reverse() CONV {
	w = w.clone()
	w.AbstractQuerySet = w.AbstractQuerySet.Reverse()
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) ExplicitSave() CONV {
	w = w.clone()
	w.AbstractQuerySet = w.AbstractQuerySet.ExplicitSave()
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Annotate(aliasOrAliasMap interface{}, exprs ...expr.Expression) CONV {
	w = w.clone()
	w.setup()
	w.AbstractQuerySet = w.AbstractQuerySet.Annotate(aliasOrAliasMap, exprs...)
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) ForUpdate() CONV {
	w = w.clone()
	w.AbstractQuerySet = w.AbstractQuerySet.ForUpdate()
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Prefix(prefix string) CONV {
	w = w.clone()
	w.setup()
	w.AbstractQuerySet = w.AbstractQuerySet.Prefix(prefix)
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Having(key interface{}, vals ...interface{}) CONV {
	w = w.clone()
	w.setup()
	w.AbstractQuerySet = w.AbstractQuerySet.Having(key, vals...)
	return w.embedder
}

func (w *WrappedQuerySet[T, CONV, ORIG]) All() (Rows[T], error) {
	w.setup()

	if err := w.beforeReadExec(); err != nil {
		return nil, err
	}

	type readQs interface {
		All() (Rows[T], error)
	}

	if readQs, ok := w.AbstractQuerySet.(readQs); ok {
		res, err := readQs.All()
		if err != nil {
			return nil, err
		}
		return res, w.afterReadExec(res)
	}

	panic("All method not implemented on underlying queryset")
}

func (w *WrappedQuerySet[T, CONV, ORIG]) IterAll() (int, iter.Seq2[*Row[T], error], error) {
	w.setup()
	type readQs interface {
		IterAll() (int, iter.Seq2[*Row[T], error], error)
	}
	if readQs, ok := w.AbstractQuerySet.(readQs); ok {
		return readQs.IterAll()
	}
	panic("IterAll method not implemented on underlying queryset")
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Exists() (bool, error) {
	w.setup()
	if err := w.beforeReadExec(); err != nil {
		return false, err
	}

	type readQs interface {
		Exists() (bool, error)
	}

	if readQs, ok := w.AbstractQuerySet.(readQs); ok {
		exists, err := readQs.Exists()
		if err != nil {
			return false, err
		}
		return exists, w.afterReadExec(exists)
	}

	panic("Exists method not implemented on underlying queryset")
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Count() (int64, error) {
	w.setup()
	if err := w.beforeReadExec(); err != nil {
		return 0, err
	}

	type readQs interface {
		Count() (int64, error)
	}
	if readQs, ok := w.AbstractQuerySet.(readQs); ok {
		count, err := readQs.Count()
		if err != nil {
			return 0, err
		}
		return count, w.afterReadExec(count)
	}

	panic("Count method not implemented on underlying queryset")
}

func (w *WrappedQuerySet[T, CONV, ORIG]) First() (*Row[T], error) {
	w.setup()
	if err := w.beforeReadExec(); err != nil {
		return nil, err
	}

	type readQs interface {
		First() (*Row[T], error)
	}

	if readQs, ok := w.AbstractQuerySet.(readQs); ok {
		res, err := readQs.First()
		if err != nil {
			return nil, err
		}
		return res, w.afterReadExec(res)
	}

	panic("First method not implemented on underlying queryset")
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Last() (*Row[T], error) {
	w.setup()
	if err := w.beforeReadExec(); err != nil {
		return nil, err
	}

	type readQs interface {
		Last() (*Row[T], error)
	}

	if readQs, ok := w.AbstractQuerySet.(readQs); ok {
		res, err := readQs.Last()
		if err != nil {
			return nil, err
		}
		return res, w.afterReadExec(res)
	}

	panic("Last method not implemented on underlying queryset")

}

func (w *WrappedQuerySet[T, CONV, ORIG]) Get() (*Row[T], error) {
	w.setup()
	if err := w.beforeReadExec(); err != nil {
		return nil, err
	}

	type readQs interface {
		Get() (*Row[T], error)
	}

	if readQs, ok := w.AbstractQuerySet.(readQs); ok {
		res, err := readQs.Get()
		if err != nil {
			return nil, err
		}
		return res, w.afterReadExec(res)
	}

	panic("Get method not implemented on underlying queryset")
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Values(fields ...any) ([]map[string]any, error) {
	w.setup()
	if err := w.beforeReadExec(); err != nil {
		return nil, err
	}

	type readQs interface {
		Values(fields ...any) ([]map[string]any, error)
	}
	if readQs, ok := w.AbstractQuerySet.(readQs); ok {
		res, err := readQs.Values(fields...)
		if err != nil {
			return nil, err
		}
		return res, w.afterReadExec(res)
	}

	panic("Values method not implemented on underlying queryset")
}

func (w *WrappedQuerySet[T, CONV, ORIG]) ValuesList(fields ...any) ([][]interface{}, error) {
	w.setup()
	if err := w.beforeReadExec(); err != nil {
		return nil, err
	}
	type readQs interface {
		ValuesList(fields ...any) ([][]interface{}, error)
	}
	if readQs, ok := w.AbstractQuerySet.(readQs); ok {
		res, err := readQs.ValuesList(fields...)
		if err != nil {
			return nil, err
		}
		return res, w.afterReadExec(res)
	}

	panic("ValuesList method not implemented on underlying queryset")
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Aggregate(annotations map[string]expr.Expression) (map[string]any, error) {
	w.setup()
	if err := w.beforeReadExec(); err != nil {
		return nil, err
	}

	type readQs interface {
		Aggregate(annotations map[string]expr.Expression) (map[string]any, error)
	}

	if readQs, ok := w.AbstractQuerySet.(readQs); ok {
		res, err := readQs.Aggregate(annotations)
		if err != nil {
			return nil, err
		}
		return res, w.afterReadExec(res)
	}

	panic("Aggregate method not implemented on underlying queryset")
}

// this method is pretty much only used in subquery expressions.
func (w *WrappedQuerySet[T, CONV, ORIG]) QueryAll(fields ...any) CompiledRowsQuery[[][]interface{}] {
	if q, ok := w.AbstractQuerySet.(interface {
		QueryAll(fields ...any) CompiledRowsQuery[[][]interface{}]
	}); ok {
		return q.QueryAll(fields...)
	}
	panic("QueryAll method not implemented on underlying queryset")
}

// this method is pretty much only used in subquery expressions.
func (w *WrappedQuerySet[T, CONV, ORIG]) QueryAggregate() CompiledRowsQuery[[][]interface{}] {
	if q, ok := w.AbstractQuerySet.(interface {
		QueryAggregate() CompiledRowsQuery[[][]interface{}]
	}); ok {
		return q.QueryAggregate()
	}
	panic("QueryAggregate method not implemented on underlying queryset")
}

// this method is pretty much only used in subquery expressions.
func (w *WrappedQuerySet[T, CONV, ORIG]) QueryCount() CompiledRowQuery[int64] {
	if q, ok := w.AbstractQuerySet.(interface {
		QueryCount() CompiledRowQuery[int64]
	}); ok {
		return q.QueryCount()
	}
	panic("QueryCount method not implemented on underlying queryset")
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Create(value T) (T, error) {
	if q, ok := w.AbstractQuerySet.(interface {
		Create(value T) (T, error)
	}); ok {
		return q.Create(value)
	}
	panic("Create method not implemented on underlying queryset")
}
func (w *WrappedQuerySet[T, CONV, ORIG]) Update(value T, expressions ...any) (int64, error) {
	if q, ok := w.AbstractQuerySet.(interface {
		Update(value T, expressions ...any) (int64, error)
	}); ok {
		return q.Update(value, expressions...)
	}
	panic("Update method not implemented on underlying queryset")
}
func (w *WrappedQuerySet[T, CONV, ORIG]) GetOrCreate(value T) (T, bool, error) {
	if q, ok := w.AbstractQuerySet.(interface {
		GetOrCreate(value T) (T, bool, error)
	}); ok {
		return q.GetOrCreate(value)
	}
	panic("GetOrCreate method not implemented on underlying queryset")
}
func (w *WrappedQuerySet[T, CONV, ORIG]) BulkCreate(objects []T) ([]T, error) {
	if q, ok := w.AbstractQuerySet.(interface {
		BulkCreate(objects []T) ([]T, error)
	}); ok {
		return q.BulkCreate(objects)
	}
	panic("BulkCreate method not implemented on underlying queryset")
}
func (w *WrappedQuerySet[T, CONV, ORIG]) BatchCreate(objects []T) ([]T, error) {
	if q, ok := w.AbstractQuerySet.(interface {
		BatchCreate(objects []T) ([]T, error)
	}); ok {
		return q.BatchCreate(objects)
	}
	panic("BatchCreate method not implemented on underlying queryset")
}
func (w *WrappedQuerySet[T, CONV, ORIG]) BulkUpdate(params ...any) (int64, error) {
	if q, ok := w.AbstractQuerySet.(interface {
		BulkUpdate(params ...any) (int64, error)
	}); ok {
		return q.BulkUpdate(params...)
	}
	panic("BulkUpdate method not implemented on underlying queryset")
}
func (w *WrappedQuerySet[T, CONV, ORIG]) BatchUpdate(params ...any) (int64, error) {
	if q, ok := w.AbstractQuerySet.(interface {
		BatchUpdate(params ...any) (int64, error)
	}); ok {
		return q.BatchUpdate(params...)
	}
	panic("BatchUpdate method not implemented on underlying queryset")
}
func (w *WrappedQuerySet[T, CONV, ORIG]) Delete(objects ...T) (int64, error) {
	if q, ok := w.AbstractQuerySet.(interface {
		Delete(objects ...T) (int64, error)
	}); ok {
		return q.Delete(objects...)
	}
	panic("Delete method not implemented on underlying queryset")
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Row(sqlStr string, args ...interface{}) drivers.SQLRow {
	if q, ok := w.AbstractQuerySet.(interface {
		Row(sqlStr string, args ...interface{}) drivers.SQLRow
	}); ok {
		return q.Row(sqlStr, args...)
	}
	panic("Row method not implemented on underlying queryset")
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Rows(sqlStr string, args ...interface{}) (drivers.SQLRows, error) {
	if q, ok := w.AbstractQuerySet.(interface {
		Rows(sqlStr string, args ...interface{}) (drivers.SQLRows, error)
	}); ok {
		return q.Rows(sqlStr, args...)
	}
	panic("Rows method not implemented on underlying queryset")
}

func (w *WrappedQuerySet[T, CONV, ORIG]) Exec(sqlStr string, args ...interface{}) (sql.Result, error) {
	if q, ok := w.AbstractQuerySet.(interface {
		Exec(sqlStr string, args ...interface{}) (sql.Result, error)
	}); ok {
		return q.Exec(sqlStr, args...)
	}
	panic("Exec method not implemented on underlying queryset")
}
