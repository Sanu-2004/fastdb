//go:build linux

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"testing"
)

func TestDocumentedRouteGrantIsolation(t *testing.T) {
	config, bootstrap := authConfig(t)
	s, err := Open(config)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	client, base, _ := startTestServer(t, s)
	const dbs = "/api/v1/databases"
	const store = dbs + "/store"
	const hidden = dbs + "/hidden"
	const keys = "/api/v1/auth/keys"
	call := func(method, path, body, bearer string) *http.Response {
		return authRequest(t, client, method, base+path, body, bearer)
	}
	readResponse[apiDatabaseFixture](t, call("POST", dbs, `{"name":"store","mode":"lsm"}`, bootstrap), 201)
	private := readResponse[apiDatabaseFixture](t, call("POST", dbs, `{"name":"hidden","mode":"lsm"}`, bootstrap), 201)
	newKey := func(name string) accessKeyFixture {
		return readResponse[accessKeyFixture](t, call("POST", keys, fmt.Sprintf(`{"name":%q}`, name), bootstrap), 201)
	}
	reader, writer, manager, foreign := newKey("reader"), newKey("writer"), newKey("manager"), newKey("foreign")
	grants := fmt.Sprintf(`{"grants":{%q:"read",%q:"write",%q:"admin"}}`, reader.ID, writer.ID, manager.ID)
	readResponse[databaseGrants](t, call("PUT", store+"/permissions", grants, bootstrap), 200)
	readResponse[databaseGrants](t, call("PUT", hidden+"/permissions",
		fmt.Sprintf(`{"grants":{%q:"admin"}}`, foreign.ID), bootstrap), 200)
	job := enqueueTestJob(t, client, base+store+"/flush", manager.Key)
	jobPath := "/api/v1/jobs/" + job.ID
	awaitJob(t, client, base+jobPath, "succeeded", manager.Key)
	backup := readResponse[struct{ ID string }](t, call("POST", store+"/backups", "", manager.Key), 201)
	if backup.ID == "" {
		t.Fatal("backup fixture omitted its ID")
	}
	readResponse[apiCollectionFixture](t, call("POST", store+"/collections", `{"name":"items"}`, manager.Key), 201)
	_, _ = readDocument(t, call("POST", store+"/collections/items/documents", `{"_id":"a","n":1}`, writer.Key), 201)
	readResponse[indexedQueryFixture](t, call("POST", store+"/collections/items/query", `{}`, reader.Key), 200)
	readResponse[struct{ Status string }](t, call("GET", "/health", "", ""), 200)

	// The expected minimum grant is declared independently of route registration.
	policy := []struct {
		operations string
		denied     []accessKeyFixture
	}{
		{`getOpenAPI headOpenAPI listDatabases headDatabases`, nil},
		{`getDatabase headDatabase getDatabaseStats headDatabaseStats getStorage headStorage
		  getStorageFile headStorageFile getRawValue headRawValue scanRaw getCollections headCollections
		  getCollection headCollection getDocument headDocument getSchema headSchema validateDocument
		  checkSchemaCompatibility queryDocuments explainDocumentQuery getIndexes headIndexes`, []accessKeyFixture{foreign}},
		{`putRawValue deleteRawValue commitRawBatch compareAndSwapRaw insertDocument replaceDocument
		  patchDocument deleteDocument commitDocumentBatch`, []accessKeyFixture{reader, foreign}},
		{`patchDatabase openDatabase closeDatabase flushDatabase compactDatabase listBackups headBackups
		  createBackup getCheckpoints headCheckpoints publishCheckpoint exportRaw importRaw createCollection
		  dropCollection publishSchema createIndex dropIndex rebuildIndex getMaintenanceJob headMaintenanceJob
		  cancelMaintenanceJob`, []accessKeyFixture{reader, writer, foreign}},
		{`createDatabase deleteDatabase getDatabasePermissions headDatabasePermissions replaceDatabasePermissions
		  getAPIKeys headAPIKeys issueAPIKey revokeAPIKey getSystemInfo headSystemInfo restoreBackup
		  getMetrics headMetrics`, []accessKeyFixture{reader, writer, manager, foreign}},
	}
	minimum := make(map[string][]accessKeyFixture)
	for _, group := range policy {
		for _, id := range strings.Fields(group.operations) {
			if _, exists := minimum[id]; exists {
				t.Fatalf("duplicate policy entry for %s", id)
			}
			minimum[id] = group.denied
		}
	}
	var contract struct {
		Paths map[string]map[string]json.RawMessage
	}
	check(t, json.Unmarshal(openapiDocument, &contract))
	parameters := strings.NewReplacer("{db}", "store", "{key}", "YQ", "{collection}", "items",
		"{id}", "YQ", "{index}", "example", "{file}", "1", "{job}", job.ID, "{backup}", backup.ID, "{keyID}", reader.ID)
	deny := func(t *testing.T, method, path, bearer string, code int, errorCode string) {
		t.Helper()
		response := call(method, path, "", bearer)
		if code == 401 && response.Header.Get("WWW-Authenticate") == "" {
			t.Error("missing bearer challenge")
		}
		if method == http.MethodHead {
			if response.Header.Get("Cache-Control") != "no-store" {
				t.Error("denied HEAD omitted no-store")
			}
			assertBytes(t, response, code, nil)
		} else {
			assertHTTP(t, response, code, errorCode)
		}
	}
	var paths []string
	for path := range contract.Paths {
		if strings.HasPrefix(path, "/api/v1/") || path == "/metrics" {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		for _, method := range []string{"get", "head", "post", "put", "patch", "delete"} {
			raw, ok := contract.Paths[path][method]
			if !ok {
				continue
			}
			var operation struct {
				ID string `json:"operationId"`
			}
			check(t, json.Unmarshal(raw, &operation))
			denied, ok := minimum[operation.ID]
			if !ok {
				t.Fatalf("missing policy for %s %s (%s)", method, path, operation.ID)
			}
			delete(minimum, operation.ID)
			t.Run(operation.ID, func(t *testing.T) {
				method, target := strings.ToUpper(method), parameters.Replace(path)
				deny(t, method, target, "", 401, "unauthorized")
				for _, actor := range denied {
					t.Run(actor.Name, func(t *testing.T) {
						deny(t, method, target, actor.Key, 403, "forbidden")
					})
				}
			})
		}
	}
	if len(minimum) != 0 {
		t.Fatalf("%d grant expectations lack a documented operation", len(minimum))
	}
	put, err := http.NewRequest("PUT", base+hidden+"/kv/YQ", strings.NewReader("private"))
	check(t, err)
	put.Header.Set("Authorization", "Bearer "+foreign.Key)
	put.Header.Set("Content-Type", "application/octet-stream")
	stored, err := client.Do(put)
	check(t, err)
	assertBytes(t, stored, 204, nil)
	request, err := http.NewRequest("GET", base+store+"/kv/YQ", nil)
	check(t, err)
	request.Header.Set("Authorization", "Bearer "+reader.Key)
	request.Header.Set("FastDB-Database-ID", private.ID)
	response, err := client.Do(request)
	check(t, err)
	assertHTTP(t, response, 409, "conflict")
	assertBytes(t, call("GET", hidden+"/kv/YQ", "", foreign.Key), 200, []byte("private"))
}

func TestChunkedBodyLimitPreservesValueAndRedactsRejection(t *testing.T) {
	config, bearer := authConfig(t)
	var logs bytes.Buffer
	config.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	config.MaxRequestBytes = 256
	s, err := Open(config)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	client, base, done := startTestServer(t, s)
	const name = "private-chunked-db"
	readResponse[apiDatabaseFixture](t, authRequest(t, client, "POST", base+"/api/v1/databases",
		`{"name":"`+name+`","mode":"memory"}`, bearer), 201)
	const encodedKey = "c2Vuc2l0aXZlLWtleQ"
	path := base + "/api/v1/databases/" + name + "/kv/" + encodedKey
	call := func(body []byte) *http.Response {
		t.Helper()
		req, err := http.NewRequest("PUT", path, io.NopCloser(bytes.NewReader(body)))
		check(t, err)
		req.ContentLength = -1
		req.TransferEncoding = []string{"chunked"}
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("Authorization", "Bearer "+bearer)
		response, err := client.Do(req)
		check(t, err)
		return response
	}
	value := bytes.Repeat([]byte{'v'}, 256)
	first := call(value)
	tag := first.Header.Get("ETag")
	assertBytes(t, first, 204, nil)
	const marker = "private-oversize-content"
	assertHTTP(t, call(append([]byte(marker), make([]byte, 257-len(marker))...)), 413, "body_too_large")
	got := authRequest(t, client, "GET", path, "", bearer)
	if tag == "" || got.Header.Get("ETag") != tag {
		t.Error("rejected request changed the stored revision")
	}
	assertBytes(t, got, 200, value)
	check(t, s.Shutdown(context.Background()))
	check(t, <-done)
	for _, value := range []string{marker, bearer, name, encodedKey} {
		if strings.Contains(logs.String(), value) {
			t.Fatal("request log exposed private input")
		}
	}
	if !strings.Contains(logs.String(), `"route":"/api/v1/databases/{db}/kv/{key}","method":"PUT","status":413`) {
		t.Fatal("request log omitted the bounded-route rejection")
	}
}
