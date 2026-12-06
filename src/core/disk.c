#include "disk.h"
#include "compaction.h"
#include "flush.h"
#include "foreground.h"
#include "interval_sync.h"
#include "recovery.h"
#include "sstable_format.h"

#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>
#include <stdatomic.h>
#include <string.h>

struct FDBDisk {
    FDBForeground foreground;
    _Atomic uint64_t table_probes;
    _Atomic uint64_t bloom_positives;
    _Atomic uint64_t bloom_negatives;
    _Atomic uint64_t bloom_false_positives;
    _Atomic uint64_t bloom_corrupt_observations;
    size_t compaction_bytes;
    FDBBlockCache *block_cache;
    FDBIntervalSync *interval_sync;
    FDBGroupCommit *group_commit;
    size_t arena_chunk_bytes;
    size_t active_key_bytes;
    size_t frozen_key_bytes;
    FDBDirectory dir;
    FDBWalSet log;
    FDBSSTLimits table;
    FDBManifestLimits manifest;
    FDBWalLimits wal;
    FastDBMode mode;
    FastDBDurability durability;
    size_t checkpoint_wal_segments;
    FastDBCompactionOptions compaction;
    FDBCompactionPolicy policy;
    size_t reader_bytes;
    size_t writer_bytes;
    size_t table_workspace;
    bool compaction_cleanup_needed;
    bool compaction_flush_allowed;
    uint64_t min_free_bytes;
    size_t max_open_files;
};

static const FastDBPersistentOptions defaults = {
    .durability = FASTDB_DURABILITY_SYNC,
    .max_wal_segment_bytes = UINT64_C(64) * 1024 * 1024,
    .max_wal_frame_bytes = 32 * 1024 * 1024,
    .target_block_bytes = 16 * 1024,
    .max_index_bytes = 1024 * 1024,
    .max_filter_bytes = 256 * 1024,
    .max_catalog_files = 128,
    .max_catalog_bytes = 512 * 1024,
    .bloom_bits_per_key = 10,
    .min_free_bytes = 0,
    .max_open_files = 256,
};

enum { DEFAULT_SYNC_INTERVAL_MS = 100 };

static uint32_t configured_interval(const FastDBOptions *options)
{
    return options->sync_interval_ms == 0 ? DEFAULT_SYNC_INTERVAL_MS : options->sync_interval_ms;
}

static size_t configured_checkpoint_segments(const FastDBPersistentOptions *storage)
{
    if (storage->checkpoint_wal_segments != 0)
        return storage->checkpoint_wal_segments;
    return storage->max_catalog_files <= 8 ? storage->max_catalog_files - 1 : 8;
}

void fastdb_persistent_options_default(FastDBPersistentOptions *options)
{
    if (options != NULL)
        *options = defaults;
}

void fastdb_compaction_options_default(FastDBCompactionOptions *options)
{
    if (options != NULL) {
        *options = (FastDBCompactionOptions){
            .enabled = true,
            .max_levels = 7,
            .level0_file_trigger = 4,
            .level1_bytes = UINT64_C(256) * 1024 * 1024,
            .level_multiplier = 10,
            .max_merge_inputs = 8,
            .target_file_bytes = UINT64_C(64) * 1024 * 1024,
        };
    }
}

/* Catalog edits can retain the current view, the replacement, and a checked disk image. */
static bool catalog_budget(const FDBManifestLimits *limits, size_t *bytes)
{
    size_t one;
    if (limits->max_files > SIZE_MAX / sizeof(FDBManifestEntry) ||
        !fdb_add_size(limits->max_bytes, limits->max_files * sizeof(FDBManifestEntry), &one) ||
        one > SIZE_MAX / 3)
        return false;
    *bytes = 3 * one;
    return true;
}

static size_t compaction_history_capacity(const FDBDisk *disk)
{
    return disk->policy.max_inputs < disk->manifest.max_files ?
           disk->policy.max_inputs : disk->manifest.max_files;
}

static FastDBStatus settings(const FastDBOptions *options, FDBDisk *disk, size_t *workspace)
{
    const FastDBPersistentOptions *storage = &options->storage;
    const FastDBLimits *limits = &options->limits;
    size_t record, block;
    /* WAL rotation can hold the directory, lock, two WALs and temporary manifest. */
    size_t minimum_open_files = options->mode == FASTDB_MODE_LSM ? 10 : 5;
    if ((storage->durability != FASTDB_DURABILITY_SYNC &&
         storage->durability != FASTDB_DURABILITY_ASYNC &&
         storage->durability != FASTDB_DURABILITY_INTERVAL &&
         storage->durability != FASTDB_DURABILITY_GROUP_COMMIT) ||
        (storage->durability != FASTDB_DURABILITY_INTERVAL && options->sync_interval_ms != 0) ||
        storage->max_catalog_files < 2 ||
        storage->max_open_files < minimum_open_files ||
        storage->checkpoint_wal_segments >= storage->max_catalog_files ||
        (options->mode == FASTDB_MODE_LSM && storage->checkpoint_wal_segments != 0))
        return FASTDB_INVALID_ARGUMENT;
    if (!fdb_add_size(FDB_RECORD_HEADER_BYTES, limits->max_key_bytes, &record) ||
        !fdb_add_size(record, limits->max_value_bytes, &record) ||
        !fdb_add_size(record, SST_BLOCK_HEADER_BYTES + SST_OFFSET_BYTES, &block) ||
        storage->max_wal_frame_bytes < FDB_WAL_FRAME_BYTES ||
        record > storage->max_wal_frame_bytes - FDB_WAL_FRAME_BYTES)
        return FASTDB_INVALID_ARGUMENT;
    if (block < storage->target_block_bytes)
        block = storage->target_block_bytes;
    disk->wal = (FDBWalLimits){
        limits->max_key_bytes, limits->max_value_bytes, limits->max_batch_operations,
        storage->max_wal_frame_bytes, storage->max_wal_segment_bytes,
    };
    disk->table = (FDBSSTLimits){
        limits->max_key_bytes, limits->max_value_bytes, storage->target_block_bytes, block,
        storage->max_index_bytes, storage->max_filter_bytes, storage->bloom_bits_per_key,
        options->partitioned_sstables, options->sstable_codec,
    };
    disk->compaction = options->compaction;
    disk->policy = (FDBCompactionPolicy){
        disk->compaction.max_levels, disk->compaction.level0_file_trigger,
        disk->compaction.level1_bytes, disk->compaction.level_multiplier,
        disk->compaction.max_merge_inputs, options->compaction_strategy,
    };
    if (options->mode == FASTDB_MODE_LSM &&
        (!fdb_compaction_policy_valid(&disk->policy) || disk->compaction.target_file_bytes == 0))
        return FASTDB_INVALID_ARGUMENT;
    disk->manifest = (FDBManifestLimits){
        storage->max_catalog_files, storage->max_catalog_bytes, limits->max_key_bytes,
        options->mode == FASTDB_MODE_LSM ? disk->policy.levels : 7,
    };
    disk->mode = options->mode;
    disk->arena_chunk_bytes = options->arena_chunk_bytes;
    disk->durability = storage->durability;
    disk->min_free_bytes = storage->min_free_bytes;
    disk->max_open_files = storage->max_open_files;
    disk->checkpoint_wal_segments = options->mode == FASTDB_MODE_MEMORY_PERSISTENT ?
                                    configured_checkpoint_segments(storage) : 0;
    size_t bound_keys;
    if (!fdb_wal_valid_limits(&disk->wal) || !fdb_sst_valid_limits(&disk->table) ||
        !fdb_manifest_valid_limits(&disk->manifest) ||
        !fdb_add_size(limits->max_key_bytes, limits->max_key_bytes, &bound_keys) ||
        !fdb_manifest_can_fit(&disk->manifest, 2, bound_keys) ||
        !fdb_sst_tree_fits(&disk->table, 1, limits->max_key_bytes))
        return FASTDB_INVALID_ARGUMENT;
    size_t writer, reader, catalog;
    if (!fdb_sst_writer_budget(&disk->table, &writer) ||
        !fdb_sst_reader_budget(&disk->table, &reader) ||
        !catalog_budget(&disk->manifest, &catalog) ||
        !fdb_add_size(sizeof(*disk), catalog, workspace))
        return FASTDB_INVALID_ARGUMENT;
    if (disk->mode == FASTDB_MODE_LSM &&
        !fdb_add_size(*workspace, compaction_history_capacity(disk) * sizeof(uint64_t), workspace))
        return FASTDB_INVALID_ARGUMENT;
    if (options->operation_metrics && !fdb_add_size(*workspace, sizeof(FDBOperationMetrics), workspace))
        return FASTDB_INVALID_ARGUMENT;
    disk->reader_bytes = reader;
    disk->writer_bytes = writer;
    disk->table_workspace = writer > reader ? writer : reader;
    if (options->flush_threshold != 0 &&
        (options->mode != FASTDB_MODE_LSM || !fdb_add_size(reader, writer, &disk->table_workspace) ||
         !fdb_add_size(*workspace, sizeof(FDBBackgroundFlush), workspace)))
        return FASTDB_INVALID_ARGUMENT;
    if (!fdb_add_size(*workspace, disk->table_workspace, workspace))
        return FASTDB_INVALID_ARGUMENT;
    if (options->block_cache_bytes != 0 &&
        (options->mode != FASTDB_MODE_LSM ||
         !fdb_block_cache_valid_limit(options->block_cache_bytes) ||
         !fdb_add_size(*workspace, options->block_cache_bytes, workspace)))
        return FASTDB_INVALID_ARGUMENT;
    if (storage->durability == FASTDB_DURABILITY_INTERVAL &&
        !fdb_add_size(*workspace, fdb_interval_sync_workspace(), workspace))
        return FASTDB_INVALID_ARGUMENT;
    if (storage->durability == FASTDB_DURABILITY_GROUP_COMMIT &&
        (!fdb_group_commit_valid(&options->group_commit) ||
         !fdb_add_size(*workspace, fdb_group_commit_workspace(), workspace)))
        return FASTDB_INVALID_ARGUMENT;
    size_t smallest_node;
    size_t available = limits->max_memory_bytes - sizeof(FastDB);
    if (!fdb_node_size((FastDBSlice){.size = 1}, (FastDBSlice){0}, &smallest_node) ||
        *workspace > available || options->flush_threshold > available - *workspace)
        return FASTDB_INVALID_ARGUMENT;
    if (options->arena_chunk_bytes != 0) {
        size_t payload = 0;
        if (options->mode != FASTDB_MODE_LSM || !fdb_arena_count_node(smallest_node, &payload))
            return FASTDB_INVALID_ARGUMENT;
        if (payload < options->arena_chunk_bytes)
            payload = options->arena_chunk_bytes;
        if (!fdb_arena_chunk_size(payload, &smallest_node))
            return FASTDB_INVALID_ARGUMENT;
    }
    const size_t minimum_frame = FDB_WAL_FRAME_BYTES + FDB_RECORD_HEADER_BYTES + 1;
    if (available - *workspace < minimum_frame ||
        smallest_node > available - *workspace - minimum_frame)
        return FASTDB_INVALID_ARGUMENT;
    return FASTDB_OK;
}

