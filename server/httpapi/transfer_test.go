//go:build linux

package httpapi

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/kv"
	"github.com/Sanu-2004/fastdb/server/registry"
)

func TestDurableBackupRestoreAfterRestart(t *testing.T) {
	s, root := openTestServer(t, 0)
	client, base, done := startTestServer(t, s)
	source := base + "/api/v1/databases/store"
	readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+"/api/v1/databases", `{"name":"store","mode":"lsm"}`), 201)
	readResponse[apiCollectionFixture](t, sendJSON(t, client, "POST", source+"/collections", `{"name":"items"}`), 201)
	items := source + "/collections/items"
	schema := `{"expected_version":"0","mode":"strict","schema":{"type":"object","required":["n"],"properties":{"n":{"type":"integer"}}}}`
	assertBytes(t, octets(t, client, "PUT", source+"/kv/AAE", []byte{0, 255, 7}), 204, nil)
	resp := sendJSON(t, client, "PUT", items+"/schema", schema)
	readResponse[map[string]any](t, resp, 200)
	readResponse[map[string]any](t, sendJSON(t, client, "POST", items+"/indexes", `{"name":"by-n","fields":[{"field":"/n","direction":"asc"}]}`), 201)
	_, _ = readDocument(t, sendJSON(t, client, "POST", items+"/documents", `{"_id":"first","n":42}`), 201)
	assertBytes(t, sendJSON(t, client, "POST", source+"/flush", ""), 204, nil)
	assertBytes(t, octets(t, client, "PUT", source+"/kv/Yg", []byte("captured from WAL")), 204, nil)
	type metadata struct{ ID, Revision string }
	saved := readResponse[metadata](t, sendJSON(t, client, "POST", source+"/backups", ""), 201)
	if saved.ID == "" || saved.Revision == "" {
		t.Fatal("missing durable backup identity or revision")
	}
	assertBytes(t, octets(t, client, "PUT", source+"/kv/Yg", []byte("later")), 204, nil)
	check(t, s.Shutdown(context.Background()))
	check(t, <-done)

	reopened, err := Open(Config{DataRoot: root, LocalDevelopment: true})
	check(t, err)
	t.Cleanup(func() { check(t, reopened.Shutdown(context.Background())) })
	client, base, _ = startTestServer(t, reopened)
	list := readResponse[struct{ Backups []metadata }](t, sendJSON(t, client, "GET", base+"/api/v1/databases/store/backups", ""), 200)
	if len(list.Backups) != 1 || list.Backups[0] != saved {
		t.Fatalf("restart backup list = %+v, want %+v", list, saved)
	}
	restore := base + "/api/v1/backups/" + saved.ID + "/restore"
	readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", restore, `{"name":"copy"}`), 201)
	assertHTTP(t, sendJSON(t, client, "POST", restore, `{"name":"copy"}`), 409, "conflict")
	dest := base + "/api/v1/databases/copy"
	assertBytes(t, octets(t, client, "GET", dest+"/kv/AAE", nil), 200, []byte{0, 255, 7})
	assertBytes(t, octets(t, client, "GET", dest+"/kv/Yg", nil), 200, []byte("captured from WAL"))
	got := readResponse[struct{ Revision string }](t, sendJSON(t, client, "GET", dest+"/stats", ""), 200)
	if got.Revision != saved.Revision {
		t.Fatalf("restored revision %q, want %q", got.Revision, saved.Revision)
	}
	items = dest + "/collections/items"
	indexes := readResponse[struct{ Indexes []struct{ Name string } }](t, sendJSON(t, client, "GET", items+"/indexes", ""), 200)
	if len(indexes.Indexes) != 1 || indexes.Indexes[0].Name != "by-n" {
		t.Fatalf("restored index catalog = %+v", indexes)
	}
	_, _ = readDocument(t, sendJSON(t, client, "GET", items+"/documents/Zmlyc3Q", ""), 200)
	assertHTTP(t, sendJSON(t, client, "POST", items+"/documents", `{"_id":"invalid"}`), 422, "schema_violation")
	_, _ = readDocument(t, sendJSON(t, client, "POST", items+"/documents", `{"_id":"after","n":23}`), 201)

	files, err := filepath.Glob(filepath.Join(root, "backup-"+saved.ID, "wal-*"))
	check(t, err)
	if len(files) == 0 {
		t.Fatal("backup missing WAL")
	}
	wal, err := os.OpenFile(files[0], os.O_RDWR, 0)
	check(t, err)
	data := make([]byte, 1)
	_, err = wal.ReadAt(data, 0)
	check(t, err)
	data[0] ^= 0xff
	_, err = wal.WriteAt(data, 0)
	check(t, err)
	check(t, wal.Close())
	assertHTTP(t, sendJSON(t, client, "POST", restore, `{"name":"bad"}`), 500, "corruption")
	assertHTTP(t, sendJSON(t, client, "GET", base+"/api/v1/databases/bad", ""), 404, "not_found")
}

