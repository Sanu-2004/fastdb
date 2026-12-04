package documents

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestManagedIndexLifecycleAndQueryParity(t *testing.T) {
	ctx := context.Background()
	opt := fastdb.Options{Mode: fastdb.LSM, Path: t.TempDir()}
	db, cat, store := openTest(t, opt)
	_, err := cat.Create("items")
	check(t, err)
	for _, input := range []string{
		`{"_id":"a","group":"x","score":9007199254740993}`,
		`{"_id":"b","group":"x","score":9007199254740992}`,
		`{"_id":"c","group":"y","score":3}`,
		`{"_id":"d","group":"x","score":1}`,
	} {
		_, err := store.Insert("items", []byte(input))
		check(t, err)
	}
	spec := IndexSpec{Name: "by-score", Fields: []QueryOrder{{Field: "/group", Direction: "asc"}, {Field: "/score", Direction: "desc"}}}
	index, err := store.CreateIndex(ctx, "items", spec)
	check(t, err)
	_, err = store.CreateIndex(ctx, "items", spec)
	status(t, err, fastdb.Conflict)
	query := `"sort":[{"field":"/group","direction":"asc"},{"field":"/score","direction":"desc"}],"limit":2,"filter":{"/group":{"$eq":"x"}},"projection":["/score"]`
	firstQuery := "{" + query + "}"
	hintQuery := `{"index":"by-score",` + query + "}"

	assertParity := func(want []string) {
		t.Helper()
		plain, err := store.Query(ctx, "items", []byte(firstQuery))
		check(t, err)
		first, err := store.Query(ctx, "items", []byte(hintQuery))
		check(t, err)
		if first.Stats.Plan != "index_scan" || len(first.Documents) != len(plain.Documents) ||
			first.HasMore != plain.HasMore {
			t.Fatalf("index result %+v, scan %+v", first, plain)
		}
		var ids []string
		for i := range first.Documents {
			ids = append(ids, first.Documents[i].ID)
			if first.Documents[i].ID != plain.Documents[i].ID ||
				string(first.Documents[i].JSON) != string(plain.Documents[i].JSON) ||
				first.Documents[i].Revision != plain.Documents[i].Revision {
				t.Fatalf("page values differ: %+v and %+v", first.Documents, plain.Documents)
			}
		}
		if first.HasMore {
			second, err := store.Query(ctx, "items", fmt.Appendf(nil, `{"index":"by-score","cursor":%q,%s}`, first.NextCursor, query))
			check(t, err)
			for _, doc := range second.Documents {
				ids = append(ids, doc.ID)
			}
			if second.HasMore {
				t.Fatalf("unexpected third page: %+v", second)
			}
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("indexed IDs %v, want %v", ids, want)
		}
	}
	assertParity([]string{"a", "b", "d"})
	plan, err := store.ExplainQuery(ctx, "items", []byte(hintQuery))
	check(t, err)
	if plan.Strategy != "index_scan" || plan.Index != spec.Name {
		t.Fatalf("wrong explain plan: %+v", plan)
	}
	_, err = store.Query(ctx, "items", []byte(`{"index":"by-score","sort":[{"field":"/group","direction":"desc"}]}`))
	status(t, err, fastdb.Unsupported)
	a, err := store.Get("items", "a")
	check(t, err)
	_, err = store.Patch("items", a.ID, a.Revision, []byte(`[{"op":"replace","path":"/group","value":"y"}]`))
	check(t, err)
	d, err := store.Get("items", "d")
	check(t, err)
	_, err = store.Update("items", d.ID, d.Revision, []byte(`{"update":{"$inc":{"/score":9007199254740992}}}`))
	check(t, err)
	b, err := store.Get("items", "b")
	check(t, err)
	_, err = store.WriteBatch("items", []DocumentMutation{
		{Kind: MutationDelete, ID: b.ID, ExpectedRevision: b.Revision},
		{Kind: MutationInsert, ID: "e", JSON: []byte(`{"group":"x","score":2}`)},
	})
	check(t, err)
	assertParity([]string{"d", "e"})
	assertIndexEntryCount(t, store, "items", index.ID, 4)
	check(t, db.Flush())
	check(t, db.Close())
	db, _, store = openTest(t, opt)
	got, err := store.ListIndexes("items")
	check(t, err)
	if len(got) != 1 || got[0].ID != index.ID || !slices.Equal(got[0].Fields, spec.Fields) {
		t.Fatalf("index metadata did not reopen: %+v", got)
	}
	assertParity([]string{"d", "e"})
	fresh, err := store.RebuildIndex(ctx, "items", index.Name, index.ID)
	check(t, err)
	if fresh.ID <= index.ID {
		t.Fatalf("rebuild reused an ID: %+v", fresh)
	}
	assertIndexEntryCount(t, store, "items", index.ID, 0)
	status(t, store.DropIndex(ctx, "items", index.Name, index.ID), fastdb.Conflict)
	assertParity([]string{"d", "e"})
	check(t, store.DropIndex(ctx, "items", fresh.Name, fresh.ID))
	assertIndexEntryCount(t, store, "items", fresh.ID, 0)
	_, err = store.Query(ctx, "items", []byte(hintQuery))
	status(t, err, fastdb.NotFound)
	recreated, err := store.CreateIndex(ctx, "items", spec)
	check(t, err)
	if recreated.ID <= fresh.ID {
		t.Fatalf("recreated index reused an ID: %+v", recreated)
	}
	assertParity([]string{"d", "e"})
}