FastDBStatus fdb_disk_validate(const FastDBOptions *options)
{
    FDBDisk disk;
    size_t workspace;
    return settings(options, &disk, &workspace);
}

void fdb_disk_options_config(const FastDBOptions *options, FastDBConfig *out)
{
    out->storage = options->storage;
    out->compression = (FastDBCompression)options->sstable_codec;
    out->partitioned_sstables = options->partitioned_sstables;
    if (out->storage.durability == FASTDB_DURABILITY_INTERVAL)
        out->wal_interval_ms = configured_interval(options);
    if (out->storage.durability == FASTDB_DURABILITY_GROUP_COMMIT)
        out->group_commit = options->group_commit;
    if (options->mode == FASTDB_MODE_MEMORY_PERSISTENT)
        out->storage.checkpoint_wal_segments = configured_checkpoint_segments(&options->storage);
    if (options->mode == FASTDB_MODE_LSM) {
        out->compaction = options->compaction;
        out->compaction_strategy = options->compaction_strategy;
        out->flush_threshold_bytes = options->flush_threshold;
        out->arena_chunk_bytes = options->arena_chunk_bytes;
        out->block_cache_bytes = options->block_cache_bytes;
    }
}

void fdb_disk_config(const FDBDisk *disk, FastDBConfig *out)
{
    out->mode = disk->mode;
    out->storage = (FastDBPersistentOptions){
        .durability = disk->durability,
        .max_wal_segment_bytes = disk->wal.max_segment_bytes,
        .max_wal_frame_bytes = disk->wal.max_frame_bytes,
        .target_block_bytes = disk->table.target_block_bytes,
        .max_index_bytes = disk->table.max_index_bytes,
        .max_filter_bytes = disk->table.max_filter_bytes,
        .max_catalog_files = disk->manifest.max_files,
        .max_catalog_bytes = disk->manifest.max_bytes,
        .bloom_bits_per_key = disk->table.bloom_bits_per_key,
        .checkpoint_wal_segments = disk->checkpoint_wal_segments,
        .min_free_bytes = disk->min_free_bytes,
        .max_open_files = disk->max_open_files,
    };
    out->compression = (FastDBCompression)disk->table.codec;
    out->partitioned_sstables = disk->table.partitioned;
    out->wal_interval_ms = fdb_interval_sync_milliseconds(disk->interval_sync);
    out->group_commit = fdb_group_commit_settings(disk->group_commit);
    if (disk->mode == FASTDB_MODE_LSM) {
        FastDBBlockCacheStats cache;
        fdb_block_cache_stats(disk->block_cache, &cache);
        out->block_cache_bytes = cache.max_bytes;
        out->compaction = disk->compaction;
        out->compaction_strategy = disk->policy.strategy;
        out->arena_chunk_bytes = disk->arena_chunk_bytes;
    }
}

size_t fdb_disk_compaction_fan_in(size_t max_open_files, size_t configured_max)
{
    /* Include overlapping WAL rotation and manifest publication during a flush. */
    const size_t reserved = 8;
    if (max_open_files <= reserved)
        return 0;
    size_t available = max_open_files - reserved;
    return configured_max < available ? configured_max : available;
}

typedef struct DirectoryContents {
    bool manifest;
    bool native_files;
    bool other;
} DirectoryContents;

static FastDBStatus classify_entry(void *context, const char *name)
{
    DirectoryContents *contents = context;
    uint64_t generation;
    if (strcmp(name, "MANIFEST") == 0)
        contents->manifest = true;
    else if (fdb_manifest_temp_generation(name, &generation)) {
        if (generation != 1)
            contents->native_files = true;
    }
    else if (strncmp(name, "wal-", 4) == 0 || strncmp(name, "sst-", 4) == 0 ||
             strncmp(name, ".sst-", 5) == 0 || strncmp(name, "chk-", 4) == 0 ||
             strncmp(name, ".chk-", 5) == 0)
        contents->native_files = true;
    else
        contents->other = true;
    return FASTDB_OK;
}

static FastDBStatus check_directory(const FDBDirectory *dir)
{
    DirectoryContents contents = {0};
    FastDBStatus status = fdb_dir_visit(dir, classify_entry, &contents);
    if (status == FASTDB_OK && !contents.manifest && !contents.native_files && contents.other)
        return FASTDB_UNSUPPORTED;
    return status;
}

