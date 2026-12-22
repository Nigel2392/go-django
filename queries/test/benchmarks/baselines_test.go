package benchmarks_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/Nigel2392/go-django/djester/testdb"
	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers"
	"github.com/Nigel2392/go-django/src/core/attrs"
	"github.com/elliotchance/orderedmap/v2"
	"github.com/jmoiron/sqlx"
)

type DedupeAuthor struct {
	ID    uint64
	Name  string
	Books []*DedupeBook
}

type DedupeBook struct {
	ID       uint64
	Title    string
	AuthorID uint64
}

func BenchmarkBaseline_RawDriver(b *testing.B) {
	which, db := testdb.Open()
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		rows, err := db.QueryContext(ctx, sqlx.Rebind(sqlx.BindType(which), "SELECT id, name FROM author_bench LIMIT ?"), COUNT*2)
		if err != nil {
			b.Fatal(err)
		}

		var count int
		for rows.Next() {
			var id uint64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				b.Fatal(err)
			}
			count++
		}
		rows.Close()
	}
}

func BenchmarkBaseline_RawQueryRows(b *testing.B) {
	ctx := drivers.SetLogSQLContext(context.Background(), false)
	b.ResetTimer()

	for b.Loop() {
		rows, err := queries.QueryRows(ctx, &BenchmarkAuthor{}, "SELECT ![ID], ![Name] from TABLE(self) LIMIT ?", COUNT*2)
		if err != nil {
			b.Fatal(err)
		}

		var count int
		for rows.Next() {
			var id uint64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				b.Fatal(err)
			}
			count++
		}
		rows.Close()
	}
}

func BenchmarkBaseline_RawSQL_OrderedMap_Dedupe(b *testing.B) {
	b.StopTimer()

	which, db := testdb.Open()
	ctx := drivers.SetLogSQLContext(context.Background(), false)

	rawSQL := sqlx.Rebind(sqlx.BindType(which), `
		SELECT a.id, a.name, b.id, b.title, b.author_id 
		FROM author_bench a 
		LEFT JOIN book_bench b ON a.id = b.author_id 
		LIMIT ?
	`)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		rows, err := db.QueryContext(ctx, rawSQL, COUNT*2)
		if err != nil {
			b.Fatal(err)
		}

		om := orderedmap.NewOrderedMap[uint64, *DedupeAuthor]()

		for rows.Next() {
			var (
				aID       uint64
				aName     string
				bID       sql.NullInt64
				bTitle    sql.NullString
				bAuthorID sql.NullInt64
			)

			if err := rows.Scan(&aID, &aName, &bID, &bTitle, &bAuthorID); err != nil {
				b.Fatal(err)
			}

			author, exists := om.Get(aID)
			if !exists {
				author = &DedupeAuthor{ID: aID, Name: aName}
				om.Set(aID, author)
			}

			if bID.Valid {
				author.Books = append(author.Books, &DedupeBook{
					ID:       uint64(bID.Int64),
					Title:    bTitle.String,
					AuthorID: uint64(bAuthorID.Int64),
				})
			}
		}
		rows.Close()
	}
}

func BenchmarkBaseline_RawQueryRows_OrderedMap_Dedupe(b *testing.B) {

	ctx := drivers.SetLogSQLContext(context.Background(), false)
	// ctx := context.Background()

	for b.Loop() {
		rows, err := queries.QueryRows(ctx, &BenchmarkAuthorModel{}, `
		SELECT ![a.ID], ![a.Name], ![Books.ID], ![Books.Title], ![Books.Author] 
		FROM TABLE(SELF) AS a
		LEFT JOIN Table(Books) ON ![a.ID] = ![Books.Author] 
		LIMIT ?
	`, COUNT*2)
		if err != nil {
			b.Fatal(err)
		}

		om := orderedmap.NewOrderedMap[uint64, *DedupeAuthor]()

		for rows.Next() {
			var (
				aID       uint64
				aName     string
				bID       sql.NullInt64
				bTitle    sql.NullString
				bAuthorID sql.NullInt64
			)

			if err := rows.Scan(&aID, &aName, &bID, &bTitle, &bAuthorID); err != nil {
				b.Fatal(err)
			}

			author, exists := om.Get(aID)
			if !exists {
				author = &DedupeAuthor{ID: aID, Name: aName}
				om.Set(aID, author)
			}

			if bID.Valid {
				author.Books = append(author.Books, &DedupeBook{
					ID:       uint64(bID.Int64),
					Title:    bTitle.String,
					AuthorID: uint64(bAuthorID.Int64),
				})
			}
		}
		rows.Close()
	}
}

