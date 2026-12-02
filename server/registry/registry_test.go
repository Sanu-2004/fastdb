//go:build linux

package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func openRegistry(t *testing.T, root string) *Registry {
	t.Helper()
	r, err := Open(root)
	check(t, err)
	t.Cleanup(func() { check(t, r.Close()) })
	return r
}

func privateRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "private")
	check(t, os.Mkdir(root, 0700))
	return root
}

func TestRegistryPersistsIndependentConfigs(t *testing.T) {
	root := privateRoot(t)
	r := openRegistry(t, root)
	profile := fastdb.ProfileLowMemory
	lsm, err := r.Register("store", fastdb.Options{Mode: fastdb.LSM, Profile: &profile})
	check(t, err)
	cache, err := r.Register("cache", fastdb.Options{MaxBatchOperations: 7})
	check(t, err)
	if lsm.ID == "" || cache.ID == "" || lsm.ID == cache.ID ||
		lsm.Config.Mode != fastdb.LSM || lsm.Config.Storage.MaxOpenFiles != 24 ||
		cache.Config.Mode != fastdb.Memory || cache.Config.Limits.MaxBatchOperations != 7 {
		t.Fatalf("unexpected registrations: %+v, %+v", lsm, cache)
	}
	_, err = r.Register("store", fastdb.Options{})
	wantError(t, err, fastdb.Conflict)
	check(t, r.Close())

	r = openRegistry(t, root)
	list, err := r.List()
	check(t, err)
	if len(list) != 2 || !reflect.DeepEqual(list[0], cache) || !reflect.DeepEqual(list[1], lsm) {
		t.Fatalf("reopened registrations: %+v", list)
	}
	list[0].Config.Limits.MaxBatchOperations = 99
	entry, err := r.Lookup("cache")
	check(t, err)
	if !reflect.DeepEqual(entry, cache) {
		t.Fatalf("lookup = %+v, want %+v", entry, cache)
	}
	files, err := os.ReadDir(root)
	check(t, err)
	if len(files) != 1 || files[0].Name() != "registry.json" {
		t.Fatalf("registration created unexpected files: %v", files)
	}
}

func TestRegistryRejectsNamesAndCallerPaths(t *testing.T) {
	r := openRegistry(t, privateRoot(t))
	for _, name := range []string{"", ".", "..", "../escape", "foo/bar", "foo\\bar", "/root", "Caps", "a\x00b", "-leading"} {
		_, err := r.Register(name, fastdb.Options{})
		wantError(t, err, fastdb.InvalidArgument)
	}
	outside := t.TempDir()
	_, err := r.Register("store", fastdb.Options{Mode: fastdb.LSM, Path: outside})
	wantError(t, err, fastdb.InvalidArgument)
	_, err = r.Register("store", fastdb.Options{Mode: fastdb.LSM, MaxBatchBytes: 1})
	wantError(t, err, fastdb.InvalidArgument)
	files, err := os.ReadDir(outside)
	check(t, err)
	if len(files) != 0 {
		t.Fatalf("outside directory changed: %v", files)
	}
	_, err = r.Lookup("store")
	wantError(t, err, fastdb.NotFound)
	check(t, r.Close())
	_, err = r.List()
	wantError(t, err, fastdb.Closed)
}

func TestRegistryConfinementAndLock(t *testing.T) {
	root, outside := privateRoot(t), t.TempDir()
	link := filepath.Join(outside, "linked-root")
	check(t, os.Symlink(root, link))
	if r, err := Open(link); err == nil {
		_ = r.Close()
		t.Fatal("accepted a symlink as the registry root")
	}
	target := filepath.Join(outside, "important")
	check(t, os.WriteFile(target, []byte("must stay unchanged"), 0600))
	catalog := filepath.Join(root, "registry.json")
	check(t, os.Symlink(target, catalog))
	if r, err := Open(root); err == nil {
		_ = r.Close()
		t.Fatal("accepted a symlink as the registry catalog")
	}
	contents, err := os.ReadFile(target)
	check(t, err)
	if string(contents) != "must stay unchanged" {
		t.Fatalf("outside file was changed: %q", contents)
	}
	check(t, os.Remove(catalog))

	r := openRegistry(t, root)
	if other, err := Open(root); !errors.Is(err, fastdb.Busy) {
		if other != nil {
			_ = other.Close()
		}
		t.Fatalf("second Open = %v, want Busy", err)
	}
	check(t, r.Close())
	openRegistry(t, root)

	public := filepath.Join(outside, "public")
	check(t, os.Mkdir(public, 0755))
	check(t, os.Chmod(public, 0755))
	_, err = Open(public)
	wantError(t, err, os.ErrPermission)
}

