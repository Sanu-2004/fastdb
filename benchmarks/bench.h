#ifndef FASTDB_BENCH_H
#define FASTDB_BENCH_H

#include "fastdb/fastdb.h"

typedef enum Workload { SEQUENTIAL, RANDOM, HOT_KEY, NEGATIVE, MIXED } Workload;
typedef enum Format { TEXT, JSON, CSV } Format;
typedef enum Compaction { LEVELED, SIZE_TIERED, DISABLED } Compaction;

typedef struct Settings {
    uint64_t operations, records, threads, warmup, duration_ms, seed;
    uint64_t key_bytes, value_bytes, read_percent, memory_bytes;
    uint64_t block_bytes, bloom_bits, cache_bytes, flush_bytes, level0_trigger;
    FastDBMode mode;
    FastDBDurability durability;
    Workload workload;
    Format format;
    Compaction compaction;
} Settings;

typedef struct Report {
    uint64_t operations, reads, writes, misses, busy_retries, workload_checksum;
    uint64_t elapsed_ns, load_ns, warmup_ns, maintenance_ns, recovery_ns, compaction_ns;
    uint64_t p50_ns, p95_ns, p99_ns, max_ns, read_max_ns, write_max_ns;
    uint64_t peak_rss_kib, engine_bytes, sstable_bytes, checkpoint_bytes, wal_bytes;
    uint64_t logical_write_bytes, wal_frame_bytes, flush_bytes, checkpoint_written_bytes;
    uint64_t compaction_output_bytes, compaction_input_bytes, compaction_jobs, manual_compaction_bytes;
    uint64_t table_probes, bloom_negatives, bloom_positives, bloom_false_positives;
    uint64_t cache_hits, cache_misses, wal_syncs;
} Report;

void bench_usage(void);
bool bench_parse(int argc, char **argv, Settings *settings);
bool bench_print(const Settings *settings, const Report *report);

#endif
