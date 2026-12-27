package queries

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/Nigel2392/go-django/queries/src/expr"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
	"github.com/Nigel2392/versatile/scan"
)

type mockSQLRows struct {
	data   [][]any
	idx    int
	closed bool
}

func (m *mockSQLRows) Next() bool {
	m.idx++
	return m.idx <= len(m.data)
}

func (m *mockSQLRows) Scan(dest ...any) error {
	row := m.data[m.idx-1]
	if len(dest) != len(row) {
		return fmt.Errorf("mockSQLRows: expected %d dests, got %d", len(row), len(dest))
	}
	for i, d := range dest {
		val := row[i]
		switch p := d.(type) {
		case *any:
			*p = val
		case sql.Scanner:
			if err := p.Scan(val); err != nil {
				return err
			}
		default:
			if _, err := scan.Scan(&d, val, scan.SF_DEFAULT|scan.SF_COPY); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *mockSQLRows) Close() error               { m.closed = true; return nil }
func (m *mockSQLRows) Err() error                 { return nil }
func (m *mockSQLRows) Columns() ([]string, error) { return nil, nil }
func (m *mockSQLRows) NextResultSet() bool        { return false }

type mockSQLRow struct {
	row []any
}

func (m *mockSQLRow) Err() error { return nil }
func (m *mockSQLRow) Scan(dest ...any) error {
	mr := &mockSQLRows{data: [][]any{m.row}, idx: 1}
	return mr.Scan(dest...)
}

type scanTestAuthor struct {
	ID    uint64
	Name  string
	Books *RelRevFK[*scanTestBook]
}

func (a *scanTestAuthor) FieldDefs(ctx context.Context) attrs.Definitions {
	return scanTestAuthorSchema.Bind(ctx, a)
}

type scanTestBook struct {
	ID     uint64
	Title  string
	Author *scanTestAuthor
}

func (b *scanTestBook) FieldDefs(ctx context.Context) attrs.Definitions {
	return scanTestBookSchema.Bind(ctx, b)
}

type scanTestTag struct {
	ID   uint64
	Name string
}

func (t *scanTestTag) FieldDefs(ctx context.Context) attrs.Definitions {
	return scanTestTagSchema.Bind(ctx, t)
}

type scanTestBookTag struct {
	ID     uint64
	BookID uint64
	TagID  uint64
}

func (bt *scanTestBookTag) FieldDefs(ctx context.Context) attrs.Definitions {
	return scanTestBookTagSchema.Bind(ctx, bt)
}

type scanTestArticle struct {
	ID    uint64
	Title string
	Tags  *RelM2M[*scanTestTag, *scanTestBookTag]
}

func (a *scanTestArticle) FieldDefs(ctx context.Context) attrs.Definitions {
	return scanTestArticleSchema.Bind(ctx, a)
}

var (
	scanTestAuthorSchema = &fattrs.Schema[*scanTestAuthor]{
		TableName: "scan_test_author",
		Make: func(s *fattrs.Setup[*scanTestAuthor], m *scanTestAuthor) {
			s.Field(&m.ID, fattrs.Config[*scanTestAuthor, uint64]{Primary: true})
			s.Field(&m.Name)
			s.Field(&m.Books)
		},
	}

	scanTestBookSchema = &fattrs.Schema[*scanTestBook]{
		TableName: "scan_test_book",
		Make: func(s *fattrs.Setup[*scanTestBook], m *scanTestBook) {
			s.Field(&m.ID, fattrs.Config[*scanTestBook, uint64]{Primary: true})
			s.Field(&m.Title)
			s.ForeignKey(&m.Author, scanTestAuthorSchema, fattrs.Config[*scanTestBook, *scanTestAuthor]{
				Column: "author_id",
				Attributes: map[string]any{
					attrs.AttrReverseAliasKey: "Books",
				},
			})
		},
	}

	scanTestTagSchema = &fattrs.Schema[*scanTestTag]{
		TableName: "scan_test_tag",
		Make: func(s *fattrs.Setup[*scanTestTag], m *scanTestTag) {
			s.Field(&m.ID, fattrs.Config[*scanTestTag, uint64]{Primary: true})
			s.Field(&m.Name)
		},
	}

	scanTestBookTagSchema = &fattrs.Schema[*scanTestBookTag]{
		TableName: "scan_test_book_tag",
		Make: func(s *fattrs.Setup[*scanTestBookTag], m *scanTestBookTag) {
			s.Field(&m.ID, fattrs.Config[*scanTestBookTag, uint64]{Primary: true})
			s.Field(&m.BookID, fattrs.Config[*scanTestBookTag, uint64]{Column: "book_id"})
			s.Field(&m.TagID, fattrs.Config[*scanTestBookTag, uint64]{Column: "tag_id"})
		},
	}

	scanTestArticleSchema = &fattrs.Schema[*scanTestArticle]{
		TableName: "scan_test_article",
		Make: func(s *fattrs.Setup[*scanTestArticle], m *scanTestArticle) {
			s.Field(&m.ID, fattrs.Config[*scanTestArticle, uint64]{Primary: true})
			s.Field(&m.Title)
			s.ManyToMany(&m.Tags, scanTestTagSchema, scanTestBookTagSchema, "BookID", "TagID", fattrs.Config[*scanTestArticle, *RelM2M[*scanTestTag, *scanTestBookTag]]{
				Attributes: map[string]any{
					attrs.AttrReverseAliasKey: "Articles",
				},
			})
		},
	}
)

func init() {
	attrs.RegisterModel(&scanTestAuthor{})
	attrs.RegisterModel(&scanTestBook{})
	attrs.RegisterModel(&scanTestTag{})
	attrs.RegisterModel(&scanTestBookTag{})
	attrs.RegisterModel(&scanTestArticle{})
}

func TestScanner_PathA_Flat(t *testing.T) {
	authorMeta := attrs.GetModelMeta(&scanTestAuthor{})
	idF, _ := authorMeta.Definitions().Field("ID")
	nameF, _ := authorMeta.Definitions().Field("Name")

	sc := NewScanner[*scanTestAuthor](&scanTestAuthor{}, []*FieldInfo[attrs.FieldDefinition]{{
		Model:  &scanTestAuthor{},
		Fields: []attrs.FieldDefinition{idF, nameF},
	}})

	if len(sc.nodes) != 1 || len(sc.rootSlowCols) != 0 {
		t.Fatalf("expected 1 flat direct node with 0 slow cols, got nodes=%d slow=%d", len(sc.nodes), len(sc.rootSlowCols))
	}

	rows := &mockSQLRows{data: [][]any{
		{int64(1), "Alice"},
		{int64(2), "Bob"},
	}}
	var out []*scanTestAuthor
	if err := sc.Scan(rows, &out); err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if !rows.closed {
		t.Fatalf("expected rows to be closed")
	}
	if len(out) != 2 || out[0].ID != 1 || out[0].Name != "Alice" || out[1].ID != 2 || out[1].Name != "Bob" {
		t.Fatalf("unexpected flat scan output: %+v", out)
	}

	// Typed ScanRows helper (zero reflect)
	rows2 := &mockSQLRows{data: [][]any{{int64(10), "Carol"}}}
	var out2 []*scanTestAuthor
	if err := sc.ScanRows(context.Background(), rows2, &out2); err != nil {
		t.Fatalf("ScanRows failed: %v", err)
	}
	if len(out2) != 1 || out2[0].ID != 10 || out2[0].Name != "Carol" {
		t.Fatalf("unexpected ScanRows output: %+v", out2)
	}

	// Map destination
	rows3 := &mockSQLRows{data: [][]any{{int64(5), "Dave"}, {int64(6), "Eve"}}}
	var outMap map[uint64]*scanTestAuthor
	if err := sc.Scan(rows3, &outMap); err != nil {
		t.Fatalf("Scan map failed: %v", err)
	}
	if len(outMap) != 2 || outMap[5].Name != "Dave" || outMap[6].Name != "Eve" {
		t.Fatalf("unexpected map output: %+v", outMap)
	}

	// Single SQLRow
	var single scanTestAuthor
	if err := sc.Scan(&mockSQLRow{row: []any{int64(7), "Frank"}}, &single); err != nil {
		t.Fatalf("ScanRow failed: %v", err)
	}
	if single.ID != 7 || single.Name != "Frank" {
		t.Fatalf("unexpected single row: %+v", single)
	}
}

type scanTestVirtual struct {
	attrs.Field
	value any
}

func (f *scanTestVirtual) SQL([]string, *expr.ExpressionInfo) (string, []any) { return "", nil }
func (f *scanTestVirtual) Scan(v any) error {
	f.value = v
	return nil
}

func TestScanner_MixedFlatColumns(t *testing.T) {
	defs := attrs.GetModelMeta(&scanTestBook{}).Definitions()
	id, _ := defs.Field("ID")
	title, _ := defs.Field("Title")
	author, _ := defs.Field("Author")
	virtual := &scanTestVirtual{}
	sc := NewScanner[attrs.Definer](nil, []*FieldInfo[attrs.FieldDefinition]{
		{Model: &scanTestBook{}, Fields: []attrs.FieldDefinition{id, author}},
		{Fields: []attrs.FieldDefinition{virtual}},
		{Model: &scanTestBook{}, Fields: []attrs.FieldDefinition{title}},
	})

	var book scanTestBook
	if err := sc.Scan(&mockSQLRow{row: []any{int64(1), int64(7), "extra", "First"}}, &book); err != nil {
		t.Fatal(err)
	}
	if book.ID != 1 || book.Author == nil || book.Author.ID != 7 || virtual.value != "extra" || book.Title != "First" {
		t.Fatalf("unexpected book %+v, virtual %v", book, virtual.value)
	}

	var books []attrs.Definer
	rows := &mockSQLRows{data: [][]any{{int64(2), nil, "next", "Second"}}}
	if err := sc.ScanRows(context.Background(), rows, &books); err != nil {
		t.Fatal(err)
	}
	if len(books) != 1 || virtual.value != "next" {
		t.Fatalf("got %d books, virtual %v", len(books), virtual.value)
	}
	if got := books[0].(*scanTestBook); got.ID != 2 || got.Author != nil || got.Title != "Second" {
		t.Fatalf("unexpected book %+v", got)
	}
}

func TestScanner_PathB_SingleJoinWithLeftJoinNull(t *testing.T) {
	bookMeta := attrs.GetModelMeta(&scanTestBook{})
	authorMeta := attrs.GetModelMeta(&scanTestAuthor{})

	bID, _ := bookMeta.Definitions().Field("ID")
	bTitle, _ := bookMeta.Definitions().Field("Title")
	bAuthor, _ := bookMeta.Definitions().Field("Author")
	aID, _ := authorMeta.Definitions().Field("ID")
	aName, _ := authorMeta.Definitions().Field("Name")

	sc := NewScanner[*scanTestBook](&scanTestBook{}, []*FieldInfo[attrs.FieldDefinition]{
		{
			Model:  &scanTestBook{},
			Fields: []attrs.FieldDefinition{bID, bTitle},
		},
		{
			SourceField: bAuthor,
			Model:       &scanTestAuthor{},
			RelType:     attrs.RelManyToOne,
			Chain:       []string{"Author"},
			Fields:      []attrs.FieldDefinition{aID, aName},
		},
	})

	if sc.hasMultiRelations || len(sc.nodes) != 2 {
		t.Fatalf("expected Path B (2 nodes, !hasMultiRelations), got nodes=%d multi=%v", len(sc.nodes), sc.hasMultiRelations)
	}

	rows := &mockSQLRows{data: [][]any{
		{int64(1), "Book 1", int64(10), "Author 10"},
		{int64(2), "Orphan Book", nil, nil}, // LEFT JOIN NULL!
	}}
	var books []*scanTestBook
	if err := sc.ScanRows(context.Background(), rows, &books); err != nil {
		t.Fatalf("ScanRows Path B failed: %v", err)
	}
	if len(books) != 2 {
		t.Fatalf("expected 2 books, got %d", len(books))
	}
	if books[0].Author == nil || books[0].Author.ID != 10 || books[0].Author.Name != "Author 10" {
		t.Fatalf("expected book[0].Author = {10, Author 10}, got %+v", books[0].Author)
	}
	if books[1].Author != nil {
		t.Fatalf("expected book[1].Author == nil on LEFT JOIN NULL, got %+v", books[1].Author)
	}

	var single scanTestBook
	if err := sc.Scan(&mockSQLRow{row: rows.data[0]}, &single); err != nil {
		t.Fatal(err)
	}
	if single.ID != 1 || single.Title != "Book 1" || single.Author == nil || single.Author.Name != "Author 10" {
		t.Fatalf("unexpected single joined book %+v", single)
	}
}

func TestScanner_PathC_OneToManyAndM2MThroughTree(t *testing.T) {
	// 1. OneToMany: Author + Books (with duplicate root rows & NULL book row)
	authorMeta := attrs.GetModelMeta(&scanTestAuthor{})
	bookMeta := attrs.GetModelMeta(&scanTestBook{})

	aID, _ := authorMeta.Definitions().Field("ID")
	aName, _ := authorMeta.Definitions().Field("Name")
	aBooks, _ := authorMeta.Definitions().Field("Books")
	bID, _ := bookMeta.Definitions().Field("ID")
	bTitle, _ := bookMeta.Definitions().Field("Title")

	sc1N := NewScanner[*scanTestAuthor](&scanTestAuthor{}, []*FieldInfo[attrs.FieldDefinition]{
		{
			Model:  &scanTestAuthor{},
			Fields: []attrs.FieldDefinition{aID, aName},
		},
		{
			SourceField: aBooks,
			Model:       &scanTestBook{},
			RelType:     attrs.RelOneToMany,
			Chain:       []string{"Books"},
			Fields:      []attrs.FieldDefinition{bID, bTitle},
		},
	})

	rows1N := &mockSQLRows{data: [][]any{
		{int64(1), "Alice", int64(101), "Book A"},
		{int64(1), "Alice", int64(102), "Book B"},
		{int64(2), "Bob", nil, nil},
	}}
	var authors []*scanTestAuthor
	if err := sc1N.ScanRows(context.Background(), rows1N, &authors); err != nil {
		t.Fatalf("ScanRows 1:N failed: %v", err)
	}
	if len(authors) != 2 {
		t.Fatalf("expected 2 deduplicated authors, got %d", len(authors))
	}
	if got := authors[0].Books.AsList(); len(got) != 2 || got[0].ID != 101 || got[1].ID != 102 {
		t.Fatalf("unexpected Alice books: %+v", got)
	}
	if got := authors[1].Books.AsList(); len(got) != 0 {
		t.Fatalf("expected 0 books for Bob, got %+v", got)
	}

	// 2. ManyToMany with Through: Article + BookTag (through) + Tag
	artMeta := attrs.GetModelMeta(&scanTestArticle{})
	tagMeta := attrs.GetModelMeta(&scanTestTag{})
	btMeta := attrs.GetModelMeta(&scanTestBookTag{})

	artID, _ := artMeta.Definitions().Field("ID")
	artTitle, _ := artMeta.Definitions().Field("Title")
	artTags, _ := artMeta.Definitions().Field("Tags")
	tID, _ := tagMeta.Definitions().Field("ID")
	tName, _ := tagMeta.Definitions().Field("Name")
	btID, _ := btMeta.Definitions().Field("ID")
	btBook, _ := btMeta.Definitions().Field("BookID")
	btTag, _ := btMeta.Definitions().Field("TagID")

	scM2M := NewScanner[*scanTestArticle](&scanTestArticle{}, []*FieldInfo[attrs.FieldDefinition]{
		{
			Model:  &scanTestArticle{},
			Fields: []attrs.FieldDefinition{artID, artTitle},
		},
		{
			SourceField: artTags,
			Model:       &scanTestTag{},
			RelType:     attrs.RelManyToMany,
			Chain:       []string{"Tags"},
			Through: &FieldInfo[attrs.FieldDefinition]{
				Model:  &scanTestBookTag{},
				Fields: []attrs.FieldDefinition{btID, btBook, btTag},
			},
			Fields: []attrs.FieldDefinition{tID, tName},
		},
	})

	rowsM2M := &mockSQLRows{data: [][]any{
		{int64(1), "Post 1", int64(500), int64(1), int64(10), int64(10), "go"},
		{int64(1), "Post 1", int64(501), int64(1), int64(11), int64(11), "orm"},
	}}
	var articles []*scanTestArticle
	if err := scM2M.ScanRows(context.Background(), rowsM2M, &articles); err != nil {
		t.Fatalf("ScanRows M2M failed: %v", err)
	}
	if len(articles) != 1 {
		t.Fatalf("expected 1 article, got %d", len(articles))
	}
	tagList := articles[0].Tags.AsList()
	if len(tagList) != 2 || tagList[0].Object.Name != "go" || tagList[0].ThroughObject.ID != 500 || tagList[1].Object.Name != "orm" || tagList[1].ThroughObject.ID != 501 {
		t.Fatalf("unexpected M2M tags: %+v", tagList)
	}
}

func TestPreloadScannerThroughKeys(t *testing.T) {
	tag := attrs.GetModelMeta(&scanTestTag{}).Definitions()
	link := attrs.GetModelMeta(&scanTestBookTag{}).Definitions()
	id, _ := tag.Field("ID")
	name, _ := tag.Field("Name")
	bookID, _ := link.Field("BookID")
	tagID, _ := link.Field("TagID")
	linkID, _ := link.Field("ID")

	// Through fields precede the target, but their order within the SELECT can vary.
	fields := []*FieldInfo[attrs.FieldDefinition]{{
		Model:  &scanTestTag{},
		Fields: []attrs.FieldDefinition{name, id},
		Through: &FieldInfo[attrs.FieldDefinition]{
			Model:  &scanTestBookTag{},
			Fields: []attrs.FieldDefinition{tagID, linkID, bookID},
		},
	}}
	sc := newPreloadScanner(&scanTestTag{}, fields, "BookID", "TagID")
	if sc == nil {
		t.Fatal("expected a direct preload scanner")
	}

	rows := &mockSQLRows{data: [][]any{
		{int64(10), int64(500), int64(1), "go", int64(10)},
		{int64(10), int64(501), int64(2), "go", int64(10)},
	}}
	var links []*rowNode
	err := sc.scanPreloadRows(t.Context(), rows, func(parent any, child *rowNode) error {
		if parent != uint64(len(links)+1) || child.pk != uint64(10) {
			t.Fatalf("unexpected normalized keys %T(%v) -> %T(%v)", parent, parent, child.pk, child.pk)
		}
		if child.defs != nil || child.throughDefs != nil {
			t.Fatal("direct columns should not bind field definitions")
		}
		links = append(links, child)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !rows.closed || len(links) != 2 || links[0].obj == links[1].obj {
		t.Fatalf("expected two distinct targets and closed rows, got %d links, closed=%v", len(links), rows.closed)
	}
	for i, child := range links {
		got := child.through.(*scanTestBookTag)
		if got.ID != uint64(500+i) || got.BookID != uint64(i+1) || got.TagID != 10 || child.obj.(*scanTestTag).Name != "go" {
			t.Fatalf("unexpected link %+v to %+v", got, child.obj)
		}
	}
}

func TestPreloadScannerStopsOnAttachmentError(t *testing.T) {
	defs := attrs.GetModelMeta(&scanTestBook{}).Definitions()
	id, _ := defs.Field("ID")
	author, _ := defs.Field("Author")
	fields := []*FieldInfo[attrs.FieldDefinition]{{
		Model:  &scanTestBook{},
		Fields: []attrs.FieldDefinition{id, author},
	}}
	sc := newPreloadScanner(&scanTestBook{}, fields, "Author", "ID")
	if sc == nil {
		t.Fatal("expected a preload scanner with a bound foreign key")
	}
	rows := &mockSQLRows{data: [][]any{{int64(1), int64(7)}, {int64(2), int64(8)}}}
	want := fmt.Errorf("attachment failed")
	err := sc.scanPreloadRows(t.Context(), rows, func(parent any, child *rowNode) error {
		if parent != uint64(7) || child.pk != uint64(1) || child.obj.(*scanTestBook).Author.ID != 7 {
			t.Fatalf("unexpected book %+v for parent %v", child.obj, parent)
		}
		return want
	})
	if err != want || !rows.closed || rows.idx != 1 {
		t.Fatalf("expected immediate stop, got err=%v closed=%v rows=%d", err, rows.closed, rows.idx)
	}
}
