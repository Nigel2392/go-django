//go:build test
// +build test

package queryset_fuzz_test

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	queries "github.com/Nigel2392/go-django/queries/src"
	"github.com/Nigel2392/go-django/queries/src/drivers/errors"
	"github.com/Nigel2392/go-django/queries/src/expr"
)

// FuzzFilterOrderLimitOracle executes fuzzed Filter / OrderBy / Reverse / Limit / Offset
// queries on the seeded FuzzItem table and compares All, Count, Exists, First, Last,
// Values, and ValuesList against an in-memory Go reference oracle.
func FuzzFilterOrderLimitOracle(f *testing.F) {
	f.Add(uint8(0), int64(0), uint8(0), uint8(5), uint8(0), false)
	f.Add(uint8(7), int64(10), uint8(3), uint8(3), uint8(2), true)
	f.Add(uint8(15), int64(-50), uint8(5), uint8(20), uint8(1), true)
	f.Add(uint8(255), int64(100), uint8(2), uint8(1), uint8(10), false)

	groups := []string{"g1", "g2", "g3", "g4", "missing"}

	f.Fuzz(func(t *testing.T, filterMask uint8, scoreThresh int64, orderMode uint8, limitRaw uint8, offsetRaw uint8, doReverse bool) {
		qs := queries.GetQuerySet(&FuzzItem{})

		// Build matching predicate for our Go reference oracle.
		predicates := make([]func(*FuzzItem) bool, 0, 5)

		if filterMask&1 != 0 {
			wantActive := filterMask&2 != 0
			qs = qs.Filter("Active", wantActive)
			predicates = append(predicates, func(it *FuzzItem) bool { return it.Active == wantActive })
		}
		if filterMask&4 != 0 {
			switch (filterMask >> 3) & 3 {
			case 0:
				qs = qs.Filter("Score__gt", scoreThresh)
				predicates = append(predicates, func(it *FuzzItem) bool { return it.Score > scoreThresh })
			case 1:
				qs = qs.Filter("Score__gte", scoreThresh)
				predicates = append(predicates, func(it *FuzzItem) bool { return it.Score >= scoreThresh })
			case 2:
				qs = qs.Filter("Score__lt", scoreThresh)
				predicates = append(predicates, func(it *FuzzItem) bool { return it.Score < scoreThresh })
			case 3:
				qs = qs.Filter("Score__lte", scoreThresh)
				predicates = append(predicates, func(it *FuzzItem) bool { return it.Score <= scoreThresh })
			}
		}
		if filterMask&32 != 0 {
			wantNull := filterMask&64 != 0
			qs = qs.Filter("Note__isnull", wantNull)
			predicates = append(predicates, func(it *FuzzItem) bool { return (it.Note == nil) == wantNull })
		}
		if filterMask&128 != 0 {
			g1 := groups[int(orderMode)%len(groups)]
			g2 := groups[int(orderMode+1)%len(groups)]
			qs = qs.Filter(expr.Or(
				expr.Q("Group", g1),
				expr.Q("Group", g2),
			))
			predicates = append(predicates, func(it *FuzzItem) bool { return it.Group == g1 || it.Group == g2 })
		}

		// Filter reference slice.
		expected := make([]*FuzzItem, 0, len(seededFuzzItems))
		for _, it := range seededFuzzItems {
			ok := true
			for _, p := range predicates {
				if !p(it) {
					ok = false
					break
				}
			}
			if ok {
				expected = append(expected, it)
			}
		}

		// Always tie-break by ID so SQL and Go sort orders are completely deterministic.
		var sortCmp func(a, b *FuzzItem) int
		switch orderMode % 4 {
		case 0:
			qs = qs.OrderBy("Score", "ID")
			sortCmp = func(a, b *FuzzItem) int {
				if c := cmp.Compare(a.Score, b.Score); c != 0 {
					return c
				}
				return cmp.Compare(a.ID, b.ID)
			}
		case 1:
			qs = qs.OrderBy("-Score", "ID")
			sortCmp = func(a, b *FuzzItem) int {
				if c := cmp.Compare(b.Score, a.Score); c != 0 {
					return c
				}
				return cmp.Compare(a.ID, b.ID)
			}
		case 2:
			qs = qs.OrderBy("Group", "-Score", "-ID")
			sortCmp = func(a, b *FuzzItem) int {
				if c := cmp.Compare(a.Group, b.Group); c != 0 {
					return c
				}
				if c := cmp.Compare(b.Score, a.Score); c != 0 {
					return c
				}
				return cmp.Compare(b.ID, a.ID)
			}
		case 3:
			qs = qs.OrderBy("-ID")
			sortCmp = func(a, b *FuzzItem) int { return cmp.Compare(b.ID, a.ID) }
		}

		slices.SortFunc(expected, sortCmp)
		if doReverse {
			qs = qs.Reverse()
			slices.Reverse(expected)
		}

		// Check unpaginated Count & Exists & First & Last invariants first.
		cnt, err := qs.Count()
		if err != nil {
			t.Fatalf("Count failed: %v", err)
		}
		if cnt != int64(len(expected)) {
			t.Fatalf("Count() = %d, oracle = %d", cnt, len(expected))
		}

		exists, err := qs.Exists()
		if err != nil {
			t.Fatalf("Exists failed: %v", err)
		}
		if exists != (len(expected) > 0) {
			t.Fatalf("Exists() = %v, want %v", exists, len(expected) > 0)
		}

		firstRow, firstErr := qs.First()
		lastRow, lastErr := qs.Last()
		if len(expected) == 0 {
			if !errors.Is(firstErr, errors.NoRows) {
				t.Fatalf("empty First() err = %v, want errors.NoRows", firstErr)
			}
			if !errors.Is(lastErr, errors.NoRows) {
				t.Fatalf("empty Last() err = %v, want errors.NoRows", lastErr)
			}
		} else {
			if firstErr != nil || firstRow.Object.ID != expected[0].ID {
				t.Fatalf("First() = (%v, %v), want ID=%d", firstRow, firstErr, expected[0].ID)
			}
			if lastErr != nil || lastRow.Object.ID != expected[len(expected)-1].ID {
				t.Fatalf("Last() = (%v, %v), want ID=%d", lastRow, lastErr, expected[len(expected)-1].ID)
			}
		}

		// Apply Limit / Offset if non-zero limit.
		pagedQS := qs
		pagedExpected := expected
		limit := int(limitRaw % 20)
		offset := int(offsetRaw % 20)
		if limit > 0 {
			pagedQS = pagedQS.Limit(limit).Offset(offset)
			if offset >= len(pagedExpected) {
				pagedExpected = nil
			} else {
				end := min(offset+limit, len(pagedExpected))
				pagedExpected = pagedExpected[offset:end]
			}
		}

		rows, err := pagedQS.All()
		if err != nil {
			t.Fatalf("All() failed: %v", err)
		}
		gotIDs := make([]int64, len(rows))
		for i, r := range rows {
			gotIDs[i] = r.Object.ID
		}
		wantIDs := make([]int64, len(pagedExpected))
		for i, it := range pagedExpected {
			wantIDs[i] = it.ID
		}
		if !slices.Equal(gotIDs, wantIDs) {
			t.Fatalf("All() IDs = %v, oracle = %v (SQL: %s)", gotIDs, wantIDs, pagedQS.QueryAll().SQL())
		}

		// ValuesList must agree with All() on every row.
		vlist, err := pagedQS.ValuesList("ID", "Score")
		if err != nil {
			t.Fatalf("ValuesList failed: %v", err)
		}
		if len(vlist) != len(wantIDs) {
			t.Fatalf("ValuesList len=%d != want %d", len(vlist), len(wantIDs))
		}
		for i, row := range vlist {
			if row[0].(int64) != wantIDs[i] {
				t.Fatalf("ValuesList[%d] ID = %v, want %d", i, row[0], wantIDs[i])
			}
		}
	})
}

