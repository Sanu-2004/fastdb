//go:build linux

package httpapi

import (
	"fmt"
	"strings"
)

var diagnosticMetricFamilies = []databaseMetricFamily{
	{"fastdb_database_active_memtable_bytes", "gauge", "Bytes charged to the active memtable.", func(m databaseMetrics) uint64 { return uint64(m.storage.ActiveMemtableBytes) }},
	{"fastdb_database_frozen_memtable_bytes", "gauge", "Bytes charged to frozen memtables.", func(m databaseMetrics) uint64 { return uint64(m.storage.FrozenMemtableBytes) }},
	{"fastdb_database_snapshot_bytes", "gauge", "Bytes charged to native snapshots.", func(m databaseMetrics) uint64 { return uint64(m.storage.SnapshotBytes) }},
	{"fastdb_storage_compaction_workspace_bytes", "gauge", "Bytes reserved for native compaction work.", func(m databaseMetrics) uint64 { return uint64(m.storage.CompactionWorkspaceBytes) }},
	{"fastdb_storage_wal_frame_bytes_appended_total", "counter", "Bytes appended as native WAL frames.", func(m databaseMetrics) uint64 { return m.storage.Activity.WALFrameBytesAppended }},
	{"fastdb_storage_flush_output_bytes_total", "counter", "Bytes published by native flushes.", func(m databaseMetrics) uint64 { return m.storage.Activity.FlushOutputBytes }},
	{"fastdb_storage_checkpoints_published_total", "counter", "Checkpoints published on this open handle.", func(m databaseMetrics) uint64 { return m.storage.Activity.CheckpointsPublished }},
	{"fastdb_storage_checkpoint_output_bytes_total", "counter", "Bytes published by native checkpoints.", func(m databaseMetrics) uint64 { return m.storage.Activity.CheckpointOutputBytes }},
	{"fastdb_storage_compaction_input_bytes_total", "counter", "Input bytes of published compactions.", func(m databaseMetrics) uint64 { return m.storage.Activity.CompactionInputBytes }},
	{"fastdb_storage_compaction_output_bytes_total", "counter", "Output bytes of published compactions.", func(m databaseMetrics) uint64 { return m.storage.Activity.CompactionOutputBytes }},
	{"fastdb_wal_sync_calls_total", "counter", "Native WAL sync calls on this open handle.", func(m databaseMetrics) uint64 { return m.request.WALSync.Calls }},
	{"fastdb_wal_sync_errors_total", "counter", "Native WAL sync errors on this open handle.", func(m databaseMetrics) uint64 { return m.request.WALSync.Errors }},
	{"fastdb_wal_sync_timed_calls_total", "counter", "Native WAL sync calls with a duration measurement.", func(m databaseMetrics) uint64 { return m.request.WALSync.TimedCalls }},
	{"fastdb_cache_hits_total", "counter", "Native block cache hits.", func(m databaseMetrics) uint64 { return m.cache.Hits }},
	{"fastdb_cache_misses_total", "counter", "Native block cache misses.", func(m databaseMetrics) uint64 { return m.cache.Misses }},
	{"fastdb_cache_evictions_total", "counter", "Native block cache evictions.", func(m databaseMetrics) uint64 { return m.cache.Evictions }},
	{"fastdb_cache_memory_bytes", "gauge", "Bytes charged to the native block cache.", func(m databaseMetrics) uint64 { return uint64(m.cache.MemoryBytes) }},
	{"fastdb_cache_max_bytes", "gauge", "Configured native block cache byte limit.", func(m databaseMetrics) uint64 { return uint64(m.cache.MaxBytes) }},
	{"fastdb_cache_entries", "gauge", "Current native block cache entries.", func(m databaseMetrics) uint64 { return uint64(m.cache.Entries) }},
	{"fastdb_bloom_checks_total", "counter", "Native Bloom filter checks.", func(m databaseMetrics) uint64 { return m.request.Bloom.Checks }},
	{"fastdb_bloom_positives_total", "counter", "Positive native Bloom checks.", func(m databaseMetrics) uint64 { return m.request.Bloom.Positives }},
	{"fastdb_bloom_negatives_total", "counter", "Negative native Bloom checks.", func(m databaseMetrics) uint64 { return m.request.Bloom.Negatives }},
	{"fastdb_bloom_false_positives_total", "counter", "Observed native Bloom false positives.", func(m databaseMetrics) uint64 { return m.request.Bloom.FalsePositives }},
	{"fastdb_bloom_corrupt_observations_total", "counter", "Native lookups that observed a corrupt Bloom partition.", func(m databaseMetrics) uint64 { return m.request.Bloom.CorruptPartitionObservations }},
	{"fastdb_bloom_corrupt_partitions_at_open", "gauge", "Bloom partitions reported corrupt when the native handle opened.", func(m databaseMetrics) uint64 { return uint64(m.request.Bloom.CorruptPartitionsAtOpen) }},
	{"fastdb_storage_table_probes_total", "counter", "Native SSTable probes.", func(m databaseMetrics) uint64 { return m.request.TableProbes }},
}

func writeStorageDetail(out *strings.Builder, measurements []databaseMetrics) {
	out.WriteString("# HELP fastdb_wal_sync_duration_seconds_total Total measured native WAL sync duration.\n# TYPE fastdb_wal_sync_duration_seconds_total counter\n")
	for _, sample := range measurements {
		if sample.open {
			fmt.Fprintf(out, "fastdb_wal_sync_duration_seconds_total{database_id=%q} %g\n",
				sample.id, float64(sample.request.WALSync.LatencyNS)/1e9)
		}
	}
	for _, family := range []struct{ name, unit string }{{"fastdb_storage_level_files", "files"}, {"fastdb_storage_level_bytes", "bytes"}} {
		fmt.Fprintf(out, "# HELP %s Referenced SSTable %s by level.\n# TYPE %s gauge\n", family.name, family.unit, family.name)
		for _, sample := range measurements {
			for level, stats := range sample.storage.Levels {
				value := stats.Bytes
				if family.unit == "files" {
					value = uint64(stats.Files)
				}
				fmt.Fprintf(out, "%s{database_id=%q,level=\"%d\"} %d\n", family.name, sample.id, level, value)
			}
		}
	}
}
