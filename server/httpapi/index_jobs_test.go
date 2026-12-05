//go:build linux

package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestAsyncIndexJobsPublishAndReportConflicts(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	const catalog = "/api/v1/databases/store/collections"
	const indexes = catalog + "/items/indexes"
	_ = readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+"/api/v1/databases", `{"name":"store","mode":"memory"}`), 201)
	entry := readResponse[collectionResponse](t, sendJSON(t, client, "POST", base+catalog, `{"name":"items"}`), 201)
	for _, id := range []string{"a", "b"} {
		_ = readResponse[map[string]any](t, sendJSON(t, client, "POST", base+catalog+"/items/documents",
			fmt.Sprintf(`{"_id":%q,"n":1}`, id)), 201)
	}
	submit := func(path, body, collectionID string) *http.Response {
		t.Helper()
		request, err := http.NewRequest("POST", base+path, strings.NewReader(body))
		check(t, err)
		request.Header.Set("Prefer", "respond-async")
		request.Header.Set("FastDB-Collection-ID", collectionID)
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		response, err := client.Do(request)
		check(t, err)
		return response
	}
	const index = `{"name":"n_up","fields":[{"field":"/n","direction":"asc"}]}`
	assertHTTP(t, submit(indexes, index, strings.Repeat("f", 32)), 409, "conflict")
	created := readResponse[maintenanceFixture](t, submit(indexes, index, entry.ID), 202)
	if created.Operation != "create_index" {
		t.Fatalf("queued job = %+v", created)
	}
	result := awaitJob(t, client, base+"/api/v1/jobs/"+created.ID, "succeeded", "")
	rebuilt := readResponse[maintenanceFixture](t, submit(indexes+"/"+result.ResourceID+"/rebuild", "", entry.ID), 202)
	result2 := awaitJob(t, client, base+"/api/v1/jobs/"+rebuilt.ID, "succeeded", "")
	if result.ResourceID == "" || result2.ResourceID == "" || result.ResourceID == result2.ResourceID || rebuilt.Operation != "rebuild_index" {
		t.Fatalf("index job results = %+v and %+v", result, result2)
	}
	unique := readResponse[maintenanceFixture](t, submit(indexes,
		`{"name":"unique_n","unique":true,"fields":[{"field":"/n","direction":"asc"}]}`, entry.ID), 202)
	failed := awaitJob(t, client, base+"/api/v1/jobs/"+unique.ID, "failed", "")
	if failed.ErrorCode != "conflict" || failed.ResourceID != "" {
		t.Fatalf("unique job = %+v", failed)
	}
	list := readResponse[struct{ Indexes []indexResponse }](t, sendJSON(t, client, "GET", base+indexes, ""), 200)
	if len(list.Indexes) != 1 || list.Indexes[0].ID != result2.ResourceID {
		t.Fatalf("published indexes = %+v", list)
	}
}

func TestQueuedIndexBuildRejectsRecreatedCollection(t *testing.T) {
	s, _ := openTestServer(t, 0)
	entered, blocked := make(chan struct{}), make(chan struct{})
	defer closeUnlessClosed(blocked)
	s.maintenanceAction = func(*fastdb.DB, string) error {
		close(entered)
		<-blocked
		return nil
	}
	client, base, _ := startTestServer(t, s)
	const db = "/api/v1/databases/store"
	const collections = db + "/collections"
	const indexPath = collections + "/items/indexes"
	_ = readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+"/api/v1/databases", `{"name":"store","mode":"lsm"}`), 201)
	original := readResponse[collectionResponse](t, sendJSON(t, client, "POST", base+collections, `{"name":"items"}`), 201)
	_ = enqueueTestJob(t, client, base+db+"/flush", "")
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("maintenance worker did not enter the gate")
	}
	request, err := http.NewRequest("POST", base+indexPath, strings.NewReader(`{"name":"old","fields":[{"field":"/n","direction":"asc"}]}`))
	check(t, err)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Prefer", "respond-async")
	response, err := client.Do(request)
	check(t, err)
	job := readResponse[maintenanceFixture](t, response, 202)
	awaitJob(t, client, base+"/api/v1/jobs/"+job.ID, "queued", "")
	assertBytes(t, sendJSON(t, client, "DELETE", base+collections+"/items",
		fmt.Sprintf(`{"confirm_id":%q}`, original.ID)), 204, nil)
	_ = readResponse[collectionResponse](t, sendJSON(t, client, "POST", base+collections, `{"name":"items"}`), 201)
	closeUnlessClosed(blocked)
	failed := awaitJob(t, client, base+"/api/v1/jobs/"+job.ID, "failed", "")
	if failed.ErrorCode != "conflict" {
		t.Fatalf("job against old collection = %+v", failed)
	}
	list := readResponse[struct{ Indexes []indexResponse }](t, sendJSON(t, client, "GET", base+indexPath, ""), 200)
	if len(list.Indexes) != 0 {
		t.Fatalf("unexpected index on replacement = %+v", list)
	}
}
