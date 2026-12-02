//go:build linux

package registry

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func useDB(t *testing.T, r *Registry, name string, work func(*fastdb.DB) error) {
	t.Helper()
	lease, err := r.Acquire(name)
	check(t, err)
	defer lease.Release()
	check(t, lease.WithDB(work))
}

func TestDatabaseLifecycleAndLeases(t *testing.T) {
	root := privateRoot(t)
	r := openRegistry(t, root)
	options := []fastdb.Options{
		{Mode: fastdb.Memory, MaxBatchOperations: 3},
		{Mode: fastdb.MemoryPersistent, MaxBatchOperations: 4},
		{Mode: fastdb.LSM, MaxBatchOperations: 5},
	}
	key := []byte("same-key")
	for i, opt := range options {
		name := fmt.Sprintf("db-%d", i)
		entry, err := r.Create(name, opt)
		check(t, err)
		if entry.State != Ready {
			t.Fatalf("created state = %s", entry.State)
		}
		lease, err := r.Acquire(name)
		check(t, err)
		check(t, lease.WithDB(func(db *fastdb.DB) error {
			config, err := db.Config()
			if err != nil {
				return err
			}
			if config != entry.Config {
				return fmt.Errorf("live settings differ for %s", name)
			}
			return db.Put(key, []byte(name))
		}))
		wantError(t, r.CloseDatabase(name), fastdb.Busy)
		wantError(t, r.Delete(name, entry.ID), fastdb.Busy)
		wantError(t, r.Close(), fastdb.Busy)
		lease.Release()
		lease.Release()
		wantError(t, lease.WithDB(func(*fastdb.DB) error {
			t.Error("released lease ran its callback")
			return nil
		}), fastdb.Closed)
	}
	for i := range options {
		name := fmt.Sprintf("db-%d", i)
		useDB(t, r, name, func(db *fastdb.DB) error {
			value, _, err := db.Get(key)
			if err == nil && string(value) != name {
				t.Errorf("simultaneous handle %s read %q", name, value)
			}
			return err
		})
		check(t, r.CloseDatabase(name))
		_, err := r.Acquire(name)
		wantError(t, err, fastdb.Closed)
	}
	check(t, r.Close())
	r = openRegistry(t, root)
	for i := range options {
		name := fmt.Sprintf("db-%d", i)
		entry, err := r.Lookup(name)
		check(t, err)
		check(t, r.OpenDatabase(name))
		useDB(t, r, name, func(db *fastdb.DB) error {
			value, _, err := db.Get(key)
			if i == 0 {
				wantError(t, err, fastdb.NotFound)
			} else if err != nil || string(value) != name {
				return fmt.Errorf("reopened %s value = %q: %w", name, value, err)
			}
			return nil
		})
		if i == 0 {
			_, err := os.Stat(filepath.Join(root, databaseDir(entry.ID)))
			wantError(t, err, os.ErrNotExist)
		}
	}
}

func seedState(t *testing.T, root string, state State) Entry {
	t.Helper()
	r := openRegistry(t, root)
	entry, err := r.Register("store", fastdb.Options{Mode: fastdb.LSM})
	check(t, err)
	entry.State = state
	check(t, r.replace(entry))
	check(t, r.Close())
	return entry
}

func TestCreationRecoveryBoundaries(t *testing.T) {
	for _, phase := range []string{"before-mkdir", "after-mkdir", "during-native-manifest", "after-native-open"} {
		t.Run(phase, func(t *testing.T) {
			root := privateRoot(t)
			entry := seedState(t, root, Creating)
			path := filepath.Join(root, databaseDir(entry.ID))
			if phase != "before-mkdir" {
				check(t, os.Mkdir(path, 0700))
			}
			if phase == "after-native-open" {
				db, err := fastdb.Open(fastdb.Options{Mode: fastdb.LSM, Path: path})
				check(t, err)
				check(t, db.Put([]byte("preserve"), []byte("value")))
				check(t, db.Close())
			}
			if phase == "during-native-manifest" {
				check(t, os.WriteFile(filepath.Join(path, ".manifest-1-0000000000000000.tmp"), []byte("partial"), 0600))
			}
			r := openRegistry(t, root)
			got, err := r.Lookup("store")
			check(t, err)
			if got.ID != entry.ID || got.State != Ready {
				t.Fatalf("recovery selected %+v", got)
			}
			check(t, r.OpenDatabase("store"))
			if phase == "after-native-open" {
				useDB(t, r, "store", func(db *fastdb.DB) error {
					value, _, err := db.Get([]byte("preserve"))
					if string(value) != "value" {
						t.Errorf("recovered value = %q", value)
					}
					return err
				})
			}
		})
	}
}

