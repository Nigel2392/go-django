package gorm_bench_test

import "testing"

func TestGORM_All(t *testing.T) {
	ctx := bgCtx()

	var authors []*Author
	if err := benchDB.WithContext(ctx).Limit(COUNT * 2).Find(&authors).Error; err != nil {
		t.Fatal(err)
	}
	if len(authors) != COUNT {
		t.Fatalf("wanted %d authors, got %d", COUNT, len(authors))
	}

	var books []*Book
	if err := benchDB.WithContext(ctx).Joins("Author").Limit(TOTAL_BOOKS * 2).Find(&books).Error; err != nil {
		t.Fatal(err)
	}
	if len(books) != TOTAL_BOOKS || books[0].Author == nil || books[0].Author.ID == 0 {
		t.Fatalf("books join Author failed: len=%d", len(books))
	}

	var authorsWithBooks []*Author
	if err := benchDB.WithContext(ctx).Preload("Books").Limit(COUNT * 2).Find(&authorsWithBooks).Error; err != nil {
		t.Fatal(err)
	}
	if len(authorsWithBooks) != COUNT || len(authorsWithBooks[0].Books) != BOOKS_PER_AUTHOR {
		t.Fatalf("authors preload Books failed")
	}

	var sources []*M2MSource
	if err := benchDB.WithContext(ctx).Preload("Targets.Sources").Limit(M2M_SOURCES_COUNT * 2).Find(&sources).Error; err != nil {
		t.Fatal(err)
	}
	if len(sources) != M2M_SOURCES_COUNT || len(sources[0].Targets) != M2M_TARGETS_PER_SOURCE || len(sources[0].Targets[0].Sources) != M2M_TARGETS_PER_SOURCE {
		t.Fatalf("m2m preload deep failed: sources=%d targets=%d rev=%d", len(sources), len(sources[0].Targets), len(sources[0].Targets[0].Sources))
	}

	var mains []*O2OMain
	if err := benchDB.WithContext(ctx).Joins("Target").Limit(COUNT * 2).Find(&mains).Error; err != nil {
		t.Fatal(err)
	}
	if len(mains) != COUNT || mains[0].Target == nil {
		t.Fatalf("o2o join failed")
	}

	var targets []*O2OTarget
	if err := benchDB.WithContext(ctx).Joins("Main").Limit(COUNT * 2).Find(&targets).Error; err != nil {
		t.Fatal(err)
	}
	if len(targets) != COUNT || targets[0].Main == nil {
		t.Fatalf("o2o reverse join failed")
	}
}

func BenchmarkGORM_ForeignKeys__NoPreload__Authors(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		var authors []*Author
		if err := benchDB.WithContext(ctx).Limit(COUNT * 2).Find(&authors).Error; err != nil {
			b.Fatal(err)
		}
		if len(authors) != COUNT {
			b.Fatalf("wanted %d, got %d", COUNT, len(authors))
		}
	}
}

func BenchmarkGORM_ForeignKeys__NoPreload__Books(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		var books []*Book
		if err := benchDB.WithContext(ctx).Limit(TOTAL_BOOKS * 2).Find(&books).Error; err != nil {
			b.Fatal(err)
		}
		if len(books) != TOTAL_BOOKS {
			b.Fatalf("wanted %d, got %d", TOTAL_BOOKS, len(books))
		}
	}
}

func BenchmarkGORM_ForeignKeys__Select__OneToOne(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		var books []*Book
		if err := benchDB.WithContext(ctx).Joins("Author").Limit(TOTAL_BOOKS * 2).Find(&books).Error; err != nil {
			b.Fatal(err)
		}
		if len(books) != TOTAL_BOOKS || books[0].Author == nil {
			b.Fatalf("wanted %d books with author, got %d", TOTAL_BOOKS, len(books))
		}
	}
}

