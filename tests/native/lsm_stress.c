#include "disk_fixture.h"

#include <inttypes.h>
#include <pthread.h>

enum {
    WRITERS = 4,
    PAIR_KEYS = 2 * WRITERS,
    MAX_GROUPS = 16,
    ENGINE_BUDGET = 2 * 1024 * 1024,
    FD_BUDGET = 20
};

typedef struct Workload {
    size_t phases;
    size_t groups;
    size_t batches_per_half;
    size_t scans_per_half;
} Workload;

typedef struct Stress {
    FastDB *db;
    Workload workload;
    pthread_barrier_t phase;
    size_t max_sampled_bytes;
    size_t max_sampled_fds;
} Stress;

typedef struct Writer {
    Stress *stress;
    size_t index;
} Writer;

typedef struct PairKey {
    unsigned char bytes[4];
} PairKey;

static PairKey pair_key(size_t group, size_t writer, size_t side)
{
    return (PairKey){{'p', (unsigned char)group, (unsigned char)writer, side == 0 ? 0 : 255}};
}

static void phase_wait(Stress *stress)
{
    int status = pthread_barrier_wait(&stress->phase);
    CHECK(status == 0 || status == PTHREAD_BARRIER_SERIAL_THREAD);
}

static FastDBOptions *stress_options(const char *path)
{
    FastDBOptions *options;
    OK(fastdb_options_create(&options));
    FastDBLimits limits;
    fastdb_limits_default(&limits);
    limits.max_key_bytes = 16;
    limits.max_value_bytes = 128;
    limits.max_memory_bytes = ENGINE_BUDGET;
    OK(fastdb_options_set_limits(options, &limits));

    FastDBPersistentOptions storage;
    fastdb_persistent_options_default(&storage);
    storage.durability = FASTDB_DURABILITY_SYNC;
    storage.max_wal_segment_bytes = 128 * 1024;
    storage.max_wal_frame_bytes = 4096;
    storage.target_block_bytes = 512;
    storage.max_index_bytes = 16 * 1024;
    storage.max_filter_bytes = 4096;
    storage.max_catalog_files = 32;
    storage.max_catalog_bytes = 16 * 1024;
    storage.max_open_files = FD_BUDGET;
    OK(fastdb_options_set_storage(options, FASTDB_MODE_LSM, path, &storage));
    return options;
}

static void write_pair(FastDB *db, size_t group, size_t writer, uint64_t value)
{
    FastDBBatch *batch;
    OK(fastdb_batch_create(NULL, &batch));
    for (size_t side = 0; side < 2; ++side) {
        PairKey key = pair_key(group, writer, side);
        OK(fastdb_batch_put(batch, key.bytes, sizeof(key.bytes), &value, sizeof(value)));
    }
    OK(fastdb_batch_commit(db, batch));
    fastdb_batch_destroy(batch);
}

static void *write_batches(void *context)
{
    Writer *writer = context;
    Stress *stress = writer->stress;
    Workload workload = stress->workload;
    for (size_t phase = 0; phase < workload.phases; ++phase) {
        size_t group = phase % workload.groups;
        uint64_t value = 2 * (phase / workload.groups) * workload.batches_per_half;
        for (size_t half = 0; half < 2; ++half) {
            phase_wait(stress);
            for (size_t i = 0; i < workload.batches_per_half; ++i)
                write_pair(stress->db, group, writer->index, ++value);
        }
        phase_wait(stress);
    }
    return NULL;
}

static void scan_pairs(FastDB *db, size_t group, uint64_t values[WRITERS], uint64_t revisions[WRITERS])
{
    const unsigned char prefix[] = {'p', (unsigned char)group};
    FastDBIterator *page;
    OK(fastdb_scan_prefix(db, (FastDBSlice){prefix, sizeof(prefix)}, PAIR_KEYS, &page));
    FastDBSlice key, value;
    uint64_t revision;
    for (size_t writer = 0; writer < WRITERS; ++writer) {
        for (size_t side = 0; side < 2; ++side) {
            PairKey expected = pair_key(group, writer, side);
            uint64_t epoch;
            OK(fastdb_iterator_next(page, &key, &value, &revision));
            CHECK(key.size == sizeof(expected.bytes));
            CHECK(memcmp(key.data, expected.bytes, key.size) == 0);
            CHECK(value.size == sizeof(epoch));
            memcpy(&epoch, value.data, sizeof(epoch));
            if (side == 0) {
                CHECK(revision > 0);
                values[writer] = epoch;
                revisions[writer] = revision;
            } else {
                CHECK(epoch == values[writer]);
                CHECK(revision == revisions[writer] + 1);
            }
        }
    }
    STATUS(fastdb_iterator_next(page, &key, &value, &revision), FASTDB_NOT_FOUND);
    CHECK(!fastdb_iterator_has_more(page));
    fastdb_iterator_close(page);
}

static void sample_resources(Stress *stress)
{
    FastDBStats stats;
    OK(fastdb_stats(stress->db, &stats));
    if (stats.memory_bytes > stress->max_sampled_bytes)
        stress->max_sampled_bytes = stats.memory_bytes;
    size_t fds = process_fd_count();
    if (fds > stress->max_sampled_fds)
        stress->max_sampled_fds = fds;
}

