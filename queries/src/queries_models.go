package queries

import (
	"context"
	"database/sql/driver"
	"encoding/base64"
	"fmt"
	"hash/fnv"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

const __GENERATE_WHERE_CLAUSE_FOR_OBJECTS = "queries.__GENERATE_WHERE_CLAUSE_FOR_OBJECTS"

// GenerateObjectsWhereClause generates a where clause for the given objects.
//
// This where clause is used to reference the given objects in the database.
//
//   - If the model has a primary key defined, it will
//     generate a where clause based on the primary key.
//
//   - If the model does not have a primary key defined,
//     it will try to generate a where clause based on
//     the unique fields or unique together attrs.
//
//   - If no primary key, unique fields or unique together
//     fields are defined, it will return an error.
func GenerateObjectsWhereClause[T attrs.Definer](objects ...T) ([]expr.ClauseExpression, error) {

	if len(objects) == 0 {
		return []expr.ClauseExpression{}, nil
	}

	var (
		modelMeta  = attrs.GetModelMeta(objects[0])
		primaryDef = modelMeta.Definitions().Primary()
	)

	if primaryDef == nil {
		// If the model has no primary key defined, we need to generate a where clause
		//
		// There has to be a function registered which can generate a proper where clause
		// for selections, this can be based on multiple fields of the object.
		var q, has = modelMeta.Storage(__GENERATE_WHERE_CLAUSE_FOR_OBJECTS)
		if !has {
			return nil, errors.NotImplemented.WithCause(fmt.Errorf(
				"model %T has no primary key defined and no function registered to generate a where clause",
				objects[0],
			))
		}

		var or = make([]expr.Expression, 0, len(objects))
		switch q := q.(type) {
		case func([]attrs.Definer) ([]expr.ClauseExpression, error):
			var definers = make([]attrs.Definer, len(objects))
			for i, object := range objects {
				definers[i] = object
			}

			var exprs, err = q(definers)
			if err != nil {
				return nil, fmt.Errorf("error generating where clause for objects %T: %w", objects[0], err)
			}

			for _, expr := range exprs {
				or = append(or, expr)
			}

		case func(attrs.Definer) ([]expr.ClauseExpression, error):
			for _, object := range objects {
				var exprs, err = q(object)
				if err != nil {
					return nil, fmt.Errorf("error generating where clause for object %T: %w", object, err)
				}
				for _, expr := range exprs {
					or = append(or, expr)
				}
			}

		case func(attrs.Definer) (expr.ClauseExpression, error):
			for _, object := range objects {
				var expr, err = q(object)
				if err != nil {
					return nil, fmt.Errorf("error generating where clause for object %T: %w", object, err)
				}
				or = append(or, expr)
			}

		default:
			return nil, errors.NoUniqueKey.WithCause(fmt.Errorf(
				"model %T has no primary key defined, cannot generate where clause",
				objects[0],
			))
		}

		return []expr.ClauseExpression{expr.Or(or...)}, nil
	} else {
		var primaryName = primaryDef.Name()

		if len(objects) == 1 {
			var obj = objects[0]
			var defs = attrs.Define(context.Background(), obj)
			var prim = defs.Primary()

			return expr.Express(primaryName, prim.GetValue()), nil
		}

		var ids = make([]any, 0, len(objects))
		for _, object := range objects {
			var def = attrs.Define(context.Background(), object)
			var primary = def.Primary()
			ids = append(ids, primary.GetValue())
		}

		return []expr.ClauseExpression{expr.Q(
			fmt.Sprintf("%s__in", primaryName), ids,
		)}, nil
	}
}

type keyPart struct {
	name  string
	value driver.Value
}

type _stringer interface {
	String() string
}

// isZeroKeyVal avoids reflection in attrs.IsZero for common primitive key types while matching its exact semantics.
func isZeroKeyVal(v any) bool {
	switch k := v.(type) {
	case nil:
		return true
	case uint64:
		return k == 0
	case int64:
		return k == 0
	case int:
		return k == 0
	case uint:
		return k == 0
	case uint32:
		return k == 0
	case int32:
		return k == 0
	case string, bool:
		return false
	default:
		return attrs.IsZero(v)
	}
}

// appendIntKey formats a predeclared integer key into dst without fmt reflection.
func appendIntKey(dst []byte, v any) ([]byte, bool) {
	switch n := v.(type) {
	case uint64:
		return strconv.AppendUint(dst, n, 10), true
	case int64:
		return strconv.AppendInt(dst, n, 10), true
	case int:
		return strconv.AppendInt(dst, int64(n), 10), true
	case uint:
		return strconv.AppendUint(dst, uint64(n), 10), true
	case uint32:
		return strconv.AppendUint(dst, uint64(n), 10), true
	case int32:
		return strconv.AppendInt(dst, int64(n), 10), true
	case uint16:
		return strconv.AppendUint(dst, uint64(n), 10), true
	case int16:
		return strconv.AppendInt(dst, int64(n), 10), true
	case uint8:
		return strconv.AppendUint(dst, uint64(n), 10), true
	case int8:
		return strconv.AppendInt(dst, int64(n), 10), true
	default:
		return dst, false
	}
}

// formatThroughKey formats integer through keys on a stack buffer to avoid fmt.Sprintf reflection and temporary allocations.
func formatThroughKey(val1, val2 any) string {
	var buf [48]byte
	if b, ok := appendIntKey(buf[:0], val1); ok {
		b = append(b, ':')
		if b, ok = appendIntKey(b, val2); ok {
			return string(b)
		}
	}
	return fmt.Sprintf("%v:%v", val1, val2)
}

// Use the model meta to get the unique key for an object.
//
// If the model has a primary key defined, it will return the primary key value.
//
// If the model does not have a primary key defined, it will return the unique fields
// or unique together fields as a string of [fieldName]:[fieldValue]:[fieldName]:[fieldValue] pairs.
func GetUniqueKey(ctx context.Context, modelObject any) (any, error) {

	var (
		obj     attrs.Definer
		objDefs attrs.Definitions
	)
	switch o := modelObject.(type) {
	case attrs.Definer:
		obj = o
		if !attrs.ThroughModelMeta(o).IsThroughModel {
			if pk := attrs.PrimaryKey(ctx, o); !isZeroKeyVal(pk) {
				return pk, nil
			}
		}
		objDefs = attrs.Define(ctx, o)
	case attrs.Definitions:
		obj = o.Instance()
		objDefs = o
	case attrs.Field:
		obj = o.Instance()
		if o.IsPrimary() {

			var val = attrs.PrimaryKey(ctx, o)
			if !attrs.IsZero(val) {
				return val, nil
			}

			goto createKey
		}

		objDefs = attrs.Define(ctx, obj)

	default:
		return nil, errors.TypeMismatch.WithCause(fmt.Errorf(
			"unexpected type for model object %T, expected attrs.Definer or attrs.Definitions",
			modelObject,
		))
	}

createKey:
	var (
		// Only fetch ThroughModelMeta once and defer GetModelMeta until the unique-fields fallback is actually reached.
		throughMeta  = attrs.ThroughModelMeta(obj)
		primaryField = objDefs.Primary()
		primaryVal   any
		err          error
	)

	if throughMeta.IsThroughModel {
		var sourceField = throughMeta.GetSourceField(nil, objDefs)
		var targetField = throughMeta.GetTargetField(nil, objDefs)

		val1, err := sourceField.Value()
		if err != nil {
			return nil, errors.Wrapf(
				err, "failed to get value for source field %q in through object %T",
				sourceField.Name(), obj,
			)
		}

		val2, err := targetField.Value()
		if err != nil {
			return nil, errors.Wrapf(
				err, "failed to get value for target field %q in through object %T",
				targetField.Name(), obj,
			)
		}

		if !isZeroKeyVal(val1) && !isZeroKeyVal(val2) {
			return formatThroughKey(val1, val2), nil
		}
	}

	if primaryField != nil {
		primaryVal = attrs.PrimaryKey(ctx, primaryField)

		if !isZeroKeyVal(primaryVal) {
			return primaryVal, nil
		}
	}

	var modelMeta = attrs.GetModelMeta(obj)
	var uniqueFields = getMetaUniqueFields(modelMeta)
	if len(uniqueFields) == 0 {
		return nil, errors.NoUniqueKey.WithCause(fmt.Errorf(
			"model %T (%v) has no unique fields or unique together fields, cannot generate unique key",
			obj, primaryVal,
		))
	}

uniqueFieldsLoop:
	for _, fieldNames := range uniqueFields {
		var uniqueKeyParts = make([]keyPart, 0, len(fieldNames))
		for _, fieldName := range fieldNames {
			var field, ok = objDefs.Field(fieldName)
			if !ok {
				panic(fmt.Sprintf("field %q not found in model %T", fieldName, obj))
			}

			var val, err = field.Value()
			if err != nil {
				return nil, errors.ValueError.WithCause(fmt.Errorf(
					"error getting value for field %q in model %T: %w",
					fieldName, obj, err,
				))
			}

			if val == nil || attrs.IsZero(val) {
				continue uniqueFieldsLoop
			}

			uniqueKeyParts = append(uniqueKeyParts, keyPart{
				name:  fieldName,
				value: val,
			})
		}

		if len(uniqueKeyParts) == 0 {
			continue uniqueFieldsLoop
		}

		if len(uniqueKeyParts) == 1 {
			// If there is only one unique field, return its value directly
			return uniqueKeyParts[0].value, nil
		}

		var sb strings.Builder
		for i, part := range uniqueKeyParts {
			if i > 0 {
				sb.WriteString(":")
			}
			sb.WriteString(part.name)
			sb.WriteString(":")

			// ensure the value is properly formatted
			// otherwise this might cause a security issue
			// returning conflicting non- unique key values
			switch v := part.value.(type) {
			case string:
				sb.WriteString(url.QueryEscape(v)) // percent-encode
			case []byte:
				sb.WriteString(base64.StdEncoding.EncodeToString(v))
			case time.Time:
				sb.WriteString(v.UTC().Format(time.RFC3339Nano)) // consistent time format
			case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
				sb.WriteString(fmt.Sprintf("%d", v))
			case float32, float64:
				sb.WriteString(fmt.Sprintf("%f", v))
			case bool:
				if v {
					sb.WriteString("true")
				} else {
					sb.WriteString("false")
				}
			case nil:
				sb.WriteString("nil")
			default:
				var hash = fnv.New64a()
				_, err = hash.Write([]byte(fmt.Sprintf("%v", v)))
				if err != nil {
					return nil, fmt.Errorf(
						"error hashing value for field %q in model %T: %w",
						part.name, obj, err,
					)
				}
				var hashBytes = hash.Sum(nil)
				sb.WriteString(fmt.Sprintf("%x", hashBytes))
			}
		}

		// Generate a unique key by hashing the string representation
		return sb.String(), nil
	}

	return nil, errors.NoUniqueKey.WithCause(fmt.Errorf(
		"model %T not have enough unique fields or unique together fields set to generate a unique key",
		obj,
	))
}
