package fastdb

/*
#include <fastdb/fastdb.h>
*/
import "C"

import (
	"sync"
	"unsafe"
)

// ExpectAbsent is the revision used to require an absent key.
const ExpectAbsent uint64 = C.FASTDB_EXPECT_ABSENT

// CompareAndSwap writes value only if key has expectedRevision. Use
// ExpectAbsent to insert only when the key is absent. A mismatch returns
// Conflict without modifying the database.
func (db *DB) CompareAndSwap(key []byte, expectedRevision uint64, value []byte) error {
	h, err := db.pin()
	if err != nil {
		return err
	}
	defer h.mu.RUnlock()
	return statusError(C.fastdb_compare_and_swap(h.db,
		unsafe.Pointer(unsafe.SliceData(key)), C.size_t(len(key)), C.uint64_t(expectedRevision),
		unsafe.Pointer(unsafe.SliceData(value)), C.size_t(len(value))))
}

// Batch owns native copies of staged operations for one database. Its methods
// can run concurrently and serialize on the batch. Copies share the same
// state. The zero value is closed. Call Close when finished.
type Batch struct {
	state *batchState
}

type batchState struct {
	mu    sync.Mutex
	batch *C.FastDBBatch
	owner DB
}

// NewBatch creates a batch using the database's configured limits. The batch
// can be closed independently and does not prevent the database from closing.
func (db *DB) NewBatch() (*Batch, error) {
	h, err := db.pin()
	if err != nil {
		return nil, err
	}
	defer h.mu.RUnlock()

	var options *C.FastDBOptions
	if err := statusError(C.fastdb_options_create(&options)); err != nil {
		return nil, err
	}
	defer C.fastdb_options_destroy(options)
	limits := h.limits
	if err := statusError(C.fastdb_options_set_limits(options, &limits)); err != nil {
		return nil, err
	}
	var batch *C.FastDBBatch
	if err := statusError(C.fastdb_batch_create(options, &batch)); err != nil {
		return nil, err
	}
	return &Batch{state: &batchState{batch: batch, owner: DB{state: h}}}, nil
}

// lockOpen locks and returns an open batch. The caller must unlock it.
func (b *Batch) lockOpen() (*batchState, error) {
	if b == nil || b.state == nil {
		return nil, Closed
	}
	state := b.state
	state.mu.Lock()
	if state.batch == nil {
		state.mu.Unlock()
		return nil, Closed
	}
	return state, nil
}

// Close releases the staged operations and is safe to call repeatedly.
func (b *Batch) Close() {
	state, err := b.lockOpen()
	if err != nil {
		return
	}
	defer state.mu.Unlock()
	C.fastdb_batch_destroy(state.batch)
	state.batch = nil
	state.owner = DB{}
}

// Put stages a write, copying the key and value. A failed call leaves the
// batch unchanged.
func (b *Batch) Put(key, value []byte) error {
	return b.PutWithTTL(key, value, 0)
}

// PutWithTTL stages a write with a lifetime in milliseconds. The expiry is
// measured at commit staging. Zero stages a permanent value.
func (b *Batch) PutWithTTL(key, value []byte, ttlMS uint64) error {
	state, err := b.lockOpen()
	if err != nil {
		return err
	}
	defer state.mu.Unlock()
	return statusError(C.fastdb_batch_put_with_ttl(state.batch,
		unsafe.Pointer(unsafe.SliceData(key)), C.size_t(len(key)),
		unsafe.Pointer(unsafe.SliceData(value)), C.size_t(len(value)), C.uint64_t(ttlMS)))
}

// Delete stages a deletion, copying the key. A failed call leaves the batch
// unchanged.
func (b *Batch) Delete(key []byte) error {
	state, err := b.lockOpen()
	if err != nil {
		return err
	}
	defer state.mu.Unlock()
	return statusError(C.fastdb_batch_delete(state.batch,
		unsafe.Pointer(unsafe.SliceData(key)), C.size_t(len(key))))
}

// Expect stages a revision check, copying the key. Use ExpectAbsent to
// require absence. A failed call leaves the batch unchanged.
func (b *Batch) Expect(key []byte, expectedRevision uint64) error {
	state, err := b.lockOpen()
	if err != nil {
		return err
	}
	defer state.mu.Unlock()
	return statusError(C.fastdb_batch_expect(state.batch,
		unsafe.Pointer(unsafe.SliceData(key)), C.size_t(len(key)), C.uint64_t(expectedRevision)))
}

// ExpectDatabaseRevision requires the database revision captured by a snapshot
// to still match when this batch commits.
func (b *Batch) ExpectDatabaseRevision(expectedRevision uint64) error {
	state, err := b.lockOpen()
	if err != nil {
		return err
	}
	defer state.mu.Unlock()
	return statusError(C.fastdb_batch_expect_database_revision(state.batch, C.uint64_t(expectedRevision)))
}

// Commit checks all conditions against the pre-batch state and applies the
// mutations atomically. Conflict leaves the database unchanged. Commit
// leaves the staged operations intact. A closed database returns Closed.
func (b *Batch) Commit() error {
	_, err := b.CommitWithRevision()
	return err
}

// CommitWithRevision atomically applies the batch and returns its last
// mutation revision. The revision is zero on error or for a check-only batch.
func (b *Batch) CommitWithRevision() (uint64, error) {
	state, err := b.lockOpen()
	if err != nil {
		return 0, err
	}
	defer state.mu.Unlock()

	h, err := state.owner.pin()
	if err != nil {
		return 0, err
	}
	defer h.mu.RUnlock()
	var revision C.uint64_t
	status := C.fastdb_batch_commit_with_revision(h.db, state.batch, &revision)
	return uint64(revision), statusError(status)
}
