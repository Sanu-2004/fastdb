package documents

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"slices"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

func TestIndexKeyExactDecimalOrder(t *testing.T) {
	numbers := []json.Number{
		"-1e10000", "-15", "-10.01", "-10", "-9.99", "-1.2", "-1.19999",
		"-0.1", "-1e-10000", "-0.0", "0", "1e-10000", "0.1", "1.19999",
		"1.2", "1.2300", "123e-2", "1.23", "9.99", "10", "10.01", "15",
		"9007199254740992", "9007199254740993", "1e10000",
	}
	rank := func(number json.Number) queryRank {
		r, err := rankQueryValue(number, true)
		check(t, err)
		return r
	}
	compare := func(a, b json.Number) {
		t.Helper()
		expect, ok := compareNumbers(a, b)
		if !ok {
			t.Fatalf("invalid decimal fixture: %s, %s", a, b)
		}
		aRank, bRank := rank(a), rank(b)
		left, right := appendIndexAtom(nil, aRank, false), appendIndexAtom(nil, bRank, false)
		leftDesc, rightDesc := appendIndexAtom(nil, aRank, true), appendIndexAtom(nil, bRank, true)
		if cmp.Compare(bytes.Compare(left, right), 0) != expect ||
			cmp.Compare(bytes.Compare(leftDesc, rightDesc), 0) != -expect ||
			(expect != 0 && (bytes.HasPrefix(left, right) || bytes.HasPrefix(right, left))) {
			t.Fatalf("decimal %s vs %s, expect %d, asc %x vs %x, desc %x vs %x",
				a, b, expect, left, right, leftDesc, rightDesc)
		}
	}
	for _, a := range numbers {
		for _, b := range numbers {
			compare(a, b)
		}
	}
	random := rand.New(rand.NewSource(57))
	for range 200 {
		compare(json.Number(fmt.Sprintf("%de%d", random.Int63()-(1<<61), random.Intn(601)-300)),
			json.Number(fmt.Sprintf("%de%d", random.Int63()-(1<<61), random.Intn(601)-300)))
	}
}

func TestIndexKeyScalarTypesAndCompoundBoundaries(t *testing.T) {
	ranks := []queryRank{{kind: queryMissing}, {kind: queryNull}, {kind: queryFalse}, {kind: queryTrue}}
	zero, err := rankQueryValue(json.Number("0"), true)
	check(t, err)
	ranks = append(ranks, zero)
	for _, text := range []string{"", "\x00", "\x00\x00", "a", "a\x00", "a\x00b", "ab", "é"} {
		ranks = append(ranks, queryRank{kind: queryString, text: text})
	}
	for i := 1; i < len(ranks); i++ {
		a, b := appendIndexAtom(nil, ranks[i-1], false), appendIndexAtom(nil, ranks[i], false)
		if bytes.Compare(a, b) >= 0 || bytes.HasPrefix(b, a) {
			t.Fatalf("type/string ordering or boundary failed: %x then %x", a, b)
		}
	}
	tuple := func(a, b string) []byte {
		key := appendIndexAtom(nil, queryRank{kind: queryString, text: a}, false)
		return appendIndexAtom(key, queryRank{kind: queryString, text: b}, true)
	}
	if bytes.Compare(tuple("a", "\x00b"), tuple("a\x00", "b")) >= 0 ||
		bytes.Compare(tuple("same", "a"), tuple("same", "a\x00")) <= 0 {
		t.Fatal("compound components collided or lost their independent directions")
	}
}

func TestIndexKeyNativeOrderMatchesQueryAcrossReopen(t *testing.T) {
	options := fastdb.Options{Mode: fastdb.LSM, Path: t.TempDir()}
	db, catalog, store := openTest(t, options)
	entry, err := catalog.Create("items")
	check(t, err)
	scope, err := namespace.Collection(namespace.Indexes, entry.ID)
	check(t, err)
	for id, object := range map[string]map[string]any{
		"a":     {"g": "a\x00", "n": json.Number("0")},
		"b":     {"g": "a", "n": json.Number("9007199254740993")},
		"b\x00": {"g": "a", "n": json.Number("9.007199254740993e15")},
		"c":     {"g": "a", "n": json.Number("9007199254740992")},
		"d":     {"g": "a", "n": nil},
		"e":     {"g": "a"},
		"f":     {"g": "é", "n": json.Number("-5")},
	} {
		object["_id"] = id
		input, err := json.Marshal(object)
		check(t, err)
		_, err = store.Insert("items", input)
		check(t, err)
		group, err := rankQueryValue(object["g"], true)
		check(t, err)
		number, present := object["n"]
		n, err := rankQueryValue(number, present)
		check(t, err)
		key := appendIndexAtom(nil, group, false)
		key = appendIndexAtom(key, n, true)
		key = appendIndexAtom(key, queryRank{kind: queryString, text: id}, false)
		key, err = scope.EncodeKey(key, store.keyBytes)
		check(t, err)
		check(t, db.Put(key, []byte(id)))
	}
	check(t, db.Flush())
	check(t, db.Close())

	db, _, store = openTest(t, options)
	bounds, err := scope.PrefixRange(nil, nil, store.keyBytes)
	check(t, err)
	iterator, err := db.ScanRange(bounds, 32)
	check(t, err)
	var stored []string
	for {
		record, err := iterator.Next()
		if err == io.EOF {
			break
		}
		check(t, err)
		stored = append(stored, string(record.Value))
	}
	iterator.Close()
	result, err := store.Query(context.Background(), "items", []byte(`{"sort":[{"field":"/g","direction":"asc"},{"field":"/n","direction":"desc"}]}`))
	check(t, err)
	var queried []string
	for _, doc := range result.Documents {
		queried = append(queried, doc.ID)
	}
	want := []string{"b", "b\x00", "c", "d", "e", "a", "f"}
	if !slices.Equal(stored, want) || !slices.Equal(queried, want) {
		t.Fatalf("native %q, query %q, want %q", stored, queried, want)
	}
}
