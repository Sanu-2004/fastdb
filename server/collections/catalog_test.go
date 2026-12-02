package collections

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func status(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

func openTest(t *testing.T, opt fastdb.Options) (*fastdb.DB, *Catalog) {
	t.Helper()
	db, err := fastdb.Open(opt)
	ok(t, err)
	t.Cleanup(func() { ok(t, db.Close()) })
	catalog, err := Open(db)
	ok(t, err)
	return db, catalog
}

func physicalKey(t *testing.T, kind namespace.CollectionKind, id namespace.CollectionID, key string) []byte {
	t.Helper()
	space, err := namespace.Collection(kind, id)
	ok(t, err)
	encoded, err := space.EncodeKey([]byte(key), 65536)
	ok(t, err)
	return encoded
}

func TestRecreationAndBoundedCleanupAcrossReopen(t *testing.T) {
	opt := fastdb.Options{Mode: fastdb.LSM, Path: t.TempDir()}
	config, err := fastdb.ResolveOptions(opt)
	ok(t, err)
	config.Limits.MaxScanBytes = 256
	opt.Config = &config
	db, c := openTest(t, opt)
	old, err := c.Create("docs")
	ok(t, err)
	var oldKeys [][]byte
	for _, kind := range []namespace.CollectionKind{namespace.Documents, namespace.Schemas, namespace.Indexes} {
		for i := range 3 {
			key := physicalKey(t, kind, old.ID, fmt.Sprintf("key-%d", i))
			// These values cannot fit a value-bearing scan page.
			ok(t, db.Put(key, make([]byte, 1024)))
			oldKeys = append(oldKeys, key)
		}
	}
	expired := physicalKey(t, namespace.Documents, old.ID, "expired")
	ok(t, db.PutWithTTL(expired, nil, 1))
	for deadline := time.Now().Add(3 * time.Second); ; {
		exists, err := db.Exists(expired)
		ok(t, err)
		if !exists {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expected expired document")
		}
		time.Sleep(time.Millisecond)
	}
	ok(t, db.Flush())
	stale, err := db.NewBatch()
	ok(t, err)
	defer stale.Close()
	ok(t, c.Guard(stale, old))
	ok(t, stale.Put(oldKeys[0], nil))
	ok(t, c.Drop("docs", old.ID))
	status(t, stale.Commit(), fastdb.Conflict)
	_, err = c.Get("docs")
	status(t, err, fastdb.NotFound)
	recreated, err := c.Create("docs")
	ok(t, err)
	if old.ID == recreated.ID || recreated.Revision <= old.Revision {
		t.Fatal("collection incarnation was reused")
	}
	status(t, c.Drop("docs", old.ID), fastdb.Conflict)
	newKey := physicalKey(t, namespace.Documents, recreated.ID, "key-0")
	ok(t, db.Put(newKey, []byte("new")))
	ok(t, db.Close())

	db, c = openTest(t, opt)
	got, err := c.Get("docs")
	ok(t, err)
	if got != recreated {
		t.Fatalf("reopened incarnation = %+v", got)
	}
	result, err := c.Cleanup(2)
	ok(t, err)
	if !result.Worked || result.Deleted != 2 {
		t.Fatalf("first cleanup page = %+v", result)
	}
	ok(t, db.Close())

	db, c = openTest(t, opt)
	total := result.Deleted
	for step := 0; ; step++ {
		if step == 15 {
			t.Fatal("cleanup did not converge")
		}
		result, err := c.Cleanup(2)
		ok(t, err)
		if result.Deleted > 2 {
			t.Fatalf("cleanup exceeded its limit: %+v", result)
		}
		total += result.Deleted
		if !result.Worked {
			break
		}
	}
	if total != 10 {
		t.Fatalf("deleted %d old records, want 10 including the expired record", total)
	}
	for _, key := range oldKeys {
		_, _, err := db.Get(key)
		status(t, err, fastdb.NotFound)
	}
	value, _, err := db.Get(newKey)
	ok(t, err)
	if string(value) != "new" {
		t.Fatalf("new incarnation read %q", value)
	}
	ok(t, db.Close())
	_, c = openTest(t, opt)
	result, err = c.Cleanup(2)
	ok(t, err)
	if result.Worked {
		t.Fatal("completed cleanup job returned on reopen")
	}
}

func TestConcurrentCreateAndLiveList(t *testing.T) {
	_, c := openTest(t, fastdb.Options{})
	const attempts = 12
	results := make(chan error, attempts)
	var workers sync.WaitGroup
	start := make(chan struct{})
	for range attempts {
		workers.Go(func() {
			<-start
			_, err := c.Create("shared")
			results <- err
		})
	}
	close(start)
	workers.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else {
			status(t, err, fastdb.Conflict)
		}
	}
	if successes != 1 {
		t.Fatalf("created one collection %d times", successes)
	}
	first, err := c.Create("aaa")
	ok(t, err)
	last, err := c.Create("zzz")
	ok(t, err)
	page, err := c.List("", 1)
	ok(t, err)
	if len(page.Entries) != 1 || page.Entries[0] != first || !page.More {
		t.Fatalf("first page = %+v", page)
	}
	shared, err := c.Get("shared")
	ok(t, err)
	ok(t, c.Drop("shared", shared.ID))
	page, err = c.List("aaa", 2)
	ok(t, err)
	if len(page.Entries) != 1 || page.Entries[0] != last || page.More {
		t.Fatalf("remaining live page = %+v", page)
	}
	_, err = c.Create("../wrong")
	status(t, err, fastdb.InvalidArgument)
	_, err = c.Cleanup(0)
	status(t, err, fastdb.InvalidArgument)
}

