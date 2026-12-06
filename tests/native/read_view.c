#include "disk_fixture.h"
#include "engine.h"
#include "manifest.h"
#include "sstable_format.h"

#include <errno.h>
#include <inttypes.h>

typedef struct ReadGate {
    pthread_mutex_t mutex;
    pthread_cond_t condition;
    pthread_t foreground;
    unsigned writes_until_pause;
    bool entered;
    bool release;
} ReadGate;

typedef struct ReadRequest {
    FastDB *db;
    FastDBStatus expected;
    FastDBSlice value;
    uint64_t revision;
} ReadRequest;

static FDBFsFault hold_open(void *context, FDBFsOp operation, size_t size)
{
    (void)size;
    ReadGate *gate = context;
    if (pthread_equal(pthread_self(), gate->foreground))
        return (FDBFsFault){0};
    CHECK(pthread_mutex_lock(&gate->mutex) == 0);
    bool pause = gate->writes_until_pause == 0 ? operation == FDB_FS_OPEN :
                 operation == FDB_FS_WRITE && --gate->writes_until_pause == 0;
    if (pause && !gate->entered) {
        gate->entered = true;
        CHECK(pthread_cond_signal(&gate->condition) == 0);
        while (!gate->release)
            CHECK(pthread_cond_wait(&gate->condition, &gate->mutex) == 0);
    }
    CHECK(pthread_mutex_unlock(&gate->mutex) == 0);
    return (FDBFsFault){0};
}

static void *read_k(void *arg)
{
    ReadRequest *request = arg;
    void *value;
    size_t size;
    uint64_t revision;
    STATUS(fastdb_get_with_revision(request->db, "k", 1, &value, &size, &revision), request->expected);
    if (request->expected == FASTDB_OK) {
        CHECK(revision == request->revision && size == request->value.size);
        CHECK(memcmp(value, request->value.data, size) == 0);
    } else {
        CHECK(value == NULL && size == 0 && revision == 0);
    }
    fastdb_free(value);
    return NULL;
}

static void wait_read(ReadGate *gate)
{
    CHECK(pthread_mutex_lock(&gate->mutex) == 0);
    while (!gate->entered)
        CHECK(pthread_cond_wait(&gate->condition, &gate->mutex) == 0);
    CHECK(pthread_mutex_unlock(&gate->mutex) == 0);
}

static void finish_read(ReadGate *gate, pthread_t reader)
{
    CHECK(pthread_mutex_lock(&gate->mutex) == 0);
    gate->release = true;
    CHECK(pthread_cond_signal(&gate->condition) == 0);
    CHECK(pthread_mutex_unlock(&gate->mutex) == 0);
    CHECK(pthread_join(reader, NULL) == 0);
}

static void destroy_gate(ReadGate *gate)
{
    CHECK(pthread_cond_destroy(&gate->condition) == 0);
    CHECK(pthread_mutex_destroy(&gate->mutex) == 0);
}

static void collect_tables(const char *path, char names[2][25])
{
    DIR *dir = opendir(path);
    CHECK(dir != NULL);
    size_t count = 0;
    const struct dirent *entry;
    while ((entry = readdir(dir)) != NULL) {
        if (strncmp(entry->d_name, "sst-", 4) == 0) {
            CHECK(count < 2 && strlen(entry->d_name) == 24);
            memcpy(names[count++], entry->d_name, sizeof(*names));
        }
    }
    CHECK(count == 2 && closedir(dir) == 0);
}

static void check_old_files(const char *path, char names[2][25], bool present)
{
    DIR *dir = opendir(path);
    CHECK(dir != NULL);
    for (size_t i = 0; i < 2; ++i) {
        int exists = faccessat(dirfd(dir), names[i], F_OK, 0);
        CHECK(present ? exists == 0 : exists < 0 && errno == ENOENT);
    }
    CHECK(closedir(dir) == 0);
}

