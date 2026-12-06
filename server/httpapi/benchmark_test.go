//go:build linux

package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const (
	restBenchmarkSeed    = 73021
	restBenchmarkRecords = 32
	restBenchmarkWorkers = 2
	restBenchmarkWarmup  = 16
	restBenchmarkDB      = "/api/v1/databases/bench"
	restBenchmarkDocs    = restBenchmarkDB + "/collections/items/documents"
)

type restBenchmarkCase struct {
	Mode       string `json:"mode"`
	Durability string `json:"durability"`
	Workload   string `json:"workload"`
}

type restBenchmarkResult struct {
	restBenchmarkCase
	Seed            int           `json:"seed"`
	Workers         int           `json:"workers"`
	Records         int           `json:"records"`
	WarmupPairs     int           `json:"warmup_pairs"`
	MeasuredPairs   int           `json:"measured_pairs"`
	PayloadBytes    int           `json:"payload_bytes"`
	Config          fastdb.Config `json:"native_config"`
	ElapsedNS       int64         `json:"elapsed_ns"`
	ReadNS          []int64       `json:"read_ns"`
	WriteNS         []int64       `json:"write_ns"`
	RevisionDelta   uint64        `json:"revision_delta"`
	WALSyncs        uint64        `json:"wal_syncs"`
	WALFrameBytes   uint64        `json:"wal_frame_bytes"`
	ReferencedBytes uint64        `json:"referenced_bytes"`
	EngineBytes     uint          `json:"engine_bytes"`
	ProcessPeakRSS  int64         `json:"process_peak_rss_kib"`
	CleanReopenNS   int64         `json:"clean_reopen_ns"`
	FinalChecksum   string        `json:"final_checksum"`
	StaleStatus     int           `json:"stale_status"`
	AnonymousStatus int           `json:"anonymous_status"`
}

type restBenchmarkReply struct {
	status  int
	tag     string
	body    []byte
	elapsed int64
}

type restBenchmarkRecord struct {
	id, key, payload, tag string
	value, revision       uint64
}

type restBenchmarkFixture struct {
	restBenchmarkCase
	server              *Server
	client              *http.Client
	base, admin, writer string
	records             []restBenchmarkRecord
	config              fastdb.Config
}

