package fattrs_test

import (
	"context"
	"testing"

	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/Nigel2392/go-django/src/core/attrs/fattrs"
)

type relTestAuthor struct {
	ID   uint64
	Name string
}

func (a *relTestAuthor) FieldDefs(ctx context.Context) attrs.Definitions {
	return relTestAuthorSchema.Bind(ctx, a)
}

type relTestBook struct {
	ID     uint64
	Title  string
	Author *relTestAuthor
}

func (b *relTestBook) FieldDefs(ctx context.Context) attrs.Definitions {
	return relTestBookSchema.Bind(ctx, b)
}

type relTestProfile struct {
	ID     uint64
	Bio    string
	Author *relTestAuthor
}

func (p *relTestProfile) FieldDefs(ctx context.Context) attrs.Definitions {
	return relTestProfileSchema.Bind(ctx, p)
}

type relTestTag struct {
	ID   uint64
	Name string
}

func (t *relTestTag) FieldDefs(ctx context.Context) attrs.Definitions {
	return relTestTagSchema.Bind(ctx, t)
}

type relTestBookTag struct {
	ID     uint64
	BookID uint64
	TagID  uint64
}

func (bt *relTestBookTag) FieldDefs(ctx context.Context) attrs.Definitions {
	return relTestBookTagSchema.Bind(ctx, bt)
}

type relTestTaggedBook struct {
	ID    uint64
	Title string
	Tags  []*relTestTag
}

func (b *relTestTaggedBook) FieldDefs(ctx context.Context) attrs.Definitions {
	return relTestTaggedBookSchema.Bind(ctx, b)
}

var (
	relTestAuthorSchema = &fattrs.Schema[*relTestAuthor]{
		TableName: "rel_test_author",
		Make: func(s *fattrs.Setup[*relTestAuthor], m *relTestAuthor) {
			s.Field(&m.ID, fattrs.Config[*relTestAuthor, uint64]{Primary: true})
			s.Field(&m.Name)
		},
	}

	relTestBookSchema = &fattrs.Schema[*relTestBook]{
		TableName: "rel_test_book",
		Make: func(s *fattrs.Setup[*relTestBook], m *relTestBook) {
			s.Field(&m.ID, fattrs.Config[*relTestBook, uint64]{Primary: true})
			s.Field(&m.Title)
			s.ForeignKey(&m.Author, relTestAuthorSchema, fattrs.Config[*relTestBook, *relTestAuthor]{
				Column: "author_id",
				Attributes: map[string]any{
					attrs.AttrReverseAliasKey: "Books",
				},
			})
		},
	}

	relTestProfileSchema = &fattrs.Schema[*relTestProfile]{
		TableName: "rel_test_profile",
		Make: func(s *fattrs.Setup[*relTestProfile], m *relTestProfile) {
			s.Field(&m.ID, fattrs.Config[*relTestProfile, uint64]{Primary: true})
			s.Field(&m.Bio)
			s.OneToOne(&m.Author, relTestAuthorSchema, fattrs.Config[*relTestProfile, *relTestAuthor]{
				Column: "author_id",
				Attributes: map[string]any{
					attrs.AttrReverseAliasKey: "Profile",
				},
			})
		},
	}

	relTestTagSchema = &fattrs.Schema[*relTestTag]{
		TableName: "rel_test_tag",
		Make: func(s *fattrs.Setup[*relTestTag], m *relTestTag) {
			s.Field(&m.ID, fattrs.Config[*relTestTag, uint64]{Primary: true})
			s.Field(&m.Name)
		},
	}

	relTestBookTagSchema = &fattrs.Schema[*relTestBookTag]{
		TableName: "rel_test_book_tag",
		Make: func(s *fattrs.Setup[*relTestBookTag], m *relTestBookTag) {
			s.Field(&m.ID, fattrs.Config[*relTestBookTag, uint64]{Primary: true})
			s.Field(&m.BookID, fattrs.Config[*relTestBookTag, uint64]{Column: "book_id"})
			s.Field(&m.TagID, fattrs.Config[*relTestBookTag, uint64]{Column: "tag_id"})
		},
	}

	relTestTaggedBookSchema = &fattrs.Schema[*relTestTaggedBook]{
		TableName: "rel_test_tagged_book",
		Make: func(s *fattrs.Setup[*relTestTaggedBook], m *relTestTaggedBook) {
			s.Field(&m.ID, fattrs.Config[*relTestTaggedBook, uint64]{Primary: true})
			s.Field(&m.Title)
			s.ManyToMany(&m.Tags, relTestTagSchema, relTestBookTagSchema, "BookID", "TagID", fattrs.Config[*relTestTaggedBook, []*relTestTag]{
				Attributes: map[string]any{
					attrs.AttrReverseAliasKey: "TaggedBooks",
				},
			})
		},
	}
)