static FastDBStatus ensure_manifest(FDBDisk *disk)
{
    DirectoryContents contents = {0};
    FastDBStatus status = fdb_dir_visit(&disk->dir, classify_entry, &contents);
    if (status != FASTDB_OK || contents.manifest)
        return status;
    if (contents.native_files)
        return FASTDB_CORRUPTION;
    if (contents.other)
        return FASTDB_UNSUPPORTED;
    FDBManifest manifest;
    status = fdb_manifest_new(disk->mode == FASTDB_MODE_LSM ?
                              FDB_MODE_LSM : FDB_MODE_MEMORY_PERSISTENT, &manifest);
    return status == FASTDB_OK ?
           fdb_manifest_publish(&disk->dir, &disk->manifest, 0, &manifest) : status;
}

typedef struct RecoveryWorkspace {
    FastDB *db;
    size_t flush_threshold;
} RecoveryWorkspace;

static FastDBStatus reserve_recovery_reader(void *context, size_t reader_bytes)
{
    RecoveryWorkspace *workspace = context;
    FastDB *db = workspace->db;
    FDBDisk *disk = db->disk;
    if (reader_bytes <= disk->reader_bytes)
        return FASTDB_OK;
    size_t table = reader_bytes > disk->writer_bytes ? reader_bytes : disk->writer_bytes;
    if (workspace->flush_threshold != 0 &&
        !fdb_add_size(reader_bytes, disk->writer_bytes, &table))
        return FASTDB_LIMIT_EXCEEDED;
    size_t extra = table - disk->table_workspace;
    size_t remaining = db->limits.max_memory_bytes - db->reserved_bytes - fdb_memory_bytes(db);
    if (extra > remaining || workspace->flush_threshold > remaining - extra)
        return FASTDB_LIMIT_EXCEEDED;
    db->reserved_bytes += extra;
    disk->reader_bytes = reader_bytes;
    disk->table_workspace = table;
    return FASTDB_OK;
}

FastDBStatus fdb_disk_open(FastDB *db, const FastDBOptions *options, const FDBFs *fs,
                           const FDBWalReplay *replay, FDBSSTVisit restore)
{
    FDBDisk *disk = calloc(1, sizeof(*disk));
    if (disk == NULL)
        return FASTDB_OUT_OF_MEMORY;
    atomic_init(&disk->table_probes, 0);
    atomic_init(&disk->bloom_positives, 0);
    atomic_init(&disk->bloom_negatives, 0);
    atomic_init(&disk->bloom_false_positives, 0);
    atomic_init(&disk->bloom_corrupt_observations, 0);
    FastDBStatus status = settings(options, disk, &db->reserved_bytes);
    bool foreground_ready = false;
    if (status == FASTDB_OK && disk->mode == FASTDB_MODE_LSM) {
        status = fdb_foreground_init(&disk->foreground);
        foreground_ready = status == FASTDB_OK;
    }
    if (status == FASTDB_OK)
        status = fdb_block_cache_create(options->block_cache_bytes, &disk->block_cache);
    if (status == FASTDB_OK)
        status = fdb_dir_lock_checked(options->path, fs, check_directory, &disk->dir);
    if (status != FASTDB_OK) {
        if (foreground_ready)
            fdb_foreground_destroy(&disk->foreground);
        fdb_block_cache_destroy(disk->block_cache);
        free(disk);
        return status;
    }
    db->disk = disk;
    status = ensure_manifest(disk);
    if (status == FASTDB_OK) {
        RecoveryWorkspace workspace = {db, options->flush_threshold};
        const FDBRecoveryBudget budget = {reserve_recovery_reader, &workspace};
        status = disk->mode == FASTDB_MODE_LSM ?
                 fdb_lsm_recover(&disk->dir, &disk->manifest, &disk->wal, &disk->table,
                                  &budget, replay, &disk->log) :
                 fdb_checkpoint_recover(&disk->dir, &disk->manifest, &disk->wal, &disk->table,
                                         &budget, replay, restore, &disk->log);
    }
    if (status == FASTDB_OK && disk->mode == FASTDB_MODE_LSM) {
        disk->log.last_compaction_inputs = calloc(compaction_history_capacity(disk), sizeof(uint64_t));
        if (disk->log.last_compaction_inputs == NULL) {
            status = FASTDB_OUT_OF_MEMORY;
            (void)fdb_wal_set_close(&disk->log);
        }
    }
    if (status == FASTDB_OK && disk->durability == FASTDB_DURABILITY_INTERVAL) {
        uint32_t interval = configured_interval(options);
        status = fdb_interval_sync_start(&disk->log, &db->mutex, interval, &disk->interval_sync);
        if (status != FASTDB_OK)
            (void)fdb_wal_set_close(&disk->log);
    } else if (status == FASTDB_OK && disk->durability == FASTDB_DURABILITY_GROUP_COMMIT) {
        status = fdb_group_commit_start(db, &options->group_commit, &disk->group_commit);
        if (status != FASTDB_OK)
            (void)fdb_wal_set_close(&disk->log);
    }
    if (status != FASTDB_OK) {
        db->disk = NULL;
        (void)fdb_dir_close(&disk->dir);
        if (foreground_ready)
            fdb_foreground_destroy(&disk->foreground);
        fdb_block_cache_destroy(disk->block_cache);
        free(disk);
        return status;
    }
    db->sequence = disk->log.wal.sequence;
    return FASTDB_OK;
}

FastDBStatus fdb_disk_stop_sync_worker(FDBDisk *disk)
{
    if (disk == NULL)
        return FASTDB_OK;
    return disk->group_commit == NULL ? fdb_interval_sync_stop(&disk->interval_sync) :
                                        fdb_group_commit_stop(&disk->group_commit);
}

FastDBStatus fdb_disk_close(FDBDisk *disk)
{
    if (disk == NULL)
        return FASTDB_OK;
    bool sync = disk->durability == FASTDB_DURABILITY_ASYNC ||
                (disk->durability == FASTDB_DURABILITY_INTERVAL && disk->log.wal.dirty);
    FastDBStatus status = sync ? fdb_wal_set_sync(&disk->log) : FASTDB_OK;
    if (status == FASTDB_OK && disk->log.reclaim_pending)
        status = fdb_storage_prepare_maintenance(&disk->log);
    FastDBStatus wal_status = fdb_wal_set_close(&disk->log);
    FastDBStatus dir_status = fdb_dir_close(&disk->dir);
    if (disk->mode == FASTDB_MODE_LSM)
        fdb_foreground_destroy(&disk->foreground);
    fdb_block_cache_destroy(disk->block_cache);
    free(disk);
    if (status != FASTDB_OK)
        return status;
    return wal_status != FASTDB_OK ? wal_status : dir_status;
}

void fdb_disk_lock_foreground(FastDB *db)
{
    FDBDisk *disk = db->disk;
    if (disk != NULL && disk->mode == FASTDB_MODE_LSM)
        fdb_foreground_lock(&disk->foreground, &db->mutex);
    else
        pthread_mutex_lock(&db->mutex);
}

bool fdb_disk_poisoned(const FDBDisk *disk)
{
    return disk != NULL && disk->log.poisoned;
}

bool fdb_disk_has_tables(const FDBDisk *disk)
{
    return disk != NULL && disk->mode == FASTDB_MODE_LSM;
}

FDBGroupCommit *fdb_disk_group_commit(const FDBDisk *disk)
{
    return disk == NULL ? NULL : disk->group_commit;
}

FastDBStatus fdb_disk_finish_group(FDBDisk *disk)
{
    if (disk->log.poisoned)
        return FASTDB_COMMIT_UNCERTAIN;
    return disk->log.wal.dirty ? fdb_wal_set_sync(&disk->log) : FASTDB_OK;
}

void fdb_disk_cache_stats(const FDBDisk *disk, FastDBBlockCacheStats *out)
{
    fdb_block_cache_stats(disk == NULL ? NULL : disk->block_cache, out);
}

