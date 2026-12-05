//go:build linux

package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestPermissionEditsGuardSelectedRegistrationAndReviewedGrants(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	const endpoint = "/api/v1/databases"
	entry := readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+endpoint,
		`{"name":"store","mode":"memory"}`), 201)
	key := readResponse[struct{ ID string }](t, sendJSON(t, client, "POST", base+"/api/v1/auth/keys",
		`{"name":"service"}`), 201)
	path := base + endpoint + "/store/permissions"
	change := func(target, expect, role string) *http.Response {
		t.Helper()
		body := fmt.Sprintf(`{"grants":{%q:%q},"expected_grants":%s}`, key.ID, role, expect)
		req, err := http.NewRequest("PUT", path, strings.NewReader(body))
		check(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("FastDB-Database-ID", target)
		response, err := client.Do(req)
		check(t, err)
		return response
	}
	assertHTTP(t, change(strings.Repeat("f", 32), "{}", "read"), 409, "conflict")
	readResponse[databaseGrants](t, change(entry.ID, "{}", "read"), 200)
	assertHTTP(t, change(entry.ID, "{}", "admin"), 409, "conflict")
	grants := readResponse[databaseGrants](t, sendJSON(t, client, "GET", path, ""), 200)
	if grants.Grants[key.ID] != "read" {
		t.Fatalf("stale edit affected stored grants: %+v", grants.Grants)
	}
	readResponse[databaseGrants](t, change(entry.ID, fmt.Sprintf(`{%q:"read"}`, key.ID), "write"), 200)
}
