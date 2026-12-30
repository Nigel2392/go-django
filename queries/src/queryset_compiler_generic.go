package queries

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"iter"
	"reflect"
	"strings"
	"time"
	"unsafe"

	"github.com/Nigel2392/go-django/queries/src/alias"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/logger"
	"github.com/Nigel2392/go-django/src/utils/builder"
	"github.com/Nigel2392/go-django/src/utils/djangoapps"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jmoiron/sqlx"
)

var (
	_ QueryCompiler = (*genericQueryBuilder)(nil)
	_ QueryCompiler = (*postgresQueryBuilder)(nil)
	_ QueryCompiler = (*mariaDBQueryBuilder)(nil)
	_ QueryCompiler = (*mariaDBQueryBuilder)(nil)

	_ RebindCompiler = (*genericQueryBuilder)(nil)
	_ RebindCompiler = (*postgresQueryBuilder)(nil)
	_ RebindCompiler = (*mariaDBQueryBuilder)(nil)
	_ RebindCompiler = (*mariaDBQueryBuilder)(nil)
)

func init() {
	RegisterCompiler(&drivers.DriverSQLite{}, NewGenericQueryBuilder)
	RegisterCompiler(&drivers.DriverPostgres{}, NewPostgresQueryBuilder)
	RegisterCompiler(&drivers.DriverMariaDB{}, NewMariaDBQueryBuilder)
	RegisterCompiler(&drivers.DriverMySQL{}, NewMySQLQueryBuilder)
}

type CompilerInformation struct {
	DatabaseName string // The name of the database connection
	DB           drivers.Database
	DBX          func(string) string
	SqlxDriver   string
}

func SqlxDriverName(db drivers.DB) string {
	var driver = reflect.TypeOf(db.Driver())
	if driver == nil {
		return ""
	}
	if data, ok := drivers.Retrieve(driver); ok {
		return data.Name
	}
	return ""
}

func GetCompilerInformation(dbKey string) (*CompilerInformation, error) {
	var db, ok = djangoapps.CONFIG.GetOK[drivers.Database](dbKey)
	if !ok {
		return nil, errors.NoDatabase.WithCause(fmt.Errorf(
			"no database connection found for key %q", dbKey,
		))
	}

	var sqlxDriver = SqlxDriverName(db)
	if sqlxDriver == "" {
		return nil, errors.UnknownDriver.WithCause(fmt.Errorf(
			"unknown driver for database connection %q", dbKey,
		))
	}

	var queryInfo = &CompilerInformation{
		DatabaseName: dbKey,
		DB:           db,
		DBX: func(s string) string {
			return sqlx.Rebind(sqlx.BindType(sqlxDriver), s)
		},
		SqlxDriver: sqlxDriver,
	}

	return queryInfo, nil
}

type ExpressionInfoInit struct {
	Compiler              QueryCompiler
	Resolver              expr.FieldResolver
	Updating              bool
	SupportsWhereAliasses bool
}

func NewExpressionInfo(i ExpressionInfoInit) *expr.ExpressionInfo {
	var exprInfo = &expr.ExpressionInfo{
		Driver:          i.Compiler.Driver(),
		Quote:           i.Compiler.QuoteString,
		QuoteIdentifier: i.Compiler.QuoteIdentifier,
		FormatField:     i.Compiler.FormatColumn,
		Resolver:        i.Resolver,
		Placeholder:     generic_PLACEHOLDER,
		Lookups: expr.ExpressionLookupInfo{
			PrepForLikeQuery: i.Compiler.PrepForLikeQuery,
			FormatLookupCol:  i.Compiler.FormatLookupCol,
			LogicalOpRHS:     i.Compiler.LogicalOpRHS(),
			OperatorsRHS:     i.Compiler.LookupOperatorsRHS(),
			PatternOpsRHS:    i.Compiler.LookupPatternOperatorsRHS(),
		},
		ForUpdate:          i.Updating,
		SupportsWhereAlias: i.SupportsWhereAliasses,
		SupportsAsExpr:     true,
	}
	return exprInfo
}

func newExpressionInfo(g *genericQueryBuilder, qs expr.FieldResolver, updating bool) *expr.ExpressionInfo {
	var dbName = SqlxDriverName(g.queryInfo.DB)
	var supportsWhereAlias bool
	switch dbName {
	case "mysql", "mariadb":
		supportsWhereAlias = false // MySQL does not support WHERE alias
	case "sqlite3":
		supportsWhereAlias = true
	case "postgres", "pgx":
		supportsWhereAlias = false // Postgres does not support WHERE alias
	default:
		panic(fmt.Errorf("unknown database driver: %s", dbName))
	}

	return NewExpressionInfo(ExpressionInfoInit{
		Compiler:              g.This(),
		Resolver:              qs,
		Updating:              updating,
		SupportsWhereAliasses: supportsWhereAlias,
	})
}

const generic_PLACEHOLDER = "?"

type genericQueryBuilder struct {
	transaction drivers.Transaction
	queryInfo   *CompilerInformation
	support     drivers.SupportsReturningType
	quote       string
	driver      driver.Driver
	self        QueryCompiler // for embedding purposes to link back to the top-most compiler
}

func NewGenericQueryBuilder(db string) QueryCompiler {
	return NewGenericFromQueryCompiler(db, nil)
}

func NewGenericFromQueryCompiler(db string, from QueryCompiler) QueryCompiler {
	var q, err = GetCompilerInformation(db)
	if err != nil {
		panic(err)
	}

	var quote = "`"
	switch SqlxDriverName(q.DB) {
	case "mysql", "mariadb":
		quote = "`"
	case "postgres", "pgx":
		quote = "\""
	case "sqlite3":
		quote = "`"
	}

	return &genericQueryBuilder{
		quote:     quote,
		support:   drivers.SupportsReturning(q.DB),
		driver:    q.DB.Driver(),
		queryInfo: q,
		self:      from,
	}
}

func (g *genericQueryBuilder) This() QueryCompiler {
	if g.self == nil {
		return g
	}
	return g.self
}

func (g *genericQueryBuilder) Driver() driver.Driver {
	return g.driver
}

func (g *genericQueryBuilder) SupportsUnionOrderByTableAlias() bool {
	return true
}

func (g *genericQueryBuilder) Rebind(ctx context.Context, s string) string {
	if !expr.IsSubqueryContext(ctx) {
		return g.queryInfo.DBX(s)
	}
	return s
}

