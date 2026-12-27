package fattrs_test

import (
	"context"
	"testing"

	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
)

type schemaBenchEmbedded struct {
	ID        int
	Age       int
	FirstName string
	LastName  string
}

type schemaBenchModel struct {
	schemaBenchEmbedded
	Title       string
	Description string
	Objects     []int64
}

var schemaBenchDef = &fattrs.Schema[*schemaBenchModel]{
	TableName: "schema_bench_model",
	Make: func(s *fattrs.Setup[*schemaBenchModel], m *schemaBenchModel) {
		s.Field(&m.ID, fattrs.Config[*schemaBenchModel, int]{Primary: true})
		s.Field(&m.Age)
		s.Field(&m.FirstName)
		s.Field(&m.LastName)
		s.Field(&m.Title)
		s.Field(&m.Description)
		s.Field(&m.Objects)
	},
}

func (m *schemaBenchModel) FieldDefs(ctx context.Context) attrs.Definitions {
	return schemaBenchDef.Bind(ctx, m)
}

func BenchmarkSchema_BindAndFieldSet(b *testing.B) {
	ctx := context.Background()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		m := &schemaBenchModel{
			schemaBenchEmbedded: schemaBenchEmbedded{
				ID:        i,
				Age:       i + 20,
				FirstName: "First",
				LastName:  "Last",
			},
			Title:       "Title",
			Description: "Description",
			Objects:     []int64{1, 2, 3},
		}

		defs := schemaBenchDef.Bind(ctx, m)
		title, _ := defs.Field("Title")
		description, _ := defs.Field("Description")
		objects, _ := defs.Field("Objects")

		if err := title.SetValue("New Title", true); err != nil {
			b.Fatal(err)
		}
		if err := description.SetValue("New Description", true); err != nil {
			b.Fatal(err)
		}
		if err := objects.SetValue([]int64{4, 5, 6}, true); err != nil {
			b.Fatal(err)
		}
		if m.Title != "New Title" || m.Description != "New Description" || len(m.Objects) != 3 || m.Objects[0] != 4 {
			b.Fatalf("unexpected values: %+v", m)
		}
	}
}

func BenchmarkSchema_BindAndSetDirect(b *testing.B) {
	ctx := context.Background()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		m := &schemaBenchModel{
			schemaBenchEmbedded: schemaBenchEmbedded{
				ID:        i,
				Age:       i + 20,
				FirstName: "First",
				LastName:  "Last",
			},
			Title:       "Title",
			Description: "Description",
			Objects:     []int64{1, 2, 3},
		}

		defs := schemaBenchDef.Bind(ctx, m)
		if err := defs.Set("Title", "New Title"); err != nil {
			b.Fatal(err)
		}
		if err := defs.Set("Description", "New Description"); err != nil {
			b.Fatal(err)
		}
		if err := defs.Set("Objects", []int64{4, 5, 6}); err != nil {
			b.Fatal(err)
		}
		if m.Title != "New Title" || m.Description != "New Description" || len(m.Objects) != 3 || m.Objects[0] != 4 {
			b.Fatalf("unexpected values: %+v", m)
		}
	}
}

func BenchmarkSchema_BindAndScanFK(b *testing.B) {
	ctx := context.Background()
	_ = relTestBookSchema.Table()
	b.ResetTimer()

	for b.Loop() {
		book := &relTestBook{}
		defs := relTestBookSchema.Bind(ctx, book)
		idF, _ := defs.Field("ID")
		titleF, _ := defs.Field("Title")
		authorF, _ := defs.Field("Author")

		if err := idF.Scan(int64(7)); err != nil {
			b.Fatal(err)
		}
		if err := titleF.Scan("Book Title"); err != nil {
			b.Fatal(err)
		}
		if err := authorF.Scan(int64(42)); err != nil {
			b.Fatal(err)
		}
		if book.ID != 7 || book.Author == nil || book.Author.ID != 42 {
			b.Fatalf("unexpected book: %+v", book)
		}
	}
}

func BenchmarkSchema_Walk(b *testing.B) {
	_ = relTestBookSchema.Table()
	b.ResetTimer()

	for b.Loop() {
		chain, err := relTestAuthorSchema.Walk([]string{"Books", "Author"})
		if err != nil {
			b.Fatal(err)
		}
		if len(chain) != 2 {
			b.Fatalf("expected 2 hops, got %d", len(chain))
		}
	}
}
