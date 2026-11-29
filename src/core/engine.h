#ifndef FASTDB_ENGINE_H
#define FASTDB_ENGINE_H

#include "memtable.h"
#include "fs.h"
#include <pthread.h>

struct FastDBOptions {
    FastDBLimits limits;
    FastDBMode mode;
    char *path;
    FastDBPersistentOptions storage;
    FastDBGroupCommitOptions group_commit;
    FastDBCompactionOptions compaction;
    FastDBCompactionStrategy compaction_strategy;
    size_t flush_threshold;
    size_t arena_chunk_bytes;
    size_t block_cache_bytes;
    uint32_t sync_interval_ms;
    bool partitioned_sstables;
    bool operation_metrics;
    uint8_t sstable_codec;
    FastDBEvictionPolicy eviction_policy;
    size_t max_live_bytes;
};

typedef struct FDBDisk FDBDisk;
typedef struct FDBOperationMetrics {
    pthread_mutex_t mutex;
    FastDBOperationStats get;
    FastDBOperationStats put;
    FastDBOperationStats delete_key;
} FDBOperationMetrics;
/* Internal budget helper shared with native resource tests. */
size_t fdb_disk_compaction_fan_in(size_t max_open_files, size_t configured_max);

typedef struct FDBBackgroundFlush {
    FDBTree frozen;
    pthread_cond_t condition;
    pthread_t worker;
    size_t threshold;
    size_t waiters;
    uint64_t frozen_sequence;
    FastDBStatus error;
    FastDBStatus compaction_error;
    bool compaction_pending;
    bool compaction_running;
    bool stopping;
} FDBBackgroundFlush;

struct FastDB {
    pthread_mutex_t mutex;
    FastDBLimits limits;
    FDBTree tree;
    uint64_t sequence;
    size_t iterator_bytes;
    size_t iterator_count;
    size_t snapshot_bytes;
    FDBDisk *disk;
    size_t reserved_bytes; /* Persistent workspace or the optional memory cache state. */
    FDBBackgroundFlush *flush;
    FDBOperationMetrics *operations;
};

typedef struct FDBScanRow {
    FastDBSlice key;
    FastDBSlice value;
    uint64_t sequence;
} FDBScanRow;

struct FastDBIterator {
    FastDB *db;
    size_t bytes;
    size_t count;
    size_t cursor;
    bool more;
    FDBScanRow rows[];
};

FastDBStatus fdb_validate_key(const FastDBLimits *limits, FastDBSlice key);
FastDBStatus fdb_validate_range(const FastDBLimits *limits, const FastDBRange *range);
size_t fdb_memory_bytes(const FastDB *db);
FastDBStatus fdb_open_with_fs(const FastDBOptions *options, const FDBFs *fs, FastDB **out);

#endif
