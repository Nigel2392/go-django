package q_test

import (
	"errors"
	"testing"

	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/queries/src/q"
)

func TestLinknamesResolve(t *testing.T) {
	// Reference every exported function so the linker verifies all //go:linkname targets.
	refs := []any{
		q.AddParentSubqueryContext,
		q.And[q.Expression],
		q.As,
		q.AVG,
		q.Case,
		q.Cast,
		q.Chain,
		q.COALESCE,
		q.CONCAT,
		q.COUNT,
		q.DATE,
		q.DATE_FORMAT,
		q.EXISTS,
		q.Expr,
		q.Express,
		q.ExpressionFromInterface[q.Expression],
		q.F,
		q.Field,
		q.GetLookup,
		q.IsSubqueryContext,
		q.LENGTH,
		q.LOCALTIMESTAMP,
		q.Logical,
		q.LookupFunc,
		q.LOWER,
		q.MakeSubqueryContext,
		q.MAX,
		q.MIN,
		q.NOW,
		q.Op,
		q.Or[q.Expression],
		q.OuterRef,
		q.ParentFromSubqueryContext,
		q.ParseExprStatement,
		q.Q,
		q.Raw,
		q.RegisterCastType,
		q.RegisterFunc,
		q.RegisterLookup,
		q.RegisterTransforms,
		q.StatementParserArg,
		q.SUBSTR,
		q.SUM,
		q.UPPER,
		q.UTCNOW,
		q.V,
		q.Value,
		q.Values,
		q.When,
	}
	for i, fn := range refs {
		if fn == nil {
			t.Fatalf("func ref %d is nil", i)
		}
	}

	// Smoke-call both a linknamed func and a generic wrapper.
	node := q.Q("Name__iexact", "alice")
	group := q.And(node)
	if group == nil {
		t.Fatal("And returned nil")
	}

	if q.O_EQ != expr.EQ || q.IEXACT != expr.LOOKUP_IEXACT || q.SELF_TABLE != expr.SELF_TABLE {
		t.Fatal("const re-export mismatch")
	}
	if !errors.Is(q.ErrLookupNotFound, expr.ErrLookupNotFound) || q.PARSER != expr.PARSER {
		t.Fatal("var re-export identity mismatch")
	}
	if q.CastInt("ID") == nil {
		t.Fatal("CastInt returned nil")
	}
}