void fdb_disk_storage_stats(const FDBDisk *disk, FastDBStorageStats *out)
{
    if (disk == NULL)
        return;
    const FDBWalSet *set = &disk->log;
    const FDBManifest *catalog = &set->catalog.view;
    out->mode = disk->mode;
    out->catalog_generation = catalog->generation;
    out->level_count = disk->mode == FASTDB_MODE_LSM ? disk->policy.levels : 0;
    out->compaction_workspace_bytes = disk->compaction_bytes;
    out->activity = set->activity;
    for (size_t i = 0; i < catalog->count; ++i) {
        const FDBManifestEntry *entry = &catalog->entries[i];
        switch (entry->kind) {
        case FDB_FILE_WAL: {
            uint64_t bytes = entry->bytes;
            if (i == set->active_index) {
                bytes = set->wal.offset;
                out->active_wal_bytes = bytes;
            }
            ++out->wal_files;
            out->wal_bytes = fdb_saturating_add_u64(out->wal_bytes, bytes);
            break;
        }
        case FDB_FILE_SSTABLE: {
            FastDBStorageLevelStats *level = &out->levels[entry->level];
            ++level->files;
            level->bytes = fdb_saturating_add_u64(level->bytes, entry->bytes);
            ++out->sstable_files;
            out->sstable_bytes = fdb_saturating_add_u64(out->sstable_bytes, entry->bytes);
            break;
        }
        case FDB_FILE_CHECKPOINT:
            ++out->checkpoint_files;
            out->checkpoint_bytes = fdb_saturating_add_u64(out->checkpoint_bytes, entry->bytes);
            break;
        }
    }
}

FastDBStatus fdb_disk_storage_catalog(const FDBDisk *disk, uint64_t generation, size_t offset,
                                      FastDBStorageFile *files, size_t capacity, FastDBStoragePage *out)
{
    if (disk == NULL)
        return generation == 0 ? FASTDB_OK : FASTDB_CONFLICT;
    const FDBWalSet *set = &disk->log;
    const FDBManifest *catalog = &set->catalog.view;
    if (generation != 0 && catalog->generation != generation)
        return FASTDB_CONFLICT;
    if (offset > catalog->count)
        return FASTDB_INVALID_ARGUMENT;
    size_t count = catalog->count - offset;
    if (count > capacity)
        count = capacity;
    for (size_t i = 0; i < count; ++i) {
        const FDBManifestEntry *entry = &catalog->entries[offset + i];
        FastDBStorageFileKind kind;
        switch (entry->kind) {
        case FDB_FILE_WAL: kind = FASTDB_STORAGE_WAL; break;
        case FDB_FILE_SSTABLE: kind = FASTDB_STORAGE_SSTABLE; break;
        case FDB_FILE_CHECKPOINT: kind = FASTDB_STORAGE_CHECKPOINT; break;
        default: return FASTDB_CORRUPTION;
        }
        bool active = entry->kind == FDB_FILE_WAL && offset + i == set->active_index;
        files[i] = (FastDBStorageFile){
            .id = entry->id,
            .bytes = active ? set->wal.offset : entry->bytes,
            .sequence_begin = entry->sequence_begin,
            .sequence_end = active ? set->wal.sequence : entry->sequence_end,
            .kind = kind,
            .level = entry->level,
            .active = active,
        };
    }
    size_t next = offset + count;
    *out = (FastDBStoragePage){catalog->generation, count, next < catalog->count ? next : 0};
    return FASTDB_OK;
}

FastDBStatus fdb_disk_storage_file_details(const FDBDisk *disk, uint64_t generation, uint64_t id,
                                           void *keys, size_t capacity, FastDBSSTableDetails *out)
{
    if (disk == NULL)
        return FASTDB_CONFLICT;
    const FDBManifest *catalog = &disk->log.catalog.view;
    if (catalog->generation != generation)
        return FASTDB_CONFLICT;
    const FDBManifestEntry *entry = NULL;
    for (size_t i = 0; i < catalog->count; ++i) {
        if (catalog->entries[i].id == id && catalog->entries[i].kind == FDB_FILE_SSTABLE) {
            entry = &catalog->entries[i];
            break;
        }
    }
    if (entry == NULL)
        return FASTDB_NOT_FOUND;
    out->min_key_bytes = entry->min_key.size;
    out->max_key_bytes = entry->max_key.size;
    if (out->min_key_bytes > capacity || out->max_key_bytes > capacity - out->min_key_bytes)
        return FASTDB_LIMIT_EXCEEDED;
    FDBSSTReader *reader;
    FastDBStatus status = fdb_catalog_open_table(&disk->dir, entry, &disk->table, &reader);
    if (status != FASTDB_OK)
        return status;
    const FDBSSTProperties *properties = fdb_sst_reader_properties(reader);
    out->records = properties->records;
    out->tombstones = properties->tombstones;
    status = fdb_sst_reader_close(reader);
    if (status == FASTDB_OK) {
        memcpy(keys, entry->min_key.data, entry->min_key.size);
        memcpy((unsigned char *)keys + entry->min_key.size, entry->max_key.data, entry->max_key.size);
    }
    return status;
}

FastDBStatus fdb_disk_last_compaction(const FDBDisk *disk, uint64_t *ids, size_t capacity,
                                      FastDBCompactionPublication *out)
{
    if (disk == NULL)
        return FASTDB_OK;
    const FDBWalSet *set = &disk->log;
    *out = set->last_compaction;
    if (out->generation == 0)
        return FASTDB_OK;
    if (out->input_count > capacity || out->output_count > capacity - out->input_count)
        return FASTDB_LIMIT_EXCEEDED;
    memcpy(ids, set->last_compaction_inputs, out->input_count * sizeof(*ids));
    for (size_t i = 0; i < out->output_count; ++i)
        ids[out->input_count + i] = set->last_compaction_output_begin + i;
    return FASTDB_OK;
}

void fdb_disk_request_stats(const FDBDisk *disk, FastDBRequestStats *out)
{
    if (disk == NULL)
        return;
    out->wal_sync = disk->log.sync_stats;
    out->table_probes = atomic_load_explicit(&disk->table_probes, memory_order_relaxed);
    out->bloom.positives = atomic_load_explicit(&disk->bloom_positives, memory_order_relaxed);
    out->bloom.negatives = atomic_load_explicit(&disk->bloom_negatives, memory_order_relaxed);
    out->bloom.checks = fdb_saturating_add_u64(out->bloom.positives, out->bloom.negatives);
    out->bloom.false_positives =
        atomic_load_explicit(&disk->bloom_false_positives, memory_order_relaxed);
    out->bloom.corrupt_partition_observations =
        atomic_load_explicit(&disk->bloom_corrupt_observations, memory_order_relaxed);
    out->bloom.corrupt_partitions_at_open = disk->log.corrupt_filter_partitions;
}

FastDBStatus fastdb_capture_backup(FastDB *db, FastDBBackupFile *files, size_t capacity,
                                     size_t *count, uint64_t *revision)
{
    if (count != NULL)
        *count = 0;
    if (revision != NULL)
        *revision = 0;
    if (db == NULL || files == NULL || count == NULL || revision == NULL || capacity == 0)
        return FASTDB_INVALID_ARGUMENT;

    pthread_mutex_lock(&db->mutex);
    const FDBDisk *disk = db->disk;
    FastDBStatus status = FASTDB_OK;
    if (disk == NULL) {
        status = FASTDB_UNSUPPORTED;
    } else if (fdb_disk_poisoned(disk)) {
        status = FASTDB_COMMIT_UNCERTAIN;
    } else {
        const FDBWalSet *set = &disk->log;
        const FDBManifest *manifest = &set->catalog.view;
        size_t bound = capacity < FASTDB_BACKUP_MAX_FILES ? capacity : FASTDB_BACKUP_MAX_FILES;
        if (manifest->count >= bound)
            status = FASTDB_LIMIT_EXCEEDED;
        for (size_t i = 0; status == FASTDB_OK && i <= manifest->count; ++i) {
            FastDBBackupFile *file = &files[i];
            if (i == 0) {
                memcpy(file->name, "MANIFEST", sizeof("MANIFEST"));
            } else {
                const FDBManifestEntry *entry = &manifest->entries[i - 1];
                const char *prefix = entry->kind == FDB_FILE_WAL ? "wal" :
                                     entry->kind == FDB_FILE_SSTABLE ? "sst" : "chk";
                (void)snprintf(file->name, sizeof(file->name), "%s-%020" PRIu64, prefix, entry->id);
            }
            status = fdb_dir_open_file(&disk->dir, file->name, FDB_FILE_READ, &file->fd);
            if (status != FASTDB_OK)
                break;
            ++*count;
            status = fdb_fs_size(file->fd, &file->size);
            if (status == FASTDB_OK && i != 0) {
                uint64_t expected = i - 1 == set->active_index ? set->wal.offset :
                                    manifest->entries[i - 1].bytes;
                if (file->size != expected)
                    status = FASTDB_CORRUPTION;
            }
        }
    }
    if (status == FASTDB_OK)
        *revision = db->sequence;
    pthread_mutex_unlock(&db->mutex);
    if (status != FASTDB_OK) {
        for (size_t i = 0; i < *count; ++i)
            (void)fdb_fs_close(files[i].fd);
        *count = 0;
    }
    return status;
}

