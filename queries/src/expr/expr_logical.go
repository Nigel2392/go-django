package expr

import (
	"database/sql/driver"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"

	"github.com/Nigel2392/go-django/src/core/deconstruct"
	"github.com/Nigel2392/go-django/src/utils/builder"
)

func init() {
	deconstruct.Constructors.Register("queries.expr.ExprNode", func(args []jsontext.Value, kwargs deconstruct.Kwargs, opts ...json.Options) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("expected at least 2 args for ExprNode, got %d", len(args))
		}
		var node = ExprNode{
			not: kwargs.Get[bool]("not"),
		}
		if err := json.Unmarshal(args[0], &node.field, opts...); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(args[1], &node.lookup, opts...); err != nil {
			return nil, err
		}
		if len(args) > 2 {
			node.args = make([]any, len(args)-2)
			for i, arg := range args[2:] {
				v, err := unmarshalAnyArg(arg, opts...)
				if err != nil {
					return nil, err
				}
				node.args[i] = v
			}
		}
		return &node, nil
	})
	deconstruct.Constructors.Register("queries.expr.ExprGroup", func(args []jsontext.Value, kwargs deconstruct.Kwargs, opts ...json.Options) (any, error) {
		var children = make([]Expression, len(args))
		for i, arg := range args {
			if err := json.Unmarshal(arg, &children[i], opts...); err != nil {
				return nil, err
			}
		}
		return &ExprGroup{
			children: children,
			op:       ExprOp(kwargs.Get[string]("op")),
			not:      kwargs.Get[bool]("not"),
			wrap:     kwargs.Get[bool]("wrap"),
		}, nil
	})
	deconstruct.Constructors.Register("queries.expr.Logical", func(args []jsontext.Value, kwargs deconstruct.Kwargs, opts ...json.Options) (any, error) {
		if len(args) == 0 {
			return nil, fmt.Errorf("expected at least 1 arg for Logical, got 0")
		}
		var inner = make([]Expression, len(args))
		for i, arg := range args {
			if err := json.Unmarshal(arg, &inner[i], opts...); err != nil {
				return nil, err
			}
		}
		return &logicalChainExpr{
			fieldName: kwargs.Get[string]("field"),
			inner:     inner,
		}, nil
	})
}

var (
	_ deconstruct.Deconstructible = (*ExprNode)(nil)
	_ deconstruct.Deconstructible = (*ExprGroup)(nil)
	_ deconstruct.Deconstructible = (*logicalChainExpr)(nil)
)

func Q(fieldLookup LookupFilter, value ...any) *ExprNode {
	var (
		split  = strings.SplitN(fieldLookup, "__", 2)
		lookup = DEFAULT_LOOKUP
		field  string
	)

	if len(split) > 1 {
		field = split[0]
		lookup = split[1]
	} else {
		field = fieldLookup
	}

	return Expr(field, lookup, value...)
}

func And[T any](exprs ...T) *ExprGroup {
	var e = expressionFromInterface[Expression](exprs, false)
	return &ExprGroup{children: e, op: OpAnd, wrap: true}
}

func Or[T any](exprs ...T) *ExprGroup {
	var e = expressionFromInterface[Expression](exprs, false)
	return &ExprGroup{children: e, op: OpOr, wrap: true}
}

type ExprNode struct {
	sql    func(sb builder.Builder)
	args   []any
	not    bool
	field  NamedExpression
	lookup string
	used   bool
}

func (e *ExprNode) Deconstruct() (string, []any, map[string]any) {
	var fieldArg any
	if e.field != nil {
		fieldArg = e.field
	}
	var args = make([]any, 2+len(e.args))
	args[0] = fieldArg
	args[1] = e.lookup
	copy(args[2:], e.args)
	var kwargs map[string]any
	if e.not {
		kwargs = map[string]any{"not": true}
	}
	return "queries.expr.ExprNode", args, kwargs
}

