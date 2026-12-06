package fastdb

/*
#include <fastdb/fastdb.h>
*/
import "C"

import (
	"context"
	"sync"
	"unsafe"
)

// Snapshot is an immutable native read view. Copies share its close state.
// The engine allows one snapshot per database. Release it before DB.Close.
type Snapshot struct {
	state *snapshotState
}

type snapshotState struct {
	mu       sync.RWMutex
	snapshot *C.FastDBSnapshot
	owner    *handle
}

// Snapshot captures the current revision and expiration read time.
func (db *DB) Snapshot() (*Snapshot, error) {
	h, err := db.pin()
	if err != nil {
		return nil, err
	}
	defer h.mu.RUnlock()
	select {
	case h.snapshotSlot <- struct{}{}:
		return h.captureSnapshot(nil)
	default:
		return nil, LimitExceeded
	}
}

// SnapshotContext waits for the single snapshot slot or context cancellation.
// Native memory admission still applies after the slot is available.
func (db *DB) SnapshotContext(ctx context.Context) (*Snapshot, error) {
	if ctx == nil {
		return nil, InvalidArgument
	}
	if db == nil || db.state == nil {
		return nil, Closed
	}
	h := db.state
	select {
	case h.snapshotSlot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.captureSnapshot(ctx)
}

// The caller holds both the slot and a handle read lock.
func (h *handle) captureSnapshot(ctx context.Context) (_ *Snapshot, err error) {
	defer func() {
		if err != nil {
			<-h.snapshotSlot
		}
	}()
	if h.db == nil {
		return nil, Closed
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var snapshot *C.FastDBSnapshot
	if err := statusError(C.fastdb_snapshot_create(h.db, &snapshot)); err != nil {
		return nil, err
	}
	if ctx != nil && ctx.Err() != nil {
		C.fastdb_snapshot_release(snapshot)
		return nil, ctx.Err()
	}
	return &Snapshot{state: &snapshotState{snapshot: snapshot, owner: h}}, nil
}

func (s *Snapshot) pin() (*snapshotState, error) {
	if s == nil || s.state == nil {
		return nil, Closed
	}
	state := s.state
	state.mu.RLock()
	if state.snapshot == nil {
		state.mu.RUnlock()
		return nil, Closed
	}
	return state, nil
}

// Revision returns the database revision at capture.
func (s *Snapshot) Revision() (uint64, error) {
	state, err := s.pin()
	if err != nil {
		return 0, err
	}
	defer state.mu.RUnlock()
	return uint64(C.fastdb_snapshot_revision(state.snapshot)), nil
}

// Get returns the captured value and its record revision in Go-owned memory.
func (s *Snapshot) Get(key []byte) ([]byte, uint64, error) {
	state, err := s.pin()
	if err != nil {
		return nil, 0, err
	}
	defer state.mu.RUnlock()
	var value unsafe.Pointer
	var size C.size_t
	var revision C.uint64_t
	status := C.fastdb_snapshot_get(state.snapshot, unsafe.Pointer(unsafe.SliceData(key)),
		C.size_t(len(key)), &value, &size, &revision)
	return takeValue(status, value, size, revision)
}

// ScanRange captures an independent page from the snapshot.
func (s *Snapshot) ScanRange(bounds Range, limit uint) (*Iterator, error) {
	state, err := s.pin()
	if err != nil {
		return nil, err
	}
	defer state.mu.RUnlock()
	return rangePage(state.owner, nil, state.snapshot, bounds, limit)
}

// ScanPrefix captures an independent page of matching rows from the snapshot.
func (s *Snapshot) ScanPrefix(prefix []byte, limit uint) (*Iterator, error) {
	state, err := s.pin()
	if err != nil {
		return nil, err
	}
	defer state.mu.RUnlock()
	return prefixPage(state.owner, nil, state.snapshot, prefix, limit)
}

// Close waits for active snapshot calls and releases the captured view.
// Pages already created from it remain independently owned.
func (s *Snapshot) Close() {
	if s == nil || s.state == nil {
		return
	}
	state := s.state
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.snapshot == nil {
		return
	}
	state.owner.mu.RLock()
	C.fastdb_snapshot_release(state.snapshot)
	<-state.owner.snapshotSlot
	state.owner.mu.RUnlock()
	state.snapshot = nil
	state.owner = nil
}
