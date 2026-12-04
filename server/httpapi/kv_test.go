//go:build linux

package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

func octets(t *testing.T, client *http.Client, method, url string, value []byte) *http.Response {
	t.Helper()
	request, err := http.NewRequest(method, url, bytes.NewReader(value))
	check(t, err)
	if method == http.MethodPut {
		request.Header.Set("Content-Type", "application/octet-stream")
	}
	response, err := client.Do(request)
	check(t, err)
	return response
}

func assertBytes(t *testing.T, response *http.Response, code int, want []byte) {
	t.Helper()
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	check(t, err)
	if response.StatusCode != code || !bytes.Equal(data, want) {
		t.Fatalf("response %d %q, wanted %d %q", response.StatusCode, data, code, want)
	}
}

func TestVersionedKVBinaryCRUDAndWALReopen(t *testing.T) {
	s, root := openTestServer(t, 0)
	client, base, done := startTestServer(t, s)
	const database = "/api/v1/databases/store"
	readResponse[apiDatabaseFixture](t, sendJSON(t, client, http.MethodPost, base+"/api/v1/databases", `{"name":"store","mode":"lsm"}`), 201)
	key := base64.RawURLEncoding.EncodeToString([]byte{0, 255, '/', '%'})
	path := database + "/kv/" + key
	value := []byte{0xff, 0, '\n', 0x80}
	assertHTTP(t, octets(t, client, http.MethodGet, base+path, nil), 404, "not_found")
	put := octets(t, client, http.MethodPut, base+path, value)
	etag := put.Header.Get("ETag")
	assertBytes(t, put, 204, nil)
	if etag != `"1"` {
		t.Fatalf("PUT revision = %q", etag)
	}
	got := octets(t, client, http.MethodGet, base+path, nil)
	if got.Header.Get("ETag") != etag || got.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("binary GET headers = %v", got.Header)
	}
	assertBytes(t, got, 200, value)
	head := octets(t, client, http.MethodHead, base+path, nil)
	if head.Header.Get("ETag") != etag || head.ContentLength != int64(len(value)) {
		t.Fatalf("binary HEAD headers = %v", head.Header)
	}
	assertBytes(t, head, 200, nil)
	empty := database + "/kv/ZW1wdHk"
	assertBytes(t, octets(t, client, http.MethodPut, base+empty, nil), 204, nil)
	assertBytes(t, octets(t, client, http.MethodGet, base+empty, nil), 200, nil)
	assertBytes(t, octets(t, client, http.MethodDelete, base+empty, nil), 204, nil)
	assertHTTP(t, octets(t, client, http.MethodGet, base+empty, nil), 404, "not_found")
	assertHTTP(t, octets(t, client, http.MethodGet, base+path+"=", nil), 400, "invalid_argument")
	assertHTTP(t, octets(t, client, http.MethodGet, base+database+"/kv/QR", nil), 400, "invalid_argument")
	assertHTTP(t, octets(t, client, http.MethodGet, base+database+"/kv/%51Q", nil), 400, "invalid_argument")

	check(t, s.Shutdown(context.Background()))
	check(t, <-done)
	reopened, err := Open(Config{DataRoot: root, ListenAddress: "127.0.0.1:0", LocalDevelopment: true})
	check(t, err)
	t.Cleanup(func() { check(t, reopened.Shutdown(context.Background())) })
	client, base, done = startTestServer(t, reopened)
	assertBytes(t, sendJSON(t, client, http.MethodPost, base+database+"/open", ""), 204, nil)
	got = octets(t, client, http.MethodGet, base+path, nil)
	if got.Header.Get("ETag") != etag {
		t.Fatalf("reopened revision = %q", got.Header.Get("ETag"))
	}
	assertBytes(t, got, 200, value)
	assertHTTP(t, octets(t, client, http.MethodGet, base+empty, nil), 404, "not_found")
	check(t, reopened.Shutdown(context.Background()))
	check(t, <-done)
}

