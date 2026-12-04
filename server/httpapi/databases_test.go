//go:build linux

package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/kv"
)

type apiDatabaseFixture struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Mode  string `json:"mode"`
	State string `json:"state"`
}

func sendJSON(t *testing.T, client *http.Client, method, url, body string) *http.Response {
	t.Helper()
	r, err := http.NewRequest(method, url, strings.NewReader(body))
	check(t, err)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(r)
	check(t, err)
	return response
}

func readResponse[T any](t *testing.T, response *http.Response, want int) T {
	t.Helper()
	defer response.Body.Close()
	if response.StatusCode != want {
		body, err := io.ReadAll(response.Body)
		check(t, err)
		t.Fatalf("HTTP response %d, want %d: %s", response.StatusCode, want, body)
	}
	if response.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("response headers: %v", response.Header)
	}
	var decoded T
	check(t, json.NewDecoder(response.Body).Decode(&decoded))
	return decoded
}

func TestVersionedDatabaseRoutesAndNativeStats(t *testing.T) {
	s, root := openTestServer(t, 0)
	client, base, done := startTestServer(t, s)
	const route = "/api/v1/databases"
	type listing struct {
		Databases []apiDatabaseFixture `json:"databases"`
	}
	empty := readResponse[listing](t, sendJSON(t, client, "GET", base+route, ""), 200)
	if empty.Databases == nil || len(empty.Databases) != 0 {
		t.Fatalf("empty list = %+v", empty)
	}
	var persisted apiDatabaseFixture
	for _, fixture := range []struct{ name, mode string }{
		{"memory", "memory"}, {"persistent", "lsm"}, {"checkpoint", "memory_persistent"},
	} {
		body := fmt.Sprintf(`{"name":%q,"mode":%q}`, fixture.name, fixture.mode)
		response := sendJSON(t, client, "POST", base+route, body)
		if response.StatusCode == 201 && response.Header.Get("Location") != route+"/"+fixture.name {
			t.Fatalf("unexpected Location: %q", response.Header.Get("Location"))
		}
		entry := readResponse[apiDatabaseFixture](t, response, 201)
		if len(entry.ID) != 32 || entry.Name != fixture.name || entry.Mode != fixture.mode || entry.State != "ready" {
			t.Fatalf("created entry = %+v", entry)
		}
		got := readResponse[apiDatabaseFixture](t, sendJSON(t, client, "GET", base+route+"/"+entry.Name, ""), 200)
		if got != entry {
			t.Fatalf("metadata differs: %+v and %+v", entry, got)
		}
		if fixture.mode == "lsm" {
			persisted = entry
		}
	}
	got := readResponse[listing](t, sendJSON(t, client, "GET", base+route, ""), 200)
	var names []string
	for _, entry := range got.Databases {
		names = append(names, entry.Name)
	}
	if !slices.Equal(names, []string{"checkpoint", "memory", "persistent"}) {
		t.Fatalf("database list = %v", names)
	}

	lease, err := s.registry.Acquire(persisted.Name)
	check(t, err)
	defer lease.Release()
	check(t, lease.WithDB(func(db *fastdb.DB) error {
		raw, err := kv.Open(db)
		if err != nil {
			return err
		}
		return raw.Put([]byte{0, 1}, []byte("durable"))
	}))
	lease.Release()
	type stats struct {
		Revision    string `json:"revision"`
		RecordCount string `json:"record_count"`
		MemoryBytes string `json:"memory_bytes"`
	}
	action := func(client *http.Client, base, name, verb string) *http.Response {
		t.Helper()
		return sendJSON(t, client, "POST", base+route+"/"+name+"/"+verb, "")
	}
	noContent := func(resp *http.Response) {
		t.Helper()
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		check(t, err)
		if resp.StatusCode != 204 || len(body) != 0 {
			t.Fatalf("lifecycle returned %d with body %q", resp.StatusCode, body)
		}
	}
	path := route + "/persistent/stats"
	populated := readResponse[stats](t, sendJSON(t, client, "GET", base+path, ""), 200)
	if populated.Revision != "1" || populated.RecordCount != "1" || populated.MemoryBytes == "" {
		t.Fatalf("native stats = %+v", populated)
	}
	unused := readResponse[stats](t, sendJSON(t, client, "GET", base+route+"/memory/stats", ""), 200)
	if unused.Revision != "0" || unused.RecordCount != "0" {
		t.Fatalf("database stats crossed the instance boundary: %+v", unused)
	}
	active, err := s.registry.Acquire("persistent")
	check(t, err)
	defer active.Release()
	assertHTTP(t, action(client, base, "persistent", "close"), 503, "busy")
	active.Release()
	noContent(action(client, base, "persistent", "close"))
	assertHTTP(t, sendJSON(t, client, "GET", base+path, ""), 503, "closed")
	check(t, s.Shutdown(context.Background()))
	check(t, <-done)

	reopen, err := Open(Config{DataRoot: root, ListenAddress: "127.0.0.1:0", LocalDevelopment: true})
	check(t, err)
	t.Cleanup(func() { check(t, reopen.Shutdown(context.Background())) })
	client, base, done = startTestServer(t, reopen)
	again := readResponse[apiDatabaseFixture](t, sendJSON(t, client, "GET", base+route+"/persistent", ""), 200)
	if again != persisted {
		t.Fatalf("reopened registration changed: %+v", again)
	}
	assertHTTP(t, sendJSON(t, client, "GET", base+path, ""), 503, "closed")
	noContent(action(client, base, "persistent", "open"))
	recovered := readResponse[stats](t, sendJSON(t, client, "GET", base+path, ""), 200)
	if recovered.Revision != populated.Revision || recovered.RecordCount != populated.RecordCount {
		t.Fatalf("reopened stats = %+v, previously %+v", recovered, populated)
	}
	check(t, reopen.Shutdown(context.Background()))
	check(t, <-done)
}