size_t fdb_disk_arena_chunk_bytes(const FDBDisk *disk)
{
    return disk == NULL ? 0 : disk->arena_chunk_bytes;
}

size_t fdb_disk_memtable_key_bytes(const FDBDisk *disk, bool frozen)
{
    if (disk == NULL)
        return 0;
    return frozen ? disk->frozen_key_bytes : disk->active_key_bytes;
}

void fdb_disk_set_active_key_bytes(FDBDisk *disk, size_t bytes)
{
    if (disk != NULL)
        disk->active_key_bytes = bytes;
}

bool fdb_disk_tree_fits(const FDBDisk *disk, size_t keys, size_t key_bytes)
{
    return disk == NULL || fdb_sst_tree_fits(&disk->table, keys, key_bytes);
}

FastDBStatus fdb_disk_frame_size(const FDBDisk *disk, const FDBRecord *records,
                                 size_t count, size_t *bytes)
{
    return fdb_wal_frame_size(&disk->log.wal, records, count, bytes);
}

static FastDBStatus check_free_space(const FDBDisk *disk, uint64_t reservation)
{
    if (disk->min_free_bytes == 0)
        return FASTDB_OK;
    if (reservation > UINT64_MAX - disk->min_free_bytes)
        return FASTDB_LIMIT_EXCEEDED;
    uint64_t available;
    FastDBStatus status = fdb_dir_available_bytes(&disk->dir, &available);
    if (status != FASTDB_OK)
        return status;
    return available >= reservation + disk->min_free_bytes ? FASTDB_OK :
           FASTDB_LIMIT_EXCEEDED;
}

static FastDBStatus estimate_tree_file_bytes(const FDBDisk *disk, const FDBTree *tree,
                                              uint64_t *estimate)
{
    uint64_t total = 0, largest_key = 0;
    for (const FDBNode *node = fdb_tree_bound(tree, (FastDBSlice){0}, false); node != NULL;
         node = fdb_tree_bound(tree, node->record.key, true)) {
        uint64_t key = node->record.key.size;
        uint64_t value = node->record.value.size;
        uint64_t record;
        if (key > UINT64_MAX - value || key + value > UINT64_MAX - 160u)
            return FASTDB_LIMIT_EXCEEDED;
        record = key + value + 160u;
        uint64_t filter = ((uint64_t)disk->table.bloom_bits_per_key + 7u) / 8u;
        uint64_t index = (uint64_t)node->record.key.size + 32u;
        if (disk->table.partitioned)
            index += key + SST_INDEX_ENTRY_BYTES + SST_INDEX_HEADER_BYTES + SST_CRC_BYTES;
        if (key > largest_key)
            largest_key = key;
        if (record > UINT64_MAX - filter || record + filter > UINT64_MAX - index ||
            total > UINT64_MAX - (record + filter + index))
            return FASTDB_LIMIT_EXCEEDED;
        total += record + filter + index;
    }
    uint64_t metadata = disk->manifest.max_bytes;
    if (disk->table.partitioned)
        metadata += 2 * largest_key + SST_INDEX_HEADER_BYTES + SST_CRC_BYTES;
    if (total > UINT64_MAX - metadata)
        return FASTDB_LIMIT_EXCEEDED;
    *estimate = total + metadata;
    return FASTDB_OK;
}

FastDBStatus fdb_disk_append(FDBDisk *disk, const FDBRecord *records, size_t count, bool defer_sync)
{
    size_t frame_bytes;
    FastDBStatus status = fdb_wal_frame_size(&disk->log.wal, records, count, &frame_bytes);
    uint64_t reservation = status == FASTDB_OK ? frame_bytes : 0;
    if (status == FASTDB_OK &&
        frame_bytes > disk->wal.max_segment_bytes - disk->log.wal.offset) {
        uint64_t overhead = FDB_WAL_HEADER_BYTES + disk->manifest.max_bytes;
        if (reservation > UINT64_MAX - overhead)
            status = FASTDB_LIMIT_EXCEEDED;
        else
            reservation += overhead;
    }
    if (status == FASTDB_OK)
        status = check_free_space(disk, reservation);
    if (status != FASTDB_OK)
        return status;
    bool force_sync = disk->durability == FASTDB_DURABILITY_SYNC ||
                      (disk->durability == FASTDB_DURABILITY_GROUP_COMMIT && !defer_sync);
    status = fdb_wal_set_append(&disk->log, records, count, force_sync);
    if (status == FASTDB_OK)
        fdb_interval_sync_notify(disk->interval_sync);
    return status;
}

FastDBStatus fdb_lookup_record(const FDBRecord *record, bool copy, FDBLookup *out)
{
    free(out->value);
    *out = (FDBLookup){.revision = record->sequence, .kind = record->kind,
                       .expires_at_ms = record->expires_at_ms};
    if (copy && record->kind == FDB_PUT) {
        size_t size = record->value.size;
        out->value = malloc(size == 0 ? 1 : size);
        if (out->value == NULL)
            return FASTDB_OUT_OF_MEMORY;
        if (size != 0)
            memcpy(out->value, record->value.data, size);
        out->size = size;
    }
    return FASTDB_OK;
}

static FastDBStatus open_read_table(const FDBDisk *disk, const FDBManifestEntry *entry,
                                     FDBSSTReader **out)
{
    FastDBStatus status = fdb_catalog_open_table(&disk->dir, entry, &disk->table, out);
    if (status == FASTDB_OK)
        fdb_sst_reader_set_cache(*out, disk->block_cache);
    return status;
}

static void add_counter(_Atomic uint64_t *counter, uint64_t amount)
{
    if (amount == 0)
        return;
    uint64_t value = atomic_load_explicit(counter, memory_order_relaxed);
    while (!atomic_compare_exchange_weak_explicit(counter, &value,
                                                   fdb_saturating_add_u64(value, amount),
                                                   memory_order_relaxed, memory_order_relaxed)) {}
}

static FastDBStatus find_in_table(FDBDisk *disk, const FDBManifestEntry *entry,
                                  FastDBSlice key, uint64_t sequence, bool copy, FDBLookup *out)
{
    add_counter(&disk->table_probes, 1);
    FDBSSTReader *reader;
    FastDBStatus status = open_read_table(disk, entry, &reader);
    if (status != FASTDB_OK)
        return status;
    FDBSSTIterator *iter;
    status = fdb_sst_iter_open(reader, &iter);
    if (status == FASTDB_OK) {
        fdb_sst_iter_seek_version(iter, key, sequence);
        status = fdb_sst_iter_status(iter);
        FDBSSTBloomStats bloom;
        fdb_sst_iter_probe_bloom_stats(iter, &bloom);
        add_counter(&disk->bloom_positives, bloom.positives);
        add_counter(&disk->bloom_negatives, bloom.negatives);
        add_counter(&disk->bloom_false_positives, bloom.false_positives);
        add_counter(&disk->bloom_corrupt_observations, bloom.corrupt_partitions);
        const FDBRecord *record = fdb_sst_iter_current(iter);
        if (status == FASTDB_OK && record != NULL && record->sequence > out->revision)
            status = fdb_lookup_record(record, copy, out);
        fdb_sst_iter_close(iter);
    }
    FastDBStatus close_status = fdb_sst_reader_close(reader);
    return status == FASTDB_OK ? close_status : status;
}

