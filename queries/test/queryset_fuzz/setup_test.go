//go:build test
// +build test

package queryset_fuzz_test

import (
	"context"
	"io"
	"os"
	"testing"

	"github.com/Nigel2392/go-django/djester/quest"
	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/fields"
	"github.com/Nigel2392/go-django/queries/src/models"
	django "github.com/Nigel2392/go-django/src"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/logger"
)

type FuzzItem struct {
	models.Model `table:"qs_fuzz_items"`
	ID           int64
	Title        string
	Group        string
	Score        int64
	Active       bool
	Note         *string
}

func (f *FuzzItem) FieldDefs(ctx context.Context) attrs.Definitions {
	return f.Model.Define(ctx, f,
		attrs.NewField(f, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(f, "Title", &attrs.Config{}),
		attrs.NewField(f, "Group", &attrs.Config{Column: "group_name"}),
		attrs.NewField(f, "Score", &attrs.Config{}),
		attrs.NewField(f, "Active", &attrs.Config{}),
		attrs.NewField(f, "Note", &attrs.Config{Null: true}),
	)
}

type FuzzCRUDItem struct {
	models.Model `table:"qs_fuzz_crud_items"`
	ID           int64
	Name         string
	Payload      string
	Count        int64
	Flag         bool
	Tag          *string
}

func (f *FuzzCRUDItem) FieldDefs(ctx context.Context) attrs.Definitions {
	return f.Model.Define(ctx, f,
		attrs.NewField(f, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(f, "Name", &attrs.Config{}),
		attrs.NewField(f, "Payload", &attrs.Config{}),
		attrs.NewField(f, "Count", &attrs.Config{}),
		attrs.NewField(f, "Flag", &attrs.Config{}),
		attrs.NewField(f, "Tag", &attrs.Config{Null: true}),
	)
}

type FuzzProfile struct {
	models.Model `table:"qs_fuzz_profiles"`
	ID           int64
	Bio          string
}

func (p *FuzzProfile) FieldDefs(ctx context.Context) attrs.Definitions {
	return p.Model.Define(ctx, p,
		attrs.NewField(p, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(p, "Bio", &attrs.Config{}),
	)
}

type FuzzAuthor struct {
	models.Model `table:"qs_fuzz_authors"`
	ID           int64
	Name         string
	Profile      *FuzzProfile
	Books        *queries.RelRevFK[*FuzzBook]
}

func (a *FuzzAuthor) FieldDefs(ctx context.Context) attrs.Definitions {
	return a.Model.Define(ctx, a,
		attrs.NewField(a, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(a, "Name", &attrs.Config{}),
		attrs.NewField(a, "Profile", &attrs.Config{
			Null:        true,
			Column:      "profile_id",
			RelOneToOne: attrs.Relate(&FuzzProfile{}, "", nil),
		}),
		fields.NewForeignKeyReverseField[*queries.RelRevFK[*FuzzBook]](a, "Books", &fields.FieldConfig{
			ScanTo:    &a.Books,
			IsReverse: true,
		}),
	)
}

type FuzzBook struct {
	models.Model `table:"qs_fuzz_books"`
	ID           int64
	Title        string
	Rating       int64
	Author       *FuzzAuthor
	Tags         *queries.RelM2M[*FuzzTag, *FuzzBookTag]
}

func (b *FuzzBook) FieldDefs(ctx context.Context) attrs.Definitions {
	return b.Model.Define(ctx, b,
		attrs.NewField(b, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(b, "Title", &attrs.Config{}),
		attrs.NewField(b, "Rating", &attrs.Config{}),
		attrs.NewField(b, "Author", &attrs.Config{
			Null:          true,
			Column:        "author_id",
			RelForeignKey: attrs.Relate(&FuzzAuthor{}, "", nil),
			Attributes: map[string]any{
				attrs.AttrReverseAliasKey: "Books",
			},
		}),
		fields.NewManyToManyField[*queries.RelM2M[*FuzzTag, *FuzzBookTag]](b, "Tags", &fields.FieldConfig{
			ScanTo:      &b.Tags,
			ReverseName: "Books",
			Rel: attrs.Relate(&FuzzTag{}, "", &attrs.ThroughModel{
				This:   &FuzzBookTag{},
				Source: "Book",
				Target: "Tag",
			}),
		}),
	)
}

type FuzzTag struct {
	models.Model `table:"qs_fuzz_tags"`
	ID           int64
	Label        string
	Books        *queries.RelM2M[*FuzzBook, *FuzzBookTag]
}

func (tg *FuzzTag) FieldDefs(ctx context.Context) attrs.Definitions {
	return tg.Model.Define(ctx, tg,
		attrs.NewField(tg, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(tg, "Label", &attrs.Config{}),
		fields.NewManyToManyField[*queries.RelM2M[*FuzzBook, *FuzzBookTag]](tg, "Books", &fields.FieldConfig{
			ScanTo:    &tg.Books,
			IsReverse: true,
		}),
	)
}

type FuzzBookTag struct {
	models.Model `table:"qs_fuzz_book_tags"`
	ID           int64
	Book         *FuzzBook
	Tag          *FuzzTag
}

func (bt *FuzzBookTag) FieldDefs(ctx context.Context) attrs.Definitions {
	return bt.Model.Define(ctx, bt,
		attrs.NewField(bt, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(bt, "Book", &attrs.Config{
			Column:        "book_id",
			RelForeignKey: attrs.Relate(&FuzzBook{}, "", nil),
		}),
		attrs.NewField(bt, "Tag", &attrs.Config{
			Column:        "tag_id",
			RelForeignKey: attrs.Relate(&FuzzTag{}, "", nil),
		}),
	)
}

var (
	seededFuzzItems []*FuzzItem
)

func strPtr(s string) *string { return &s }

func TestMain(m *testing.M) {
	_, db := testdb.Open()

	logger.Setup(&logger.Logger{
		Level:       logger.ERR,
		OutputDebug: io.Discard,
		OutputInfo:  io.Discard,
		OutputWarn:  io.Discard,
		OutputError: io.Discard,
	})

	django.App(django.Configure(map[string]any{
		django.APPVAR_DATABASE: db,
	}))

	queries.QUERYSET_USE_CACHE_DEFAULT = false

	tables := quest.Table[*testing.T](nil,
		&FuzzItem{},
		&FuzzCRUDItem{},
		&FuzzProfile{},
		&FuzzAuthor{},
		&FuzzTag{},
		&FuzzBook{},
		&FuzzBookTag{},
	)
	tables.IfNotExists = true
	tables.Create()

	seedFixedData()

	os.Exit(m.Run())
}

func seedFixedData() {
	// Clean any pre-existing rows when running against persistent local DBs.
	_, _ = queries.GetQuerySet(&FuzzBookTag{}).Delete()
	_, _ = queries.GetQuerySet(&FuzzBook{}).Delete()
	_, _ = queries.GetQuerySet(&FuzzTag{}).Delete()
	_, _ = queries.GetQuerySet(&FuzzAuthor{}).Delete()
	_, _ = queries.GetQuerySet(&FuzzProfile{}).Delete()
	_, _ = queries.GetQuerySet(&FuzzItem{}).Delete()
	_, _ = queries.GetQuerySet(&FuzzCRUDItem{}).Delete()

	items := []*FuzzItem{
		{Title: "alpha", Group: "g1", Score: -100, Active: true, Note: strPtr("first")},
		{Title: "Alpha", Group: "g1", Score: -10, Active: false, Note: nil},
		{Title: "beta_1", Group: "g1", Score: 0, Active: true, Note: strPtr("under_score")},
		{Title: "betaX1", Group: "g1", Score: 0, Active: false, Note: strPtr("no_match")},
		{Title: "100% pure", Group: "g2", Score: 1, Active: true, Note: strPtr("pct%")},
		{Title: "1000 pure", Group: "g2", Score: 2, Active: true, Note: nil},
		{Title: `path\to\file`, Group: "g2", Score: 5, Active: false, Note: strPtr(`back\slash`)},
		{Title: `a\%b\_c`, Group: "g2", Score: 10, Active: true, Note: strPtr(`combo`)},
		{Title: `a%b_c`, Group: "g2", Score: 10, Active: false, Note: strPtr(`raw_wild`)},
		{Title: "O'Reilly", Group: "g3", Score: 25, Active: true, Note: strPtr(`"quoted"`)},
		{Title: "'; DROP TABLE qs_fuzz_items; --", Group: "g3", Score: 50, Active: false, Note: strPtr("sqli")},
		{Title: "what? $1 $2?", Group: "g3", Score: 100, Active: true, Note: strPtr("")},
		{Title: "", Group: "g3", Score: 100, Active: false, Note: nil},
		{Title: "gamma", Group: "g4", Score: 250, Active: true, Note: strPtr("dup")},
		{Title: "gamma", Group: "g4", Score: 250, Active: true, Note: strPtr("dup")},
		{Title: "delta", Group: "g4", Score: 999, Active: false, Note: nil},
	}

	var err error
	seededFuzzItems, err = queries.GetQuerySet(&FuzzItem{}).BulkCreate(items)
	if err != nil {
		panic(err)
	}

	profiles, err := queries.GetQuerySet(&FuzzProfile{}).BulkCreate([]*FuzzProfile{
		{Bio: "bio-1"},
		{Bio: "bio-2"},
		{Bio: "bio-3"},
	})
	if err != nil {
		panic(err)
	}

	authors, err := queries.GetQuerySet(&FuzzAuthor{}).BulkCreate([]*FuzzAuthor{
		{Name: "Alice", Profile: profiles[0]},
		{Name: "Bob", Profile: profiles[1]},
		{Name: "Carol", Profile: nil},       // NULL O2O
		{Name: "EmptyAuthor", Profile: profiles[2]}, // 0 books
	})
	if err != nil {
		panic(err)
	}

	books, err := queries.GetQuerySet(&FuzzBook{}).BulkCreate([]*FuzzBook{
		{Title: "B1", Rating: 5, Author: authors[0]},
		{Title: "B2", Rating: 3, Author: authors[0]},
		{Title: "B3", Rating: 4, Author: authors[1]},
		{Title: "B4-NoTags", Rating: 1, Author: authors[2]},
		{Title: "B5-NoAuthor", Rating: 2, Author: nil}, // NULL FK
	})
	if err != nil {
		panic(err)
	}

	tags, err := queries.GetQuerySet(&FuzzTag{}).BulkCreate([]*FuzzTag{
		{Label: "go"},
		{Label: "sql"},
		{Label: "fuzz"},
		{Label: "orphan-tag"},
	})
	if err != nil {
		panic(err)
	}

	_, err = queries.GetQuerySet(&FuzzBookTag{}).BulkCreate([]*FuzzBookTag{
		{Book: books[0], Tag: tags[0]},
		{Book: books[0], Tag: tags[1]},
		{Book: books[1], Tag: tags[1]},
		{Book: books[1], Tag: tags[2]},
		{Book: books[2], Tag: tags[0]},
		{Book: books[4], Tag: tags[2]},
	})
	if err != nil {
		panic(err)
	}
}
