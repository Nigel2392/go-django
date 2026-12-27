package queries

import (
	"context"
	"database/sql/driver"
	"fmt"
	"reflect"

	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/attrutils"
	"github.com/Nigel2392/go-django/src/forms/fields"
	"github.com/Nigel2392/go-django/src/models"
	"github.com/Nigel2392/versatile/scan"
)

// ParseFieldValue coerces raw into the field's concrete Go type using static
// FieldDefinition metadata (without allocating a model instance) and returns
// the database-ready value (calling driver.Valuer when implemented).
// Returns errors.ValueError on conversion failure and errors.FieldNull on nil/zero.
func ParseFieldValue(field attrs.FieldDefinition, raw any) (any, error) {
	if field == nil {
		return nil, errors.FieldNotFound.Wrap("field definition is nil")
	}

	for rel := field.Rel(); rel != nil; rel = field.Rel() {
		target := rel.Field()
		if target == nil {
			if tm := attrs.GetModelMeta(rel.Model()); tm != nil {
				target = tm.Primary()
			}
		}
		if target == nil || target == field {
			break
		}
		field = target
	}

	if raw == nil {
		return nil, errors.FieldNull.Wrapf("field %q cannot be null", field.Name())
	}

	ft := field.Type()
	if ft == nil {
		return nil, errors.ValueError.Wrapf("field %q has nil type", field.Name())
	}
	if ft.Kind() == reflect.Pointer {
		ft = ft.Elem()
	}

	rt := reflect.TypeOf(raw)
	for rt.Kind() == reflect.Pointer {
		rv := reflect.ValueOf(raw)
		if rv.IsNil() {
			return nil, errors.FieldNull.Wrapf("field %q cannot be null", field.Name())
		}
		if dv, ok := raw.(driver.Valuer); ok {
			val, err := dv.Value()
			if err != nil {
				return nil, errors.ValueError.WithCause(err)
			}
			if val == nil || fields.IsZero(val) {
				return nil, errors.FieldNull.Wrapf("field %q cannot be null", field.Name())
			}
			return val, nil
		}
		raw = rv.Elem().Interface()
		rt = rv.Elem().Type()
	}

	if rt == ft {
		return unwrapFieldValue(field, raw)
	}

	dst := reflect.New(ft)
	wasSet, err := scan.RScan(dst, raw, scan.SF_DEFAULT)
	if err != nil {
		return nil, errors.ValueError.WithCause(err)
	}
	if !wasSet {
		if sc, ok := dst.Interface().(attrs.Scanner); ok {
			if err := sc.ScanAttribute(raw); err != nil {
				return nil, errors.ValueError.WithCause(err)
			}
			wasSet = true
		}
	}
	if !wasSet {
		return nil, errors.ValueError.Wrapf("cannot convert %T to %s for field %q", raw, ft, field.Name())
	}

	if dv, ok := dst.Interface().(driver.Valuer); ok {
		val, err := dv.Value()
		if err != nil {
			return nil, errors.ValueError.WithCause(err)
		}
		if val == nil || fields.IsZero(val) {
			return nil, errors.FieldNull.Wrapf("field %q cannot be null", field.Name())
		}
		return val, nil
	}

	return unwrapFieldValue(field, dst.Elem().Interface())
}

func unwrapFieldValue(field attrs.FieldDefinition, val any) (any, error) {
	if dv, ok := val.(driver.Valuer); ok {
		v, err := dv.Value()
		if err != nil {
			return nil, errors.ValueError.WithCause(err)
		}
		val = v
	}
	if val == nil || fields.IsZero(val) {
		return nil, errors.FieldNull.Wrapf("field %q cannot be null", field.Name())
	}
	return val, nil
}

func primaryFieldDef(model attrs.Definer) attrs.FieldDefinition {
	if attrs.IsModelRegistered(model) {
		return attrs.GetModelMeta(model).Primary()
	}
	return attrs.Define(context.Background(), model).Primary()
}

// ParsePrimaryKey coerces raw into the model's primary key field type using
// ModelMeta (no model instance allocation for registered models).
func ParsePrimaryKey(model attrs.Definer, raw any) (any, error) {
	return ParseFieldValue(primaryFieldDef(model), raw)
}

// ParsePrimaryKeys coerces a slice of raw values into the model's primary key type.
func ParsePrimaryKeys[T any](model attrs.Definer, raw []T) ([]any, error) {
	pk := primaryFieldDef(model)
	out := make([]any, len(raw))
	for i, v := range raw {
		val, err := ParseFieldValue(pk, v)
		if err != nil {
			return nil, err
		}
		out[i] = val
	}
	return out, nil
}

// CT_GetObject retrieves an object from the database by its identifier.
//
// This is a function with the CT_ prefix to indicate that it is a function to be used in a `contenttypes.ContentTypeDefinition` context.
func CT_GetObject(obj attrs.Definer) func(ctx context.Context, identifier any) (interface{}, error) {
	return func(ctx context.Context, identifier any) (interface{}, error) {
		var obj, err = GetObject(obj, identifier)
		return obj, err
	}
}

// CT_ListObjects lists objects from the database.
//
// This is a function with the CT_ prefix to indicate that it is a function to be used in a `contenttypes.ContentTypeDefinition` context.
func CT_ListObjects(obj attrs.Definer) func(ctx context.Context, offset, limit uint) ([]interface{}, error) {
	return func(ctx context.Context, amount, offset uint) ([]interface{}, error) {
		var results, err = ListObjects[attrs.Definer](obj, uint64(offset), uint64(amount))
		if err != nil {
			return nil, err
		}
		return attrutils.InterfaceList(results), nil
	}
}

