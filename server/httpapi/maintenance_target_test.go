//go:build linux

package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

func TestAsyncMaintenanceGuardsSelectedRegistration(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	const registrations = "/api/v1/databases"
	endpoint := base + registrations + "/store"
	entry := readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+registrations,
		`{"name":"store","mode":"lsm"}`), 201)
	submit := func(id string) *http.Response {
		t.Helper()
		request, err := http.NewRequest("POST", endpoint+"/flush", nil)
		check(t, err)
		request.Header.Set("Prefer", "respond-async")
		request.Header.Set("FastDB-Database-ID", id)
		response, err := client.Do(request)
		check(t, err)
		return response
	}
	assertHTTP(t, submit(strings.Repeat("f", 32)), 409, "conflict")
	assertHTTP(t, submit("malformed"), 400, "invalid_argument")
	job := readResponse[maintenanceFixture](t, submit(entry.ID), 202)
	awaitJob(t, client, base+"/api/v1/jobs/"+job.ID, "succeeded", "")
}
