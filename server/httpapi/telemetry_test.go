//go:build linux

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestMetricsNativeWALCacheBloomAndLevels(t *testing.T) {
	s, _ := openTestServer(t, 0)
	profile := fastdb.ProfileReadOptimized
	options := fastdb.Options{Mode: fastdb.LSM, Profile: &profile}
	config, err := fastdb.ResolveOptions(fastdb.Options{Mode: fastdb.LSM, Path: ".", Profile: &profile})
	check(t, err)
	config.OperationMetrics = true
	options.Profile, options.Config = nil, &config
	entry, err := s.registry.Create("store", options)
	check(t, err)
	client, base, _ := startTestServer(t, s)
	db := base + "/api/v1/databases/store"
	assertBytes(t, octets(t, client, "PUT", db+"/kv/YQ", []byte("one")), 204, nil)
	assertBytes(t, octets(t, client, "PUT", db+"/kv/Yw", []byte("three")), 204, nil)
	assertBytes(t, sendJSON(t, client, "POST", db+"/flush", ""), 204, nil)
	assertBytes(t, octets(t, client, "GET", db+"/kv/YQ", nil), 200, []byte("one"))
	assertBytes(t, octets(t, client, "GET", db+"/kv/YQ", nil), 200, []byte("one"))
	assertHTTP(t, octets(t, client, "GET", db+"/kv/Yg", nil), 404, "not_found")
	lease, err := s.registry.Acquire("store")
	check(t, err)
	var request fastdb.RequestStats
	var cache fastdb.BlockCacheStats
	var storage fastdb.StorageStats
	err = lease.WithDB(func(db *fastdb.DB) error {
		var err error
		request, err = db.RequestStats()
		if err != nil {
			return err
		}
		cache, err = db.BlockCacheStats()
		if err != nil {
			return err
		}
		storage, err = db.StorageStats()
		return err
	})
	lease.Release()
	check(t, err)
	if request.WALSync.Calls == 0 || request.Bloom.Checks == 0 ||
		cache.Hits == 0 || cache.Misses == 0 || len(storage.Levels) == 0 || storage.Levels[0].Files == 0 {
		t.Fatalf("fixture did not produce measurements: WAL %+v, Bloom %+v, cache %+v, storage %+v",
			request.WALSync, request.Bloom, cache, storage)
	}
	response := sendJSON(t, client, "GET", base+"/metrics", "")
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	check(t, err)
	if response.StatusCode != 200 {
		t.Fatalf("scrape returned %d: %s", response.StatusCode, body)
	}
	label := fmt.Sprintf(`{database_id=%q}`, entry.ID)
	for _, sample := range []struct {
		series string
		value  uint64
	}{
		{"fastdb_wal_sync_calls_total" + label, request.WALSync.Calls},
		{"fastdb_wal_sync_errors_total" + label, request.WALSync.Errors},
		{"fastdb_wal_sync_timed_calls_total" + label, request.WALSync.TimedCalls},
		{"fastdb_cache_hits_total" + label, cache.Hits},
		{"fastdb_cache_misses_total" + label, cache.Misses},
		{"fastdb_cache_memory_bytes" + label, uint64(cache.MemoryBytes)},
		{"fastdb_bloom_checks_total" + label, request.Bloom.Checks},
		{"fastdb_bloom_positives_total" + label, request.Bloom.Positives},
		{"fastdb_bloom_negatives_total" + label, request.Bloom.Negatives},
		{"fastdb_storage_wal_frame_bytes_appended_total" + label, storage.Activity.WALFrameBytesAppended},
	} {
		if _, ok := findMetric(string(body), sample.series); !ok {
			t.Errorf("missing series %s", sample.series)
		} else if value, _ := findMetric(string(body), sample.series); value != decimal(sample.value) {
			t.Errorf("series %s = %s, native measurement = %d", sample.series, value, sample.value)
		}
	}
	for level, stats := range storage.Levels {
		label := fmt.Sprintf(`{database_id=%q,level="%d"}`, entry.ID, level)
		files, _ := findMetric(string(body), "fastdb_storage_level_files"+label)
		size, _ := findMetric(string(body), "fastdb_storage_level_bytes"+label)
		if files != decimal(uint64(stats.Files)) || size != decimal(stats.Bytes) {
			t.Errorf("level %d = %s files and %s bytes, want %+v", level, files, size, stats)
		}
	}
	latency, _ := findMetric(string(body), "fastdb_wal_sync_duration_seconds_total"+label)
	got, err := strconv.ParseFloat(latency, 64)
	check(t, err)
	if got != float64(request.WALSync.LatencyNS)/1e9 {
		t.Fatalf("WAL latency seconds = %v, want %d nanoseconds", got, request.WALSync.LatencyNS)
	}
}