// CT_ListObjectsByIDs lists objects from the database by their IDs.
//
// This is a function with the CT_ prefix to indicate that it is a function to be used in a `contenttypes.ContentTypeDefinition` context.
func CT_ListObjectsByIDs(obj attrs.Definer) func(ctx context.Context, i []interface{}) ([]interface{}, error) {
	return func(ctx context.Context, ids []interface{}) ([]interface{}, error) {
		var results, err = ListObjectsByIDs[attrs.Definer, any](obj, 0, 1000, ids)
		if err != nil {
			return nil, err
		}
		return attrutils.InterfaceList(results), nil
	}
}

// ListObjectsByIDs lists objects from the database by their IDs.
//
// It takes an offset, limit, and a slice of IDs as parameters and returns a slice of objects of type T.
func ListObjectsByIDs[T attrs.Definer, T2 any](object T, offset, limit uint64, ids []T2) ([]T, error) {
	primaryField := primaryFieldDef(object)
	parsedIDs, err := ParsePrimaryKeys(object, ids)
	if err != nil {
		return nil, err
	}

	var d, qErr = GetQuerySet(object).
		Filter(
			fmt.Sprintf("%s__in", primaryField.Name()),
			parsedIDs...,
		).
		Limit(int(limit)).
		Offset(int(offset)).
		All()

	if qErr != nil {
		return nil, qErr
	}

	var results = make([]T, 0, len(ids))
	for _, obj := range d {
		results = append(results, obj.Object)
	}

	return results, nil
}

// ListObjects lists objects from the database.
//
// It takes an offset and a limit as parameters and returns a slice of objects of type T.
func ListObjects[T attrs.Definer](object T, offset, limit uint64, ordering ...string) ([]T, error) {
	if offset > 0 && limit == 0 {
		limit = MAX_DEFAULT_RESULTS
	}

	var obj = attrs.NewObject[T](context.Background(), object)
	var d, err = GetQuerySet(obj).
		OrderBy(ordering...).
		Limit(int(limit)).
		Offset(int(offset)).
		All()

	if err != nil {
		return nil, err
	}

	var results = make([]T, 0, len(d))
	for _, obj := range d {
		results = append(results, obj.Object)
	}

	return results, nil
}

// GetObject retrieves an object from the database by its identifier.
//
// It takes an identifier as a parameter and returns the object of type T.
//
// The identifier can be any type, but it is expected to be the primary key of the object.
func GetObject[T attrs.Definer](object T, identifier any) (T, error) {
	var zero T
	primaryField := primaryFieldDef(object)
	primaryValue, err := ParseFieldValue(primaryField, identifier)
	if err != nil {
		return zero, err
	}

	d, err := GetQuerySet(object).
		Filter(
			fmt.Sprintf("%s__exact", primaryField.Name()),
			primaryValue,
		).
		Get()

	if err != nil {
		return zero, err
	}

	return d.Object, nil
}

// CountObjects counts the number of objects in the database.
func CountObjects[T attrs.Definer](obj T) (int64, error) {
	return GetQuerySet(obj).Count()
}

// SaveObject saves an object to the database.
//
// It checks if the primary key is set. If it is not set, it creates a new object. If it is set, it updates the existing object.
//
// It sends a pre-save signal before saving and a post-save signal after saving.
//
// If the object implements the models.Saver interface, it will call the Save method instead of executing a query.
func SaveObject[T attrs.Definer](obj T) error {
	var fieldDefs = attrs.Define(context.Background(), obj)
	var primaryField = fieldDefs.Primary()
	var primaryValue, err = primaryField.Value()
	if err != nil {
		return err
	}
	if fields.IsZero(primaryValue) {
		return CreateObject(obj)
	}
	_, err = UpdateObject(obj)
	return err
}

// CreateObject creates a new object in the database and sets its default values.
//
// It sends a pre-save signal before saving and a post-save signal after saving.
//
// If the object implements the models.Saver interface, it will call the Save method instead of executing a query.
func CreateObject[T attrs.Definer](obj T) error {
	var _, err = GetQuerySet(obj).Create(obj)
	return err
}

// UpdateObject updates an existing object in the database.
//
// It sends a pre-save signal before saving and a post-save signal after saving.
//
// If the object implements the models.Saver interface, it will call the Save method instead of executing a query.
func UpdateObject[T attrs.Definer](obj T) (int64, error) {
	var (
		definitions = attrs.Define(context.Background(), obj)
		primary     = definitions.Primary()
	)

	var primaryVal, err = primary.Value()
	if err != nil {
		return 0, err
	}

	var (
		qs = GetQuerySet(obj).
			Filter(primary.Name(), primaryVal)
	)

	var (
		saved bool
		d     int64
	)

	if saved, err = models.SaveModel(qs.Context(), obj); err != nil {
		return 0, err
	} else if saved {
		return 1, nil
	}

	d, err = qs.Update(obj)
	if err != nil {
		return 0, err
	}

	return d, nil
}

// DeleteObject deletes an object from the database.
//
// It sends a pre-delete signal before deleting and a post-delete signal after deleting.
//
// If the object implements the models.Deleter interface, it will call the Delete method instead of executing a query.
func DeleteObject[T attrs.Definer](obj T) (int64, error) {
	var (
		definitions = attrs.Define(context.Background(), obj)
		primary     = definitions.Primary()
	)

	var primaryVal, err = primary.Value()
	if err != nil {
		return 0, err
	}

	if deleted, err := models.DeleteModel(context.Background(), obj); err != nil {
		return 0, err
	} else if deleted {
		return 1, nil
	}

	d, err := GetQuerySet(obj).
		Filter(primary.Name(), primaryVal).
		Delete()
	if err != nil {
		return 0, err
	}

	return d, nil
}
