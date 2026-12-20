package migrator_test

import (
	"context"
	"slices"
	"testing"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/queries/src/expr/constraints"
	"github.com/Nigel2392/go-django/queries/src/migrator"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

type DateRangeMigMixin[E attrs.Definer] struct {
	Start int64
	End   int64
}

func (m *DateRangeMigMixin[E]) DateRangeMigMixinMigratorConstraints(owner E, out *[]constraints.Constraint) {
	*out = append(*out, constraints.CheckConstraint(
		"chk_date_range_order",
		"end must be >= start",
		expr.Q("End__gte", expr.Field("Start")),
	))
}

func (m *DateRangeMigMixin[E]) DateRangeMigMixinUniqueTogether(out *[][]string) {
	*out = append(*out, []string{"Start", "End"})
}

type TenantMigMixin struct {
	TenantID string
	Slug     string
}

func (m *TenantMigMixin) TenantMigMixinMigratorConstraints(out *[]constraints.Constraint) {
	*out = append(*out, constraints.CheckConstraint(
		"chk_tenant_non_empty",
		"tenant id cannot be empty",
		expr.Q("TenantID__not", ""),
	))
}

func (m *TenantMigMixin) TenantMigMixinUniqueTogether(out *[][]string) {
	*out = append(*out,
		[]string{"TenantID", "Slug"},
		[]string{"Start", "End"}, // intentional duplicate of DateRangeMigMixin to verify dedup
	)
}

type migEmbedderModel struct {
	DateRangeMigMixin[*migEmbedderModel]
	TenantMigMixin

	ID    int64
	Score int64
}

func (m *migEmbedderModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		attrs.NewField(m, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(m, "Start", &attrs.Config{}),
		attrs.NewField(m, "End", &attrs.Config{}),
		attrs.NewField(m, "TenantID", &attrs.Config{}),
		attrs.NewField(m, "Slug", &attrs.Config{}),
		attrs.NewField(m, "Score", &attrs.Config{}),
	).WithTableName("mig_embedder_model")
}

func (m *migEmbedderModel) Constraints() []constraints.Constraint {
	return []constraints.Constraint{
		constraints.CheckConstraint("chk_score_non_neg", "score >= 0", expr.Q("Score__gte", 0)),
	}
}

func (m *migEmbedderModel) UniqueTogether() [][]string {
	return [][]string{{"TenantID", "Slug"}} // intentional duplicate with TenantMigMixin
}

type PKLessKeyMixin struct {
	TenantID string
	Slug     string
}

func (m *PKLessKeyMixin) PKLessKeyMixinUniqueTogether(out *[][]string) {
	*out = append(*out, []string{"TenantID", "Slug"})
}

type migPKLessMixinModel struct {
	PKLessKeyMixin
}

func (m *migPKLessMixinModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return attrs.Make(ctx, m,
		attrs.NewField(m, "TenantID", &attrs.Config{}),
		attrs.NewField(m, "Slug", &attrs.Config{}),
	).WithTableName("mig_pkless_mixin_model")
}

func TestMigrator_ConstraintAndUniqueTogetherEmbedders(t *testing.T) {
	attrs.RegisterModel(&migEmbedderModel{})
	tbl := migrator.NewModelTable(&migEmbedderModel{})

	var constraintNames []string
	for _, c := range tbl.Constraints() {
		constraintNames = append(constraintNames, c.ID())
	}
	for _, want := range []string{"chk_score_non_neg", "chk_date_range_order", "chk_tenant_non_empty"} {
		if !slices.Contains(constraintNames, want) {
			t.Errorf("missing expected constraint %q in %v", want, constraintNames)
		}
	}

	var uqIdxNames []string
	for _, idx := range tbl.Indexes() {
		if idx.Unique {
			uqIdxNames = append(uqIdxNames, idx.Identifier)
		}
	}
	wantIdxs := []string{"TenantID_Slug_unique_together_idx", "Start_End_unique_together_idx"}
	if !slices.Equal(uqIdxNames, wantIdxs) {
		t.Errorf("unique_together indexes mismatch (dedup check):\n got: %v\nwant: %v", uqIdxNames, wantIdxs)
	}
}

func TestMigrator_UniqueTogetherEmbedder_PKLessModelMeta(t *testing.T) {
	// Registering a PK-less model whose only unique key comes from an embedded mixin
	// should succeed and enable GenerateObjectsWhereClause.
	attrs.RegisterModel(&migPKLessMixinModel{})

	where, err := queries.GenerateObjectsWhereClause(&migPKLessMixinModel{
		PKLessKeyMixin: PKLessKeyMixin{TenantID: "t1", Slug: "hello"},
	})
	if err != nil {
		t.Fatalf("GenerateObjectsWhereClause failed for PK-less mixin model: %v", err)
	}
	if len(where) == 0 {
		t.Fatalf("expected non-empty where clause for PK-less mixin model")
	}
}