func BenchmarkBaseline_QuerySet__Scan__Authors(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&BenchmarkAuthor{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Limit(COUNT * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		query := qs.QueryAll()

		var count int
		for query.Next() {
			var id uint64
			var name string
			if err := query.Scan(&id, &name); err != nil {
				b.Fatal(err)
			}
			count++
		}

		query.Close()
	}
}

// allows us to see if the bottleneck is more centered around the attrs package
func BenchmarkBaseline_QuerySet__Scan__Authors__Fields(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&BenchmarkAuthor{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Limit(COUNT * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		query := qs.QueryAll()

		for query.Next() {
			var author = &BenchmarkAuthor{}
			var defs = attrs.Define(context.Background(), author)
			var id, _ = defs.Field("ID")
			var name, _ = defs.Field("Name")
			if err := query.Scan(id, name); err != nil {
				b.Fatal(err)
			}
		}

		query.Close()
	}
}

func BenchmarkBaseline_QuerySet__Precompiled__Scan__Authors(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&BenchmarkAuthor{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Limit(TOTAL_COUNT * 2)
	query := qs.QueryAll()

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {

		query.Reset()

		var count int
		for query.Next() {
			var id uint64
			var name string
			if err := query.Scan(&id, &name); err != nil {
				b.Fatal(err)
			}
			count++
		}

		query.Close()

		if count != COUNT {
			b.Fatalf("expected %d, got %d", COUNT, count)
		}
	}
}

func BenchmarkBaseline_QuerySet__OrderedMap_Dedupe(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&BenchmarkAuthorModel{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*", "Books.*").
		Limit(TOTAL_COUNT * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		query := qs.QueryAll()
		om := orderedmap.NewOrderedMap[uint64, *DedupeAuthor]()

		for query.Next() {
			var (
				aID       uint64
				aName     string
				bID       sql.NullInt64
				bTitle    sql.NullString
				bAuthorID sql.NullInt64
			)

			if err := query.Scan(&aID, &aName, &bID, &bTitle, &bAuthorID); err != nil {
				b.Fatal(err)
			}

			author, exists := om.Get(aID)
			if !exists {
				author = &DedupeAuthor{ID: aID, Name: aName}
				om.Set(aID, author)
			}

			if bID.Valid {
				author.Books = append(author.Books, &DedupeBook{
					ID:       uint64(bID.Int64),
					Title:    bTitle.String,
					AuthorID: uint64(bAuthorID.Int64),
				})
			}
		}
		query.Close()
	}
}

func BenchmarkBaseline_QuerySet__Authors(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&BenchmarkAuthor{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Limit(COUNT * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var rowLen, _, err = qs.IterAll()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if rowLen != COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, rowLen)
		}
	}
}

func BenchmarkBaseline_QuerySet__Authors__ValuesList(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&BenchmarkAuthor{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Limit(COUNT * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var rows, err = qs.ValuesList()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if len(rows) != COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, len(rows))
		}
	}
}

func BenchmarkBaseline_QuerySet__Authors__ValuesList__InitInLoop(b *testing.B) {
	for b.Loop() {
		var qs = queries.
			GetQuerySet(&BenchmarkAuthor{}).
			WithContext(drivers.SetLogSQLContext(context.Background(), false)).
			Select("*").
			Limit(COUNT * 2)

		var rows, err = qs.ValuesList()
		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if len(rows) != COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, len(rows))
		}
	}
}