func TestVersionedDatabaseRequestValidation(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	const endpoint = "/api/v1/databases"
	for _, tc := range []struct {
		method, path, body string
		code               int
		error              string
	}{
		{"GET", endpoint + "/missing", "", 404, "not_found"},
		{"GET", endpoint + "/missing/stats", "", 404, "not_found"},
		{"GET", endpoint + "/bad%2Fname/stats", "", 400, "invalid_argument"},
		{"GET", endpoint + "?detail=yes", "", 400, "invalid_request"},
		{"GET", endpoint + "/missing/open", "", 405, "method_not_allowed"},
		{"POST", endpoint + "/missing/open", "", 404, "not_found"},
		{"POST", endpoint + "/missing/close", "{}", 400, "invalid_request"},
		{"DELETE", endpoint, "", 405, "method_not_allowed"},
		{"POST", endpoint, `{"name":"safe","mode":"lsm","path":"/outside"}`, 400, "invalid_json"},
		{"POST", endpoint, `{"name":"../unsafe","mode":"lsm"}`, 400, "invalid_argument"},
		{"POST", endpoint, `{"name":"safe","mode":"arbitrary"}`, 400, "invalid_argument"},
	} {
		assertHTTP(t, sendJSON(t, client, tc.method, base+tc.path, tc.body), tc.code, tc.error)
	}

	const request = `{"name":"safe","mode":"memory"}`
	for _, tc := range []struct{ host, origin string }{
		{"untrusted.example", ""}, {"", "https://untrusted.example"},
	} {
		r, err := http.NewRequest(http.MethodPost, base+endpoint, strings.NewReader(request))
		check(t, err)
		r.Header.Set("Content-Type", "application/json")
		if tc.host != "" {
			r.Host = tc.host
		}
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		response, err := client.Do(r)
		check(t, err)
		assertHTTP(t, response, 403, "forbidden")
	}
	entries, err := s.registry.List()
	check(t, err)
	if len(entries) != 0 {
		t.Fatalf("rejected requests changed the registry: %+v", entries)
	}
	_ = readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+endpoint, request), 201)
	assertHTTP(t, sendJSON(t, client, "POST", base+endpoint, request), 409, "conflict")
}