func Expr(field any, operation string, value ...any) *ExprNode {
	var exprs = expressionFromInterface[NamedExpression](field, false)
	if len(exprs) == 0 {
		panic(fmt.Errorf("field must be a string or an expression, got %T", field))
	}
	if len(exprs) > 1 {
		panic(fmt.Errorf("field must be a single string or expression, got %d expressions", len(exprs)))
	}
	return &ExprNode{
		args:   value,
		field:  exprs[0],
		lookup: operation,
	}
}

func (e *ExprNode) LookupExpression(lookupName string, driver driver.Driver) (Lookup, bool) {
	if m, ok := e.field.(LookupExpressionMapper); ok {
		return m.LookupExpression(lookupName, driver)
	}
	return nil, false
}

func (e *ExprNode) Resolve(inf *ExpressionInfo) Expression {
	if e.used {
		return e
	}

	var nE = e.Clone().(*ExprNode)
	nE.used = true

	var err error
	nE.field = nE.field.Resolve(inf).(NamedExpression)
	nE.sql, err = GetLookup(
		inf, nE.lookup, nE.field, nE.args,
	)
	if err != nil {
		panic(err)
	}

	return nE
}

func (e *ExprNode) SQL(sb builder.Builder) {
	if e.not {
		sb.WriteString("NOT (")
	}

	e.sql(sb)

	if e.not {
		sb.WriteString(")")
	}

}

func (e *ExprNode) Unwrap() []Expression {
	return []Expression{e.field}
}

func (e *ExprNode) Not(not bool) ClauseExpression {
	e.not = not
	return e
}

func (e *ExprNode) IsNot() bool {
	return e.not
}

func (e *ExprNode) And(exprs ...Expression) ClauseExpression {
	if e.field == nil && e.lookup == "" && e.sql == nil {
		// if this is an empty ExprNode, just return an ExprGroup with the expressions
		return &ExprGroup{children: exprs, op: OpAnd, wrap: true}
	}
	return &ExprGroup{children: append([]Expression{e}, exprs...), op: OpAnd, wrap: true}
}

func (e *ExprNode) Or(exprs ...Expression) ClauseExpression {
	if e.field == nil && e.lookup == "" && e.sql == nil {
		// if this is an empty ExprNode, just return an ExprGroup with the expressions
		return &ExprGroup{children: exprs, op: OpOr, wrap: true}
	}
	return &ExprGroup{children: append([]Expression{e}, exprs...), op: OpOr, wrap: true}
}

func (e *ExprNode) Clone() Expression {
	return &ExprNode{
		sql:    e.sql,
		args:   e.args,
		not:    e.not,
		field:  e.field.Clone().(NamedExpression),
		lookup: e.lookup,
		used:   e.used,
	}
}

// ExprGroup
type ExprGroup struct {
	children []Expression
	op       ExprOp
	not      bool
	wrap     bool
}

func (g *ExprGroup) Deconstruct() (string, []any, map[string]any) {
	var args = make([]any, len(g.children))
	for i, c := range g.children {
		args[i] = c
	}
	var kwargs map[string]any
	if g.op != "" || g.not || g.wrap {
		kwargs = make(map[string]any, 3)
		if g.op != "" {
			kwargs["op"] = string(g.op)
		}
		if g.not {
			kwargs["not"] = true
		}
		if g.wrap {
			kwargs["wrap"] = true
		}
	}
	return "queries.expr.ExprGroup", args, kwargs
}

func (g *ExprGroup) SQL(sb builder.Builder) {
	if g.not {
		sb.WriteString("NOT ")
	}
	if g.wrap {
		sb.WriteString("(")
	}
	for i, child := range g.children {
		if i > 0 {
			if g.op != "" {
				sb.WriteString(" ")
				sb.WriteString(string(g.op))
				sb.WriteString(" ")
			}
		}

		child.SQL(sb)
	}
	if g.wrap {
		sb.WriteString(")")
	}
}

func (g *ExprGroup) Not(not bool) ClauseExpression {
	g.not = not
	return g
}

func (g *ExprGroup) IsNot() bool {
	return g.not
}

func (g *ExprGroup) Operator() ExprOp {
	return g.op
}

