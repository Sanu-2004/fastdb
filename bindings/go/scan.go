package fastdb

/*
#include <fastdb/fastdb.h>

static inline FastDBStatus scan_range(FastDB *db, FastDBSnapshot *snapshot,
    const void *start, size_t start_size, const void *end, size_t end_size,
    bool exclusive, size_t limit, FastDBIterator **out) {
    FastDBRange range = {{start, start_size}, {end, end_size}, exclusive};
    if (snapshot != NULL)
        return fastdb_snapshot_scan_range(snapshot, &range, limit, out);
    return fastdb_scan_range(db, &range, limit, out);
}

static inline FastDBStatus scan_prefix(FastDB *db, FastDBSnapshot *snapshot,
    const void *data, size_t size, size_t limit, FastDBIterator **out) {
    FastDBSlice prefix = {data, size};
    if (snapshot != NULL)
        return fastdb_snapshot_scan_prefix(snapshot, prefix, limit, out);
    return fastdb_scan_prefix(db, prefix, limit, out);
}

static inline FastDBStatus scan_stored_keys(FastDB *db, const void *data, size_t size,
    size_t limit, FastDBIterator **out) {
    FastDBSlice prefix = {data, size};
    return fastdb_scan_stored_keys_prefix(db, prefix, limit, out);
}

static inline FastDBStatus compact_range(FastDB *db, const void *start, size_t start_size,
    const void *end, size_t end_size, bool exclusive) {
    FastDBRange range = {{start, start_size}, {end, end_size}, exclusive};
    return fastdb_compact_range(db, &range);
}
*/
import "C"

import (
	"io"
	"sync"
	"unsafe"
)

// Range selects unsigned bytewise keys from Start through the exclusive End.
// An empty bound leaves that end open. Start is inclusive by default.
type Range struct {
	Start, End     []byte
	StartExclusive bool
}

// Record is a Go-owned copy of a row from a scan page.
type Record struct {
	Key, Value []byte
	Revision   uint64
}

// Iterator owns one bounded native page. Copies share the cursor and close
// state. Close the iterator to release the page and allow database close.
type Iterator struct {
	state *iteratorState
}

type iteratorState struct {
	mu    sync.Mutex
	page  *C.FastDBIterator
	owner *handle
}

// ScanRange captures one page of up to limit records in bounds.
func (db *DB) ScanRange(bounds Range, limit uint) (*Iterator, error) {
	h, err := db.pin()
	if err != nil {
		return nil, err
	}
	defer h.mu.RUnlock()
	return rangePage(h, h.db, nil, bounds, limit)
}

// ScanPrefix captures one page of up to limit matching records. An empty
// prefix matches all keys.
func (db *DB) ScanPrefix(prefix []byte, limit uint) (*Iterator, error) {
	h, err := db.pin()
	if err != nil {
		return nil, err
	}
	defer h.mu.RUnlock()
	return prefixPage(h, h.db, nil, prefix, limit)
}

// ScanStoredKeysPrefix captures up to limit stored keys for maintenance.
// Expired PUTs are included, tombstones are excluded, and values are empty.
func (db *DB) ScanStoredKeysPrefix(prefix []byte, limit uint) (*Iterator, error) {
	h, err := db.pin()
	if err != nil {
		return nil, err
	}
	defer h.mu.RUnlock()
	var page *C.FastDBIterator
	status := C.scan_stored_keys(h.db, boundPointer(prefix), C.size_t(len(prefix)), C.size_t(limit), &page)
	if err := statusError(status); err != nil {
		return nil, err
	}
	return &Iterator{state: &iteratorState{page: page, owner: h}}, nil
}

// CompactRange requests native compaction of on-disk tables intersecting bounds.
func (db *DB) CompactRange(bounds Range) error {
	h, err := db.pin()
	if err != nil {
		return err
	}
	defer h.mu.RUnlock()
	return statusError(C.compact_range(h.db, boundPointer(bounds.Start), C.size_t(len(bounds.Start)),
		boundPointer(bounds.End), C.size_t(len(bounds.End)), C.bool(bounds.StartExclusive)))
}

func boundPointer(bound []byte) unsafe.Pointer {
	if len(bound) == 0 {
		return nil
	}
	return unsafe.Pointer(unsafe.SliceData(bound))
}

func rangePage(h *handle, db *C.FastDB, snapshot *C.FastDBSnapshot, bounds Range, limit uint) (*Iterator, error) {
	var page *C.FastDBIterator
	status := C.scan_range(db, snapshot, boundPointer(bounds.Start), C.size_t(len(bounds.Start)),
		boundPointer(bounds.End), C.size_t(len(bounds.End)), C.bool(bounds.StartExclusive), C.size_t(limit), &page)
	if err := statusError(status); err != nil {
		return nil, err
	}
	return &Iterator{state: &iteratorState{page: page, owner: h}}, nil
}

func prefixPage(h *handle, db *C.FastDB, snapshot *C.FastDBSnapshot, prefix []byte, limit uint) (*Iterator, error) {
	var page *C.FastDBIterator
	status := C.scan_prefix(db, snapshot, boundPointer(prefix), C.size_t(len(prefix)), C.size_t(limit), &page)
	if err := statusError(status); err != nil {
		return nil, err
	}
	return &Iterator{state: &iteratorState{page: page, owner: h}}, nil
}

func (it *Iterator) lockOpen() (*iteratorState, error) {
	if it == nil || it.state == nil {
		return nil, Closed
	}
	state := it.state
	state.mu.Lock()
	if state.page == nil {
		state.mu.Unlock()
		return nil, Closed
	}
	return state, nil
}

// Next returns the next copied record or io.EOF when the page ends.
func (it *Iterator) Next() (Record, error) {
	state, err := it.lockOpen()
	if err != nil {
		return Record{}, err
	}
	defer state.mu.Unlock()
	var key, value C.FastDBSlice
	var revision C.uint64_t
	status := C.fastdb_iterator_next(state.page, &key, &value, &revision)
	if status == C.FASTDB_NOT_FOUND {
		return Record{}, io.EOF
	}
	if err := statusError(status); err != nil {
		return Record{}, err
	}
	keyCopy, err := copyBytes(key.data, key.size)
	if err != nil {
		return Record{}, err
	}
	valueCopy, err := copyBytes(value.data, value.size)
	if err != nil {
		return Record{}, err
	}
	return Record{Key: keyCopy, Value: valueCopy, Revision: uint64(revision)}, nil
}

// HasMore reports whether the captured view had more matches beyond this page.
func (it *Iterator) HasMore() (bool, error) {
	state, err := it.lockOpen()
	if err != nil {
		return false, err
	}
	defer state.mu.Unlock()
	return bool(C.fastdb_iterator_has_more(state.page)), nil
}

// Close releases the native page. Close is safe to call repeatedly.
func (it *Iterator) Close() {
	state, err := it.lockOpen()
	if err != nil {
		return
	}
	defer state.mu.Unlock()
	state.owner.mu.RLock()
	C.fastdb_iterator_close(state.page)
	state.owner.mu.RUnlock()
	state.page = nil
	state.owner = nil
}
