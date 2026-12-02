package kv

import (
	"bytes"
	"errors"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestRawOperationsScopeAndBudgets(t *testing.T) {
	cfg, err := fastdb.ResolveOptions(fastdb.Options{})
	check(t, err)
	cfg.Limits.MaxKeyBytes = 24
	db, err := fastdb.Open(fastdb.Options{Config: &cfg})
	check(t, err)
	defer db.Close()
	raw, err := Open(db)
	check(t, err)
	scope, err := namespace.Collection(namespace.Documents, namespace.CollectionID{1})
	check(t, err)
	private, err := scope.EncodeKey([]byte{'x', 0}, cfg.Limits.MaxKeyBytes)
	check(t, err)
	check(t, db.Put(private, []byte("private")))
	_, _, err = raw.Get(private)
	if !errors.Is(err, fastdb.NotFound) {
		t.Fatalf("raw get reached internal record: %v", err)
	}
	check(t, raw.CompareAndSwap(private, fastdb.ExpectAbsent, []byte("raw")))
	check(t, raw.Delete(private))
	value, _, err := db.Get(private)
	check(t, err)
	if string(value) != "private" {
		t.Fatal("raw operation altered document record")
	}

	key := []byte{0xff, 0}
	check(t, raw.Batch([]Operation{
		{Kind: Expect, Key: key},
		{Kind: Put, Key: key, Value: []byte("first")},
		{Kind: Put, Key: []byte{0xff, 1}, Value: []byte("second")},
	}))
	err = raw.Batch([]Operation{{Kind: Expect, Key: key}, {Kind: Delete, Key: []byte{0xff, 1}}})
	if !errors.Is(err, fastdb.Conflict) {
		t.Fatalf("conflicting batch error = %v", err)
	}
	page, err := raw.ScanPrefix([]byte{0xff}, nil, 1)
	check(t, err)
	if len(page.Records) != 1 || !page.More || !bytes.Equal(page.Records[0].Key, key) {
		t.Fatalf("first raw page = %+v", page)
	}
	page, err = raw.ScanPrefix([]byte{0xff}, key, 2)
	check(t, err)
	if len(page.Records) != 1 || page.More || string(page.Records[0].Value) != "second" {
		t.Fatalf("second raw page = %+v", page)
	}
	page, err = raw.ScanRange(fastdb.Range{}, 10)
	check(t, err)
	if len(page.Records) != 2 {
		t.Fatalf("open range crossed namespace: %+v", page)
	}
	check(t, raw.Put(bytes.Repeat([]byte("z"), 22), nil))
	if err := raw.Put(bytes.Repeat([]byte("z"), 23), nil); !errors.Is(err, fastdb.LimitExceeded) {
		t.Fatalf("oversize key error = %v", err)
	}
}