func TestCatalogRejectsEviction(t *testing.T) {
	config, err := fastdb.ResolveOptions(fastdb.Options{})
	ok(t, err)
	config.EvictionPolicy = fastdb.EvictionFIFO
	config.MaxLiveBytes = 1024
	db, err := fastdb.Open(fastdb.Options{Config: &config})
	ok(t, err)
	defer db.Close()
	_, err = Open(db)
	status(t, err, fastdb.Unsupported)
}

func TestCleanupWorkerHonorsCancellation(t *testing.T) {
	db, c := openTest(t, fastdb.Options{})
	entry, err := c.Create("docs")
	ok(t, err)
	key := physicalKey(t, namespace.Documents, entry.ID, "one")
	ok(t, db.Put(key, nil))
	ok(t, c.Drop("docs", entry.ID))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.RunCleanup(ctx, time.Millisecond, 1) }()
	for {
		exists, err := db.Exists(key)
		ok(t, err)
		if !exists {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("cleanup worker did not remove the record")
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	status(t, <-done, context.Canceled)
}

func TestCleanupShrinksToWALFrameBudget(t *testing.T) {
	opt := fastdb.Options{Mode: fastdb.MemoryPersistent, Path: t.TempDir()}
	config, err := fastdb.ResolveOptions(opt)
	ok(t, err)
	config.Limits.MaxKeyBytes = 128
	config.Limits.MaxValueBytes = 128
	config.Storage.MaxWALFrameBytes = 320
	opt.Config = &config
	db, c := openTest(t, opt)
	entry, err := c.Create("docs")
	ok(t, err)
	for i := range 6 {
		key := physicalKey(t, namespace.Documents, entry.ID, string(bytes.Repeat([]byte{byte('a' + i)}, 98)))
		ok(t, db.Put(key, nil))
	}
	ok(t, c.Drop(entry.Name, entry.ID))
	var total uint
	for step := 0; step < 8; step++ {
		result, err := c.Cleanup(6)
		ok(t, err)
		total += result.Deleted
		if !result.Worked {
			break
		}
	}
	if total != 6 {
		t.Fatalf("deleted %d rows, want 6", total)
	}
}