// FuzzRelationsSelectVsPreload fuzzes combinations of Select, SelectRelated, Preload,
// hybrid Select+Preload, overlapping Select fields, filters, and early IterAll breaks,
// asserting that every loading strategy produces the exact same deduplicated object graph.
func FuzzRelationsSelectVsPreload(f *testing.F) {
	f.Add(uint8(0), uint8(0), uint8(1), uint8(0))
	f.Add(uint8(3), uint8(2), uint8(2), uint8(1))
	f.Add(uint8(7), uint8(4), uint8(0), uint8(3))
	f.Add(uint8(15), uint8(1), uint8(5), uint8(2))

	f.Fuzz(func(t *testing.T, filterMode uint8, selectVariant uint8, breakAt uint8, graphMode uint8) {
		if graphMode%2 == 0 {
			// Author -> Profile (O2O, nullable) + Books (RevFK, 0..N) + Books.Tags (M2M, 0..N)
			base := queries.GetQuerySet(&FuzzAuthor{}).OrderBy("ID")
			switch filterMode % 4 {
			case 1:
				base = base.Filter("Profile__isnull", false)
			case 2:
				base = base.Filter("Name__in", "Alice", "Carol", "EmptyAuthor")
			case 3:
				base = base.Reverse()
			}

			var selQS *queries.QuerySet[*FuzzAuthor]
			switch selectVariant % 3 {
			case 0:
				selQS = base.Select("*", "Profile.*", "Books.*", "Books.Tags.*")
			case 1:
				selQS = base.Select("*", "Name", "Profile.*", "Books.*", "Books.Title", "Books.Tags.*", "Books.Tags.Label")
			case 2:
				selQS = base.Select("*", "Profile.*", "Books.*").Preload("Books.Tags")
			}
			preQS := base.Preload("Profile", "Books", "Books.Tags")

			selRows, err := selQS.All()
			if err != nil {
				t.Fatalf("Select/Hybrid Author graph failed: %v", err)
			}
			preRows, err := preQS.All()
			if err != nil {
				t.Fatalf("Preload Author graph failed: %v", err)
			}

			if !equalAuthorGraphs(selRows, preRows) {
				t.Fatalf("Author graph mismatch between Select(variant=%d) and Preload (filter=%d)", selectVariant%3, filterMode%4)
			}

			// Exercise IterAll early break on the multi-join Select queryset.
			_, seq, err := selQS.IterAll()
			if err != nil {
				t.Fatalf("IterAll failed: %v", err)
			}
			seen := 0
			stop := int(breakAt % 5)
			for _, iterErr := range seq {
				if iterErr != nil {
					t.Fatalf("IterAll yielded error: %v", iterErr)
				}
				if seen == stop {
					break
				}
				seen++
			}
		} else {
			// Book -> Author (FK, nullable) + Tags (M2M) + Tags.Books (2-hop M2M)
			base := queries.GetQuerySet(&FuzzBook{}).OrderBy("ID")
			switch filterMode % 4 {
			case 1:
				base = base.Filter("Rating__gte", int64(2))
			case 2:
				base = base.Filter("Author__isnull", false)
			case 3:
				base = base.Reverse()
			}

			var selQS *queries.QuerySet[*FuzzBook]
			switch selectVariant % 3 {
			case 0:
				selQS = base.Select("*", "Author.*", "Tags.*", "Tags.Books.*")
			case 1:
				selQS = base.Select("*", "Title", "Author.*", "Tags.*", "Tags.Label", "Tags.Books.*", "Tags.Books.Title")
			case 2:
				selQS = base.Select("*", "Author.*", "Tags.*").Preload("Tags.Books")
			}
			preQS := base.Preload("Author", "Tags", "Tags.Books")

			selRows, err := selQS.All()
			if err != nil {
				t.Fatalf("Select/Hybrid Book 2-hop graph failed: %v", err)
			}
			preRows, err := preQS.All()
			if err != nil {
				t.Fatalf("Preload Book 2-hop graph failed: %v", err)
			}

			if !equalBookGraphs(selRows, preRows) {
				t.Fatalf("Book 2-hop graph mismatch between Select(variant=%d) and Preload (filter=%d)", selectVariant%3, filterMode%4)
			}
		}
	})
}

