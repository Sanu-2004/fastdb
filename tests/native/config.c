#include "disk_fixture.h"
#include <inttypes.h>

static void replace_config(void)
{
    FastDBOptions *options;
    FastDBConfig config, current;
    OK(fastdb_options_create(&options));
    OK(fastdb_options_set_profile(options, FASTDB_PROFILE_READ_OPTIMIZED, FASTDB_MODE_LSM, "."));
    OK(fastdb_options_config(options, &config));
    CHECK(config.block_cache_bytes == 16 * 1024 * 1024);
    config.limits.max_memory_bytes = 8 * 1024 * 1024;
    config.limits.max_value_bytes = 64 * 1024;
    config.block_cache_bytes = 0;
    OK(fastdb_options_set_config(options, ".", &config));
    config.group_commit.max_pending_requests = 1;
    STATUS(fastdb_options_set_config(options, ".", &config), FASTDB_INVALID_ARGUMENT);
    OK(fastdb_options_config(options, &current));
    CHECK(current.mode == FASTDB_MODE_LSM && current.group_commit.max_pending_requests == 0 &&
          current.limits.max_memory_bytes == 8 * 1024 * 1024 && current.block_cache_bytes == 0);
    fastdb_options_destroy(options);
}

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

static void expect_limit_on_open(FastDBOptions *options)
{
    FastDB *db = NULL;
    STATUS(fastdb_open(options, &db), FASTDB_LIMIT_EXCEEDED);
    CHECK(db == NULL);
}

static void lower_table_caps(FastDBMode mode)
{
    char path[] = "/tmp/fastdb-table-config-caps.XXXXXXXX";
    CHECK(mkdtemp(path) != NULL);
    FastDBOptions *options = disk_options_with_mode(path, mode, FASTDB_DURABILITY_SYNC);
    FastDBConfig original;
    OK(fastdb_options_config(options, &original));
    original.storage.max_wal_segment_bytes = 4096;
    original.storage.target_block_bytes = 256;
    OK(fastdb_options_set_storage(options, mode, path, &original.storage));
    FastDB *db;
    OK(fastdb_open(options, &db));
    FastDBStats empty;
    OK(fastdb_stats(db, &empty));
    unsigned char key[32] = {0}, value[120];
    memset(value, 0xa5, sizeof(value));
    for (unsigned char i = 0; i < 8; ++i) {
        key[0] = i;
        OK(fastdb_put(db, key, sizeof(key), value, sizeof(value)));
    }
    OK(mode == FASTDB_MODE_LSM ? fastdb_flush(db) : fastdb_checkpoint(db));
    FastDBStorageStats before;
    OK(fastdb_storage_stats(db, &before));
    OK(fastdb_close(db));

    FastDBLimits limits = original.limits;
    limits.max_key_bytes = 8;
    OK(fastdb_options_set_limits(options, &limits));
    expect_limit_on_open(options);
    limits = original.limits;
    limits.max_value_bytes = 32;
    OK(fastdb_options_set_limits(options, &limits));
    expect_limit_on_open(options);
    OK(fastdb_options_set_limits(options, &original.limits));
    FastDBPersistentOptions storage = original.storage;
    storage.max_index_bytes = 80;
    OK(fastdb_options_set_storage(options, mode, path, &storage));
    expect_limit_on_open(options);
    OK(fastdb_options_set_storage(options, mode, path, &original.storage));
    if (mode == FASTDB_MODE_MEMORY_PERSISTENT) {
        limits = original.limits;
        limits.max_memory_bytes = empty.memory_bytes + 512;
        OK(fastdb_options_set_limits(options, &limits));
        expect_limit_on_open(options);
        OK(fastdb_options_set_limits(options, &original.limits));
    }

    OK(fastdb_open(options, &db));
    FastDBStorageStats after;
    OK(fastdb_storage_stats(db, &after));
    CHECK(before.catalog_generation == after.catalog_generation && before.sstable_bytes == after.sstable_bytes &&
          before.checkpoint_bytes == after.checkpoint_bytes);
    for (unsigned char i = 0; i < 8; ++i) {
        key[0] = i;
        expect_value(db, (FastDBSlice){key, sizeof(key)}, (FastDBSlice){value, sizeof(value)}, i + 1u);
    }
    if (mode == FASTDB_MODE_LSM) {
        OK(fastdb_compact(db));
        OK(fastdb_storage_stats(db, &after));
        CHECK(after.levels[original.compaction.max_levels - 1].files == 1);
        OK(fastdb_close(db));
        FastDBCompactionOptions compaction = original.compaction;
        compaction.max_levels = 2;
        OK(fastdb_options_set_compaction(options, &compaction));
        expect_limit_on_open(options);
        OK(fastdb_options_set_compaction(options, &original.compaction));
        OK(fastdb_open(options, &db));
        FastDBStorageStats restored;
        OK(fastdb_storage_stats(db, &restored));
        CHECK(restored.catalog_generation == after.catalog_generation);
        expect_value(db, (FastDBSlice){key, sizeof(key)}, (FastDBSlice){value, sizeof(value)}, 8);
    }
    OK(fastdb_close(db));
    fastdb_options_destroy(options);
    remove_disk_fixture(path);
}