func (f *restBenchmarkFixture) request(method, path, bearer, media, tag, body string) (restBenchmarkReply, error) {
	request, err := http.NewRequest(method, f.base+path, strings.NewReader(body))
	if err != nil {
		return restBenchmarkReply{}, err
	}
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	if media != "" {
		request.Header.Set("Content-Type", media)
	}
	if tag != "" {
		request.Header.Set("If-Match", tag)
	}
	start := time.Now()
	response, err := f.client.Do(request)
	if err != nil {
		return restBenchmarkReply{}, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	return restBenchmarkReply{response.StatusCode, response.Header.Get("ETag"), data, time.Since(start).Nanoseconds()}, err
}

func (r restBenchmarkReply) requireStatus(expected int) error {
	if r.status != expected {
		return fmt.Errorf("HTTP status %d, want %d: %s", r.status, expected, r.body)
	}
	return nil
}

func (f *restBenchmarkFixture) setup(t testing.TB, method, path, bearer, media, body string, status int) restBenchmarkReply {
	t.Helper()
	reply, err := f.request(method, path, bearer, media, "", body)
	check(t, err)
	check(t, reply.requireStatus(status))
	return reply
}

func (f *restBenchmarkFixture) path(record *restBenchmarkRecord) string {
	if f.Workload == "patch" {
		return restBenchmarkDocs + "/" + record.key
	}
	return restBenchmarkDB + "/kv/" + record.key
}

func (record *restBenchmarkRecord) binaryValue(value uint64) string {
	var prefix [8]byte
	binary.LittleEndian.PutUint64(prefix[:], value)
	return string(prefix[:]) + record.payload
}

func newRESTBenchmark(t testing.TB, variant restBenchmarkCase) *restBenchmarkFixture {
	t.Helper()
	config, admin := authConfig(t)
	config.Logger = slog.New(slog.DiscardHandler)
	s, err := Open(config)
	check(t, err)
	client, base, done := startTestServer(t, s)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		check(t, s.Shutdown(ctx))
		check(t, <-done)
	})
	f := &restBenchmarkFixture{restBenchmarkCase: variant, server: s, client: client, base: base, admin: admin}
	settings := fmt.Sprintf(`{"name":"bench","mode":%q,"settings":{"durability":%q}}`, variant.Mode, variant.Durability)
	f.setup(t, "POST", "/api/v1/databases", admin, "application/json", settings, 201)
	if variant.Workload == "patch" {
		f.setup(t, "POST", restBenchmarkDB+"/collections", admin, "application/json", `{"name":"items"}`, 201)
	}
	key := f.setup(t, "POST", "/api/v1/auth/keys", admin, "application/json", `{"name":"writer"}`, 201)
	var issued accessKeyFixture
	check(t, json.Unmarshal(key.body, &issued))
	f.writer = issued.Key
	f.setup(t, "PUT", restBenchmarkDB+"/permissions", admin, "application/json",
		fmt.Sprintf(`{"grants":{%q:"write"}}`, issued.ID), 200)

	f.records = make([]restBenchmarkRecord, restBenchmarkRecords)
	for i := range f.records {
		record := &f.records[i]
		record.id = fmt.Sprintf("%08x", i)
		record.key = binaryEncoding.EncodeToString([]byte(record.id))
		digest := sha256.Sum256([]byte(fmt.Sprintf("%d:%s", restBenchmarkSeed, record.id)))
		record.payload = hex.EncodeToString(digest[:])
		if variant.Workload == "patch" {
			f.setup(t, "POST", restBenchmarkDocs, f.writer, "application/json",
				fmt.Sprintf(`{"_id":%q,"value":0,"payload":%q}`, record.id, record.payload), 201)
		} else {
			f.setup(t, "PUT", f.path(record), f.writer, "application/octet-stream", record.binaryValue(0), 204)
		}
		reply := f.setup(t, "GET", f.path(record), f.writer, "", "", 200)
		record.revision, err = f.checkValue(reply, record, 0)
		check(t, err)
		record.tag = reply.tag
	}
	publish := "/checkpoints"
	if variant.Mode == "lsm" {
		publish = "/flush"
	}
	f.setup(t, "POST", restBenchmarkDB+publish, admin, "", "", 204)
	lease, err := s.registry.Acquire("bench")
	check(t, err)
	err = lease.WithDB(func(db *fastdb.DB) error {
		f.config, err = db.Config()
		return err
	})
	lease.Release()
	check(t, err)
	if f.config.Storage.Durability != walDurabilities[variant.Durability] {
		t.Fatal("unexpected benchmark durability")
	}
	return f
}

func (f *restBenchmarkFixture) checkValue(reply restBenchmarkReply, record *restBenchmarkRecord, expected uint64) (uint64, error) {
	if f.Workload == "kv" {
		if string(reply.body) != record.binaryValue(expected) {
			return 0, fmt.Errorf("unexpected binary value for %s", record.id)
		}
		value, err := strconv.Unquote(reply.tag)
		if err != nil {
			return 0, err
		}
		return parseDecimal(value)
	}
	var item struct {
		Revision string
		Document struct {
			ID      string `json:"_id"`
			Value   uint64
			Payload string
		}
	}
	if err := json.Unmarshal(reply.body, &item); err != nil {
		return 0, err
	}
	tag, err := decodeDocumentMatch(reply.tag)
	if err != nil || item.Revision != strconv.FormatUint(tag.revision, 10) || item.Document.ID != record.id ||
		item.Document.Value != expected || item.Document.Payload != record.payload {
		return 0, fmt.Errorf("unexpected document value or revision for %s", record.id)
	}
	return tag.revision, nil
}

