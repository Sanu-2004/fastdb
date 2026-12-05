//go:build linux

package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestDatabaseCreationProfilesAndOverrides(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	const databases = "/api/v1/databases"
	for _, mode := range []string{"memory", "memory_persistent", "lsm"} {
		profiles := []string{"balanced", "read_optimized", "write_optimized", "durable", "low_memory"}
		if mode == "memory" {
			profiles = []string{"cache"}
		}
		for _, profile := range profiles {
			name := mode + "-" + profile
			body := fmt.Sprintf(`{"name":%q,"mode":%q,"profile":%q}`, name, mode, profile)
			entry := readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+databases, body), 201)
			stored, err := s.registry.Lookup(entry.Name)
			check(t, err)
			wantMemory := uint(64 << 20)
			switch profile {
			case "read_optimized", "write_optimized":
				wantMemory = 128 << 20
			case "low_memory":
				wantMemory = 16 << 20
			}
			if stored.Config.Limits.MaxMemoryBytes != wantMemory ||
				(profile == "write_optimized") != (stored.Config.Storage.Durability == fastdb.DurabilityGroupCommit) {
				t.Fatalf("profile %s/%s config = %+v", mode, profile, stored.Config)
			}
		}
	}

	const custom = `{"name":"custom","mode":"lsm","profile":"read_optimized","settings":{"max_memory_bytes":"100663296","max_key_bytes":"1024","max_value_bytes":"4096","max_batch_operations":"20","durability":"interval","block_cache_bytes":"2097152","automatic_compaction":false,"compaction_strategy":"size_tiered"}}`
	_ = readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+databases, custom), 201)
	const settingsRoute = databases + "/custom"
	type settings struct {
		MaxMemory string `json:"max_memory_bytes"`
		MaxKey    string `json:"max_key_bytes"`
		MaxValue  string `json:"max_value_bytes"`
		MaxBatch  string `json:"max_batch_operations"`
		WAL       string `json:"durability"`
		Cache     string `json:"block_cache_bytes"`
		Auto      *bool  `json:"automatic_compaction"`
		Strategy  string `json:"compaction_strategy"`
	}
	type metadata struct {
		Open      bool     `json:"open"`
		CanManage bool     `json:"can_manage"`
		Settings  settings `json:"settings"`
	}
	got := readResponse[metadata](t, sendJSON(t, client, "GET", base+settingsRoute, ""), 200)
	if !got.Open || !got.CanManage || got.Settings.Auto == nil || *got.Settings.Auto {
		t.Fatalf("custom settings metadata = %+v", got)
	}
	want := settings{"100663296", "1024", "4096", "20", "interval", "2097152", got.Settings.Auto, "size_tiered"}
	if got.Settings != want {
		t.Fatalf("settings = %+v, want %+v", got.Settings, want)
	}
	const group = `{"name":"group","mode":"memory_persistent","profile":"balanced","settings":{"durability":"group_commit"}}`
	_ = readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+databases, group), 201)
	groupEntry, err := s.registry.Lookup("group")
	check(t, err)
	if groupEntry.Config.Storage.Durability != fastdb.DurabilityGroupCommit || groupEntry.Config.GroupCommit.MaxPendingRequests == 0 {
		t.Fatalf("group commit defaults = %+v", groupEntry.Config)
	}
	for _, body := range []string{
		`{"name":"invalid","mode":"memory","profile":"durable"}`,
		`{"name":"invalid","mode":"lsm","profile":"cache"}`,
		`{"name":"invalid","mode":"lsm","profile":"unknown"}`,
		`{"name":"invalid","mode":"lsm","settings":{"durability":""}}`,
		`{"name":"invalid","mode":"lsm","settings":{"compaction_strategy":""}}`,
		`{"name":"invalid","mode":"memory","settings":{"durability":"sync"}}`,
		`{"name":"invalid","mode":"memory_persistent","settings":{"automatic_compaction":false}}`,
		`{"name":"invalid","mode":"lsm","settings":{"max_memory_bytes":"1"}}`,
		`{"name":"invalid","mode":"lsm","settings":{"max_value_bytes":"18446744073709551616"}}`,
	} {
		assertHTTP(t, sendJSON(t, client, "POST", base+databases, body), 400, "invalid_argument")
	}
	assertHTTP(t, sendJSON(t, client, "GET", base+databases+"/invalid", ""), 404, "not_found")
}

func TestDatabaseAdminMetadataAndGuardedLifecycle(t *testing.T) {
	config, admin := authConfig(t)
	s, err := Open(config)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	client, base, _ := startTestServer(t, s)
	const databases = "/api/v1/databases"
	const member = databases + "/storage"
	entry := readResponse[apiDatabaseFixture](t, authRequest(t, client, "POST", base+databases,
		`{"name":"storage","mode":"memory_persistent","profile":"durable"}`, admin), 201)
	issue := func(name string) (id, key string) {
		result := readResponse[struct{ ID, Key string }](t, authRequest(t, client, "POST", base+"/api/v1/auth/keys", fmt.Sprintf(`{"name":%q}`, name), admin), 201)
		return result.ID, result.Key
	}
	readerID, reader := issue("reader")
	managerID, manager := issue("manager")
	_ = readResponse[map[string]any](t, authRequest(t, client, "PUT", base+member+"/permissions",
		fmt.Sprintf(`{"grants":{%q:"read",%q:"admin"}}`, readerID, managerID), admin), 200)
	metadata := func(key string, open, manage, metrics bool) {
		t.Helper()
		result := readResponse[struct {
			Open    bool `json:"open"`
			Manage  bool `json:"can_manage"`
			Metrics bool `json:"operation_metrics"`
		}](t, authRequest(t, client, "GET", base+member, "", key), 200)
		if result.Open != open || result.Manage != manage || result.Metrics != metrics {
			t.Fatalf("metadata = %+v, want open=%t manage=%t metrics=%t", result, open, manage, metrics)
		}
	}
	guarded := func(method, route, body, id, key string) *http.Response {
		t.Helper()
		request, err := http.NewRequest(method, base+route, strings.NewReader(body))
		check(t, err)
		request.Header.Set("Authorization", "Bearer "+key)
		request.Header.Set("FastDB-Database-ID", id)
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		response, err := client.Do(request)
		check(t, err)
		return response
	}
	metadata(reader, true, false, false)
	metadata(manager, true, true, false)
	assertHTTP(t, guarded("POST", member+"/close", "", entry.ID, reader), 403, "forbidden")
	const stale = "00000000000000000000000000000000"
	assertHTTP(t, guarded("POST", member+"/close", "", stale, manager), 409, "conflict")
	assertBytes(t, guarded("POST", member+"/close", "", entry.ID, manager), 204, nil)
	metadata(manager, false, true, false)
	const patch = `{"operation_metrics":true}`
	assertHTTP(t, guarded("PATCH", member, patch, stale, manager), 409, "conflict")
	_ = readResponse[apiDatabaseFixture](t, guarded("PATCH", member, patch, entry.ID, manager), 200)
	assertBytes(t, guarded("POST", member+"/open", "", entry.ID, manager), 204, nil)
	metadata(manager, true, true, true)
	assertHTTP(t, authRequest(t, client, "DELETE", base+member, fmt.Sprintf(`{"confirm_id":%q}`, entry.ID), manager), 403, "forbidden")
	assertBytes(t, authRequest(t, client, "DELETE", base+member, fmt.Sprintf(`{"confirm_id":%q}`, entry.ID), admin), 204, nil)
}
