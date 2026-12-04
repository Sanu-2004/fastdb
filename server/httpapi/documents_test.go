//go:build linux

package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/documents"
)

const documentDB = "/api/v1/databases/store"
const documentRoute = documentDB + "/collections/items/documents"

type apiViolationFixture struct {
	InstancePath string `json:"instance_path"`
	KeywordPath  string `json:"keyword_path"`
}

type apiDocumentFixture struct {
	Document map[string]json.RawMessage
	Revision string
	Warnings []apiViolationFixture
}

func provisionDocuments(t *testing.T, client *http.Client, base, mode string) apiDatabaseFixture {
	t.Helper()
	db := readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+"/api/v1/databases",
		fmt.Sprintf(`{"name":"store","mode":%q}`, mode)), 201)
	createItems(t, client, base)
	return db
}

func createItems(t *testing.T, client *http.Client, base string) {
	t.Helper()
	readResponse[apiCollectionFixture](t, sendJSON(t, client, "POST", base+documentDB+"/collections", `{"name":"items"}`), 201)
}

func documentPath(id string) string {
	return documentRoute + "/" + base64.RawURLEncoding.EncodeToString([]byte(id))
}

func documentRequest(t *testing.T, client *http.Client, method, path, body, media string, matches ...string) *http.Response {
	t.Helper()
	r, err := http.NewRequest(method, path, strings.NewReader(body))
	check(t, err)
	if media != "" {
		r.Header.Set("Content-Type", media)
	}
	for _, match := range matches {
		r.Header.Add("If-Match", match)
	}
	response, err := client.Do(r)
	check(t, err)
	return response
}

func readDocument(t *testing.T, response *http.Response, status int) (apiDocumentFixture, string) {
	t.Helper()
	tag := response.Header.Get("ETag")
	body := readResponse[apiDocumentFixture](t, response, status)
	if body.Revision == "" || len(tag) < 3 || tag[0] != '"' || tag[len(tag)-1] != '"' {
		t.Fatalf("document revision = %q and ETag = %q", body.Revision, tag)
	}
	return body, tag
}

func TestVersionedDocumentInsertAndGet(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	provisionDocuments(t, client, base, "memory")
	id := "rack/棚 %\x00"
	idJSON, err := json.Marshal(id)
	check(t, err)
	path := documentPath(id)
	const number = "900719925474099312345"
	body := `{"_id":` + string(idJSON) + `,"number":` + number + `,"array":[{"a":true},null]}`
	created := sendJSON(t, client, "POST", base+documentRoute, body)
	location := created.Header.Get("Location")
	record, tag := readDocument(t, created, 201)
	if location != path || string(record.Document["number"]) != number ||
		string(record.Document["_id"]) != string(idJSON) || string(record.Document["array"]) != `[{"a":true},null]` {
		t.Fatalf("insert location %q and body %+v", location, record)
	}
	got, gotTag := readDocument(t, sendJSON(t, client, "GET", base+location, ""), 200)
	if gotTag != tag || got.Revision != record.Revision || string(got.Document["number"]) != number {
		t.Fatalf("GET revision %q and body %+v", gotTag, got)
	}
	head := sendJSON(t, client, "HEAD", base+location, "")
	if head.Header.Get("ETag") != tag || head.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("HEAD headers = %v", head.Header)
	}
	assertBytes(t, head, 200, nil)
	assertHTTP(t, sendJSON(t, client, "POST", base+documentRoute, body), 409, "conflict")
	assertHTTP(t, sendJSON(t, client, "GET", base+documentPath("missing"), ""), 404, "not_found")
	generatedResponse := sendJSON(t, client, "POST", base+documentRoute, `{"title":"generated"}`)
	location = generatedResponse.Header.Get("Location")
	generated, _ := readDocument(t, generatedResponse, 201)
	var generatedID string
	check(t, json.Unmarshal(generated.Document["_id"], &generatedID))
	if len(generatedID) != 32 || location != documentPath(generatedID) {
		t.Fatalf("generated ID %q with location %q", generatedID, location)
	}
	_, _ = readDocument(t, sendJSON(t, client, "GET", base+location, ""), 200)
	const media = "application/json"
	assertHTTP(t, documentRequest(t, client, "POST", base+documentRoute, `{}`, "text/plain"), 415, "unsupported_media_type")
	for _, input := range []string{
		`[]`, `{"_rev":"3"}`, `{"object":{"n":1,"n":2}}`, `{"_id":"\uD800"}`,
		`{"_id":"` + strings.Repeat("x", 257) + `"}`, `{"n":1e10001}`,
	} {
		assertHTTP(t, documentRequest(t, client, "POST", base+documentRoute, input, media), 400, "invalid_argument")
	}
	deep := `{"n":` + strings.Repeat("[", 65) + "0" + strings.Repeat("]", 65) + "}"
	assertHTTP(t, documentRequest(t, client, "POST", base+documentRoute, deep, media), 413, "limit_exceeded")
	assertHTTP(t, documentRequest(t, client, "POST", base+documentRoute, `{"v":"`+strings.Repeat("x", 2<<20)+`"}`, media), 413, "body_too_large")
	for _, invalid := range []string{"/YQ=", "/YR", "/_w", "/%59Q", "/" + strings.Repeat("YQ", 172)} {
		assertHTTP(t, sendJSON(t, client, "GET", base+documentRoute+invalid, ""), 400, "invalid_argument")
	}
}