static bool lookup_candidate(const FDBManifestEntry *entry, FastDBSlice key,
                              uint64_t sequence, uint64_t found)
{
    return entry->kind == FDB_FILE_SSTABLE && entry->sequence_end > found &&
           entry->sequence_begin <= sequence && fdb_compare(entry->min_key, key) <= 0 &&
           fdb_compare(entry->max_key, key) >= 0;
}

static FastDBStatus find_entries(FDBDisk *disk, const FDBManifestEntry *entries, size_t count,
                                  FastDBSlice key, uint64_t sequence, bool copy, FDBLookup *out)
{
    for (size_t i = count; i != 0; --i) {
        const FDBManifestEntry *entry = &entries[i - 1];
        if (!lookup_candidate(entry, key, sequence, out->revision))
            continue;
        FastDBStatus status = find_in_table(disk, entry, key, sequence, copy, out);
        if (status != FASTDB_OK)
            return status;
    }
    return FASTDB_OK;
}

FastDBStatus fdb_disk_find(FDBDisk *disk, FastDBSlice key, uint64_t sequence,
                           bool copy, FDBLookup *out)
{
    return fdb_disk_find_view(disk, &disk->log.catalog.view, key, sequence, copy, out);
}

const FDBManifest *fdb_disk_catalog(const FDBDisk *disk)
{
    return fdb_disk_has_tables(disk) ? &disk->log.catalog.view : NULL;
}

FastDBStatus fdb_disk_copy_tables(const FDBDisk *disk, FDBManifestLoad *out, size_t *headroom)
{
    const FDBManifest *catalog = fdb_disk_catalog(disk);
    if (catalog == NULL)
        return FASTDB_OK;
    size_t count = 0, bytes = 0;
    for (size_t i = 0; i < catalog->count; ++i) {
        const FDBManifestEntry *entry = &catalog->entries[i];
        if (entry->kind != FDB_FILE_SSTABLE)
            continue;
        if (!fdb_add_size(bytes, sizeof(*entry), &bytes) ||
            !fdb_add_size(bytes, entry->min_key.size, &bytes) ||
            !fdb_add_size(bytes, entry->max_key.size, &bytes) || bytes > *headroom)
            return FASTDB_LIMIT_EXCEEDED;
        ++count;
    }
    if (count == 0)
        return FASTDB_OK;
    FDBManifestEntry *entries = malloc(bytes);
    if (entries == NULL)
        return FASTDB_OUT_OF_MEMORY;
    unsigned char *keys = (unsigned char *)(entries + count);
    size_t pos = 0;
    for (size_t i = 0; i < catalog->count; ++i) {
        if (catalog->entries[i].kind != FDB_FILE_SSTABLE)
            continue;
        entries[pos] = catalog->entries[i];
        fdb_manifest_copy_bounds(&entries[pos++], &keys);
    }
    *out = (FDBManifestLoad){.view = {.count = count, .entries = entries}, .entries = entries};
    *headroom -= bytes;
    return FASTDB_OK;
}

void fdb_disk_snapshot_catalog(FDBDisk *disk, const FDBManifest *catalog)
{
    if (fdb_disk_has_tables(disk)) {
        if (disk->log.snapshot_catalog != NULL && catalog == NULL)
            disk->log.reclaim_pending = true;
        disk->log.snapshot_catalog = catalog;
    }
}

FastDBStatus fdb_disk_find_view(FDBDisk *disk, const FDBManifest *catalog,
                                FastDBSlice key, uint64_t sequence, bool copy, FDBLookup *out)
{
    return find_entries(disk, catalog->entries, catalog->count, key, sequence, copy, out);
}

static FastDBStatus scan_open(const FDBDisk *disk, const FDBManifestEntry *file,
                              FDBSSTReader **reader, FDBSSTIterator **iter)
{
    FastDBStatus status = open_read_table(disk, file, reader);
    if (status == FASTDB_OK) {
        status = fdb_sst_iter_open(*reader, iter);
        if (status != FASTDB_OK)
            (void)fdb_sst_reader_close(*reader);
    }
    return status;
}

static FastDBStatus scan_close(FDBSSTReader *reader, FDBSSTIterator *iter, FastDBStatus status)
{
    fdb_sst_iter_close(iter);
    FastDBStatus closed = fdb_sst_reader_close(reader);
    return status == FASTDB_OK ? closed : status;
}

static bool past_prefix(FastDBSlice key, FastDBSlice prefix)
{
    if (prefix.size == 0)
        return false;
    if (key.size > prefix.size)
        key.size = prefix.size;
    return fdb_compare(key, prefix) > 0;
}

FastDBStatus fdb_disk_scan_pick(const FDBDisk *disk, const FDBManifest *catalog, FastDBSlice lower,
                                bool exclusive, FastDBSlice upper, FastDBSlice prefix,
                                unsigned char *key_buffer, FDBScanCandidate *candidate)
{
    for (size_t i = 0; i < catalog->count; ++i) {
        const FDBManifestEntry *file = &catalog->entries[i];
        if (file->kind != FDB_FILE_SSTABLE)
            continue;
        int last = fdb_compare(file->max_key, lower);
        if (last < 0 || (exclusive && last == 0) ||
            (upper.size != 0 && fdb_compare(file->min_key, upper) >= 0) ||
            past_prefix(file->min_key, prefix) ||
            (candidate->record.key.size != 0 && fdb_compare(file->min_key, candidate->record.key) > 0))
            continue;

        FDBSSTReader *reader;
        FDBSSTIterator *iter;
        FastDBStatus status = scan_open(disk, file, &reader, &iter);
        if (status != FASTDB_OK)
            return status;
        if (lower.size == 0)
            fdb_sst_iter_first(iter);
        else
            fdb_sst_iter_seek(iter, lower);
        const FDBRecord *record = fdb_sst_iter_current(iter);
        while (exclusive && record != NULL && fdb_compare(record->key, lower) == 0) {
            fdb_sst_iter_next(iter);
            record = fdb_sst_iter_current(iter);
        }
        if (record != NULL && (upper.size == 0 || fdb_compare(record->key, upper) < 0)) {
            int order = candidate->record.key.size == 0 ? -1 :
                        fdb_compare(record->key, candidate->record.key);
            if (order < 0 || (order == 0 && record->sequence > candidate->record.sequence)) {
                memcpy(key_buffer, record->key.data, record->key.size);
                candidate->record = *record;
                candidate->record.key.data = key_buffer;
                candidate->record.value.data = NULL;
                candidate->file = file;
            }
        }
        status = scan_close(reader, iter, fdb_sst_iter_status(iter));
        if (status != FASTDB_OK)
            return status;
    }
    return FASTDB_OK;
}

FastDBStatus fdb_disk_scan_copy(const FDBDisk *disk, const FDBScanCandidate *candidate,
                                unsigned char *value)
{
    FDBSSTReader *reader;
    FDBSSTIterator *iter;
    FastDBStatus status = scan_open(disk, candidate->file, &reader, &iter);
    if (status != FASTDB_OK)
        return status;
    const FDBRecord *expected = &candidate->record;
    fdb_sst_iter_seek_version(iter, expected->key, expected->sequence);
    const FDBRecord *record = fdb_sst_iter_current(iter);
    status = fdb_sst_iter_status(iter);
    if (status == FASTDB_OK) {
        if (record == NULL || record->sequence != expected->sequence ||
            record->kind != expected->kind || record->expires_at_ms != expected->expires_at_ms ||
            record->value.size != expected->value.size)
            status = FASTDB_CORRUPTION;
        else if (record->value.size != 0)
            memcpy(value, record->value.data, record->value.size);
    }
    return scan_close(reader, iter, status);
}

