//go:build linux

package httpapi

import (
	"fmt"
	"strings"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestVersionedDatabaseConfigAndConfirmedDeletion(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	const endpoint = "/api/v1/databases"
	p := base + endpoint + "/store"
	entry := readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+endpoint, `{"name":"store","mode":"lsm"}`), 201)
	assertHTTP(t, sendJSON(t, client, "PATCH", p, `{"operation_metrics":true}`), 503, "busy")
	assertHTTP(t, sendJSON(t, client, "PATCH", p, `{"mode":"memory"}`), 400, "invalid_json")
	assertHTTP(t, sendJSON(t, client, "DELETE", p, `{"confirm_id":"`+strings.Repeat("0", 32)+`"}`), 409, "conflict")
	assertHTTP(t, sendJSON(t, client, "DELETE", p, `{}`), 400, "invalid_argument")
	assertBytes(t, sendJSON(t, client, "POST", p+"/close", ""), 204, nil)
	type updated struct {
		OperationMetrics bool `json:"operation_metrics"`
		ID               string
	}
	config := readResponse[updated](t, sendJSON(t, client, "PATCH", p, `{"operation_metrics":true}`), 200)
	if !config.OperationMetrics || config.ID != entry.ID {
		t.Fatalf("updated configuration = %+v", config)
	}
	assertBytes(t, sendJSON(t, client, "POST", p+"/open", ""), 204, nil)
	lease, err := s.registry.Acquire("store")
	check(t, err)
	defer lease.Release()
	check(t, lease.WithDB(func(db *fastdb.DB) error {
		config, err := db.Config()
		if err == nil && !config.OperationMetrics {
			return fmt.Errorf("native operation metrics disabled")
		}
		return err
	}))
	confirmation := fmt.Sprintf(`{"confirm_id":%q}`, entry.ID)
	assertHTTP(t, sendJSON(t, client, "DELETE", p, confirmation), 503, "busy")
	lease.Release()
	assertBytes(t, sendJSON(t, client, "DELETE", p, confirmation), 204, nil)
	assertHTTP(t, sendJSON(t, client, "GET", p, ""), 404, "not_found")
	recreated := readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+endpoint, `{"name":"store","mode":"lsm"}`), 201)
	if recreated.ID == entry.ID {
		t.Fatal("database recreation reused its ID")
	}
	assertHTTP(t, sendJSON(t, client, "DELETE", p, confirmation), 409, "conflict")
}

func TestVersionedDatabaseMaintenanceAndCatalogPages(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	const endpoint = "/api/v1/databases"
	for _, fixture := range []struct{ name, mode string }{
		{"store", "lsm"}, {"persist", "memory_persistent"}, {"cache", "memory"},
	} {
		readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+endpoint,
			fmt.Sprintf(`{"name":%q,"mode":%q}`, fixture.name, fixture.mode)), 201)
	}
	type file struct {
		ID, Kind, Bytes string
		Level           uint32
		Active          bool
		SequenceEnd     string `json:"sequence_end"`
	}
	type catalog struct {
		Generation string
		Files      []file
		NextOffset string `json:"next_offset"`
	}
	lsm := base + endpoint + "/store"
	assertBytes(t, octets(t, client, "PUT", lsm+"/kv/YQ", []byte("a")), 204, nil)
	active := readResponse[catalog](t, sendJSON(t, client, "GET", lsm+"/storage", ""), 200)
	if len(active.Files) != 1 || active.Files[0].Kind != "wal" || !active.Files[0].Active || active.Files[0].SequenceEnd != "1" {
		t.Fatalf("active WAL = %+v", active)
	}
	assertBytes(t, sendJSON(t, client, "POST", lsm+"/flush", ""), 204, nil)
	assertBytes(t, octets(t, client, "PUT", lsm+"/kv/Yg", []byte("b")), 204, nil)
	assertBytes(t, sendJSON(t, client, "POST", lsm+"/flush", ""), 204, nil)
	first := readResponse[catalog](t, sendJSON(t, client, "GET", lsm+"/storage?limit=1", ""), 200)
	if len(first.Files) != 1 || first.Generation == "" || first.NextOffset != "1" ||
		first.Files[0].ID == "" || first.Files[0].Bytes == "" {
		t.Fatalf("first storage page = %+v", first)
	}
	nextURL := lsm + "/storage?generation=" + first.Generation + "&offset=" + first.NextOffset
	second := readResponse[catalog](t, sendJSON(t, client, "GET", nextURL, ""), 200)
	if second.Generation != first.Generation || len(second.Files) == 0 || second.Files[0].ID == first.Files[0].ID {
		t.Fatalf("storage page drift: %+v and %+v", first, second)
	}
	assertBytes(t, sendJSON(t, client, "POST", lsm+"/compact", ""), 204, nil)
	assertHTTP(t, sendJSON(t, client, "GET", nextURL, ""), 409, "conflict")
	compacted := readResponse[catalog](t, sendJSON(t, client, "GET", lsm+"/storage", ""), 200)
	var table bool
	for _, record := range compacted.Files {
		table = table || record.Kind == "sstable" && record.Level > 0
	}
	if !table {
		t.Fatalf("no compacted table in real storage catalog: %+v", compacted)
	}
	assertBytes(t, octets(t, client, "GET", lsm+"/kv/YQ", nil), 200, []byte("a"))

	persist := base + endpoint + "/persist"
	assertBytes(t, octets(t, client, "PUT", persist+"/kv/YQ", []byte("a")), 204, nil)
	assertBytes(t, sendJSON(t, client, "POST", persist+"/flush", ""), 204, nil)
	checkpointed := readResponse[catalog](t, sendJSON(t, client, "GET", persist+"/storage", ""), 200)
	var checkpoint bool
	for _, record := range checkpointed.Files {
		checkpoint = checkpoint || record.Kind == "checkpoint"
	}
	if !checkpoint {
		t.Fatalf("no checkpoint in persistent memory catalog: %+v", checkpointed)
	}
	cache := base + endpoint + "/cache"
	empty := readResponse[catalog](t, sendJSON(t, client, "GET", cache+"/storage", ""), 200)
	if empty.Generation != "0" || empty.Files == nil || len(empty.Files) != 0 {
		t.Fatalf("volatile storage catalog = %+v", empty)
	}
	assertHTTP(t, sendJSON(t, client, "POST", cache+"/flush", ""), 422, "unsupported")
	assertHTTP(t, sendJSON(t, client, "GET", lsm+"/storage?offset=1", ""), 400, "invalid_argument")
	assertHTTP(t, sendJSON(t, client, "GET", lsm+"/storage?limit=1&limit=2", ""), 400, "invalid_argument")
}