func BenchmarkBaseline_QuerySet__Books(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&BenchmarkBook{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Limit(TOTAL_COUNT * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var count, _, err = qs.IterAll()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

	if count != TOTAL_BOOKS {
		b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", TOTAL_BOOKS, count)
	}
	}
}

type DedupeM2MThrough struct {
	ID       uint64
	SourceID uint64
	TargetID uint64
}

type DedupeM2MTarget struct {
	ID      uint64
	Name    string
	Through *DedupeM2MThrough
	Sources []*DedupeM2MSource
}

type DedupeM2MSource struct {
	ID      uint64
	Title   string
	Through *DedupeM2MThrough
	Targets []*DedupeM2MTarget
}

func BenchmarkBaseline_RawSQL_ManyToMany__Select__Deep(b *testing.B) {
	b.StopTimer()

	which, db := testdb.Open()
	ctx := drivers.SetLogSQLContext(context.Background(), false)

	rawSQL := sqlx.Rebind(sqlx.BindType(which), `
		SELECT
			s.id, s.title,
			th1.id, th1.source_id, th1.target_id,
			t.id, t.name,
			th2.id, th2.source_id, th2.target_id,
			s2.id, s2.title
		FROM fast_m2m_source_bench s
		LEFT JOIN fast_m2m_through_bench th1 ON s.id = th1.source_id
		LEFT JOIN fast_m2m_target_bench t ON th1.target_id = t.id
		LEFT JOIN fast_m2m_through_bench th2 ON t.id = th2.target_id
		LEFT JOIN fast_m2m_source_bench s2 ON th2.source_id = s2.id
		LIMIT ?
	`)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		rows, err := db.QueryContext(ctx, rawSQL, TOTAL_M2M_THROUGHS*TOTAL_M2M_THROUGHS)
		if err != nil {
			b.Fatal(err)
		}

		sources := make([]*DedupeM2MSource, 0, M2M_SOURCES_COUNT)
		sourceByID := make(map[uint64]*DedupeM2MSource, M2M_SOURCES_COUNT)
		targetByPair := make(map[[2]uint64]*DedupeM2MTarget, TOTAL_M2M_THROUGHS)
		revByPair := make(map[[2]uint64]*DedupeM2MSource, TOTAL_M2M_THROUGHS)

		var (
			sID      uint64
			sTitle   string
			th1ID    sql.NullInt64
			th1SrcID sql.NullInt64
			th1TgtID sql.NullInt64
			tID      sql.NullInt64
			tName    sql.NullString
			th2ID    sql.NullInt64
			th2SrcID sql.NullInt64
			th2TgtID sql.NullInt64
			s2ID     sql.NullInt64
			s2Title  sql.NullString
		)

		for rows.Next() {
			if err := rows.Scan(
				&sID, &sTitle,
				&th1ID, &th1SrcID, &th1TgtID,
				&tID, &tName,
				&th2ID, &th2SrcID, &th2TgtID,
				&s2ID, &s2Title,
			); err != nil {
				b.Fatal(err)
			}

			src, ok := sourceByID[sID]
			if !ok {
				src = &DedupeM2MSource{ID: sID, Title: sTitle}
				sourceByID[sID] = src
				sources = append(sources, src)
			}

			if !tID.Valid {
				continue
			}

			tKey := [2]uint64{sID, uint64(tID.Int64)}
			tgt, ok := targetByPair[tKey]
			if !ok {
				tgt = &DedupeM2MTarget{
					ID:   uint64(tID.Int64),
					Name: tName.String,
					Through: &DedupeM2MThrough{
						ID:       uint64(th1ID.Int64),
						SourceID: uint64(th1SrcID.Int64),
						TargetID: uint64(th1TgtID.Int64),
					},
				}
				targetByPair[tKey] = tgt
				src.Targets = append(src.Targets, tgt)
			}

			if !s2ID.Valid {
				continue
			}

			rKey := [2]uint64{tgt.ID, uint64(s2ID.Int64)}
			revSrc, ok := revByPair[rKey]
			if !ok {
				revSrc = &DedupeM2MSource{
					ID:    uint64(s2ID.Int64),
					Title: s2Title.String,
					Through: &DedupeM2MThrough{
						ID:       uint64(th2ID.Int64),
						SourceID: uint64(th2SrcID.Int64),
						TargetID: uint64(th2TgtID.Int64),
					},
				}
				revByPair[rKey] = revSrc
			}
			var hasRev bool
			for _, existing := range tgt.Sources {
				if existing.ID == revSrc.ID {
					hasRev = true
					break
				}
			}
			if !hasRev {
				tgt.Sources = append(tgt.Sources, revSrc)
			}
		}
		rows.Close()

		if len(sources) != M2M_SOURCES_COUNT {
			b.Fatalf("wanted %d sources, got %d", M2M_SOURCES_COUNT, len(sources))
		}
		if len(sources[0].Targets) != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("wanted %d targets, got %d", M2M_TARGETS_PER_SOURCE, len(sources[0].Targets))
		}
		if len(sources[0].Targets[0].Sources) != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("wanted %d reverse sources, got %d", M2M_TARGETS_PER_SOURCE, len(sources[0].Targets[0].Sources))
		}
	}
}

