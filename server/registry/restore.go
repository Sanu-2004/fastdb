//go:build linux

package registry

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

// RestoreBackup verifies one managed backup and installs it as a fresh
// registration. The source's grants and key registry are never copied.
func (r *Registry) RestoreBackup(ctx context.Context, id, name string) (entry Entry, result error) {
	if !ValidName(name) {
		return Entry{}, fastdb.InvalidArgument
	}
	if !r.transfer.TryLock() {
		return Entry{}, fastdb.Busy
	}
	defer r.transfer.Unlock()
	if _, err := r.Lookup(name); err == nil {
		return Entry{}, fastdb.Conflict
	} else if !errors.Is(err, fastdb.NotFound) {
		return Entry{}, err
	}
	source, index, err := r.readBackup(id)
	if err != nil {
		return Entry{}, err
	}
	defer func() { result = errors.Join(result, source.Close()) }()
	stage, err := r.makeTransferStage(restoreStage)
	if err != nil {
		return Entry{}, err
	}
	defer func() {
		result = errors.Join(result, stage.Close(), r.discardTransferStage(restoreStage))
	}()
	for _, file := range index.Files {
		if err := verifyRestoreFile(ctx, source, stage, file); err != nil {
			return Entry{}, err
		}
	}
	if err := stage.Sync(); err != nil {
		return Entry{}, errors.Join(fastdb.IOError, err)
	}
	db, err := verifyNativeBackup(stage, index)
	if err != nil {
		return Entry{}, err
	}
	// installRestore takes ownership of db regardless of the outcome.
	return r.installRestore(ctx, name, index.Config, db)
}

func verifyRestoreFile(ctx context.Context, source, stage *os.File, file backupFile) error {
	in, err := openTransferFile(source, file.Name)
	if err != nil {
		return err
	}
	info, err := in.Stat()
	if err != nil {
		return errors.Join(fastdb.IOError, err, in.Close())
	}
	if info.Size() != file.Size {
		return errors.Join(fastdb.Corruption, in.Close())
	}
	digest, err := writeBackupFile(ctx, stage, file.Name, in, file.Size)
	if err := errors.Join(err, in.Close()); err != nil {
		return err
	}
	if digest != file.SHA256 {
		return fastdb.Corruption
	}
	return nil
}

func verifyNativeBackup(stage *os.File, index backupIndexFile) (*fastdb.DB, error) {
	db, err := fastdb.Open(fastdb.Options{
		Mode: index.Config.Mode, Config: &index.Config, Path: fmt.Sprintf("/proc/self/fd/%d/.", stage.Fd()),
	})
	if err != nil {
		return nil, err
	}
	stats, err := db.Stats()
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	request, err := db.RequestStats()
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if stats.Revision != index.Info.Revision || request.Bloom.CorruptPartitionsAtOpen != 0 {
		return nil, errors.Join(fastdb.Corruption, db.Close())
	}
	if err := stage.Sync(); err != nil {
		return nil, errors.Join(fastdb.IOError, err, db.Close())
	}
	return db, nil
}

func (r *Registry) installRestore(ctx context.Context, name string, config fastdb.Config, db *fastdb.DB) (Entry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Entry{}, errors.Join(err, db.Close())
	}
	entry, err := r.register(name, fastdb.Options{Mode: config.Mode, Config: &config}, Restoring)
	if err != nil {
		return Entry{}, errors.Join(err, db.Close())
	}
	if err := r.renameTransfer(restoreStage, databaseDir(entry.ID)); err != nil {
		next := maps.Clone(r.entries)
		delete(next, name)
		return Entry{}, errors.Join(err, db.Close(), r.publish(next))
	}
	if err := r.root.Sync(); err != nil {
		closeErr := db.Close()
		return Entry{}, errors.Join(fastdb.IOError, err, closeErr, r.finishDeletion(entry))
	}
	ready := entry
	ready.State = Ready
	if err := r.replace(ready); err != nil {
		closeErr := db.Close()
		if errors.Is(err, fastdb.CommitUncertain) {
			return Entry{}, errors.Join(err, closeErr)
		}
		return Entry{}, errors.Join(err, closeErr, r.finishDeletion(entry))
	}
	r.live[entry.ID] = &liveDatabase{db: db, incarnation: entry.ID}
	return ready, nil
}
