//go:build linux

package documents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
	"github.com/Sanu-2004/fastdb/server/namespace"
	"github.com/Sanu-2004/fastdb/server/registry"
)

func documentRegistry(t *testing.T, path string) *registry.Registry {
	t.Helper()
	reg, err := registry.Open(path)
	check(t, err)
	t.Cleanup(func() { check(t, reg.Close()) })
	return reg
}

func withManagedDocuments(t *testing.T, reg *registry.Registry, database string, run func(*fastdb.DB, *collections.Catalog, *Store)) {
	t.Helper()
	lease, err := reg.Acquire(database)
	check(t, err)
	defer lease.Release()
	check(t, lease.WithDB(func(db *fastdb.DB) error {
		catalog, err := collections.Open(db)
		check(t, err)
		store, err := Open(db)
		check(t, err)
		run(db, catalog, store)
		return nil
	}))
}

func TestDocumentIntegrationRegistryRestartPreservesPersistentStoresOnly(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "private")
	check(t, os.Mkdir(root, 0700))
	reg := documentRegistry(t, root)
	databases := []struct {
		name  string
		mode  fastdb.Mode
		value string
	}{
		{"memory", fastdb.Memory, "memory-document-canary-57"},
		{"checkpoint", fastdb.MemoryPersistent, "checkpoint-value"},
		{"lsm", fastdb.LSM, "lsm-value"},
	}
	registrations := make([]registry.Entry, len(databases))
	first := make([]Document, len(databases))
	for i, spec := range databases {
		entry, err := reg.Create(spec.name, fastdb.Options{Mode: spec.mode})
		check(t, err)
		registrations[i] = entry
		withManagedDocuments(t, reg, spec.name, func(db *fastdb.DB, cat *collections.Catalog, store *Store) {
			_, err := cat.Create("items")
			check(t, err)
			policy := fmt.Appendf(nil, `{"properties":{"code":{"const":%q}},"required":["code"]}`, spec.value)
			_, _, err = store.SetSchema("items", 0, SchemaSpec{Mode: Strict, JSON: policy}, SchemaChangeOptions{})
			check(t, err)
			_, err = store.CreateIndex(ctx, "items", IndexSpec{Name: "code", Unique: true,
				Fields: []QueryOrder{{Field: "/code", Direction: "asc"}}})
			check(t, err)
			first[i], err = store.Insert("items", fmt.Appendf(nil, `{"_id":"shared","code":%q}`, spec.value))
			check(t, err)
			switch spec.mode {
			case fastdb.MemoryPersistent:
				check(t, db.Checkpoint())
			case fastdb.LSM:
				check(t, db.Flush())
			}
			status(t, reg.CloseDatabase(spec.name), fastdb.Busy)
			status(t, reg.Close(), fastdb.Busy)
		})
	}
	for i, spec := range databases {
		withManagedDocuments(t, reg, spec.name, func(_ *fastdb.DB, _ *collections.Catalog, store *Store) {
			assertIndexedDocuments(t, store, first[i])
		})
	}
	check(t, reg.Close())
	files, err := os.ReadDir(root)
	check(t, err)
	for _, file := range files {
		if file.IsDir() {
			continue
		}
		content, err := os.ReadFile(filepath.Join(root, file.Name()))
		check(t, err)
		if bytes.Contains(content, []byte(databases[0].value)) {
			t.Fatalf("memory-only document or schema persisted in %s", file.Name())
		}
	}
	reg = documentRegistry(t, root)
	for i, spec := range databases {
		entry, err := reg.Lookup(spec.name)
		check(t, err)
		if entry.ID != registrations[i].ID || entry.Config != registrations[i].Config {
			t.Fatalf("registry entry changed on restart: %+v", entry)
		}
		check(t, reg.OpenDatabase(spec.name))
		withManagedDocuments(t, reg, spec.name, func(_ *fastdb.DB, cat *collections.Catalog, store *Store) {
			if spec.mode == fastdb.Memory {
				_, err := cat.Get("items")
				status(t, err, fastdb.NotFound)
				_, err = store.Get("items", "shared")
				status(t, err, fastdb.NotFound)
				return
			}
			assertIndexedDocuments(t, store, first[i])
			active, err := store.GetSchema("items")
			check(t, err)
			if active.Mode != Strict || active.Version != 1 {
				t.Fatalf("reopened schema = %+v", active)
			}
			_, err = store.Insert("items", fmt.Appendf(nil, `{"_id":"duplicate","code":%q}`, spec.value))
			status(t, err, fastdb.Conflict)
			_, err = store.Insert("items", []byte(`{"_id":"wrong","code":"wrong"}`))
			status(t, err, ErrSchemaViolation)
		})
	}
}