func findMetric(body, series string) (string, bool) {
	for line := range strings.SplitSeq(body, "\n") {
		name, value, ok := strings.Cut(line, " ")
		if ok && name == series {
			return value, true
		}
	}
	return "", false
}

func TestRequestMetricsAndRedactedLogs(t *testing.T) {
	config, admin := authConfig(t)
	var logs bytes.Buffer
	config.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	s, err := Open(config)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	_, err = s.registry.Create("private-database", fastdb.Options{Mode: fastdb.Memory})
	check(t, err)
	request := func(method, path, value string, authorized bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(value))
		if authorized {
			r.Header.Set("Authorization", "Bearer "+admin)
		}
		if value != "" {
			r.Header.Set("Content-Type", "application/octet-stream")
		}
		rec := httptest.NewRecorder()
		s.http.Handler.ServeHTTP(rec, r)
		return rec
	}
	const record = "/api/v1/databases/private-database/kv/cHJpdmF0ZS1rZXk"
	assertBytes(t, request(http.MethodPut, record, "private-body", true).Result(), 204, nil)
	assertBytes(t, request("GET", record, "", true).Result(), 200, []byte("private-body"))
	assertBytes(t, request("DELETE", record, "", true).Result(), 204, nil)
	assertHTTP(t, request("GET", record, "", true).Result(), 404, "not_found")
	assertHTTP(t, request("GET", record+"?password=private-query", "", false).Result(), 401, "unauthorized")
	assertHTTP(t, request("PRIVATE-METHOD", "/private-route", "", true).Result(), 404, "not_found")
	s.http.ErrorLog.Print("private-transport-error")
	resp := request("GET", "/metrics", "", true)
	if resp.Code != 200 {
		t.Fatalf("scrape returned %d", resp.Code)
	}
	body := resp.Body.String()
	const route = "/api/v1/databases/{db}/kv/{key}"
	for _, result := range []struct{ method, class string }{{"PUT", "2xx"}, {"GET", "2xx"}, {"GET", "4xx"}, {"DELETE", "2xx"}} {
		label := fmt.Sprintf(`route=%q,method=%q,status_class=%q`, route, result.method, result.class)
		count, _ := findMetric(body, "fastdb_http_request_duration_seconds_count{"+label+"}")
		total, _ := findMetric(body, "fastdb_http_requests_total{"+label+"}")
		bucket, _ := findMetric(body, `fastdb_http_request_duration_seconds_bucket{`+label+`,le="+Inf"}`)
		sum, _ := findMetric(body, "fastdb_http_request_duration_seconds_sum{"+label+"}")
		seconds, err := strconv.ParseFloat(sum, 64)
		if count != "1" || total != "1" || bucket != "1" || err != nil || seconds <= 0 {
			t.Errorf("unexpected HTTP samples for %s: count %q total %q bucket %q sum %q", label, count, total, bucket, sum)
		}
	}
	for _, secret := range []string{"private-database", "cHJpdmF0ZS1rZXk", "private-body", "private-query",
		"PRIVATE-METHOD", "private-route", "private-transport-error", admin, "192.0.2.1"} {
		if strings.Contains(body, secret) || strings.Contains(logs.String(), secret) {
			t.Fatalf("request telemetry leaked a fixture value")
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(logs.Bytes()))
	found, redactedTransport := false, false
	for decoder.More() {
		var line struct {
			Message       string `json:"msg"`
			Route, Method string
			Status        int
			Duration      int64 `json:"duration_ns"`
		}
		check(t, decoder.Decode(&line))
		found = found || (line.Route == route && line.Method == "PUT" && line.Status == 204 && line.Duration > 0)
		redactedTransport = redactedTransport || line.Message == "HTTP transport error"
	}
	if !found || !redactedTransport {
		t.Fatal("missing structured request or transport log")
	}
}