static void *read_batches(void *context)
{
    Stress *stress = context;
    Workload workload = stress->workload;
    uint64_t previous[MAX_GROUPS][WRITERS] = {{0}};
    for (size_t phase = 0; phase < workload.phases; ++phase) {
        size_t group = phase % workload.groups;
        for (size_t half = 0; half < 2; ++half) {
            phase_wait(stress);
            uint64_t minimum = (2 * (phase / workload.groups) + half) * workload.batches_per_half;
            for (size_t i = 0; i < workload.scans_per_half; ++i) {
                uint64_t values[WRITERS], revisions[WRITERS];
                scan_pairs(stress->db, group, values, revisions);
                for (size_t writer = 0; writer < WRITERS; ++writer) {
                    CHECK(values[writer] >= previous[group][writer]);
                    CHECK(values[writer] >= minimum && values[writer] <= minimum + workload.batches_per_half);
                    previous[group][writer] = values[writer];
                }
                sample_resources(stress);
            }
        }
        phase_wait(stress);
    }
    return NULL;
}

int main(int argc, char **argv)
{
    CHECK(argc == 1 || (argc == 2 && strcmp(argv[1], "--release") == 0));
    Workload workload = argc == 1 ? (Workload){8, 1, 16, 8} : (Workload){1024, MAX_GROUPS, 512, 16};
    size_t batches = 2 * workload.phases * workload.batches_per_half * WRITERS;
    uint64_t final_value = 2 * (workload.phases / workload.groups) * workload.batches_per_half;
    double start = monotonic_seconds();
    char path[] = "/tmp/fastdb-lsm-stress.XXXXXXXX";
    CHECK(mkdtemp(path) != NULL);
    FastDBOptions *options = stress_options(path);
    size_t baseline_fds = process_fd_count();
    Stress stress = {.workload = workload};
    OK(fastdb_open(options, &stress.db));
    CHECK(pthread_barrier_init(&stress.phase, NULL, WRITERS + 2) == 0);
    for (size_t group = 0; group < workload.groups; ++group) {
        for (size_t i = 0; i < WRITERS; ++i)
            write_pair(stress.db, group, i, 0);
    }

    pthread_t writers[WRITERS], reader;
    Writer args[WRITERS];
    for (size_t i = 0; i < WRITERS; ++i) {
        args[i] = (Writer){&stress, i};
        CHECK(pthread_create(&writers[i], NULL, write_batches, &args[i]) == 0);
    }
    CHECK(pthread_create(&reader, NULL, read_batches, &stress) == 0);
    for (size_t phase = 0; phase < workload.phases; ++phase) {
        phase_wait(&stress);
        phase_wait(&stress);
        /* The first half's writes are ready to flush while the second half runs. */
        OK(fastdb_flush(stress.db));
        OK(fastdb_compact(stress.db));
        phase_wait(&stress);
    }
    for (size_t i = 0; i < WRITERS; ++i)
        CHECK(pthread_join(writers[i], NULL) == 0);
    CHECK(pthread_join(reader, NULL) == 0);
    CHECK(pthread_barrier_destroy(&stress.phase) == 0);

    OK(fastdb_flush(stress.db));
    OK(fastdb_compact(stress.db));
    FastDBStorageStats storage;
    OK(fastdb_storage_stats(stress.db, &storage));
    CHECK(storage.activity.flush_files_published >= workload.phases);
    CHECK(storage.activity.compaction_jobs_published > 0);
    CHECK(storage.activity.compaction_job_errors == 0);

    FastDBStats stats;
    OK(fastdb_stats(stress.db, &stats));
    CHECK(stats.revision == PAIR_KEYS * workload.groups + 2 * batches);
    uint64_t values[WRITERS], revisions[MAX_GROUPS][WRITERS];
    for (size_t group = 0; group < workload.groups; ++group) {
        scan_pairs(stress.db, group, values, revisions[group]);
        for (size_t writer = 0; writer < WRITERS; ++writer)
            CHECK(values[writer] == final_value);
    }
    sample_resources(&stress);
    OK(fastdb_close(stress.db));
    CHECK(process_fd_count() == baseline_fds);

    OK(fastdb_open(options, &stress.db));
    FastDBStats reopened;
    OK(fastdb_stats(stress.db, &reopened));
    CHECK(reopened.revision == stats.revision);
    for (size_t group = 0; group < workload.groups; ++group) {
        for (size_t writer = 0; writer < WRITERS; ++writer) {
            for (size_t side = 0; side < 2; ++side) {
                PairKey key = pair_key(group, writer, side);
                expect_value(stress.db, (FastDBSlice){key.bytes, sizeof(key.bytes)},
                             (FastDBSlice){&final_value, sizeof(final_value)},
                             revisions[group][writer] + side);
            }
        }
    }
    sample_resources(&stress);
    OK(fastdb_close(stress.db));
    CHECK(process_fd_count() == baseline_fds);
    fastdb_options_destroy(options);
    remove_disk_fixture(path);

    CHECK(stress.max_sampled_bytes > 0 && stress.max_sampled_bytes <= ENGINE_BUDGET);
    CHECK(stress.max_sampled_fds > baseline_fds && stress.max_sampled_fds <= baseline_fds + FD_BUDGET);
    printf("LSM stress: batches=%zu scans=%zu live_keys=%zu revision=%" PRIu64
           " flushes=%" PRIu64 " compactions=%" PRIu64 " peak_rss_kib=%ld elapsed_s=%.3f\n"
           "sampled_engine_bytes=%zu engine_cap=%d sampled_process_fds=%zu baseline_fds=%zu fd_cap=%d\n",
           batches, 2 * workload.phases * workload.scans_per_half, PAIR_KEYS * workload.groups,
           stats.revision,
           storage.activity.flush_files_published, storage.activity.compaction_jobs_published,
           process_peak_rss_kib(), monotonic_seconds() - start,
           stress.max_sampled_bytes, ENGINE_BUDGET, stress.max_sampled_fds,
           baseline_fds, FD_BUDGET);
    return 0;
}