func TestDocumentIntegrationRetirementResumesAcrossRegistryRestart(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "private")
	check(t, os.Mkdir(root, 0700))
	reg := documentRegistry(t, root)
	_, err := reg.Create("lsm", fastdb.Options{Mode: fastdb.LSM})
	check(t, err)
	var old, current collections.Entry
	var survivor Document
	var removed uint
	withManagedDocuments(t, reg, "lsm", func(db *fastdb.DB, cat *collections.Catalog, store *Store) {
		old, err = cat.Create("items")
		check(t, err)
		_, _, err = store.SetSchema("items", 0, SchemaSpec{Mode: Strict,
			JSON: []byte(`{"required":["code","legacy"]}`)}, SchemaChangeOptions{})
		check(t, err)
		spec := IndexSpec{Name: "code", Unique: true, Fields: []QueryOrder{{Field: "/code", Direction: "asc"}}}
		_, err = store.CreateIndex(ctx, "items", spec)
		check(t, err)
		for _, id := range []string{"common", "only-old"} {
			_, err := store.Insert("items", fmt.Appendf(nil, `{"_id":%q,"code":%q,"legacy":true}`, id, id))
			check(t, err)
		}
		first, err := store.Query(ctx, "items", []byte(`{"index":"code","limit":1,`+indexIntegrationSort+"}"))
		check(t, err)
		if first.NextCursor == "" {
			t.Fatal("fixture did not create an index continuation")
		}
		check(t, db.Flush())
		check(t, cat.Drop("items", old.ID))
		_, err = store.Get("items", "common")
		status(t, err, fastdb.NotFound)
		current, err = cat.Create("items")
		check(t, err)
		if current.ID == old.ID {
			t.Fatal("collection recreation reused its namespace")
		}
		_, err = store.Get("items", "only-old")
		status(t, err, fastdb.NotFound)
		policy, err := store.GetSchema("items")
		check(t, err)
		if policy.Mode != Schemaless || policy.Version != 0 {
			t.Fatalf("new collection inherited old schema: %+v", policy)
		}
		indexes, err := store.ListIndexes("items")
		check(t, err)
		if len(indexes) != 0 {
			t.Fatalf("new collection inherited old indexes: %+v", indexes)
		}
		_, err = store.CreateIndex(ctx, "items", spec)
		check(t, err)
		survivor, err = store.Insert("items", []byte(`{"_id":"common","code":"common"}`))
		check(t, err)
		_, err = store.Query(ctx, "items", fmt.Appendf(nil, `{"index":"code","limit":1,"cursor":%q,%s}`, first.NextCursor, indexIntegrationSort))
		status(t, err, fastdb.InvalidArgument)
		part, err := cat.Cleanup(1)
		check(t, err)
		if !part.Worked || part.Deleted != 1 {
			t.Fatalf("unexpected first cleanup step: %+v", part)
		}
		removed += part.Deleted
	})
	check(t, reg.Close())
	reg = documentRegistry(t, root)
	check(t, reg.OpenDatabase("lsm"))
	withManagedDocuments(t, reg, "lsm", func(db *fastdb.DB, cat *collections.Catalog, store *Store) {
		entry, err := cat.Get("items")
		check(t, err)
		if entry.ID != current.ID {
			t.Fatalf("reopened collection = %+v, want ID %x", entry, current.ID)
		}
		assertIndexedDocuments(t, store, survivor)
		drained := false
		for range 16 {
			part, err := cat.Cleanup(1)
			check(t, err)
			if part.Deleted > 1 {
				t.Fatalf("cleanup exceeded its page limit: %+v", part)
			}
			removed += part.Deleted
			if !part.Worked {
				drained = true
				break
			}
		}
		// Two documents, two schema records, one index catalog, two
		// index entries and two unique claims were retired.
		if !drained || removed != 9 {
			t.Fatalf("retirement has drained=%t and %d deleted records", drained, removed)
		}
		for _, kind := range []namespace.CollectionKind{namespace.Documents, namespace.Schemas, namespace.Indexes} {
			space, err := namespace.Collection(kind, old.ID)
			check(t, err)
			prefix, err := space.EncodePrefix(nil, store.keyBytes)
			check(t, err)
			page, err := db.ScanStoredKeysPrefix(prefix, 1)
			check(t, err)
			_, err = page.Next()
			page.Close()
			if !errors.Is(err, io.EOF) {
				t.Fatalf("retired namespace %v still has stored keys: %v", kind, err)
			}
		}
		assertIndexedDocuments(t, store, survivor)
		_, err = store.Insert("items", []byte(`{"_id":"duplicate","code":"common"}`))
		status(t, err, fastdb.Conflict)
		_, err = store.Get("items", "only-old")
		status(t, err, fastdb.NotFound)
	})
}
