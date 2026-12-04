//go:build linux

package httpapi

import (
	"context"
	"errors"
	"testing"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
	"github.com/Sanu-2004/fastdb/server/documents"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

func TestServerResumesRetiredCollectionCleanup(t *testing.T) {
	s, root := openTestServer(t, 0)
	_, err := s.registry.Create("store", fastdb.Options{Mode: fastdb.LSM})
	check(t, err)
	lease, err := s.registry.Acquire("store")
	check(t, err)
	defer lease.Release()
	var retiredKey []byte
	check(t, lease.WithDB(func(db *fastdb.DB) error {
		catalog, err := collections.Open(db)
		if err != nil {
			return err
		}
		entry, err := catalog.Create("items")
		if err != nil {
			return err
		}
		store, err := documents.Open(db)
		if err != nil {
			return err
		}
		if _, err := store.Insert("items", []byte(`{"_id":"old"}`)); err != nil {
			return err
		}
		space, err := namespace.Collection(namespace.Documents, entry.ID)
		if err != nil {
			return err
		}
		retiredKey, err = space.EncodeKey([]byte("old"), 4096)
		if err != nil {
			return err
		}
		return catalog.Drop("items", entry.ID)
	}))
	lease.Release()
	check(t, s.Shutdown(context.Background()))
	resumed, err := Open(Config{DataRoot: root, ListenAddress: "127.0.0.1:0", LocalDevelopment: true})
	check(t, err)
	t.Cleanup(func() { check(t, resumed.Shutdown(context.Background())) })
	check(t, resumed.registry.OpenDatabase("store"))
	lease, err = resumed.registry.Acquire("store")
	check(t, err)
	defer lease.Release()
	readRetired := func() error {
		return lease.WithDB(func(db *fastdb.DB) error {
			_, _, err := db.Get(retiredKey)
			return err
		})
	}
	check(t, readRetired())
	client, base, _ := startTestServer(t, resumed)
	createItems(t, client, base)
	_, tag := readDocument(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"old","fresh":true}`), 201)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	poll := time.NewTicker(25 * time.Millisecond)
	defer poll.Stop()
	for {
		err := readRetired()
		if errors.Is(err, fastdb.NotFound) {
			break
		}
		check(t, err)
		select {
		case <-poll.C:
		case <-ctx.Done():
			t.Fatal("serving did not reclaim the retired document incarnation")
		}
	}
	got, current := readDocument(t, sendJSON(t, client, "GET", base+documentPath("old"), ""), 200)
	if current != tag || string(got.Document["fresh"]) != "true" {
		t.Fatalf("cleanup changed the live document: %+v and %q", got, current)
	}
	lease.Release()
}