// FuzzCRUDRoundTrip executes fuzzed sequences of Create, GetOrCreate, Update,
// ExplicitSave, BulkCreate, BatchCreate, BatchUpdate, and Delete inside a rolled-back
// transaction, comparing DB state against an in-memory map oracle.
func FuzzCRUDRoundTrip(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4}, "normal", "payload", int64(7))
	f.Add([]byte{0, 2, 0, 5, 6}, `'; DROP TABLE qs_fuzz_crud_items; --`, `a%b_c\d?e$1`, int64(-42))
	f.Add([]byte{4, 3, 2, 1, 6}, `"quoted"`, "O'Reilly\n\t`bt`", int64(0))
	f.Add([]byte{0, 3, 5, 6}, "", "", int64(12345))

	f.Fuzz(func(t *testing.T, ops []byte, nameSeed string, payloadSeed string, countSeed int64) {
		if !utf8.ValidString(nameSeed) || !utf8.ValidString(payloadSeed) ||
			strings.ContainsRune(nameSeed, 0) || strings.ContainsRune(payloadSeed, 0) {
			return
		}
		if len(nameSeed) > 48 {
			nameSeed = nameSeed[:48]
		}
		if len(payloadSeed) > 64 {
			payloadSeed = payloadSeed[:64]
		}
		if len(ops) > 16 {
			ops = ops[:16]
		}

		ctx, tx, err := queries.StartTransaction(context.Background())
		if err != nil {
			t.Fatalf("StartTransaction failed: %v", err)
		}
		defer tx.Rollback(ctx)

		qs := queries.GetQuerySet(&FuzzCRUDItem{}).WithContext(ctx)

		type memRec struct {
			Name    string
			Payload string
			Count   int64
			Flag    bool
			Tag     *string
		}
		oracle := make(map[int64]memRec)
		var ids []int64

		for i, op := range ops {
			switch op % 7 {
			case 0: // Create
				var tag *string
				if op&8 != 0 {
					v := payloadSeed
					tag = &v
				}
				rec, err := qs.Create(&FuzzCRUDItem{
					Name:    nameSeed,
					Payload: payloadSeed,
					Count:   countSeed + int64(i),
					Flag:    i%2 == 0,
					Tag:     tag,
				})
				if err != nil {
					t.Fatalf("Create failed: %v", err)
				}
				oracle[rec.ID] = memRec{rec.Name, rec.Payload, rec.Count, rec.Flag, rec.Tag}
				ids = append(ids, rec.ID)

			case 1: // GetOrCreate
				rec, created, err := qs.Filter("Name", nameSeed).GetOrCreate(&FuzzCRUDItem{
					Name:    nameSeed,
					Payload: payloadSeed,
					Count:   countSeed,
					Flag:    true,
				})
				if err != nil {
					// MultipleObjectsReturned is expected if two rows already share nameSeed.
					if errors.Is(err, errors.MultipleRows) {
						continue
					}
					t.Fatalf("GetOrCreate failed: %v", err)
				}
				if created {
					oracle[rec.ID] = memRec{rec.Name, rec.Payload, rec.Count, rec.Flag, rec.Tag}
					ids = append(ids, rec.ID)
				}

			case 2: // Update (with ExplicitSave so zero values always persist)
				if len(ids) == 0 {
					continue
				}
				targetID := ids[int(op)%len(ids)]
				cur, ok := oracle[targetID]
				if !ok {
					continue
				}
				obj := &FuzzCRUDItem{
					ID:      targetID,
					Name:    payloadSeed,
					Payload: nameSeed,
					Count:   0,
					Flag:    !cur.Flag,
				}
				n, err := qs.ExplicitSave().Filter("ID", targetID).Select("Name", "Payload", "Count", "Flag").Update(obj)
				if err != nil {
					t.Fatalf("Update failed: %v", err)
				}
				if n != 1 {
					t.Fatalf("Update affected = %d, want 1", n)
				}
				cur.Name = obj.Name
				cur.Payload = obj.Payload
				cur.Count = obj.Count
				cur.Flag = obj.Flag
				oracle[targetID] = cur

			case 3: // BulkCreate
				batch := []*FuzzCRUDItem{
					{Name: nameSeed, Payload: payloadSeed, Count: countSeed, Flag: true},
					{Name: payloadSeed, Payload: nameSeed, Count: countSeed + 1, Flag: false},
				}
				created, err := qs.BulkCreate(batch)
				if err != nil {
					t.Fatalf("BulkCreate failed: %v", err)
				}
				for _, r := range created {
					oracle[r.ID] = memRec{r.Name, r.Payload, r.Count, r.Flag, r.Tag}
					ids = append(ids, r.ID)
				}

			case 4: // BatchCreate
				batch := []*FuzzCRUDItem{
					{Name: nameSeed, Payload: payloadSeed, Count: countSeed + 2, Flag: false},
				}
				created, err := qs.BatchCreate(batch)
				if err != nil {
					t.Fatalf("BatchCreate failed: %v", err)
				}
				for _, r := range created {
					oracle[r.ID] = memRec{r.Name, r.Payload, r.Count, r.Flag, r.Tag}
					ids = append(ids, r.ID)
				}

			case 5: // BatchUpdate
				if len(ids) == 0 {
					continue
				}
				targetID := ids[int(op)%len(ids)]
				cur, ok := oracle[targetID]
				if !ok {
					continue
				}
				obj := &FuzzCRUDItem{ID: targetID, Name: cur.Name, Payload: "batch:" + payloadSeed, Count: cur.Count + 5, Flag: cur.Flag}
				n, err := qs.Select("Payload", "Count").BatchUpdate([]*FuzzCRUDItem{obj})
				if err != nil {
					t.Fatalf("BatchUpdate failed: %v", err)
				}
				if n != 1 {
					t.Fatalf("BatchUpdate affected = %d, want 1", n)
				}
				cur.Payload = obj.Payload
				cur.Count = obj.Count
				oracle[targetID] = cur

			case 6: // Delete
				if len(ids) == 0 {
					continue
				}
				idx := int(op) % len(ids)
				targetID := ids[idx]
				ids = slices.Delete(ids, idx, idx+1)
				n, err := qs.Filter("ID", targetID).Delete()
				if err != nil {
					t.Fatalf("Delete failed: %v", err)
				}
				if n != 1 {
					t.Fatalf("Delete affected = %d, want 1", n)
				}
				delete(oracle, targetID)
			}
		}

		// Verify DB matches oracle identically.
		rows, err := qs.All()
		if err != nil {
			t.Fatalf("final All() failed: %v", err)
		}
		if len(rows) != len(oracle) {
			t.Fatalf("final row count = %d, oracle = %d", len(rows), len(oracle))
		}
		for _, r := range rows {
			want, ok := oracle[r.Object.ID]
			if !ok {
				t.Fatalf("unexpected row ID=%d in DB", r.Object.ID)
			}
			if r.Object.Name != want.Name || r.Object.Payload != want.Payload || r.Object.Count != want.Count || r.Object.Flag != want.Flag {
				t.Fatalf("row ID=%d mismatch:\n got:  %+v\n want: %+v", r.Object.ID, r.Object, want)
			}
			if (r.Object.Tag == nil) != (want.Tag == nil) || (r.Object.Tag != nil && *r.Object.Tag != *want.Tag) {
				t.Fatalf("row ID=%d Tag mismatch: got %v, want %v", r.Object.ID, r.Object.Tag, want.Tag)
			}
		}
	})
}

