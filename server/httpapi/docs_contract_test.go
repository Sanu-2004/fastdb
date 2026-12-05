//go:build linux

package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestOpenAPICoversRegisteredOperations(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	response := sendJSON(t, client, "GET", base+"/api/v1/openapi.json", "")
	spec := readResponse[struct {
		Paths map[string]map[string]json.RawMessage
	}](t, response, 200)
	patterns := make(map[string]string)
	s.registerRoutes(func(pattern string, _ http.HandlerFunc) {
		if method, path, ok := strings.Cut(pattern, " "); ok {
			patterns[path] = method
		} else {
			patterns[pattern] = ""
		}
	})
	ids := make(map[string]bool)
	for pattern, method := range patterns {
		path := strings.NewReplacer("{db}", "example", "{collection}", "items", "{key}", "AA", "{id}", "YQ",
			"{job}", strings.Repeat("0", 32), "{backup}", strings.Repeat("0", 32),
			"{keyID}", strings.Repeat("0", 32), "{index}", "a").Replace(pattern)
		var methods []string
		if method != "" {
			request, err := http.NewRequest(method, base+path, nil)
			check(t, err)
			if _, registered := s.routes.Handler(request); registered != method+" "+pattern {
				t.Errorf("registered pattern at %s = %q", pattern, registered)
			}
			methods = []string{method}
		} else {
			response := sendJSON(t, client, "OPTIONS", base+path, "")
			if response.StatusCode != 405 {
				t.Errorf("OPTIONS %s returned %d, want 405", pattern, response.StatusCode)
			}
			methods = strings.Split(response.Header.Get("Allow"), ", ")
			check(t, response.Body.Close())
		}
		var documented []string
		for verb, raw := range spec.Paths[pattern] {
			if !slices.Contains([]string{"get", "head", "post", "put", "delete", "patch"}, verb) {
				continue
			}
			documented = append(documented, strings.ToUpper(verb))
			var operation struct {
				OperationID string
				Responses   map[string]json.RawMessage
			}
			check(t, json.Unmarshal(raw, &operation))
			if operation.OperationID == "" || ids[operation.OperationID] || len(operation.Responses) == 0 {
				t.Errorf("missing or duplicate operation contract for %s %s", verb, pattern)
			}
			ids[operation.OperationID] = true
		}
		slices.Sort(methods)
		slices.Sort(documented)
		if !slices.Equal(methods, documented) {
			t.Errorf("%s methods %v, documented %v", pattern, methods, documented)
		}
	}
	for path := range spec.Paths {
		if _, ok := patterns[path]; !ok {
			t.Errorf("contract includes unregistered path %s", path)
		}
	}
}

func TestInteractiveDocsAssetsAndProtectedSystemInfo(t *testing.T) {
	config, admin := authConfig(t)
	s, err := Open(config)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	client, base, _ := startTestServer(t, s)
	for _, asset := range []struct{ path, media, fragment string }{
		{"/docs", "text/html", "/docs/explorer.js"},
		{"/docs/explorer.js", "text/javascript", "/api/v1/openapi.json"},
		{"/docs/explorer.css", "text/css", "prefers-color-scheme"},
	} {
		res := sendJSON(t, client, "GET", base+asset.path, "")
		data, err := io.ReadAll(res.Body)
		check(t, err)
		check(t, res.Body.Close())
		if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), asset.media) ||
			!strings.Contains(string(data), asset.fragment) || res.Header.Get("X-Content-Type-Options") != "nosniff" ||
			res.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("incorrect public documentation asset %s, status %d and headers %v", asset.path, res.StatusCode, res.Header)
		}
		if asset.path == "/docs" {
			policy := res.Header.Get("Content-Security-Policy")
			for _, directive := range []string{"default-src 'none'", "script-src 'self'", "connect-src 'self'", "frame-ancestors 'none'"} {
				if !strings.Contains(policy, directive) {
					t.Errorf("documentation policy lacks %s", directive)
				}
			}
		}
		head := sendJSON(t, client, "HEAD", base+asset.path, "")
		if head.ContentLength != int64(len(data)) {
			t.Errorf("asset %s HEAD length = %d, GET bytes = %d", asset.path, head.ContentLength, len(data))
		}
		assertBytes(t, head, 200, nil)
	}
	const info = "/api/v1/system/info"
	assertHTTP(t, authRequest(t, client, "GET", base+info, "", ""), 401, "unauthorized")
	key := readResponse[struct{ Key string }](t, authRequest(t, client, "POST", base+"/api/v1/auth/keys", `{"name":"reader"}`, admin), 201)
	assertHTTP(t, authRequest(t, client, "GET", base+info, "", key.Key), 403, "forbidden")
	state := readResponse[struct {
		Version string   `json:"native_version"`
		API     string   `json:"api_version"`
		Modes   []string `json:"storage_modes"`
	}](t, authRequest(t, client, "GET", base+info, "", admin), 200)
	if state.Version != fastdb.Version() || state.API != "v1" ||
		!slices.Equal(state.Modes, []string{"lsm", "memory", "memory_persistent"}) {
		t.Fatalf("system info = %+v", state)
	}
}