func BenchmarkBaseline_RawSQL_ManyToMany__Preload__Deep(b *testing.B) {
	b.StopTimer()

	which, db := testdb.Open()
	bindType := sqlx.BindType(which)
	ctx := drivers.SetLogSQLContext(context.Background(), false)

	srcSQL := sqlx.Rebind(bindType, `SELECT id, title FROM fast_m2m_source_bench LIMIT ?`)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		// 1. Sources
		rows, err := db.QueryContext(ctx, srcSQL, TOTAL_M2M_THROUGHS*2)
		if err != nil {
			b.Fatal(err)
		}

		sources := make([]*DedupeM2MSource, 0, M2M_SOURCES_COUNT)
		sourceByID := make(map[uint64]*DedupeM2MSource, M2M_SOURCES_COUNT)
		srcArgs := make([]any, 0, M2M_SOURCES_COUNT)
		for rows.Next() {
			var s DedupeM2MSource
			if err := rows.Scan(&s.ID, &s.Title); err != nil {
				b.Fatal(err)
			}
			sp := &s
			sources = append(sources, sp)
			sourceByID[sp.ID] = sp
			srcArgs = append(srcArgs, sp.ID)
		}
		rows.Close()

		// 2. Targets via through
		tgtSQL := sqlx.Rebind(bindType, `
			SELECT th.id, th.source_id, th.target_id, t.id, t.name
			FROM fast_m2m_target_bench t
			INNER JOIN fast_m2m_through_bench th ON t.id = th.target_id
			WHERE th.source_id IN (`+strings.Repeat("?,", len(srcArgs)-1)+`?)
		`)
		tRows, err := db.QueryContext(ctx, tgtSQL, srcArgs...)
		if err != nil {
			b.Fatal(err)
		}

		targetsByID := make(map[uint64][]*DedupeM2MTarget, M2M_TARGETS_COUNT)
		tgtArgs := make([]any, 0, M2M_TARGETS_COUNT)
		for tRows.Next() {
			var (
				th DedupeM2MThrough
				t  DedupeM2MTarget
			)
			if err := tRows.Scan(&th.ID, &th.SourceID, &th.TargetID, &t.ID, &t.Name); err != nil {
				b.Fatal(err)
			}
			t.Through = &th
			tp := &t
			if src := sourceByID[th.SourceID]; src != nil {
				src.Targets = append(src.Targets, tp)
			}
			if _, seen := targetsByID[tp.ID]; !seen {
				tgtArgs = append(tgtArgs, tp.ID)
			}
			targetsByID[tp.ID] = append(targetsByID[tp.ID], tp)
		}
		tRows.Close()

		// 3. TargetReverse (Sources via through)
		revSQL := sqlx.Rebind(bindType, `
			SELECT th.id, th.source_id, th.target_id, s.id, s.title
			FROM fast_m2m_source_bench s
			INNER JOIN fast_m2m_through_bench th ON s.id = th.source_id
			WHERE th.target_id IN (`+strings.Repeat("?,", len(tgtArgs)-1)+`?)
		`)
		rRows, err := db.QueryContext(ctx, revSQL, tgtArgs...)
		if err != nil {
			b.Fatal(err)
		}

		for rRows.Next() {
			var (
				th DedupeM2MThrough
				s  DedupeM2MSource
			)
			if err := rRows.Scan(&th.ID, &th.SourceID, &th.TargetID, &s.ID, &s.Title); err != nil {
				b.Fatal(err)
			}
			s.Through = &th
			sp := &s
			for _, tp := range targetsByID[th.TargetID] {
				tp.Sources = append(tp.Sources, sp)
			}
		}
		rRows.Close()

		if len(sources) != M2M_SOURCES_COUNT {
			b.Fatalf("wanted %d sources, got %d", M2M_SOURCES_COUNT, len(sources))
		}
		if len(sources[0].Targets) != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("wanted %d targets, got %d", M2M_TARGETS_PER_SOURCE, len(sources[0].Targets))
		}
		if len(sources[0].Targets[0].Sources) != M2M_TARGETS_PER_SOURCE {
			b.Fatalf("wanted %d reverse sources, got %d", M2M_TARGETS_PER_SOURCE, len(sources[0].Targets[0].Sources))
		}
	}
}

func TestBaseline_RawDriver(t *testing.T) {
	which, db := testdb.Open()
	ctx := drivers.SetLogSQLContext(t.Context(), false)

	rows, err := db.QueryContext(ctx, sqlx.Rebind(sqlx.BindType(which), "SELECT id, name FROM author_bench LIMIT ?"), COUNT*2)
	if err != nil {
		t.Fatal(err)
	}

	var count int
	for rows.Next() {
		var id uint64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			t.Fatal(err)
		}
		count++
	}
	rows.Close()

	if count != COUNT {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, count)
	}
}

