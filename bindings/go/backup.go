//go:build linux

package fastdb

/*
#include <fastdb/fastdb.h>
*/
import "C"

import (
	"errors"
	"os"
)

// BackupMaxFiles is the maximum number of files in a physical capture.
const BackupMaxFiles = C.FASTDB_BACKUP_MAX_FILES

// BackupFile owns a read-only file at capture. Size is the exact readable
// extent to copy, including for a WAL that grows after capture.
type BackupFile struct {
	Name string
	Size int64
	File *os.File
}

// Backup owns the file descriptors for one capture. Call Close after copying
// the captured extents. The owning database may close before the copy finishes.
type Backup struct {
	Files    []BackupFile
	Revision uint64
}

// CaptureBackup captures the native manifest and files at one committed revision.
func (db *DB) CaptureBackup() (*Backup, error) {
	h, err := db.pin()
	if err != nil {
		return nil, err
	}
	defer h.mu.RUnlock()
	var files [BackupMaxFiles]C.FastDBBackupFile
	var count C.size_t
	var revision C.uint64_t
	if err := statusError(C.fastdb_capture_backup(h.db, &files[0], BackupMaxFiles, &count, &revision)); err != nil {
		return nil, err
	}
	capture := &Backup{Revision: uint64(revision), Files: make([]BackupFile, 0, count)}
	for i := C.size_t(0); i < count; i++ {
		file := &files[i]
		name := C.GoString(&file.name[0])
		capture.Files = append(capture.Files, BackupFile{
			Name: name, Size: int64(file.size), File: os.NewFile(uintptr(file.fd), name),
		})
	}
	return capture, nil
}

// Close releases descriptor ownership. Repeated calls succeed.
func (b *Backup) Close() error {
	var err error
	for _, file := range b.Files {
		err = errors.Join(err, file.File.Close())
	}
	b.Files = nil
	return err
}
