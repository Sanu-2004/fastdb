//go:build linux

package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const itemsRoute = documentDB + "/collections/items"

func TestIndexedQuerySnapshotContention(t *testing.T) {
	for _, mode := range []string{"lsm", "memory_persistent"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := openTestServer(t, 0)
			client, base, _ := startTestServer(t, s)
			provisionDocuments(t, client, base, mode)
			_, _ = readDocument(t, sendJSON(t, client, "POST", base+documentRoute,
				`{"_id":"one","status":"open"}`), 201)
			index := readResponse[struct{ Name string }](t, sendJSON(t, client, "POST", base+itemsRoute+"/indexes",
				`{"name":"by-status","fields":[{"field":"/status","direction":"asc"}]}`), 201)
			if index.Name != "by-status" {
				t.Fatalf("created index = %+v", index)
			}
			lease, err := s.registry.Acquire("store")
			check(t, err)
			defer lease.Release()
			var held *fastdb.Snapshot
			check(t, lease.WithDB(func(db *fastdb.DB) error {
				var err error
				held, err = db.Snapshot()
				return err
			}))
			defer held.Close()

			query := `{"index":"by-status","sort":[{"field":"/status","direction":"asc"}]}`
			request := func(ctx context.Context, body string) *http.Response {
				r := httptest.NewRequestWithContext(ctx, "POST", base+itemsRoute+"/query", strings.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				s.http.Handler.ServeHTTP(rec, r)
				return rec.Result()
			}
			assertHTTP(t, request(t.Context(), `{"limit":101}`), 413, "limit_exceeded")
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			assertHTTP(t, request(ctx, query), 504, "deadline_exceeded")

			held.Close()
			result := readResponse[struct {
				Documents []struct{ ID string }
				Stats     queryStats
			}](t, request(t.Context(), query), 200)
			if len(result.Documents) != 1 || result.Documents[0].ID != "one" ||
				result.Stats.Index != "by-status" || result.Stats.SnapshotRevision == "" {
				t.Fatalf("indexed result after snapshot release = %+v", result)
			}
		})
	}
}

