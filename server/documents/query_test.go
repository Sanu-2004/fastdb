package documents

import (
	"context"
	"fmt"
	"strings"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestDocumentQueryUsesScopedSnapshotPages(t *testing.T) {
	options := fastdb.Options{Mode: fastdb.LSM, Path: t.TempDir()}
	config, err := fastdb.ResolveOptions(options)
	check(t, err)
	config.Limits.MaxScanRecords = 1
	options.Config = &config
	db, catalog, store := openTest(t, options)
	_, err = catalog.Create("items")
	check(t, err)
	_, err = catalog.Create("others")
	check(t, err)
	bodies := []string{
		`{"_id":"c","age":9007199254740993.0,"roles":["owner"]}`,
		`{"_id":"b","age":9007199254740992,"meta":{"a/b":null}}`,
		`{"_id":"d","age":9007199254740994,"meta":{}}`,
		`{"_id":"a","age":9007199254740993,"meta":{"a/b":null}}`,
	}
	for _, body := range bodies {
		_, err := store.Insert("items", []byte(body))
		check(t, err)
	}
	_, err = store.Insert("others", []byte(`{"_id":"0","age":9007199254740993,"meta":{"a/b":null}}`))
	check(t, err)
	deleted, err := store.Insert("items", []byte(`{"_id":"0","age":9007199254740993,"meta":{"a/b":null}}`))
	check(t, err)
	check(t, db.Flush())
	check(t, store.Delete("items", deleted.ID, deleted.Revision))
	policy := SchemaSpec{Mode: Warn, JSON: []byte(`true`)}
	_, _, err = store.SetSchema("items", 0, policy, SchemaChangeOptions{})
	check(t, err)

	filter := `{"$and":[{"/age":{"$gte":9007199254740993}},{"$or":[{"/meta/a~1b":{"$exists":true,"$eq":null}},{"/roles":{"$in":[["owner"]]}}]}]}`
	query := func(limit int) QueryResult {
		t.Helper()
		result, err := store.Query(context.Background(), "items", fmt.Appendf(nil, `{"filter":%s,"limit":%d}`, filter, limit))
		check(t, err)
		return result
	}
	one := query(1)
	if len(one.Documents) != 1 || one.Documents[0].ID != "a" || !one.HasMore ||
		one.Stats.Plan != "collection_scan" || one.Stats.Examined != 3 || one.Stats.Pages != 3 || one.Stats.SnapshotRevision == 0 {
		t.Fatalf("first page = %+v", one)
	}
	both := query(2)
	if len(both.Documents) != 2 || both.Documents[0].ID != "a" || both.Documents[1].ID != "c" ||
		both.HasMore || both.Stats.Examined != 4 || both.Stats.Pages != 4 ||
		both.Documents[1].Revision == 0 {
		t.Fatalf("full query = %+v", both)
	}
}

func TestDocumentQueryRejectsInvalidOrCanceledRequests(t *testing.T) {
	db, catalog, store := openTest(t, fastdb.Options{})
	_, err := catalog.Create("items")
	check(t, err)
	for _, tc := range []struct {
		request string
		want    error
	}{
		{`{"unknown":true}`, fastdb.InvalidArgument},
		{`{"limit":0}`, fastdb.InvalidArgument},
		{`{"limit":1.5}`, fastdb.InvalidArgument},
		{`{"limit":101}`, fastdb.LimitExceeded},
		{`{"filter":null}`, fastdb.InvalidArgument},
		{`{"filter":{"$or":[]}}`, fastdb.InvalidArgument},
		{`{"filter":{"$and":[{}]}}`, fastdb.InvalidArgument},
		{`{"filter":{"a":{"$eq":1}}}`, fastdb.InvalidArgument},
		{`{"filter":{"/a":{"$regex":"anything"}}}`, fastdb.InvalidArgument},
		{`{"filter":{"/a":{"$eq":1},"/a":{"$eq":2}}}`, fastdb.InvalidArgument},
		{`{"filter":` + strings.Repeat(`{"$and":[`, 9) + `{"/x":{"$eq":0}}` + strings.Repeat(`]}`, 9) + `}`, fastdb.LimitExceeded},
		{strings.Repeat(" ", 65<<10), fastdb.LimitExceeded},
	} {
		result, err := store.Query(context.Background(), "items", []byte(tc.request))
		status(t, err, tc.want)
		if len(result.Documents) != 0 || result.Stats.Examined != 0 {
			t.Fatalf("invalid query returned results: %+v", result)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = store.Query(ctx, "items", []byte(`{}`))
	status(t, err, context.Canceled)

	view, err := db.Snapshot()
	check(t, err)
	defer view.Close()
	_, err = store.Query(context.Background(), "items", []byte(`{}`))
	status(t, err, fastdb.LimitExceeded)
}

func TestDocumentQueryBoundsScanAndReleasesSnapshot(t *testing.T) {
	db, catalog, store := openTest(t, fastdb.Options{})
	_, err := catalog.Create("items")
	check(t, err)
	const scanCap = 4096
	for start := 0; start < scanCap+1; start += 64 {
		batch := make([]DocumentMutation, 0, 64)
		for i := start; i < min(start+64, scanCap+1); i++ {
			batch = append(batch, DocumentMutation{Kind: MutationInsert, ID: fmt.Sprintf("%05d", i), JSON: []byte(`{"present":true}`)})
		}
		_, err = store.WriteBatch("items", batch)
		check(t, err)
	}
	result, err := store.Query(context.Background(), "items", []byte(`{"filter":{"/missing":{"$exists":true}}}`))
	status(t, err, fastdb.LimitExceeded)
	if len(result.Documents) != 0 {
		t.Fatalf("bounded query returned partial data: %+v", result)
	}
	view, err := db.Snapshot()
	check(t, err)
	view.Close()

	result, err = store.Query(context.Background(), "items", []byte(`{"filter":{"/present":{"$eq":true}},"limit":1}`))
	check(t, err)
	if len(result.Documents) != 1 || result.Documents[0].ID != "00000" || result.Stats.Examined != 2 || !result.HasMore {
		t.Fatalf("limit did not stop after lookahead: %+v", result)
	}
}
