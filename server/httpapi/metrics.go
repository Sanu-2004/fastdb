//go:build linux

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

type databaseMetrics struct {
	id      string
	open    bool
	core    fastdb.Stats
	storage fastdb.StorageStats
	request fastdb.RequestStats
	cache   fastdb.BlockCacheStats
}

type databaseMetricFamily struct {
	name, kind, help string
	value            func(databaseMetrics) uint64
}

var databaseMetricFamilies = []databaseMetricFamily{
	{"fastdb_database_open", "gauge", "Whether the database registration has an open native handle.", func(m databaseMetrics) uint64 {
		if m.open {
			return 1
		}
		return 0
	}},
	{"fastdb_database_revision", "gauge", "Current native database revision.", func(m databaseMetrics) uint64 { return m.core.Revision }},
	{"fastdb_database_memtable_records", "gauge", "Native record count in active and frozen memtables.", func(m databaseMetrics) uint64 { return uint64(m.core.RecordCount) }},
	{"fastdb_database_memory_bytes", "gauge", "Memory bytes charged to the native engine.", func(m databaseMetrics) uint64 { return uint64(m.core.MemoryBytes) }},
	{"fastdb_storage_wal_bytes", "gauge", "Bytes in manifest-referenced WAL segments.", func(m databaseMetrics) uint64 { return m.storage.WALBytes }},
	{"fastdb_storage_sstable_bytes", "gauge", "Bytes in manifest-referenced SSTables.", func(m databaseMetrics) uint64 { return m.storage.SSTableBytes }},
	{"fastdb_storage_checkpoint_bytes", "gauge", "Bytes in manifest-referenced checkpoints.", func(m databaseMetrics) uint64 { return m.storage.CheckpointBytes }},
	{"fastdb_storage_flush_files_published_total", "counter", "Files published by native flushes on this open handle.", func(m databaseMetrics) uint64 {
		return m.storage.Activity.FlushFilesPublished
	}},
	{"fastdb_storage_compaction_jobs_published_total", "counter", "Compactions published on this open handle.", func(m databaseMetrics) uint64 {
		return m.storage.Activity.CompactionJobsPublished
	}},
	{"fastdb_storage_compaction_errors_total", "counter", "Native compaction errors on this open handle.", func(m databaseMetrics) uint64 {
		return m.storage.Activity.CompactionJobErrors
	}},
}

func (s *Server) gatherDatabaseMetrics(ctx context.Context) ([]databaseMetrics, error) {
	entries, err := s.registry.List()
	if err != nil {
		return nil, err
	}
	result := make([]databaseMetrics, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		sample := databaseMetrics{id: entry.ID}
		lease, err := s.registry.AcquireByID(entry.Name, entry.ID)
		switch {
		case errors.Is(err, fastdb.Closed):
			result = append(result, sample)
			continue
		case errors.Is(err, fastdb.NotFound), errors.Is(err, fastdb.Conflict):
			// The listed registration was removed during this scrape.
			continue
		case err != nil:
			return nil, err
		}
		err = lease.WithDB(func(db *fastdb.DB) error {
			core, err := db.Stats()
			if err != nil {
				return err
			}
			storage, err := db.StorageStats()
			if err != nil {
				return err
			}
			request, err := db.RequestStats()
			if err != nil {
				return err
			}
			cache, err := db.BlockCacheStats()
			if err != nil {
				return err
			}
			sample.open, sample.core, sample.storage = true, core, storage
			sample.request, sample.cache = request, cache
			return nil
		})
		lease.Release()
		if err != nil {
			return nil, err
		}
		result = append(result, sample)
	}
	return result, ctx.Err()
}

func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	r, ok := s.authenticateRequest(w, r)
	if !ok || !requireServerAdmin(w, r) {
		return
	}
	if !databaseReadRequest(w, r) {
		return
	}
	measurements, err := s.gatherDatabaseMetrics(r.Context())
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	var out strings.Builder
	for _, families := range [][]databaseMetricFamily{databaseMetricFamilies, diagnosticMetricFamilies} {
		for _, family := range families {
			fmt.Fprintf(&out, "# HELP %s %s\n# TYPE %s %s\n", family.name, family.help, family.name, family.kind)
			for _, sample := range measurements {
				if sample.open || family.name == "fastdb_database_open" {
					fmt.Fprintf(&out, "%s{database_id=%q} %d\n", family.name, sample.id, family.value(sample))
				}
			}
		}
	}
	writeStorageDetail(&out, measurements)
	s.requestTelemetry.write(&out)
	counts := s.jobs.metricCounts()
	out.WriteString("# HELP fastdb_maintenance_jobs Retained maintenance jobs by state.\n# TYPE fastdb_maintenance_jobs gauge\n")
	for _, state := range []string{"queued", "running", "succeeded", "failed", "canceled"} {
		fmt.Fprintf(&out, "fastdb_maintenance_jobs{state=%q} %d\n", state, counts[state])
	}
	_, _ = w.Write([]byte(out.String()))
}

func (q *maintenanceQueue) metricCounts() map[string]int {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.prune(time.Now())
	counts := make(map[string]int, 5)
	for _, job := range q.jobs {
		counts[job.State]++
	}
	return counts
}