func TestVersionedKVAtomicBatchCASAndScopedScan(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	const route = "/api/v1/databases"
	readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+route, `{"name":"store","mode":"memory"}`), 201)
	path := base + route + "/store/kv"
	lease, err := s.registry.Acquire("store")
	check(t, err)
	defer lease.Release()
	check(t, lease.WithDB(func(db *fastdb.DB) error {
		key, err := namespace.System().EncodeKey([]byte("private"), 4096)
		if err != nil {
			return err
		}
		return db.Put(key, []byte("private"))
	}))
	lease.Release()
	type revision struct{ Revision string }
	first := readResponse[revision](t, sendJSON(t, client, "POST", path+"/batch", `{"operations":[
		{"op":"expect","key":"YQ","revision":"0"},
		{"op":"put","key":"YQ","value":"AP8"},
		{"op":"put","key":"Yg","value":""}
	]}`), 200)
	if first.Revision != "3" {
		t.Fatalf("initial batch revision = %q", first.Revision)
	}
	assertHTTP(t, sendJSON(t, client, "POST", path+"/batch", `{"operations":[
		{"op":"put","key":"Yw","value":"eA"},{"op":"expect","key":"YQ","revision":"0"}
	]}`), 409, "conflict")
	assertHTTP(t, octets(t, client, "GET", path+"/Yw", nil), 404, "not_found")
	changed := readResponse[revision](t, sendJSON(t, client, "POST", path+"/compare-and-swap",
		`{"key":"YQ","expected_revision":"2","value":"AA"}`), 200)
	if changed.Revision != "4" {
		t.Fatalf("CAS revision = %q", changed.Revision)
	}
	assertHTTP(t, sendJSON(t, client, "POST", path+"/compare-and-swap",
		`{"key":"YQ","expected_revision":"2","value":""}`), 409, "conflict")
	readResponse[revision](t, sendJSON(t, client, "POST", path+"/compare-and-swap",
		`{"key":"Yw","expected_revision":"0","value":"eA"}`), 200)
	assertBytes(t, octets(t, client, "PUT", path+"/scan", []byte{1}), 204, nil)
	assertBytes(t, octets(t, client, "GET", path+"/scan", nil), 200, []byte{1})

	type page struct {
		Records   []struct{ Key, Value, Revision string }
		More      bool
		NextAfter string `json:"next_after"`
	}
	p := readResponse[page](t, sendJSON(t, client, "POST", path+"/scan", `{"prefix":"","limit":2}`), 200)
	if len(p.Records) != 2 || p.Records[0].Key != "YQ" || p.Records[0].Value != "AA" ||
		p.Records[0].Revision != "4" || p.Records[1].Key != "Yg" || p.Records[1].Value != "" ||
		!p.More || p.NextAfter != "Yg" {
		t.Fatalf("first page = %+v", p)
	}
	p = readResponse[page](t, sendJSON(t, client, "POST", path+"/scan", `{"prefix":"","after":"Yg","limit":2}`), 200)
	var keys []string
	for _, row := range p.Records {
		keys = append(keys, row.Key)
	}
	if !slices.Equal(keys, []string{"Yw", "scan"}) || p.More || p.NextAfter != "" {
		t.Fatalf("raw namespace or pagination failed: %+v", p)
	}
	p = readResponse[page](t, sendJSON(t, client, "POST", path+"/scan", `{"start":"YQ","end":"Yw","after":"YQ","limit":4}`), 200)
	if len(p.Records) != 1 || p.Records[0].Key != "Yg" {
		t.Fatalf("exclusive continuation and end: %+v", p)
	}
	for _, request := range []struct{ path, body string }{
		{"/batch", `{"operations":[{"op":"delete","key":"YQ","value":""}]}`},
		{"/batch", `{"operations":[{"op":"put","key":"YQ"}]}`},
		{"/compare-and-swap", `{"key":"YQ","expected_revision":"01","value":""}`},
		{"/scan", `{"prefix":"YQ","end":"Yw"}`},
		{"/scan", `{"start":"Yg","end":"Yw","after":"YQ"}`},
	} {
		assertHTTP(t, sendJSON(t, client, "POST", path+request.path, request.body), 400, "invalid_argument")
	}
	assertHTTP(t, sendJSON(t, client, "POST", path+"/scan", `{"limit":257}`), 413, "limit_exceeded")
	assertHTTP(t, sendJSON(t, client, "PUT", path+"/YQ", fmt.Sprintf(`{"value":%q}`, strings.Repeat("x", 8))), 415, "unsupported_media_type")
}

func TestVersionedKVRequestAndScanByteLimits(t *testing.T) {
	s, err := Open(Config{DataRoot: privateRoot(t), ListenAddress: "127.0.0.1:0",
		LocalDevelopment: true, MaxRequestBytes: 256})
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	client, base, _ := startTestServer(t, s)
	base += "/api/v1/databases"
	readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base, `{"name":"store","mode":"memory"}`), 201)
	path := base + "/store/kv"
	assertHTTP(t, octets(t, client, "PUT", path+"/YQ", make([]byte, 257)), 413, "body_too_large")
	assertHTTP(t, octets(t, client, "GET", path+"/YQ", nil), 404, "not_found")
	value := make([]byte, 128)
	assertBytes(t, octets(t, client, "PUT", path+"/YQ", value), 204, nil)
	assertBytes(t, octets(t, client, "GET", path+"/YQ", nil), 200, value)
	assertHTTP(t, sendJSON(t, client, "POST", path+"/scan", `{"limit":1}`), 413, "limit_exceeded")
	assertHTTP(t, sendJSON(t, client, "POST", path+"/batch", `{"operations":[]}`+strings.Repeat(" ", 256)), 413, "body_too_large")
}