func assertIndexEntryCount(t *testing.T, store *Store, collection string, id uint64, want int) {
	t.Helper()
	entry, err := store.catalog.Get(collection)
	check(t, err)
	space, err := indexSpace(entry)
	check(t, err)
	bounds, err := space.PrefixRange(indexPrefix(indexEntryKind, id), nil, store.keyBytes)
	check(t, err)
	page, err := store.db.ScanRange(bounds, 32)
	check(t, err)
	defer page.Close()
	count := 0
	for {
		_, err := page.Next()
		if err == io.EOF {
			break
		}
		check(t, err)
		count++
	}
	if count != want {
		t.Fatalf("index %d has %d entries, want %d", id, count, want)
	}
}

func TestManagedIndexPublicationInvalidatesStagedWriter(t *testing.T) {
	ctx := context.Background()
	_, cat, store := openTest(t, fastdb.Options{})
	entry, err := cat.Create("items")
	check(t, err)
	policy, err := store.loadPolicy(entry)
	check(t, err)
	key, err := store.documentKey(entry, "late")
	check(t, err)
	index, err := store.CreateIndex(ctx, "items", IndexSpec{Name: "by-value",
		Fields: []QueryOrder{{Field: "/n", Direction: "asc"}}})
	check(t, err)
	value := []byte(`{"_id":"late","n":3}`)
	_, err = store.commitDocument(entry, key, fastdb.ExpectAbsent, value, &policy)
	status(t, err, fastdb.Conflict)
	_, err = store.Get("items", "late")
	status(t, err, fastdb.NotFound)
	assertIndexEntryCount(t, store, "items", index.ID, 0)
	_, err = store.Insert("items", value)
	check(t, err)
	assertIndexEntryCount(t, store, "items", index.ID, 1)
}

func TestManagedUniqueIndexRacesSwapsAndRollback(t *testing.T) {
	ctx := context.Background()
	_, cat, store := openTest(t, fastdb.Options{})
	_, err := cat.Create("items")
	check(t, err)
	_, err = store.CreateIndex(ctx, "items", IndexSpec{Name: "unique-code", Unique: true,
		Fields: []QueryOrder{{Field: "/code", Direction: "asc"}}})
	check(t, err)
	type result struct {
		doc Document
		err error
	}
	results := make(chan result, 12)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := range cap(results) {
		workers.Go(func() {
			<-start
			doc, err := store.Insert("items", fmt.Appendf(nil, `{"_id":"r%d","code":9007199254740993}`, i))
			results <- result{doc, err}
		})
	}
	close(start)
	workers.Wait()
	close(results)
	var winner Document
	for result := range results {
		if result.err != nil {
			status(t, result.err, fastdb.Conflict)
		} else {
			if winner.ID != "" {
				t.Fatal("two documents acquired the same unique key")
			}
			winner = result.doc
		}
	}
	if winner.ID == "" {
		t.Fatal("no contender acquired the unique key")
	}
	_, err = store.Insert("items", []byte(`{"_id":"equivalent","code":9.007199254740993e15}`))
	status(t, err, fastdb.Conflict)
	other, err := store.Insert("items", []byte(`{"_id":"other","code":2}`))
	check(t, err)
	_, err = store.Replace("items", other.ID, other.Revision, []byte(`{"code":9007199254740993}`))
	status(t, err, fastdb.Conflict)
	swapped, err := store.WriteBatch("items", []DocumentMutation{
		{Kind: MutationReplace, ID: winner.ID, ExpectedRevision: winner.Revision, JSON: []byte(`{"code":2}`)},
		{Kind: MutationReplace, ID: other.ID, ExpectedRevision: other.Revision, JSON: []byte(`{"code":9007199254740993}`)},
	})
	check(t, err)
	_, err = store.WriteBatch("items", []DocumentMutation{
		{Kind: MutationInsert, ID: "free", JSON: []byte(`{"code":8}`)},
		{Kind: MutationInsert, ID: "duplicate", JSON: []byte(`{"code":2}`)},
	})
	status(t, err, fastdb.Conflict)
	_, err = store.Get("items", "free")
	status(t, err, fastdb.NotFound)
	check(t, store.Delete("items", swapped[1].ID, swapped[1].Revision))
	_, err = store.Insert("items", []byte(`{"_id":"reused","code":9007199254740993}`))
	check(t, err)
}