static void across_compaction(bool start_with_tombstone)
{
    char path[] = "/tmp/fastdb-read-view.XXXXXXXX";
    CHECK(mkdtemp(path) != NULL);
    FastDBOptions *options = disk_options(path, FASTDB_DURABILITY_SYNC);
    FastDBCompactionOptions policy;
    fastdb_compaction_options_default(&policy);
    policy.max_levels = 2;
    OK(fastdb_options_set_compaction(options, &policy));
    if (start_with_tombstone)
        OK(fastdb_options_set_lsm_block_cache(options, 4096));

    ReadGate gate = {.mutex = PTHREAD_MUTEX_INITIALIZER, .condition = PTHREAD_COND_INITIALIZER,
                     .foreground = pthread_self()};
    const FDBFs fs = {hold_open, &gate};
    FastDB *db;
    OK(fdb_open_with_fs(options, &fs, &db));
    OK(fastdb_put(db, "k", 1, "old", 3));
    OK(fastdb_flush(db));
    OK(fastdb_compact(db));
    if (start_with_tombstone)
        OK(fastdb_delete(db, "k", 1));
    else
        OK(fastdb_put(db, "k", 1, "middle", 6));
    OK(fastdb_flush(db));

    char old_names[2][25];
    collect_tables(path, old_names);
    FastDBStats before, during;
    OK(fastdb_stats(db, &before));
    ReadRequest request = {db, start_with_tombstone ? FASTDB_NOT_FOUND : FASTDB_OK, {"middle", 6}, 2};
    pthread_t reader;
    CHECK(pthread_create(&reader, NULL, read_k, &request) == 0);
    wait_read(&gate);
    OK(fastdb_stats(db, &during));
    CHECK(during.memory_bytes > before.memory_bytes && during.memory_bytes <= 128 * 1024);

    OK(fastdb_compact(db));
    check_old_files(path, old_names, true);
    if (start_with_tombstone)
        expect_missing(db, (FastDBSlice){"k", 1});
    else
        expect_value(db, (FastDBSlice){"k", 1}, (FastDBSlice){"middle", 6}, 2);
    OK(fastdb_put(db, "k", 1, "new", 3));
    expect_value(db, (FastDBSlice){"k", 1}, (FastDBSlice){"new", 3}, 3);
    STATUS(fastdb_flush(db), FASTDB_BUSY);
    STATUS(fastdb_close(db), FASTDB_BUSY);

    finish_read(&gate, reader);
    OK(fastdb_flush(db));
    check_old_files(path, old_names, false);
    OK(fastdb_close(db));
    destroy_gate(&gate);
    OK(fastdb_open(options, &db));
    expect_value(db, (FastDBSlice){"k", 1}, (FastDBSlice){"new", 3}, 3);
    OK(fastdb_close(db));
    fastdb_options_destroy(options);
    remove_disk_fixture(path);
}

static void wait_worker_flush(FastDB *db)
{
    CHECK(pthread_mutex_lock(&db->mutex) == 0);
    while ((db->tree.count != 0 || db->flush->frozen.count != 0) && db->flush->error == FASTDB_OK)
        CHECK(pthread_cond_wait(&db->flush->condition, &db->mutex) == 0);
    CHECK(db->flush->error == FASTDB_OK);
    CHECK(pthread_mutex_unlock(&db->mutex) == 0);
}

static void across_background_flush(void)
{
    char path[] = "/tmp/fastdb-read-worker.XXXXXXXX";
    CHECK(mkdtemp(path) != NULL);
    FastDBOptions *options = disk_options(path, FASTDB_DURABILITY_SYNC);
    FastDB *db;
    OK(fastdb_open(options, &db));
    OK(fastdb_put(db, "k", 1, "old", 3));
    OK(fastdb_flush(db));
    OK(fastdb_close(db));

    size_t threshold;
    CHECK(fdb_node_size((FastDBSlice){"w", 1}, (FastDBSlice){0}, &threshold));
    OK(fastdb_options_set_lsm_flush_threshold(options, threshold));
    ReadGate gate = {.mutex = PTHREAD_MUTEX_INITIALIZER, .condition = PTHREAD_COND_INITIALIZER,
                     .foreground = pthread_self()};
    const FDBFs fs = {hold_open, &gate};
    OK(fdb_open_with_fs(options, &fs, &db));
    ReadRequest request = {db, FASTDB_OK, {"old", 3}, 1};
    pthread_t reader;
    CHECK(pthread_create(&reader, NULL, read_k, &request) == 0);
    wait_read(&gate);
    OK(fastdb_put(db, "w", 1, NULL, 0));
    wait_worker_flush(db);
    expect_value(db, (FastDBSlice){"w", 1}, (FastDBSlice){0}, 2);
    OK(fastdb_put(db, "x", 1, NULL, 0));
    STATUS(fastdb_put(db, "y", 1, NULL, 0), FASTDB_BUSY);
    STATUS(fastdb_flush(db), FASTDB_BUSY);

    finish_read(&gate, reader);
    wait_worker_flush(db);
    expect_value(db, (FastDBSlice){"x", 1}, (FastDBSlice){0}, 3);
    expect_missing(db, (FastDBSlice){"y", 1});
    OK(fastdb_close(db));
    destroy_gate(&gate);
    fastdb_options_destroy(options);
    remove_disk_fixture(path);
}