func TestSchemaRelations_ForwardReverseAndWalk(t *testing.T) {
	// Ensure schemas bind cleanly without recursion.
	_ = relTestBookSchema.Table()
	_ = relTestProfileSchema.Table()
	_ = relTestTaggedBookSchema.Table()

	// Forward FK: Book -> Author
	fkFwd, ok := relTestBookSchema.Relation("Author")
	if !ok {
		t.Fatalf("expected Author relation on relTestBookSchema")
	}
	if fkFwd.Type != attrs.RelManyToOne || fkFwd.IsReverse || fkFwd.Target != relTestAuthorSchema {
		t.Fatalf("unexpected forward FK relation: %+v", fkFwd)
	}

	// Reverse FK: Author -> Books
	fkRev, ok := relTestAuthorSchema.Relation("Books")
	if !ok {
		t.Fatalf("expected reverse Books relation on relTestAuthorSchema")
	}
	if fkRev.Type != attrs.RelOneToMany || !fkRev.IsReverse || fkRev.Target != relTestBookSchema || fkRev.TargetFieldName != "Author" {
		t.Fatalf("unexpected reverse FK relation: %+v", fkRev)
	}

	// Forward & Reverse O2O: Profile <-> Author
	o2oFwd, ok := relTestProfileSchema.Relation("Author")
	if !ok || o2oFwd.Type != attrs.RelOneToOne || o2oFwd.IsReverse || o2oFwd.Target != relTestAuthorSchema {
		t.Fatalf("unexpected forward O2O relation: %+v (ok=%v)", o2oFwd, ok)
	}
	o2oRev, ok := relTestAuthorSchema.Relation("Profile")
	if !ok || o2oRev.Type != attrs.RelOneToOne || !o2oRev.IsReverse || o2oRev.Target != relTestProfileSchema {
		t.Fatalf("unexpected reverse O2O relation: %+v (ok=%v)", o2oRev, ok)
	}

	// Walk multi-hop across schemas: Book -> Author -> Profile -> Author -> Books
	chain, err := relTestBookSchema.Walk([]string{"Author", "Profile", "Author", "Books"})
	if err != nil {
		t.Fatalf("Walk failed: %v", err)
	}
	if len(chain) != 4 || chain[0].Target != relTestAuthorSchema || chain[1].Target != relTestProfileSchema || chain[3].Target != relTestBookSchema {
		t.Fatalf("unexpected walk chain: %+v", chain)
	}

	// Forward & Reverse M2M: TaggedBook <-> Tag via BookTag
	m2mFwd, ok := relTestTaggedBookSchema.Relation("Tags")
	if !ok || m2mFwd.Type != attrs.RelManyToMany || m2mFwd.IsReverse || m2mFwd.Through == nil || m2mFwd.Through.Schema != relTestBookTagSchema {
		t.Fatalf("unexpected forward M2M relation: %+v (ok=%v)", m2mFwd, ok)
	}
	if m2mFwd.Through.SourceField != "BookID" || m2mFwd.Through.TargetField != "TagID" {
		t.Fatalf("unexpected forward M2M through fields: %+v", m2mFwd.Through)
	}

	m2mRev, ok := relTestTagSchema.Relation("TaggedBooks")
	if !ok || m2mRev.Type != attrs.RelManyToMany || !m2mRev.IsReverse || m2mRev.Through == nil || m2mRev.Through.Schema != relTestBookTagSchema {
		t.Fatalf("unexpected reverse M2M relation: %+v (ok=%v)", m2mRev, ok)
	}
	if m2mRev.Through.SourceField != "TagID" || m2mRev.Through.TargetField != "BookID" {
		t.Fatalf("unexpected reverse M2M through fields: %+v", m2mRev.Through)
	}
}

func TestSchemaRelations_DirectFKStubScan(t *testing.T) {
	ctx := context.Background()

	b := &relTestBook{}
	defs := relTestBookSchema.Bind(ctx, b)
	authorField, ok := defs.Field("Author")
	if !ok {
		t.Fatalf("expected Author field")
	}

	// Scanning nil should leave Author nil.
	if err := authorField.Scan(nil); err != nil {
		t.Fatalf("Scan(nil) failed: %v", err)
	}
	if b.Author != nil {
		t.Fatalf("expected Author to remain nil, got %+v", b.Author)
	}

	// Scanning an integer PK allocates *relTestAuthor and populates ID directly via target schema.
	if err := authorField.Scan(int64(42)); err != nil {
		t.Fatalf("Scan(42) failed: %v", err)
	}
	if b.Author == nil || b.Author.ID != 42 {
		t.Fatalf("expected Author.ID == 42, got %+v", b.Author)
	}

	// Scanning a direct *relTestAuthor assigns it directly.
	existing := &relTestAuthor{ID: 99, Name: "Alice"}
	if err := authorField.Scan(existing); err != nil {
		t.Fatalf("Scan(existing) failed: %v", err)
	}
	if b.Author != existing {
		t.Fatalf("expected Author pointer %p, got %p", existing, b.Author)
	}
}