size_t fdb_disk_pinned_bytes(const FDBDisk *disk)
{
    return disk == NULL ? 0 : disk->log.pinned_read_bytes;
}

bool fdb_disk_maintenance_waiting(const FDBDisk *disk)
{
    return disk->compaction_bytes != 0 ||
           (disk->log.reclaim_pending && disk->log.pinned_read_bytes != 0);
}

size_t fdb_disk_compaction_bytes(const FDBDisk *disk)
{
    return disk == NULL ? 0 : disk->compaction_bytes;
}

FastDBStatus fdb_disk_pin_read(FDBDisk *disk, FastDBSlice key, uint64_t sequence,
                               size_t headroom, FDBDiskRead *view)
{
    *view = (FDBDiskRead){.sequence = sequence};
    if (disk->log.pinned_read_bytes != 0 || disk->log.reclaim_pending)
        return FASTDB_BUSY;
    const FDBManifest *catalog = &disk->log.catalog.view;
    size_t bytes = 0, count = 0;
    for (size_t i = 0; i < catalog->count; ++i) {
        const FDBManifestEntry *entry = &catalog->entries[i];
        if (lookup_candidate(entry, key, sequence, 0)) {
            if (!fdb_add_size(bytes, sizeof(*entry), &bytes) ||
                !fdb_add_size(bytes, entry->min_key.size, &bytes) ||
                !fdb_add_size(bytes, entry->max_key.size, &bytes))
                return FASTDB_BUSY;
            ++count;
        }
    }
    if (count == 0)
        return FASTDB_OK;
    size_t charge;
    if (!fdb_add_size(bytes, disk->reader_bytes, &charge) || charge > headroom)
        return FASTDB_BUSY;
    FDBManifestEntry *entries = malloc(bytes);
    if (entries == NULL)
        return FASTDB_BUSY;
    unsigned char *bounds = (unsigned char *)(entries + count);
    size_t next = 0;
    for (size_t i = 0; i < catalog->count; ++i) {
        if (lookup_candidate(&catalog->entries[i], key, sequence, 0)) {
            entries[next] = catalog->entries[i];
            fdb_manifest_copy_bounds(&entries[next++], &bounds);
        }
    }
    view->entries = entries;
    view->count = count;
    disk->log.pinned_read_bytes = charge;
    return FASTDB_OK;
}

FastDBStatus fdb_disk_find_pinned(FDBDisk *disk, const FDBDiskRead *view, FastDBSlice key,
                                  bool copy, FDBLookup *out)
{
    return find_entries(disk, view->entries, view->count, key, view->sequence, copy, out);
}

void fdb_disk_unpin_read(FDBDisk *disk, FDBDiskRead *view)
{
    free(view->entries);
    disk->log.pinned_read_bytes = 0;
}

FastDBStatus fdb_disk_flush(FDBDisk *disk, FDBTree *tree)
{
    if (!fdb_disk_has_tables(disk))
        return FASTDB_UNSUPPORTED;
    if (disk->compaction_bytes != 0 && !disk->compaction_flush_allowed)
        return FASTDB_BUSY;
    uint64_t estimate;
    FastDBStatus status = estimate_tree_file_bytes(disk, tree, &estimate);
    if (status == FASTDB_OK)
        status = check_free_space(disk, estimate);
    if (status == FASTDB_OK)
        status = fdb_storage_prepare_maintenance(&disk->log);
    if (status == FASTDB_OK)
        status = fdb_flush_l0(&disk->log, tree, disk->log.wal.sequence, &disk->table);
    if (tree->count == 0)
        disk->active_key_bytes = 0;
    return status == FASTDB_OK ? fdb_storage_reclaim_orphans(&disk->log) : status;
}

FastDBStatus fdb_disk_retry_frozen(FDBDisk *disk, FDBTree *tree, uint64_t sequence)
{
    if (disk->compaction_bytes != 0)
        return FASTDB_BUSY;
    uint64_t estimate;
    FastDBStatus ready = estimate_tree_file_bytes(disk, tree, &estimate);
    if (ready == FASTDB_OK)
        ready = check_free_space(disk, estimate);
    if (ready == FASTDB_OK)
        ready = fdb_storage_prepare_maintenance(&disk->log);
    if (ready != FASTDB_OK)
        return ready;
    if (disk->log.pinned_read_bytes != 0)
        return FASTDB_BUSY;
    FastDBStatus status = fdb_storage_reclaim_orphans(&disk->log);
    if (status == FASTDB_OK)
        status = fdb_flush_l0(&disk->log, tree, sequence, &disk->table);
    if (tree->count == 0)
        disk->frozen_key_bytes = 0;
    return status == FASTDB_OK ? fdb_storage_reclaim_orphans(&disk->log) : status;
}

FastDBStatus fdb_disk_freeze_wal(FDBDisk *disk)
{
    FastDBStatus status = fdb_storage_prepare_maintenance(&disk->log);
    if (status == FASTDB_OK)
        status = fdb_wal_set_rotate(&disk->log);
    if (status == FASTDB_OK) {
        disk->frozen_key_bytes = disk->active_key_bytes;
        disk->active_key_bytes = 0;
    }
    return status;
}

FastDBStatus fdb_disk_flush_reserve(FDBDisk *disk, FDBFlushOutput *output)
{
    return fdb_flush_reserve(&disk->log, output);
}

FastDBStatus fdb_disk_flush_build(const FDBDisk *disk, const FDBTree *tree, FDBFlushOutput *output)
{
    return fdb_flush_build(&disk->dir, &disk->table, tree, output);
}

FastDBStatus fdb_disk_flush_commit(FDBDisk *disk, FDBTree *tree, const FDBFlushOutput *output)
{
    FastDBStatus status = fdb_flush_commit(&disk->log, tree, output);
    if (tree->count == 0)
        disk->frozen_key_bytes = 0;
    return status == FASTDB_OK ? fdb_storage_reclaim_orphans(&disk->log) : status;
}

static FastDBStatus check_compaction_space(const FDBDisk *disk, const size_t *inputs, size_t count)
{
    if (disk->min_free_bytes == 0)
        return FASTDB_OK;
    uint64_t estimate = disk->manifest.max_bytes;
    /* Allow a separate block, Bloom partition, leaf and table per record. */
    uint64_t record_bytes = disk->table.max_value_bytes + 5 * (uint64_t)disk->table.max_key_bytes +
                            256 + ((uint64_t)disk->table.bloom_bits_per_key + 7) / 8;
    for (size_t i = 0; i < count; ++i) {
        const FDBManifestEntry *entry = &disk->log.catalog.view.entries[inputs[i]];
        if (entry->bytes > UINT64_MAX / 2)
            return FASTDB_LIMIT_EXCEEDED;
        uint64_t bytes = entry->bytes * 2;
        FDBSSTReader *reader;
        FastDBStatus status = fdb_catalog_open_table(&disk->dir, entry, &disk->table, &reader);
        if (status != FASTDB_OK)
            return status;
        bool compressed = fdb_sst_reader_declares_codec(reader);
        uint64_t records = fdb_sst_reader_properties(reader)->records;
        status = fdb_sst_reader_close(reader);
        if (status != FASTDB_OK)
            return status;
        if (compressed) {
            if (records > UINT64_MAX / record_bytes)
                return FASTDB_LIMIT_EXCEEDED;
            uint64_t expanded = records * record_bytes;
            if (expanded > bytes)
                bytes = expanded;
        }
        if (estimate > UINT64_MAX - bytes)
            return FASTDB_LIMIT_EXCEEDED;
        estimate += bytes;
    }
    return check_free_space(disk, estimate);
}