static void *compact_db(void *arg)
{
    OK(fastdb_compact(arg));
    return NULL;
}

static void writes_during_compaction(void)
{
    char path[] = "/tmp/fastdb-compaction-write.XXXXXXXX";
    CHECK(mkdtemp(path) != NULL);
    FastDBOptions *options = disk_options(path, FASTDB_DURABILITY_SYNC);
    FastDBCompactionOptions policy;
    fastdb_compaction_options_default(&policy);
    policy.max_levels = 2;
    OK(fastdb_options_set_compaction(options, &policy));
    ReadGate gate = {.mutex = PTHREAD_MUTEX_INITIALIZER, .condition = PTHREAD_COND_INITIALIZER,
                     .foreground = pthread_self(), .writes_until_pause = 2};
    const FDBFs fs = {hold_open, &gate};
    FastDB *db;
    OK(fdb_open_with_fs(options, &fs, &db));
    OK(fastdb_put(db, "k", 1, "old", 3));
    OK(fastdb_flush(db));
    pthread_t compactor;
    CHECK(pthread_create(&compactor, NULL, compact_db, db) == 0);
    wait_read(&gate);
    expect_value(db, (FastDBSlice){"k", 1}, (FastDBSlice){"old", 3}, 1);
    char large[120] = {1};
    OK(fastdb_put(db, "a", 1, large, sizeof(large)));
    OK(fastdb_put(db, "b", 1, large, sizeof(large)));
    OK(fastdb_put(db, "c", 1, large, sizeof(large)));
    OK(fastdb_delete(db, "k", 1));
    STATUS(fastdb_compact(db), FASTDB_BUSY);
    STATUS(fastdb_flush(db), FASTDB_BUSY);
    STATUS(fastdb_close(db), FASTDB_BUSY);
    finish_read(&gate, compactor);
    OK(fastdb_put(db, "d", 1, NULL, 0));
    OK(fastdb_close(db));
    destroy_gate(&gate);
    OK(fastdb_open(options, &db));
    expect_missing(db, (FastDBSlice){"k", 1});
    expect_value(db, (FastDBSlice){"a", 1}, (FastDBSlice){large, sizeof(large)}, 2);
    expect_value(db, (FastDBSlice){"c", 1}, (FastDBSlice){large, sizeof(large)}, 4);
    expect_value(db, (FastDBSlice){"d", 1}, (FastDBSlice){0}, 6);
    OK(fastdb_close(db));
    fastdb_options_destroy(options);
    remove_disk_fixture(path);
}

static void snapshot_during_mask_reclamation(void)
{
    char path[] = "/tmp/fastdb-mask-read.XXXXXXXX";
    CHECK(mkdtemp(path) != NULL);
    FastDBOptions *options = disk_options(path, FASTDB_DURABILITY_SYNC);
    FastDBCompactionOptions policy;
    fastdb_compaction_options_default(&policy);
    policy.max_levels = 2;
    OK(fastdb_options_set_compaction(options, &policy));
    ReadGate gate = {.mutex = PTHREAD_MUTEX_INITIALIZER, .condition = PTHREAD_COND_INITIALIZER,
                     .foreground = pthread_self(), .writes_until_pause = 2};
    const FDBFs fs = {hold_open, &gate};
    FastDB *db;
    OK(fdb_open_with_fs(options, &fs, &db));
    OK(fastdb_put(db, "a", 1, "old", 3));
    OK(fastdb_flush(db));
    OK(fastdb_compact(db));
    OK(fastdb_delete(db, "a", 1));
    OK(fastdb_put(db, "z", 1, "guard", 5));
    OK(fastdb_flush(db));
    char old_names[2][25];
    collect_tables(path, old_names);

    pthread_t compactor;
    CHECK(pthread_create(&compactor, NULL, compact_db, db) == 0);
    wait_read(&gate);
    FastDBSnapshot *snapshot;
    OK(fastdb_snapshot_create(db, &snapshot));
    CHECK(fastdb_snapshot_revision(snapshot) == 3);
    OK(fastdb_put(db, "a", 1, "fresh", 5));
    finish_read(&gate, compactor);

    check_old_files(path, old_names, true);
    void *value;
    size_t size;
    uint64_t revision;
    STATUS(fastdb_snapshot_get(snapshot, "a", 1, &value, &size, &revision), FASTDB_NOT_FOUND);
    CHECK(value == NULL && size == 0 && revision == 0);
    expect_value(db, (FastDBSlice){"a", 1}, (FastDBSlice){"fresh", 5}, 4);
    fastdb_snapshot_release(snapshot);
    OK(fastdb_close(db));
    check_old_files(path, old_names, false);
    destroy_gate(&gate);
    OK(fastdb_open(options, &db));
    expect_value(db, (FastDBSlice){"a", 1}, (FastDBSlice){"fresh", 5}, 4);
    expect_value(db, (FastDBSlice){"z", 1}, (FastDBSlice){"guard", 5}, 3);
    OK(fastdb_close(db));
    fastdb_options_destroy(options);
    remove_disk_fixture(path);
}

