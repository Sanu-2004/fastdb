//go:build linux

// Package registry stores database names, stable IDs and native configurations.
package registry

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"syscall"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const maxEntries = 128

var (
	databaseName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	databaseID   = regexp.MustCompile(`^[a-f0-9]{32}$`)
)

// ValidName reports whether name can identify a registered database.
func ValidName(name string) bool { return databaseName.MatchString(name) }

// ValidID reports whether id has the canonical registration ID format.
func ValidID(id string) bool { return databaseID.MatchString(id) }

// Entry is a durable registration. Config contains settings without a path.
type Entry struct {
	ID          string                `json:"id"`
	Name        string                `json:"name"`
	Config      fastdb.Config         `json:"config"`
	State       State                 `json:"state,omitempty"`
	Permissions map[string]Permission `json:"permissions,omitempty"`
}

// Registry exclusively owns an existing private data root. It is safe for
// concurrent use and must not be copied after first use.
type Registry struct {
	mu          sync.Mutex
	transfer    sync.Mutex
	root        *os.File
	entries     map[string]Entry
	keys        map[string]apiKeyRecord
	accessPins  map[string]int
	live        map[string]*liveDatabase
	poisoned    bool
	syncCatalog func() error
}

// Open takes an exclusive lock on a private directory owned by this user,
// then loads its authoritative registration catalog.
func Open(path string) (*Registry, error) {
	if path == "" {
		return nil, fastdb.InvalidArgument
	}
	fd, err := syscall.Open(filepath.Clean(path), syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open registry root: %w", err)
	}
	root := os.NewFile(uintptr(fd), "registry root")
	image, err := openCatalog(root, fd)
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	r := &Registry{
		root: root, entries: image.entries, keys: image.keys, accessPins: make(map[string]int),
		live: make(map[string]*liveDatabase), syncCatalog: root.Sync,
	}
	if err := r.recoverLifecycle(); err != nil {
		return nil, errors.Join(err, root.Close())
	}
	for _, name := range []string{backupStage, restoreStage} {
		if err := r.discardTransferStage(name); err != nil {
			return nil, errors.Join(err, root.Close())
		}
	}
	return r, nil
}

func openCatalog(root *os.File, fd int) (catalogState, error) {
	info, err := root.Stat()
	if err != nil {
		return catalogState{}, fmt.Errorf("stat registry root: %w", err)
	}
	if info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return catalogState{}, fmt.Errorf("registry root must be private and owned by the process user: %w", os.ErrPermission)
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return catalogState{}, fastdb.Busy
		}
		return catalogState{}, fmt.Errorf("lock registry root: %w", err)
	}
	image, err := readCatalog(fd)
	if err != nil {
		return catalogState{}, err
	}
	// Only discard unpublished staging after reading the authoritative file.
	if err := syscall.Unlinkat(fd, tempName); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return catalogState{}, fmt.Errorf("discard staged catalog: %w", err)
		}
	} else if err := root.Sync(); err != nil {
		return catalogState{}, fmt.Errorf("sync registry root after staging cleanup: %w", err)
	}
	return image, nil
}

// Register validates and durably reserves a name and native configuration.
// Database directories and native handle ownership are managed separately.
func (r *Registry) Register(name string, options fastdb.Options) (Entry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.register(name, options, Registered)
}

func (r *Registry) register(name string, options fastdb.Options, state State) (Entry, error) {
	if err := r.usable(); err != nil {
		return Entry{}, err
	}
	if !ValidName(name) || options.Path != "" {
		return Entry{}, fastdb.InvalidArgument
	}
	if _, exists := r.entries[name]; exists {
		return Entry{}, fastdb.Conflict
	}
	if len(r.entries) >= maxEntries {
		return Entry{}, fastdb.LimitExceeded
	}
	config, err := resolveConfig(options)
	if err != nil {
		return Entry{}, err
	}
	id, err := newDatabaseID()
	if err != nil {
		return Entry{}, err
	}
	entry := Entry{ID: id, Name: name, Config: config, State: state}
	for _, existing := range r.entries {
		if existing.ID == entry.ID {
			return Entry{}, fastdb.Conflict
		}
	}

	if err := r.replace(entry); err != nil {
		return Entry{}, err
	}
	return entry, nil
}

func newDatabaseID() (string, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("generate database ID: %w", err)
	}
	return hex.EncodeToString(random[:]), nil
}

func (r *Registry) replace(entry Entry) error {
	next := maps.Clone(r.entries)
	next[entry.Name] = entry
	return r.publish(next)
}

func (r *Registry) publish(next map[string]Entry) error {
	return r.publishCatalog(next, r.keys)
}

