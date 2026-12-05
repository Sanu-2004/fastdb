//go:build linux

package fastdb

/*
#include <fastdb/fastdb.h>
*/
import "C"

import (
	"math"
	"unsafe"
)

// StoragePageMax caps the number of files copied per catalog call.
const StoragePageMax = C.FASTDB_STORAGE_PAGE_MAX

// StorageFileKind identifies a referenced storage file.
type StorageFileKind string

const (
	StorageWAL        StorageFileKind = "wal"
	StorageSSTable    StorageFileKind = "sstable"
	StorageCheckpoint StorageFileKind = "checkpoint"
)

// StorageFile contains a copied file descriptor from the authoritative catalog.
type StorageFile struct {
	ID, Bytes, SequenceBegin, SequenceEnd uint64
	Kind                                  StorageFileKind
	Level                                 uint32
	Active                                bool
}

// StoragePage contains a bounded page of referenced files. NextOffset is zero
// at the end of the catalog.
type StoragePage struct {
	Generation uint64
	Files      []StorageFile
	NextOffset uint
}

// StorageCatalog copies one catalog page. Start at generation and offset zero.
// Use the returned generation and next offset to continue. A changed catalog
// returns Conflict. Active WAL progress can change within one generation.
func (db *DB) StorageCatalog(generation uint64, offset, limit uint) (StoragePage, error) {
	if limit == 0 || limit > StoragePageMax {
		return StoragePage{}, InvalidArgument
	}
	h, err := db.pin()
	if err != nil {
		return StoragePage{}, err
	}
	defer h.mu.RUnlock()
	files := make([]C.FastDBStorageFile, limit)
	var page C.FastDBStoragePage
	err = statusError(C.fastdb_storage_catalog(h.db, C.uint64_t(generation), C.size_t(offset),
		&files[0], C.size_t(limit), &page))
	if err != nil {
		return StoragePage{}, err
	}
	if uint(page.count) > limit {
		return StoragePage{}, Corruption
	}
	out := StoragePage{
		Generation: uint64(page.generation),
		Files:      make([]StorageFile, 0, page.count),
		NextOffset: uint(page.next_offset),
	}
	for _, file := range files[:page.count] {
		var kind StorageFileKind
		switch file.kind {
		case C.FASTDB_STORAGE_WAL:
			kind = StorageWAL
		case C.FASTDB_STORAGE_SSTABLE:
			kind = StorageSSTable
		case C.FASTDB_STORAGE_CHECKPOINT:
			kind = StorageCheckpoint
		default:
			return StoragePage{}, Corruption
		}
		out.Files = append(out.Files, StorageFile{
			ID:            uint64(file.id),
			Bytes:         uint64(file.bytes),
			SequenceBegin: uint64(file.sequence_begin),
			SequenceEnd:   uint64(file.sequence_end),
			Kind:          kind,
			Level:         uint32(file.level),
			Active:        bool(file.active),
		})
	}
	return out, nil
}

// SSTableDetails contains exact engine key bounds and physical record counters.
type SSTableDetails struct {
	MinKey, MaxKey      []byte
	Records, Tombstones uint64
}

// StorageFileDetails inspects one SSTable from a specific manifest generation.
func (db *DB) StorageFileDetails(generation, id uint64) (SSTableDetails, error) {
	h, err := db.pin()
	if err != nil {
		return SSTableDetails{}, err
	}
	defer h.mu.RUnlock()
	var details C.FastDBSSTableDetails
	err = statusError(C.fastdb_storage_file_details(h.db, C.uint64_t(generation), C.uint64_t(id), nil, 0, &details))
	if err != LimitExceeded {
		return SSTableDetails{}, err
	}
	minimum, maximum := uint64(details.min_key_bytes), uint64(details.max_key_bytes)
	if minimum == 0 || maximum == 0 || minimum > math.MaxInt || maximum > math.MaxInt-minimum {
		return SSTableDetails{}, Corruption
	}
	keys := make([]byte, int(minimum+maximum))
	err = statusError(C.fastdb_storage_file_details(h.db, C.uint64_t(generation), C.uint64_t(id),
		unsafe.Pointer(&keys[0]), C.size_t(len(keys)), &details))
	if err != nil {
		return SSTableDetails{}, err
	}
	return SSTableDetails{keys[:minimum:minimum], keys[minimum:], uint64(details.records), uint64(details.tombstones)}, nil
}

// CompactionPublication reports the files from a successfully published merge.
type CompactionPublication struct {
	Generation, InputBytes, OutputBytes uint64
	Inputs, Outputs                     []uint64
}

// LastCompaction returns nil until a compaction publishes on this open handle.
func (db *DB) LastCompaction() (*CompactionPublication, error) {
	h, err := db.pin()
	if err != nil {
		return nil, err
	}
	defer h.mu.RUnlock()
	var publication C.FastDBCompactionPublication
	if h.catalogFiles == 0 {
		return nil, nil
	}
	if uint64(h.catalogFiles) > uint64(math.MaxInt/2) {
		return nil, LimitExceeded
	}
	ids := make([]C.uint64_t, int(h.catalogFiles)*2)
	err = statusError(C.fastdb_last_compaction(h.db, &ids[0], C.size_t(len(ids)), &publication))
	if err != nil || publication.generation == 0 {
		return nil, err
	}
	inputs, outputs := uint(publication.input_count), uint(publication.output_count)
	if inputs > uint(len(ids)) || outputs > uint(len(ids))-inputs {
		return nil, Corruption
	}
	out := &CompactionPublication{
		Generation: uint64(publication.generation), InputBytes: uint64(publication.input_bytes),
		OutputBytes: uint64(publication.output_bytes), Inputs: make([]uint64, inputs), Outputs: make([]uint64, outputs),
	}
	for i := range out.Inputs {
		out.Inputs[i] = uint64(ids[i])
	}
	for i := range out.Outputs {
		out.Outputs[i] = uint64(ids[int(inputs)+i])
	}
	return out, nil
}
