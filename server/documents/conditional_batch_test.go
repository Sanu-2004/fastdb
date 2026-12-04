package documents

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const reserveOne = `{"condition":{"/stock":{"$gte":1}},"update":{"$inc":{"/stock":-1,"/reserved":1}}}`

func TestDocumentWriteBatchPredicatesAndRevisions(t *testing.T) {
	_, catalog, store := openTest(t, fastdb.Options{})
	_, err := catalog.Create("items")
	check(t, err)
	spec := SchemaSpec{Mode: Strict, JSON: []byte(`{"properties":{"stock":{"minimum":0}}}`)}
	_, _, err = store.SetSchema("items", 0, spec, SchemaChangeOptions{})
	check(t, err)
	first, err := store.Insert("items", []byte(`{"_id":"first","stock":1,"reserved":0}`))
	check(t, err)
	second, err := store.Insert("items", []byte(`{"_id":"second","stock":0,"reserved":0}`))
	check(t, err)

	edits := []DocumentMutation{
		{Kind: MutationInsert, ID: "receipt", JSON: []byte(`{}`)},
		{Kind: MutationUpdate, ID: "first", ExpectedRevision: first.Revision, JSON: []byte(reserveOne)},
		{Kind: MutationUpdate, ID: "second", ExpectedRevision: second.Revision, JSON: []byte(reserveOne)},
	}
	assertOriginal := func() {
		t.Helper()
		_, err := store.Get("items", "receipt")
		status(t, err, fastdb.NotFound)
		for _, want := range []Document{first, second} {
			got, err := store.Get("items", want.ID)
			check(t, err)
			if got.Revision != want.Revision || !bytes.Equal(got.JSON, want.JSON) {
				t.Fatalf("aborted batch changed %s: %+v", want.ID, got)
			}
		}
	}
	result, err := store.WriteBatch("items", edits)
	status(t, err, ErrConditionFailed)
	if result != nil {
		t.Fatalf("failed batch exposed provisional results: %+v", result)
	}
	assertOriginal()

	edits[2].ExpectedRevision = first.Revision
	_, err = store.WriteBatch("items", edits)
	status(t, err, fastdb.Conflict)
	assertOriginal()

	edits[2].ExpectedRevision = 0
	_, err = store.WriteBatch("items", edits)
	status(t, err, fastdb.InvalidArgument)
	assertOriginal()

	edits[2].ExpectedRevision = second.Revision
	edits[2].JSON = []byte(`{"update":{"$inc":{"/stock":-1}}}`)
	_, err = store.WriteBatch("items", edits)
	status(t, err, ErrSchemaViolation)
	assertOriginal()

	edits[2].JSON = []byte(`{"condition":{"/stock":{"$eq":0}},"update":{"$inc":{"/stock":1}}}`)
	result, err = store.WriteBatch("items", edits)
	check(t, err)
	if len(result) != 3 || result[0].Revision+1 != result[1].Revision ||
		result[1].Revision+1 != result[2].Revision ||
		string(result[1].JSON) != `{"_id":"first","reserved":1,"stock":0}` ||
		string(result[2].JSON) != `{"_id":"second","reserved":0,"stock":1}` {
		t.Fatalf("committed results = %+v", result)
	}
}

func TestDocumentWriteBatchConcurrentReservation(t *testing.T) {
	_, catalog, store := openTest(t, fastdb.Options{})
	_, err := catalog.Create("items")
	check(t, err)
	stock, err := store.Insert("items", []byte(`{"_id":"stock","reserved":0,"stock":1}`))
	check(t, err)
	const workers = 10
	start := make(chan struct{})
	type outcome struct {
		receipt string
		err     error
	}
	results := make(chan outcome, workers)
	var group sync.WaitGroup
	for i := range workers {
		group.Go(func() {
			<-start
			receipt := fmt.Sprintf("receipt-%d", i)
			_, err := store.WriteBatch("items", []DocumentMutation{
				{Kind: MutationInsert, ID: receipt, JSON: []byte(`{}`)},
				{Kind: MutationUpdate, ID: stock.ID, ExpectedRevision: stock.Revision, JSON: []byte(reserveOne)},
			})
			results <- outcome{receipt, err}
		})
	}
	close(start)
	group.Wait()
	close(results)
	winners := 0
	for result := range results {
		_, err := store.Get("items", result.receipt)
		if result.err == nil {
			check(t, err)
			winners++
		} else {
			status(t, result.err, fastdb.Conflict)
			status(t, err, fastdb.NotFound)
		}
	}
	got, err := store.Get("items", stock.ID)
	check(t, err)
	if winners != 1 || string(got.JSON) != `{"_id":"stock","reserved":1,"stock":0}` {
		t.Fatalf("%d winners, stock = %s", winners, got.JSON)
	}
}