func TestDeleteUnmaterializedCreation(t *testing.T) {
	// This models a request racing a failed mkdir before startup recovery.
	r := openRegistry(t, privateRoot(t))
	entry, err := r.register("store", fastdb.Options{Mode: fastdb.LSM}, Creating)
	check(t, err)
	check(t, r.Delete(entry.Name, entry.ID))
	_, err = r.Lookup(entry.Name)
	wantError(t, err, fastdb.NotFound)
}

func TestDeleteConfirmationAndRecovery(t *testing.T) {
	root := privateRoot(t)
	r := openRegistry(t, root)
	entry, err := r.Create("store", fastdb.Options{Mode: fastdb.LSM})
	check(t, err)
	useDB(t, r, "store", func(db *fastdb.DB) error { return db.Put([]byte("old"), nil) })
	wantError(t, r.Delete("store", ""), fastdb.Conflict)
	check(t, r.CloseDatabase("store"))
	external, err := fastdb.Open(fastdb.Options{Mode: fastdb.LSM,
		Path: filepath.Join(root, databaseDir(entry.ID))})
	check(t, err)
	wantError(t, r.Delete("store", entry.ID), fastdb.Busy)
	check(t, external.Close())
	check(t, r.Delete("store", entry.ID))
	_, err = r.Lookup("store")
	wantError(t, err, fastdb.NotFound)
	_, err = os.Stat(filepath.Join(root, databaseDir(entry.ID)))
	wantError(t, err, os.ErrNotExist)
	recreated, err := r.Create("store", fastdb.Options{Mode: fastdb.LSM})
	check(t, err)
	if recreated.ID == entry.ID {
		t.Fatal("recreated database reused the retired ID")
	}
	wantError(t, r.Delete("store", entry.ID), fastdb.Conflict)
	useDB(t, r, "store", func(db *fastdb.DB) error {
		_, _, err := db.Get([]byte("old"))
		wantError(t, err, fastdb.NotFound)
		return nil
	})

	for _, phase := range []string{"before-rename", "after-rename", "after-remove"} {
		t.Run(phase, func(t *testing.T) {
			root := privateRoot(t)
			entry := seedState(t, root, Deleting)
			if phase != "after-remove" {
				dir := databaseDir(entry.ID)
				if phase == "after-rename" {
					dir = trashDir(entry.ID)
				}
				path := filepath.Join(root, dir)
				check(t, os.Mkdir(path, 0700))
				check(t, os.WriteFile(filepath.Join(path, "test-data"), []byte("old"), 0600))
			}
			r := openRegistry(t, root)
			_, err := r.Lookup("store")
			wantError(t, err, fastdb.NotFound)
			for _, dir := range []string{databaseDir(entry.ID), trashDir(entry.ID)} {
				_, err = os.Stat(filepath.Join(root, dir))
				wantError(t, err, os.ErrNotExist)
			}
		})
	}
}

func TestDatabaseDirectoryConfinement(t *testing.T) {
	root, outside := privateRoot(t), privateRoot(t)
	entry := seedState(t, root, Ready)
	path := filepath.Join(root, databaseDir(entry.ID))
	check(t, os.Symlink(outside, path))
	r := openRegistry(t, root)
	wantError(t, r.OpenDatabase("store"), fastdb.Corruption)
	wantError(t, r.Delete("store", entry.ID), fastdb.Corruption)
	files, err := os.ReadDir(outside)
	check(t, err)
	if len(files) != 0 {
		t.Fatalf("outside directory changed: %v", files)
	}
	check(t, os.Remove(path))
	wantError(t, r.OpenDatabase("store"), fastdb.Corruption)
	check(t, os.Mkdir(path, 0700))
	wantError(t, r.OpenDatabase("store"), fastdb.Corruption)
}