func TestVersionedDocumentIfMatchAndWALReopen(t *testing.T) {
	for _, mode := range []string{"lsm", "memory_persistent"} {
		t.Run(mode, func(t *testing.T) {
			s, root := openTestServer(t, 0)
			client, base, done := startTestServer(t, s)
			provisionDocuments(t, client, base, mode)
			path := documentPath("order")
			original, first := readDocument(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"order","old":true}`), 201)
			_, retired := readDocument(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"removed"}`), 201)
			put := func(tag, body string) *http.Response {
				return documentRequest(t, client, "PUT", base+path, body, "application/json", tag)
			}
			assertHTTP(t, sendJSON(t, client, "PUT", base+path, `{}`), 428, "precondition_required")
			assertHTTP(t, sendJSON(t, client, "DELETE", base+path, ""), 428, "precondition_required")
			for _, bad := range []string{"*", "W/" + first, first + "," + first, "0", `"0"`, ""} {
				assertHTTP(t, put(bad, `{}`), 400, "invalid_argument")
			}
			assertHTTP(t, documentRequest(t, client, "PUT", base+path, `{}`, "application/json", first, first), 400, "invalid_argument")
			assertHTTP(t, put(first, `{"_id":"different"}`), 400, "invalid_argument")
			updated, current := readDocument(t, put(first, `{"n":18446744073709551616}`), 200)
			if current == first || updated.Revision == original.Revision || updated.Document["old"] != nil ||
				string(updated.Document["_id"]) != `"order"` || string(updated.Document["n"]) != "18446744073709551616" {
				t.Fatalf("replacement = %+v and ETag %q", updated, current)
			}
			assertHTTP(t, put(first, `{"n":0}`), 412, "precondition_failed")
			assertHTTP(t, documentRequest(t, client, "DELETE", base+path, "", "", first), 412, "precondition_failed")
			assertBytes(t, documentRequest(t, client, "DELETE", base+documentPath("removed"), "", "", retired), 204, nil)
			assertOnlyDocumentWAL(t, client, base)
			check(t, s.Shutdown(context.Background()))
			check(t, <-done)

			reopened, err := Open(Config{DataRoot: root, ListenAddress: "127.0.0.1:0", LocalDevelopment: true})
			check(t, err)
			t.Cleanup(func() { check(t, reopened.Shutdown(context.Background())) })
			client, base, _ = startTestServer(t, reopened)
			assertBytes(t, sendJSON(t, client, "POST", base+documentDB+"/open", ""), 204, nil)
			assertOnlyDocumentWAL(t, client, base)
			got, gotTag := readDocument(t, sendJSON(t, client, "GET", base+path, ""), 200)
			if gotTag != current || got.Revision != updated.Revision || string(got.Document["n"]) != string(updated.Document["n"]) {
				t.Fatalf("recovered document = %+v and ETag %q", got, gotTag)
			}
			assertHTTP(t, sendJSON(t, client, "GET", base+documentPath("removed"), ""), 404, "not_found")
			assertHTTP(t, put(first, `{"n":0}`), 412, "precondition_failed")
			assertBytes(t, documentRequest(t, client, "DELETE", base+path, "", "", current), 204, nil)
			assertHTTP(t, put(current, `{"n":0}`), 412, "precondition_failed")
			_, recreated := readDocument(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"order","n":1}`), 201)
			if recreated == current {
				t.Fatal("recreated document reused its validator")
			}
			assertHTTP(t, documentRequest(t, client, "DELETE", base+path, "", "", current), 412, "precondition_failed")
		})
	}
}

func assertOnlyDocumentWAL(t *testing.T, client *http.Client, base string) {
	t.Helper()
	type storage struct {
		Files []struct{ Kind string }
	}
	catalog := readResponse[storage](t, sendJSON(t, client, "GET", base+documentDB+"/storage", ""), 200)
	if len(catalog.Files) != 1 || catalog.Files[0].Kind != "wal" {
		t.Fatalf("WAL-only recovery fixture has files %+v", catalog.Files)
	}
}

func TestVersionedDocumentETagIncarnation(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	entry := provisionDocuments(t, client, base, "memory")
	insert := func() (apiDocumentFixture, string) {
		return readDocument(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"same"}`), 201)
	}
	first, tag := insert()
	assertBytes(t, sendJSON(t, client, "POST", base+documentDB+"/close", ""), 204, nil)
	assertBytes(t, sendJSON(t, client, "POST", base+documentDB+"/open", ""), 204, nil)
	createItems(t, client, base)
	reopened, reopenedTag := insert()
	if first.Revision != reopened.Revision || reopenedTag == tag {
		t.Fatalf("volatile revisions %q/%q and tags %q/%q", first.Revision, reopened.Revision, tag, reopenedTag)
	}
	path := base + documentPath("same")
	assertHTTP(t, documentRequest(t, client, "DELETE", path, "", "", tag), 412, "precondition_failed")
	assertBytes(t, sendJSON(t, client, "DELETE", base+documentDB, `{"confirm_id":"`+entry.ID+`"}`), 204, nil)
	provisionDocuments(t, client, base, "memory")
	recreated, recreatedTag := insert()
	if first.Revision != recreated.Revision || recreatedTag == reopenedTag || recreatedTag == tag {
		t.Fatalf("recreated revision %q and tag %q", recreated.Revision, recreatedTag)
	}
	assertHTTP(t, documentRequest(t, client, "DELETE", path, "", "", reopenedTag), 412, "precondition_failed")
}

