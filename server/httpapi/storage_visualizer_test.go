//go:build linux

package httpapi

import (
	"encoding/base64"
	"slices"
	"testing"

	"github.com/Sanu-2004/fastdb/server/namespace"
)

func TestStorageVisualizerReportsPublishedFilesAndRanges(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	endpoint := base + "/api/v1/databases"
	db := endpoint + "/store"
	readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", endpoint,
		`{"name":"store","mode":"lsm","settings":{"compaction_strategy":"size_tiered"}}`), 201)
	type catalog struct {
		Generation string
		Files      []struct{ ID, Kind, Bytes string }
		Stats      struct {
			Active    string `json:"active_memtable_bytes"`
			Frozen    string `json:"frozen_memtable_bytes"`
			WALs      string `json:"wal_files"`
			ActiveWAL string `json:"active_wal_bytes"`
		} `json:"stats"`
		Last *struct {
			Generation string
			Inputs     []string `json:"input_ids"`
			Outputs    []string `json:"output_ids"`
		} `json:"last_compaction"`
	}
	read := func() catalog {
		return readResponse[catalog](t, sendJSON(t, client, "GET", db+"/storage", ""), 200)
	}
	put := func(key string) { assertBytes(t, octets(t, client, "PUT", db+"/kv/"+key, []byte{1}), 204, nil) }
	post := func(action string) { assertBytes(t, sendJSON(t, client, "POST", db+action, ""), 204, nil) }
	put("AA")
	put("_w")
	active := read()
	if active.Stats.Active == "" || active.Stats.Active == "0" || active.Stats.Frozen != "0" ||
		active.Stats.WALs != "1" || len(active.Files) != 1 || active.Stats.ActiveWAL != active.Files[0].Bytes || active.Last != nil {
		t.Fatalf("live memtable and WAL measurements: %+v", active)
	}
	post("/flush")
	first := read()
	if first.Stats.Active != "0" || first.Stats.WALs != "0" || len(first.Files) != 1 {
		t.Fatalf("post-flush storage: %+v", first)
	}
	type details struct {
		Min        string `json:"min_key"`
		Max        string `json:"max_key"`
		Records    string
		Tombstones string
	}
	checkRange := func(page catalog, records, tombstones string) {
		t.Helper()
		path := db + "/storage/" + page.Files[0].ID + "?generation=" + page.Generation
		got := readResponse[details](t, sendJSON(t, client, "GET", path, ""), 200)
		key := func(value byte) string {
			encoded, err := namespace.Raw().EncodeKey([]byte{value}, 64)
			check(t, err)
			return base64.RawURLEncoding.EncodeToString(encoded)
		}
		if got.Min != key(0) || got.Max != key(255) || got.Records != records || got.Tombstones != tombstones {
			t.Fatalf("file details = %+v", got)
		}
	}
	checkRange(first, "2", "0")
	assertBytes(t, sendJSON(t, client, "DELETE", db+"/kv/_w", ""), 204, nil)
	post("/flush")
	before := read()
	if len(before.Files) != 2 || before.Last != nil {
		t.Fatalf("pre-compaction files: %+v", before)
	}
	post("/compact")
	after := read()
	if len(after.Files) != 1 || after.Last == nil || after.Last.Generation != after.Generation ||
		!slices.Equal(after.Last.Outputs, []string{after.Files[0].ID}) {
		t.Fatalf("published compaction: %+v", after)
	}
	slices.Sort(after.Last.Inputs)
	want := []string{before.Files[0].ID, before.Files[1].ID}
	slices.Sort(want)
	if !slices.Equal(after.Last.Inputs, want) {
		t.Fatalf("input IDs = %v, wanted %v", after.Last.Inputs, want)
	}
	checkRange(after, "2", "1")
	assertHTTP(t, sendJSON(t, client, "GET", db+"/storage/"+first.Files[0].ID+"?generation="+first.Generation, ""), 409, "conflict")
	assertHTTP(t, sendJSON(t, client, "GET", db+"/storage/"+first.Files[0].ID+"?generation="+after.Generation, ""), 404, "not_found")
	post("/close")
	post("/open")
	reopened := read()
	if reopened.Last != nil || reopened.Generation != after.Generation {
		t.Fatalf("reopened catalog: %+v", reopened)
	}
	checkRange(reopened, "2", "1")
}
