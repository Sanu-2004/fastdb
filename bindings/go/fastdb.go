// Package fastdb opens and operates native FastDB databases through cgo.
package fastdb

/*
#cgo LDFLAGS: -lfastdb
#include <fastdb/fastdb.h>
*/
import "C"

import (
	"math"
	"sync"
	"unsafe"
)

// Mode selects where the engine stores data.
type Mode int64

const (
	Memory           Mode = C.FASTDB_MODE_MEMORY
	MemoryPersistent Mode = C.FASTDB_MODE_MEMORY_PERSISTENT
	LSM              Mode = C.FASTDB_MODE_LSM
)

// Status is a native FastDB error code. Use errors.Is to test for a specific
// status, including when the error was wrapped.
type Status int

const (
	NotFound        Status = C.FASTDB_NOT_FOUND
	InvalidArgument Status = C.FASTDB_INVALID_ARGUMENT
	OutOfMemory     Status = C.FASTDB_OUT_OF_MEMORY
	IOError         Status = C.FASTDB_IO_ERROR
	Corruption      Status = C.FASTDB_CORRUPTION
	Busy            Status = C.FASTDB_BUSY
	Conflict        Status = C.FASTDB_CONFLICT
	LimitExceeded   Status = C.FASTDB_LIMIT_EXCEEDED
	Unsupported     Status = C.FASTDB_UNSUPPORTED
	Closed          Status = C.FASTDB_CLOSED
	CommitUncertain Status = C.FASTDB_COMMIT_UNCERTAIN
)

func (s Status) Error() string {
	return C.GoString(C.fastdb_status_string(C.FastDBStatus(s)))
}

func statusError(status C.FastDBStatus) error {
	if status == C.FASTDB_OK {
		return nil
	}
	return Status(status)
}

// DB owns a native handle. Its methods can be called by concurrent goroutines.
// Copies share the same handle and observe the same close. The zero value is
// closed. Call Close when finished to release engine resources.
type DB struct {
	state *handle
}

type handle struct {
	mu           sync.RWMutex
	db           *C.FastDB
	snapshotSlot chan struct{}
	limits       C.FastDBLimits // Immutable for the lifetime of the handle.
	catalogFiles C.size_t
}

// Open opens a database with the specified options.
func Open(options Options) (*DB, error) {
	nativeOptions, config, err := nativeOpenOptions(options)
	if err != nil {
		return nil, err
	}
	defer C.fastdb_options_destroy(nativeOptions)

	var nativeDB *C.FastDB
	if err := statusError(C.fastdb_open(nativeOptions, &nativeDB)); err != nil {
		return nil, err
	}
	return &DB{state: &handle{
		db: nativeDB, snapshotSlot: make(chan struct{}, 1),
		limits: config.limits, catalogFiles: config.storage.max_catalog_files,
	}}, nil
}

// Version reports the linked native library version.
func Version() string {
	return C.GoString(C.fastdb_version())
}

// pin retains the shared handle until the caller releases the read lock.
func (db *DB) pin() (*handle, error) {
	if db == nil || db.state == nil {
		return nil, Closed
	}
	h := db.state
	h.mu.RLock()
	if h.db == nil {
		h.mu.RUnlock()
		return nil, Closed
	}
	return h, nil
}

// Close waits for active calls and releases the handle. Busy leaves it open
// for retry. Other results consume the handle, including durability errors.
// Repeated calls after the handle has been consumed succeed.
func (db *DB) Close() error {
	if db == nil || db.state == nil {
		return nil
	}
	h := db.state
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.db == nil {
		return nil
	}
	status := C.fastdb_close(h.db)
	if status != C.FASTDB_BUSY {
		h.db = nil
	}
	return statusError(status)
}

// Put stores a binary value. An empty value is valid. The engine copies the
// inputs before Put returns.
func (db *DB) Put(key, value []byte) error {
	return db.PutWithTTL(key, value, 0)
}

