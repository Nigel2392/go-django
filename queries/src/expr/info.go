package expr

import (
	"database/sql/driver"
	"fmt"
	"strings"

	"github.com/Nigel2392/go-django/queries/src/alias"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/utils/builder"
)

type ExpressionLookupInfo struct {
	// PrepForLikeQuery is a function that prepares the value for a LIKE query.
	//
	// It takes any value and returns a string that is properly formatted and
	// escaped for use in a LIKE query.
	PrepForLikeQuery func(any) string

	// FormatLookupCol is a function that formats the left-hand side and right-hand side of
	// a lookup operation in the query.
	//
	// It takes the operator and the left-hand side value and returns a formatted string.
	// This is used to format the left-hand side of an operator in the query for iexact, icontains, etc.
	//
	// The default compiler has a format function for the following operators:
	//
	// - iexact
	// - icontains
	// - istartswith
	// - iendswith
	FormatLookupCol func(string, string) string

	// LogicalOpRHS is a map of logical operators to functions that format the right-hand side of the operator.
	//
	// It takes the logical operator and the right-hand side value and returns a formatted string.
	//
	// The defualt compiler has logical operators for:
	//
	// - EQ
	// - NE
	// - GT
	// - LT
	// - GTE
	// - LTE
	// - ADD
	// - SUB
	// - MUL
	// - DIV
	// - MOD
	// - BITAND
	// - BITOR
	// - BITXOR
	// - BITLSH
	// - BITRSH
	// - BITNOT
	LogicalOpRHS map[LogicalOp]func(rhs string, value []any) (string, []any)

	// Operators is a map of lookup operations to format strings.
	//
	// It is used to format the operators in the query.
	//
	// Use ExpressionInfo.FormatOp(...) to format the operator.
	//
	// The default compiler has operators for:
	//
	// - iexact
	// - contains
	// - icontains
	// - regex
	// - iregex
	// - startswith
	// - endswith
	// - istartswith
	// - iendswith
	OperatorsRHS map[string]string

	// PatternOps is a map of pattern operators to format strings.
	//
	// It is used to format operators when the operator is used as
	// an expression in a pattern match, such as 'contains' or 'icontains'.
	//
	// Use ExpressionInfo.PatternOp(...) to format the pattern operator.
	//
	// The default compiler supports pattern operators for:
	//
	// - contains
	// - icontains
	// - startswith
	// - endswith
	// - istartswith
	// - iendswith
	PatternOpsRHS map[string]string
}

type ExpressionInfo struct {
	// Driver is the driver used to execute the query.
	Driver driver.Driver

	// Dialect defines driver-specific syntax, quoting, placeholder, and lookup formatting rules.
	Dialect drivers.Dialect

	// Resolver is the field resolver used to resolve fields in the queryset.
	Resolver FieldResolver

	// Placeholder is the placeholder to use in the query.
	//
	// It is used to format the placeholders in the query.
	Placeholder string

	// FormatField is a function that formats the field for the SQL query.
	//
	// It takes a TableColumn and returns the formatted field as a string
	// and a slice of possible args that can be used in the query.
	FormatField func(*alias.Generator, *TableColumn) (string, []any)

	// Quote is a function that quotes the given string for use in a SQL query.
	Quote func(string) string

	// QuoteIdentifier is a function that quotes the given identifier for use in a SQL query.
	//
	// It should be used to quote table names, column names, and other identifiers such as aliases.
	//
	// It should only be used for advanced use cases, such as when creating custom expressions
	// or when there is no other way to format an identifier (see [ExpressionStatement.Resolve] for example).
	QuoteIdentifier func(string) string

	// Lookups provides information about how to format the lookups
	// used in the query.
	Lookups ExpressionLookupInfo

	// ForUpdate specifies if the expression is used in an UPDATE statement
	// or UPDATE- like statement.
	//
	// This will automatically append "= ?" to the SQL TableColumn statement
	ForUpdate bool

	// SupportsWhereExpressionAlias indicates if the database supports WHERE expressions with aliases.
	SupportsWhereAlias bool

	// SupportsAsExpr indicates if the current method of building expressions support aliasing the expression.
	// i.e. `COUNT('name') AS 'my_name'`
	SupportsAsExpr bool

	// keep track of stateKey -> cloned expressioninfo objects
	clones map[string]*ExpressionInfo

	// keep track of current chain, required for virtual fields
	chain []string
}