func TestRegistryInterruptedPublication(t *testing.T) {
	root := privateRoot(t)
	r := openRegistry(t, root)
	entry, err := r.Register("kept", fastdb.Options{})
	check(t, err)
	temp := filepath.Join(root, "registry.tmp")
	check(t, os.WriteFile(temp, []byte("incomplete"), 0600))
	_, err = r.Register("rejected", fastdb.Options{})
	if err == nil {
		t.Fatal("registration overwrote an existing staging file")
	}
	_, err = r.Lookup("rejected")
	wantError(t, err, fastdb.NotFound)
	check(t, r.Close())

	r = openRegistry(t, root)
	got, err := r.Lookup("kept")
	check(t, err)
	if !reflect.DeepEqual(got, entry) {
		t.Fatalf("after interrupted publication, got %+v, want %+v", got, entry)
	}
	_, err = os.Stat(temp)
	wantError(t, err, os.ErrNotExist)
	_, err = r.Register("rejected", fastdb.Options{})
	check(t, err)
}

func TestRegistryRejectsMalformedCatalog(t *testing.T) {
	for _, data := range []string{
		`{"version":2,"entries":[]}`,
		`{"version":1,"entries":[]}` + "{}",
		`{"version":1,"entries":[`,
		`{"version":1,"entries":[{"id":"../outside","name":"name"}]}`,
		strings.Repeat(" ", (1<<20)+1),
	} {
		root := privateRoot(t)
		catalog := filepath.Join(root, "registry.json")
		check(t, os.WriteFile(catalog, []byte(data), 0600))
		r, err := Open(root)
		if r != nil {
			_ = r.Close()
			t.Fatalf("opened malformed catalog of %d bytes", len(data))
		}
		wantError(t, err, fastdb.Corruption)
		contents, err := os.ReadFile(catalog)
		check(t, err)
		if string(contents) != data {
			t.Fatalf("malformed catalog of %d bytes was changed", len(data))
		}
	}
}

func TestRegistryEntryCap(t *testing.T) {
	root := privateRoot(t)
	config, err := fastdb.ResolveOptions(fastdb.Options{})
	check(t, err)
	image := catalog{Version: 1}
	for i := range 128 {
		image.Entries = append(image.Entries, Entry{ID: fmt.Sprintf("%032x", i),
			Name: fmt.Sprintf("db-%03d", i), Config: config})
	}
	data, err := json.Marshal(image)
	check(t, err)
	path := filepath.Join(root, "registry.json")
	check(t, os.WriteFile(path, data, 0600))
	r := openRegistry(t, root)
	list, err := r.List()
	check(t, err)
	if len(list) != 128 {
		t.Fatalf("loaded %d entries, want 128", len(list))
	}
	_, err = r.Register("extra", fastdb.Options{})
	wantError(t, err, fastdb.LimitExceeded)
	check(t, r.Close())
	image.Entries = append(image.Entries, Entry{ID: fmt.Sprintf("%032x", 128), Name: "extra", Config: config})
	data, err = json.Marshal(image)
	check(t, err)
	check(t, os.WriteFile(path, data, 0600))
	_, err = Open(root)
	wantError(t, err, fastdb.Corruption)
}

func TestRegistryWritesToHeldRoot(t *testing.T) {
	parent := t.TempDir()
	root, moved := filepath.Join(parent, "data"), filepath.Join(parent, "moved")
	check(t, os.Mkdir(root, 0700))
	r := openRegistry(t, root)
	check(t, os.Rename(root, moved))
	check(t, os.Mkdir(root, 0700))
	entry, err := r.Register("kept", fastdb.Options{})
	check(t, err)
	_, err = os.Stat(filepath.Join(root, "registry.json"))
	wantError(t, err, os.ErrNotExist)
	check(t, r.Close())
	r = openRegistry(t, moved)
	got, err := r.Lookup("kept")
	check(t, err)
	if !reflect.DeepEqual(got, entry) {
		t.Fatalf("lookup in held root = %+v, want %+v", got, entry)
	}
}

func TestRegistryConcurrentRegistration(t *testing.T) {
	r := openRegistry(t, privateRoot(t))
	const attempts = 12
	var workers sync.WaitGroup
	results := make(chan error, attempts)
	start := make(chan struct{})
	for range attempts {
		workers.Go(func() {
			<-start
			_, err := r.Register("db", fastdb.Options{})
			results <- err
		})
	}
	close(start)
	workers.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else {
			wantError(t, err, fastdb.Conflict)
		}
	}
	if successes != 1 {
		t.Fatalf("registered one name %d times", successes)
	}
}
