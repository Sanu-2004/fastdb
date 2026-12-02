package documents

import (
	"bytes"
	"fmt"
	"sync"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestRevisionGuardedDocumentLifecycleAcrossReopen(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode fastdb.Mode
		save func(*fastdb.DB) error
	}{
		{"lsm", fastdb.LSM, (*fastdb.DB).Flush},
		{"checkpoint", fastdb.MemoryPersistent, (*fastdb.DB).Checkpoint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opt := fastdb.Options{Mode: tc.mode, Path: t.TempDir()}
			db, catalog, store := openTest(t, opt)
			_, err := catalog.Create("items")
			check(t, err)
			first, err := store.Insert("items", []byte(`{"_id":"fixed","removed":"old"}`))
			check(t, err)
			check(t, tc.save(db))

			_, err = store.Replace("items", "fixed", 0, []byte(`{}`))
			status(t, err, fastdb.InvalidArgument)
			status(t, store.Delete("items", "fixed", 0), fastdb.InvalidArgument)
			for _, value := range []string{`{"_id":"other"}`, `{"_rev":1}`, `{"data":1,"data":2}`} {
				_, err = store.Replace("items", "fixed", first.Revision, []byte(value))
				status(t, err, fastdb.InvalidArgument)
			}
			second, err := store.Replace("items", "fixed", first.Revision, []byte(`{"number":900719925474099312345678}`))
			check(t, err)
			if second.ID != first.ID || second.Revision <= first.Revision ||
				!bytes.Equal(second.JSON, []byte(`{"_id":"fixed","number":900719925474099312345678}`)) {
				t.Fatalf("replacement = %+v", second)
			}
			_, err = store.Replace("items", "fixed", first.Revision, []byte(`{}`))
			status(t, err, fastdb.Conflict)
			status(t, store.Delete("items", "fixed", first.Revision), fastdb.Conflict)
			check(t, db.Close())

			db, _, store = openTest(t, opt)
			got, err := store.Get("items", "fixed")
			check(t, err)
			if got.ID != second.ID || got.Revision != second.Revision || !bytes.Equal(got.JSON, second.JSON) {
				t.Fatalf("reopened replacement = %+v", got)
			}
			third, err := store.Replace("items", "fixed", got.Revision, []byte(`{"_id":"fixed","nested":[true]}`))
			check(t, err)
			check(t, store.Delete("items", "fixed", third.Revision))
			status(t, store.Delete("items", "fixed", third.Revision), fastdb.Conflict)
			check(t, db.Close())

			_, _, store = openTest(t, opt)
			_, err = store.Get("items", "fixed")
			status(t, err, fastdb.NotFound)
			fresh, err := store.Insert("items", []byte(`{"_id":"fixed"}`))
			check(t, err)
			if fresh.Revision <= third.Revision {
				t.Fatal("recreated document reused a revision")
			}
			status(t, store.Delete("items", "fixed", third.Revision), fastdb.Conflict)
		})
	}
}

func TestCompetingDocumentReplacementsAndDeletion(t *testing.T) {
	_, catalog, store := openTest(t, fastdb.Options{})
	_, err := catalog.Create("items")
	check(t, err)
	first, err := store.Insert("items", []byte(`{"_id":"fixed"}`))
	check(t, err)
	type result struct {
		doc Document
		err error
	}
	const count = 12
	races := make(chan result, count+1)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := range count {
		workers.Go(func() {
			<-start
			doc, err := store.Replace("items", "fixed", first.Revision, fmt.Appendf(nil, `{"attempt":%d}`, i))
			races <- result{doc, err}
		})
	}
	workers.Go(func() {
		<-start
		races <- result{err: store.Delete("items", "fixed", first.Revision)}
	})
	close(start)
	workers.Wait()
	close(races)
	successes := 0
	var winner Document
	for r := range races {
		if r.err == nil {
			successes++
			winner = r.doc
		} else {
			status(t, r.err, fastdb.Conflict)
		}
	}
	if successes != 1 {
		t.Fatalf("successful mutations = %d", successes)
	}
	got, err := store.Get("items", "fixed")
	if winner.Revision == 0 {
		status(t, err, fastdb.NotFound)
	} else {
		check(t, err)
		if got.Revision != winner.Revision || !bytes.Equal(got.JSON, winner.JSON) {
			t.Fatalf("winner = %+v, stored = %+v", winner, got)
		}
	}
}
