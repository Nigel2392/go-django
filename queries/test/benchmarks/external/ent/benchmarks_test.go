package ent_bench_test

import (
	"testing"

	"github.com/Nigel2392/go-django/queries/test/benchmarks/external/ent/ent"
)

func TestEnt_All(t *testing.T) {
	ctx := bgCtx()

	authors, err := benchClient.Author.Query().Limit(COUNT * 2).All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(authors) != COUNT {
		t.Fatalf("wanted %d authors, got %d", COUNT, len(authors))
	}

	books, err := benchClient.Book.Query().WithAuthor().Limit(TOTAL_BOOKS * 2).All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != TOTAL_BOOKS || books[0].Edges.Author == nil || books[0].Edges.Author.ID == 0 {
		t.Fatalf("books WithAuthor failed: len=%d", len(books))
	}

	authorsWithBooks, err := benchClient.Author.Query().WithBooks().Limit(COUNT * 2).All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(authorsWithBooks) != COUNT || len(authorsWithBooks[0].Edges.Books) != BOOKS_PER_AUTHOR {
		t.Fatalf("authors WithBooks failed")
	}

	sources, err := benchClient.M2MSource.Query().
		WithTargets(func(q *ent.M2MTargetQuery) {
			q.WithSources()
		}).
		Limit(M2M_SOURCES_COUNT * 2).
		All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != M2M_SOURCES_COUNT ||
		len(sources[0].Edges.Targets) != M2M_TARGETS_PER_SOURCE ||
		len(sources[0].Edges.Targets[0].Edges.Sources) != M2M_TARGETS_PER_SOURCE {
		t.Fatalf("m2m preload deep failed: sources=%d targets=%d rev=%d",
			len(sources), len(sources[0].Edges.Targets), len(sources[0].Edges.Targets[0].Edges.Sources))
	}

	mains, err := benchClient.O2OMain.Query().WithTarget().Limit(COUNT * 2).All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(mains) != COUNT || mains[0].Edges.Target == nil {
		t.Fatalf("o2o WithTarget failed")
	}

	targets, err := benchClient.O2OTarget.Query().WithMain().Limit(COUNT * 2).All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != COUNT || targets[0].Edges.Main == nil {
		t.Fatalf("o2o reverse WithMain failed")
	}
}

func BenchmarkEnt_ForeignKeys__NoPreload__Authors(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		authors, err := benchClient.Author.Query().Limit(COUNT * 2).All(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(authors) != COUNT {
			b.Fatalf("wanted %d, got %d", COUNT, len(authors))
		}
	}
}

func BenchmarkEnt_ForeignKeys__NoPreload__Books(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		books, err := benchClient.Book.Query().Limit(TOTAL_BOOKS * 2).All(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(books) != TOTAL_BOOKS {
			b.Fatalf("wanted %d, got %d", TOTAL_BOOKS, len(books))
		}
	}
}

func BenchmarkEnt_ForeignKeys__Preload__OneToOne(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		books, err := benchClient.Book.Query().WithAuthor().Limit(TOTAL_BOOKS * 2).All(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(books) != TOTAL_BOOKS || books[0].Edges.Author == nil {
			b.Fatalf("wanted %d books with author", TOTAL_BOOKS)
		}
	}
}

func BenchmarkEnt_ForeignKeys__Preload__OneToX(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		authors, err := benchClient.Author.Query().WithBooks().Limit(COUNT * 2).All(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(authors) != COUNT || len(authors[0].Edges.Books) != BOOKS_PER_AUTHOR {
			b.Fatalf("wanted %d authors with %d books", COUNT, BOOKS_PER_AUTHOR)
		}
	}
}

func BenchmarkEnt_O2ONoThrough__Preload(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		mains, err := benchClient.O2OMain.Query().WithTarget().Limit(COUNT * 2).All(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(mains) != COUNT || mains[0].Edges.Target == nil {
			b.Fatalf("wanted %d mains", COUNT)
		}
	}
}

func BenchmarkEnt_O2ONoThrough__Preload__Reverse(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		targets, err := benchClient.O2OTarget.Query().WithMain().Limit(COUNT * 2).All(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(targets) != COUNT || targets[0].Edges.Main == nil {
			b.Fatalf("wanted %d targets", COUNT)
		}
	}
}

func BenchmarkEnt_ManyToMany__NoPreload(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		sources, err := benchClient.M2MSource.Query().Limit(M2M_SOURCES_COUNT * 2).All(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(sources) != M2M_SOURCES_COUNT {
			b.Fatalf("wanted %d, got %d", M2M_SOURCES_COUNT, len(sources))
		}
	}
}

func BenchmarkEnt_ManyToMany__Preload(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		sources, err := benchClient.M2MSource.Query().WithTargets().Limit(M2M_SOURCES_COUNT * 2).All(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(sources) != M2M_SOURCES_COUNT || len(sources[0].Edges.Targets) != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("wanted %d sources with %d targets", M2M_SOURCES_COUNT, M2M_TARGETS_PER_SOURCE)
		}
	}
}

func BenchmarkEnt_ManyToMany__Preload__Deep(b *testing.B) {
	ctx := bgCtx()
	b.ResetTimer()
	for b.Loop() {
		sources, err := benchClient.M2MSource.Query().
			WithTargets(func(q *ent.M2MTargetQuery) {
				q.WithSources()
			}).
			Limit(M2M_SOURCES_COUNT * 2).
			All(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if len(sources) != M2M_SOURCES_COUNT ||
			len(sources[0].Edges.Targets) != M2M_TARGETS_PER_SOURCE ||
			len(sources[0].Edges.Targets[0].Edges.Sources) != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("m2m preload deep mismatch")
		}
	}
}