static uint64_t verify_merge_levels(const char *path, const FastDBOptions *options,
                                    bool after_merge, uint64_t minimum_file_bytes)
{
    FDBDirectory directory;
    OK(fdb_dir_lock(path, NULL, &directory));
    const FDBManifestLimits limits = {options->storage.max_catalog_files,
                                      options->storage.max_catalog_bytes,
                                      options->limits.max_key_bytes, 3};
    FDBManifestLoad catalog;
    OK(fdb_manifest_load(&directory, &limits, &catalog));
    size_t counts[3] = {0};
    uint64_t bytes = 0;
    for (size_t i = 0; i < catalog.view.count; ++i) {
        const FDBManifestEntry *entry = &catalog.view.entries[i];
        if (entry->kind != FDB_FILE_SSTABLE)
            continue;
        CHECK(entry->level < 3 && entry->bytes >= minimum_file_bytes);
        ++counts[entry->level];
        bytes += entry->bytes;
    }
    if (counts[0] != 0 || counts[1] != (after_merge ? 0U : 1U) || counts[2] != 1)
        fprintf(stderr, "unexpected merge layout: after=%d L0=%zu L1=%zu L2=%zu bytes=%" PRIu64 "\n",
                after_merge, counts[0], counts[1], counts[2], bytes);
    CHECK(counts[0] == 0 && counts[1] == (after_merge ? 0U : 1U) && counts[2] == 1);
    fdb_manifest_release(&catalog);
    OK(fdb_dir_close(&directory));
    return bytes;
}

static size_t check_merge_backpressure(FastDB *db, const unsigned char *payload, size_t size)
{
    for (size_t i = 0; i < 256; ++i) {
        FastDBStats before, after;
        OK(fastdb_stats(db, &before));
        FastDBBatch *batch;
        OK(fastdb_batch_create(NULL, &batch));
        const unsigned char left[] = {'x', (unsigned char)i, 0};
        const unsigned char right[] = {'x', (unsigned char)i, 1};
        OK(fastdb_batch_put(batch, left, sizeof(left), payload, size));
        OK(fastdb_batch_put(batch, right, sizeof(right), payload, size));
        FastDBStatus status = fastdb_batch_commit(db, batch);
        fastdb_batch_destroy(batch);
        if (status == FASTDB_OK)
            continue;
        CHECK(status == FASTDB_LIMIT_EXCEEDED && i > 0);
        OK(fastdb_stats(db, &after));
        CHECK(after.revision == before.revision && after.memory_bytes == before.memory_bytes);
        expect_missing(db, (FastDBSlice){left, sizeof(left)});
        expect_missing(db, (FastDBSlice){right, sizeof(right)});
        STATUS(fastdb_flush(db), FASTDB_BUSY);
        STATUS(fastdb_compact(db), FASTDB_BUSY);
        return i;
    }
    CHECK(false);
    return 0;
}