func BenchmarkGORM_ForeignKeys__Preload__OneToOne(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		var books []*Book
		if err := benchDB.WithContext(ctx).Preload("Author").Limit(TOTAL_BOOKS * 2).Find(&books).Error; err != nil {
			b.Fatal(err)
		}
		if len(books) != TOTAL_BOOKS || books[0].Author == nil {
			b.Fatalf("wanted %d books with author, got %d", TOTAL_BOOKS, len(books))
		}
	}
}

func BenchmarkGORM_ForeignKeys__Preload__OneToX(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		var authors []*Author
		if err := benchDB.WithContext(ctx).Preload("Books").Limit(COUNT * 2).Find(&authors).Error; err != nil {
			b.Fatal(err)
		}
		if len(authors) != COUNT || len(authors[0].Books) != BOOKS_PER_AUTHOR {
			b.Fatalf("wanted %d authors with %d books", COUNT, BOOKS_PER_AUTHOR)
		}
	}
}

func BenchmarkGORM_O2ONoThrough__Select(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		var mains []*O2OMain
		if err := benchDB.WithContext(ctx).Joins("Target").Limit(COUNT * 2).Find(&mains).Error; err != nil {
			b.Fatal(err)
		}
		if len(mains) != COUNT || mains[0].Target == nil {
			b.Fatalf("wanted %d mains", COUNT)
		}
	}
}

func BenchmarkGORM_O2ONoThrough__Preload(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		var mains []*O2OMain
		if err := benchDB.WithContext(ctx).Preload("Target").Limit(COUNT * 2).Find(&mains).Error; err != nil {
			b.Fatal(err)
		}
		if len(mains) != COUNT || mains[0].Target == nil {
			b.Fatalf("wanted %d mains", COUNT)
		}
	}
}

func BenchmarkGORM_O2ONoThrough__Select__Reverse(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		var targets []*O2OTarget
		if err := benchDB.WithContext(ctx).Joins("Main").Limit(COUNT * 2).Find(&targets).Error; err != nil {
			b.Fatal(err)
		}
		if len(targets) != COUNT || targets[0].Main == nil {
			b.Fatalf("wanted %d targets", COUNT)
		}
	}
}

func BenchmarkGORM_O2ONoThrough__Preload__Reverse(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		var targets []*O2OTarget
		if err := benchDB.WithContext(ctx).Preload("Main").Limit(COUNT * 2).Find(&targets).Error; err != nil {
			b.Fatal(err)
		}
		if len(targets) != COUNT || targets[0].Main == nil {
			b.Fatalf("wanted %d targets", COUNT)
		}
	}
}

func BenchmarkGORM_ManyToMany__NoPreload(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		var sources []*M2MSource
		if err := benchDB.WithContext(ctx).Limit(M2M_SOURCES_COUNT * 2).Find(&sources).Error; err != nil {
			b.Fatal(err)
		}
		if len(sources) != M2M_SOURCES_COUNT {
			b.Fatalf("wanted %d, got %d", M2M_SOURCES_COUNT, len(sources))
		}
	}
}

func BenchmarkGORM_ManyToMany__Preload(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		var sources []*M2MSource
		if err := benchDB.WithContext(ctx).Preload("Targets").Limit(M2M_SOURCES_COUNT * 2).Find(&sources).Error; err != nil {
			b.Fatal(err)
		}
		if len(sources) != M2M_SOURCES_COUNT || len(sources[0].Targets) != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("wanted %d sources with %d targets", M2M_SOURCES_COUNT, M2M_TARGETS_PER_SOURCE)
		}
	}
}

func BenchmarkGORM_ManyToMany__Preload__Deep(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		var sources []*M2MSource
		if err := benchDB.WithContext(ctx).Preload("Targets.Sources").Limit(M2M_SOURCES_COUNT * 2).Find(&sources).Error; err != nil {
			b.Fatal(err)
		}
		if len(sources) != M2M_SOURCES_COUNT || len(sources[0].Targets) != M2M_TARGETS_PER_SOURCE || len(sources[0].Targets[0].Sources) != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("m2m preload deep mismatch")
		}
	}
}
