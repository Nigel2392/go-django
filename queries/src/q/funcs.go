package q

import (
	"context"
	"database/sql/driver"
	_ "unsafe"

	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/utils/builder"
)

//go:linkname AddParentSubqueryContext github.com/Nigel2392/go-django/queries/src/expr.AddParentSubqueryContext
func AddParentSubqueryContext(ctx context.Context, inf *ExpressionInfo) context.Context

func And[T any](exprs ...T) *ExprGroup {
	return expr.And(exprs...)
}

//go:linkname As github.com/Nigel2392/go-django/queries/src/expr.As
func As(name string, expr Expression) NamedExpression

//go:linkname AVG github.com/Nigel2392/go-django/queries/src/expr.AVG
func AVG(expr ...any) LogicalNamedExpressionFunc

//go:linkname Case github.com/Nigel2392/go-django/queries/src/expr.Case
func Case(cases ...any) *CaseExpression

//go:linkname Cast github.com/Nigel2392/go-django/queries/src/expr.Cast
func Cast(typ CastType, col any, value ...any) NamedExpression

//go:linkname Chain github.com/Nigel2392/go-django/queries/src/expr.Chain
func Chain(expr ...any) NamedExpression

//go:linkname COALESCE github.com/Nigel2392/go-django/queries/src/expr.COALESCE
func COALESCE(expr ...any) LogicalNamedExpressionFunc

//go:linkname CONCAT github.com/Nigel2392/go-django/queries/src/expr.CONCAT
func CONCAT(expr ...any) LogicalNamedExpressionFunc

//go:linkname COUNT github.com/Nigel2392/go-django/queries/src/expr.COUNT
func COUNT(expr ...any) LogicalNamedExpressionFunc

//go:linkname DATE github.com/Nigel2392/go-django/queries/src/expr.DATE
func DATE(expr any) LogicalNamedExpressionFunc

//go:linkname DATE_FORMAT github.com/Nigel2392/go-django/queries/src/expr.DATE_FORMAT
func DATE_FORMAT(expr any, format string) LogicalNamedExpressionFunc

//go:linkname EXISTS github.com/Nigel2392/go-django/queries/src/expr.EXISTS
func EXISTS(expr any) LogicalNamedExpressionFunc

//go:linkname Expr github.com/Nigel2392/go-django/queries/src/expr.Expr
func Expr(field any, operation string, value ...any) *ExprNode

//go:linkname Express github.com/Nigel2392/go-django/queries/src/expr.Express
func Express(key interface{}, vals ...interface{}) []ClauseExpression

func ExpressionFromInterface[T Expression](exprValue interface{}, asValue bool) []T {
	return expr.ExpressionFromInterface[T](exprValue, asValue)
}

//go:linkname F github.com/Nigel2392/go-django/queries/src/expr.F
func F(statement any, value ...any) NamedExpression

//go:linkname Field github.com/Nigel2392/go-django/queries/src/expr.Field
func Field(fld string) NamedExpression

//go:linkname GetLookup github.com/Nigel2392/go-django/queries/src/expr.GetLookup
func GetLookup(inf *ExpressionInfo, lookupName string, lhs any, args []any) (func(sb builder.Builder), error)

//go:linkname IsSubqueryContext github.com/Nigel2392/go-django/queries/src/expr.IsSubqueryContext
func IsSubqueryContext(ctx context.Context) bool

//go:linkname LENGTH github.com/Nigel2392/go-django/queries/src/expr.LENGTH
func LENGTH(expr any) LogicalNamedExpressionFunc

//go:linkname LOCALTIMESTAMP github.com/Nigel2392/go-django/queries/src/expr.LOCALTIMESTAMP
func LOCALTIMESTAMP() LogicalNamedExpressionFunc

//go:linkname Logical github.com/Nigel2392/go-django/queries/src/expr.Logical
func Logical(expr ...any) LogicalExpression

//go:linkname LookupFunc github.com/Nigel2392/go-django/queries/src/expr.LookupFunc
func LookupFunc(inf *ExpressionInfo, lookup string, value []Expression, funcParams []any) (sql string, args []any, err error)