func (g *genericQueryBuilder) withQueryLogAttrs(ctx context.Context, action string, internals *QuerySetInternals) context.Context {
	attrs := make([]any, 0, 8)
	if action != "" {
		attrs = append(attrs, "action", action)
	}
	if g.queryInfo != nil && g.queryInfo.DatabaseName != "" {
		attrs = append(attrs, "db", g.queryInfo.DatabaseName)
	}
	if internals != nil {
		if internals.Model.Table != "" {
			attrs = append(attrs, "table", internals.Model.Table)
		}
		if len(internals.Joins) > 0 {
			attrs = append(attrs, "joins", len(internals.Joins))
		}
		if internals.Limit > 0 {
			attrs = append(attrs, "limit", internals.Limit)
		}
		if internals.Offset > 0 {
			attrs = append(attrs, "offset", internals.Offset)
		}
		if internals.ForUpdate {
			attrs = append(attrs, "for_update", true)
		}
		if internals.Distinct {
			attrs = append(attrs, "distinct", true)
		}
	}
	if len(attrs) == 0 {
		return ctx
	}
	return logger.ContextWithAttrs(ctx, attrs...)
}

func (g *genericQueryBuilder) DatabaseName() string {
	return g.queryInfo.DatabaseName
}

func (g *genericQueryBuilder) DB() drivers.DB {
	if g.InTransaction() {
		return g.transaction
	}
	return g.queryInfo.DB
}

func (g *genericQueryBuilder) Quote() (string, string) {
	return g.quote, g.quote
}

func (g *genericQueryBuilder) Placeholder() string {
	return generic_PLACEHOLDER
}