func equalAuthorGraphs(a, b queries.Rows[*FuzzAuthor]) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		oa, ob := a[i].Object, b[i].Object
		if oa.ID != ob.ID || oa.Name != ob.Name {
			return false
		}
		if (oa.Profile == nil) != (ob.Profile == nil) {
			return false
		}
		if oa.Profile != nil && (oa.Profile.ID != ob.Profile.ID || oa.Profile.Bio != ob.Profile.Bio) {
			return false
		}
		var ba, bb []*FuzzBook
		if oa.Books != nil {
			ba = slices.Clone(oa.Books.AsList())
		}
		if ob.Books != nil {
			bb = slices.Clone(ob.Books.AsList())
		}
		if len(ba) != len(bb) {
			return false
		}
		slices.SortFunc(ba, func(x, y *FuzzBook) int { return cmp.Compare(x.ID, y.ID) })
		slices.SortFunc(bb, func(x, y *FuzzBook) int { return cmp.Compare(x.ID, y.ID) })
		for j := range ba {
			if ba[j].ID != bb[j].ID || ba[j].Title != bb[j].Title {
				return false
			}
			var ta, tb []int64
			if ba[j].Tags != nil {
				for _, tg := range ba[j].Tags.AsList() {
					ta = append(ta, tg.Object.ID)
				}
			}
			if bb[j].Tags != nil {
				for _, tg := range bb[j].Tags.AsList() {
					tb = append(tb, tg.Object.ID)
				}
			}
			slices.Sort(ta)
			slices.Sort(tb)
			if !slices.Equal(ta, tb) {
				return false
			}
		}
	}
	return true
}

