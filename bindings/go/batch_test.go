package fastdb

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func requireStatus(t *testing.T, err error, want Status) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

func newBatchForTest(t *testing.T, db *DB) *Batch {
	t.Helper()
	batch, err := db.NewBatch()
	requireOK(t, err)
	t.Cleanup(batch.Close)
	return batch
}

func TestCompareAndSwap(t *testing.T) {
	db := openForTest(t, Options{})
	key := []byte{'k', 0, 0xff}
	requireStatus(t, db.CompareAndSwap(nil, ExpectAbsent, nil), InvalidArgument)
	requireStatus(t, db.CompareAndSwap(key, 1, nil), Conflict)
	requireOK(t, db.CompareAndSwap(key, ExpectAbsent, nil))
	expectRecord(t, db, key, []byte{}, 1)
	requireStatus(t, db.CompareAndSwap(key, ExpectAbsent, []byte("wrong")), Conflict)
	requireOK(t, db.CompareAndSwap(key, 1, []byte("changed")))
	expectRecord(t, db, key, []byte("changed"), 2)
	requireStatus(t, db.CompareAndSwap(key, 1, nil), Conflict)
	requireOK(t, db.Delete(key))
	requireOK(t, db.CompareAndSwap(key, ExpectAbsent, []byte("recreated")))
	requireStatus(t, db.CompareAndSwap(key, 2, nil), Conflict)
	expectRecord(t, db, key, []byte("recreated"), 4)
	requireOK(t, db.Close())
	requireStatus(t, db.CompareAndSwap(key, 4, nil), Closed)
}

func TestConditionalBatch(t *testing.T) {
	db := openForTest(t, Options{})
	oldKey, newKey := []byte("old\x00"), []byte("new\x00")
	requireOK(t, db.Put(oldKey, []byte("old")))

	batch := newBatchForTest(t, db)
	requireOK(t, batch.Delete(oldKey))
	value := []byte{0, 0xff}
	requireOK(t, batch.Put(newKey, value))
	// Conditions observe the pre-batch state even after staging the writes.
	requireOK(t, batch.Expect(oldKey, 1))
	requireOK(t, batch.Expect(newKey, ExpectAbsent))
	oldKey[0], newKey[0], value[1] = 'x', 'y', 1
	expectRecord(t, db, []byte("old\x00"), []byte("old"), 1)
	expectMissing(t, db, []byte("new\x00"))
	requireOK(t, batch.Commit())
	expectMissing(t, db, []byte("old\x00"))
	expectRecord(t, db, []byte("new\x00"), []byte{0, 0xff}, 3)
	expectMissing(t, db, newKey)
	requireStatus(t, batch.Commit(), Conflict)

	rejected := newBatchForTest(t, db)
	requireOK(t, rejected.Put([]byte("must-not-appear"), nil))
	requireOK(t, rejected.Delete([]byte("new\x00")))
	requireOK(t, rejected.Expect([]byte("new\x00"), 1))
	requireStatus(t, rejected.Commit(), Conflict)
	expectMissing(t, db, []byte("must-not-appear"))
	expectRecord(t, db, []byte("new\x00"), []byte{0, 0xff}, 3)
	requireOK(t, db.Put([]byte("probe"), nil))
	expectRecord(t, db, []byte("probe"), []byte{}, 4)
}

func TestCompetingConditionalBatches(t *testing.T) {
	db := openForTest(t, Options{})
	var workers sync.WaitGroup
	const count = 12
	start := make(chan struct{})
	type result struct {
		value byte
		err   error
	}
	results := make(chan result, count)
	batches := make([]*Batch, count)
	key, index := []byte("doc"), []byte("unique-index")
	for i := range batches {
		batch := newBatchForTest(t, db)
		requireOK(t, batch.Put(key, []byte{byte(i)}))
		requireOK(t, batch.Put(index, []byte{byte(i)}))
		requireOK(t, batch.Expect(index, ExpectAbsent))
		batches[i] = batch
	}
	for i, batch := range batches {
		workers.Go(func() {
			<-start
			results <- result{byte(i), batch.Commit()}
		})
	}
	close(start)
	workers.Wait()
	close(results)
	var winners int
	for result := range results {
		if result.err == nil {
			winners++
			expectRecord(t, db, key, []byte{result.value}, 1)
			expectRecord(t, db, index, []byte{result.value}, 2)
		} else {
			requireStatus(t, result.err, Conflict)
		}
	}
	if winners != 1 {
		t.Fatalf("committed %d competing batches, want one", winners)
	}
}

func TestBatchLimits(t *testing.T) {
	t.Run("operations", func(t *testing.T) {
		db := openForTest(t, Options{MaxBatchOperations: 2})
		batch := newBatchForTest(t, db)
		requireOK(t, batch.Expect([]byte("first"), ExpectAbsent))
		requireOK(t, batch.Put([]byte("first"), nil))
		requireStatus(t, batch.Put([]byte("extra"), nil), LimitExceeded)
		requireOK(t, batch.Commit())
		expectRecord(t, db, []byte("first"), []byte{}, 1)
		expectMissing(t, db, []byte("extra"))
	})
	t.Run("charged-bytes", func(t *testing.T) {
		db := openForTest(t, Options{MaxBatchBytes: 512})
		batch := newBatchForTest(t, db)
		requireStatus(t, batch.Put(nil, nil), InvalidArgument)
		// Each payload fits individually. Staging two exceeds the native
		// limit once both entries and their metadata are charged.
		payload := make([]byte, 180)
		requireOK(t, batch.Put([]byte("first"), payload))
		requireStatus(t, batch.Put([]byte("extra"), payload), LimitExceeded)
		requireOK(t, batch.Commit())
		expectRecord(t, db, []byte("first"), payload, 1)
		expectMissing(t, db, []byte("extra"))
	})
	t.Run("invalid-budget", func(t *testing.T) {
		db, err := Open(Options{MaxBatchBytes: 1})
		if db != nil {
			_ = db.Close()
			t.Fatal("Open returned a handle with an invalid batch budget")
		}
		requireStatus(t, err, InvalidArgument)
	})
}

