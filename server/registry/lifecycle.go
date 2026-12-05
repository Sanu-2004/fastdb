//go:build linux

package registry

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"sync"
	"syscall"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

// State describes a registration's durable lifecycle.
type State string

const (
	// Registered reserves metadata before creating a database.
	Registered State = ""
	Creating   State = "creating"
	Ready      State = "ready"
	Deleting   State = "deleting"
	Restoring  State = "restoring"
)

func validState(state State) bool {
	return state == Registered || state == Creating || state == Ready || state == Deleting || state == Restoring
}

// Permission is a database-local grant for a principal ID.
type Permission string

const (
	ReadOnly  Permission = "read"
	ReadWrite Permission = "write"
	Admin     Permission = "admin"
)

func validPermissions(permissions map[string]Permission) bool {
	if len(permissions) > 32 {
		return false
	}
	for principal, permission := range permissions {
		if !databaseName.MatchString(principal) ||
			(permission != ReadOnly && permission != ReadWrite && permission != Admin) {
			return false
		}
	}
	return true
}

func copyEntry(entry Entry) Entry {
	entry.Permissions = maps.Clone(entry.Permissions)
	return entry
}

// SetPermissions replaces the stored grants. The caller authorizes the change.
func (r *Registry) SetPermissions(name string, permissions map[string]Permission) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.setPermissions(name, permissions)
}

func (r *Registry) setPermissions(name string, permissions map[string]Permission) error {
	if err := r.usable(); err != nil {
		return err
	}
	entry, ok := r.entries[name]
	if !ok {
		return fastdb.NotFound
	}
	if entry.State == Deleting || entry.State == Restoring {
		return fastdb.Busy
	}
	if !validPermissions(permissions) {
		return fastdb.InvalidArgument
	}
	entry.Permissions = maps.Clone(permissions)
	if len(entry.Permissions) == 0 {
		entry.Permissions = nil
	}
	return r.replace(entry)
}

type liveDatabase struct {
	db          *fastdb.DB
	incarnation string
	leases      uint
}

// Create durably registers a database and opens its native handle.
func (r *Registry) Create(name string, options fastdb.Options) (Entry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, err := r.register(name, options, Creating)
	if err != nil {
		return Entry{}, err
	}
	if err := r.openHandle(entry); err != nil {
		return Entry{}, err
	}
	return copyEntry(r.entries[name]), nil
}

// OpenDatabase opens the native handle for an existing registration.
// A metadata-only registration is materialized on this first open.
func (r *Registry) OpenDatabase(name string) error {
	return r.OpenDatabaseIfID(name, "")
}

// OpenDatabaseIfID also checks the current registration ID when supplied.
func (r *Registry) OpenDatabaseIfID(name, expectedID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.usable(); err != nil {
		return err
	}
	entry, ok := r.entries[name]
	if !ok {
		return fastdb.NotFound
	}
	if expectedID != "" && entry.ID != expectedID {
		return fastdb.Conflict
	}
	if entry.State == Deleting || entry.State == Restoring {
		return fastdb.Busy
	}
	if r.live[entry.ID] != nil {
		return nil
	}
	if entry.State == Registered {
		entry.State = Creating
		if err := r.replace(entry); err != nil {
			return err
		}
	}
	return r.openHandle(entry)
}

func (r *Registry) openHandle(entry Entry) error {
	incarnation := entry.ID
	if entry.Config.Mode == fastdb.Memory {
		// An empty reopened database can reuse native revisions.
		id, err := newDatabaseID()
		if err != nil {
			return err
		}
		incarnation = id
	}
	db, err := r.openNative(entry)
	if err != nil {
		return err
	}
	r.live[entry.ID] = &liveDatabase{db: db, incarnation: incarnation}
	if entry.State == Creating {
		entry.State = Ready
		if err := r.replace(entry); err != nil {
			return errors.Join(err, r.closeHandle(entry.ID))
		}
	}
	return nil
}

func (r *Registry) recoverLifecycle() error {
	for _, entry := range orderedEntries(r.entries) {
		var err error
		switch entry.State {
		case Creating:
			var db *fastdb.DB
			db, err = r.openNative(entry)
			if err == nil {
				err = db.Close()
			}
			if err == nil {
				entry.State = Ready
				err = r.replace(entry)
			}
		case Deleting, Restoring:
			err = r.finishDeletion(entry)
		}
		if err != nil {
			return fmt.Errorf("recover database %q: %w", entry.Name, err)
		}
	}
	return nil
}

func databaseDir(id string) string { return "db-" + id }
func trashDir(id string) string    { return "trash-" + id }