// LogicalOpsFromDialect converts a dialect's logical operator map to
// expr.LogicalOp keys.
func LogicalOpsFromDialect(dialect drivers.Dialect) map[LogicalOp]func(rhs string, value []any) (string, []any) {
	if dialect == nil {
		return nil
	}
	var raw = dialect.LogicalOpRHS()
	var out = make(map[LogicalOp]func(rhs string, value []any) (string, []any), len(raw))
	for op, fn := range raw {
		out[LogicalOp(op)] = fn
	}
	return out
}

// FormatColumn formats a [TableColumn] using the quoting, placeholder, and list
// delimiters defined on the given [drivers.Dialect].
func FormatColumn(dialect drivers.Dialect, aliasGen *alias.Generator, col *TableColumn) (string, []any) {
	if err := col.Validate(); err != nil {
		panic(fmt.Errorf("cannot format column: %w", err))
	}

	var (
		sb          strings.Builder
		args        = make([]any, 0, 1)
		placeholder = dialect.Placeholder()
	)

	if col.TableOrAlias != "" {
		var name = col.TableOrAlias
		if aliasGen != nil && aliasGen.Prefix != "" {
			name = aliasGen.Prefix + "_" + name
		}
		sb.WriteString(dialect.QuoteIdentifier(name))
		sb.WriteByte('.')
	}

	var aliasWritten bool
	switch {
	case col.FieldColumn != nil:
		var colName = col.FieldColumn.ColumnName()
		if colName == "" {
			panic(fmt.Errorf("cannot format column with empty column name: %+v (%s)", col, col.FieldColumn.Name()))
		}
		sb.WriteString(dialect.QuoteIdentifier(colName))

	case col.RawSQL != "":
		sb.WriteString(col.RawSQL)
		args = append(args, col.Values...)

	case len(col.Values) > 0:
		var flattened bool
		var values = make([]any, 0, len(col.Values))
		for _, v := range col.Values {
			if val, ok := v.([]interface{}); ok {
				values = append(values, val...)
				flattened = true
			} else {
				values = append(values, v)
			}
		}

		var listOpen, listClose = dialect.ListDelimiters()
		if len(values) > 1 || flattened {
			sb.WriteString(listOpen)
		}

		for i, v := range values {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(placeholder)
			args = append(args, v)
		}

		if len(values) > 1 || flattened {
			sb.WriteString(listClose)
		}

	case col.FieldAlias != "":
		aliasWritten = true
		sb.WriteString(dialect.QuoteIdentifier(col.FieldAlias))

	default:
		panic(fmt.Errorf("cannot format column, no field, value or raw SQL provided: %+v", col))
	}

	if col.FieldAlias != "" && !aliasWritten {
		sb.WriteString(" AS ")
		sb.WriteString(dialect.QuoteIdentifier(col.FieldAlias))
	}

	if col.ForUpdate {
		sb.WriteString(" = ")
		sb.WriteString(placeholder)
	}

	return sb.String(), args
}

