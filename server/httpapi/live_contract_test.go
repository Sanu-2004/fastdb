//go:build linux

package httpapi

import (
	"context"
	"mime"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

type liveContract struct {
	document map[string]any
}

func loadLiveContract(t *testing.T, response *http.Response) liveContract {
	t.Helper()
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("fetch contract returned %d", response.StatusCode)
	}
	document, err := jsonschema.UnmarshalJSON(response.Body)
	check(t, err)
	return liveContract{document.(map[string]any)}
}

func (c liveContract) resolve(node any) map[string]any {
	value, _ := node.(map[string]any)
	if reference, ok := value["$ref"].(string); ok && strings.HasPrefix(reference, "#/") {
		value = c.document
		for _, segment := range strings.Split(reference[2:], "/") {
			segment = strings.NewReplacer("~1", "/", "~0", "~").Replace(segment)
			value, _ = value[segment].(map[string]any)
		}
	}
	return value
}

func (c liveContract) checkJSON(t *testing.T, path, method string, response *http.Response, status int, code string, headers ...string) map[string]any {
	t.Helper()
	defer response.Body.Close()
	if response.StatusCode != status {
		t.Fatalf("%s %s returned %d, want %d", method, path, response.StatusCode, status)
	}
	body, err := jsonschema.UnmarshalJSON(response.Body)
	check(t, err)
	result := c.resolve(body)
	if code != "" && c.resolve(result["error"])["code"] != code {
		t.Fatalf("%s %s error code = %v, want %s", method, path, c.resolve(result["error"])["code"], code)
	}
	operation := c.resolve(c.resolve(c.resolve(c.document["paths"])[path])[strings.ToLower(method)])
	declaration := c.resolve(c.resolve(operation["responses"])[strconv.Itoa(status)])
	if declaration == nil {
		t.Errorf("%s %s omits the observed status %d", method, path, status)
		return result
	}
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	check(t, err)
	if media != "application/json" {
		t.Fatalf("%s %s response media is %s", method, path, media)
	}
	for _, header := range headers {
		if response.Header.Get(header) == "" || c.resolve(declaration["headers"])[header] == nil {
			t.Errorf("%s %s does not both send and document %s", method, path, header)
		}
	}
	shape := c.resolve(c.resolve(declaration["content"])[media])["schema"]
	if shape == nil {
		t.Errorf("%s %s status %d omits a JSON response schema", method, path, status)
		return result
	}
	const source = "https://fastdb.invalid/live-response"
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	check(t, compiler.AddResource(source, map[string]any{"components": c.document["components"], "$defs": map[string]any{"response": shape}}))
	compiled, err := compiler.Compile(source + "#/$defs/response")
	check(t, err)
	check(t, compiled.Validate(body))
	return result
}

