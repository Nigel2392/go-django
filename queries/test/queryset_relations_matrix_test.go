//go:build test
// +build test

package queries_test

import (
	"context"
	"slices"
	"testing"

	"github.com/Nigel2392/go-django/djester/quest"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/fields"
	"github.com/Nigel2392/go-django/queries/src/models"
	"github.com/Nigel2392/go-django/src/core/attrs"
)

type QSMatAuthor struct {
	models.Model `table:"qs_mat_authors"`
	ID           int64
	Name         string
	Profile      *QSMatProfile
	Books        *queries.RelRevFK[*QSMatBook]
}

func (a *QSMatAuthor) FieldDefs(ctx context.Context) attrs.Definitions {
	return a.Model.Define(ctx, a,
		attrs.NewField(a, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(a, "Name", &attrs.Config{}),
		attrs.NewField(a, "Profile", &attrs.Config{
			Null:        true,
			Column:      "profile_id",
			RelOneToOne: attrs.Relate(&QSMatProfile{}, "", nil),
		}),
		fields.NewForeignKeyReverseField[*queries.RelRevFK[*QSMatBook]](a, "Books", &fields.FieldConfig{
			ScanTo:    &a.Books,
			IsReverse: true,
		}),
	)
}

type QSMatProfile struct {
	models.Model `table:"qs_mat_profiles"`
	ID           int64
	Bio          string
}

func (p *QSMatProfile) FieldDefs(ctx context.Context) attrs.Definitions {
	return p.Model.Define(ctx, p,
		attrs.NewField(p, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(p, "Bio", &attrs.Config{}),
	)
}

type QSMatBook struct {
	models.Model `table:"qs_mat_books"`
	ID           int64
	Title        string
	Author       *QSMatAuthor
	Tags         *queries.RelM2M[*QSMatTag, *QSMatBookTag]
}

func (b *QSMatBook) FieldDefs(ctx context.Context) attrs.Definitions {
	return b.Model.Define(ctx, b,
		attrs.NewField(b, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(b, "Title", &attrs.Config{}),
		attrs.NewField(b, "Author", &attrs.Config{
			Null:          true,
			Column:        "author_id",
			RelForeignKey: attrs.Relate(&QSMatAuthor{}, "", nil),
			Attributes: map[string]any{
				attrs.AttrReverseAliasKey: "Books",
			},
		}),
		fields.NewManyToManyField[*queries.RelM2M[*QSMatTag, *QSMatBookTag]](b, "Tags", &fields.FieldConfig{
			ScanTo:      &b.Tags,
			ReverseName: "Books",
			Rel: attrs.Relate(&QSMatTag{}, "", &attrs.ThroughModel{
				This:   &QSMatBookTag{},
				Source: "Book",
				Target: "Tag",
			}),
		}),
	)
}

type QSMatTag struct {
	models.Model `table:"qs_mat_tags"`
	ID           int64
	Label        string
	Books        *queries.RelM2M[*QSMatBook, *QSMatBookTag]
}

func (tg *QSMatTag) FieldDefs(ctx context.Context) attrs.Definitions {
	return tg.Model.Define(ctx, tg,
		attrs.NewField(tg, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(tg, "Label", &attrs.Config{}),
		fields.NewManyToManyField[*queries.RelM2M[*QSMatBook, *QSMatBookTag]](tg, "Books", &fields.FieldConfig{
			ScanTo:    &tg.Books,
			IsReverse: true,
		}),
	)
}

type QSMatBookTag struct {
	models.Model `table:"qs_mat_book_tags"`
	ID           int64
	Book         *QSMatBook
	Tag          *QSMatTag
}

func (bt *QSMatBookTag) FieldDefs(ctx context.Context) attrs.Definitions {
	return bt.Model.Define(ctx, bt,
		attrs.NewField(bt, "ID", &attrs.Config{Primary: true, ReadOnly: true}),
		attrs.NewField(bt, "Book", &attrs.Config{
			Column:        "book_id",
			RelForeignKey: attrs.Relate(&QSMatBook{}, "", nil),
		}),
		attrs.NewField(bt, "Tag", &attrs.Config{
			Column:        "tag_id",
			RelForeignKey: attrs.Relate(&QSMatTag{}, "", nil),
		}),
	)
}

func init() {
	tables := quest.Table[*testing.T](nil,
		&QSMatProfile{},
		&QSMatAuthor{},
		&QSMatTag{},
		&QSMatBook{},
		&QSMatBookTag{},
	)
	tables.IfNotExists = true
	tables.Create()
}

type matGraphFixture struct {
	profiles []*QSMatProfile
	authors  []*QSMatAuthor
	books    []*QSMatBook
	tags     []*QSMatTag
}

func seedMatrixGraph(t *testing.T) (context.Context, *matGraphFixture, func()) {
	t.Helper()
	ctx, tx, err := queries.StartTransaction(t.Context())
	if err != nil {
		t.Fatalf("StartTransaction failed: %v", err)
	}

	profiles, err := queries.GetQuerySet(&QSMatProfile{}).WithContext(ctx).BulkCreate([]*QSMatProfile{
		{Bio: "bio-alice"},
		{Bio: "bio-bob"},
	})
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("BulkCreate profiles failed: %v", err)
	}

	// Author 0: has Profile + 2 books (with shared tags)
	// Author 1: has Profile + 1 book (with 0 tags)
	// Author 2: NULL Profile + 0 books (orphan author)
	authors, err := queries.GetQuerySet(&QSMatAuthor{}).WithContext(ctx).BulkCreate([]*QSMatAuthor{
		{Name: "Alice", Profile: profiles[0]},
		{Name: "Bob", Profile: profiles[1]},
		{Name: "NoProfileOrphan", Profile: nil},
	})
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("BulkCreate authors failed: %v", err)
	}

	// Book 0: Alice, tags [go, orm]
	// Book 1: Alice, tags [orm, db]
	// Book 2: Bob, tags [] (0 tags)
	// Book 3: NULL Author, tags [go]
	books, err := queries.GetQuerySet(&QSMatBook{}).WithContext(ctx).BulkCreate([]*QSMatBook{
		{Title: "Book-A1", Author: authors[0]},
		{Title: "Book-A2", Author: authors[0]},
		{Title: "Book-B1", Author: authors[1]},
		{Title: "Book-NoAuthor", Author: nil},
	})
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("BulkCreate books failed: %v", err)
	}

	tags, err := queries.GetQuerySet(&QSMatTag{}).WithContext(ctx).BulkCreate([]*QSMatTag{
		{Label: "go"},
		{Label: "orm"},
		{Label: "db"},
		{Label: "unused"},
	})
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("BulkCreate tags failed: %v", err)
	}

	_, err = queries.GetQuerySet(&QSMatBookTag{}).WithContext(ctx).BulkCreate([]*QSMatBookTag{
		{Book: books[0], Tag: tags[0]},
		{Book: books[0], Tag: tags[1]},
		{Book: books[1], Tag: tags[1]},
		{Book: books[1], Tag: tags[2]},
		{Book: books[3], Tag: tags[0]},
	})
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("BulkCreate book_tags failed: %v", err)
	}

	return ctx, &matGraphFixture{
		profiles: profiles,
		authors:  authors,
		books:    books,
		tags:     tags,
	}, func() { _ = tx.Rollback(ctx) }
}

