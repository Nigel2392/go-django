package drivers

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/Nigel2392/go-django/src/core/attrs"
)

const DefaultPlaceholder = "?"

// LogicalOpFormatter formats the right-hand side of a logical operator expression
// (e.g. "=", "!=", ">", "&") for a given driver dialect.
type LogicalOpFormatter func(rhs string, value []any) (string, []any)

// Dialect defines driver-specific syntax, quoting, placeholder, lookup formatting,
// and capability rules. Each driver implements this interface directly so
// expression resolution and generic query compilation do not switch on driver names
// or shadow dialect methods on QueryCompiler.
type Dialect interface {
	// Quote returns the front and back identifier quote delimiters
	// (e.g. "`", "`" for SQLite/MySQL/Cypher; `"`, `"` for Postgres).
	Quote() (front string, back string)

	// QuoteIdentifier quotes an identifier (table, column, label, alias).
	QuoteIdentifier(s string) string

	// QuoteString formats a string literal for the driver.
	QuoteString(s string) string

	// Placeholder returns the parameter placeholder emitted during expression
	// resolution before Rebind runs (typically "?").
	Placeholder() string

	// ListDelimiters returns the open and close delimiters used for formatted
	// value lists (e.g. "(", ")" for SQL; "[", "]" for Cypher).
	ListDelimiters() (open string, close string)

	// Rebind converts generic "?" placeholders into driver-native placeholders
	// (e.g. "$1, $2" for Postgres or "$p1, $p2" for Cypher).
	Rebind(ctx context.Context, query string) string

	// PrepForLikeQuery escapes a value for LIKE/pattern lookups.
	PrepForLikeQuery(v any) string

	// FormatLookupCol wraps the LHS/RHS expression for a lookup
	// (e.g. LOWER(%s) in SQL or toLower(%s) in Cypher).
	FormatLookupCol(lookupName string, inner string) string

	// LogicalOpRHS maps logical operator strings ("=", "!=", ">", ...) to RHS formatters.
	LogicalOpRHS() map[string]LogicalOpFormatter

	// LookupOperatorsRHS maps lookup names ("iexact", "contains", ...) to RHS format strings.
	LookupOperatorsRHS() map[string]string

	// LookupPatternOperatorsRHS maps pattern lookup names when the RHS is an expression.
	LookupPatternOperatorsRHS() map[string]string

	// PrepareValue converts/normalizes a field value before binding.
	PrepareValue(field attrs.Field, value any) any

	// SupportsWhereAlias reports whether aliases may be referenced in WHERE clauses.
	SupportsWhereAlias() bool

	// SupportsUnionOrderByTableAlias reports whether UNION ORDER BY supports table aliases.
	SupportsUnionOrderByTableAlias() bool
}