func documentWAL(t *testing.T, dir string) (string, int64) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "wal-*"))
	check(t, err)
	if len(paths) != 1 {
		t.Fatalf("expected one fixture WAL, got %v", paths)
	}
	info, err := os.Stat(paths[0])
	check(t, err)
	return paths[0], info.Size()
}

func TestDocumentWriteBatchTornWALRecovery(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode fastdb.Mode
		save func(*fastdb.DB) error
	}{
		{"lsm", fastdb.LSM, (*fastdb.DB).Flush},
		{"persistent-memory", fastdb.MemoryPersistent, (*fastdb.DB).Checkpoint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := fastdb.Options{Mode: tc.mode, Path: t.TempDir()}
			db, catalog, store := openTest(t, options)
			_, err := catalog.Create("items")
			check(t, err)
			stock, err := store.Insert("items", []byte(`{"_id":"stock","reserved":0,"stock":2}`))
			check(t, err)
			check(t, tc.save(db))

			committed, err := store.WriteBatch("items", []DocumentMutation{
				{Kind: MutationInsert, ID: "receipt", JSON: []byte(`{}`)},
				{Kind: MutationUpdate, ID: stock.ID, ExpectedRevision: stock.Revision, JSON: []byte(reserveOne)},
			})
			check(t, err)
			wal, complete := documentWAL(t, options.Path)
			_, err = store.WriteBatch("items", []DocumentMutation{
				{Kind: MutationInsert, ID: "torn", JSON: []byte(`{}`)},
				{Kind: MutationUpdate, ID: stock.ID, ExpectedRevision: committed[1].Revision, JSON: []byte(reserveOne)},
				{Kind: MutationDelete, ID: "receipt", ExpectedRevision: committed[0].Revision},
			})
			check(t, err)
			path, size := documentWAL(t, options.Path)
			if path != wal || size <= complete+1 {
				t.Fatalf("fixture did not append both frames to one WAL: %d -> %d", complete, size)
			}
			check(t, db.Close())

			// Model an incomplete final frame in this disposable test database.
			check(t, os.Truncate(wal, size-1))
			db, _, store = openTest(t, options)
			for _, want := range committed {
				got, err := store.Get("items", want.ID)
				check(t, err)
				if got.Revision != want.Revision || !bytes.Equal(got.JSON, want.JSON) {
					t.Fatalf("after recovery got %+v, want %+v", got, want)
				}
			}
			_, err = store.Get("items", "torn")
			status(t, err, fastdb.NotFound)
			path, size = documentWAL(t, options.Path)
			if path != wal || size != complete {
				t.Fatalf("WAL recovered to %s at %d bytes, want %s at %d", path, size, wal, complete)
			}
			retry, err := store.WriteBatch("items", []DocumentMutation{
				{Kind: MutationInsert, ID: "retried", JSON: []byte(`{}`)},
				{Kind: MutationUpdate, ID: stock.ID, ExpectedRevision: committed[1].Revision, JSON: []byte(reserveOne)},
			})
			check(t, err)
			if string(retry[1].JSON) != `{"_id":"stock","reserved":2,"stock":0}` {
				t.Fatalf("retry after WAL repair = %+v", retry[1])
			}
			check(t, db.Close())
			_, _, store = openTest(t, options)
			got, err := store.Get("items", stock.ID)
			check(t, err)
			if got.Revision != retry[1].Revision || !bytes.Equal(got.JSON, retry[1].JSON) {
				t.Fatalf("after retry reopen got %+v, want %+v", got, retry[1])
			}
		})
	}
}