func TestQuerySet_RelationsMatrix_ForwardFKAndNulls(t *testing.T) {
	ctx, _, cleanup := seedMatrixGraph(t)
	defer cleanup()

	qs := queries.GetQuerySet(&QSMatBook{}).WithContext(ctx).OrderBy("Title")

	strategies := map[string]func() (queries.Rows[*QSMatBook], error){
		"Select_Star": func() (queries.Rows[*QSMatBook], error) {
			return qs.Select("*", "Author.*", "Author.Profile.*").All()
		},
		"SelectRelated": func() (queries.Rows[*QSMatBook], error) {
			return qs.SelectRelated("Author", "Author.Profile").All()
		},
		"Preload": func() (queries.Rows[*QSMatBook], error) {
			return qs.Preload("Author", "Author.Profile").All()
		},
		"Hybrid_SelectAndPreload": func() (queries.Rows[*QSMatBook], error) {
			return qs.Select("*", "Author.*").Preload("Author.Profile").All()
		},
		"OverlappingSelectFields": func() (queries.Rows[*QSMatBook], error) {
			return qs.Select("*", "ID", "Title", "Author.*", "Author.Name", "Author.Profile.*", "Author.Profile.Bio").All()
		},
	}

	type snap struct {
		title   string
		author  string
		profile string
	}
	want := []snap{
		{title: "Book-A1", author: "Alice", profile: "bio-alice"},
		{title: "Book-A2", author: "Alice", profile: "bio-alice"},
		{title: "Book-B1", author: "Bob", profile: "bio-bob"},
		{title: "Book-NoAuthor", author: "", profile: ""},
	}

	for name, run := range strategies {
		t.Run(name, func(t *testing.T) {
			rows, err := run()
			if err != nil {
				t.Fatalf("%s failed: %v", name, err)
			}
			got := make([]snap, 0, len(rows))
			for _, r := range rows {
				s := snap{title: r.Object.Title}
				if r.Object.Author != nil {
					s.author = r.Object.Author.Name
					if r.Object.Author.Profile != nil {
						s.profile = r.Object.Author.Profile.Bio
					}
				}
				got = append(got, s)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s snapshot mismatch:\n got: %+v\nwant: %+v", name, got, want)
			}
		})
	}
}

