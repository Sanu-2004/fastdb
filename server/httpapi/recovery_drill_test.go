//go:build linux

package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestReleaseBackupAndTransferDrill(t *testing.T) {
	for _, mode := range []struct{ name, publish string }{{"lsm", "flush"}, {"memory_persistent", "checkpoints"}} {
		t.Run(mode.name, func(t *testing.T) {
			config, admin := authConfig(t)
			start := func() (*http.Client, string, func()) {
				t.Helper()
				server, err := Open(config)
				check(t, err)
				t.Cleanup(func() { check(t, server.Shutdown(context.Background())) })
				client, base, done := startTestServer(t, server)
				return client, base, func() {
					check(t, server.Shutdown(context.Background()))
					check(t, <-done)
				}
			}
			client, base, stop := start()
			const dbs = "/api/v1/databases"
			const source, restored, imported = dbs + "/source", dbs + "/restored", dbs + "/imported"
			const items = "/collections/items"
			const doc = items + "/documents/YQ"
			call := func(method, path, media, match string, body io.Reader) *http.Response {
				t.Helper()
				req, err := http.NewRequest(method, base+path, body)
				check(t, err)
				req.Header.Set("Authorization", "Bearer "+admin)
				if media != "" {
					req.Header.Set("Content-Type", media)
				}
				if match != "" {
					req.Header.Set("If-Match", match)
				}
				response, err := client.Do(req)
				check(t, err)
				return response
			}
			jsonCall := func(method, path, body string) *http.Response {
				return call(method, path, "application/json", "", strings.NewReader(body))
			}
			put := func(path string, value []byte) {
				t.Helper()
				assertBytes(t, call("PUT", path, "application/octet-stream", "", bytes.NewReader(value)), 204, nil)
			}
			get := func(path string) *http.Response { return call("GET", path, "", "", nil) }
			create := func(name string) apiDatabaseFixture {
				t.Helper()
				return readResponse[apiDatabaseFixture](t, jsonCall("POST", dbs,
					fmt.Sprintf(`{"name":%q,"mode":%q}`, name, mode.name)), 201)
			}
			export := func(db string, output io.Writer) {
				t.Helper()
				response := jsonCall("POST", db+"/export", rawExportInput)
				defer response.Body.Close()
				if response.StatusCode != 200 || response.Header.Get("Content-Type") != "application/x-ndjson" {
					t.Fatalf("export failed for %s: %d", db, response.StatusCode)
				}
				_, err := io.Copy(output, response.Body)
				check(t, err)
			}
			stats := func(db string) databaseStatsResponse {
				return readResponse[databaseStatsResponse](t, get(db+"/stats"), 200)
			}

			original := create("source")
			binaryValue := []byte{0, 255, 0x80, 10}
			put(source+"/kv/AAE", binaryValue)
			put(source+"/kv/dG9tYg", []byte("tombstone predecessor"))
			readResponse[apiCollectionFixture](t, jsonCall("POST", source+"/collections", `{"name":"items"}`), 201)
			const schema = `{"expected_version":"0","mode":"strict","schema":{"type":"object","required":["n"],"properties":{"n":{"type":"integer"}}}}`
			readResponse[map[string]any](t, jsonCall("PUT", source+items+"/schema", schema), 200)
			readResponse[map[string]any](t, jsonCall("POST", source+items+"/indexes", `{"name":"by-n","fields":[{"field":"/n","direction":"asc"}]}`), 201)
			originalDocument, originalTag := readDocument(t, jsonCall("POST", source+items+"/documents", `{"_id":"a","n":1}`), 201)
			assertBytes(t, jsonCall("POST", source+"/"+mode.publish, ""), 204, nil)
			assertBytes(t, call("DELETE", source+"/kv/dG9tYg", "", "", nil), 204, nil)
			put(source+"/kv/ZW1wdHk", nil)
			readResponse[map[string]any](t, jsonCall("POST", source+"/kv/batch",
				`{"operations":[{"op":"put","key":"dHRs","value":"ZQ","ttl_ms":"86400000"}]}`), 200)
			ttl := get(source + "/kv/dHRs")
			expiry, err := parseDecimal(ttl.Header.Get("FastDB-Expires-At-Ms"))
			check(t, err)
			if expiry == 0 {
				t.Fatal("missing source expiry")
			}
			assertBytes(t, ttl, 200, []byte("e"))
			saved := readResponse[struct{ ID, Revision string }](t, jsonCall("POST", source+"/backups", ""), 201)
			if saved.ID == "" || saved.Revision != stats(source).Revision {
				t.Fatal("backup did not report the source capture revision")
			}
			file, err := os.CreateTemp(t.TempDir(), "raw-export-*.ndjson")
			check(t, err)
			export(source, file)
			check(t, file.Close())
			captured, err := os.ReadFile(file.Name())
			check(t, err)
			put(source+"/kv/AAE", []byte("written after capture"))
			stop()

			client, base, stop = start()
			copyDB := readResponse[apiDatabaseFixture](t, jsonCall("POST", "/api/v1/backups/"+saved.ID+"/restore", `{"name":"restored"}`), 201)
			if copyDB.ID == original.ID || copyDB.Mode != original.Mode || stats(restored).Revision != saved.Revision {
				t.Fatal("restore did not preserve the capture under a fresh registration")
			}
			var restoredExport bytes.Buffer
			export(restored, &restoredExport)
			if !bytes.Equal(restoredExport.Bytes(), captured) {
				t.Fatal("physical restore changed the exported raw snapshot")
			}
			create("imported")
			importFile, err := os.Open(file.Name())
			check(t, err)
			defer importFile.Close()
			stream := func(reader io.Reader) *http.Response {
				return call("POST", imported+"/import", "application/x-ndjson", "", reader)
			}
			assertHTTP(t, stream(io.LimitReader(importFile, int64(len(captured)-4))), 400, "invalid_argument")
			assertHTTP(t, get(imported+"/kv/AAE"), 404, "not_found")
			_, err = importFile.Seek(0, io.SeekStart)
			check(t, err)
			applied := readResponse[struct {
				Imported int
				Revision string
			}](t, stream(importFile), 200)
			if applied.Imported != 3 || applied.Revision != stats(imported).Revision {
				t.Fatalf("unexpected complete import result %+v", applied)
			}
			assertBytes(t, get(imported+"/kv/AAE"), 200, binaryValue)
			assertHTTP(t, get(imported+doc), 404, "not_found")
			indexes := readResponse[struct{ Indexes []struct{ Name string } }](t, get(restored+items+"/indexes"), 200)
			if len(indexes.Indexes) != 1 || indexes.Indexes[0].Name != "by-n" {
				t.Fatal("physical restore lost the index definition")
			}
			assertHTTP(t, jsonCall("POST", restored+items+"/documents", `{"_id":"invalid"}`), 422, "schema_violation")
			before, tag := readDocument(t, get(restored+doc), 200)
			if before.Revision != originalDocument.Revision || tag == originalTag {
				t.Fatal("restore changed captured revision or reused the source ETag")
			}
			patch := func(tag string) *http.Response {
				return call("PATCH", restored+doc, "application/json", tag, strings.NewReader(`{"update":{"$inc":{"/n":1}}}`))
			}
			assertHTTP(t, patch(originalTag), 412, "precondition_failed")
			continued, _ := readDocument(t, patch(tag), 200)
			put(imported+"/kv/AAE", []byte("continued after import"))
			stop()

			client, base, stop = start()
			defer stop()
			for _, target := range []string{source, restored, imported} {
				assertBytes(t, jsonCall("POST", target+"/open", ""), 204, nil)
				assertHTTP(t, get(target+"/kv/dG9tYg"), 404, "not_found")
				assertBytes(t, get(target+"/kv/ZW1wdHk"), 200, nil)
			}
			assertBytes(t, get(source+"/kv/AAE"), 200, []byte("written after capture"))
			assertBytes(t, get(restored+"/kv/AAE"), 200, binaryValue)
			assertBytes(t, get(imported+"/kv/AAE"), 200, []byte("continued after import"))
			restoredTTL, importedTTL := get(restored+"/kv/dHRs"), get(imported+"/kv/dHRs")
			if restoredTTL.Header.Get("FastDB-Expires-At-Ms") != decimal(expiry) || importedTTL.Header.Get("FastDB-Expires-At-Ms") != "0" {
				t.Error("physical restore or logical import changed its TTL contract")
			}
			assertBytes(t, restoredTTL, 200, []byte("e"))
			assertBytes(t, importedTTL, 200, []byte("e"))
			fresh, _ := readDocument(t, get(restored+doc), 200)
			if fresh.Revision != continued.Revision || string(fresh.Document["n"]) != "2" {
				t.Fatal("post-restore revision-guarded write did not survive restart")
			}
		})
	}
}