static void lower_wal_caps(FastDBMode mode)
{
    char path[] = "/tmp/fastdb-wal-config-caps.XXXXXXXX";
    CHECK(mkdtemp(path) != NULL);
    FastDBOptions *options = disk_options_with_mode(path, mode, FASTDB_DURABILITY_SYNC);
    FastDBConfig original;
    OK(fastdb_options_config(options, &original));
    FastDB *db;
    OK(fastdb_open(options, &db));
    unsigned char key[32] = {0}, value[96] = {1};
    FastDBBatch *batch;
    OK(fastdb_batch_create(options, &batch));
    OK(fastdb_batch_put(batch, key, sizeof(key), value, sizeof(value)));
    OK(fastdb_batch_put(batch, "tail", 4, "end", 3));
    OK(fastdb_batch_commit(db, batch));
    fastdb_batch_destroy(batch);
    FastDBStorageStats before;
    OK(fastdb_storage_stats(db, &before));
    OK(fastdb_close(db));
    FastDBLimits caps[] = {original.limits, original.limits, original.limits};
    caps[0].max_key_bytes = 8;
    caps[1].max_value_bytes = 32;
    caps[2].max_batch_operations = 1;
    for (size_t i = 0; i < sizeof(caps) / sizeof(*caps); ++i) {
        OK(fastdb_options_set_limits(options, &caps[i]));
        expect_limit_on_open(options);
    }
    FastDBPersistentOptions storage = original.storage;
    storage.max_wal_frame_bytes = 160;
    OK(fastdb_options_set_limits(options, &caps[1]));
    OK(fastdb_options_set_storage(options, mode, path, &storage));
    expect_limit_on_open(options);
    storage.max_wal_segment_bytes = 200;
    OK(fastdb_options_set_storage(options, mode, path, &storage));
    expect_limit_on_open(options);
    OK(fastdb_options_set_storage(options, mode, path, &original.storage));
    OK(fastdb_options_set_limits(options, &original.limits));
    OK(fastdb_open(options, &db));
    FastDBStorageStats after;
    OK(fastdb_storage_stats(db, &after));
    CHECK(before.catalog_generation == after.catalog_generation && before.wal_bytes == after.wal_bytes);
    expect_value(db, (FastDBSlice){key, sizeof(key)}, (FastDBSlice){value, sizeof(value)}, 1);
    expect_value(db, (FastDBSlice){"tail", 4}, (FastDBSlice){"end", 3}, 2);
    OK(fastdb_close(db));
    fastdb_options_destroy(options);
    remove_disk_fixture(path);
}

static void low_memory_combination(void)
{
    char path[] = "/tmp/fastdb-low-memory-config.XXXXXXXX";
    CHECK(mkdtemp(path) != NULL);
    FastDBOptions *options;
    OK(fastdb_options_create(&options));
    OK(fastdb_options_set_profile(options, FASTDB_PROFILE_LOW_MEMORY, FASTDB_MODE_LSM, path));
    OK(fastdb_options_set_operation_metrics(options, true));
    OK(fastdb_options_set_lsm_block_cache(options, 1024 * 1024));
    OK(fastdb_options_set_lsm_flush_threshold(options, 128 * 1024));
    FastDBConfig original;
    OK(fastdb_options_config(options, &original));
    FastDB *db;
    OK(fastdb_open(options, &db));
    OK(fastdb_put(db, "a", 1, "a", 1));
    OK(fastdb_flush(db));
    OK(fastdb_put(db, "z", 1, "z", 1));
    OK(fastdb_flush(db));
    OK(fastdb_close(db));
    FastDBCompactionOptions compact = original.compaction;
    compact.max_working_bytes = 1;
    OK(fastdb_options_set_compaction(options, &compact));
    OK(fastdb_open(options, &db));
    STATUS(fastdb_compact(db), FASTDB_LIMIT_EXCEEDED);
    FastDBStorageStats storage;
    OK(fastdb_storage_stats(db, &storage));
    CHECK(storage.sstable_files == 2);
    FastDBStats stats;
    OK(fastdb_stats(db, &stats));
    CHECK(stats.memory_bytes <= original.limits.max_memory_bytes);
    OK(fastdb_close(db));
    OK(fastdb_options_set_compaction(options, &original.compaction));
    OK(fastdb_open(options, &db));
    OK(fastdb_compact(db));
    expect_value(db, (FastDBSlice){"a", 1}, (FastDBSlice){"a", 1}, 1);
    expect_value(db, (FastDBSlice){"z", 1}, (FastDBSlice){"z", 1}, 2);
    OK(fastdb_close(db));
    fastdb_options_destroy(options);
    remove_disk_fixture(path);
}

