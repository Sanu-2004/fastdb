// Package fastdb opens and operates native FastDB databases through cgo.
package fastdb

/*
#cgo LDFLAGS: -lfastdb
#include <fastdb/fastdb.h>
#include <stdlib.h>
*/
import "C"

import (
	"math"
	"strings"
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

// Options selects a native storage mode with default durability.
// Path is an existing data directory for persistent modes and empty for Memory.
type Options struct {
	Mode Mode
	Path string

	// MaxBatchOperations counts checks and mutations. Zero selects the native default.
	MaxBatchOperations uint
	// MaxBatchBytes includes native batch overhead. Zero selects the native default.
	MaxBatchBytes uint
}

// DB owns a native handle. Its methods can be called by concurrent goroutines.
// Copies share the same handle and observe the same close. The zero value is
// closed. Call Close when finished to release engine resources.
type DB struct {
	state *handle
}

type handle struct {
	mu     sync.RWMutex
	db     *C.FastDB
	limits C.FastDBLimits // Immutable for the lifetime of the handle.
}

// Open opens a database with the specified options.
func Open(options Options) (*DB, error) {
	var path *C.char
	switch options.Mode {
	case Memory:
		if options.Path != "" {
			return nil, InvalidArgument
		}
	case MemoryPersistent, LSM:
		if options.Path == "" || strings.IndexByte(options.Path, 0) >= 0 {
			return nil, InvalidArgument
		}
		path = C.CString(options.Path)
		defer C.free(unsafe.Pointer(path))
	default:
		return nil, InvalidArgument
	}

	var nativeOptions *C.FastDBOptions
	if err := statusError(C.fastdb_options_create(&nativeOptions)); err != nil {
		return nil, err
	}
	defer C.fastdb_options_destroy(nativeOptions)

	var limits C.FastDBLimits
	C.fastdb_limits_default(&limits)
	if options.MaxBatchOperations != 0 {
		limits.max_batch_operations = C.size_t(options.MaxBatchOperations)
	}
	if options.MaxBatchBytes != 0 {
		limits.max_batch_bytes = C.size_t(options.MaxBatchBytes)
	}
	if err := statusError(C.fastdb_options_set_limits(nativeOptions, &limits)); err != nil {
		return nil, err
	}
	if err := statusError(C.fastdb_options_set_storage(nativeOptions, C.FastDBMode(options.Mode), path, nil)); err != nil {
		return nil, err
	}

	var nativeDB *C.FastDB
	if err := statusError(C.fastdb_open(nativeOptions, &nativeDB)); err != nil {
		return nil, err
	}
	return &DB{state: &handle{db: nativeDB, limits: limits}}, nil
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
	h, err := db.pin()
	if err != nil {
		return err
	}
	defer h.mu.RUnlock()
	return statusError(C.fastdb_put(h.db,
		unsafe.Pointer(unsafe.SliceData(key)), C.size_t(len(key)),
		unsafe.Pointer(unsafe.SliceData(value)), C.size_t(len(value))))
}

// Get returns a Go-owned copy of the value and its revision. An empty value
// is a non-nil empty slice. An error returns a nil value and zero revision.
func (db *DB) Get(key []byte) ([]byte, uint64, error) {
	h, err := db.pin()
	if err != nil {
		return nil, 0, err
	}
	defer h.mu.RUnlock()

	var value unsafe.Pointer
	var size C.size_t
	var revision C.uint64_t
	status := C.fastdb_get_with_revision(h.db,
		unsafe.Pointer(unsafe.SliceData(key)), C.size_t(len(key)),
		&value, &size, &revision)
	if err := statusError(status); err != nil {
		return nil, 0, err
	}
	defer C.fastdb_free(value)
	if size > C.size_t(math.MaxInt) {
		return nil, 0, LimitExceeded
	}
	result := make([]byte, int(size))
	copy(result, unsafe.Slice((*byte)(value), len(result)))
	return result, uint64(revision), nil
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
