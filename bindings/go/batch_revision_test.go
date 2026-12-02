package fastdb

import (
	"fmt"
	"sync"
	"testing"
)

func TestBatchCommitWithRevision(t *testing.T) {
	db := openForTest(t, Options{})
	batch := newBatchForTest(t, db)
	requireOK(t, batch.Put([]byte("first"), nil))
	requireOK(t, batch.Put([]byte("last"), nil))
	revision, err := batch.CommitWithRevision()
	requireOK(t, err)
	if revision != 2 {
		t.Fatalf("batch revision = %d, want 2", revision)
	}
	expectRecord(t, db, []byte("last"), []byte{}, revision)
	checks := newBatchForTest(t, db)
	requireOK(t, checks.Expect([]byte("last"), revision))
	revision, err = checks.CommitWithRevision()
	requireOK(t, err)
	if revision != 0 {
		t.Fatalf("condition-only revision = %d", revision)
	}
	requireOK(t, checks.Expect([]byte("first"), ExpectAbsent))
	revision, err = checks.CommitWithRevision()
	requireStatus(t, err, Conflict)
	if revision != 0 {
		t.Fatalf("conflict returned a revision = %d", revision)
	}
}

func TestGroupedBatchRevisionsBelongToEachRequest(t *testing.T) {
	opt := Options{Mode: LSM, Path: t.TempDir()}
	cfg, err := ResolveOptions(opt)
	requireOK(t, err)
	cfg.Storage.Durability = DurabilityGroupCommit
	cfg.GroupCommit = GroupCommitOptions{
		MaxPendingRequests: 32,
		MaxPendingBytes:    1 << 20,
		CollectionDelayMS:  20,
	}
	opt.Config = &cfg
	db := openForTest(t, opt)
	const count = 12
	type result struct {
		key      []byte
		revision uint64
		err      error
	}
	results := make(chan result, count)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := range count {
		key := fmt.Appendf(nil, "key-%d", i)
		batch := newBatchForTest(t, db)
		requireOK(t, batch.Put(key, nil))
		workers.Go(func() {
			<-start
			revision, err := batch.CommitWithRevision()
			results <- result{key, revision, err}
		})
	}
	close(start)
	workers.Wait()
	close(results)
	revisions := make(map[uint64]bool)
	for r := range results {
		requireOK(t, r.err)
		if r.revision == 0 || revisions[r.revision] {
			t.Fatalf("invalid or repeated revision %d", r.revision)
		}
		revisions[r.revision] = true
		expectRecord(t, db, r.key, []byte{}, r.revision)
	}
}

func TestBatchDatabaseRevisionExpectation(t *testing.T) {
	db := openForTest(t, Options{})
	initial := newBatchForTest(t, db)
	requireOK(t, initial.ExpectDatabaseRevision(0))
	requireOK(t, initial.Put([]byte("initial"), nil))
	revision, err := initial.CommitWithRevision()
	requireOK(t, err)
	delayed := newBatchForTest(t, db)
	requireOK(t, delayed.ExpectDatabaseRevision(revision))
	requireOK(t, delayed.Put([]byte("delayed"), nil))
	requireOK(t, db.Put([]byte("concurrent"), nil))
	requireStatus(t, delayed.Commit(), Conflict)
	expectMissing(t, db, []byte("delayed"))
}