func TestVersionedDocumentValidationAndUniqueConflict(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	provisionDocuments(t, client, base, "memory")
	lease, err := s.registry.Acquire("store")
	check(t, err)
	defer lease.Release()
	const schema = `{"type":"object","required":["email"],"properties":{"email":{"type":"string"}}}`
	policy := func(mode documents.SchemaMode, version uint64) {
		check(t, lease.WithDB(func(db *fastdb.DB) error {
			store, err := documents.Open(db)
			if err != nil {
				return err
			}
			_, _, err = store.SetSchema("items", version, documents.SchemaSpec{Mode: mode, JSON: json.RawMessage(schema)},
				documents.SchemaChangeOptions{})
			return err
		}))
	}
	policy(documents.Strict, 0)
	rejected := sendJSON(t, client, "POST", base+documentRoute, `{"_id":"bad","email":42}`)
	type schemaError struct {
		Error struct {
			Code       string
			Violations []apiViolationFixture
		}
	}
	violation := readResponse[schemaError](t, rejected, 422)
	if violation.Error.Code != "schema_violation" || len(violation.Error.Violations) != 1 ||
		violation.Error.Violations[0].InstancePath != "/email" ||
		violation.Error.Violations[0].KeywordPath == "" {
		t.Fatalf("strict violation = %+v", violation)
	}
	assertHTTP(t, sendJSON(t, client, "GET", base+documentPath("bad"), ""), 404, "not_found")
	_, strictTag := readDocument(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"valid","email":"valid"}`), 201)
	strictPath := base + documentPath("valid")
	assertHTTP(t, documentRequest(t, client, "PUT", strictPath, `{"email":42}`, "application/json", strictTag), 422, "schema_violation")
	strictDoc, afterStrictTag := readDocument(t, sendJSON(t, client, "GET", strictPath, ""), 200)
	if afterStrictTag != strictTag || string(strictDoc.Document["email"]) != `"valid"` {
		t.Fatalf("strict validation edited the document: %+v and %q", strictDoc, afterStrictTag)
	}
	policy(documents.Warn, 1)
	warned, tag := readDocument(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"warned"}`), 201)
	if len(warned.Warnings) != 1 || warned.Warnings[0].KeywordPath == "" {
		t.Fatalf("warnings = %+v", warned.Warnings)
	}
	assertBytes(t, documentRequest(t, client, "DELETE", base+documentPath("warned"), "", "", tag), 204, nil)

	check(t, lease.WithDB(func(db *fastdb.DB) error {
		store, err := documents.Open(db)
		if err != nil {
			return err
		}
		_, err = store.CreateIndex(context.Background(), "items", documents.IndexSpec{
			Name: "email", Unique: true, Fields: []documents.QueryOrder{{Field: "/email", Direction: "asc"}},
		})
		return err
	}))
	_, _ = readDocument(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"first","email":"a"}`), 201)
	_, tag = readDocument(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"second","email":"b"}`), 201)
	path := base + documentPath("second")
	assertHTTP(t, documentRequest(t, client, "PUT", path, `{"email":"a"}`, "application/json", tag), 409, "conflict")
	got, gotTag := readDocument(t, sendJSON(t, client, "GET", path, ""), 200)
	if gotTag != tag || string(got.Document["email"]) != `"b"` {
		t.Fatalf("unique conflict edited the document: %+v and %q", got, gotTag)
	}
}

func TestVersionedDocumentCompetingReplacements(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	provisionDocuments(t, client, base, "memory")
	_, tag := readDocument(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"same"}`), 201)
	type outcome struct {
		response *http.Response
		err      error
	}
	results := make(chan outcome, 2)
	start := make(chan struct{})
	for _, body := range []string{`{"writer":1}`, `{"writer":2}`} {
		r, err := http.NewRequest("PUT", base+documentPath("same"), strings.NewReader(body))
		check(t, err)
		r.Header.Set("If-Match", tag)
		r.Header.Set("Content-Type", "application/json")
		go func() {
			<-start
			response, err := client.Do(r)
			results <- outcome{response, err}
		}()
	}
	close(start)
	var successes, stale int
	for range 2 {
		result := <-results
		check(t, result.err)
		if result.response.StatusCode == http.StatusPreconditionFailed {
			assertHTTP(t, result.response, 412, "precondition_failed")
			stale++
		} else {
			_, _ = readDocument(t, result.response, 200)
			successes++
		}
	}
	if successes != 1 || stale != 1 {
		t.Fatalf("successful replacements %d, stale replacements %d", successes, stale)
	}
}