func TestVersionedDocumentPatchAndBatch(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	provisionDocuments(t, client, base, "lsm")
	_, tag := readDocument(t, sendJSON(t, client, "POST", base+documentRoute,
		`{"_id":"one","available":2,"nested":{"city":"Pune"}}`), 201)
	path := base + documentPath("one")
	patch := func(media, body, etag string) *http.Response {
		return documentRequest(t, client, "PATCH", path, body, media, etag)
	}
	assertHTTP(t, documentRequest(t, client, "PATCH", path, `[]`, "application/json-patch+json"), 428, "precondition_required")
	assertHTTP(t, patch("application/merge-patch+json", `{}`, tag), 415, "unsupported_media_type")
	assertHTTP(t, patch("application/json-patch+json",
		`[{"op":"replace","path":"/nested/city","value":"Goa"},{"op":"test","path":"/available","value":9}]`, tag), 409, "conflict")
	got, gotTag := readDocument(t, sendJSON(t, client, "GET", path, ""), 200)
	if gotTag != tag || string(got.Document["nested"]) != `{"city":"Pune"}` {
		t.Fatalf("failed patch changed the document: %+v with %q", got, gotTag)
	}
	_, current := readDocument(t, patch("application/json-patch+json",
		`[{"op":"replace","path":"/nested/city","value":"Goa"}]`, tag), 200)
	assertHTTP(t, patch("application/json-patch+json", `[]`, tag), 412, "precondition_failed")
	assertHTTP(t, patch("application/json",
		`{"condition":{"/available":{"$gte":3}},"update":{"$inc":{"/available":-1}}}`, current), 409, "condition_failed")
	row, current := readDocument(t, patch("application/json",
		`{"condition":{"/available":{"$gte":2}},"update":{"$inc":{"/available":-1}}}`, current), 200)
	if string(row.Document["available"]) != "1" || string(row.Document["nested"]) != `{"city":"Goa"}` {
		t.Fatalf("typed update result = %+v", row)
	}

	_, other := readDocument(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"two"}`), 201)
	batch := base + itemsRoute + "/batch"
	input := fmt.Sprintf(`{"operations":[{"op":"insert","id":"three","body":{"n":9007199254740993}},
		{"op":"update","id":"one","if_match":%q,"body":{"condition":{"/available":{"$gte":%d}},"update":{"$inc":{"/available":-1}}}},
		{"op":"delete","id":"two","if_match":%q}]}`, current, 2, other)
	assertHTTP(t, sendJSON(t, client, "POST", batch, input), 409, "condition_failed")
	assertHTTP(t, sendJSON(t, client, "GET", base+documentPath("three"), ""), 404, "not_found")
	_, stillOther := readDocument(t, sendJSON(t, client, "GET", base+documentPath("two"), ""), 200)
	if stillOther != other {
		t.Fatal("rejected batch changed a second document")
	}
	input = fmt.Sprintf(`{"operations":[{"op":"insert","id":"three","body":{"n":9007199254740993}},
		{"op":"update","id":"one","if_match":%q,"body":{"condition":{"/available":{"$gte":1}},"update":{"$inc":{"/available":-1}}}},
		{"op":"delete","id":"two","if_match":%q}]}`, current, other)
	type batchResult struct {
		Results []struct {
			ID, ETag, Revision string
			Document           map[string]json.RawMessage
		}
	}
	result := readResponse[batchResult](t, sendJSON(t, client, "POST", batch, input), 200)
	if len(result.Results) != 3 || result.Results[0].ID != "three" || result.Results[0].ETag == "" ||
		string(result.Results[0].Document["n"]) != "9007199254740993" ||
		result.Results[1].ETag == current || string(result.Results[1].Document["available"]) != "0" ||
		result.Results[2].Revision == "" || result.Results[2].ETag != "" || result.Results[2].Document != nil {
		t.Fatalf("batch results = %+v", result)
	}
	assertHTTP(t, sendJSON(t, client, "GET", base+documentPath("two"), ""), 404, "not_found")
	assertHTTP(t, sendJSON(t, client, "POST", batch, fmt.Sprintf(`{"operations":[
		{"op":"insert","id":"four","body":{}},{"op":"replace","id":"one","if_match":%q,"body":{}}]}`, current)), 409, "conflict")
	assertHTTP(t, sendJSON(t, client, "GET", base+documentPath("four"), ""), 404, "not_found")
}

func TestVersionedSchemaHistoryCompatibilityAndDryRun(t *testing.T) {
	s, root := openTestServer(t, 0)
	client, base, done := startTestServer(t, s)
	provisionDocuments(t, client, base, "lsm")
	_, _ = readDocument(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"legacy"}`), 201)
	path := base + itemsRoute + "/schema"
	type policy struct {
		Mode, Version string
		Schema        json.RawMessage
	}
	start := readResponse[policy](t, sendJSON(t, client, "GET", path, ""), 200)
	if start.Mode != "schemaless" || start.Version != "0" {
		t.Fatalf("initial policy = %+v", start)
	}
	const schema = `{"type":"object","properties":{"name":{"$ref":"#/$defs/name"}},"required":["name"],"$defs":{"name":{"type":"string","minLength":1}}}`
	proposed := `{"mode":"strict","schema":` + schema + `}`
	type compatibility struct {
		Checked, Invalid uint
		Examples         []struct{ ID string }
	}
	report := readResponse[compatibility](t, sendJSON(t, client, "POST", path+"/compatibility", proposed), 200)
	if report.Checked != 1 || report.Invalid != 1 || len(report.Examples) != 1 || report.Examples[0].ID != "legacy" {
		t.Fatalf("compatibility report = %+v", report)
	}
	strict := `{"expected_version":"0","mode":"strict","schema":` + schema + `}`
	type refusal struct {
		Error struct {
			Code          string
			Compatibility compatibility
		}
	}
	rejected := readResponse[refusal](t, sendJSON(t, client, "PUT", path, strict), 409)
	if rejected.Error.Code != "incompatible_schema" || rejected.Error.Compatibility.Invalid != 1 {
		t.Fatalf("incompatible schema response = %+v", rejected)
	}
	strict = `{"allow_incompatible":true,` + strict[1:]
	active := readResponse[policy](t, sendJSON(t, client, "PUT", path, strict), 200)
	if active.Version != "1" || active.Mode != "strict" || len(active.Schema) == 0 {
		t.Fatalf("published policy = %+v", active)
	}
	assertHTTP(t, sendJSON(t, client, "PUT", path, strict), 409, "conflict")
	type validation struct {
		Valid      bool
		Violations []apiViolationFixture
	}
	dry := readResponse[validation](t, sendJSON(t, client, "POST", path+"/validate", `{"_id":"dry","name":0}`), 200)
	if dry.Valid || len(dry.Violations) != 1 || dry.Violations[0].InstancePath != "/name" {
		t.Fatalf("dry-run validation = %+v", dry)
	}
	good := readResponse[validation](t, sendJSON(t, client, "POST", path+"/validate", `{"_id":"dry","name":"ok"}`), 200)
	if !good.Valid {
		t.Fatalf("valid dry run = %+v", good)
	}
	assertHTTP(t, sendJSON(t, client, "GET", base+documentPath("dry"), ""), 404, "not_found")
	assertHTTP(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"new"}`), 422, "schema_violation")
	assertHTTP(t, sendJSON(t, client, "PUT", path,
		`{"expected_version":"1","mode":"strict","schema":{"$ref":"https://example.invalid/schema"}}`), 400, "invalid_argument")
	disabled := readResponse[policy](t, sendJSON(t, client, "PUT", path, `{"expected_version":"1","mode":"schemaless"}`), 200)
	if disabled.Version != "2" || disabled.Mode != "schemaless" {
		t.Fatalf("disabled policy = %+v", disabled)
	}
	check(t, s.Shutdown(context.Background()))
	check(t, <-done)
	reopened, err := Open(Config{DataRoot: root, ListenAddress: "127.0.0.1:0", LocalDevelopment: true})
	check(t, err)
	t.Cleanup(func() { check(t, reopened.Shutdown(context.Background())) })
	client, base, _ = startTestServer(t, reopened)
	assertBytes(t, sendJSON(t, client, "POST", base+documentDB+"/open", ""), 204, nil)
	historical := readResponse[policy](t, sendJSON(t, client, "GET", base+itemsRoute+"/schema?version=1", ""), 200)
	if historical.Mode != active.Mode || historical.Version != active.Version || string(historical.Schema) != string(active.Schema) {
		t.Fatalf("historical schema = %+v, want %+v", historical, active)
	}
}

type indexedQueryFixture struct {
	Documents  []apiDocumentFixture
	More       bool
	NextCursor string `json:"next_cursor"`
	Stats      struct {
		Plan, Index      string
		SnapshotRevision string `json:"snapshot_revision"`
		Examined         int
	}
}

func TestVersionedQueryCursorIsolationAndExplain(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	provisionDocuments(t, client, base, "memory")
	for _, db := range []string{base + documentDB, base + "/api/v1/databases/other"} {
		if db != base+documentDB {
			readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+"/api/v1/databases", `{"name":"other","mode":"memory"}`), 201)
			readResponse[apiCollectionFixture](t, sendJSON(t, client, "POST", db+"/collections", `{"name":"items"}`), 201)
		}
		for _, value := range []string{`{"_id":"a","score":9007199254740993,"other":7}`, `{"_id":"b","score":9007199254740992}`} {
			_, _ = readDocument(t, sendJSON(t, client, "POST", db+"/collections/items/documents", value), 201)
		}
	}
	path := base + itemsRoute + "/query"
	const shape = `{"projection":["/score"],"filter":{"/score":{"$gte":9007199254740992}},"sort":[{"field":"/score","direction":"desc"}],"limit":1`
	p := readResponse[indexedQueryFixture](t, sendJSON(t, client, "POST", path, shape+"}"), 200)
	if len(p.Documents) != 1 || !p.More || p.NextCursor == "" || p.Stats.SnapshotRevision == "" ||
		p.Stats.Examined != 2 || string(p.Documents[0].Document["_id"]) != `"a"` ||
		p.Documents[0].Document["other"] != nil || p.Stats.Plan != "collection_scan_sort" {
		t.Fatalf("first result page = %+v", p)
	}
	type plan struct {
		Strategy string
		Limit    int
		Order    []struct{ Field, Direction string }
	}
	explained := readResponse[plan](t, sendJSON(t, client, "POST", path+"/explain", shape+"}"), 200)
	if explained.Strategy != p.Stats.Plan || explained.Limit != 1 || len(explained.Order) != 2 || explained.Order[1].Field != "/_id" {
		t.Fatalf("query plan = %+v", explained)
	}
	page2 := fmt.Sprintf(`%s,"cursor":%q}`, shape, p.NextCursor)
	tampered := fmt.Sprintf(`%s,"cursor":%q}`, shape, "B"+p.NextCursor[1:])
	assertHTTP(t, sendJSON(t, client, "POST", path, tampered), 400, "invalid_argument")
	assertHTTP(t, sendJSON(t, client, "POST", base+"/api/v1/databases/other/collections/items/query", page2), 400, "invalid_argument")
	next := readResponse[indexedQueryFixture](t, sendJSON(t, client, "POST", path, page2), 200)
	if len(next.Documents) != 1 || next.More || next.NextCursor != "" || string(next.Documents[0].Document["_id"]) != `"b"` {
		t.Fatalf("continuation = %+v", next)
	}
	_, _ = readDocument(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"c","score":4}`), 201)
	assertHTTP(t, sendJSON(t, client, "POST", path, page2), 409, "conflict")
}