var likeEscaper = strings.NewReplacer(
	`\`, `\\`,
	`%`, `\%`,
	`_`, `\_`,
)

// QuoteStringStandard quotes a string literal using ANSI SQL single-quote escaping (' -> '').
func QuoteStringStandard(s string) string {
	var escaped = strings.ReplaceAll(s, "'", "''")
	var sb strings.Builder
	sb.Grow(len(escaped) + 2)
	sb.WriteByte('\'')
	sb.WriteString(escaped)
	sb.WriteByte('\'')
	return sb.String()
}

// QuoteStringMySQL quotes a string literal for MySQL/MariaDB (\ -> \\, ' -> '').
func QuoteStringMySQL(s string) string {
	var escaped = strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", "''")
	var sb strings.Builder
	sb.Grow(len(escaped) + 2)
	sb.WriteByte('\'')
	sb.WriteString(escaped)
	sb.WriteByte('\'')
	return sb.String()
}

// QuoteIdentifierWith quotes s with front/back delimiters, doubling embedded back delimiters.
func QuoteIdentifierWith(front, back, s string) string {
	var escaped = strings.ReplaceAll(s, back, back+back)
	var sb strings.Builder
	sb.Grow(len(escaped) + len(front) + len(back))
	sb.WriteString(front)
	sb.WriteString(escaped)
	sb.WriteString(back)
	return sb.String()
}

// PrepForLikeQueryStandard escapes backslash, percent, and underscore characters for LIKE queries.
func PrepForLikeQueryStandard(v any) string {
	return likeEscaper.Replace(fmt.Sprint(v))
}

// FormatLookupColLower wraps case-insensitive lookups in LOWER(...).
func FormatLookupColLower(lookupName string, inner string) string {
	switch lookupName {
	case "iexact", "icontains", "istartswith", "iendswith":
		return fmt.Sprintf("LOWER(%s)", inner)
	default:
		return inner
	}
}

// EqualityOpFormat returns a LogicalOpFormatter for binary comparison operators.
func EqualityOpFormat(op string) LogicalOpFormatter {
	return func(rhs string, value []any) (string, []any) {
		if len(value) == 0 {
			return fmt.Sprintf("%s %s", op, rhs), []any{}
		}
		return fmt.Sprintf("%s %s", op, rhs), []any{value[0]}
	}
}

// MathOpFormat returns a LogicalOpFormatter for bitwise operators.
func MathOpFormat(op string) LogicalOpFormatter {
	return func(rhs string, value []any) (string, []any) {
		return fmt.Sprintf("%s %s = %s", op, rhs, rhs), []any{value[0], value[0]}
	}
}

var defaultLogicalOperators = map[string]LogicalOpFormatter{
	"=":  EqualityOpFormat("="),
	"!=": EqualityOpFormat("!="),
	">":  EqualityOpFormat(">"),
	"<":  EqualityOpFormat("<"),
	">=": EqualityOpFormat(">="),
	"<=": EqualityOpFormat("<="),
	"&":  MathOpFormat("&"),
	"|":  MathOpFormat("|"),
	"^":  MathOpFormat("^"),
	"<<": MathOpFormat("<<"),
	">>": MathOpFormat(">>"),
	"~":  MathOpFormat("~"),
}

// DefaultLogicalOperators returns a copy of the default SQL logical operator formatters.
func DefaultLogicalOperators() map[string]LogicalOpFormatter {
	return maps.Clone(defaultLogicalOperators)
}

var _ Dialect = (*SQLDialect)(nil)

// SQLDialect is a configurable implementation of [Dialect] so SQL drivers only
// specify the attributes where they diverge from ANSI SQL defaults rather than
// repeating every interface method.
type SQLDialect struct {
	QuoteFront                string
	QuoteBack                 string
	PlaceholderStr            string
	ListOpen                  string
	ListClose                 string
	WhereAlias                bool
	UnionOrderByTableAlias    bool
	QuoteStringFn             func(s string) string
	QuoteIdentifierFn         func(s string) string
	RebindFn                  func(ctx context.Context, query string) string
	PrepForLikeQueryFn        func(v any) string
	FormatLookupColFn         func(lookupName string, inner string) string
	LogicalOps                map[string]LogicalOpFormatter
	LookupOps                 map[string]string
	PatternOps                map[string]string
	PrepareValueFn            func(field attrs.Field, value any) any
}

func (d *SQLDialect) Quote() (front, back string) {
	if d != nil && d.QuoteFront != "" {
		front = d.QuoteFront
		back = d.QuoteBack
		if back == "" {
			back = front
		}
		return front, back
	}
	return "`", "`"
}

func (d *SQLDialect) QuoteIdentifier(s string) string {
	if d != nil && d.QuoteIdentifierFn != nil {
		return d.QuoteIdentifierFn(s)
	}
	front, back := d.Quote()
	return QuoteIdentifierWith(front, back, s)
}

func (d *SQLDialect) QuoteString(s string) string {
	if d != nil && d.QuoteStringFn != nil {
		return d.QuoteStringFn(s)
	}
	return QuoteStringStandard(s)
}

func (d *SQLDialect) Placeholder() string {
	if d != nil && d.PlaceholderStr != "" {
		return d.PlaceholderStr
	}
	return DefaultPlaceholder
}

func (d *SQLDialect) ListDelimiters() (open, close string) {
	if d != nil && d.ListOpen != "" && d.ListClose != "" {
		return d.ListOpen, d.ListClose
	}
	return "(", ")"
}

func (d *SQLDialect) Rebind(ctx context.Context, query string) string {
	if d != nil && d.RebindFn != nil {
		return d.RebindFn(ctx, query)
	}
	return query
}

func (d *SQLDialect) PrepForLikeQuery(v any) string {
	if d != nil && d.PrepForLikeQueryFn != nil {
		return d.PrepForLikeQueryFn(v)
	}
	return PrepForLikeQueryStandard(v)
}

func (d *SQLDialect) FormatLookupCol(lookupName string, inner string) string {
	if d != nil && d.FormatLookupColFn != nil {
		return d.FormatLookupColFn(lookupName, inner)
	}
	return FormatLookupColLower(lookupName, inner)
}

func (d *SQLDialect) LogicalOpRHS() map[string]LogicalOpFormatter {
	if d != nil && d.LogicalOps != nil {
		return d.LogicalOps
	}
	return defaultLogicalOperators
}

func (d *SQLDialect) LookupOperatorsRHS() map[string]string {
	if d != nil {
		return d.LookupOps
	}
	return nil
}

func (d *SQLDialect) LookupPatternOperatorsRHS() map[string]string {
	if d != nil {
		return d.PatternOps
	}
	return nil
}

func (d *SQLDialect) PrepareValue(field attrs.Field, value any) any {
	if d != nil && d.PrepareValueFn != nil {
		return d.PrepareValueFn(field, value)
	}
	return value
}

func (d *SQLDialect) SupportsWhereAlias() bool {
	if d != nil {
		return d.WhereAlias
	}
	return false
}

func (d *SQLDialect) SupportsUnionOrderByTableAlias() bool {
	if d != nil {
		return d.UnionOrderByTableAlias
	}
	return false
}
