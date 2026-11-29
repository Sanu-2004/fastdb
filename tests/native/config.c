#include "disk_fixture.h"

static void memory_config(void)
{
    FastDBConfig configured, effective;
    OK(fastdb_options_config(NULL, &configured));
    CHECK(configured.mode == FASTDB_MODE_MEMORY && configured.limits.max_memory_bytes == 64 * 1024 * 1024);
    CHECK(configured.storage.max_wal_frame_bytes == 0 && configured.wal_interval_ms == 0);
    STATUS(fastdb_options_config(NULL, NULL), FASTDB_INVALID_ARGUMENT);
    STATUS(fastdb_config(NULL, &effective), FASTDB_INVALID_ARGUMENT);
    FastDBOptions *options;
    OK(fastdb_options_create(&options));
    OK(fastdb_options_set_eviction(options, FASTDB_EVICTION_LRU, 1024));
    OK(fastdb_options_set_operation_metrics(options, true));
    FastDBLimits limits = configured.limits;
    limits.max_memory_bytes = 8192;
    OK(fastdb_options_set_limits(options, &limits));
    OK(fastdb_options_config(options, &configured));
    CHECK(configured.operation_metrics && configured.eviction_policy == FASTDB_EVICTION_LRU &&
          configured.max_live_bytes == 1024 && configured.limits.max_memory_bytes == 8192);
    limits.max_memory_bytes = 512;
    STATUS(fastdb_options_set_limits(options, &limits), FASTDB_INVALID_ARGUMENT);
    OK(fastdb_options_config(options, &configured));
    CHECK(configured.limits.max_memory_bytes == 8192 && configured.operation_metrics);
    FastDB *db;
    OK(fastdb_open(options, &db));
    STATUS(fastdb_config(db, NULL), FASTDB_INVALID_ARGUMENT);
    OK(fastdb_options_set_eviction(options, FASTDB_EVICTION_NONE, 0));
    OK(fastdb_options_set_operation_metrics(options, false));
    OK(fastdb_config(db, &effective));
    CHECK(effective.mode == FASTDB_MODE_MEMORY && effective.operation_metrics &&
          effective.eviction_policy == FASTDB_EVICTION_LRU && effective.max_live_bytes == 1024);
    CHECK(effective.limits.max_memory_bytes == 8192 && effective.compaction.max_levels == 0);
    OK(fastdb_options_config(options, &configured));
    CHECK(!configured.operation_metrics && configured.eviction_policy == FASTDB_EVICTION_NONE);
    fastdb_options_destroy(options);
    OK(fastdb_put(db, "a", 1, "v", 1));
    expect_value(db, (FastDBSlice){"a", 1}, (FastDBSlice){"v", 1}, 1);
    OK(fastdb_close(db));
}

static void lsm_config(void)
{
    char path[] = "/tmp/fastdb-lsm-config.XXXXXXXX";
    CHECK(mkdtemp(path) != NULL);
    FastDBOptions *options = disk_options(path, FASTDB_DURABILITY_INTERVAL);
    FastDBConfig configured, effective;
    OK(fastdb_options_config(options, &configured));
    CHECK(configured.wal_interval_ms == 100);
    OK(fastdb_options_set_wal_interval(options, 17));
    OK(fastdb_options_set_lsm_flush_threshold(options, 2048));
    OK(fastdb_options_set_lsm_arena(options, 512));
    OK(fastdb_options_set_lsm_block_cache(options, 4096));
    OK(fastdb_options_set_partitioned_sstables(options, true));
    OK(fastdb_options_set_lsm_compaction_strategy(options, FASTDB_COMPACTION_SIZE_TIERED));
    OK(fastdb_options_config(options, &configured));

    FastDB *db;
    OK(fastdb_open(options, &db));
    OK(fastdb_options_set_wal_interval(options, 23));
    STATUS(fastdb_options_set_lsm_block_cache(options, 128 * 1024), FASTDB_INVALID_ARGUMENT);
    OK(fastdb_config(db, &effective));
    CHECK(effective.mode == FASTDB_MODE_LSM && effective.wal_interval_ms == 17);
    CHECK(effective.storage.durability == FASTDB_DURABILITY_INTERVAL &&
          effective.group_commit.max_pending_requests == 0);
    CHECK(effective.storage.target_block_bytes == 80 && effective.storage.max_wal_segment_bytes == 410);
    CHECK(effective.storage.max_index_bytes == 1024 && effective.storage.max_filter_bytes == 320);
    CHECK(effective.storage.max_open_files == 256 && effective.storage.checkpoint_wal_segments == 0);
    CHECK(effective.storage.max_catalog_files == 16 && effective.storage.max_catalog_bytes == 2048);
    CHECK(effective.flush_threshold_bytes == 2048 && effective.arena_chunk_bytes == 512 &&
          effective.block_cache_bytes == 4096 && effective.partitioned_sstables);
    CHECK(effective.compaction_strategy == FASTDB_COMPACTION_SIZE_TIERED && effective.compaction.enabled);
    CHECK(effective.compaction.max_levels == configured.compaction.max_levels);
    CHECK(effective.compression == FASTDB_COMPRESSION_NONE && effective.storage.bloom_bits_per_key == 10);
    OK(fastdb_options_config(options, &configured));
    CHECK(configured.wal_interval_ms == 23 && configured.block_cache_bytes == 4096);
    OK(fastdb_close(db));
    OK(fastdb_open(options, &db));
    OK(fastdb_config(db, &effective));
    CHECK(effective.wal_interval_ms == 23 && effective.block_cache_bytes == 4096);
    OK(fastdb_close(db));
    fastdb_options_destroy(options);
    remove_disk_fixture(path);
}

static void checkpoint_config(void)
{
    char path[] = "/tmp/fastdb-checkpoint-config.XXXXXXXX";
    CHECK(mkdtemp(path) != NULL);
    FastDBOptions *options = disk_options_with_mode(path, FASTDB_MODE_MEMORY_PERSISTENT,
                                                     FASTDB_DURABILITY_GROUP_COMMIT);
    FastDBConfig configured;
    OK(fastdb_options_config(options, &configured));
    FastDBPersistentOptions storage = configured.storage;
    storage.checkpoint_wal_segments = 0;
    storage.max_catalog_files = 5;
    OK(fastdb_options_set_storage(options, FASTDB_MODE_MEMORY_PERSISTENT, path, &storage));
    const FastDBGroupCommitOptions group = {4, 3072, 2};
    OK(fastdb_options_set_group_commit(options, &group));
    OK(fastdb_options_config(options, &configured));
    CHECK(configured.storage.checkpoint_wal_segments == 4 && configured.wal_interval_ms == 0);
    CHECK(configured.group_commit.max_pending_requests == 4 && configured.compaction.max_levels == 0);

    FastDB *db;
    OK(fastdb_open(options, &db));
    FastDBConfig effective;
    OK(fastdb_config(db, &effective));
    CHECK(effective.mode == FASTDB_MODE_MEMORY_PERSISTENT && effective.storage.checkpoint_wal_segments == 4);
    CHECK(effective.group_commit.max_pending_requests == 4 && effective.group_commit.max_pending_bytes == 3072 &&
          effective.group_commit.collection_delay_ms == 2 && effective.wal_interval_ms == 0);
    CHECK(!effective.compaction.enabled && effective.block_cache_bytes == 0);
    OK(fastdb_close(db));
    fastdb_options_destroy(options);
    remove_disk_fixture(path);
}

int main(void)
{
    memory_config();
    lsm_config();
    checkpoint_config();
}
