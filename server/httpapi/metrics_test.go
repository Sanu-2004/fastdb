//go:build linux

package httpapi

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"
)

func TestMetricsRequiresServerAdministrator(t *testing.T) {
	config, administrator := authConfig(t)
	s, err := Open(config)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	client, base, _ := startTestServer(t, s)
	path := base + "/metrics"
	assertHTTP(t, authRequest(t, client, "GET", path, "", ""), 401, "unauthorized")
	readResponse[apiDatabaseFixture](t, authRequest(t, client, "POST", base+"/api/v1/databases",
		`{"name":"store","mode":"memory"}`, administrator), 201)
	key := readResponse[accessKeyFixture](t, authRequest(t, client, "POST", base+"/api/v1/auth/keys",
		`{"name":"database-admin"}`, administrator), 201)
	readResponse[struct{ Grants map[string]string }](t, authRequest(t, client, "PUT",
		base+"/api/v1/databases/store/permissions", `{"grants":{"`+key.ID+`":"admin"}}`, administrator), 200)
	assertHTTP(t, authRequest(t, client, "GET", path, "", key.Key), 403, "forbidden")
	response := authRequest(t, client, "HEAD", path, "", administrator)
	if response.Header.Get("Content-Type") != "text/plain; version=0.0.4; charset=utf-8" ||
		response.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("scrape headers = %v", response.Header)
	}
	assertBytes(t, response, 200, nil)
	assertHTTP(t, authRequest(t, client, "POST", path, "", administrator), 405, "method_not_allowed")
}

func TestMetricsUsesNativeMeasurementsAndBoundedLabels(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	const dbs = "/api/v1/databases"
	const name = "sensitive-store"
	entry := readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+dbs,
		`{"name":"`+name+`","mode":"lsm"}`), 201)
	db := base + dbs + "/" + name
	assertBytes(t, octets(t, client, "PUT", db+"/kv/YQ", []byte("private-value")), 204, nil)
	job := enqueueTestJob(t, client, db+"/flush", "")
	awaitJob(t, client, base+"/api/v1/jobs/"+job.ID, "succeeded", "")
	catalog := readResponse[struct {
		Files []struct{ Kind, Bytes string }
	}](t,
		sendJSON(t, client, "GET", db+"/storage", ""), 200)
	var sstableBytes uint64
	for _, file := range catalog.Files {
		if file.Kind == "sstable" {
			size, err := strconv.ParseUint(file.Bytes, 10, 64)
			check(t, err)
			sstableBytes += size
		}
	}
	if sstableBytes == 0 {
		t.Fatal("fixture did not publish a native table")
	}
	stats := readResponse[struct {
		Revision    string
		MemoryBytes string `json:"memory_bytes"`
	}](t,
		sendJSON(t, client, "GET", db+"/stats", ""), 200)
	scrape := func() string {
		t.Helper()
		resp := sendJSON(t, client, "GET", base+"/metrics", "")
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		check(t, err)
		if resp.StatusCode != 200 {
			t.Fatalf("scrape HTTP %d: %s", resp.StatusCode, data)
		}
		return string(data)
	}
	metrics := scrape()
	contains := func(text, line string) {
		t.Helper()
		if !strings.Contains(text, line+"\n") {
			t.Errorf("missing metric %q", line)
		}
	}
	lbl := fmt.Sprintf(`{database_id=%q}`, entry.ID)
	contains(metrics, "# TYPE fastdb_database_open gauge")
	contains(metrics, "fastdb_database_open"+lbl+" 1")
	contains(metrics, "fastdb_database_revision"+lbl+" "+stats.Revision)
	contains(metrics, "fastdb_database_memory_bytes"+lbl+" "+stats.MemoryBytes)
	contains(metrics, "fastdb_storage_sstable_bytes"+lbl+" "+decimal(sstableBytes))
	contains(metrics, "# TYPE fastdb_storage_flush_files_published_total counter")
	contains(metrics, "fastdb_storage_flush_files_published_total"+lbl+" 1")
	contains(metrics, `fastdb_maintenance_jobs{state="succeeded"} 1`)
	if strings.Contains(metrics, name) || strings.Contains(metrics, "private-value") || strings.Contains(metrics, job.ID) {
		t.Fatal("scrape exposes names, values or job IDs")
	}
	assertBytes(t, sendJSON(t, client, "POST", db+"/close", ""), 204, nil)
	metrics = scrape()
	contains(metrics, "fastdb_database_open"+lbl+" 0")
	if strings.Contains(metrics, "fastdb_database_memory_bytes"+lbl) {
		t.Fatal("closed database exported fictitious native measurements")
	}
}