func (f *restBenchmarkFixture) mutate(record *restBenchmarkRecord, tag string, revision uint64) (restBenchmarkReply, error) {
	if f.Workload == "patch" {
		return f.request("PATCH", f.path(record), f.writer, "application/json", tag, `{"update":{"$inc":{"/value":1}}}`)
	}
	body := fmt.Sprintf(`{"key":%q,"expected_revision":%q,"value":%q}`, record.key,
		strconv.FormatUint(revision, 10), binaryEncoding.EncodeToString([]byte(record.binaryValue(record.value+1))))
	return f.request("POST", restBenchmarkDB+"/kv/compare-and-swap", f.writer, "application/json", "", body)
}

func (f *restBenchmarkFixture) pair(record *restBenchmarkRecord) (int64, int64, error) {
	read, err := f.request("GET", f.path(record), f.writer, "", "", "")
	if err != nil {
		return 0, 0, err
	}
	if err := read.requireStatus(200); err != nil {
		return 0, 0, err
	}
	revision, err := f.checkValue(read, record, record.value)
	if err != nil || revision != record.revision || read.tag != record.tag {
		return 0, 0, fmt.Errorf("GET changed known value or revision for %s: %v", record.id, err)
	}
	write, err := f.mutate(record, read.tag, revision)
	if err != nil {
		return 0, 0, err
	}
	if err := write.requireStatus(200); err != nil {
		return 0, 0, err
	}
	var next uint64
	if f.Workload == "patch" {
		next, err = f.checkValue(write, record, record.value+1)
	} else {
		var updated struct{ Revision string }
		if err = json.Unmarshal(write.body, &updated); err == nil {
			next, err = parseDecimal(updated.Revision)
		}
		write.tag = strconv.Quote(updated.Revision)
	}
	if err != nil || next <= revision || write.tag == read.tag {
		return 0, 0, fmt.Errorf("write did not advance revision for %s: %v", record.id, err)
	}
	record.value++
	record.revision, record.tag = next, write.tag
	return read.elapsed, write.elapsed, nil
}

func (f *restBenchmarkFixture) runPairs(readNS, writeNS []int64) error {
	var workers sync.WaitGroup
	var errors [restBenchmarkWorkers]error
	for worker := range restBenchmarkWorkers {
		workers.Go(func() {
			for i := worker; i < len(readNS); i += restBenchmarkWorkers {
				// The workers have disjoint, deterministic record sets.
				slot := i % restBenchmarkRecords
				readNS[i], writeNS[i], errors[worker] = f.pair(&f.records[slot])
				if errors[worker] != nil {
					return
				}
			}
		})
	}
	workers.Wait()
	for _, err := range errors {
		if err != nil {
			return err
		}
	}
	return nil
}

type restBenchmarkStats struct {
	fastdb.Stats
	storage fastdb.StorageStats
	sync    fastdb.WALSyncStats
}

func (f *restBenchmarkFixture) stats(t testing.TB) restBenchmarkStats {
	t.Helper()
	var sample restBenchmarkStats
	lease, err := f.server.registry.Acquire("bench")
	check(t, err)
	defer lease.Release()
	check(t, lease.WithDB(func(db *fastdb.DB) error {
		var err error
		if sample.Stats, err = db.Stats(); err != nil {
			return err
		}
		if sample.storage, err = db.StorageStats(); err != nil {
			return err
		}
		requests, err := db.RequestStats()
		sample.sync = requests.WALSync
		return err
	}))
	return sample
}