// NewExpressionInfoForDriver constructs an [*ExpressionInfo] directly from a
// registered [drivers.Driver] (accepted as *drivers.Driver, driver.Driver, or
// registered driver name string) without requiring a full QueryCompiler.
func NewExpressionInfoForDriver(drv any, r FieldResolver, updating bool) *ExpressionInfo {
	var d, ok = drivers.Retrieve(drv)
	if !ok || d == nil {
		panic(fmt.Errorf("unknown driver %T (%v): driver must be registered via drivers.Register", drv, drv))
	}
	if d.Dialect == nil {
		panic(fmt.Errorf("driver %q has no Dialect configured", d.Name))
	}

	var dialect = d.Dialect
	return &ExpressionInfo{
		Driver:          d.Driver,
		Dialect:         dialect,
		Resolver:        r,
		Placeholder:     dialect.Placeholder(),
		FormatField:     func(ag *alias.Generator, col *TableColumn) (string, []any) { return FormatColumn(dialect, ag, col) },
		Quote:           dialect.QuoteString,
		QuoteIdentifier: dialect.QuoteIdentifier,
		Lookups: ExpressionLookupInfo{
			PrepForLikeQuery: dialect.PrepForLikeQuery,
			FormatLookupCol:  dialect.FormatLookupCol,
			LogicalOpRHS:     LogicalOpsFromDialect(dialect),
			OperatorsRHS:     dialect.LookupOperatorsRHS(),
			PatternOpsRHS:    dialect.LookupPatternOperatorsRHS(),
		},
		ForUpdate:          updating,
		SupportsWhereAlias: dialect.SupportsWhereAlias(),
		SupportsAsExpr:     true,
	}
}

func (inf *ExpressionInfo) ForExpressionChain(chain []string) *ExpressionInfo {
	if len(chain) == 0 {
		return inf
	}

	return &ExpressionInfo{
		Driver:             inf.Driver,
		Dialect:            inf.Dialect,
		Resolver:           inf.Resolver,
		Placeholder:        inf.Placeholder,
		FormatField:        inf.FormatField,
		Quote:              inf.Quote,
		QuoteIdentifier:    inf.QuoteIdentifier,
		Lookups:            inf.Lookups,
		ForUpdate:          inf.ForUpdate,
		SupportsWhereAlias: inf.SupportsWhereAlias,
		SupportsAsExpr:     inf.SupportsAsExpr,
		clones:             inf.clones,
		chain:              chain,
	}
}

func (inf *ExpressionInfo) CloneForModel(stateKey string, model attrs.Definer) *ExpressionInfo {
	if inf.clones == nil {
		inf.clones = make(map[string]*ExpressionInfo)
	}

	if stateKey != "" {
		existing, ok := inf.clones[stateKey]
		if ok {
			return existing
		}
	}

	newInf := inf.Resolver.ResolverInfoForModel(model)
	if stateKey != "" {
		inf.clones[stateKey] = newInf
	}

	return newInf
}

func (inf *ExpressionLookupInfo) FormatLogicalOpRHS(op LogicalOp, rhs string, values ...any) (string, []any) {
	if inf.LogicalOpRHS == nil {
		panic("ExpressionInfo.LogicalOpRHS is nil, cannot format logical operator")
	}
	if format, ok := inf.LogicalOpRHS[op]; ok {
		return format(rhs, values)
	}
	panic(fmt.Errorf("unknown logical operator %s: compiler does not support operator", op))
}

func (inf *ExpressionLookupInfo) FormatOpRHS(op string, fmtArgs ...any) string {
	if inf.OperatorsRHS == nil {
		panic("ExpressionInfo.Operators is nil, cannot format operator")
	}
	if format, ok := inf.OperatorsRHS[op]; ok {
		return fmt.Sprintf(format, fmtArgs...)
	}
	panic(fmt.Errorf("unknown operator %s: compiler does not support operator", op))
}

func (inf *ExpressionLookupInfo) PatternOpRHS(op string, fmtArgs ...any) string {
	if inf.PatternOpsRHS == nil {
		panic("ExpressionInfo.PatternOps is nil, cannot format pattern operator")
	}
	if format, ok := inf.PatternOpsRHS[op]; ok {
		return fmt.Sprintf(format, fmtArgs...)
	}
	panic(fmt.Errorf("unknown pattern operator %s: compiler does not support operator", op))
}

