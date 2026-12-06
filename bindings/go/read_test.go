package fastdb

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

type observedSnapshotContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (ctx *observedSnapshotContext) Done() <-chan struct{} {
	ctx.once.Do(func() { close(ctx.waiting) })
	return ctx.Context.Done()
}

func TestSnapshotContextWaitReleaseAndCancel(t *testing.T) {
	db := openForTest(t, Options{})
	held, err := db.Snapshot()
	requireOK(t, err)
	defer held.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	wait := &observedSnapshotContext{Context: ctx, waiting: make(chan struct{})}
	type result struct {
		view *Snapshot
		err  error
	}
	resultCh := make(chan result, 1)
	go func() {
		view, err := db.SnapshotContext(wait)
		resultCh <- result{view, err}
	}()
	select {
	case <-wait.waiting:
	case <-ctx.Done():
		t.Fatal("snapshot request did not reach admission")
	}
	_, err = db.Snapshot()
	requireStatus(t, err, LimitExceeded)
	requireOK(t, db.Put([]byte("k"), []byte("new")))
	held.Close()
	got := <-resultCh
	requireOK(t, got.err)
	defer got.view.Close()
	value, revision, err := got.view.Get([]byte("k"))
	requireOK(t, err)
	if string(value) != "new" || revision != 1 {
		t.Fatalf("waiting snapshot captured %q at revision %d", value, revision)
	}
	got.view.Close()
	cancel()
	_, err = db.SnapshotContext(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled snapshot error = %v", err)
	}
	requireOK(t, db.Close())
	_, err = db.SnapshotContext(t.Context())
	requireStatus(t, err, Closed)
}

func TestTTLAndPurge(t *testing.T) {
	db := openForTest(t, Options{})
	permanent, expiring := []byte("permanent"), []byte("expiring")
	requireOK(t, db.PutWithTTL(permanent, nil, 0))
	requireStatus(t, db.PutWithTTL([]byte("overflow"), nil, ^uint64(0)), LimitExceeded)
	requireOK(t, db.PutWithTTL(expiring, []byte("temporary"), 1))
	waitAbsent(t, db, expiring)
	expectMissing(t, db, []byte("overflow"))
	expectRecord(t, db, permanent, []byte{}, 1)
	removed, err := db.PurgeExpired(1)
	requireOK(t, err)
	if removed != 1 {
		t.Fatalf("PurgeExpired removed %d records, want 1", removed)
	}
	removed, err = db.PurgeExpired(1)
	requireOK(t, err)
	if removed != 0 {
		t.Fatalf("second PurgeExpired removed %d records, want 0", removed)
	}
}

func waitAbsent(t *testing.T, db *DB, key []byte) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		exists, err := db.Exists(key)
		requireOK(t, err)
		if !exists {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("key %x did not expire", key)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestTTLReopen(t *testing.T) {
	for name, mode := range map[string]Mode{"memory": MemoryPersistent, "lsm": LSM} {
		t.Run(name, func(t *testing.T) {
			options := Options{Mode: mode, Path: t.TempDir()}
			db := openForTest(t, options)
			first, second, permanent := []byte("first"), []byte("second"), []byte("permanent")
			requireOK(t, db.Put(first, []byte("old")))
			requireOK(t, db.Put(second, []byte("old")))
			if mode == LSM {
				requireOK(t, db.Flush())
				requireOK(t, db.CompactRange(Range{Start: first, End: []byte("z")}))
			} else {
				requireOK(t, db.Checkpoint())
			}
			for _, key := range [][]byte{first, second} {
				exists, err := db.Exists(key)
				requireOK(t, err)
				if !exists {
					t.Fatalf("expected existing key %q", key)
				}
			}
			requireOK(t, db.PutWithTTL(first, []byte("new"), 1))
			batch := newBatchForTest(t, db)
			requireOK(t, batch.PutWithTTL(second, nil, 1))
			requireOK(t, batch.PutWithTTL(permanent, nil, 0))
			requireOK(t, batch.Commit())
			waitAbsent(t, db, first)
			waitAbsent(t, db, second)
			requireOK(t, db.Close())
			db = openForTest(t, options)
			expectMissing(t, db, first)
			expectMissing(t, db, second)
			expectRecord(t, db, permanent, []byte{}, 5)
		})
	}
}

func expectRow(t *testing.T, it *Iterator, key, value []byte, revision uint64) Record {
	t.Helper()
	got, err := it.Next()
	requireOK(t, err)
	if !bytes.Equal(got.Key, key) || !bytes.Equal(got.Value, value) || got.Value == nil || got.Revision != revision {
		t.Fatalf("Next = %+v, want (%x, %x, %d)", got, key, value, revision)
	}
	return got
}

func TestRangeAndPrefixScans(t *testing.T) {
	db := openForTest(t, Options{})
	first, second, third := []byte{'k', 0}, []byte{'k', 0, 0xff}, []byte{'k', 1}
	for _, key := range [][]byte{first, second, third} {
		requireOK(t, db.Put(key, nil))
	}
	requireOK(t, db.Put([]byte("z"), []byte("outside")))

	exclusive, err := db.ScanRange(Range{Start: first, End: third, StartExclusive: true}, 4)
	requireOK(t, err)
	defer exclusive.Close()
	expectRow(t, exclusive, second, []byte{}, 2)
	if _, err := exclusive.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("end of range = %v, want EOF", err)
	}
	more, err := exclusive.HasMore()
	requireOK(t, err)
	if more {
		t.Fatal("range has another page")
	}

	firstPage, err := db.ScanPrefix([]byte{'k', 0}, 1)
	requireOK(t, err)
	defer firstPage.Close()
	row := expectRow(t, firstPage, first, []byte{}, 1)
	more, err = firstPage.HasMore()
	requireOK(t, err)
	if !more {
		t.Fatal("prefix has a second matching record")
	}
	if _, err := firstPage.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("end of page = %v, want EOF", err)
	}
	alias := *firstPage
	alias.Close()
	if _, err := firstPage.Next(); !errors.Is(err, Closed) {
		t.Fatalf("closed Next = %v, want Closed", err)
	}
	emptyBounds, err := db.ScanRange(Range{Start: []byte{}, End: []byte{}}, 1)
	requireOK(t, err)
	defer emptyBounds.Close()
	row.Key[0] = 'X'
	expectRow(t, emptyBounds, first, []byte{}, 1)
	_, err = db.ScanRange(Range{Start: third, End: first}, 1)
	requireStatus(t, err, InvalidArgument)
}