func (f *restBenchmarkFixture) measure(t testing.TB, pairs int, begin, end func()) restBenchmarkResult {
	t.Helper()
	result := restBenchmarkResult{restBenchmarkCase: f.restBenchmarkCase, Seed: restBenchmarkSeed,
		Workers: restBenchmarkWorkers, Records: restBenchmarkRecords, WarmupPairs: restBenchmarkWarmup,
		MeasuredPairs: pairs, PayloadBytes: len(f.records[0].payload), Config: f.config,
		ReadNS: make([]int64, pairs), WriteNS: make([]int64, pairs)}
	first := &f.records[0]
	result.AnonymousStatus = f.setup(t, "GET", f.path(first), "", "", "", 401).status
	check(t, f.runPairs(make([]int64, restBenchmarkWarmup), make([]int64, restBenchmarkWarmup)))
	before := f.stats(t)
	if f.Mode == "lsm" && before.storage.SSTableFiles == 0 ||
		f.Mode == "memory_persistent" && before.storage.CheckpointFiles == 0 {
		t.Fatal("benchmark preload was not published")
	}
	staleTag, staleRevision := first.tag, first.revision
	if begin != nil {
		begin()
	}
	start := time.Now()
	err := f.runPairs(result.ReadNS, result.WriteNS)
	result.ElapsedNS = time.Since(start).Nanoseconds()
	if end != nil {
		end()
	}
	check(t, err)
	after := f.stats(t)
	result.RevisionDelta = after.Revision - before.Revision
	result.WALSyncs = after.sync.Calls - before.sync.Calls
	result.WALFrameBytes = after.storage.Activity.WALFrameBytesAppended - before.storage.Activity.WALFrameBytesAppended
	result.EngineBytes = after.MemoryBytes
	result.ReferencedBytes = after.storage.WALBytes + after.storage.CheckpointBytes + after.storage.SSTableBytes
	if result.RevisionDelta != uint64(pairs) || result.WALSyncs == 0 || after.sync.Errors != before.sync.Errors {
		t.Fatal("benchmark writes, revisions and WAL sync counters disagree")
	}
	stale, err := f.mutate(first, staleTag, staleRevision)
	check(t, err)
	expected := http.StatusConflict
	if f.Workload == "patch" {
		expected = http.StatusPreconditionFailed
	}
	check(t, stale.requireStatus(expected))
	result.StaleStatus = stale.status
	if f.stats(t).Revision != after.Revision {
		t.Fatal("stale write advanced the database revision")
	}
	f.setup(t, "POST", restBenchmarkDB+"/close", f.admin, "", "", 204)
	reopen := f.setup(t, "POST", restBenchmarkDB+"/open", f.admin, "", "", 204)
	result.CleanReopenNS = reopen.elapsed
	checksum := sha256.New()
	for i := range f.records {
		record := &f.records[i]
		reply := f.setup(t, "GET", f.path(record), f.writer, "", "", 200)
		revision, err := f.checkValue(reply, record, record.value)
		check(t, err)
		if revision != record.revision {
			t.Fatalf("record %s recovered revision %d, want %d", record.id, revision, record.revision)
		}
		fmt.Fprint(checksum, record.id, record.binaryValue(record.value))
	}
	if f.stats(t).Revision != after.Revision {
		t.Fatal("database revision changed on reopen")
	}
	result.FinalChecksum = hex.EncodeToString(checksum.Sum(nil))
	var usage syscall.Rusage
	check(t, syscall.Getrusage(syscall.RUSAGE_SELF, &usage))
	result.ProcessPeakRSS = usage.Maxrss
	return result
}

func BenchmarkAuthenticatedREST(b *testing.B) {
	for _, mode := range []string{"memory_persistent", "lsm"} {
		for _, workload := range []string{"kv", "patch"} {
			for _, durability := range []string{"sync", "group_commit"} {
				b.Run(mode+"/"+workload+"/"+durability, func(b *testing.B) {
					b.StopTimer()
					if b.N > 10000 {
						b.Skip("use an operation limit such as -benchtime=256x")
					}
					fixture := newRESTBenchmark(b, restBenchmarkCase{mode, durability, workload})
					result := fixture.measure(b, b.N, func() { b.ResetTimer(); b.StartTimer() }, b.StopTimer)
					b.ReportMetric(float64(2*b.N)*1e9/float64(result.ElapsedNS), "requests/s")
					if b.N > 1 {
						encoded, err := json.Marshal(result)
						check(b, err)
						fmt.Printf("FASTDB_BENCHMARK_JSON %s\n", encoded)
					}
				})
			}
		}
	}
}