//go:linkname LOWER github.com/Nigel2392/go-django/queries/src/expr.LOWER
func LOWER(expr any) LogicalNamedExpressionFunc

//go:linkname MakeSubqueryContext github.com/Nigel2392/go-django/queries/src/expr.MakeSubqueryContext
func MakeSubqueryContext(ctx context.Context) context.Context

//go:linkname MAX github.com/Nigel2392/go-django/queries/src/expr.MAX
func MAX(expr ...any) LogicalNamedExpressionFunc

//go:linkname MIN github.com/Nigel2392/go-django/queries/src/expr.MIN
func MIN(expr ...any) LogicalNamedExpressionFunc

//go:linkname NOW github.com/Nigel2392/go-django/queries/src/expr.NOW
func NOW() LogicalNamedExpressionFunc

//go:linkname Op github.com/Nigel2392/go-django/queries/src/expr.Op
func Op(op any) (LogicalOp, bool)

func Or[T any](exprs ...T) *ExprGroup {
	return expr.Or(exprs...)
}

//go:linkname OuterRef github.com/Nigel2392/go-django/queries/src/expr.OuterRef
func OuterRef(fld string) NamedExpression

//go:linkname ParentFromSubqueryContext github.com/Nigel2392/go-django/queries/src/expr.ParentFromSubqueryContext
func ParentFromSubqueryContext(ctx context.Context) (*ExpressionInfo, bool)

//go:linkname ParseExprStatement github.com/Nigel2392/go-django/queries/src/expr.ParseExprStatement
func ParseExprStatement(statement string, value []any) *ExpressionStatement

//go:linkname Q github.com/Nigel2392/go-django/queries/src/expr.Q
func Q(fieldLookup LookupFilter, value ...any) *ExprNode

//go:linkname Raw github.com/Nigel2392/go-django/queries/src/expr.Raw
func Raw(statement string, value ...any) Expression

//go:linkname RegisterCastType github.com/Nigel2392/go-django/queries/src/expr.RegisterCastType
func RegisterCastType(castType CastType, entry CastFuncEntry, drivers ...driver.Driver)

//go:linkname RegisterFunc github.com/Nigel2392/go-django/queries/src/expr.RegisterFunc
func RegisterFunc(funcName string, fn func(d driver.Driver, value []Expression, funcParams []any) (sql string, args []any, err error), drivers ...driver.Driver)

//go:linkname RegisterLookup github.com/Nigel2392/go-django/queries/src/expr.RegisterLookup
func RegisterLookup(Lookup Lookup)

//go:linkname RegisterTransforms github.com/Nigel2392/go-django/queries/src/expr.RegisterTransforms
func RegisterTransforms(transforms ...LookupTransform)

//go:linkname StatementParserArg github.com/Nigel2392/go-django/queries/src/expr.StatementParserArg
func StatementParserArg(which string, data any) any

//go:linkname SUBSTR github.com/Nigel2392/go-django/queries/src/expr.SUBSTR
func SUBSTR(expr any, start, length any) LogicalNamedExpressionFunc

//go:linkname SUM github.com/Nigel2392/go-django/queries/src/expr.SUM
func SUM(expr ...any) LogicalNamedExpressionFunc

//go:linkname UPPER github.com/Nigel2392/go-django/queries/src/expr.UPPER
func UPPER(expr any) LogicalNamedExpressionFunc

//go:linkname UTCNOW github.com/Nigel2392/go-django/queries/src/expr.UTCNOW
func UTCNOW() LogicalNamedExpressionFunc

//go:linkname V github.com/Nigel2392/go-django/queries/src/expr.V
func V(v any, unsafe ...bool) Expression

//go:linkname Value github.com/Nigel2392/go-django/queries/src/expr.Value
func Value(v any, unsafe ...bool) Expression

//go:linkname Values github.com/Nigel2392/go-django/queries/src/expr.Values
func Values(vs ...any) Expression

//go:linkname When github.com/Nigel2392/go-django/queries/src/expr.When
func When(keyOrExpr interface{}, vals ...any) WhenExpression