func TestBaseline_RawSQL_OrderedMap_Dedupe(t *testing.T) {
	which, db := testdb.Open()
	ctx := drivers.SetLogSQLContext(t.Context(), false)

	rawSQL := sqlx.Rebind(sqlx.BindType(which), `
		SELECT a.id, a.name, b.id, b.title, b.author_id 
		FROM author_bench a 
		LEFT JOIN book_bench b ON a.id = b.author_id 
		LIMIT ?
	`)

	rows, err := db.QueryContext(ctx, rawSQL, COUNT*2)
	if err != nil {
		t.Fatal(err)
	}

	om := orderedmap.NewOrderedMap[uint64, *DedupeAuthor]()

	var rawCount int
	for rows.Next() {
		rawCount++
		var (
			aID       uint64
			aName     string
			bID       sql.NullInt64
			bTitle    sql.NullString
			bAuthorID sql.NullInt64
		)

		if err := rows.Scan(&aID, &aName, &bID, &bTitle, &bAuthorID); err != nil {
			t.Fatal(err)
		}

		author, exists := om.Get(aID)
		if !exists {
			author = &DedupeAuthor{ID: aID, Name: aName}
			om.Set(aID, author)
		}

		if bID.Valid {
			author.Books = append(author.Books, &DedupeBook{
				ID:       uint64(bID.Int64),
				Title:    bTitle.String,
				AuthorID: uint64(bAuthorID.Int64),
			})
		}
	}
	rows.Close()

	if om.Len() != COUNT {
		t.Fatalf("query returned incorrect number of authors, wanted: %d, got: %d", COUNT, om.Len())
	}

	for el := om.Front(); el != nil; el = el.Next() {
		if len(el.Value.Books) != BOOKS_PER_AUTHOR {
			t.Fatalf("query returned incorrect number of books per author, wanted: %d, got: %d", BOOKS_PER_AUTHOR, len(el.Value.Books))
		}
	}
}

func TestBaseline_RawQueryRows_OrderedMap_Dedupe(t *testing.T) {

	rows, err := queries.QueryRows(t.Context(), &BenchmarkAuthorModel{}, `
		SELECT ![a.ID], ![a.Name], ![Books.ID], ![Books.Title], ![Books.Author] 
		FROM TABLE(SELF) 'a'
		LEFT JOIN Table(Books) ON ![a.ID] = ![Books.Author] 
		LIMIT ?
	`, COUNT*2)
	if err != nil {
		t.Fatal(err)
	}

	defer rows.Close()
	om := orderedmap.NewOrderedMap[uint64, *DedupeAuthor]()

	for rows.Next() {
		var (
			aID       uint64
			aName     string
			bID       sql.NullInt64
			bTitle    sql.NullString
			bAuthorID sql.NullInt64
		)

		if err := rows.Scan(&aID, &aName, &bID, &bTitle, &bAuthorID); err != nil {
			t.Fatal(err)
		}

		author, exists := om.Get(aID)
		if !exists {
			author = &DedupeAuthor{ID: aID, Name: aName}
			om.Set(aID, author)
		}

		if bID.Valid {
			author.Books = append(author.Books, &DedupeBook{
				ID:       uint64(bID.Int64),
				Title:    bTitle.String,
				AuthorID: uint64(bAuthorID.Int64),
			})
		}
	}

	for head := om.Front(); head != nil; head = head.Next() {
		if len(head.Value.Books) != BOOKS_PER_AUTHOR {
			t.Fatalf("Book count mismatch: %d != %d (expected)", len(head.Value.Books), BOOKS_PER_AUTHOR)
		}
	}
}

func TestBaseline_QuerySet__Scan__Authors(t *testing.T) {
	var qs = queries.
		GetQuerySet(&BenchmarkAuthor{}).
		WithContext(drivers.SetLogSQLContext(t.Context(), false)).
		Select("*").
		Limit(COUNT * 2)

	query := qs.QueryAll()
	var count int
	for query.Next() {
		var id uint64
		var name string
		if err := query.Scan(&id, &name); err != nil {
			t.Fatal(err)
		}
		count++
	}
	query.Close()
	if count != COUNT {
		t.Fatalf("expected %d, got %d", COUNT, count)
	}
}