func TestSnapshotAndIteratorLifetime(t *testing.T) {
	db := openForTest(t, Options{Mode: LSM, Path: t.TempDir()})
	key := []byte("key")
	requireOK(t, db.Put(key, []byte("original")))
	requireOK(t, db.Flush())
	snapshot, err := db.Snapshot()
	requireOK(t, err)
	defer snapshot.Close()
	revision, err := snapshot.Revision()
	requireOK(t, err)
	if revision != 1 {
		t.Fatalf("snapshot revision = %d, want 1", revision)
	}
	_, err = db.Snapshot()
	requireStatus(t, err, LimitExceeded)
	requireOK(t, db.Put(key, []byte("live")))
	requireOK(t, db.Flush())
	requireOK(t, db.Compact())
	value, revision, err := snapshot.Get(key)
	requireOK(t, err)
	if string(value) != "original" || revision != 1 {
		t.Fatalf("snapshot Get = %q at revision %d", value, revision)
	}
	value[0] = 'X'
	iter, err := snapshot.ScanPrefix([]byte("k"), 1)
	requireOK(t, err)
	defer iter.Close()
	scan, err := snapshot.ScanRange(Range{Start: key}, 1)
	requireOK(t, err)
	expectRow(t, scan, key, []byte("original"), 1)
	scan.Close()
	requireStatus(t, db.Close(), Busy)
	alias := *snapshot
	alias.Close()
	_, _, err = snapshot.Get(key)
	requireStatus(t, err, Closed)
	requireStatus(t, db.Close(), Busy)
	row := expectRow(t, iter, key, []byte("original"), 1)
	iter.Close()
	expectRecord(t, db, key, []byte("live"), 2)
	requireOK(t, db.Close())
	if string(row.Value) != "original" {
		t.Fatalf("Go-owned row changed after close: %q", row.Value)
	}
}

func TestConcurrentReadViewClose(t *testing.T) {
	db := openForTest(t, Options{})
	key, want := []byte("key"), []byte("value")
	requireOK(t, db.Put(key, want))
	snapshot, err := db.Snapshot()
	requireOK(t, err)
	defer snapshot.Close()
	iter, err := snapshot.ScanRange(Range{}, 1)
	requireOK(t, err)
	defer iter.Close()

	start := make(chan struct{})
	var workers sync.WaitGroup
	workers.Go(func() {
		<-start
		for range 100 {
			value, revision, err := snapshot.Get(key)
			if errors.Is(err, Closed) {
				return
			}
			if err != nil || revision != 1 || !bytes.Equal(value, want) {
				t.Errorf("snapshot Get = (%q, %d, %v)", value, revision, err)
				return
			}
		}
	})
	workers.Go(func() {
		<-start
		row, err := iter.Next()
		if !errors.Is(err, Closed) && (err != nil || row.Revision != 1 || !bytes.Equal(row.Value, want)) {
			t.Errorf("Next = (%+v, %v)", row, err)
		}
	})
	workers.Go(func() { <-start; snapshot.Close() })
	workers.Go(func() { <-start; iter.Close() })
	workers.Go(func() {
		<-start
		if err := db.Close(); err != nil && !errors.Is(err, Busy) {
			t.Error(err)
		}
	})
	close(start)
	workers.Wait()
	requireOK(t, db.Close())
}