static void merge_larger_than_memory(bool release_scale)
{
    const unsigned int records_per_flush = release_scale ? 48 : 14;
    const unsigned int flushes = release_scale ? 32 : 10;
    const unsigned int records = records_per_flush * flushes;
    const size_t memory_cap = release_scale ? 1024 * 1024 : 256 * 1024;
    const size_t fd_cap = 10;
    const uint64_t initial_revision = records + flushes;
    const uint64_t before_merge_revision = initial_revision + (release_scale ? 3 : 2);
    const size_t baseline_fds = process_fd_count();
    const double start = monotonic_seconds();
    char path[] = "/tmp/fastdb-large-merge.XXXXXXXX";
    CHECK(mkdtemp(path) != NULL);
    FastDBOptions *options;
    OK(fastdb_options_create(&options));
    FastDBLimits limits;
    fastdb_limits_default(&limits);
    limits.max_memory_bytes = memory_cap;
    limits.max_key_bytes = 32;
    unsigned char payload[8192];
    const size_t payload_size = release_scale ? sizeof(payload) : 2048;
    memset(payload, 0xDB, sizeof(payload));
    limits.max_value_bytes = payload_size;
    OK(fastdb_options_set_limits(options, &limits));
    FastDBPersistentOptions storage;
    fastdb_persistent_options_default(&storage);
    storage.max_wal_segment_bytes = (release_scale ? 2048 : 64) * 1024;
    storage.max_wal_frame_bytes = (release_scale ? 16 : 8) * 1024;
    storage.target_block_bytes = (release_scale ? 32 : 4) * 1024;
    storage.max_index_bytes = (release_scale ? 32 : 12) * 1024;
    storage.max_filter_bytes = 8 * 1024;
    storage.max_catalog_files = 16;
    storage.max_catalog_bytes = 2048;
    storage.max_open_files = fd_cap;
    OK(fastdb_options_set_storage(options, FASTDB_MODE_LSM, path, &storage));
    if (release_scale)
        OK(fastdb_options_set_partitioned_sstables(options, true));
    FastDBCompactionOptions policy;
    fastdb_compaction_options_default(&policy);
    policy.max_levels = 3;
    policy.level0_file_trigger = 1;
    policy.level1_bytes = (release_scale ? 16 * 1024 : 512) * 1024;
    policy.target_file_bytes = policy.level1_bytes;
    OK(fastdb_options_set_compaction(options, &policy));

    FastDB *db;
    OK(fastdb_open(options, &db));
    for (unsigned int i = 0; i < records; ++i) {
        const unsigned char key[] = {'k', (unsigned char)(i >> 8), (unsigned char)i};
        payload[0] = (unsigned char)i;
        payload[1] = (unsigned char)(i >> 8);
        OK(fastdb_put(db, key, sizeof(key), payload, payload_size));
        if ((i + 1) % records_per_flush == 0) {
            /* Keep successive runs overlapping as the last-level table grows. */
            OK(fastdb_put(db, "z", 1, NULL, 0));
            OK(fastdb_flush(db));
            /* Leave the last eight runs in L1 for a second large input. */
            if (!release_scale || (i + 1) / records_per_flush <= flushes - 8)
                OK(fastdb_compact(db));
        }
    }
    const unsigned char update[] = {'k', 0, 0}, deleted[] = {'k', 0, 1}, concurrent[] = {'k', 0, 2};
    OK(fastdb_put(db, update, sizeof(update), "before", 6));
    OK(fastdb_delete(db, deleted, sizeof(deleted)));
    if (release_scale)
        OK(fastdb_put(db, "z", 1, NULL, 0));
    /* Automatic promotion leaves the new run in L1, overlapping the L2 run. */
    OK(fastdb_flush(db));
    OK(fastdb_close(db));
    uint64_t input_bytes = verify_merge_levels(path, options, false, release_scale ? 2 * memory_cap : 0);
    CHECK(input_bytes > memory_cap * (release_scale ? 10 : 1));

    ReadGate gate = {.mutex = PTHREAD_MUTEX_INITIALIZER, .condition = PTHREAD_COND_INITIALIZER,
                     .foreground = pthread_self(), .writes_until_pause = 2};
    const FDBFs fs = {hold_open, &gate};
    OK(fdb_open_with_fs(options, &fs, &db));
    FastDBSnapshot *snapshot;
    OK(fastdb_snapshot_create(db, &snapshot));
    CHECK(fastdb_snapshot_revision(snapshot) == before_merge_revision);
    FastDBStats before, merging, during;
    OK(fastdb_stats(db, &before));
    double merge_start = monotonic_seconds();
    pthread_t compactor;
    CHECK(pthread_create(&compactor, NULL, compact_db, db) == 0);
    wait_read(&gate);
    OK(fastdb_stats(db, &merging));
    CHECK(merging.memory_bytes > before.memory_bytes && merging.memory_bytes <= memory_cap);
    expect_value(db, (FastDBSlice){update, sizeof(update)}, (FastDBSlice){"before", 6},
                 initial_revision + 1);
    expect_missing(db, (FastDBSlice){deleted, sizeof(deleted)});
    OK(fastdb_put(db, update, sizeof(update), "during", 6));
    OK(fastdb_delete(db, concurrent, sizeof(concurrent)));
    OK(fastdb_stats(db, &during));
    CHECK(during.record_count == 2 && during.memory_bytes > merging.memory_bytes &&
          during.memory_bytes <= memory_cap);
    unsigned char pressure[4096] = {0xBC};
    size_t pressure_batches = release_scale ? check_merge_backpressure(db, pressure, sizeof(pressure)) : 0;
    OK(fastdb_stats(db, &during));
    CHECK(during.memory_bytes <= memory_cap);
    size_t merge_fds = process_fd_count();
    CHECK(merge_fds > baseline_fds && merge_fds <= baseline_fds + fd_cap);
    finish_read(&gate, compactor);
    double merge_elapsed = monotonic_seconds() - merge_start;

    FastDBStorageStats storage_stats;
    OK(fastdb_storage_stats(db, &storage_stats));
    CHECK(storage_stats.activity.compaction_input_bytes == input_bytes);

    void *value;
    size_t size;
    uint64_t revision;
    OK(fastdb_snapshot_get(snapshot, update, sizeof(update), &value, &size, &revision));
    CHECK(size == 6 && memcmp(value, "before", 6) == 0 && revision == initial_revision + 1);
    fastdb_free(value);
    OK(fastdb_snapshot_get(snapshot, concurrent, sizeof(concurrent), &value, &size, &revision));
    payload[0] = 2;
    payload[1] = 0;
    CHECK(size == payload_size && memcmp(value, payload, size) == 0 && revision == 3);
    fastdb_free(value);
    fastdb_snapshot_release(snapshot);
    expect_value(db, (FastDBSlice){update, sizeof(update)}, (FastDBSlice){"during", 6},
                 before_merge_revision + 1);
    expect_missing(db, (FastDBSlice){concurrent, sizeof(concurrent)});
    OK(fastdb_close(db));
    CHECK(process_fd_count() == baseline_fds);
    destroy_gate(&gate);
    uint64_t output_bytes = verify_merge_levels(path, options, true, 0);
    CHECK(output_bytes > memory_cap * (release_scale ? 10 : 1));
    CHECK(storage_stats.activity.compaction_output_bytes == output_bytes);

    OK(fastdb_open(options, &db));
    expect_value(db, (FastDBSlice){update, sizeof(update)}, (FastDBSlice){"during", 6},
                 before_merge_revision + 1);
    expect_missing(db, (FastDBSlice){deleted, sizeof(deleted)});
    expect_missing(db, (FastDBSlice){concurrent, sizeof(concurrent)});
    for (unsigned int i = 3; i < records; ++i) {
        const unsigned char key[] = {'k', (unsigned char)(i >> 8), (unsigned char)i};
        payload[0] = (unsigned char)i;
        payload[1] = (unsigned char)(i >> 8);
        expect_value(db, (FastDBSlice){key, sizeof(key)}, (FastDBSlice){payload, payload_size},
                     i + i / records_per_flush + 1);
    }
    expect_value(db, (FastDBSlice){"z", 1}, (FastDBSlice){0},
                 release_scale ? before_merge_revision : initial_revision);
    for (size_t i = 0; i < pressure_batches; ++i) {
        for (unsigned char side = 0; side < 2; ++side) {
            const unsigned char key[] = {'x', (unsigned char)i, side};
            expect_value(db, (FastDBSlice){key, sizeof(key)}, (FastDBSlice){pressure, sizeof(pressure)},
                         before_merge_revision + 3 + 2 * i + side);
        }
    }
    if (release_scale) {
        const unsigned char left[] = {'x', (unsigned char)pressure_batches, 0};
        const unsigned char right[] = {'x', (unsigned char)pressure_batches, 1};
        expect_missing(db, (FastDBSlice){left, sizeof(left)});
        expect_missing(db, (FastDBSlice){right, sizeof(right)});
    }
    FastDBStats reopened;
    OK(fastdb_stats(db, &reopened));
    CHECK(reopened.revision == before_merge_revision + 2 + 2 * pressure_batches &&
          reopened.memory_bytes <= memory_cap);
    OK(fastdb_close(db));
    CHECK(process_fd_count() == baseline_fds);
    fastdb_options_destroy(options);
    remove_disk_fixture(path);
    printf("streaming merge: records=%u inputs=%" PRIu64 " output=%" PRIu64 " revision=%" PRIu64
           " pressure_batches=%zu\nengine_before=%zu engine_merging=%zu engine_with_writes=%zu engine_cap=%zu"
           " pinned_process_fds=%zu baseline_fds=%zu fd_cap=%zu peak_rss_kib=%ld"
           " merge_elapsed_s=%.3f total_elapsed_s=%.3f\n",
           records, input_bytes, output_bytes, reopened.revision, pressure_batches,
           before.memory_bytes, merging.memory_bytes, during.memory_bytes, memory_cap,
           merge_fds, baseline_fds, fd_cap, process_peak_rss_kib(), merge_elapsed,
           monotonic_seconds() - start);
}

