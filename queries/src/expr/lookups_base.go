package expr

import (
	"context"
	"database/sql/driver"
	"fmt"
	"reflect"

	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/utils/builder"
)

type BaseLookup struct {
	AllowedDrivers []driver.Driver
	Identifier     LookupFilter
	ArgMin         int
	ArgMax         int
	Normalize      func(any) any
	ResolveFunc    func(inf *ExpressionInfo, lhsResolved ResolvedExpression, values []any) LookupExpression
}

func (l *BaseLookup) Drivers() []driver.Driver {
	return l.AllowedDrivers
}

func (l *BaseLookup) Name() string {
	return l.Identifier
}

func (l *BaseLookup) Arity() (min, max int) {
	return l.ArgMin, l.ArgMax
}

func (l *BaseLookup) NormalizeArgs(inf *ExpressionInfo, values []any) ([]any, error) {
	if l.Normalize == nil {
		return values, nil // no normalization function, return as is
	}

	var newValues = make([]any, len(values))
	for i, v := range values {
		newValues[i] = l.Normalize(v)
	}
	return newValues, nil
}

func (l *BaseLookup) Resolve(inf *ExpressionInfo, lhsResolved ResolvedExpression, values []any) func(sb builder.Builder) {
	if l.ResolveFunc == nil {
		panic(fmt.Sprintf(
			"lookup %q does not have a resolve function defined, cannot be used",
			l.Identifier,
		))
	}
	return l.ResolveFunc(inf, lhsResolved, values)
}

type LogicalLookup struct {
	BaseLookup
	Operator LogicalOp
}

func (l *LogicalLookup) NormalizeArgs(inf *ExpressionInfo, values []any) ([]any, error) {
	if len(values) != 1 {
		return nil, fmt.Errorf("lookup %s requires exactly one value", l.Identifier)
	}

	var v = values[0]
	switch v := v.(type) {
	case Expression:
		return []any{v.Resolve(inf)}, nil
	case ExpressionBuilder:
		return []any{v.BuildExpression().Resolve(inf)}, nil
	}

	return l.BaseLookup.NormalizeArgs(inf, values)
}

func (l *LogicalLookup) Resolve(inf *ExpressionInfo, lhsResolved ResolvedExpression, values []any) func(sb builder.Builder) {
	return func(sb builder.Builder) {
		inf.Lookups.FormatLookupExpr(
			sb, l.Identifier, lhsResolved,
		)
		sb.WriteString(" ")

		switch arg := values[0].(type) {
		case Expression:
			var inner builder.BaseBuilder
			arg.SQL(&inner)
			sb.AddVar(inner.Vars...)
			sb.AddError(inner.Errors...)

			var opRHS, _ = inf.Lookups.FormatLogicalOpRHS(
				l.Operator, inf.Lookups.FormatLookupCol(l.Identifier, inner.String()),
			)

			sb.WriteString(opRHS)
		default:
			var opRHS, exprArgs = inf.Lookups.FormatLogicalOpRHS(
				l.Operator, inf.Lookups.FormatLookupCol(l.Identifier, inf.Placeholder), arg,
			)
			sb.WriteString(opRHS)
			sb.AddVar(exprArgs...)
		}
	}
}

type PatternLookup struct {
	BaseLookup
	Pattern string
}

func (l *PatternLookup) Arity() (min, max int) {
	return 1, 1
}

func (l *PatternLookup) NormalizeArgs(inf *ExpressionInfo, value []any) ([]any, error) {
	var v = value[0]
	switch v := v.(type) {
	case Expression:
		return []any{v.Resolve(inf)}, nil
	}

	var rVal = reflect.ValueOf(v)
	if rVal.Kind() != reflect.String {
		return nil, fmt.Errorf("lookup %s requires a string value, got %T", l.Identifier, v)
	}

	var valStr = rVal.String()
	if l.Identifier == LOOKUP_IEXACT {
		return []any{valStr}, nil
	}
	var normalizedValue = inf.Lookups.PrepForLikeQuery(
		valStr,
	)

	return []any{normalizedValue}, nil
}

func (l *PatternLookup) Resolve(inf *ExpressionInfo, resolvedExpression ResolvedExpression, values []any) func(sb builder.Builder) {

	return func(sb builder.Builder) {

		inf.Lookups.FormatLookupExpr(
			sb, l.Identifier, resolvedExpression,
		)

		sb.WriteString(" ")

		switch arg := values[0].(type) {
		case Expression:
			inf.Lookups.PatternOpRHSExpr(sb, l.Identifier, arg)
		default:
			sb.WriteString(inf.Lookups.FormatOpRHS(
				l.Identifier, inf.Lookups.FormatLookupCol(
					l.Identifier, inf.Placeholder,
				),
			))
			sb.AddVar(fmt.Sprintf(
				l.Pattern, arg.(string),
			))
		}
	}
}

type IsNullLookup struct {
	BaseLookup
	ForString bool
}

func (l *IsNullLookup) Arity() (min, max int) {
	return 0, 1 // can be called with no arguments, defaults to true
}

func (l *IsNullLookup) NormalizeArgs(inf *ExpressionInfo, values []any) ([]any, error) {
	if len(values) == 0 {
		return []any{true}, nil // assume null if no values are provided
	}
	var isNull bool
	var rVal = reflect.ValueOf(values[0])
	switch rVal.Kind() {
	case reflect.Bool:
		isNull = rVal.Bool()
	default:
		isNull = rVal.IsZero()
	}
	return []any{isNull}, nil
}