func (r *Registry) publishCatalog(next map[string]Entry, keys map[string]apiKeyRecord) error {
	if err := writeCatalog(r.root, orderedEntries(next), orderedAPIKeys(keys), r.syncCatalog); err != nil {
		if errors.Is(err, fastdb.CommitUncertain) {
			r.poisoned = true
		}
		return err
	}
	r.entries = next
	r.keys = keys
	return nil
}

func resolveConfig(options fastdb.Options) (fastdb.Config, error) {
	if options.Mode != fastdb.Memory {
		// ResolveOptions validates setting combinations without filesystem access.
		options.Path = "."
	}
	return fastdb.ResolveOptions(options)
}

func (r *Registry) usable() error {
	if r.root == nil {
		return fastdb.Closed
	}
	if r.poisoned {
		return fastdb.CommitUncertain
	}
	return nil
}

// Lookup returns a copy of the registration for name.
func (r *Registry) Lookup(name string) (Entry, error) {
	entry, _, err := r.LookupStatus(name)
	return entry, err
}

// LookupStatus returns a registration and whether its native handle is open.
func (r *Registry) LookupStatus(name string) (Entry, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.usable(); err != nil {
		return Entry{}, false, err
	}
	entry, ok := r.entries[name]
	if !ok {
		return Entry{}, false, fastdb.NotFound
	}
	return copyEntry(entry), r.live[entry.ID] != nil, nil
}

// SetOperationMetrics persists a reopen-required change on a closed database.
func (r *Registry) SetOperationMetrics(name string, enabled bool) (Entry, error) {
	return r.SetOperationMetricsIfID(name, "", enabled)
}

// SetOperationMetricsIfID also checks the current registration ID when supplied.
func (r *Registry) SetOperationMetricsIfID(name, expectedID string, enabled bool) (Entry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !ValidName(name) {
		return Entry{}, fastdb.InvalidArgument
	}
	if err := r.usable(); err != nil {
		return Entry{}, err
	}
	entry, ok := r.entries[name]
	if !ok {
		return Entry{}, fastdb.NotFound
	}
	if expectedID != "" && entry.ID != expectedID {
		return Entry{}, fastdb.Conflict
	}
	if r.live[entry.ID] != nil || (entry.State != Ready && entry.State != Registered) {
		return Entry{}, fastdb.Busy
	}
	if entry.Config.OperationMetrics == enabled {
		return copyEntry(entry), nil
	}
	entry.Config.OperationMetrics = enabled
	config, err := resolveConfig(fastdb.Options{Mode: entry.Config.Mode, Config: &entry.Config})
	if err != nil {
		return Entry{}, err
	}
	entry.Config = config
	if err := r.replace(entry); err != nil {
		return Entry{}, err
	}
	return copyEntry(entry), nil
}

// List returns a copy of the registrations sorted by name.
func (r *Registry) List() ([]Entry, error) {
	return r.list("")
}

// ListForAPIKey returns only registrations granted to an active key.
func (r *Registry) ListForAPIKey(id string) ([]Entry, error) {
	if !ValidID(id) {
		return nil, ErrAccessDenied
	}
	return r.list(id)
}

func (r *Registry) list(id string) ([]Entry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.usable(); err != nil {
		return nil, err
	}
	if id != "" && r.keys[id].ID == "" {
		return nil, ErrAccessDenied
	}
	result := make([]Entry, 0, len(r.entries))
	for _, entry := range orderedEntries(r.entries) {
		if id == "" || entry.Permissions[id] != "" {
			result = append(result, copyEntry(entry))
		}
	}
	return result, nil
}

func orderedEntries(entries map[string]Entry) []Entry {
	result := make([]Entry, 0, len(entries))
	result = slices.AppendSeq(result, maps.Values(entries))
	slices.SortFunc(result, func(a, b Entry) int { return cmp.Compare(a.Name, b.Name) })
	return result
}

// Close releases the root lock. Repeated calls succeed.
func (r *Registry) Close() error {
	if !r.transfer.TryLock() {
		return fastdb.Busy
	}
	defer r.transfer.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.root == nil {
		return nil
	}
	if len(r.accessPins) != 0 {
		return fastdb.Busy
	}
	for _, handle := range r.live {
		if handle.leases != 0 {
			return fastdb.Busy
		}
	}
	var closeErr error
	for id := range r.live {
		closeErr = errors.Join(closeErr, r.closeHandle(id))
	}
	if len(r.live) != 0 {
		return closeErr
	}
	root := r.root
	r.root = nil
	r.entries = nil
	r.keys = nil
	return errors.Join(closeErr, root.Close())
}
