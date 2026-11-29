package fastdb

import (
	"bytes"
	"errors"
	"runtime"
	"sync"
	"testing"
	"time"
)

func openForTest(t *testing.T, options Options) *DB {
	t.Helper()
	db, err := Open(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func expectRecord(t *testing.T, db *DB, key, want []byte, revision uint64) {
	t.Helper()
	value, gotRevision, err := db.Get(key)
	if err != nil || value == nil || !bytes.Equal(value, want) || gotRevision != revision {
		t.Fatalf("Get(%x) = (%x, %d, %v), want (%x, %d, nil)", key, value, gotRevision, err, want, revision)
	}
}

func expectMissing(t *testing.T, db *DB, key []byte) {
	t.Helper()
	value, revision, err := db.Get(key)
	if value != nil || revision != 0 || !errors.Is(err, NotFound) {
		t.Fatalf("Get(%x) = (%x, %d, %v), want (nil, 0, NotFound)", key, value, revision, err)
	}
}

func TestBinaryOwnership(t *testing.T) {
	db := openForTest(t, Options{})
	key := []byte{'k', 0, 0xff}
	value := []byte{0xff, 0, 3}
	if err := db.Put(key, value); err != nil {
		t.Fatal(err)
	}
	key[0], value[0] = 'x', 7
	key = []byte{'k', 0, 0xff}
	got, revision, err := db.Get(key)
	if err != nil || revision != 1 || !bytes.Equal(got, []byte{0xff, 0, 3}) {
		t.Fatalf("Get(%x) = (%x, %d, %v)", key, got, revision, err)
	}
	got[0] = 33
	expectRecord(t, db, key, []byte{0xff, 0, 3}, 1)

	if err := db.Put(key, nil); err != nil {
		t.Fatal(err)
	}
	expectRecord(t, db, key, []byte{}, 2)
	if err := db.Put(nil, value); !errors.Is(err, InvalidArgument) {
		t.Fatalf("Put with an empty key = %v, want InvalidArgument", err)
	}
	if err := db.Delete(key); err != nil {
		t.Fatal(err)
	}
	expectMissing(t, db, key)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if got[0] != 33 {
		t.Fatal("Go-owned value changed after native close")
	}
	other := openForTest(t, Options{})
	expectMissing(t, other, key)
}

func TestPersistentReopen(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode Mode
		save func(*DB) error
	}{
		{"checkpoint", MemoryPersistent, (*DB).Checkpoint},
		{"sstable", LSM, (*DB).Flush},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := Options{Mode: tc.mode, Path: t.TempDir()}
			db := openForTest(t, options)
			if other, err := Open(options); other != nil || !errors.Is(err, Busy) {
				if other != nil {
					_ = other.Close()
				}
				t.Fatalf("second Open = (%v, %v), want (nil, Busy)", other, err)
			}

			savedKey := []byte("saved\x00")
			walKey := []byte("wal\x00")
			value := []byte{0xff, 0, 4}
			if err := db.Put(savedKey, value); err != nil {
				t.Fatal(err)
			}
			if err := tc.save(db); err != nil {
				t.Fatal(err)
			}
			if err := db.Put(walKey, nil); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}

			db = openForTest(t, options)
			expectRecord(t, db, savedKey, value, 1)
			expectRecord(t, db, walKey, []byte{}, 2)
			if err := db.Delete(savedKey); err != nil {
				t.Fatal(err)
			}
			if err := db.Put(walKey, value); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db = openForTest(t, options)
			expectMissing(t, db, savedKey)
			expectRecord(t, db, walKey, value, 4)
		})
	}
}

func TestInvalidOptions(t *testing.T) {
	for _, options := range []Options{
		{Mode: Mode(1 << 40)},
		{Mode: Memory, Path: t.TempDir()},
		{Mode: LSM},
		{Mode: MemoryPersistent, Path: t.TempDir() + "\x00suffix"},
	} {
		db, err := Open(options)
		if db != nil || !errors.Is(err, InvalidArgument) {
			if db != nil {
				_ = db.Close()
			}
			t.Fatalf("Open(%+v) = (%v, %v), want (nil, InvalidArgument)", options, db, err)
		}
	}
}

func TestCloseWaitsForPinnedOperation(t *testing.T) {
	db := openForTest(t, Options{})
	alias := *db
	h, err := db.pin()
	if err != nil {
		t.Fatal(err)
	}
	pinned := true
	defer func() {
		if pinned {
			h.mu.RUnlock()
		}
	}()

	done := make(chan error, 1)
	go func() { done <- alias.Close() }()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for h.mu.TryRLock() {
		h.mu.RUnlock()
		select {
		case err := <-done:
			t.Fatalf("Close returned while handle pinned: %v", err)
		case <-deadline.C:
			t.Fatal("Close did not attempt to acquire the handle")
		default:
			runtime.Gosched()
		}
	}
	h.mu.RUnlock()
	pinned = false
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-deadline.C:
		t.Fatal("Close did not finish after releasing the pin")
	}
	for _, handle := range []*DB{db, &alias, {}, nil} {
		key := []byte("key")
		value, revision, err := handle.Get(key)
		if value != nil || revision != 0 || !errors.Is(err, Closed) {
			t.Errorf("Get on closed handle = (%x, %d, %v)", value, revision, err)
		}
		for _, err := range []error{handle.Put(key, nil), handle.Delete(key), handle.Flush(), handle.Checkpoint()} {
			if !errors.Is(err, Closed) {
				t.Errorf("operation on closed handle = %v, want Closed", err)
			}
		}
		if err := handle.Close(); err != nil {
			t.Errorf("closing a closed handle = %v", err)
		}
	}
}

func TestConcurrentOperationsAndClose(t *testing.T) {
	db := openForTest(t, Options{})
	var ready, workers sync.WaitGroup
	start := make(chan struct{})
	for i := range 8 {
		ready.Add(1)
		workers.Add(1)
		go func() {
			defer workers.Done()
			key := []byte{byte(i)}
			err := db.Put(key, key)
			ready.Done()
			<-start
			if err != nil {
				t.Error(err)
				return
			}
			for range 200 {
				got, rev, err := db.Get(key)
				if errors.Is(err, Closed) {
					return
				}
				if err != nil || rev == 0 || !bytes.Equal(got, key) {
					t.Errorf("Get(%x) = (%x, %d, %v)", key, got, rev, err)
					return
				}
				if err := db.Put(key, key); errors.Is(err, Closed) {
					return
				} else if err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	ready.Wait()
	close(start)
	for range 2 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		}()
	}
	workers.Wait()
}