FastDBStatus fdb_disk_compact(FastDB *db, bool manual, bool background,
                               const FastDBRange *range)
{
    FDBDisk *disk = db->disk;
    if (!fdb_disk_has_tables(disk) || !disk->compaction.enabled)
        return manual ? FASTDB_UNSUPPORTED : FASTDB_OK;
    if (disk->log.poisoned)
        return FASTDB_COMMIT_UNCERTAIN;
    if (disk->compaction_bytes != 0)
        return FASTDB_BUSY;
    FastDBStatus ready = fdb_storage_prepare_maintenance(&disk->log);
    if (ready != FASTDB_OK)
        return ready == FASTDB_BUSY && !manual ? FASTDB_OK : ready;
    if (disk->compaction_cleanup_needed) {
        FastDBStatus cleanup = fdb_storage_reclaim_orphans(&disk->log);
        if (cleanup != FASTDB_OK)
            return cleanup;
        disk->compaction_cleanup_needed = false;
    }

    size_t headroom = db->limits.max_memory_bytes - db->reserved_bytes - fdb_memory_bytes(db);
    size_t available = disk->table_workspace + headroom;
    size_t cap = disk->compaction.max_working_bytes;
    if (cap != 0 && cap < available)
        available = cap;
    /* Each selected input needs a reader, merge bookkeeping, a catalog index and a file ID. */
    size_t input_bytes, planning_input_bytes;
    if (!fdb_add_size(disk->reader_bytes,
                     sizeof(FDBSSTReader *) + 2 * sizeof(FDBSSTIterator *) + sizeof(size_t),
                     &input_bytes) ||
        !fdb_add_size(input_bytes, sizeof(size_t) + sizeof(uint64_t), &planning_input_bytes))
        return FASTDB_LIMIT_EXCEEDED;
    size_t affordable = available > disk->writer_bytes ?
                        (available - disk->writer_bytes) / planning_input_bytes : 0;
    FDBCompactionPolicy policy = disk->policy;
    size_t descriptor_fan_in = fdb_disk_compaction_fan_in(disk->max_open_files,
                                                          policy.max_inputs);
    if (policy.max_inputs > descriptor_fan_in)
        policy.max_inputs = descriptor_fan_in;
    if (policy.max_inputs > disk->log.catalog.view.count)
        policy.max_inputs = disk->log.catalog.view.count;
    if (policy.max_inputs > affordable)
        policy.max_inputs = affordable;
    if (policy.max_inputs < 2)
        policy.max_inputs = 2;
    size_t inline_inputs[2];
    uint64_t inline_input_ids[2];
    size_t input_indexes = policy.max_inputs * sizeof(size_t);
    size_t input_id_bytes = policy.max_inputs * sizeof(uint64_t);
    size_t selection_bytes;
    if (!fdb_add_size(input_indexes, input_id_bytes, &selection_bytes))
        return FASTDB_LIMIT_EXCEEDED;
    size_t *inputs = policy.max_inputs == 2 ? inline_inputs : malloc(input_indexes);
    uint64_t *input_ids = policy.max_inputs == 2 ? inline_input_ids : malloc(input_id_bytes);
    if (inputs == NULL || input_ids == NULL) {
        if (inputs != inline_inputs)
            free(inputs);
        if (input_ids != inline_input_ids)
            free(input_ids);
        return FASTDB_OUT_OF_MEMORY;
    }
    FDBMergeLimits limits = {
        .output_table = disk->table,
        .max_inputs = policy.max_inputs,
        .max_outputs = disk->manifest.max_files,
        .target_output_bytes = disk->compaction.target_file_bytes,
        .discard_shadowed_puts = true,
    };
    FastDBStatus status = FASTDB_OK;
    size_t jobs = policy.strategy == FASTDB_COMPACTION_SIZE_TIERED ?
                  disk->log.catalog.view.count : SIZE_MAX;
    for (; jobs != 0; --jobs) {
        FDBCompactionPlan plan;
        status = fdb_compaction_plan(&disk->log.catalog.view, &policy, manual, range, inputs, &plan);
        if (status != FASTDB_OK || plan.count == 0)
            break;
        status = fdb_storage_prepare_maintenance(&disk->log);
        if (status != FASTDB_OK)
            break;
        headroom = db->limits.max_memory_bytes - db->reserved_bytes - fdb_memory_bytes(db);
        available = headroom + disk->table_workspace;
        if (cap != 0 && cap < available)
            available = cap;
        if (selection_bytes > available || disk->writer_bytes > available - selection_bytes ||
            plan.count > (available - selection_bytes - disk->writer_bytes) / input_bytes) {
            status = FASTDB_LIMIT_EXCEEDED;
            break;
        }
        for (size_t i = 0; i < plan.count; ++i)
            input_ids[i] = disk->log.catalog.view.entries[inputs[i]].id;
        status = check_compaction_space(disk, inputs, plan.count);
        if (status != FASTDB_OK)
            break;
        limits.max_working_bytes = available - selection_bytes;
        size_t merge_bytes = disk->writer_bytes + plan.count * input_bytes;
        size_t catalogs, charge = merge_bytes;
        pthread_mutex_t *mutex = NULL;
        if ((manual || background) && catalog_budget(&disk->manifest, &catalogs) &&
            fdb_add_size(charge, catalogs / 3, &charge) &&
            fdb_add_size(charge, selection_bytes, &charge) &&
            fdb_add_size(charge, plan.split_after.size, &charge) && charge <= headroom)
            mutex = &db->mutex;
        limits.gc_anchor = 0;
        size_t key_bytes = disk->table.max_key_bytes;
        if (disk->log.snapshot_catalog == NULL &&
            key_bytes <= limits.max_working_bytes - merge_bytes &&
            (mutex == NULL || key_bytes <= headroom - charge)) {
            limits.gc_anchor = fdb_compaction_gc_anchor(&disk->log.catalog.view, &policy,
                                                         &plan, input_ids);
        }
        if (mutex != NULL) {
            if (limits.gc_anchor != 0)
                charge += key_bytes;
            disk->compaction_bytes = charge;
            disk->compaction_flush_allowed = background;
        }
        status = fdb_compact_once(&disk->log, &policy, &plan, input_ids, &limits, mutex);
        disk->compaction_bytes = 0;
        disk->compaction_flush_allowed = false;
        if (status != FASTDB_OK) {
            disk->compaction_cleanup_needed = true;
            break;
        }
    }
    if (inputs != inline_inputs)
        free(inputs);
    if (input_ids != inline_input_ids)
        free(input_ids);
    return status == FASTDB_BUSY && !manual ? FASTDB_OK : status;
}

FastDBStatus fdb_disk_checkpoint(FDBDisk *disk, FDBTree *tree)
{
    if (disk == NULL || disk->mode != FASTDB_MODE_MEMORY_PERSISTENT)
        return FASTDB_UNSUPPORTED;
    uint64_t estimate;
    FastDBStatus status = estimate_tree_file_bytes(disk, tree, &estimate);
    if (status == FASTDB_OK)
        status = check_free_space(disk, estimate);
    if (status == FASTDB_OK)
        status = fdb_checkpoint_truncate_log(&disk->log, tree, &disk->table);
    return status == FASTDB_OK ? fdb_storage_reclaim_orphans(&disk->log) : status;
}

FastDBStatus fdb_disk_maybe_checkpoint(FDBDisk *disk, FDBTree *tree, size_t frame_bytes)
{
    if (disk->mode != FASTDB_MODE_MEMORY_PERSISTENT ||
        frame_bytes <= disk->wal.max_segment_bytes - disk->log.wal.offset)
        return FASTDB_OK;
    const FDBManifest *manifest = &disk->log.catalog.view;
    size_t segments = 0;
    for (size_t i = 0; i < manifest->count; ++i) {
        if (manifest->entries[i].kind == FDB_FILE_WAL)
            ++segments;
    }
    return segments < disk->checkpoint_wal_segments ? FASTDB_OK : fdb_disk_checkpoint(disk, tree);
}
