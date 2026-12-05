//go:build linux

package httpapi

import (
	"fmt"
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
