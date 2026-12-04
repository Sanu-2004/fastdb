package documents

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"sync"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const indexIntegrationSort = `"sort":[{"field":"/code","direction":"asc"}]`

func assertIndexedDocuments(t *testing.T, store *Store, want ...Document) {
	t.Helper()
	ctx := context.Background()
	result, err := store.Query(ctx, "items", []byte(`{"index":"code",`+indexIntegrationSort+"}"))
	check(t, err)
	plain, err := store.Query(ctx, "items", []byte("{"+indexIntegrationSort+"}"))
	check(t, err)
	if result.HasMore || len(result.Documents) != len(want) || len(plain.Documents) != len(want) {
		t.Fatalf("indexed results %+v, scan %+v, expected %d records", result, plain, len(want))
	}
	for i, expected := range want {
		for _, actual := range []Document{result.Documents[i], plain.Documents[i]} {
			if actual.ID != expected.ID || actual.Revision != expected.Revision || !bytes.Equal(actual.JSON, expected.JSON) {
				t.Fatalf("result %d = %+v, want %+v", i, actual, expected)
			}
		}
	}
}

func TestDocumentIntegrationIndexedBatchWALRecovery(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode fastdb.Mode
		save func(*fastdb.DB) error
	}{
		{"lsm", fastdb.LSM, (*fastdb.DB).Flush},
		{"persistent-memory", fastdb.MemoryPersistent, (*fastdb.DB).Checkpoint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			options := fastdb.Options{Mode: tc.mode, Path: t.TempDir()}
			db, cat, store := openTest(t, options)
			_, err := cat.Create("items")
			check(t, err)
			policy, _, err := store.SetSchema("items", 0, SchemaSpec{Mode: Strict,
				JSON: []byte(`{"required":["code"],"properties":{"code":{"type":"string"}}}`)}, SchemaChangeOptions{})
			check(t, err)
			a, err := store.Insert("items", []byte(`{"_id":"a","code":"one"}`))
			check(t, err)
			b, err := store.Insert("items", []byte(`{"_id":"b","code":"two"}`))
			check(t, err)
			index, err := store.CreateIndex(ctx, "items", IndexSpec{Name: "code", Unique: true,
				Fields: []QueryOrder{{Field: "/code", Direction: "asc"}}})
			check(t, err)
			check(t, tc.save(db))

			complete, err := store.WriteBatch("items", []DocumentMutation{
				{Kind: MutationUpdate, ID: a.ID, ExpectedRevision: a.Revision,
					JSON: []byte(`{"condition":{"/code":{"$eq":"one"}},"update":{"$set":{"/code":"three"}}}`)},
				{Kind: MutationInsert, ID: "c", JSON: []byte(`{"code":"one"}`)},
			})
			check(t, err)
			assertIndexedDocuments(t, store, complete[1], complete[0], b)
			wal, before := documentWAL(t, options.Path)
			tail := []DocumentMutation{
				{Kind: MutationDelete, ID: complete[1].ID, ExpectedRevision: complete[1].Revision},
				{Kind: MutationReplace, ID: b.ID, ExpectedRevision: b.Revision, JSON: []byte(`{"code":"one"}`)},
				{Kind: MutationInsert, ID: "d", JSON: []byte(`{"code":"two"}`)},
			}
			written, err := store.WriteBatch("items", tail)
			check(t, err)
			assertIndexedDocuments(t, store, written[1], complete[0], written[2])
			path, size := documentWAL(t, options.Path)
			if path != wal || size <= before+1 {
				t.Fatalf("successor did not append one frame to fixture WAL: %d to %d", before, size)
			}
			check(t, db.Close())
			check(t, os.Truncate(wal, size-1))

			db, _, store = openTest(t, options)
			assertIndexedDocuments(t, store, complete[1], complete[0], b)
			assertIndexEntryCount(t, store, "items", index.ID, 3)
			_, err = store.Get("items", "d")
			status(t, err, fastdb.NotFound)
			path, size = documentWAL(t, options.Path)
			if path != wal || size != before {
				t.Fatalf("torn indexed batch was not trimmed: %s at %d, want %s at %d", path, size, wal, before)
			}
			activePolicy, err := store.GetSchema("items")
			check(t, err)
			if activePolicy.Mode != Strict || activePolicy.Version != policy.Version {
				t.Fatalf("reopened schema = %+v", activePolicy)
			}
			_, err = store.Insert("items", []byte(`{"_id":"missing-code"}`))
			status(t, err, ErrSchemaViolation)
			for _, code := range []string{"one", "two", "three"} {
				_, err = store.Insert("items", fmt.Appendf(nil, `{"_id":"duplicate","code":%q}`, code))
				status(t, err, fastdb.Conflict)
			}
			retried, err := store.WriteBatch("items", tail)
			check(t, err)
			check(t, db.Close())
			_, _, store = openTest(t, options)
			assertIndexedDocuments(t, store, retried[1], complete[0], retried[2])
			assertIndexEntryCount(t, store, "items", index.ID, 3)
			_, err = store.Get("items", "c")
			status(t, err, fastdb.NotFound)
		})
	}
}

