package documents

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestDocumentQueryProjectionAndScalarSort(t *testing.T) {
	_, catalog, store := openTest(t, fastdb.Options{})
	_, err := catalog.Create("items")
	check(t, err)
	for id, fields := range map[string]string{
		"a": `"rank":9007199254740993,"profile":{"a/b":null,"other":9},"array":[{},{"v":3},{"x":4}]`,
		"b": `"rank":9007199254740992`,
		"c": `"rank":9.007199254740993e15`,
		"d": `"rank":"10"`,
		"e": `"rank":true`,
		"f": `"rank":null`,
		"g": `"present":true`,
	} {
		_, err := store.Insert("items", fmt.Appendf(nil, `{"_id":%q,%s}`, id, fields))
		check(t, err)
	}
	result, err := store.Query(context.Background(), "items", []byte(`{
		"sort":[{"field":"/rank","direction":"asc"}],
		"projection":["/profile/a~1b","/array/1/v","/missing"]
	}`))
	check(t, err)
	var ids []string
	for _, doc := range result.Documents {
		ids = append(ids, doc.ID)
		if doc.Revision == 0 {
			t.Fatalf("projected row lost its native revision: %+v", doc)
		}
	}
	if !slices.Equal(ids, []string{"g", "f", "e", "b", "a", "c", "d"}) {
		t.Fatalf("ascending sort = %v", ids)
	}
	if string(result.Documents[4].JSON) != `{"_id":"a","array":[null,{"v":3},null],"profile":{"a/b":null}}` ||
		string(result.Documents[0].JSON) != `{"_id":"g"}` || result.Stats.Plan != "collection_scan_sort" {
		t.Fatalf("projection and plan = %+v", result)
	}
	result, err = store.Query(context.Background(), "items", []byte(`{"sort":[{"field":"/rank","direction":"desc"},{"field":"/_id","direction":"desc"}],"limit":4}`))
	check(t, err)
	ids = ids[:0]
	for _, doc := range result.Documents {
		ids = append(ids, doc.ID)
	}
	if !slices.Equal(ids, []string{"d", "c", "a", "b"}) || !result.HasMore {
		t.Fatalf("descending sort = %v, more = %t", ids, result.HasMore)
	}
}

func TestDocumentQueryCursorBindsQueryCollectionAndRevision(t *testing.T) {
	_, catalog, store := openTest(t, fastdb.Options{})
	ctx := context.Background()
	for _, name := range []string{"items", "other"} {
		_, err := catalog.Create(name)
		check(t, err)
		for i, id := range []string{"a", "b", "c", "d", "e"} {
			_, err := store.Insert(name, fmt.Appendf(nil, `{"_id":%q,"n":%d}`, id, i/2))
			check(t, err)
		}
	}
	const sorted = `"limit":2,"sort":[{"field":"/n","direction":"desc"}]`
	first, err := store.Query(ctx, "items", []byte("{"+sorted+"}"))
	check(t, err)
	if first.NextCursor == "" || !first.HasMore {
		t.Fatalf("expected a continuation: %+v", first)
	}
	page := func(name, fields, cursor string) (QueryResult, error) {
		return store.Query(ctx, name, fmt.Appendf(nil, `{"cursor":%q, %s}`, cursor, fields))
	}
	_, err = page("other", sorted, first.NextCursor)
	status(t, err, fastdb.InvalidArgument)
	_, err = page("items", sorted+`,"projection":["/n"]`, first.NextCursor)
	status(t, err, fastdb.InvalidArgument)
	_, err = page("items", sorted, "A"+first.NextCursor)
	status(t, err, fastdb.InvalidArgument)

	// Reordering object fields and adding whitespace leaves the query binding intact.
	second, err := page("items", `"sort":[{ "direction":"desc", "field":"/n" }], "limit":2`, first.NextCursor)
	check(t, err)
	third, err := page("items", sorted, second.NextCursor)
	check(t, err)
	all := append(append(first.Documents, second.Documents...), third.Documents...)
	var ids []string
	for _, doc := range all {
		ids = append(ids, doc.ID)
	}
	if !slices.Equal(ids, []string{"e", "c", "d", "a", "b"}) || third.HasMore || third.NextCursor != "" {
		t.Fatalf("sorted pagination = %v, last result %+v", ids, third)
	}
	if first.Stats.SnapshotRevision != second.Stats.SnapshotRevision || second.Stats.SnapshotRevision != third.Stats.SnapshotRevision {
		t.Fatal("unchanged continuation did not preserve the snapshot revision")
	}

	natural, err := store.Query(ctx, "items", []byte(`{"limit":1}`))
	check(t, err)
	next, err := page("items", `"limit":1`, natural.NextCursor)
	check(t, err)
	if next.Documents[0].ID != "b" || next.Stats.Examined != 2 {
		t.Fatalf("natural order did not seek after first page: %+v", next)
	}
	padded := `{"limit":1` + strings.Repeat(" ", maxQueryInputBytes-len(`{"limit":1}`))
	firstAtLimit, err := store.Query(ctx, "items", []byte(padded+"}"))
	check(t, err)
	nextAtLimit, err := store.Query(ctx, "items", fmt.Appendf(nil, `%s,"cursor":%q}`, padded, firstAtLimit.NextCursor))
	check(t, err)
	if nextAtLimit.Documents[0].ID != "b" {
		t.Fatalf("max-sized first page could not resume: %+v", nextAtLimit)
	}
	_, err = store.Insert("other", []byte(`{"_id":"new"}`))
	check(t, err)
	_, err = page("items", sorted, first.NextCursor)
	status(t, err, fastdb.Conflict)
	entry, err := catalog.Get("items")
	check(t, err)
	check(t, catalog.Drop("items", entry.ID))
	_, err = catalog.Create("items")
	check(t, err)
	_, err = page("items", sorted, first.NextCursor)
	status(t, err, fastdb.InvalidArgument)
}