func (e *ExpressionLookupInfo) FormatLogicalOpRHSExpr(to builder.Builder, identifier string, resolvedEx ResolvedExpression) {
	var lhsExpr builder.BaseBuilder
	resolvedEx.SQL(&lhsExpr)
	to.AddVar(lhsExpr.Vars...)
	to.AddError(lhsExpr.Errors...)
	to.WriteString(e.FormatLookupCol(
		identifier, lhsExpr.String(),
	))
}

func (e *ExpressionLookupInfo) FormatLookupExpr(to builder.Builder, identifier string, resolvedEx ResolvedExpression) {
	var lhsExpr builder.BaseBuilder
	resolvedEx.SQL(&lhsExpr)
	to.AddVar(lhsExpr.Vars...)
	to.AddError(lhsExpr.Errors...)
	to.WriteString(e.FormatLookupCol(
		identifier, lhsExpr.String(),
	))
}

func (e *ExpressionLookupInfo) PatternOpRHSExpr(to builder.Builder, identifier string, resolvedEx ResolvedExpression) {
	var expr builder.BaseBuilder
	resolvedEx.SQL(&expr)
	to.AddVar(expr.Vars...)
	to.AddError(expr.Errors...)
	to.WriteString(e.PatternOpRHS(
		identifier, expr.String(),
	))
}

func (e *ExpressionLookupInfo) FormatOpRHSExpr(to builder.Builder, op string, resolvedEx ResolvedExpression) {
	var expr builder.BaseBuilder
	resolvedEx.SQL(&expr)
	to.AddVar(expr.Vars...)
	to.AddError(expr.Errors...)
	to.WriteString(e.FormatOpRHS(
		op, expr.String(),
	))
}

type LookupField interface {
	attrs.FieldDefinition
	AllowedTransforms() []string
	AllowedLookups() []string
}

type ResolvedField struct {
	FieldPath         string
	Field             string
	SQLText           string
	SQLArgs           []any
	AllowedTransforms []string
	AllowedLookups    []string
}

func newResolvedField(fieldPath, sqlText string, field attrs.FieldDefinition, args []any) *ResolvedField {
	var (
		transforms []string
		lookups    []string
	)
	if v, ok := field.(LookupField); ok {
		transforms = v.AllowedTransforms()
		lookups = v.AllowedLookups()
	}
	return &ResolvedField{
		FieldPath:         fieldPath,
		Field:             field.Name(),
		SQLText:           sqlText,
		SQLArgs:           args,
		AllowedTransforms: transforms,
		AllowedLookups:    lookups,
	}
}

func (inf *ExpressionInfo) ResolveExpressionField(fieldName string) (attrs.FieldDefinition, *ResolvedField) {
	// A field can never be lowercase, so if the first part is lowercase,
	// we assume it's an alias and the rest is the field name.
	var alias string
	var firstDot = strings.Index(fieldName, ".")
	if firstDot != -1 && strings.ToLower(fieldName[:firstDot]) == fieldName[:firstDot] {
		alias = fieldName[:firstDot]
		fieldName = fieldName[firstDot+1:]
	} else if len(inf.chain) > 0 {
		fieldName = strings.Join(append(inf.chain, fieldName), ".")
	}

	var _, field, col, err = inf.Resolver.Resolve(fieldName, inf)
	if err != nil {
		panic(fmt.Errorf("failed to resolve field %s: %w", fieldName, err))
	}

	if alias != "" {
		col.TableOrAlias = alias
	}

	//	var aliasGen = inf.Resolver.Alias()
	//	if col.TableOrAlias != "" && aliasGen.Prefix != "" {
	//		col.TableOrAlias = fmt.Sprintf(
	//			"%s_%s",
	//			aliasGen.Prefix,
	//			col.TableOrAlias,
	//		)
	//	}

	var aliasGen = inf.Resolver.Alias()
	var sql, args = inf.FormatField(aliasGen, col)
	return field, newResolvedField(fieldName, sql, field, args)
}