// PutWithTTL stores a value with a lifetime in milliseconds from commit
// staging. Zero stores a permanent value.
func (db *DB) PutWithTTL(key, value []byte, ttlMS uint64) error {
	h, err := db.pin()
	if err != nil {
		return err
	}
	defer h.mu.RUnlock()
	return statusError(C.fastdb_put_with_ttl(h.db,
		unsafe.Pointer(unsafe.SliceData(key)), C.size_t(len(key)),
		unsafe.Pointer(unsafe.SliceData(value)), C.size_t(len(value)), C.uint64_t(ttlMS)))
}

// Get returns a Go-owned copy of the value and its revision. An empty value
// is a non-nil empty slice. An error returns a nil value and zero revision.
func (db *DB) Get(key []byte) ([]byte, uint64, error) {
	value, revision, _, err := db.GetWithMetadata(key)
	return value, revision, err
}

// GetWithMetadata also returns the expiration as Unix milliseconds, or zero.
// The returned bytes and both counters come from the same read.
func (db *DB) GetWithMetadata(key []byte) ([]byte, uint64, uint64, error) {
	h, err := db.pin()
	if err != nil {
		return nil, 0, 0, err
	}
	defer h.mu.RUnlock()

	var value unsafe.Pointer
	var size C.size_t
	var revision, expiry C.uint64_t
	status := C.fastdb_get_with_metadata(h.db,
		unsafe.Pointer(unsafe.SliceData(key)), C.size_t(len(key)),
		&value, &size, &revision, &expiry)
	data, rev, err := takeValue(status, value, size, revision)
	if err != nil {
		return nil, 0, 0, err
	}
	return data, rev, uint64(expiry), nil
}

func takeValue(status C.FastDBStatus, value unsafe.Pointer, size C.size_t, revision C.uint64_t) ([]byte, uint64, error) {
	if err := statusError(status); err != nil {
		return nil, 0, err
	}
	defer C.fastdb_free(value)
	result, err := copyBytes(value, size)
	if err != nil {
		return nil, 0, err
	}
	return result, uint64(revision), nil
}

func copyBytes(value unsafe.Pointer, size C.size_t) ([]byte, error) {
	if size > C.size_t(math.MaxInt) {
		return nil, LimitExceeded
	}
	result := make([]byte, int(size))
	copy(result, unsafe.Slice((*byte)(value), len(result)))
	return result, nil
}

// Exists reports whether key has a live value.
func (db *DB) Exists(key []byte) (bool, error) {
	h, err := db.pin()
	if err != nil {
		return false, err
	}
	defer h.mu.RUnlock()
	var exists C.bool
	status := C.fastdb_exists(h.db, unsafe.Pointer(unsafe.SliceData(key)), C.size_t(len(key)), &exists)
	return bool(exists), statusError(status)
}

// PurgeExpired removes up to limit expired keys in a memory mode. The count
// includes confirmed deletions even if an error interrupts the operation.
func (db *DB) PurgeExpired(limit uint) (uint, error) {
	h, err := db.pin()
	if err != nil {
		return 0, err
	}
	defer h.mu.RUnlock()
	var removed C.size_t
	status := C.fastdb_purge_expired(h.db, C.size_t(limit), &removed)
	return uint(removed), statusError(status)
}

// Delete removes a key using the native mode's deletion semantics.
func (db *DB) Delete(key []byte) error {
	h, err := db.pin()
	if err != nil {
		return err
	}
	defer h.mu.RUnlock()
	return statusError(C.fastdb_delete(h.db,
		unsafe.Pointer(unsafe.SliceData(key)), C.size_t(len(key))))
}

// Flush requests native LSM flush and maintenance.
func (db *DB) Flush() error {
	h, err := db.pin()
	if err != nil {
		return err
	}
	defer h.mu.RUnlock()
	return statusError(C.fastdb_flush(h.db))
}

// Checkpoint requests a native persistent-memory checkpoint.
func (db *DB) Checkpoint() error {
	h, err := db.pin()
	if err != nil {
		return err
	}
	defer h.mu.RUnlock()
	return statusError(C.fastdb_checkpoint(h.db))
}

// Compact requests a native compaction of on-disk LSM tables.
func (db *DB) Compact() error {
	h, err := db.pin()
	if err != nil {
		return err
	}
	defer h.mu.RUnlock()
	return statusError(C.fastdb_compact(h.db))
}