func TestDocumentQueryCursorExpirationAndStoreScope(t *testing.T) {
	db, catalog, store := openTest(t, fastdb.Options{})
	entry, err := catalog.Create("items")
	check(t, err)
	query, err := parseCollectionQuery([]byte(`{"limit":1}`))
	check(t, err)
	token := store.encodeQueryCursor(entry.ID, query.digest, queryCursor{
		anchor: "a", revision: 1, expires: time.Now().Add(-time.Minute).Unix(),
	})
	_, err = store.Query(context.Background(), "items", fmt.Appendf(nil, `{"limit":1,"cursor":%q}`, token))
	status(t, err, fastdb.Conflict)
	token = store.encodeQueryCursor(entry.ID, query.digest, queryCursor{
		anchor: "a", revision: 1, expires: time.Now().Add(time.Minute).Unix(),
	})
	other, err := Open(db)
	check(t, err)
	_, err = other.Query(context.Background(), "items", fmt.Appendf(nil, `{"limit":1,"cursor":%q}`, token))
	status(t, err, fastdb.InvalidArgument)
}

func TestDocumentQueryExplainAndSortLimits(t *testing.T) {
	db, catalog, store := openTest(t, fastdb.Options{})
	_, err := catalog.Create("items")
	check(t, err)
	ctx := context.Background()
	for _, invalid := range []string{
		`{"projection":["/a","/a/b"]}`, `{"projection":["/_rev"]}`, `{"projection":["/a","/a"]}`,
		`{"projection":null}`, `{"sort":[{"field":"/a","direction":"up"}]}`,
		`{"sort":[{"field":"/a","direction":"asc"},{"field":"/a","direction":"desc"}]}`,
	} {
		_, err := store.Query(ctx, "items", []byte(invalid))
		status(t, err, fastdb.InvalidArgument)
	}
	input := []byte(`{"sort":[{"field":"/n","direction":"desc"}],"projection":[],"limit":1}`)
	view, err := db.Snapshot()
	check(t, err)
	plan, err := store.ExplainQuery(ctx, "items", input)
	check(t, err)
	view.Close()
	if plan.Strategy != "collection_scan_sort" || plan.Limit != 1 ||
		!slices.Equal(plan.Order, []QueryOrder{{Field: "/n", Direction: "desc"}, {Field: "/_id", Direction: "asc"}}) {
		t.Fatalf("query plan = %+v", plan)
	}
	_, err = store.Insert("items", []byte(`{"_id":"complex","n":[1]}`))
	check(t, err)
	_, err = store.Query(ctx, "items", input)
	status(t, err, fastdb.Unsupported)
	for i := range 6 {
		body, err := json.Marshal(map[string]any{"_id": fmt.Sprintf("large-%d", i), "n": i, "padding": strings.Repeat("x", 760<<10)})
		check(t, err)
		_, err = store.Insert("items", body)
		check(t, err)
	}
	result, err := store.Query(ctx, "items", []byte(`{"filter":{"/_id":{"$ne":"complex"}},"sort":[{"field":"/n","direction":"asc"}],"projection":[],"limit":1}`))
	status(t, err, fastdb.LimitExceeded)
	if len(result.Documents) != 0 {
		t.Fatalf("sort limit returned partial output: %+v", result)
	}
}
