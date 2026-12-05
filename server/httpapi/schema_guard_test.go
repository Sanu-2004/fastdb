//go:build linux

package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestSchemaPublicationChecksReviewedSnapshotAndCollection(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	const db = "/api/v1/databases/store"
	const collection = db + "/collections/items"
	const path = collection + "/schema"
	_ = readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+"/api/v1/databases", `{"name":"store","mode":"memory"}`), 201)
	create := func() string {
		t.Helper()
		return readResponse[struct{ ID string }](t, sendJSON(t, client, "POST", base+db+"/collections", `{"name":"items"}`), 201).ID
	}
	id := create()
	const proposal = `{"mode":"strict","schema":{"required":["n"]}}`
	review := func() string {
		t.Helper()
		return readResponse[struct {
			Revision string `json:"snapshot_revision"`
		}](t, sendJSON(t, client, "POST", base+path+"/compatibility", proposal), 200).Revision
	}
	put := func(id, revision string) string {
		return fmt.Sprintf(`{"expected_collection_id":%q,"expected_snapshot_revision":%q,"expected_version":"0","allow_incompatible":true,%s`,
			id, revision, proposal[1:])
	}
	version := func() string {
		t.Helper()
		return readResponse[struct{ Version string }](t, sendJSON(t, client, "GET", base+path, ""), 200).Version
	}
	checked := review()
	_ = readResponse[map[string]any](t, sendJSON(t, client, "POST", base+collection+"/documents", `{"_id":"later"}`), 201)
	assertHTTP(t, sendJSON(t, client, "PUT", base+path, put(id, checked)), 409, "conflict")
	if got := version(); got != "0" {
		t.Fatalf("stale review published version %s", got)
	}

	assertBytes(t, sendJSON(t, client, "DELETE", base+collection, fmt.Sprintf(`{"confirm_id":%q}`, id)), 204, nil)
	recreated := create()
	if id == recreated {
		t.Fatal("collection ID was reused")
	}
	checked = review()
	assertHTTP(t, sendJSON(t, client, "PUT", base+path, put(id, checked)), 409, "conflict")
	if got := version(); got != "0" {
		t.Fatalf("old selection published version %s onto a new collection", got)
	}
	_ = readResponse[map[string]any](t, sendJSON(t, client, "PUT", base+path, put(recreated, checked)), 200)
	if got := version(); got != "1" {
		t.Fatalf("guarded publication version = %s", got)
	}
}

func TestSchemaPublicationRejectsReopenedVolatileIncarnation(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	const db = "/api/v1/databases/store"
	const catalog = db + "/collections"
	const path = catalog + "/items/schema"
	_ = readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+"/api/v1/databases", `{"name":"store","mode":"memory"}`), 201)
	load := func() (id, incarnation, revision string) {
		t.Helper()
		entry := readResponse[collectionResponse](t, sendJSON(t, client, "POST", base+catalog, `{"name":"items"}`), 201)
		response := sendJSON(t, client, "GET", base+path, "")
		_ = readResponse[map[string]any](t, response, 200)
		report := readResponse[compatibilityResponse](t, sendJSON(t, client, "POST", base+path+"/compatibility",
			`{"mode":"strict","schema":true}`), 200)
		return entry.ID, response.Header.Get("FastDB-Database-Incarnation"), report.SnapshotRevision
	}
	oldID, oldIncarnation, oldRevision := load()
	assertBytes(t, sendJSON(t, client, "POST", base+db+"/close", ""), 204, nil)
	assertBytes(t, sendJSON(t, client, "POST", base+db+"/open", ""), 204, nil)
	newID, newIncarnation, newRevision := load()
	if newID != oldID || newRevision != oldRevision || oldIncarnation == "" || newIncarnation == "" || oldIncarnation == newIncarnation {
		t.Fatalf("expected reused catalog ID and revision but distinct native incarnations: %q %q, %q %q, %q %q",
			oldID, newID, oldRevision, newRevision, oldIncarnation, newIncarnation)
	}
	request, err := http.NewRequest("PUT", base+path, strings.NewReader(fmt.Sprintf(
		`{"mode":"strict","schema":true,"expected_version":"0","expected_collection_id":%q,"expected_snapshot_revision":%q}`, oldID, oldRevision)))
	check(t, err)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("FastDB-Database-Incarnation", oldIncarnation)
	response, err := client.Do(request)
	check(t, err)
	assertHTTP(t, response, 409, "conflict")
}