func (r *Registry) openNative(entry Entry) (*fastdb.DB, error) {
	options := fastdb.Options{Mode: entry.Config.Mode, Config: &entry.Config}
	if options.Mode == fastdb.Memory {
		return fastdb.Open(options)
	}
	name := databaseDir(entry.ID)
	if entry.State == Creating {
		if err := syscall.Mkdirat(int(r.root.Fd()), name, 0700); err != nil && !errors.Is(err, syscall.EEXIST) {
			return nil, fmt.Errorf("create database directory: %w", err)
		}
	}
	dir, err := r.openDirectory(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: missing database directory", fastdb.Corruption)
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if entry.State == Creating {
		if err := r.root.Sync(); err != nil {
			return nil, fmt.Errorf("sync created database directory entry: %w", err)
		}
	} else if err := requireManifest(dir); err != nil {
		return nil, err
	}
	// The native open resolves "." relative to the verified, held descriptor.
	options.Path = fmt.Sprintf("/proc/self/fd/%d/.", dir.Fd())
	return fastdb.Open(options)
}

func (r *Registry) openDirectory(name string) (*os.File, error) {
	fd, err := syscall.Openat(int(r.root.Fd()), name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) {
		return nil, fmt.Errorf("%w: invalid database directory", fastdb.Corruption)
	}
	if err != nil {
		return nil, fmt.Errorf("open database directory: %w", err)
	}
	dir := os.NewFile(uintptr(fd), "database directory")
	info, err := dir.Stat()
	if err == nil && (info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid())) {
		err = os.ErrPermission
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("validate database directory: %w", err), dir.Close())
	}
	return dir, nil
}

func requireManifest(dir *os.File) error {
	fd, err := syscall.Openat(int(dir.Fd()), "MANIFEST", syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ELOOP) {
		return fmt.Errorf("%w: missing or invalid database manifest", fastdb.Corruption)
	}
	if err != nil {
		return fmt.Errorf("open database manifest: %w", err)
	}
	file := os.NewFile(uintptr(fd), "manifest")
	info, err := file.Stat()
	closeErr := file.Close()
	if err == nil && !info.Mode().IsRegular() {
		err = fastdb.Corruption
	}
	return errors.Join(err, closeErr)
}

// CloseDatabase releases an open native handle once all leases are gone.
// Its registration remains ready and can be reopened.
func (r *Registry) CloseDatabase(name string) error {
	return r.CloseDatabaseIfID(name, "")
}

// CloseDatabaseIfID also checks the current registration ID when supplied.
func (r *Registry) CloseDatabaseIfID(name, expectedID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.usable(); err != nil {
		return err
	}
	entry, ok := r.entries[name]
	if !ok {
		return fastdb.NotFound
	}
	if expectedID != "" && entry.ID != expectedID {
		return fastdb.Conflict
	}
	return r.closeHandle(entry.ID)
}

func (r *Registry) closeHandle(id string) error {
	handle := r.live[id]
	if handle == nil {
		return nil
	}
	if handle.leases != 0 {
		return fastdb.Busy
	}
	err := handle.db.Close()
	if !errors.Is(err, fastdb.Busy) {
		delete(r.live, id)
	}
	return err
}

// Lease pins one open database until Release. A lease must not be copied.
type Lease struct {
	mu          sync.RWMutex
	registry    *Registry
	handle      *liveDatabase
	incarnation string
}

// Acquire pins an already-open database.
func (r *Registry) Acquire(name string) (*Lease, error) {
	return r.acquire(name, "")
}

// AcquireByID pins a handle only if the registration still has the supplied ID.
func (r *Registry) AcquireByID(name, id string) (*Lease, error) {
	if !ValidID(id) {
		return nil, fastdb.InvalidArgument
	}
	return r.acquire(name, id)
}

func (r *Registry) acquire(name, expectedID string) (*Lease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.usable(); err != nil {
		return nil, err
	}
	entry, ok := r.entries[name]
	if !ok {
		return nil, fastdb.NotFound
	}
	if expectedID != "" && entry.ID != expectedID {
		return nil, fastdb.Conflict
	}
	handle := r.live[entry.ID]
	if entry.State != Ready || handle == nil {
		return nil, fastdb.Closed
	}
	if handle.leases == 1024 {
		return nil, fastdb.LimitExceeded
	}
	handle.leases++
	return &Lease{registry: r, handle: handle, incarnation: handle.incarnation}, nil
}

// IncarnationID identifies the database whose revisions this lease observes.
// It is stable across persistent reopen and changes on each volatile open.
func (l *Lease) IncarnationID() string { return l.incarnation }

// WithDB runs work while the lease is held. The callback must keep the native
// handle and resources it opens within the call and leave close to the registry.
func (l *Lease) WithDB(work func(*fastdb.DB) error) error {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.handle == nil {
		return fastdb.Closed
	}
	if work == nil {
		return fastdb.InvalidArgument
	}
	return work(l.handle.db)
}

// Release waits for active callbacks and releases the database pin once.
func (l *Lease) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.handle != nil {
		l.registry.mu.Lock()
		l.handle.leases--
		l.registry.mu.Unlock()
		l.handle = nil
		l.registry = nil
	}
}
