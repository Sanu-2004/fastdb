//go:build linux

package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestOpenAPIPublishedStorageContract(t *testing.T) {
	config, admin := authConfig(t)
	s, err := Open(config)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	client, base, _ := startTestServer(t, s)
	const route = "/api/v1/openapi.json"
	assertHTTP(t, authRequest(t, client, "GET", base+route, "", ""), 401, "unauthorized")
	schema := authRequest(t, client, "GET", base+route, "", admin)
	body, err := io.ReadAll(schema.Body)
	check(t, err)
	check(t, schema.Body.Close())
	if schema.StatusCode != 200 || schema.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("OpenAPI returned %d and %s", schema.StatusCode, schema.Header.Get("Content-Type"))
	}
	var document struct {
		OpenAPI    string
		Paths      map[string]map[string]json.RawMessage
		Components struct {
			SecuritySchemes map[string]struct{ Type, Scheme string }
		}
	}
	check(t, json.Unmarshal(body, &document))
	if document.OpenAPI != "3.1.0" ||
		document.Components.SecuritySchemes["bearerAuth"].Scheme != "bearer" {
		t.Fatalf("unexpected OpenAPI version or scheme: %q %+v", document.OpenAPI, document.Components)
	}
	const db = "/api/v1/databases/{db}"
	for path, methods := range map[string][]string{
		"/api/v1/databases": {"get", "post"}, db + "/kv/{key}": {"get", "head", "put", "delete"},
		db + "/backups": {"get", "post"}, db + "/checkpoints": {"get", "post"},
		db + "/export": {"post"}, db + "/import": {"post"},
		"/api/v1/backups/{backup}/restore": {"post"}, "/api/v1/jobs/{job}": {"get", "delete"},
	} {
		for _, method := range methods {
			var op struct {
				OperationID string
				Responses   map[string]json.RawMessage
			}
			check(t, json.Unmarshal(document.Paths[path][method], &op))
			if op.OperationID == "" || len(op.Responses) == 0 {
				t.Errorf("missing operation contract for %s %s", method, path)
			}
			actualPath := strings.NewReplacer("{db}", "store", "{key}", "AA", "{backup}", "id", "{job}", "id").Replace(path)
			request, err := http.NewRequest(strings.ToUpper(method), base+actualPath, nil)
			check(t, err)
			if _, pattern := s.routes.Handler(request); pattern == "/" || pattern == "" {
				t.Errorf("OpenAPI operation has no registered route: %s %s", method, path)
			}
		}
	}
	if !strings.Contains(string(document.Paths[db+"/import"]["post"]), "application/x-ndjson") ||
		!strings.Contains(string(document.Paths[db+"/kv/{key}"]["put"]), "application/octet-stream") {
		t.Fatal("missing media contracts for raw import or binary values")
	}
	head := authRequest(t, client, "HEAD", base+route, "", admin)
	if head.ContentLength != int64(len(body)) {
		t.Fatalf("HEAD length %d, want GET length %d", head.ContentLength, len(body))
	}
	assertBytes(t, head, 200, nil)
	assertHTTP(t, authRequest(t, client, "GET", base+route+"?format=yaml", "", admin), 400, "invalid_request")
	assertHTTP(t, authRequest(t, client, "POST", base+route, "", admin), 405, "method_not_allowed")
}