func equalBookGraphs(a, b queries.Rows[*FuzzBook]) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		oa, ob := a[i].Object, b[i].Object
		if oa.ID != ob.ID || oa.Title != ob.Title {
			return false
		}
		if (oa.Author == nil) != (ob.Author == nil) {
			return false
		}
		if oa.Author != nil && (oa.Author.ID != ob.Author.ID || oa.Author.Name != ob.Author.Name) {
			return false
		}
		var ta, tb []*FuzzTag
		if oa.Tags != nil {
			for _, rel := range oa.Tags.AsList() {
				ta = append(ta, rel.Object)
			}
		}
		if ob.Tags != nil {
			for _, rel := range ob.Tags.AsList() {
				tb = append(tb, rel.Object)
			}
		}
		if len(ta) != len(tb) {
			return false
		}
		slices.SortFunc(ta, func(x, y *FuzzTag) int { return cmp.Compare(x.ID, y.ID) })
		slices.SortFunc(tb, func(x, y *FuzzTag) int { return cmp.Compare(x.ID, y.ID) })
		for j := range ta {
			if ta[j].ID != tb[j].ID || ta[j].Label != tb[j].Label {
				return false
			}
			var ra, rb []int64
			if ta[j].Books != nil {
				for _, b2 := range ta[j].Books.AsList() {
					ra = append(ra, b2.Object.ID)
				}
			}
			if tb[j].Books != nil {
				for _, b2 := range tb[j].Books.AsList() {
					rb = append(rb, b2.Object.ID)
				}
			}
			slices.Sort(ra)
			slices.Sort(rb)
			if !slices.Equal(ra, rb) {
				return false
			}
		}
	}
	return true
}