func TestQuerySet_RelationsMatrix_RevFKAndM2MEquivalence(t *testing.T) {
	ctx, _, cleanup := seedMatrixGraph(t)
	defer cleanup()

	qs := queries.GetQuerySet(&QSMatAuthor{}).WithContext(ctx).OrderBy("Name")

	strategies := map[string]func() (queries.Rows[*QSMatAuthor], error){
		"Select_Deep": func() (queries.Rows[*QSMatAuthor], error) {
			return qs.Select("*", "Profile.*", "Books.*", "Books.Tags.*").All()
		},
		"Preload_Deep": func() (queries.Rows[*QSMatAuthor], error) {
			return qs.Preload("Profile", "Books", "Books.Tags").All()
		},
		"Hybrid_SelectBooks_PreloadTags": func() (queries.Rows[*QSMatAuthor], error) {
			return qs.Select("*", "Profile.*", "Books.*").Preload("Books.Tags").All()
		},
		"Overlapping_Select_Deep": func() (queries.Rows[*QSMatAuthor], error) {
			return qs.Select("*", "Name", "Profile.*", "Books.*", "Books.Title", "Books.Tags.*", "Books.Tags.Label").All()
		},
	}

	type bookSnap struct {
		title string
		tags  []string
	}
	type authorSnap struct {
		name    string
		profile string
		books   []bookSnap
	}

	snapshot := func(rows queries.Rows[*QSMatAuthor]) []authorSnap {
		out := make([]authorSnap, 0, len(rows))
		for _, r := range rows {
			a := authorSnap{name: r.Object.Name}
			if r.Object.Profile != nil {
				a.profile = r.Object.Profile.Bio
			}
			if r.Object.Books != nil {
				for _, b := range r.Object.Books.AsList() {
					bs := bookSnap{title: b.Title}
					if b.Tags != nil {
						for _, tg := range b.Tags.AsList() {
							bs.tags = append(bs.tags, tg.Object.Label)
						}
						slices.Sort(bs.tags)
					}
					a.books = append(a.books, bs)
				}
				slices.SortFunc(a.books, func(x, y bookSnap) int {
					if x.title < y.title {
						return -1
					}
					if x.title > y.title {
						return 1
					}
					return 0
				})
			}
			out = append(out, a)
		}
		return out
	}

	want := []authorSnap{
		{
			name:    "Alice",
			profile: "bio-alice",
			books: []bookSnap{
				{title: "Book-A1", tags: []string{"go", "orm"}},
				{title: "Book-A2", tags: []string{"db", "orm"}},
			},
		},
		{
			name:    "Bob",
			profile: "bio-bob",
			books: []bookSnap{
				{title: "Book-B1", tags: nil},
			},
		},
		{
			name:    "NoProfileOrphan",
			profile: "",
			books:   nil,
		},
	}

	equalAuthorSnaps := func(a, b []authorSnap) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i].name != b[i].name || a[i].profile != b[i].profile || len(a[i].books) != len(b[i].books) {
				return false
			}
			for j := range a[i].books {
				if a[i].books[j].title != b[i].books[j].title || !slices.Equal(a[i].books[j].tags, b[i].books[j].tags) {
					return false
				}
			}
		}
		return true
	}

	for name, run := range strategies {
		t.Run(name, func(t *testing.T) {
			rows, err := run()
			if err != nil {
				t.Fatalf("%s failed: %v", name, err)
			}
			got := snapshot(rows)
			if !equalAuthorSnaps(got, want) {
				t.Errorf("%s mismatch:\n got: %+v\nwant: %+v", name, got, want)
			}
		})
	}
}