func TestNativeLifecycleUsesHeldRoot(t *testing.T) {
	root, outside := privateRoot(t), privateRoot(t)
	r := openRegistry(t, root)
	moved := root + "-moved"
	check(t, os.Rename(root, moved))
	check(t, os.Symlink(outside, root))
	entry, err := r.Create("held", fastdb.Options{Mode: fastdb.LSM})
	check(t, err)
	check(t, r.CloseDatabase("held"))
	keep := filepath.Join(outside, "keep")
	check(t, os.WriteFile(keep, []byte("preserve"), 0600))
	check(t, os.Symlink(keep, filepath.Join(moved, databaseDir(entry.ID), "link")))
	check(t, r.Delete("held", entry.ID))
	data, err := os.ReadFile(keep)
	check(t, err)
	if string(data) != "preserve" {
		t.Fatalf("outside file changed: %q", data)
	}
	files, err := os.ReadDir(outside)
	check(t, err)
	if len(files) != 1 {
		t.Fatalf("unexpected files outside held root: %v", files)
	}
}

func TestCatalogSyncUncertainty(t *testing.T) {
	root := privateRoot(t)
	r := openRegistry(t, root)
	r.syncCatalog = func() error { return syscall.EIO }
	_, err := r.Create("store", fastdb.Options{Mode: fastdb.LSM})
	wantError(t, err, fastdb.CommitUncertain)
	wantError(t, err, syscall.EIO)
	_, err = r.Lookup("store")
	wantError(t, err, fastdb.CommitUncertain)
	check(t, r.Close())
	r = openRegistry(t, root)
	entry, err := r.Lookup("store")
	check(t, err)
	if entry.State != Ready {
		t.Fatalf("reopened state = %q", entry.State)
	}
	check(t, r.OpenDatabase("store"))
}

func TestDatabasePermissionsPersistAndCopy(t *testing.T) {
	root := privateRoot(t)
	r := openRegistry(t, root)
	_, err := r.Create("store", fastdb.Options{})
	check(t, err)
	acl := map[string]Permission{"reader": ReadOnly, "owner": Admin}
	check(t, r.SetPermissions("store", acl))
	acl["reader"] = Admin
	entry, err := r.Lookup("store")
	check(t, err)
	if entry.Permissions["reader"] != ReadOnly {
		t.Fatal("input map altered stored permissions")
	}
	entry.Permissions["reader"] = Admin
	wantError(t, r.SetPermissions("store", map[string]Permission{"reader": "invalid"}), fastdb.InvalidArgument)
	check(t, r.Close())
	r = openRegistry(t, root)
	entry, err = r.Lookup("store")
	check(t, err)
	if entry.Permissions["reader"] != ReadOnly || entry.Permissions["owner"] != Admin {
		t.Fatalf("reopened permissions = %v", entry.Permissions)
	}
}

func TestConcurrentLeaseRelease(t *testing.T) {
	r := openRegistry(t, privateRoot(t))
	_, err := r.Create("store", fastdb.Options{})
	check(t, err)
	lease, err := r.Acquire("store")
	check(t, err)
	entered, exit := make(chan struct{}), make(chan struct{})
	var workers sync.WaitGroup
	workers.Go(func() {
		if err := lease.WithDB(func(db *fastdb.DB) error {
			close(entered)
			<-exit
			return db.Put([]byte("key"), nil)
		}); err != nil {
			t.Error(err)
		}
	})
	<-entered
	workers.Go(lease.Release)
	err = r.CloseDatabase("store")
	close(exit)
	workers.Wait()
	if !errors.Is(err, fastdb.Busy) {
		t.Fatalf("close during leased callback = %v", err)
	}
	check(t, r.CloseDatabase("store"))
}
