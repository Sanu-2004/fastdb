//go:build linux

package fastdb

/*
#include <fastdb/fastdb.h>
*/
import "C"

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