func TestBatchLifecycle(t *testing.T) {
	db := openForTest(t, Options{})
	batch := newBatchForTest(t, db)
	alias := *batch
	requireOK(t, alias.Put([]byte("staged"), nil))
	requireOK(t, db.Close())
	requireStatus(t, batch.Commit(), Closed)
	if b, err := db.NewBatch(); b != nil || !errors.Is(err, Closed) {
		t.Fatalf("NewBatch on closed DB = (%v, %v), want (nil, Closed)", b, err)
	}
	var workers sync.WaitGroup
	for _, b := range []*Batch{batch, &alias} {
		workers.Go(b.Close)
	}
	workers.Wait()
	for _, b := range []*Batch{batch, &alias, {}, nil} {
		requireStatus(t, b.Put([]byte("key"), nil), Closed)
		requireStatus(t, b.Delete([]byte("key")), Closed)
		requireStatus(t, b.Expect([]byte("key"), ExpectAbsent), Closed)
		requireStatus(t, b.Commit(), Closed)
		b.Close()
	}
}

func TestBatchRetainsOriginalDatabase(t *testing.T) {
	original := openForTest(t, Options{})
	other := openForTest(t, Options{})
	wrapper := *original
	batch := newBatchForTest(t, &wrapper)
	key := []byte("key")
	requireOK(t, batch.Put(key, nil))
	wrapper = *other
	requireOK(t, batch.Commit())
	expectRecord(t, original, key, []byte{}, 1)
	expectMissing(t, other, key)
}

func TestBatchCommitAndClose(t *testing.T) {
	db := openForTest(t, Options{})
	for i := range 20 {
		batch := newBatchForTest(t, db)
		alias := *batch
		key := []byte{byte(i)}
		requireOK(t, batch.Put(key, nil))
		var commitErr error
		var workers sync.WaitGroup
		workers.Go(func() { commitErr = batch.Commit() })
		workers.Go(alias.Close)
		workers.Wait()
		if errors.Is(commitErr, Closed) {
			expectMissing(t, db, key)
		} else {
			requireOK(t, commitErr)
			value, revision, err := db.Get(key)
			requireOK(t, err)
			if value == nil || len(value) != 0 || revision == 0 {
				t.Fatalf("Get committed key = (%x, %d), want non-nil empty value and revision", value, revision)
			}
		}
	}
}

func onlyWAL(t *testing.T, dir string) (string, int64) {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(dir, "wal-*"))
	requireOK(t, err)
	if len(names) != 1 {
		t.Fatalf("expected one active WAL, got %v", names)
	}
	info, err := os.Stat(names[0])
	requireOK(t, err)
	return names[0], info.Size()
}

func TestConditionalBatchWALReopen(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode Mode
	}{
		{"persistent-memory", MemoryPersistent},
		{"lsm", LSM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := Options{Mode: tc.mode, Path: t.TempDir()}
			db := openForTest(t, options)
			oldKey, keptKey, newKey := []byte("old"), []byte("kept\x00"), []byte("new")
			kept := []byte{0xff, 0}
			requireOK(t, db.CompareAndSwap(oldKey, ExpectAbsent, nil))
			batch := newBatchForTest(t, db)
			requireOK(t, batch.Expect(oldKey, 1))
			requireOK(t, batch.Delete(oldKey))
			requireOK(t, batch.Put(keptKey, kept))
			requireOK(t, batch.Commit())
			_, complete := onlyWAL(t, options.Path)
			requireStatus(t, batch.Commit(), Conflict)
			if _, size := onlyWAL(t, options.Path); size != complete {
				t.Fatalf("rejected batch changed WAL size from %d to %d", complete, size)
			}
			requireOK(t, db.Close())

			db = openForTest(t, options)
			expectMissing(t, db, oldKey)
			expectRecord(t, db, keptKey, kept, 3)
			requireStatus(t, db.CompareAndSwap(keptKey, 1, nil), Conflict)

			tail := newBatchForTest(t, db)
			requireOK(t, tail.Expect(keptKey, 3))
			requireOK(t, tail.Put(newKey, nil))
			requireOK(t, tail.Delete(keptKey))
			requireOK(t, tail.Commit())
			path, size := onlyWAL(t, options.Path)
			if size <= complete+1 {
				t.Fatalf("second batch did not append a full frame: %d -> %d", complete, size)
			}
			requireOK(t, db.Close())

			// Model an incomplete final batch in the disposable WAL by
			// removing its last payload byte after closing the handle.
			requireOK(t, os.Truncate(path, size-1))
			db = openForTest(t, options)
			expectMissing(t, db, oldKey)
			expectMissing(t, db, newKey)
			expectRecord(t, db, keptKey, kept, 3)
			if _, repaired := onlyWAL(t, options.Path); repaired != complete {
				t.Fatalf("repaired WAL size = %d, want %d", repaired, complete)
			}
			requireOK(t, db.CompareAndSwap(keptKey, 3, nil))
			expectRecord(t, db, keptKey, []byte{}, 4)
		})
	}
}