static void schema_defaults(void)
{
    FastDBOptions *options;
    OK(fastdb_options_create(&options));
    FastDBConfig config;
    OK(fastdb_options_config(options, &config));
#define DEFAULT(field) printf(#field "=%" PRIu64 "\n", (uint64_t)config.field)
    DEFAULT(limits.max_key_bytes);
    DEFAULT(limits.max_value_bytes);
    DEFAULT(limits.max_memory_bytes);
    DEFAULT(limits.max_batch_operations);
    DEFAULT(limits.max_batch_bytes);
    DEFAULT(limits.max_scan_records);
    DEFAULT(limits.max_scan_bytes);
    DEFAULT(limits.max_open_iterators);
    CHECK(config.mode == FASTDB_MODE_MEMORY && !config.operation_metrics &&
          config.eviction_policy == FASTDB_EVICTION_NONE && config.max_live_bytes == 0);
    puts("mode=\"memory\"\noperation_metrics=false\neviction.policy=\"none\"\neviction.max_live_bytes=0");
    OK(fastdb_options_set_storage(options, FASTDB_MODE_LSM, ".", NULL));
    OK(fastdb_options_config(options, &config));
    DEFAULT(storage.max_wal_segment_bytes);
    DEFAULT(storage.max_wal_frame_bytes);
    DEFAULT(storage.target_block_bytes);
    DEFAULT(storage.max_index_bytes);
    DEFAULT(storage.max_filter_bytes);
    DEFAULT(storage.max_catalog_files);
    DEFAULT(storage.max_catalog_bytes);
    DEFAULT(storage.bloom_bits_per_key);
    DEFAULT(storage.checkpoint_wal_segments);
    DEFAULT(storage.min_free_bytes);
    DEFAULT(storage.max_open_files);
    CHECK(config.storage.durability == FASTDB_DURABILITY_SYNC &&
          config.compression == FASTDB_COMPRESSION_NONE && !config.partitioned_sstables);
    puts("storage.durability=\"sync\"\nstorage.compression=\"none\"\nstorage.partitioned_sstables=false");
    CHECK(config.compaction.enabled && config.compaction_strategy == FASTDB_COMPACTION_LEVELED);
    puts("lsm.compaction.enabled=true\nlsm.compaction_strategy=\"leveled\"");
    printf("lsm.flush_threshold_bytes=%zu\nlsm.arena_chunk_bytes=%zu\nlsm.block_cache_bytes=%zu\n",
           config.flush_threshold_bytes, config.arena_chunk_bytes, config.block_cache_bytes);
#define COMPACTION(field) printf("lsm.compaction." #field "=%" PRIu64 "\n", (uint64_t)config.compaction.field)
    COMPACTION(max_levels);
    COMPACTION(level0_file_trigger);
    COMPACTION(level1_bytes);
    COMPACTION(level_multiplier);
    COMPACTION(max_merge_inputs);
    COMPACTION(max_working_bytes);
    COMPACTION(target_file_bytes);
#undef COMPACTION
    config.storage.durability = FASTDB_DURABILITY_INTERVAL;
    OK(fastdb_options_set_storage(options, FASTDB_MODE_MEMORY_PERSISTENT, ".", &config.storage));
    OK(fastdb_options_config(options, &config));
    DEFAULT(wal_interval_ms);
    config.storage.durability = FASTDB_DURABILITY_GROUP_COMMIT;
    OK(fastdb_options_set_storage(options, FASTDB_MODE_MEMORY_PERSISTENT, ".", &config.storage));
    OK(fastdb_options_config(options, &config));
    DEFAULT(group_commit.max_pending_requests);
    DEFAULT(group_commit.max_pending_bytes);
    DEFAULT(group_commit.collection_delay_ms);
#undef DEFAULT
    fastdb_options_destroy(options);
}

int main(int argc, char **argv)
{
    if (argc == 2 && strcmp(argv[1], "--schema-defaults") == 0) {
        schema_defaults();
        return 0;
    }
    CHECK(argc == 1);
    replace_config();
    memory_config();
    lsm_config();
    checkpoint_config();
    lower_table_caps(FASTDB_MODE_LSM);
    lower_table_caps(FASTDB_MODE_MEMORY_PERSISTENT);
    lower_wal_caps(FASTDB_MODE_LSM);
    lower_wal_caps(FASTDB_MODE_MEMORY_PERSISTENT);
    low_memory_combination();
}
