//go:build linux

package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

type apiCollectionFixture struct {
	ID, Name, Revision string
}

func TestVersionedCollectionLifecycleAndRestart(t *testing.T) {
	s, root := openTestServer(t, 0)
	client, base, done := startTestServer(t, s)
	const databases = "/api/v1/databases"
	readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+databases, `{"name":"store","mode":"lsm"}`), 201)
	path := base + databases + "/store/collections"
	response := sendJSON(t, client, "POST", path, `{"name":"orders"}`)
	first := readResponse[apiCollectionFixture](t, response, 201)
	if response.Header.Get("Location") != databases+"/store/collections/orders" {
		t.Fatalf("create location = %q", response.Header.Get("Location"))
	}
	if first.Name != "orders" || len(first.ID) != 32 || first.Revision != "2" {
		t.Fatalf("first collection = %+v", first)
	}
	assertHTTP(t, sendJSON(t, client, "POST", path, `{"name":"orders"}`), 409, "conflict")
	assertHTTP(t, sendJSON(t, client, "DELETE", path+"/orders", `{}`), 400, "invalid_argument")
	assertHTTP(t, sendJSON(t, client, "DELETE", path+"/orders", `{"confirm_id":"`+strings.Repeat("f", 64)+`"}`), 400, "invalid_argument")
	assertHTTP(t, sendJSON(t, client, "DELETE", path+"/orders", `{"confirm_id":"`+strings.Repeat("f", 32)+`"}`), 409, "conflict")

	confirm := `{"confirm_id":"` + first.ID + `"}`
	assertBytes(t, sendJSON(t, client, "DELETE", path+"/orders", confirm), 204, nil)
	assertHTTP(t, sendJSON(t, client, "GET", path+"/orders", ""), 404, "not_found")
	next := readResponse[apiCollectionFixture](t, sendJSON(t, client, "POST", path, `{"name":"orders"}`), 201)
	if next.ID == first.ID {
		t.Fatal("collection ID reused")
	}
	assertHTTP(t, sendJSON(t, client, "DELETE", path+"/orders", confirm), 409, "conflict")
	assertBytes(t, sendJSON(t, client, "POST", base+databases+"/store/close", ""), 204, nil)
	assertHTTP(t, sendJSON(t, client, "GET", path+"/orders", ""), 503, "closed")
	check(t, s.Shutdown(context.Background()))
	check(t, <-done)

	reopened, err := Open(Config{DataRoot: root, ListenAddress: "127.0.0.1:0", LocalDevelopment: true})
	check(t, err)
	t.Cleanup(func() { check(t, reopened.Shutdown(context.Background())) })
	client, base, _ = startTestServer(t, reopened)
	assertBytes(t, sendJSON(t, client, "POST", base+databases+"/store/open", ""), 204, nil)
	got := readResponse[apiCollectionFixture](t, sendJSON(t, client, "GET", base+databases+"/store/collections/orders", ""), 200)
	if got != next {
		t.Fatalf("collection after restart = %+v, want %+v", got, next)
	}
}

func TestVersionedCollectionPaginationAndIsolation(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	base += "/api/v1/databases"
	for _, name := range []string{"first", "second"} {
		readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base,
			`{"name":"`+name+`","mode":"memory"}`), 201)
	}
	type page struct {
		Collections []apiCollectionFixture
		More        bool
		NextAfter   string `json:"next_after"`
	}
	left, right := base+"/first/collections", base+"/second/collections"
	for _, name := range []string{"zulu", "alpha", "beta"} {
		readResponse[apiCollectionFixture](t, sendJSON(t, client, "POST", left, `{"name":"`+name+`"}`), 201)
	}
	empty := readResponse[page](t, sendJSON(t, client, "GET", right, ""), 200)
	if empty.Collections == nil || len(empty.Collections) != 0 || empty.More || empty.NextAfter != "" {
		t.Fatalf("created collections escaped their database: %+v", empty)
	}
	readResponse[apiCollectionFixture](t, sendJSON(t, client, "POST", right, `{"name":"alpha"}`), 201)
	p := readResponse[page](t, sendJSON(t, client, "GET", left+"?limit=2", ""), 200)
	if len(p.Collections) != 2 || p.Collections[0].Name != "alpha" ||
		p.Collections[1].Name != "beta" || !p.More || p.NextAfter != "beta" {
		t.Fatalf("first collection page = %+v", p)
	}
	p = readResponse[page](t, sendJSON(t, client, "GET", left+"?after="+p.NextAfter, ""), 200)
	if len(p.Collections) != 1 || p.Collections[0].Name != "zulu" || p.More || p.NextAfter != "" {
		t.Fatalf("last collection page = %+v", p)
	}
	assertHTTP(t, sendJSON(t, client, "GET", right+"/zulu", ""), 404, "not_found")
	assertBytes(t, sendJSON(t, client, "HEAD", right+"/alpha", ""), 200, nil)
	for _, path := range []string{
		left + "?limit=1&limit=2", left + "?limit=0", left + "?after=UPPER", left + "?unsupported=x",
		right + "/UPPER", right + "/%61lpha",
	} {
		assertHTTP(t, sendJSON(t, client, "GET", path, ""), 400, "invalid_argument")
	}
	assertHTTP(t, sendJSON(t, client, "POST", right, `{"name":"bad/name"}`), 400, "invalid_argument")
	assertHTTP(t, sendJSON(t, client, http.MethodPatch, right+"/alpha", ""), 405, "method_not_allowed")
}