func (l *IsNullLookup) Resolve(inf *ExpressionInfo, resolvedExpression ResolvedExpression, values []any) func(sb builder.Builder) {
	return func(sb builder.Builder) {
		inf.Lookups.FormatLookupExpr(sb, l.Identifier, resolvedExpression)

		if l.ForString {
			if values[0].(bool) {
				sb.WriteString(fmt.Sprintf(" = %s", inf.Quote("")))
			} else {
				sb.WriteString(fmt.Sprintf(" != %s", inf.Quote("")))
			}
			return
		}

		if values[0].(bool) {
			sb.WriteString(" IS NULL")
		} else {
			sb.WriteString(" IS NOT NULL")
		}
	}
}

type InLookup struct {
	BaseLookup
}

func (l *InLookup) Arity() (min, max int) {
	return 1, -1 // variable number of arguments
}

func (l *InLookup) NormalizeArgs(inf *ExpressionInfo, values []any) ([]any, error) {
	if len(values) == 0 {
		return nil, fmt.Errorf("lookup %s requires at least one value", l.Identifier)
	}

	switch v := values[0].(type) {
	case Expression:
		if len(values) > 1 {
			return nil, fmt.Errorf("lookup %s cannot be used with an expression and additional values", l.Identifier)
		}
		return []any{v.Resolve(inf)}, nil
	case ExpressionBuilder:
		if len(values) > 1 {
			return nil, fmt.Errorf("lookup %s cannot be used with an expression builder and additional values", l.Identifier)
		}
		return []any{v.BuildExpression().Resolve(inf)}, nil
	}

	values = flattenList(inf, values)
	if len(values) == 0 {
		return nil, nil
	}

	return values, nil
}

func (l *InLookup) Resolve(inf *ExpressionInfo, resolvedExpression ResolvedExpression, values []any) func(sb builder.Builder) {
	return func(sb builder.Builder) {
		if len(values) == 0 {
			sb.WriteString("1 = 0")
			return
		}

		inf.Lookups.FormatLookupExpr(
			sb, l.Identifier, resolvedExpression,
		)

		sb.WriteString(" IN (")

		for i, val := range values {
			if i > 0 {
				sb.WriteString(", ")
			}

			switch v := val.(type) {
			case Expression:
				v.SQL(sb)
			default:
				sb.WriteString(inf.Lookups.FormatLookupCol(
					l.Identifier, inf.Placeholder,
				))
				sb.AddVar(v)
			}
		}

		sb.WriteString(")")
	}
}

//	RegisterLookup("range", func(d driver.Driver, field string, value []any) (string, []any, error) {
//		if len(value) != 2 {
//			return "", value, fmt.Errorf("RANGE lookup requires exactly two values")
//		}
//		return fmt.Sprintf("%s BETWEEN ? AND ?", field), value, nil
//	})

type RangeLookup struct {
	BaseLookup
}

func (l *RangeLookup) Arity() (min, max int) {
	return 2, 2 // exactly two arguments
}

func (l *RangeLookup) Resolve(inf *ExpressionInfo, resolvedExpression ResolvedExpression, values []any) func(sb builder.Builder) {
	return func(sb builder.Builder) {
		if len(values) != 2 {
			panic(fmt.Sprintf("lookup %s requires exactly two values, got %d", l.Identifier, len(values)))
		}

		inf.Lookups.FormatLookupExpr(
			sb, l.Identifier, resolvedExpression,
		)

		sb.WriteString(" BETWEEN ")
		sb.WriteString(inf.Placeholder)
		sb.WriteString(" AND ")
		sb.WriteString(inf.Placeholder)

		sb.AddVar(values[0], values[1])
	}
}

func flattenList(inf *ExpressionInfo, values []any) []any {
	var inList = make([]any, 0, len(values))
	for _, v := range values {
		var rV = reflect.ValueOf(v)
		if !rV.IsValid() {
			inList = append(inList, nil)
			continue
		}

		if _, ok := v.(driver.Valuer); ok {
			inList = append(inList, normalizeDefinerArg(v))
			continue
		}

		if e, ok := v.(Expression); ok {
			v = e.Resolve(inf)
		}

		if rV.Kind() == reflect.Slice || rV.Kind() == reflect.Array {
			var inner = make([]any, 0, rV.Len())
			for i := 0; i < rV.Len(); i++ {
				var elem = rV.Index(i).Interface()
				inner = append(inner, elem)
			}
			inList = append(inList, flattenList(inf, inner)...)
			continue
		}

		inList = append(inList, normalizeDefinerArg(v))
	}
	return inList
}

func logicalLookup(lookupName LookupFilter, op LogicalOp, normalize func(any) any, allowedDrivers ...driver.Driver) Lookup {
	return &LogicalLookup{
		BaseLookup: BaseLookup{
			ArgMin:         1,
			ArgMax:         1,
			AllowedDrivers: allowedDrivers,
			Identifier:     lookupName,
			Normalize:      normalize,
		},
		Operator: op,
	}
}

func patternLookup(lookupName string, pattern string, allowedDrivers ...driver.Driver) Lookup {
	return &PatternLookup{
		BaseLookup: BaseLookup{
			Identifier:     lookupName,
			AllowedDrivers: allowedDrivers,
		},
		Pattern: pattern,
	}
}

func normalizeDefinerArg(v any) any {
	if definer, ok := v.(attrs.Definer); ok {
		var fieldDefs = attrs.Define(context.Background(), definer)
		var pk = fieldDefs.Primary()
		return pk.GetValue()
	}
	return v
}
