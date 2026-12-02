package documents

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
	"github.com/Sanu-2004/fastdb/server/kv"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func status(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func openTest(t *testing.T, opt fastdb.Options) (*fastdb.DB, *collections.Catalog, *Store) {
	t.Helper()
	db, err := fastdb.Open(opt)
	check(t, err)
	t.Cleanup(func() { check(t, db.Close()) })
	c, err := collections.Open(db)
	check(t, err)
	store, err := Open(db)
	check(t, err)
	return db, c, store
}

func TestDocumentIDsAndNumericPrecisionAcrossReopen(t *testing.T) {
	opt := fastdb.Options{Mode: fastdb.LSM, Path: t.TempDir()}
	db, c, store := openTest(t, opt)
	_, err := c.Create("items")
	check(t, err)
	const integer = "900719925474099312345678901234567890"
	source := []byte(`{"_id":"abc","number":` + integer + `,"nested":{"items":[null,true,{"emoji":"\ud83d\ude00"}]}}`)
	a, err := store.Insert("items", source)
	check(t, err)
	if a.ID != "abc" || a.Revision == 0 || !bytes.Contains(a.JSON, []byte(integer)) {
		t.Fatalf("inserted document = %+v", a)
	}
	b, err := store.Insert("items", []byte(`{"note":"generated"}`))
	check(t, err)
	if b.ID == "" || b.ID == a.ID || b.Revision <= a.Revision {
		t.Fatalf("generated document = %+v", b)
	}
	var object map[string]json.RawMessage
	check(t, json.Unmarshal(b.JSON, &object))
	var id string
	check(t, json.Unmarshal(object["_id"], &id))
	if id != b.ID {
		t.Fatalf("generated ID stored as %q", id)
	}
	_, err = store.Insert("items", source)
	status(t, err, fastdb.Conflict)
	raw, err := kv.Open(db)
	check(t, err)
	check(t, raw.Put([]byte(a.ID), []byte("raw")))
	check(t, db.Flush())
	check(t, db.Close())
	_, _, store = openTest(t, opt)
	for _, want := range []Document{a, b} {
		got, err := store.Get("items", want.ID)
		check(t, err)
		if got.Revision != want.Revision || got.ID != want.ID || !bytes.Equal(got.JSON, want.JSON) {
			t.Fatalf("reopened %s = %+v", want.ID, got)
		}
		got.JSON[0] = '!'
	}
	got, err := store.Get("items", a.ID)
	check(t, err)
	if !bytes.Equal(a.JSON, got.JSON) {
		t.Fatal("caller mutation altered stored document")
	}
}

func TestStrictJSONDocumentValidation(t *testing.T) {
	_, c, store := openTest(t, fastdb.Options{})
	_, err := c.Create("items")
	check(t, err)
	for _, payload := range [][]byte{
		[]byte(`{"number":1,"num\u0062er":2}`),
		[]byte(`{"rows":[{"a":1,"a":2}]}`),
		[]byte(`{"x":"\ud800"}`),
		[]byte(`{"x":"\udc00"}`),
		[]byte(`{"x":"\ud800\u0061"}`),
		append(append([]byte(`{"x":"`), 0xff), []byte(`"}`)...),
		[]byte(`{"_id":123}`),
		[]byte(`{"_id":""}`),
		[]byte(`{"_id":"abc","_rev":3}`),
		[]byte(`{"_id":"abc"} {}`),
		[]byte(`{"number":1e123456}`),
		[]byte(`[{}]`),
	} {
		_, err := store.Insert("items", payload)
		if !errors.Is(err, fastdb.InvalidArgument) {
			t.Errorf("Insert(%q) error = %v", payload, err)
		}
	}
	_, err = store.Insert("items", []byte(`{"data":`+strings.Repeat("[", 64)+"0"+strings.Repeat("]", 64)+"}"))
	status(t, err, fastdb.LimitExceeded)
	_, err = store.Insert("items", []byte(`{"n":`+strings.Repeat("9", 129)+"}"))
	status(t, err, fastdb.LimitExceeded)
	_, err = store.Get("items", "abc")
	status(t, err, fastdb.NotFound)
	_, err = store.Insert("missing", []byte(`{}`))
	status(t, err, fastdb.NotFound)
	_, err = store.Insert("items", []byte(`{"x":"\\ud800"}`))
	check(t, err)
}

func TestDocumentLimitsIncludeGeneratedID(t *testing.T) {
	cfg, err := fastdb.ResolveOptions(fastdb.Options{})
	check(t, err)
	cfg.Limits.MaxValueBytes = 128
	_, c, store := openTest(t, fastdb.Options{Config: &cfg})
	_, err = c.Create("items")
	check(t, err)
	input := []byte(`{"value":"` + strings.Repeat("s", 100) + `"}`)
	_, err = store.Insert("items", input)
	status(t, err, fastdb.LimitExceeded)
	_, err = store.Insert("items", []byte(strings.Repeat(" ", 129)))
	status(t, err, fastdb.LimitExceeded)
	_, err = store.Insert("items", []byte(`{"_id":"small","value":"`+strings.Repeat("s", 60)+`"}`))
	check(t, err)
}

func TestConcurrentInsertAndCollectionRecreation(t *testing.T) {
	_, c, store := openTest(t, fastdb.Options{})
	entry, err := c.Create("items")
	check(t, err)
	const workers = 16
	results := make(chan error, workers)
	var group sync.WaitGroup
	for range workers {
		group.Go(func() {
			_, err := store.Insert("items", []byte(`{"_id":"same","label":"old"}`))
			results <- err
		})
	}
	group.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else {
			status(t, err, fastdb.Conflict)
		}
	}
	if success != 1 {
		t.Fatalf("successful inserts = %d", success)
	}
	old, err := store.Get("items", "same")
	check(t, err)
	check(t, c.Drop(entry.Name, entry.ID))
	_, err = c.Create("items")
	check(t, err)
	_, err = store.Get("items", "same")
	status(t, err, fastdb.NotFound)
	fresh, err := store.Insert("items", []byte(`{"_id":"same","label":"new"}`))
	check(t, err)
	if fresh.Revision <= old.Revision || bytes.Equal(fresh.JSON, old.JSON) {
		t.Fatalf("new incarnation returned %+v", fresh)
	}
}
