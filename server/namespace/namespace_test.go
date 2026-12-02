package namespace

import (
	"bytes"
	"errors"
	"io"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func requireStatus(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func collectionSpace(t *testing.T, kind CollectionKind, id CollectionID) Space {
	t.Helper()
	space, err := Collection(kind, id)
	check(t, err)
	return space
}

func TestNamespaceWireFormatAndOwnership(t *testing.T) {
	id := CollectionID{0: 0xfa, 15: 0xff}
	payload := []byte{0, 1, 0xff}
	for _, tc := range []struct {
		space Space
		tag   byte
		id    []byte
	}{
		{Raw(), 1, nil},
		{collectionSpace(t, Documents, id), 2, id[:]},
		{collectionSpace(t, Schemas, id), 3, id[:]},
		{collectionSpace(t, Indexes, id), 4, id[:]},
		{System(), 5, nil},
	} {
		want := append(append([]byte{1, tc.tag}, tc.id...), payload...)
		key, err := tc.space.EncodeKey(payload, uint(len(want)))
		check(t, err)
		if !bytes.Equal(key, want) {
			t.Fatalf("encoded key = %x, want %x", key, want)
		}
		got, err := tc.space.DecodeKey(key)
		check(t, err)
		got[0] = 0xab
		if !bytes.Equal(key, want) || payload[0] != 0 {
			t.Fatal("decoded key shares mutable storage")
		}
		prefix, err := tc.space.EncodePrefix(payload[:1], uint(len(want)))
		check(t, err)
		if !bytes.HasPrefix(key, prefix) || len(prefix) != len(want)-2 {
			t.Fatalf("encoded prefix %x does not fit key %x", prefix, key)
		}
	}
}

func TestNamespaceRejectsInvalidKeysScopesAndLimits(t *testing.T) {
	raw := Raw()
	doc := collectionSpace(t, Documents, CollectionID{1})
	other := collectionSpace(t, Documents, CollectionID{2})
	_, err := Collection(Documents, CollectionID{})
	requireStatus(t, err, fastdb.InvalidArgument)
	_, err = Collection(CollectionKind(255), CollectionID{1})
	requireStatus(t, err, fastdb.InvalidArgument)
	_, err = (Space{}).EncodePrefix(nil, 256)
	requireStatus(t, err, fastdb.InvalidArgument)
	_, err = raw.EncodeKey(nil, 256)
	requireStatus(t, err, fastdb.InvalidArgument)
	_, err = raw.EncodeKey([]byte("a"), 2)
	requireStatus(t, err, fastdb.LimitExceeded)
	_, err = doc.EncodePrefix(nil, 17)
	requireStatus(t, err, fastdb.LimitExceeded)
	key, err := doc.EncodeKey([]byte("a"), 19)
	check(t, err)
	for _, space := range []Space{raw, other, System(), {}} {
		_, err = space.DecodeKey(key)
		requireStatus(t, err, fastdb.InvalidArgument)
	}
	_, err = doc.DecodeKey(key[:18])
	requireStatus(t, err, fastdb.InvalidArgument)
	key[0]++
	_, err = doc.DecodeKey(key)
	requireStatus(t, err, fastdb.InvalidArgument)
}

func TestNativeRecordsAndScansStayWithinNamespaceAfterReopen(t *testing.T) {
	id := CollectionID{1, 0, 0xff}
	otherID := CollectionID{1, 0, 0xff, 2}
	raw := Raw()
	doc := collectionSpace(t, Documents, id)
	spaces := []Space{
		raw, doc, collectionSpace(t, Documents, otherID),
		collectionSpace(t, Schemas, id), collectionSpace(t, Indexes, id), System(),
	}
	userKey := []byte{0, 0xff, 'k'}
	options := fastdb.Options{Mode: fastdb.LSM, Path: t.TempDir()}
	db, err := fastdb.Open(options)
	check(t, err)
	t.Cleanup(func() { check(t, db.Close()) })
	config, err := db.Config()
	check(t, err)
	maxBytes := config.Limits.MaxKeyBytes
	for i, space := range spaces {
		key, err := space.EncodeKey(userKey, maxBytes)
		check(t, err)
		check(t, db.Put(key, []byte{byte(i)}))
	}
	privateKey, err := doc.EncodeKey(userKey, maxBytes)
	check(t, err)
	forgedUserKey, err := raw.EncodeKey(privateKey, maxBytes)
	check(t, err)
	check(t, db.Put(forgedUserKey, []byte("raw user value")))
	check(t, db.Flush())
	check(t, db.Close())
	db, err = fastdb.Open(options)
	check(t, err)

	for i, space := range spaces {
		prefix, err := space.EncodePrefix(userKey[:2], maxBytes)
		check(t, err)
		scan, err := db.ScanPrefix(prefix, 32)
		check(t, err)
		func() {
			defer scan.Close()
			record, err := scan.Next()
			check(t, err)
			key, err := space.DecodeKey(record.Key)
			check(t, err)
			if !bytes.Equal(key, userKey) || !bytes.Equal(record.Value, []byte{byte(i)}) {
				t.Fatalf("space %d read %x=%x", i, key, record.Value)
			}
			_, err = scan.Next()
			requireStatus(t, err, io.EOF)
		}()
	}
	value, _, err := db.Get(forgedUserKey)
	check(t, err)
	if string(value) != "raw user value" {
		t.Fatalf("nested raw key read %q", value)
	}
	allRaw, err := raw.EncodePrefix(nil, maxBytes)
	check(t, err)
	scan, err := db.ScanPrefix(allRaw, 32)
	check(t, err)
	defer scan.Close()
	for _, want := range [][]byte{userKey, privateKey} {
		rec, err := scan.Next()
		check(t, err)
		got, err := raw.DecodeKey(rec.Key)
		check(t, err)
		if !bytes.Equal(got, want) {
			t.Fatalf("raw scan key = %x, want %x", got, want)
		}
	}
	_, err = scan.Next()
	requireStatus(t, err, io.EOF)
}
