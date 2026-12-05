//go:build linux

package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRawRevisionGuardRejectsOldIncarnations(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, origin, _ := startTestServer(t, s)
	const path = "/api/v1/databases/volatile"
	entry := readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", origin+"/api/v1/databases", `{"name":"volatile","mode":"memory"}`), 201)
	batch := func(incarnation, revision, mutation string) *http.Response {
		t.Helper()
		body := fmt.Sprintf(`{"operations":[{"op":"expect","key":"YQ","revision":%q},%s]}`, revision, mutation)
		request, err := http.NewRequest("POST", origin+path+"/kv/batch", strings.NewReader(body))
		check(t, err)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("FastDB-Database-ID", entry.ID)
		if incarnation != "" {
			request.Header.Set("FastDB-Database-Incarnation", incarnation)
		}
		response, err := client.Do(request)
		check(t, err)
		return response
	}
	type accepted struct{ Revision string }
	const put = `{"op":"put","key":"YQ","value":"AP8","ttl_ms":"60000"}`
	first := readResponse[accepted](t, batch("", "0", put), 200)
	read := func(method string, want []byte) (*http.Response, string, uint64) {
		t.Helper()
		response := octets(t, client, method, origin+path+"/kv/YQ", nil)
		incarnation := response.Header.Get("FastDB-Database-Incarnation")
		expiry, err := parseDecimal(response.Header.Get("FastDB-Expires-At-Ms"))
		assertBytes(t, response, 200, want)
		check(t, err)
		if len(incarnation) != 32 {
			t.Fatalf("incarnation = %q", incarnation)
		}
		return response, incarnation, expiry
	}
	got, old, expiry := read("GET", []byte{0, 255})
	if got.Header.Get("ETag") != fmt.Sprintf("%q", first.Revision) || expiry <= uint64(time.Now().UnixMilli()) {
		t.Fatalf("first metadata = %v", got.Header)
	}
	_, headID, headExpiry := read("HEAD", nil)
	if headID != old || headExpiry != expiry {
		t.Fatalf("HEAD metadata = %q/%d, want %q/%d", headID, headExpiry, old, expiry)
	}

	assertBytes(t, sendJSON(t, client, "POST", origin+path+"/close", ""), 204, nil)
	assertBytes(t, sendJSON(t, client, "POST", origin+path+"/open", ""), 204, nil)
	second := readResponse[accepted](t, batch("", "0", `{"op":"put","key":"YQ","value":"Yg"}`), 200)
	_, current, noExpiry := read("GET", []byte("b"))
	if first.Revision != second.Revision || current == old || noExpiry != 0 {
		t.Fatalf("reopened revision/identity: %q vs %q, IDs %q vs %q, expiry %d", first.Revision, second.Revision, old, current, noExpiry)
	}
	const deletion = `{"op":"delete","key":"YQ"}`
	assertHTTP(t, batch(old, first.Revision, deletion), 409, "conflict")
	read("GET", []byte("b"))
	_ = readResponse[accepted](t, batch(current, second.Revision, deletion), 200)
	assertHTTP(t, octets(t, client, "GET", origin+path+"/kv/YQ", nil), 404, "not_found")
}