func (g *ExprGroup) And(exprs ...Expression) ClauseExpression {
	if len(g.children) == 0 {
		return &ExprGroup{children: exprs, op: OpAnd, wrap: true}
	}
	return &ExprGroup{children: append([]Expression{g}, exprs...), op: OpAnd, wrap: true}
}

func (g *ExprGroup) Or(exprs ...Expression) ClauseExpression {
	if len(g.children) == 0 {
		return &ExprGroup{children: exprs, op: OpOr, wrap: true}
	}
	return &ExprGroup{children: append([]Expression{g}, exprs...), op: OpOr, wrap: true}
}

func (g *ExprGroup) Unwrap() []Expression {
	return g.children
}

func (g *ExprGroup) Clone() Expression {
	clone := make([]Expression, len(g.children))
	for i, c := range g.children {
		clone[i] = c.Clone()
	}
	return &ExprGroup{
		children: clone,
		op:       g.op,
		not:      g.not,
		wrap:     g.wrap,
	}
}

func (g *ExprGroup) Resolve(inf *ExpressionInfo) Expression {
	var gClone = g.Clone().(*ExprGroup)
	for i, e := range gClone.children {
		gClone.children[i] = e.Resolve(inf)
	}
	return gClone
}

type logicalChainExpr struct {
	fieldName string
	field     *ResolvedField
	used      bool
	forUpdate bool
	inner     []Expression
}

func (l *logicalChainExpr) Deconstruct() (string, []any, map[string]any) {
	var args = make([]any, len(l.inner))
	for i, inner := range l.inner {
		args[i] = inner
	}
	var kwargs map[string]any
	if l.fieldName != "" {
		kwargs = map[string]any{"field": l.fieldName}
	}
	return "queries.expr.Logical", args, kwargs
}

func newChainExpr(expr NamedExpression) *logicalChainExpr {
	if expr == nil {
		panic(fmt.Errorf("cannot create logicalChainExpr with nil expression"))
	}

	return &logicalChainExpr{
		fieldName: expr.FieldName(),
		field:     nil,
		used:      false,
		forUpdate: false,
		inner:     []Expression{expr},
	}
}

func Logical(expr ...any) LogicalExpression {
	if len(expr) == 0 {
		panic(fmt.Errorf("logicalChainExpr requires at least one inner expression"))
	}

	var fieldName string
	var inner = make([]Expression, 0, len(expr))
	for i, e := range expr {

		if exprBuilder, ok := e.(ExpressionBuilder); ok {
			e = exprBuilder.BuildExpression()
		}

		if n, ok := e.(NamedExpression); ok && i == 0 {
			fieldName = n.FieldName()
		}

		inner = append(
			inner,
			expressionFromInterface[Expression](e, false)...,
		)
	}

	return &logicalChainExpr{
		fieldName: fieldName,
		used:      false,
		forUpdate: false,
		inner:     inner,
	}
}

func (l *logicalChainExpr) FieldName() string {
	if len(l.inner) == 0 {
		return ""
	}
	if l.fieldName != "" {
		return l.fieldName
	}
	if l.field != nil && l.field.Field != "" {
		return l.field.Field
	}
	for _, expr := range l.inner {
		if namer, ok := expr.(NamedExpression); ok {
			var name = namer.FieldName()
			if name != "" {
				return name
			}
		}
	}
	return ""
}

func (e *logicalChainExpr) LookupExpression(lookupName string, driver driver.Driver) (Lookup, bool) {
	if e.fieldName == "" || e.field == nil {
		return nil, false
	}

	var fieldName = e.fieldName
	if fieldName == "" {
		fieldName = e.field.FieldPath
	}

	for _, expr := range e.inner {
		named, ok := expr.(NamedExpression)
		if !ok {
			continue
		}

		namedExprName := named.FieldName()
		if namedExprName == "" || namedExprName != fieldName {
			continue
		}

		if m, ok := expr.(LookupExpressionMapper); ok {
			return m.LookupExpression(lookupName, driver)
		}
	}

	return nil, false
}

