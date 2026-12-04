//go:build linux

package registry

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"syscall"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const databaseLock = ".fastdb.lock"

// Delete removes a database only when confirmation matches its current stable ID.
// It refuses to proceed while the database has a lease or another native owner.
func (r *Registry) Delete(name, confirmation string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.usable(); err != nil {
		return err
	}
	entry, exists := r.entries[name]
	if !exists {
		return fastdb.NotFound
	}
	if entry.ID != confirmation {
		return fastdb.Conflict
	}
	if r.accessPins[entry.ID] != 0 {
		return fastdb.Busy
	}
	if err := r.closeHandle(entry.ID); err != nil {
		return err
	}
	return r.finishDeletion(entry)
}

// finishDeletion also runs during recovery. The tombstone is durable before
// the directory is moved or any of its files are removed.
func (r *Registry) finishDeletion(entry Entry) (result error) {
	var source string
	var dir *os.File
	if entry.Config.Mode != fastdb.Memory && entry.State != Registered {
		source = databaseDir(entry.ID)
		var err error
		dir, err = r.openDirectory(source)
		if errors.Is(err, os.ErrNotExist) && entry.State == Deleting {
			source = trashDir(entry.ID)
			dir, err = r.openDirectory(source)
		}
		if err != nil && !(entry.State != Ready && errors.Is(err, os.ErrNotExist)) {
			if errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%w: missing database directory", fastdb.Corruption)
			}
			return err
		}
		if dir != nil {
			defer func() { result = errors.Join(result, dir.Close()) }()
			lock, err := lockForDeletion(dir)
			if err != nil {
				return err
			}
			defer func() { result = errors.Join(result, lock.Close()) }()
		}
	}
	if err := r.markDeleting(entry); err != nil {
		return err
	}
	if dir != nil {
		if err := r.removeDatabaseFiles(entry.ID, source, dir); err != nil {
			return err
		}
	}
	// A retry can observe a directory removal whose parent sync failed.
	if err := r.root.Sync(); err != nil {
		return fmt.Errorf("sync removed database directory entry: %w", err)
	}
	next := maps.Clone(r.entries)
	delete(next, entry.Name)
	return r.publish(next)
}

func (r *Registry) markDeleting(entry Entry) error {
	if entry.State == Deleting {
		return nil
	}
	entry.State = Deleting
	return r.replace(entry)
}

func lockForDeletion(dir *os.File) (*os.File, error) {
	fd, err := syscall.Openat(int(dir.Fd()), databaseLock,
		syscall.O_RDWR|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, fmt.Errorf("open native database lock: %w", err)
	}
	lock := os.NewFile(uintptr(fd), "database lock")
	info, err := lock.Stat()
	if err == nil && (!info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1) {
		err = fastdb.Corruption
	}
	if err == nil {
		err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = fastdb.Busy
		}
	}
	if err != nil {
		return nil, errors.Join(err, lock.Close())
	}
	return lock, nil
}

func (r *Registry) removeDatabaseFiles(id, source string, dir *os.File) error {
	trash := trashDir(id)
	rootFD := int(r.root.Fd())
	if source != trash {
		existing, err := r.openDirectory(trash)
		if err == nil {
			return errors.Join(fmt.Errorf("%w: both live and retired database directories exist", fastdb.Corruption),
				existing.Close())
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := syscall.Renameat(rootFD, source, rootFD, trash); err != nil {
			return fmt.Errorf("retire database directory: %w", err)
		}
	}
	if err := r.root.Sync(); err != nil {
		return fmt.Errorf("sync retired database directory entry: %w", err)
	}
	fd := int(dir.Fd())
	for {
		names, err := dir.Readdirnames(64)
		for _, name := range names {
			if name != databaseLock {
				// Unlink removes a directory entry without following a symlink
				// or traversing an unexpected nested directory.
				if err := syscall.Unlinkat(fd, name); err != nil {
					return fmt.Errorf("remove retired database file: %w", err)
				}
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("list retired database files: %w", err)
		}
	}
	if err := syscall.Unlinkat(fd, databaseLock); err != nil {
		return fmt.Errorf("remove retired database lock: %w", err)
	}
	if err := os.Remove(fmt.Sprintf("/proc/self/fd/%d/%s", rootFD, trash)); err != nil {
		return fmt.Errorf("remove retired database directory: %w", err)
	}
	return nil
}