func TestManagedIndexBuildRefusalsLeaveNoCatalog(t *testing.T) {
	ctx := context.Background()
	_, cat, store := openTest(t, fastdb.Options{})
	for _, collection := range []string{"duplicates", "complex", "wide"} {
		_, err := cat.Create(collection)
		check(t, err)
	}
	for _, row := range []struct{ collection, input string }{
		{"duplicates", `{"_id":"a","k":1}`},
		{"duplicates", `{"_id":"b","k":1.0}`},
		{"complex", `{"_id":"a","k":["v"]}`},
		{"wide", `{"_id":"a","k":"` + strings.Repeat("wide", int(store.keyBytes)/4+1) + `"}`},
	} {
		_, err := store.Insert(row.collection, []byte(row.input))
		check(t, err)
	}
	spec := IndexSpec{Name: "key", Unique: true, Fields: []QueryOrder{{Field: "/k", Direction: "asc"}}}
	for _, tc := range []struct {
		collection string
		status     error
	}{{"duplicates", fastdb.Conflict}, {"complex", fastdb.Unsupported}, {"wide", fastdb.LimitExceeded}} {
		_, err := store.CreateIndex(ctx, tc.collection, spec)
		status(t, err, tc.status)
		indexes, err := store.ListIndexes(tc.collection)
		check(t, err)
		if len(indexes) != 0 {
			t.Fatalf("failed build published metadata for %s: %+v", tc.collection, indexes)
		}
		_, err = store.Get(tc.collection, "a")
		check(t, err)
	}
}

func TestManagedIndexOversizedFilterMatchesScan(t *testing.T) {
	config, err := fastdb.ResolveOptions(fastdb.Options{})
	check(t, err)
	config.Limits.MaxKeyBytes = 64
	_, cat, store := openTest(t, fastdb.Options{Config: &config})
	_, err = cat.Create("items")
	check(t, err)
	ctx := context.Background()
	_, err = store.CreateIndex(ctx, "items", IndexSpec{Name: "by-value",
		Fields: []QueryOrder{{Field: "/k", Direction: "asc"}}})
	check(t, err)
	_, err = store.Insert("items", []byte(`{"_id":"a","k":"small"}`))
	check(t, err)
	fields := fmt.Sprintf(`"filter":{"/k":{"$eq":%q}},"sort":[{"field":"/k","direction":"asc"}]`, strings.Repeat("x", 200))
	scan, err := store.Query(ctx, "items", []byte("{"+fields+"}"))
	check(t, err)
	indexed, err := store.Query(ctx, "items", []byte(`{"index":"by-value",`+fields+"}"))
	check(t, err)
	if len(scan.Documents) != 0 || len(indexed.Documents) != 0 {
		t.Fatalf("impossible indexed equality returned data: %+v and %+v", scan, indexed)
	}
}

func TestManagedIndexRechecksExpiredDocumentAndUniqueOwner(t *testing.T) {
	ctx := context.Background()
	db, cat, store := openTest(t, fastdb.Options{})
	entry, err := cat.Create("items")
	check(t, err)
	_, err = store.CreateIndex(ctx, "items", IndexSpec{Name: "lease", Unique: true, Fields: []QueryOrder{{Field: "/k", Direction: "asc"}}})
	check(t, err)
	doc, err := store.Insert("items", []byte(`{"_id":"expired","k":"one"}`))
	check(t, err)
	key, err := store.documentKey(entry, doc.ID)
	check(t, err)
	// The managed API has no document TTL. Expire the underlying document
	// deliberately in this fixture to exercise stale index entry handling.
	check(t, db.PutWithTTL(key, doc.JSON, 1))
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, _, err := db.Get(key)
		if err == fastdb.NotFound {
			break
		}
		check(t, err)
		if time.Now().After(deadline) {
			t.Fatal("document TTL did not elapse")
		}
		time.Sleep(time.Millisecond)
	}
	query := []byte(`{"index":"lease","sort":[{"field":"/k","direction":"asc"}]}`)
	result, err := store.Query(ctx, "items", query)
	check(t, err)
	if len(result.Documents) != 0 {
		t.Fatalf("scan resurrected an expired document: %+v", result)
	}
	_, err = store.Insert("items", []byte(`{"_id":"live","k":"one"}`))
	check(t, err)
	result, err = store.Query(ctx, "items", query)
	check(t, err)
	if len(result.Documents) != 1 || result.Documents[0].ID != "live" {
		t.Fatalf("stale unique claim survived owner expiration: %+v", result)
	}
}