func TestQuerySet_RelationsMatrix_M2M2HopDeepEquivalence(t *testing.T) {
	ctx, _, cleanup := seedMatrixGraph(t)
	defer cleanup()

	qs := queries.GetQuerySet(&QSMatBook{}).WithContext(ctx).OrderBy("Title")

	selectRows, err := qs.Select("*", "Tags.*", "Tags.Books.*").All()
	if err != nil {
		t.Fatalf("Select 2-hop M2M failed: %v", err)
	}
	preloadRows, err := qs.Preload("Tags", "Tags.Books").All()
	if err != nil {
		t.Fatalf("Preload 2-hop M2M failed: %v", err)
	}

	normalize := func(rows queries.Rows[*QSMatBook]) map[string]map[string][]string {
		res := make(map[string]map[string][]string, len(rows))
		for _, r := range rows {
			tm := make(map[string][]string)
			if r.Object.Tags != nil {
				for _, tg := range r.Object.Tags.AsList() {
					var linked []string
					if tg.Object.Books != nil {
						for _, b2 := range tg.Object.Books.AsList() {
							linked = append(linked, b2.Object.Title)
						}
						slices.Sort(linked)
					}
					tm[tg.Object.Label] = linked
				}
			}
			res[r.Object.Title] = tm
		}
		return res
	}

	gotSelect := normalize(selectRows)
	gotPreload := normalize(preloadRows)

	if len(gotSelect) != len(gotPreload) {
		t.Fatalf("book count mismatch: Select=%d Preload=%d", len(gotSelect), len(gotPreload))
	}
	for title, wantTags := range gotPreload {
		selTags, ok := gotSelect[title]
		if !ok {
			t.Fatalf("Select missing book %q", title)
		}
		if len(selTags) != len(wantTags) {
			t.Errorf("book %q tag count mismatch: Select=%v Preload=%v", title, selTags, wantTags)
			continue
		}
		for tagLabel, wantBooks := range wantTags {
			if !slices.Equal(selTags[tagLabel], wantBooks) {
				t.Errorf("book %q -> tag %q reverse books mismatch: Select=%v Preload=%v",
					title, tagLabel, selTags[tagLabel], wantBooks)
			}
		}
	}
}