func TestDocumentIntegrationUniqueIndexAfterSchemaTransition(t *testing.T) {
	ctx := context.Background()
	db, cat, store := openTest(t, fastdb.Options{})
	_, err := cat.Create("items")
	check(t, err)
	schema := []byte(`{"required":["code","active"],"properties":{"code":{"type":"string"},"active":{"const":true}}}`)
	previous, _, err := store.SetSchema("items", 0, SchemaSpec{Mode: Warn, JSON: schema}, SchemaChangeOptions{})
	check(t, err)
	_, err = store.CreateIndex(ctx, "items", IndexSpec{Name: "code", Unique: true,
		Fields: []QueryOrder{{Field: "/code", Direction: "asc"}}})
	check(t, err)
	entry, err := cat.Get("items")
	check(t, err)
	stale, err := store.loadPolicy(entry)
	check(t, err)
	otherStore, err := Open(db)
	check(t, err)
	active, _, err := otherStore.SetSchema("items", previous.Version, SchemaSpec{Mode: Strict, JSON: schema}, SchemaChangeOptions{})
	check(t, err)
	oldKey, err := store.documentKey(entry, "stale")
	check(t, err)
	_, err = store.commitDocument(entry, oldKey, fastdb.ExpectAbsent, []byte(`{"_id":"stale","code":"only"}`), &stale)
	status(t, err, fastdb.Conflict)
	_, err = store.Get("items", "stale")
	status(t, err, fastdb.NotFound)
	_, err = store.Insert("items", []byte(`{"_id":"invalid","code":"only"}`))
	status(t, err, ErrSchemaViolation)

	type result struct {
		doc Document
		err error
	}
	results := make(chan result, 8)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := range cap(results) {
		workers.Go(func() {
			<-start
			doc, err := otherStore.Insert("items", fmt.Appendf(nil, `{"_id":"r%d","code":"only","active":true}`, i))
			results <- result{doc, err}
		})
	}
	close(start)
	workers.Wait()
	close(results)
	var winner Document
	for outcome := range results {
		if outcome.err != nil {
			status(t, outcome.err, fastdb.Conflict)
			continue
		}
		if winner.ID != "" {
			t.Fatal("more than one writer acquired the unique claim")
		}
		winner = outcome.doc
	}
	if winner.ID == "" {
		t.Fatal("stale schema attempt left an orphan unique claim")
	}
	assertIndexedDocuments(t, store, winner)
	latest, err := store.GetSchema("items")
	check(t, err)
	history, err := store.SchemaAt("items", previous.Version)
	check(t, err)
	if latest.Mode != Strict || latest.Version != active.Version || history.Mode != Warn {
		t.Fatalf("schema versions: current %+v, previous %+v", latest, history)
	}
}