func TestVersionedIndexLifecycleQueryParityAndFreshIDs(t *testing.T) {
	s, root := openTestServer(t, 0)
	client, base, done := startTestServer(t, s)
	provisionDocuments(t, client, base, "lsm")
	for _, value := range []string{`{"_id":"b","score":9007199254740992}`, `{"_id":"a","score":9007199254740993}`} {
		_, _ = readDocument(t, sendJSON(t, client, "POST", base+documentRoute, value), 201)
	}
	path := base + itemsRoute + "/indexes"
	type index struct {
		ID, Name string
		Unique   bool
		Fields   []struct{ Field, Direction string }
	}
	type list struct{ Indexes []index }
	const definition = `{"name":"scores","unique":true,"fields":[{"field":"/score","direction":"desc"}]}`
	created := sendJSON(t, client, "POST", path, definition)
	location := created.Header.Get("Location")
	first := readResponse[index](t, created, 201)
	if first.ID == "" || first.Name != "scores" || !first.Unique || location != itemsRoute+"/indexes/"+first.ID {
		t.Fatalf("created index = %+v with Location %q", first, location)
	}
	const scan = `{"sort":[{"field":"/score","direction":"desc"}]}`
	const indexed = `{"index":"scores","sort":[{"field":"/score","direction":"desc"}]}`
	query := base + itemsRoute + "/query"
	a := readResponse[indexedQueryFixture](t, sendJSON(t, client, "POST", query, scan), 200)
	b := readResponse[indexedQueryFixture](t, sendJSON(t, client, "POST", query, indexed), 200)
	if b.Stats.Plan != "index_scan" || b.Stats.Index != "scores" || len(a.Documents) != 2 || len(b.Documents) != 2 ||
		string(a.Documents[0].Document["_id"]) != string(b.Documents[0].Document["_id"]) ||
		string(a.Documents[1].Document["_id"]) != string(b.Documents[1].Document["_id"]) {
		t.Fatalf("scan/index mismatch: %+v / %+v", a, b)
	}
	assertHTTP(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"duplicate","score":9007199254740993.0}`), 409, "conflict")
	rebuilt := readResponse[index](t, sendJSON(t, client, "POST", base+location+"/rebuild", ""), 200)
	if rebuilt.ID == first.ID || rebuilt.Name != first.Name {
		t.Fatalf("rebuilt index = %+v", rebuilt)
	}
	assertHTTP(t, sendJSON(t, client, "DELETE", base+location, ""), 409, "conflict")
	check(t, s.Shutdown(context.Background()))
	check(t, <-done)
	reopened, err := Open(Config{DataRoot: root, ListenAddress: "127.0.0.1:0", LocalDevelopment: true})
	check(t, err)
	t.Cleanup(func() { check(t, reopened.Shutdown(context.Background())) })
	client, base, _ = startTestServer(t, reopened)
	assertBytes(t, sendJSON(t, client, "POST", base+documentDB+"/open", ""), 204, nil)
	path = base + itemsRoute + "/indexes"
	listed := readResponse[list](t, sendJSON(t, client, "GET", path, ""), 200)
	if len(listed.Indexes) != 1 || listed.Indexes[0].ID != rebuilt.ID {
		t.Fatalf("recovered index list = %+v", listed)
	}
	assertBytes(t, sendJSON(t, client, "DELETE", path+"/"+rebuilt.ID, ""), 204, nil)
	assertHTTP(t, sendJSON(t, client, "POST", base+itemsRoute+"/query", indexed), 404, "not_found")
	oldCollection := readResponse[apiCollectionFixture](t, sendJSON(t, client, "GET", base+itemsRoute, ""), 200)
	assertBytes(t, sendJSON(t, client, http.MethodDelete, base+itemsRoute, `{"confirm_id":"`+oldCollection.ID+`"}`), 204, nil)
	createItems(t, client, base)
	newIndex := readResponse[index](t, sendJSON(t, client, "POST", path, definition), 201)
	if newIndex.ID == first.ID || newIndex.ID == rebuilt.ID {
		t.Fatal("index ID reused in recreated collection")
	}
	assertHTTP(t, sendJSON(t, client, "DELETE", base+location, ""), 409, "conflict")
}
