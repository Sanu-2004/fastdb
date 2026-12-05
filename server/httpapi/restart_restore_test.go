//go:build linux

package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestAuthenticatedRestartAndRestoreIsolation(t *testing.T) {
	for _, mode := range []string{"lsm", "memory_persistent"} {
		t.Run(mode, func(t *testing.T) {
			config, admin := authConfig(t)
			s, err := Open(config)
			check(t, err)
			t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
			client, base, done := startTestServer(t, s)
			call := func(method, path, body, key string) *http.Response {
				t.Helper()
				return authRequest(t, client, method, base+path, body, key)
			}
			replace := func(path, body, key, tag string) *http.Response {
				t.Helper()
				req, err := http.NewRequest("PUT", base+path, strings.NewReader(body))
				check(t, err)
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+key)
				req.Header.Set("If-Match", tag)
				response, err := client.Do(req)
				check(t, err)
				return response
			}
			const dbs = "/api/v1/databases"
			const keys = "/api/v1/auth/keys"
			const source = dbs + "/source"
			const target = dbs + "/retained"
			const items = "/collections/items"
			const item = items + "/documents/YQ"
			original := readResponse[apiDatabaseFixture](t, call("POST", dbs, fmt.Sprintf(`{"name":"source","mode":%q}`, mode), admin), 201)
			readResponse[apiCollectionFixture](t, call("POST", source+"/collections", `{"name":"items"}`, admin), 201)
			writer := readResponse[accessKeyFixture](t, call("POST", keys, `{"name":"writer"}`, admin), 201)
			reader := readResponse[accessKeyFixture](t, call("POST", keys, `{"name":"reader"}`, admin), 201)
			grants := fmt.Sprintf(`{"grants":{%q:"write",%q:"read"}}`, writer.ID, reader.ID)
			readResponse[map[string]any](t, call("PUT", source+"/permissions", grants, admin), 200)
			initial, sourceTag := readDocument(t, call("POST", source+items+"/documents", `{"_id":"a","n":1}`, writer.Key), 201)
			backup := readResponse[struct{ ID string }](t, call("POST", source+"/backups", "", admin), 201)
			_, latestTag := readDocument(t, replace(source+item, `{"n":2}`, writer.Key, sourceTag), 200)
			assertBytes(t, call("DELETE", keys+"/"+writer.ID, "", admin), 204, nil)
			check(t, s.Shutdown(context.Background()))
			check(t, <-done)

			reopened, err := Open(config)
			check(t, err)
			t.Cleanup(func() { check(t, reopened.Shutdown(context.Background())) })
			client, base, _ = startTestServer(t, reopened)
			assertBytes(t, call("POST", source+"/open", "", admin), 204, nil)
			assertHTTP(t, call("GET", source+item, "", writer.Key), 401, "unauthorized")
			current, reopenedTag := readDocument(t, call("GET", source+item, "", reader.Key), 200)
			if string(current.Document["n"]) != "2" || reopenedTag != latestTag {
				t.Fatalf("source reopen = %+v with ETag %q", current, reopenedTag)
			}
			assertHTTP(t, replace(source+item, `{"n":99}`, reader.Key, reopenedTag), 403, "forbidden")
			restore := "/api/v1/backups/" + backup.ID + "/restore"
			assertHTTP(t, call("POST", restore, `{"name":"retained"}`, reader.Key), 403, "forbidden")
			restored := readResponse[apiDatabaseFixture](t, call("POST", restore, `{"name":"retained"}`, admin), 201)
			if restored.ID == original.ID || restored.Mode != original.Mode {
				t.Fatalf("source and restore metadata = %+v, %+v", original, restored)
			}
			assertHTTP(t, call("GET", target+item, "", reader.Key), 403, "forbidden")
			assertHTTP(t, call("GET", target+item, "", writer.Key), 401, "unauthorized")
			captured, restoredTag := readDocument(t, call("GET", target+item, "", admin), 200)
			if string(captured.Document["n"]) != "1" || captured.Revision != initial.Revision || restoredTag == sourceTag {
				t.Fatalf("restore = %+v, target ETag %q, captured revision %q, source ETag %q",
					captured, restoredTag, initial.Revision, sourceTag)
			}
			assertHTTP(t, replace(target+item, `{"n":99}`, admin, sourceTag), 412, "precondition_failed")
			unchanged, unchangedTag := readDocument(t, call("GET", target+item, "", admin), 200)
			if unchanged.Revision != captured.Revision || unchangedTag != restoredTag || string(unchanged.Document["n"]) != "1" {
				t.Fatalf("rejected conditional write changed the restored document: %+v", unchanged)
			}
			fresh, _ := readDocument(t, replace(target+item, `{"n":3}`, admin, restoredTag), 200)
			current, reopenedTag = readDocument(t, call("GET", source+item, "", reader.Key), 200)
			if string(fresh.Document["n"]) != "3" || string(current.Document["n"]) != "2" || reopenedTag != latestTag {
				t.Fatalf("restored write changed the source or failed: source %+v, restore %+v", current, fresh)
			}
		})
	}
}
