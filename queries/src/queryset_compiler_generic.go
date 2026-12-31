package queries

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"iter"
	"reflect"
	"strings"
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
	_ QueryCompiler = (*mysqlQueryBuilder)(nil)

	_ RebindCompiler = (*genericQueryBuilder)(nil)
	_ RebindCompiler = (*postgresQueryBuilder)(nil)
	_ RebindCompiler = (*mariaDBQueryBuilder)(nil)
	_ RebindCompiler = (*mysqlQueryBuilder)(nil)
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
	Driver       *drivers.Driver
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

	var drvInfo, drvOk = drivers.Retrieve(db.Driver())
	if !drvOk || drvInfo == nil {
		return nil, errors.UnknownDriver.WithCause(fmt.Errorf(
			"unknown driver for database connection %q", dbKey,
		))
	}

	var sqlxDriver = drvInfo.Name
	var dbx func(string) string
	if drvInfo.Dialect != nil {
		dbx = func(s string) string {
			return drvInfo.Dialect.Rebind(context.Background(), s)
		}
	} else {
		dbx = func(s string) string {
			return sqlx.Rebind(sqlx.BindType(sqlxDriver), s)
		}
	}

	var queryInfo = &CompilerInformation{
		DatabaseName: dbKey,
		DB:           db,
		Driver:       drvInfo,
		DBX:          dbx,
		SqlxDriver:   sqlxDriver,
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
	var dialect = i.Compiler.Dialect()
	var placeholder = dialect.Placeholder()
	if placeholder == "" {
		placeholder = generic_PLACEHOLDER
	}
	var logicalOps map[expr.LogicalOp]func(rhs string, value []any) (string, []any)
	if g, ok := i.Compiler.(interface {
		cachedLogicalOps() map[expr.LogicalOp]func(rhs string, value []any) (string, []any)
	}); ok {
		logicalOps = g.cachedLogicalOps()
	} else {
		logicalOps = expr.LogicalOpsFromDialect(dialect)
	}
	var exprInfo = &expr.ExpressionInfo{
		Driver:          i.Compiler.Driver(),
		Dialect:         dialect,
		Quote:           dialect.QuoteString,
		QuoteIdentifier: dialect.QuoteIdentifier,
		FormatField:     i.Compiler.FormatColumn,
		Resolver:        i.Resolver,
		Placeholder:     placeholder,
		Lookups: expr.ExpressionLookupInfo{
			PrepForLikeQuery: dialect.PrepForLikeQuery,
			FormatLookupCol:  dialect.FormatLookupCol,
			LogicalOpRHS:     logicalOps,
			OperatorsRHS:     dialect.LookupOperatorsRHS(),
			PatternOpsRHS:    dialect.LookupPatternOperatorsRHS(),
		},
		ForUpdate:          i.Updating,
		SupportsWhereAlias: i.SupportsWhereAliasses,
		SupportsAsExpr:     true,
	}
	return exprInfo
}

func newExpressionInfo(g *genericQueryBuilder, qs expr.FieldResolver, updating bool) *expr.ExpressionInfo {
	return NewExpressionInfo(ExpressionInfoInit{
		Compiler:              g.This(),
		Resolver:              qs,
		Updating:              updating,
		SupportsWhereAliasses: g.Dialect().SupportsWhereAlias(),
	})
}

const generic_PLACEHOLDER = drivers.DefaultPlaceholder

type genericQueryBuilder struct {
	transaction drivers.Transaction
	queryInfo   *CompilerInformation
	driverInfo  *drivers.Driver
	logicalOps  map[expr.LogicalOp]func(rhs string, value []any) (string, []any)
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

	var quote, _ = q.Driver.Dialect.Quote()

	return &genericQueryBuilder{
		quote:      quote,
		support:    drivers.SupportsReturning(q.DB),
		driver:     q.DB.Driver(),
		driverInfo: q.Driver,
		logicalOps: expr.LogicalOpsFromDialect(q.Driver.Dialect),
		queryInfo:  q,
		self:       from,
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

func (g *genericQueryBuilder) Dialect() drivers.Dialect {
	return g.driverInfo.Dialect
}

func (g *genericQueryBuilder) cachedLogicalOps() map[expr.LogicalOp]func(rhs string, value []any) (string, []any) {
	return g.logicalOps
}

func (g *genericQueryBuilder) Rebind(ctx context.Context, s string) string {
	if !expr.IsSubqueryContext(ctx) {
		if d := g.Dialect(); d != nil {
			return d.Rebind(ctx, s)
		}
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

func (g *genericQueryBuilder) ExpressionInfo(resolver expr.FieldResolver) *expr.ExpressionInfo {
	return newExpressionInfo(g, resolver, false)
}

func (g *genericQueryBuilder) FormatColumn(aliasGen *alias.Generator, col *expr.TableColumn) (string, []any) {
	return expr.FormatColumn(g.Dialect(), aliasGen, col)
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
			len(internals.Unions) > 0 && !g.This().Dialect().SupportsUnionOrderByTableAlias(),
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
			query.AddVar(g.This().Dialect().PrepareValue(obj.Fields[i], v))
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
				query.AddVar(g.This().Dialect().PrepareValue(f, info.Values[valuesIdx]))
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
			values = append(values, g.This().Dialect().PrepareValue(object.Fields[i], v))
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