func TestBaseline_QuerySet__Precompiled__Scan__Authors(t *testing.T) {
	var qs = queries.
		GetQuerySet(&BenchmarkAuthor{}).
		WithContext(drivers.SetLogSQLContext(t.Context(), false)).
		Select("*").
		Limit(TOTAL_COUNT * 2)
	query := qs.QueryAll()

	var count int
	for query.Next() {
		var id uint64
		var name string
		if err := query.Scan(&id, &name); err != nil {
			t.Fatal(err)
		}
		count++
	}
	query.Close()
	if count != COUNT {
		t.Fatalf("expected %d, got %d", COUNT, count)
	}
}

func TestBaseline_QuerySet__OrderedMap_Dedupe(t *testing.T) {
	var qs = queries.
		GetQuerySet(&BenchmarkAuthorModel{}).
		WithContext(drivers.SetLogSQLContext(t.Context(), false)).
		Select("*", "Books.*").
		Limit(TOTAL_COUNT * 2)

	query := qs.QueryAll()
	om := orderedmap.NewOrderedMap[uint64, *DedupeAuthor]()

	for query.Next() {
		var (
			aID       uint64
			aName     string
			bID       sql.NullInt64
			bTitle    sql.NullString
			bAuthorID sql.NullInt64
		)

		if err := query.Scan(&aID, &aName, &bID, &bTitle, &bAuthorID); err != nil {
			t.Fatal(err)
		}

		author, exists := om.Get(aID)
		if !exists {
			author = &DedupeAuthor{ID: aID, Name: aName}
			om.Set(aID, author)
		}

		if bID.Valid {
			author.Books = append(author.Books, &DedupeBook{
				ID:       uint64(bID.Int64),
				Title:    bTitle.String,
				AuthorID: uint64(bAuthorID.Int64),
			})
		}
	}
	query.Close()
	if om.Len() != COUNT {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, om.Len())
	}
}

func TestBaseline_QuerySet__Authors(t *testing.T) {
	var qs = queries.
		GetQuerySet(&BenchmarkAuthor{}).
		WithContext(drivers.SetLogSQLContext(t.Context(), false)).
		Select("*").
		Limit(COUNT * 2)

	var rowLen, _, err = qs.IterAll()

	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}

	if rowLen != COUNT {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, rowLen)
	}
}

func TestBaseline_QuerySet__Books(t *testing.T) {
	var qs = queries.
		GetQuerySet(&BenchmarkBook{}).
		WithContext(drivers.SetLogSQLContext(t.Context(), false)).
		Select("*").
		Limit(TOTAL_COUNT * 2)

	var count, _, err = qs.IterAll()

	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}

	if count != TOTAL_BOOKS {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", TOTAL_BOOKS, count)
	}
}

func TestBaseline_QuerySet__WithModel__Authors(t *testing.T) {
	var qs = queries.
		GetQuerySet(&BenchmarkAuthorModel{}).
		WithContext(drivers.SetLogSQLContext(t.Context(), false)).
		Select("*").
		Limit(COUNT * 2)

	var rowLen, _, err = qs.IterAll()

	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}

	if rowLen != COUNT {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, rowLen)
	}
}

func TestBaseline_QuerySet__WithModel__Books(t *testing.T) {
	var qs = queries.
		GetQuerySet(&BenchmarkBookModel{}).
		WithContext(drivers.SetLogSQLContext(t.Context(), false)).
		Select("*").
		Limit(TOTAL_COUNT * 2)

	var count, _, err = qs.IterAll()

	if err != nil {
		t.Fatalf("error while querying objects: %v", err)
	}

	if count != TOTAL_BOOKS {
		t.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", TOTAL_BOOKS, count)
	}
}

func BenchmarkBaseline_QuerySet__WithModel__Authors(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&BenchmarkAuthorModel{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Limit(COUNT * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var rowLen, _, err = qs.IterAll()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if rowLen != COUNT {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, rowLen)
		}
	}
}

func BenchmarkBaseline_QuerySet__WithModel__Books(b *testing.B) {
	b.StopTimer()

	var qs = queries.
		GetQuerySet(&BenchmarkBookModel{}).
		WithContext(drivers.SetLogSQLContext(context.Background(), false)).
		Select("*").
		Limit(TOTAL_COUNT * 2)

	b.StartTimer()
	b.ResetTimer()

	for b.Loop() {
		var count, _, err = qs.IterAll()

		if err != nil {
			b.Fatalf("error while querying objects: %v", err)
		}

		if count != TOTAL_BOOKS {
			b.Fatalf("query returned incorrect number of rows, wanted: %d, got: %d", COUNT, count)
		}
	}
}