func TestBackupPermissionsAndPersistentCheckpoint(t *testing.T) {
	config, admin := authConfig(t)
	s, err := Open(config)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	client, base, _ := startTestServer(t, s)
	archive, err := s.registry.Create("archive", fastdb.Options{Mode: fastdb.MemoryPersistent})
	check(t, err)
	_, err = s.registry.Create("cache", fastdb.Options{Mode: fastdb.Memory})
	check(t, err)
	reader, readToken, err := s.registry.IssueAPIKey("reader")
	check(t, err)
	manager, manageToken, err := s.registry.IssueAPIKey("manager")
	check(t, err)
	_, otherToken, err := s.registry.IssueAPIKey("other")
	check(t, err)
	check(t, s.registry.SetPermissions(archive.Name, map[string]registry.Permission{reader.ID: registry.ReadOnly, manager.ID: registry.Admin}))
	db := base + "/api/v1/databases/archive"
	assertHTTP(t, authRequest(t, client, "GET", db+"/backups", "", ""), 401, "unauthorized")
	assertHTTP(t, authRequest(t, client, "POST", db+"/backups", "", readToken), 403, "forbidden")
	assertHTTP(t, authRequest(t, client, "POST", db+"/import", "", readToken), 403, "forbidden")
	assertHTTP(t, authRequest(t, client, "GET", db+"/backups", "", otherToken), 403, "forbidden")
	assertHTTP(t, authRequest(t, client, "POST", base+"/api/v1/databases/cache/backups", "", admin), 422, "unsupported")
	withExportRaw(t, s, func(_ *fastdb.DB, raw *kv.Raw) { check(t, raw.Put([]byte("a"), []byte("stored"))) })
	assertBytes(t, authRequest(t, client, "POST", db+"/checkpoints", "", manageToken), 204, nil)
	checkpoints := readResponse[struct{ Files, Bytes string }](t, authRequest(t, client, "GET", db+"/checkpoints", "", manageToken), 200)
	if checkpoints.Files != "1" || checkpoints.Bytes == "" || checkpoints.Bytes == "0" {
		t.Fatalf("checkpoint reflects no durable file: %+v", checkpoints)
	}
	saved := readResponse[struct{ ID string }](t, authRequest(t, client, "POST", db+"/backups", "", manageToken), 201)
	restore := base + "/api/v1/backups/" + saved.ID + "/restore"
	assertHTTP(t, authRequest(t, client, "POST", restore, `{"name":"fork"}`, manageToken), 403, "forbidden")
	assertHTTP(t, authRequest(t, client, "POST", restore, `{"name":"../outside"}`, admin), 400, "invalid_argument")
	readResponse[apiDatabaseFixture](t, authRequest(t, client, "POST", restore, `{"name":"fork"}`, admin), 201)
	check(t, s.registry.CloseDatabase("fork"))
	check(t, s.registry.OpenDatabase("fork"))
	job := enqueueTestJob(t, client, db+"/backups", manageToken)
	backupJob := awaitJob(t, client, base+"/api/v1/jobs/"+job.ID, "succeeded", manageToken)
	if !registry.ValidID(backupJob.ResourceID) || backupJob.ResourceID == saved.ID {
		t.Fatalf("async backup did not report its own backup ID: %+v", backupJob)
	}
	req, err := http.NewRequest("POST", base+"/api/v1/backups/"+backupJob.ResourceID+"/restore",
		strings.NewReader(`{"name":"fork-async"}`))
	check(t, err)
	req.Header.Set("Authorization", "Bearer "+admin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Prefer", "respond-async")
	res, err := client.Do(req)
	check(t, err)
	job = readResponse[maintenanceFixture](t, res, 202)
	restoreJobURL := base + "/api/v1/jobs/" + job.ID
	assertHTTP(t, authRequest(t, client, "GET", restoreJobURL, "", manageToken), 403, "forbidden")
	restored := awaitJob(t, client, restoreJobURL, "succeeded", admin)
	copyEntry, err := s.registry.Lookup("fork-async")
	check(t, err)
	if restored.ResourceID != copyEntry.ID {
		t.Fatalf("async restore ID %q, want %q", restored.ResourceID, copyEntry.ID)
	}
	lease, err := s.registry.Acquire("fork")
	check(t, err)
	defer lease.Release()
	check(t, lease.WithDB(func(db *fastdb.DB) error {
		raw, err := kv.Open(db)
		if err != nil {
			return err
		}
		value, _, err := raw.Get([]byte("a"))
		if err == nil && string(value) != "stored" {
			t.Fatalf("restored value = %q", value)
		}
		return err
	}))
}

func TestRawImportVerifiedAtomicStream(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	prefix := base + "/api/v1/databases/"
	for _, name := range []string{"source", "dest"} {
		_, err := s.registry.Create(name, fastdb.Options{Mode: fastdb.MemoryPersistent})
		check(t, err)
	}
	assertBytes(t, octets(t, client, "PUT", prefix+"source/kv/AAE", []byte{0xff, 0, 0x80}), 204, nil)
	assertBytes(t, octets(t, client, "PUT", prefix+"source/kv/YQ", nil), 204, nil)
	response := sendJSON(t, client, "POST", prefix+"source/export", rawExportInput)
	data, err := io.ReadAll(response.Body)
	check(t, err)
	check(t, response.Body.Close())
	if response.StatusCode != 200 || len(data) == 0 {
		t.Fatal("fixture export failed")
	}
	importStream := func(data []byte) *http.Response {
		t.Helper()
		r, err := http.NewRequest("POST", prefix+"dest/import", io.NopCloser(bytes.NewReader(data)))
		check(t, err)
		r.Header.Set("Content-Type", "application/x-ndjson")
		res, err := client.Do(r)
		check(t, err)
		return res
	}
	corrupt := bytes.Replace(data, []byte("_wCA"), []byte("_wCB"), 1)
	if bytes.Equal(data, corrupt) {
		t.Fatal("fixture did not mutate a record line")
	}
	assertHTTP(t, importStream(corrupt), 400, "invalid_argument")
	assertHTTP(t, importStream(data[:bytes.LastIndexByte(data[:len(data)-1], '\n')+1]), 400, "invalid_argument")
	assertHTTP(t, importStream(append(bytes.Clone(data), []byte("{}\n")...)), 400, "invalid_argument")
	assertHTTP(t, octets(t, client, "GET", prefix+"dest/kv/AAE", nil), 404, "not_found")
	applied := readResponse[struct {
		Imported int
		Revision string
	}](t, importStream(data), 200)
	if applied.Imported != 2 || strings.TrimSpace(applied.Revision) == "" {
		t.Fatalf("bad import result %+v", applied)
	}
	assertBytes(t, sendJSON(t, client, "POST", prefix+"dest/close", ""), 204, nil)
	assertBytes(t, sendJSON(t, client, "POST", prefix+"dest/open", ""), 204, nil)
	assertBytes(t, octets(t, client, "GET", prefix+"dest/kv/AAE", nil), 200, []byte{0xff, 0, 0x80})
	assertBytes(t, octets(t, client, "GET", prefix+"dest/kv/YQ", nil), 200, nil)
}
