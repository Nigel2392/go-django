package specific_test

import (
	"fmt"
	"testing"

	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/queries/src/specific"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/contenttypes"
)

// BenchmarkSpecific measures Specific[E] object setup and polymorphic SQLite queries.
func BenchmarkSpecific(b *testing.B) {
	_, db := testdb.Open()
	_ = django.App(django.Configure(map[string]any{
		django.APPVAR_DATABASE: db,
	}))

	tables := quest.Table(b,
		&Author{},
		&GenericComment[CommentWithAuthor]{},
		&CommentWithAuthor{},
	)
	attrs.ResetDefinitions.Send(b.Context(), nil)
	tables.Create()
	b.Cleanup(tables.Drop)

	contenttypes.Register(&contenttypes.ContentTypeDefinition{
		ContentObject: &CommentWithAuthor{},
		GetObject:     func() any { return &CommentWithAuthor{} },
	})

	ctx := drivers.SetLogSQLContext(b.Context(), false)
	author, err := queries.GetQuerySet(&Author{}).WithContext(ctx).Create(&Author{Name: "Bench Author"})
	if err != nil {
		b.Fatal(err)
	}

	const rowCount = 100
	cwas := make([]*CommentWithAuthor, rowCount)
	gcs := make([]*GenericComment[CommentWithAuthor], rowCount)
	for i := range rowCount {
		cwas[i] = &CommentWithAuthor{Author: author}
		gcs[i] = &GenericComment[CommentWithAuthor]{
			Text: fmt.Sprintf("Comment #%d", i),
		}
		gcs[i].Instance = cwas[i]
		cwas[i].GenericComment = gcs[i]
	}
	if _, err := queries.GetQuerySet(&GenericComment[CommentWithAuthor]{}).WithContext(ctx).BulkCreate(gcs); err != nil {
		b.Fatal(err)
	}
	if _, err := queries.GetQuerySet(&CommentWithAuthor{}).WithContext(ctx).BulkCreate(cwas); err != nil {
		b.Fatal(err)
	}

	b.Run("NewObject_SetupEmbedded", func(b *testing.B) {
		proto := &CommentWithAuthor{}
		b.ReportAllocs()
		for b.Loop() {
			obj := attrs.NewObject[*CommentWithAuthor](ctx, proto)
			if obj == nil {
				b.Fatal("nil object")
			}
		}
	})

	b.Run("QuerySet_Specific_All_100", func(b *testing.B) {
		qs := specific.GetSpecificQuerySet(
			queries.GetQuerySet(&GenericComment[CommentWithAuthor]{}).WithContext(ctx).Select("*").Limit(rowCount*2),
			defaultSpecificOpts(),
		).WithContext(ctx)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			rows, err := qs.All()
			if err != nil {
				b.Fatal(err)
			}
			if len(rows) != rowCount {
				b.Fatalf("got %d rows, want %d", len(rows), rowCount)
			}
		}
	})

	b.Run("QuerySet_Base_All_100", func(b *testing.B) {
		qs := queries.GetQuerySet(&GenericComment[CommentWithAuthor]{}).WithContext(ctx).Select("*").Limit(rowCount * 2)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			rows, err := qs.All()
			if err != nil {
				b.Fatal(err)
			}
			if len(rows) != rowCount {
				b.Fatalf("got %d rows, want %d", len(rows), rowCount)
			}
		}
	})
}