func TestLiveOpenAPIResponsesAndResourceLimits(t *testing.T) {
	cfg, admin := authConfig(t)
	cfg.MaxRequestBytes, cfg.MaxConcurrentRequests = 512, 1
	s, err := Open(cfg)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	client, base, _ := startTestServer(t, s)
	call := func(method, path, body, media, key, tag string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, base+path, strings.NewReader(body))
		check(t, err)
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		if media != "" {
			req.Header.Set("Content-Type", media)
		}
		if tag != "" {
			req.Header.Set("If-Match", tag)
		}
		res, err := client.Do(req)
		check(t, err)
		return res
	}
	const dbs = "/api/v1/databases"
	const db = dbs + "/store"
	const dbPattern = dbs + "/{db}"
	const collections = "/collections"
	const items = collections + "/items"
	const itemsPattern = dbPattern + collections + "/{collection}"
	const documents = "/documents"
	const jsonMedia = "application/json"
	contract := loadLiveContract(t, call("GET", "/api/v1/openapi.json", "", "", admin, ""))
	contract.checkJSON(t, dbs, "POST", call("POST", dbs, `{"name":"store","mode":"memory_persistent"}`, jsonMedia, admin, ""), 201, "", "Location")
	contract.checkJSON(t, dbPattern+collections, "POST", call("POST", db+collections, `{"name":"items"}`, jsonMedia, admin, ""), 201, "", "Location")
	key := readResponse[accessKeyFixture](t, call("POST", "/api/v1/auth/keys", `{"name":"reader"}`, jsonMedia, admin, ""), 201)
	grants := `{"grants":{"` + key.ID + `":"read"}}`
	contract.checkJSON(t, dbPattern+"/permissions", "PUT", call("PUT", db+"/permissions", grants, jsonMedia, admin, ""), 200, "")
	contract.checkJSON(t, dbPattern+"/stats", "GET", call("GET", db+"/stats", "", "", "", ""), 401, "unauthorized", "WWW-Authenticate")
	contract.checkJSON(t, dbPattern+"/stats", "GET", call("GET", db+"/stats", "", "", key.Key, ""), 200, "")
	contract.checkJSON(t, dbPattern+"/import", "POST", call("POST", db+"/import", "ignored", "application/x-ndjson", key.Key, ""), 403, "forbidden")

	for _, id := range []string{"a", "b"} {
		input := `{"_id":"` + id + `","n":1}`
		contract.checkJSON(t, itemsPattern+documents, "POST", call("POST", db+items+documents, input, jsonMedia, admin, ""), 201, "", "Location", "ETag")
	}
	res := call("GET", db+items+documents+"/YQ", "", "", key.Key, "")
	tag := res.Header.Get("ETag")
	contract.checkJSON(t, documentRecordPattern, "GET", res, 200, "", "ETag")
	contract.checkJSON(t, documentRecordPattern, "PATCH", call("PATCH", db+items+documents+"/YQ", `{"update":{"$inc":{"/n":1}}}`, jsonMedia, admin, tag), 200, "", "ETag")
	contract.checkJSON(t, documentRecordPattern, "PUT", call("PUT", db+items+documents+"/YQ", `{"n":3}`, jsonMedia, admin, tag), 412, "precondition_failed")
	page := contract.checkJSON(t, itemsPattern+"/query", "POST", call("POST", db+items+"/query", `{"limit":1}`, jsonMedia, key.Key, ""), 200, "")
	cursor, ok := page["next_cursor"].(string)
	if !ok || cursor == "" {
		t.Fatal("first document query page omitted a cursor")
	}
	contract.checkJSON(t, itemsPattern+"/query", "POST", call("POST", db+items+"/query", `{"limit":1,"cursor":"`+cursor+`"}`, jsonMedia, key.Key, ""), 200, "")
	contract.checkJSON(t, itemsPattern+"/query", "POST", call("POST", db+items+"/query", `{"limit":101}`, jsonMedia, key.Key, ""), 413, "limit_exceeded")
	contract.checkJSON(t, dbPattern+"/import", "POST", call("POST", db+"/import", strings.Repeat("x", 513), "application/x-ndjson", admin, ""), 413, "body_too_large")

	const raw = "application/octet-stream"
	assertBytes(t, call("PUT", db+"/kv/YQ", "original", raw, admin, ""), 204, nil)
	contract.checkJSON(t, dbPattern+"/kv/{key}", "PUT", call("PUT", db+"/kv/YQ", strings.Repeat("x", 513), raw, admin, ""), 413, "body_too_large")
	assertBytes(t, call("GET", db+"/kv/YQ", "", "", key.Key, ""), 200, []byte("original"))
	contract.checkJSON(t, dbPattern+"/permissions", "PUT", call("PUT", db+"/permissions", `{"grants":{}}`, jsonMedia, admin, ""), 200, "")
	contract.checkJSON(t, dbPattern+"/stats", "GET", call("GET", db+"/stats", "", "", key.Key, ""), 403, "forbidden")
	s.slots <- struct{}{}
	res = call("GET", "/health", "", "", "", "")
	<-s.slots
	contract.checkJSON(t, "/health", "GET", res, 503, "server_busy", "Retry-After")
}

func TestLiveOpenAPIRateAdmission(t *testing.T) {
	cfg, admin := authConfig(t)
	cfg.RequestsPerSecond, cfg.RequestBurst = 1, 1
	s, err := Open(cfg)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	s.requestRate = newRequestLimiter(1, 1, func() time.Time { return time.Unix(1, 0) })
	call := func(path string) *http.Response {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+path, nil)
		req.Header.Set("Authorization", "Bearer "+admin)
		reply := httptest.NewRecorder()
		s.http.Handler.ServeHTTP(reply, req)
		return reply.Result()
	}
	contract := loadLiveContract(t, call("/api/v1/openapi.json"))
	contract.checkJSON(t, "/api/v1/databases", "GET", call("/api/v1/databases"), 429, "rate_limited", "Retry-After")
	contract.checkJSON(t, "/health", "GET", call("/health"), 200, "")
}