var likeEscaper = strings.NewReplacer(
	`\`, `\\`,
	`%`, `\%`,
	`_`, `\_`,
)

func (g *genericQueryBuilder) QuoteString(s string) string {
	var escaped string
	switch SqlxDriverName(g.queryInfo.DB) {
	case "mysql", "mariadb":
		escaped = strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", "''")
	case "sqlite3", "postgres", "pgx":
		escaped = strings.ReplaceAll(s, "'", "''")
	default:
		return ""
	}
	var sb strings.Builder
	sb.Grow(len(escaped) + 2)
	sb.WriteByte('\'')
	sb.WriteString(escaped)
	sb.WriteByte('\'')
	return sb.String()
}

func (g *genericQueryBuilder) QuoteIdentifier(s string) string {
	var front, back = g.Quote()
	var escaped = strings.ReplaceAll(s, back, back+back)
	var sb strings.Builder
	sb.Grow(len(escaped) + len(front) + len(back))
	sb.WriteString(front)
	sb.WriteString(escaped)
	sb.WriteString(back)
	return sb.String()
}

func (g *genericQueryBuilder) PrepForLikeQuery(v any) string {
	// For LIKE queries, escape backslash first, then percent and underscore wildcards.
	switch SqlxDriverName(g.queryInfo.DB) {
	case "mysql", "mariadb", "postgres", "pgx", "sqlite3":
		return likeEscaper.Replace(fmt.Sprint(v))
	default:
		panic(fmt.Errorf("unknown database driver: %s", SqlxDriverName(g.queryInfo.DB)))
	}
}

func (g *genericQueryBuilder) PrepareValue(field attrs.Field, value any) any {
	return value
}

func (g *genericQueryBuilder) FormatLookupCol(lookupName string, inner string) string {
	switch lookupName {
	case "iexact", "icontains", "istartswith", "iendswith":
		switch SqlxDriverName(g.queryInfo.DB) {
		case "mysql", "mariadb":
			return fmt.Sprintf("LOWER(%s)", inner)
		case "postgres", "pgx":
			return fmt.Sprintf("LOWER(%s)", inner)
		case "sqlite3":
			return fmt.Sprintf("LOWER(%s)", inner)
		default:
			panic(fmt.Errorf("unknown database driver: %s", SqlxDriverName(g.queryInfo.DB)))
		}
	default:
		return inner
	}
}

func equalityFormat(op expr.LogicalOp) func(string, []any) (string, []any) {
	return func(rhs string, value []any) (string, []any) {
		if len(value) == 0 {
			return fmt.Sprintf("%s %s", op, rhs), []any{}
		}
		return fmt.Sprintf("%s %s", op, rhs), []any{value[0]}
	}
}

func mathOpFormat(op expr.LogicalOp) func(string, []any) (string, []any) {
	return func(rhs string, value []any) (string, []any) {
		return fmt.Sprintf("%s %s = %s", op, rhs, rhs), []any{value[0], value[0]}
	}
}

var defaultCompilerLogicalOperators = map[expr.LogicalOp]func(rhs string, value []any) (string, []any){
	expr.EQ:  equalityFormat(expr.EQ),  // = %s
	expr.NE:  equalityFormat(expr.NE),  // != %s
	expr.GT:  equalityFormat(expr.GT),  // > %s
	expr.LT:  equalityFormat(expr.LT),  // < %s
	expr.GTE: equalityFormat(expr.GTE), // >= %s
	expr.LTE: equalityFormat(expr.LTE), // <= %s
	//expr.ADD:    mathOpFormat(expr.ADD),    // + %s = %s
	//expr.SUB:    mathOpFormat(expr.SUB),    // - %s = %s
	//expr.MUL:    mathOpFormat(expr.MUL),    // * %s = %s
	//expr.DIV:    mathOpFormat(expr.DIV),    // / %s = %s
	//expr.MOD:    mathOpFormat(expr.MOD),    // % %s = %s
	expr.BITAND: mathOpFormat(expr.BITAND), // & %s = %s
	expr.BITOR:  mathOpFormat(expr.BITOR),  // | %s = %s
	expr.BITXOR: mathOpFormat(expr.BITXOR), // ^ %s = %s
	expr.BITLSH: mathOpFormat(expr.BITLSH), // << %s = %s
	expr.BITRSH: mathOpFormat(expr.BITRSH), // >> %s = %s
	expr.BITNOT: mathOpFormat(expr.BITNOT), // ~ %s = %s
}

func (g *genericQueryBuilder) LogicalOpRHS() map[expr.LogicalOp]func(rhs string, value []any) (string, []any) {
	return defaultCompilerLogicalOperators
}

var (
	_lookups_ops_mysql = map[string]string{
		"iexact":      "= %s",
		"contains":    "LIKE %s",
		"icontains":   "LIKE %s",
		"startswith":  "LIKE %s",
		"endswith":    "LIKE %s",
		"istartswith": "LIKE %s",
		"iendswith":   "LIKE %s",
	}
	_lookups_ops_postgres = map[string]string{
		"iexact":      "= %s",
		"contains":    "LIKE %s",
		"icontains":   "LIKE %s",
		"regex":       "~ %s",
		"startswith":  "LIKE %s",
		"endswith":    "LIKE %s",
		"istartswith": "LIKE %s",
		"iendswith":   "LIKE %s",
	}
	_lookups_ops_sqlite3 = map[string]string{
		"iexact":      "= %s",
		"contains":    "LIKE %s ESCAPE '\\'",
		"icontains":   "LIKE %s ESCAPE '\\'",
		"regex":       "REGEXP %s",
		"iregex":      "REGEXP '(?i)' || %s",
		"startswith":  "LIKE %s ESCAPE '\\'",
		"endswith":    "LIKE %s ESCAPE '\\'",
		"istartswith": "LIKE %s ESCAPE '\\'",
		"iendswith":   "LIKE %s ESCAPE '\\'",
	}
	_lookups_patterns_mysql = map[string]string{
		"contains":    "LIKE CONCAT('%%', %s, '%%')",
		"icontains":   "LIKE LOWER(CONCAT('%%', %s, '%%'))",
		"startswith":  "LIKE CONCAT(%s, '%%')",
		"istartswith": "LIKE LOWER(CONCAT(%s, '%%'))",
		"endswith":    "LIKE CONCAT('%%', %s)",
		"iendswith":   "LIKE LOWER(CONCAT('%%', %s))",
	}
	_lookups_patterns_postgres = map[string]string{
		"contains":    "LIKE '%%' || %s || '%%'",
		"icontains":   "LIKE '%%' || LOWER(%s) || '%%'",
		"startswith":  "LIKE %s || '%%'",
		"istartswith": "LIKE LOWER(%s) || '%%'",
		"endswith":    "LIKE '%%' || %s",
		"iendswith":   "LIKE '%%' || LOWER(%s)",
	}
	_lookups_patterns_sqlite3 = map[string]string{
		"contains":    "LIKE '%%' || %s || '%%' ESCAPE '\\'",
		"icontains":   "LIKE '%%' || LOWER(%s) || '%%' ESCAPE '\\'",
		"startswith":  "LIKE %s || '%%' ESCAPE '\\'",
		"istartswith": "LIKE LOWER(%s) || '%%' ESCAPE '\\'",
		"endswith":    "LIKE '%%' || %s ESCAPE '\\'",
		"iendswith":   "LIKE '%%' || LOWER(%s) ESCAPE '\\'",
	}
)

func (g *genericQueryBuilder) LookupOperatorsRHS() map[string]string {
	switch SqlxDriverName(g.queryInfo.DB) {
	case "mysql", "mariadb":
		return _lookups_ops_mysql
	case "postgres", "pgx":
		return _lookups_ops_postgres
	case "sqlite3":
		return _lookups_ops_sqlite3
	}
	panic(fmt.Errorf("unknown database driver: %s", SqlxDriverName(g.queryInfo.DB)))
}

func (g *genericQueryBuilder) LookupPatternOperatorsRHS() map[string]string {
	switch SqlxDriverName(g.queryInfo.DB) {
	case "mysql", "mariadb":
		return _lookups_patterns_mysql
	case "postgres", "pgx":
		return _lookups_patterns_postgres
	case "sqlite3":
		return _lookups_patterns_sqlite3
	}
	panic(fmt.Errorf("unknown database driver: %s", SqlxDriverName(g.queryInfo.DB)))
}

func (g *genericQueryBuilder) ExpressionInfo(resolver expr.FieldResolver) *expr.ExpressionInfo {
	return newExpressionInfo(g, resolver, false)
}

func (g *genericQueryBuilder) FormatColumn(aliasGen *alias.Generator, col *expr.TableColumn) (string, []any) {
	var (
		sb   = new(strings.Builder)
		args = make([]any, 0, 1)
	)

	var err = col.Validate()
	if err != nil {
		panic(fmt.Errorf("cannot format column: %w", err))
	}

	if col.TableOrAlias != "" {
		sb.WriteString(g.quote)

		if aliasGen.Prefix != "" {
			sb.WriteString(aliasGen.Prefix)
			sb.WriteString("_")
		}

		sb.WriteString(col.TableOrAlias)
		sb.WriteString(g.quote)
		sb.WriteString(".")
	}

	var aliasWritten bool
	switch {
	case col.FieldColumn != nil:
		var colName = col.FieldColumn.ColumnName()
		if colName == "" {
			panic(fmt.Errorf("cannot format column with empty column name: %+v (%s)", col, col.FieldColumn.Name()))
		}
		sb.WriteString(g.quote)
		sb.WriteString(colName)
		sb.WriteString(g.quote)

	case col.RawSQL != "":
		sb.WriteString(col.RawSQL)
		args = append(args, col.Values...)
		//if col.Value != nil {
		//	args = append(args, col.Value)
		//}

	case len(col.Values) > 0:
		var flattened bool = false
		var values = make([]any, 0, len(col.Values))
		for _, v := range col.Values {
			if val, ok := v.([]interface{}); ok {
				values = append(values, val...)
				flattened = true
			} else {
				values = append(values, v)
			}
		}

		if len(values) > 1 || flattened {
			sb.WriteString("(")
		}

		for i, v := range values {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(generic_PLACEHOLDER)
			args = append(args, v)
		}

		if len(values) > 1 || flattened {
			sb.WriteString(")")
		}

		//sb.WriteString(generic_PLACEHOLDER)
		//args = append(args, col.Value)

	case col.FieldAlias != "":
		aliasWritten = true
		sb.WriteString(g.quote)
		sb.WriteString(col.FieldAlias)
		sb.WriteString(g.quote)

	default:
		panic(fmt.Errorf("cannot format column, no field, value or raw SQL provided: %+v", col))
	}

	if col.FieldAlias != "" && !aliasWritten {
		sb.WriteString(" AS ")
		sb.WriteString(g.quote)
		sb.WriteString(col.FieldAlias)
		sb.WriteString(g.quote)
	}

	// Values are not used in the column definition.
	// We don't append them here.
	if col.ForUpdate {
		sb.WriteString(" = ")
		sb.WriteString(generic_PLACEHOLDER)
	}

	return sb.String(), args
}

func (g *genericQueryBuilder) Transaction() drivers.Transaction {
	if g.InTransaction() {
		return g.transaction
	}
	return nil
}

func (g *genericQueryBuilder) StartTransaction(ctx context.Context) (drivers.Transaction, error) {
	if g.InTransaction() {
		return g.transaction, nil
	}

	var tx, err = g.queryInfo.DB.Begin(ctx)
	if err != nil {
		return nil, errors.FailedStartTransaction.WithCause(err)
	}

	// logger.Debugf("Starting transaction for %s", g.DatabaseName())

	return g.WithTransaction(tx)
}

func (g *genericQueryBuilder) WithTransaction(t drivers.Transaction) (drivers.Transaction, error) {
	if g.InTransaction() {
		return nil, errors.TransactionStarted
	}

	if t == nil {
		return nil, errors.TransactionNil
	}

	g.transaction = &wrappedTransaction{t, g}
	return g.transaction, nil
}

func (g *genericQueryBuilder) CommitTransaction(ctx context.Context) error {
	if !g.InTransaction() {
		return errors.NoTransaction
	}
	return g.transaction.Commit(ctx)
}

func (g *genericQueryBuilder) RollbackTransaction(ctx context.Context) error {
	if !g.InTransaction() {
		return errors.NoTransaction
	}
	return g.transaction.Rollback(ctx)
}

func (g *genericQueryBuilder) InTransaction() bool {
	return g.transaction != nil && !g.transaction.Finished()
}

func (g *genericQueryBuilder) SupportsReturning() drivers.SupportsReturningType {
	return g.support
}

func (g *genericQueryBuilder) BuildSelectQuery(
	ctx context.Context,
	resolver expr.FieldResolver,
	internals *QuerySetInternals,
) CompiledRowsQuery[[][]interface{}] {
	var (
		query = new(builder.BaseBuilder)
		inf   = newExpressionInfo(g, resolver, false)
	)

	query.WriteString("SELECT ")

	if internals.Distinct {
		query.WriteString("DISTINCT ")
	}

	for i, info := range internals.Fields {
		if i > 0 {
			query.WriteString(", ")
		}
		info.WriteFields(query, inf)
	}

	query.WriteString(" FROM ")
	g.writeTableName(query, resolver.Alias(), internals)

	// First we must resolve all where, having clauses & group by clauses.
	// These might add joins to the queryset, so this
	// must be done before we write the joins to the query.
	var sb2 = new(builder.BaseBuilder)
	g.writeWhereClause(sb2, inf, internals.Where)
	g.writeGroupBy(sb2, inf, internals.GroupBy)
	g.writeHaving(sb2, inf, internals.Having)

	// Write the joins to the query.
	g.writeJoins(query, inf, internals.Joins)

	// Actually write the where and group by clauses to the query.
	sb2.WriteTo(query)

	for _, union := range internals.Unions {
		union.context = expr.MakeSubqueryContext(ctx)
		var queryObj = g.BuildSelectQuery(
			union.context, union, union.internals,
		)

		query.WriteString(" UNION ")

		if union.internals.Distinct {
			query.WriteString("DISTINCT ")
		}

		query.WriteString(queryObj.SQL())
		query.AddVar(queryObj.Args()...)
	}

	if !expr.IsSubqueryContext(ctx) {
		g.writeOrderBy(
			query, resolver.Alias(), internals.OrderBy,

			// some databases do not support table aliasses on unions
			// we let the compiler itself decide wether it'll be used.
			len(internals.Unions) > 0 && !g.This().SupportsUnionOrderByTableAlias(),
		)
	}

	g.writeLimitOffset(query, internals.Limit, internals.Offset)

	if internals.ForUpdate {
		query.WriteString(" FOR UPDATE")
	}

	return &QueryIterRowsObject[[]interface{}]{
		QueryRowsObject: QueryRowsObject[[][]interface{}]{
			QueryInfo: &Query{
				Stmt:    g.Rebind(ctx, query.String()),
				Object:  resolver.Meta().Model(),
				Params:  query.Vars,
				Builder: g,
			},
			ExecSQL: func(sql string, args ...any) (drivers.SQLRows, error) {
				if err := query.GetError(); err != nil {
					return nil, err
				}

				return g.DB().QueryContext(g.withQueryLogAttrs(ctx, "select", internals), sql, args...)
			},
		},
		IterExecute: func(rows drivers.SQLRows) iter.Seq2[[]interface{}, error] {
			if err := rows.Err(); err != nil {
				return func(yield func([]interface{}, error) bool) {
					yield(nil, errors.Wrap(err, "failed to iterate rows"))
				}
			}

			var amountCols = 0
			for _, info := range internals.Fields {
				if info.Through != nil {
					amountCols += len(info.Through.Fields)
				}
				amountCols += len(info.Fields)
			}

			return func(yield func([]interface{}, error) bool) {
				defer rows.Close()

				var err error
				var row = make([]interface{}, amountCols)

				for i := range row {
					row[i] = new(interface{})
				}

				var result = make([]interface{}, amountCols)
				for rows.Next() {
					if err := rows.Err(); err != nil {
						yield(nil, errors.Wrap(err, "failed to iterate rows"))
						return
					}

					err = rows.Scan(row...)
					if err != nil {
						yield(nil, errors.Wrap(err, "failed to scan row"))
						return
					}

					for i, iface := range row {
						var field = iface.(*interface{})
						result[i] = *field
					}

					if !yield(result, nil) {
						return
					}
				}
			}
		},
	}
}

func (g *genericQueryBuilder) BuildCountQuery(
	ctx context.Context,
	resolver expr.FieldResolver,
	internals *QuerySetInternals,
) CompiledRowQuery[int64] {
	var inf = newExpressionInfo(g, resolver, false)
	var query = new(builder.BaseBuilder)
	query.WriteString("SELECT COUNT(*) FROM ")
	g.writeTableName(query, resolver.Alias(), internals)

	// First we must resolve all where clauses & group by clauses.
	// These might add joins to the queryset, so this
	// must be done before we write the joins to the query.
	var sb2 = new(builder.BaseBuilder)
	g.writeWhereClause(sb2, inf, internals.Where)
	g.writeGroupBy(sb2, inf, internals.GroupBy)
	g.writeHaving(sb2, inf, internals.Having)

	// Write the joins to the query.
	g.writeJoins(query, inf, internals.Joins)

	// Actually write the where and group by clauses to the query.
	sb2.WriteTo(query)

	for _, union := range internals.Unions {
		union.context = expr.MakeSubqueryContext(ctx)
		var queryObj = g.BuildSelectQuery(
			union.context, union, union.internals,
		)

		query.WriteString(" UNION ")

		if union.internals.Distinct {
			query.WriteString("DISTINCT ")
		}

		query.WriteString(queryObj.SQL())
		query.AddVar(queryObj.Args()...)
	}

	g.writeLimitOffset(query, internals.Limit, internals.Offset)

	return &QueryRowObject[int64]{
		QueryInfo: &Query{
			Builder: g,
			Stmt:    g.Rebind(ctx, query.String()),
			Object:  resolver.Meta().Model(),
			Params:  query.Vars,
		},
		ExecSQL: func(sql string, args ...any) (drivers.SQLRow, error) {
			if err := query.GetError(); err != nil {
				return nil, err
			}

			var row = g.DB().QueryRowContext(g.withQueryLogAttrs(ctx, "count", internals), sql, args...)
			return row, nil
		},
		Execute: func(row drivers.SQLRow) (int64, error) {
			var count int64
			if err := row.Scan(&count); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return 0, nil
				}
				return 0, errors.Wrap(err, "failed to scan row")
			}
			return count, row.Err()
		},
	}
}

func (g *genericQueryBuilder) BuildCreateQuery(
	ctx context.Context,
	resolver expr.FieldResolver,
	internals *QuerySetInternals,
	objects []UpdateInfo,
	// e.g. for 2 rows of 3 fields: [[1, 2, 4], [2, 3, 5]] -> [1, 2, 4, 2, 3, 5]
) CompiledQuery[[][]interface{}] {
	var (
		model   = attrs.NewObject[attrs.Definer](resolver.Context(), resolver.Meta().Model())
		query   = new(builder.BaseBuilder)
		support = drivers.SupportsReturning(
			g.queryInfo.DB,
		)
	)

	if len(objects) == 0 {
		return ErrorQueryObject[[][]interface{}](model, g.This(), nil)
	}

	var object = objects[0]

	query.WriteString("INSERT INTO ")
	query.WriteString(g.quote)
	query.WriteString(internals.Model.Table)
	query.WriteString(g.quote)
	query.WriteString(" (")

	var primaryIncluded bool
	for i, field := range object.Fields {
		if i > 0 {
			query.WriteString(", ")
		}

		if field.IsPrimary() {
			primaryIncluded = true
		}

		query.WriteString(g.quote)
		query.WriteString(field.ColumnName())
		query.WriteString(g.quote)
	}

	query.WriteString(") VALUES ")

	var written bool
	for _, obj := range objects {
		if written {
			query.WriteString(", ")
		}

		query.WriteString("(")
		for i := range obj.Fields {
			if i > 0 {
				query.WriteString(", ")
			}

			query.WriteString(generic_PLACEHOLDER)
		}
		query.WriteString(")")
		for i, v := range obj.Values {
			query.AddVar(g.This().PrepareValue(obj.Fields[i], v))
		}
		written = true
	}

	switch {
	case support == drivers.SupportsReturningLastInsertId:

		if internals.Model.Primary != nil {
			query.WriteString(" RETURNING ")
			query.WriteString(g.quote)
			query.WriteString(
				internals.Model.Primary.ColumnName(),
			)
			query.WriteString(g.quote)
		}

	case support == drivers.SupportsReturningColumns:
		query.WriteString(" RETURNING ")

		var written = false
		if internals.Model.Primary != nil && !primaryIncluded {
			query.WriteString(g.quote)
			query.WriteString(
				internals.Model.Primary.ColumnName(),
			)
			query.WriteString(g.quote)
			written = true
		}

		for _, field := range object.Fields {
			if written {
				query.WriteString(", ")
			}
			query.WriteString(g.quote)
			query.WriteString(field.ColumnName())
			query.WriteString(g.quote)
			written = true
		}
	case support == drivers.SupportsReturningNone:
		// do nothing

	default:
		panic(fmt.Errorf("returning not supported: %s", support))
	}

	var fieldLen = 0
	if len(objects) > 0 {
		fieldLen = len(objects[0].Fields)
	}
	if internals.Model.Primary != nil && !primaryIncluded {
		fieldLen++
	}

	return &QueryObject[[][]interface{}]{
		QueryInfo: &Query{
			Builder: g,
			Stmt:    g.Rebind(ctx, query.String()),
			Object:  model,
			Params:  query.Vars,
		},
		Execute: func(sql string, args ...any) ([][]interface{}, error) {
			if err := query.GetError(); err != nil {
				return nil, err
			}

			logCtx := g.withQueryLogAttrs(ctx, "create", internals)
			var err error
			switch support {
			case drivers.SupportsReturningLastInsertId:

				if internals.Model.Primary == nil {
					return nil, nil
				}

				var rows, err = g.DB().QueryContext(logCtx, sql, args...)
				if err != nil {
					return nil, errors.Wrap(err, "failed to execute query")
				}
				defer rows.Close()

				var result = make([][]interface{}, 0, len(objects))
				for rows.Next() {

					var id = new(interface{})
					err = rows.Scan(id)
					if err != nil {
						return nil, errors.Wrap(err, "failed to scan row")
					}

					if err := rows.Err(); err != nil {
						return nil, errors.Wrap(err, "failed to iterate rows")
					}

					result = append(result, []interface{}{*id})
				}
				return result, rows.Err()

			case drivers.SupportsReturningColumns:

				var results = make([][]interface{}, 0, len(objects))
				var rows, err = g.DB().QueryContext(logCtx, sql, args...)
				if err != nil {
					return nil, errors.Wrap(err, "failed to execute query")
				}
				defer rows.Close()

				for rows.Next() {
					var result = make([]interface{}, fieldLen)
					for i := range result {
						result[i] = new(interface{})
					}
					err = rows.Scan(result...)
					if err != nil {
						return nil, errors.Wrap(err, "failed to scan row")
					}

					if err := rows.Err(); err != nil {
						return nil, errors.Wrap(err, "failed to iterate rows")
					}

					for i, iface := range result {
						var field = iface.(*interface{})
						result[i] = *field
					}

					results = append(results, result)
				}

				return results, rows.Err()

			case drivers.SupportsReturningNone:
				_, err = g.DB().ExecContext(logCtx, sql, args...)
				if err != nil {
					return nil, errors.Wrap(err, "failed to execute query")
				}
				return nil, nil

			default:
				panic(fmt.Errorf("returning not supported: %s", support))
			}
		},
	}
}

func (g *genericQueryBuilder) BuildUpdateQuery(
	ctx context.Context,
	resolver expr.FieldResolver,
	internals *QuerySetInternals,
	objects []UpdateInfo, // multiple objects can be updated at once
) CompiledQuery[int64] {
	var (
		inf     = newExpressionInfo(g, resolver, true)
		query   = new(builder.BaseBuilder)
		written bool
	)

	for _, info := range objects {
		// Set ForUpdate to true to ensure
		// correct column formatting when writing fields.
		inf.ForUpdate = true

		if written {
			query.WriteString("; ")
		}

		written = true
		query.WriteString("UPDATE ")
		query.WriteString(g.quote)
		query.WriteString(internals.Model.Table)
		query.WriteString(g.quote)
		query.WriteString(" SET ")

		var fieldWritten bool
		var valuesIdx int
		for _, f := range info.Fields {
			if fieldWritten {
				query.WriteString(", ")
			}

			var sub = new(builder.BaseBuilder)
			var isSQL, ok = info.WriteField(
				sub, inf, f, true,
			)

			fieldWritten = ok || fieldWritten
			if !ok {
				continue
			}

			query.WriteString(sub.String())
			query.AddError(sub.Errors...)

			if isSQL {
				query.AddVar(sub.Vars...)
			} else {
				query.AddVar(g.This().PrepareValue(f, info.Values[valuesIdx]))
				valuesIdx++
			}
		}

		// Set ForUpdate to false to avoid
		// incorrect column formatting in joins and where clauses.
		inf.ForUpdate = false

		g.writeJoins(query, inf, info.Joins)
		g.writeWhereClause(query, inf, info.Where)
	}

	return &QueryObject[int64]{
		QueryInfo: &Query{
			Builder: g,
			Stmt:    g.Rebind(ctx, query.String()),
			Object:  inf.Resolver.Meta().Model(),
			Params:  query.Vars,
		},
		Execute: func(sql string, args ...any) (int64, error) {
			result, err := g.DB().ExecContext(g.withQueryLogAttrs(ctx, "update", internals), sql, args...)
			if err != nil {
				return 0, err
			}
			return result.RowsAffected()
		},
	}
}

func (g *genericQueryBuilder) BuildDeleteQuery(
	ctx context.Context,
	resolver expr.FieldResolver,
	internals *QuerySetInternals,
) CompiledQuery[int64] {
	var inf = newExpressionInfo(g, resolver, false)
	var query = new(builder.BaseBuilder)
	query.WriteString("DELETE FROM ")

	query.WriteString(g.quote)
	query.WriteString(internals.Model.Table)
	query.WriteString(g.quote)

	g.writeJoins(query, inf, internals.Joins)
	g.writeWhereClause(query, inf, internals.Where)
	g.writeGroupBy(query, inf, internals.GroupBy)

	return &QueryObject[int64]{
		QueryInfo: &Query{
			Builder: g,
			Stmt:    g.Rebind(ctx, query.String()),
			Object:  inf.Resolver.Meta().Model(),
			Params:  query.Vars,
		},
		Execute: func(sql string, args ...any) (int64, error) {
			if err := query.GetError(); err != nil {
				return 0, err
			}
			result, err := g.DB().ExecContext(g.withQueryLogAttrs(ctx, "delete", internals), sql, args...)
			if err != nil {
				return 0, err
			}
			return result.RowsAffected()
		},
	}
}

func (g *genericQueryBuilder) writeTableName(sb *builder.BaseBuilder, aliasGen *alias.Generator, internals *QuerySetInternals) {
	sb.WriteString(g.quote)
	sb.WriteString(internals.Model.Table)
	sb.WriteString(g.quote)

	if aliasGen.Prefix != "" {
		sb.WriteString(" AS ")
		sb.WriteString(g.quote)
		sb.WriteString(aliasGen.Prefix)
		sb.WriteString("_")
		sb.WriteString(internals.Model.Table)
		sb.WriteString(g.quote)
	}
}

func (g *genericQueryBuilder) writeJoins(sb *builder.BaseBuilder, inf *expr.ExpressionInfo, joins []JoinDef) {
	var aliasGen = inf.Resolver.Alias()
	for _, join := range joins {
		sb.WriteString(" ")
		sb.WriteString(string(join.TypeJoin))
		sb.WriteString(" ")
		sb.WriteString(g.quote)
		sb.WriteString(join.Table.Name)
		sb.WriteString(g.quote)

		if join.Table.Alias != "" {
			sb.WriteString(" AS ")
			sb.WriteString(g.quote)

			if aliasGen.Prefix != "" {
				sb.WriteString(aliasGen.Prefix)
				sb.WriteString("_")
			}

			sb.WriteString(join.Table.Alias)
			sb.WriteString(g.quote)
		}

		sb.WriteString(" ON ")
		var condition = join.JoinDefCondition
		for condition != nil {

			var col, argsCol = g.FormatColumn(aliasGen, &condition.ConditionA)
			sb.WriteString(col)
			sb.AddVar(argsCol...)

			sb.WriteString(" ")
			sb.WriteString(string(condition.Operator))
			sb.WriteString(" ")

			col, argsCol = g.FormatColumn(aliasGen, &condition.ConditionB)
			sb.WriteString(col)
			sb.AddVar(argsCol...)

			if condition.Next != nil {
				sb.WriteString(" AND ")
			}

			condition = condition.Next
		}
	}
}

func (g *genericQueryBuilder) writeWhereClause(sb *builder.BaseBuilder, inf *expr.ExpressionInfo, where []expr.ClauseExpression) {
	if len(where) > 0 {
		sb.WriteString(" WHERE ")
		buildWhereClause(sb, inf, where)
	}
}

func (g *genericQueryBuilder) writeGroupBy(sb *builder.BaseBuilder, inf *expr.ExpressionInfo, groupBy []*FieldInfo[attrs.FieldDefinition]) {

	var infCpy = *inf
	infCpy.SupportsAsExpr = false // Disable AS expressions in GROUPBY clauses

	if len(groupBy) > 0 {
		sb.WriteString(" GROUP BY ")
		for i, info := range groupBy {
			if i > 0 {
				sb.WriteString(", ")
			}

			info.WriteFields(sb, &infCpy)
		}
	}
}

func (g *genericQueryBuilder) writeHaving(sb *builder.BaseBuilder, inf *expr.ExpressionInfo, having []expr.ClauseExpression) {
	if len(having) > 0 {
		sb.WriteString(" HAVING ")
		buildWhereClause(sb, inf, having)
	}
}

func (g *genericQueryBuilder) writeOrderBy(sb *builder.BaseBuilder, aliasGen *alias.Generator, orderBy []expr.OrderBy, stripTableAlias bool) {
	if len(orderBy) > 0 {
		sb.WriteString(" ORDER BY ")

		for i, field := range orderBy {
			if i > 0 {
				sb.WriteString(", ")
			}

			if field.Column.TableOrAlias != "" && field.Column.FieldColumn != nil && field.Column.FieldAlias != "" {
				panic(fmt.Errorf(
					"cannot use table/alias, field column and field alias together in order by: %v",
					field.Column,
				))
			}

			// copy the col to keep immutability of qs
			var col = field.Column

			// STRIP the table prefix if this query has unions and
			// the database doesn't support it (mysql, mariadb, etc.)
			if stripTableAlias {
				col.TableOrAlias = ""
			}

			var sql, _ = g.FormatColumn(aliasGen, &col)
			sb.WriteString(sql)

			if field.Desc {
				sb.WriteString(" DESC")
			} else {
				sb.WriteString(" ASC")
			}
		}
	}
}

func (g *genericQueryBuilder) writeLimitOffset(sb *builder.BaseBuilder, limit int, offset int) {
	if limit > 0 {
		sb.WriteString(" LIMIT ?")
		sb.AddVar(limit)
	}

	if offset > 0 {
		sb.WriteString(" OFFSET ?")
		sb.AddVar(offset)
	}
}

type postgresQueryBuilder struct {
	*genericQueryBuilder
}

func NewPostgresQueryBuilder(db string) QueryCompiler {
	var inner = NewGenericQueryBuilder(db)
	var pgxCompiler = &postgresQueryBuilder{
		genericQueryBuilder: inner.(*genericQueryBuilder),
	}
	pgxCompiler.genericQueryBuilder.self = pgxCompiler
	return pgxCompiler
}

func (g *postgresQueryBuilder) SupportsUnionOrderByTableAlias() bool {
	return false
}

// Postgres requires a special update statement
// to handle the case where multiple rows are updated at once.
func (g *postgresQueryBuilder) BuildUpdateQuery(
	ctx context.Context,
	resolver expr.FieldResolver,
	internals *QuerySetInternals,
	objects []UpdateInfo,
) CompiledQuery[int64] {
	if len(objects) == 0 {
		return ErrorQueryObject[int64](resolver.Meta().Model(), g, nil)
	}
	// Execute a single update through the active transaction, when present.
	if len(objects) == 1 {
		return g.genericQueryBuilder.BuildUpdateQuery(ctx, resolver, internals, objects)
	}

	var (
		batch = &pgx.Batch{}
		stmts = make([]string, 0, len(objects))
		args  = make([]any, 0, len(objects))
	)

	for _, obj := range objects {

		var query = g.genericQueryBuilder.BuildUpdateQuery(
			ctx, resolver, internals, []UpdateInfo{obj},
		)

		var (
			sql = query.SQL()
			arg = query.Args()
		)

		stmts = append(stmts, sql)
		args = append(args, arg)
		batch.Queue(sql, arg...)
	}

	type pgxBatchSender interface {
		SendBatch(context.Context, *pgx.Batch) pgx.BatchResults
	}
	var db any = g.DB()
	for {
		if _, ok := db.(pgxBatchSender); ok {
			break
		}
		unwrapper, ok := db.(interface{ Unwrap() any })
		if !ok {
			break
		}
		next := unwrapper.Unwrap()
		if next == nil || next == db {
			break
		}
		db = next
	}
	var conner, ok = db.(pgxBatchSender)
	if !ok {
		panic(fmt.Errorf(
			"cannot execute batch update, DB does not implement `SendBatch(context.Context, *pgx.Batch) pgx.BatchResults`: %T",
			g.DB(),
		))
	}

	return &QueryObject[int64]{
		QueryInfo: &Query{
			Builder: g,
			Stmt:    strings.Join(stmts, "; "),
			Params:  args,
			Object:  resolver.Meta().Model(),
		},
		Execute: func(query string, args ...any) (int64, error) {
			var br = conner.SendBatch(ctx, batch)
			defer br.Close()
			var total int64
			for range objects {
				var res, err = br.Exec()
				if err != nil {
					return total, errors.Wrap(err, "failed to execute batch update")
				}
				total += res.RowsAffected()
			}
			return total, nil
		},
	}
}

type mariaDBQueryBuilder struct {
	*genericQueryBuilder
}

func NewMariaDBQueryBuilder(db string) QueryCompiler {
	var inner = NewGenericQueryBuilder(db)
	var qs = &mariaDBQueryBuilder{
		genericQueryBuilder: inner.(*genericQueryBuilder),
	}
	qs.genericQueryBuilder.self = qs
	return qs
}

func (g *mariaDBQueryBuilder) SupportsUnionOrderByTableAlias() bool {
	return false
}

func (g *mariaDBQueryBuilder) BuildUpdateQuery(
	ctx context.Context,
	resolver expr.FieldResolver,
	internals *QuerySetInternals,
	objects []UpdateInfo,
) CompiledQuery[int64] {
	if len(objects) == 0 {
		return ErrorQueryObject[int64](resolver.Meta().Model(), g, nil)
	}

	var query = g.genericQueryBuilder.BuildUpdateQuery(
		ctx, resolver, internals, objects,
	)

	return &QueryObject[int64]{
		QueryInfo: &Query{
			Builder: g,
			Stmt:    query.SQL(),
			Params:  query.Args(),
			Object:  resolver.Meta().Model(),
		},
		Execute: func(query string, args ...any) (int64, error) {
			var res, err = getDriverResult(g.DB().ExecContext(g.withQueryLogAttrs(ctx, "update", internals), query, args...))
			if err != nil {
				return 0, fmt.Errorf(
					"failed to execute query {argLen: %d}: %w",
					len(args), err,
				)
			}

			var mysqlResult, ok = res.(mysql.Result)
			if !ok {
				return res.RowsAffected()
			}

			var affectedRows int64 = 0
			for _, cnt := range mysqlResult.AllRowsAffected() {
				affectedRows += cnt
			}

			return affectedRows, nil
		},
	}
}

var availableForLastInsertId = map[reflect.Kind]struct{}{
	reflect.Int:    {},
	reflect.Int8:   {},
	reflect.Int16:  {},
	reflect.Int32:  {},
	reflect.Int64:  {},
	reflect.Uint:   {},
	reflect.Uint8:  {},
	reflect.Uint16: {},
	reflect.Uint32: {},
	reflect.Uint64: {},
}

type mysqlQueryBuilder struct {
	*mariaDBQueryBuilder
}

func NewMySQLQueryBuilder(db string) QueryCompiler {
	var inner = NewMariaDBQueryBuilder(db)
	var qs = &mysqlQueryBuilder{
		mariaDBQueryBuilder: inner.(*mariaDBQueryBuilder),
	}
	qs.genericQueryBuilder.self = qs
	return qs
}

func (g *mysqlQueryBuilder) SupportsUnionOrderByTableAlias() bool {
	return false
}

func (g *mysqlQueryBuilder) PrepareValue(field attrs.Field, value any) any {
	if !attrs.IsZero(value) {
		return value
	}

	switch v := value.(type) {
	case time.Time:
		if v.IsZero() {
			return nil
		}
		return v
	case drivers.Timestamp:
		if v.IsZero() {
			return nil
		}
		return v
	case drivers.LocalTime:
		if v.IsZero() {
			return nil
		}
		return v
	case drivers.DateTime:
		if v.IsZero() {
			return nil
		}
		return v
	}
	return value
}

// mysql does not properly support returning last insert id
// when multiple rows are inserted, so we need to use a different approach.
// This is a workaround to ensure that we can still return the last inserted ID
// when using MySQL, by using a separate query to get the last inserted ID.
func (g *mysqlQueryBuilder) BuildCreateQuery(
	ctx context.Context,
	resolver expr.FieldResolver,
	internals *QuerySetInternals,
	objects []UpdateInfo,
) CompiledQuery[[][]interface{}] {

	if len(objects) == 0 {
		return ErrorQueryObject[[][]interface{}](resolver.Meta().Model(), g, nil)
	}

	var (
		values = make([]any, 0, len(objects)*len(objects[0].Fields))
		stmt   = make([]string, 0, len(objects))
	)
	for _, object := range objects {

		if len(object.Fields) != len(object.Values) {
			return ErrorQueryObject[[][]interface{}](
				resolver.Meta().Model(), g, errors.TypeMismatch.WithCause(fmt.Errorf(
					"cannot build create query, number of fields (%d) does not match number of values (%d)",
					len(object.Fields), len(object.Values),
				)),
			)
		}

		var query = new(strings.Builder)

		query.WriteString("INSERT INTO ")
		query.WriteString(g.quote)
		query.WriteString(internals.Model.Table)
		query.WriteString(g.quote)
		query.WriteString(" (")

		for i, field := range object.Fields {
			if i > 0 {
				query.WriteString(", ")
			}

			query.WriteString(g.quote)
			query.WriteString(field.ColumnName())
			query.WriteString(g.quote)
		}

		query.WriteString(") VALUES (")
		for i := range object.Fields {
			if i > 0 {
				query.WriteString(", ")
			}

			query.WriteString(generic_PLACEHOLDER)
		}
		query.WriteString(")")
		for i, v := range object.Values {
			values = append(values, g.This().PrepareValue(object.Fields[i], v))
		}

		stmt = append(stmt, query.String())
	}

	return &QueryObject[[][]interface{}]{
		QueryInfo: &Query{
			Builder: g,
			Stmt:    g.Rebind(ctx, strings.Join(stmt, "; ")),
			Params:  values,
			Object:  resolver.Meta().Model(),
		},
		Execute: func(query string, args ...any) ([][]interface{}, error) {
			logCtx := g.withQueryLogAttrs(ctx, "create", internals)
			if internals.Model.Primary != nil {
				return g.querySupportsLastInsertId(logCtx, internals, objects, query, args)
			}

			// No need to return last insert ID if there is no primary key.
			var _, err = g.DB().ExecContext(logCtx, query, args...)
			if err != nil {
				return nil, fmt.Errorf(
					"failed to execute query: %w", err,
				)
			}

			return [][]interface{}{}, nil
		},
	}
}

func (g *mysqlQueryBuilder) querySupportsLastInsertId(
	ctx context.Context,
	internals *QuerySetInternals,
	objects []UpdateInfo,
	query string,
	args []any,
) ([][]interface{}, error) {
	res, err := getDriverResult(g.DB().ExecContext(ctx, query, args...))
	if err != nil {
		return nil, fmt.Errorf(
			"failed to execute query {argLen: %d}: %w",
			len(args), err,
		)
	}

	var allIds = res.(mysql.Result).AllLastInsertIds()
	var result = make([][]interface{}, len(allIds))
	if len(allIds) != len(objects) {
		var idList string
		if len(allIds) > 0 && len(allIds) < MAX_GET_RESULTS {
			idList = fmt.Sprintf(" (%v)", allIds)
		}

		//return nil, fmt.Errorf(
		//	"expected %d last insert ids, got %d%s: %w",
		//	len(objects), len(allIds), idList, errors.ErrLastInsertId)
		return nil, errors.LastInsertId.WithCause(fmt.Errorf(
			"expected %d last insert ids, got %d%s",
			len(objects), len(allIds), idList,
		))
	}

	if _, ok := availableForLastInsertId[internals.Model.Primary.Type().Kind()]; ok {
		for i, id := range allIds {
			result[i] = []interface{}{id}
		}
	}
	return result, nil
}

var (
	_sqlDriverResultType = reflect.TypeOf((*driver.Result)(nil)).Elem()
)

func getDriverResult(res driver.Result, err error) (driver.Result, error) {
	if err != nil {
		return res, err
	}

	var rVal = reflect.ValueOf(&res)
	var rStruct = rVal.Elem().Elem() // ptr -> iface -> struct
	if rStruct.Kind() != reflect.Ptr {
		var rType = rStruct.Type()
		var rNew = reflect.New(rType)
		rNew.Elem().Set(rStruct)
		rStruct = rNew.Elem()
	}
	for i := 0; i < rStruct.NumField(); i++ {
		if rStruct.Type().Field(i).Type.Implements(_sqlDriverResultType) {
			var field = rStruct.Field(i)
			var val = reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem().Interface()
			return val.(driver.Result), nil
		}
	}

	panic(fmt.Errorf(
		"failed to find driver.Result field in driver.Result type: %s",
		rStruct.Type().Name(),
	))
}

// -----------------------------------------------------------------------------
// Helpers
// -----------------------------------------------------------------------------

func buildWhereClause(b *builder.BaseBuilder, inf *expr.ExpressionInfo, exprs []expr.ClauseExpression) {
	for i, e := range exprs {
		e := e.Resolve(inf)
		e.SQL(b)
		if i < len(exprs)-1 {
			b.WriteString(" AND ")
		}
	}
}