typedef struct BlockReads {
    size_t block_size;
    size_t reads;
    bool fail;
} BlockReads;

static FDBFsFault count_block_reads(void *context, FDBFsOp operation, size_t size)
{
    BlockReads *probe = context;
    if (operation == FDB_FS_READ && size == probe->block_size) {
        ++probe->reads;
        if (probe->fail)
            return (FDBFsFault){.error = EIO};
    }
    return (FDBFsFault){0};
}

static void *repeat_cache_hits(void *arg)
{
    for (size_t i = 0; i < 100; ++i)
        read_k(arg);
    return NULL;
}

static void verify_disk_block_cache(void)
{
    char first[] = "/tmp/fastdb-cache-a.XXXXXXXX", second[] = "/tmp/fastdb-cache-b.XXXXXXXX";
    CHECK(mkdtemp(first) != NULL && mkdtemp(second) != NULL);
    FastDBOptions *a = disk_options(first, FASTDB_DURABILITY_SYNC);
    FastDBOptions *b = disk_options(second, FASTDB_DURABILITY_SYNC);
    FastDBOptions *memory;
    OK(fastdb_options_create(&memory));
    STATUS(fastdb_options_set_lsm_block_cache(memory, 4096), FASTDB_INVALID_ARGUMENT);
    fastdb_options_destroy(memory);
    STATUS(fastdb_options_set_lsm_block_cache(a, SIZE_MAX), FASTDB_INVALID_ARGUMENT);
    STATUS(fastdb_options_set_lsm_block_cache(a, 1), FASTDB_INVALID_ARGUMENT);
    OK(fastdb_options_set_lsm_block_cache(a, 4096));
    OK(fastdb_options_set_lsm_block_cache(b, 4096));
    const unsigned char old[96] = {1}, other[96] = {2};
    const size_t block_size = SST_BLOCK_HEADER_BYTES + FDB_RECORD_HEADER_BYTES + 1 +
                              sizeof(old) + SST_OFFSET_BYTES;
    BlockReads probe = {.block_size = block_size};
    const FDBFs fs = {count_block_reads, &probe};
    FastDB *left, *right;
    OK(fastdb_open(NULL, &left));
    FastDBBlockCacheStats stats;
    OK(fastdb_block_cache_stats(left, &stats));
    CHECK(stats.hits == 0 && stats.misses == 0 && stats.evictions == 0 &&
          stats.entries == 0 && stats.memory_bytes == 0 && stats.max_bytes == 0);
    OK(fastdb_close(left));
    OK(fdb_open_with_fs(a, &fs, &left));
    OK(fastdb_open(b, &right));
    OK(fastdb_put(left, "k", 1, old, sizeof(old)));
    OK(fastdb_flush(left));
    OK(fastdb_put(right, "k", 1, other, sizeof(other)));
    OK(fastdb_flush(right));
    OK(fastdb_block_cache_stats(left, &stats));
    CHECK(stats.hits == 0 && stats.misses == 0 && stats.entries == 0 && stats.max_bytes == 4096);
    size_t baseline = stats.memory_bytes;
    FastDBStats db_stats;
    OK(fastdb_stats(left, &db_stats));
    CHECK(db_stats.memory_bytes >= stats.max_bytes);

    probe.reads = 0;
    probe.fail = true;
    void *value;
    size_t size;
    STATUS(fastdb_get(left, "k", 1, &value, &size), FASTDB_IO_ERROR);
    CHECK(value == NULL && size == 0 && probe.reads == 1);
    OK(fastdb_block_cache_stats(left, &stats));
    CHECK(stats.misses == 1 && stats.hits == 0 && stats.entries == 0 &&
          stats.memory_bytes == baseline);
    probe.fail = false;
    expect_value(left, (FastDBSlice){"k", 1}, (FastDBSlice){old, sizeof(old)}, 1);
    CHECK(probe.reads == 2);
    expect_value(right, (FastDBSlice){"k", 1}, (FastDBSlice){other, sizeof(other)}, 1);
    OK(fastdb_block_cache_stats(right, &stats));
    CHECK(stats.misses == 1 && stats.hits == 0 && stats.entries == 1);
    ReadRequest request = {right, FASTDB_OK, {other, sizeof(other)}, 1};
    pthread_t reader;
    CHECK(pthread_create(&reader, NULL, repeat_cache_hits, &request) == 0);
    repeat_cache_hits(&request);
    OK(fastdb_block_cache_stats(right, &stats));
    CHECK(stats.hits >= 100 && stats.hits <= 200 && stats.misses == 1);
    CHECK(pthread_join(reader, NULL) == 0);
    OK(fastdb_block_cache_stats(right, &stats));
    CHECK(stats.hits == 200 && stats.misses == 1 && stats.entries == 1);
    probe.fail = true;
    expect_value(left, (FastDBSlice){"k", 1}, (FastDBSlice){old, sizeof(old)}, 1);
    CHECK(probe.reads == 2);
    OK(fastdb_block_cache_stats(left, &stats));
    CHECK(stats.misses == 2 && stats.hits == 1 && stats.entries == 1 &&
          stats.memory_bytes > baseline && stats.memory_bytes <= stats.max_bytes);
    FastDBIterator *page;
    OK(fastdb_scan_prefix(left, (FastDBSlice){"k", 1}, 1, &page));
    FastDBSlice key, record;
    uint64_t revision;
    OK(fastdb_iterator_next(page, &key, &record, &revision));
    CHECK(revision == 1 && key.size == 1 && memcmp(key.data, "k", 1) == 0 &&
          record.size == sizeof(old) && memcmp(record.data, old, record.size) == 0);
    fastdb_iterator_close(page);
    CHECK(probe.reads == 2);

    probe.fail = false;
    FastDBSnapshot *snapshot;
    OK(fastdb_snapshot_create(left, &snapshot));
    OK(fastdb_put(left, "k", 1, other, sizeof(other)));
    OK(fastdb_flush(left));
    OK(fastdb_compact(left));
    expect_value(left, (FastDBSlice){"k", 1}, (FastDBSlice){other, sizeof(other)}, 2);
    OK(fastdb_snapshot_get(snapshot, "k", 1, &value, &size, &revision));
    CHECK(revision == 1 && size == sizeof(old) && memcmp(value, old, size) == 0);
    fastdb_free(value);
    fastdb_snapshot_release(snapshot);
    OK(fastdb_close(left));
    OK(fastdb_close(right));
    OK(fastdb_open(a, &left));
    OK(fastdb_block_cache_stats(left, &stats));
    CHECK(stats.misses == 0 && stats.hits == 0 && stats.entries == 0);
    expect_value(left, (FastDBSlice){"k", 1}, (FastDBSlice){other, sizeof(other)}, 2);
    OK(fastdb_close(left));
    fastdb_options_destroy(a);
    fastdb_options_destroy(b);
    remove_disk_fixture(first);
    remove_disk_fixture(second);
}

int main(int argc, char **argv)
{
    CHECK(argc == 1 || (argc == 2 && strcmp(argv[1], "--large-merge") == 0));
    if (argc == 2) {
        merge_larger_than_memory(true);
        return 0;
    }
    across_compaction(false);
    across_compaction(true);
    across_background_flush();
    writes_during_compaction();
    snapshot_during_mask_reclamation();
    merge_larger_than_memory(false);
    verify_disk_block_cache();
}