func (l *logicalChainExpr) SQL(sb builder.Builder) {
	if len(l.inner) == 0 {
		sb.AddError(fmt.Errorf("SQL logicalChainExpr has no inner expressions"))
		return
	}
	//if l.field != nil {
	//	if l.field.SQLText != "" {
	//		sb.WriteString(l.field.SQLText)
	//	}
	//	if l.forUpdate && l.field.SQLText != "" {
	//		sb.WriteString(" = ")
	//	}
	//	args = append(args, l.field.SQLArgs...)
	//}
	for _, inner := range l.inner {
		inner.SQL(sb)
	}
}

func (l *logicalChainExpr) Clone() Expression {
	var inner = slices.Clone(l.inner)
	for i := range inner {
		inner[i] = inner[i].Clone()
	}
	return &logicalChainExpr{
		fieldName: l.fieldName,
		field:     l.field,
		used:      l.used,
		forUpdate: l.forUpdate,
		inner:     inner,
	}
}

func (l *logicalChainExpr) Resolve(inf *ExpressionInfo) Expression {
	if l.used {
		return l
	}
	var nE = l.Clone().(*logicalChainExpr)
	nE.used = true
	nE.forUpdate = inf.ForUpdate

	if nE.fieldName != "" {
		_, nE.field = inf.ResolveExpressionField(nE.fieldName)
	}

	if len(nE.inner) > 0 {
		for i, inner := range nE.inner {
			nE.inner[i] = inner.Resolve(inf)
		}
	}

	return nE
}

func (l *logicalChainExpr) Scope(op LogicalOp, expr Expression) LogicalExpression {
	return &logicalChainExpr{
		fieldName: l.fieldName,
		used:      l.used,
		forUpdate: l.forUpdate,
		inner: append(slices.Clone(l.inner), op, &ExprGroup{
			children: []Expression{expr},
			op:       "",
		}),
	}
}

func (l *logicalChainExpr) chain(op LogicalOp, key interface{}, vals ...interface{}) LogicalExpression {
	var (
		copyExprs = slices.Clone(l.inner)
	)
	copyExprs = append(copyExprs, op)

	if key != nil {
		copyExprs = append(
			copyExprs,
			expressionFromInterface[Expression](key, false)...,
		)
	}

	for _, val := range vals {
		copyExprs = append(
			copyExprs,
			expressionFromInterface[Expression](val, false)...,
		)
	}

	return &logicalChainExpr{
		fieldName: l.fieldName,
		used:      l.used,
		forUpdate: l.forUpdate,
		inner:     copyExprs,
	}
}

func (l *logicalChainExpr) EQ(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(EQ, key, vals...)
}
func (l *logicalChainExpr) NE(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(NE, key, vals...)
}
func (l *logicalChainExpr) GT(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(GT, key, vals...)
}
func (l *logicalChainExpr) LT(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(LT, key, vals...)
}
func (l *logicalChainExpr) GTE(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(GTE, key, vals...)
}
func (l *logicalChainExpr) LTE(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(LTE, key, vals...)
}
func (l *logicalChainExpr) ADD(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(ADD, key, vals...)
}
func (l *logicalChainExpr) SUB(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(SUB, key, vals...)
}
func (l *logicalChainExpr) MUL(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(MUL, key, vals...)
}
func (l *logicalChainExpr) DIV(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(DIV, key, vals...)
}
func (l *logicalChainExpr) MOD(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(MOD, key, vals...)
}
func (l *logicalChainExpr) BITAND(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(BITAND, key, vals...)
}
func (l *logicalChainExpr) BITOR(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(BITOR, key, vals...)
}
func (l *logicalChainExpr) BITXOR(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(BITXOR, key, vals...)
}
func (l *logicalChainExpr) BITLSH(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(BITLSH, key, vals...)
}
func (l *logicalChainExpr) BITRSH(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(BITRSH, key, vals...)
}
func (l *logicalChainExpr) BITNOT(key interface{}, vals ...interface{}) LogicalExpression {
	return l.chain(BITNOT, key, vals...)
}
