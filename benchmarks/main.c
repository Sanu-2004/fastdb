#include "bench.h"
#include "monotonic.h"

#include <dirent.h>
#include <errno.h>
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/resource.h>
#include <unistd.h>

enum { MAX_THREADS = 64, MAX_KEY_BYTES = 4096 };

typedef struct Run {
    const Settings *settings;
    FastDB *db;
    const unsigned char *value;
    pthread_mutex_t gate;
    pthread_cond_t ready;
    bool started;
    uint64_t deadline;
    atomic_bool stop;
} Run;

typedef struct Worker {
    Run *run;
    size_t offset, limit, count;
    uint64_t seed, checksum, reads, writes, misses, busy_retries;
    uint64_t read_max_ns, write_max_ns;
    uint64_t *samples;
    FastDBStatus status;
} Worker;

typedef struct Measurement {
    FastDBStorageStats storage;
    FastDBRequestStats requests;
    FastDBBlockCacheStats cache;
    FastDBStats engine;
} Measurement;

static uint64_t random_word(Worker *worker)
{
    uint64_t x = (worker->seed += UINT64_C(0x9e3779b97f4a7c15));
    x = (x ^ (x >> 30)) * UINT64_C(0xbf58476d1ce4e5b9);
    x = (x ^ (x >> 27)) * UINT64_C(0x94d049bb133111eb);
    return x ^ (x >> 31);
}

static uint64_t selected_id(Worker *worker, bool reading)
{
    const Settings *settings = worker->run->settings;
    if (settings->workload == SEQUENTIAL || (settings->workload == MIXED && !reading))
        return (worker->offset + worker->count) % settings->records;
    uint64_t span = settings->records;
    if (settings->workload == HOT_KEY && random_word(worker) % 10 != 0)
        span = span >= 100 ? span / 100 : 1;
    return random_word(worker) % span;
}

static void encode_key(unsigned char *key, uint64_t id)
{
    for (size_t i = 0; i < 8; ++i)
        key[i] = (unsigned char)(id >> (56 - 8 * i));
}

static FastDBStatus pause_on_busy(uint64_t *retries)
{
    ++*retries;
    const struct timespec delay = {.tv_nsec = 1000000};
    return nanosleep(&delay, NULL) == 0 || errno == EINTR ? FASTDB_OK : FASTDB_IO_ERROR;
}

static FastDBStatus put(Run *run, const unsigned char *key, uint64_t *retries)
{
    for (size_t attempt = 0; attempt <= 100; ++attempt) {
        FastDBStatus status = fastdb_put(run->db, key, (size_t)run->settings->key_bytes,
                                         run->value, (size_t)run->settings->value_bytes);
        if (status != FASTDB_BUSY || attempt == 100)
            return status;
        status = pause_on_busy(retries);
        if (status != FASTDB_OK)
            return status;
    }
    return FASTDB_BUSY;
}

static FastDBStatus check_get(Run *run, const unsigned char *key, bool missing)
{
    void *out;
    size_t size;
    FastDBStatus status = fastdb_get(run->db, key, (size_t)run->settings->key_bytes, &out, &size);
    if (status == FASTDB_OK) {
        bool correct = !missing && size == run->settings->value_bytes &&
                       memcmp(out, run->value, size) == 0;
        fastdb_free(out);
        return correct ? FASTDB_OK : FASTDB_CORRUPTION;
    }
    if (status == FASTDB_NOT_FOUND)
        return missing ? FASTDB_OK : FASTDB_CORRUPTION;
    return status;
}

static void execute(Worker *worker)
{
    Run *run = worker->run;
    const Settings *settings = run->settings;
    unsigned char key[MAX_KEY_BYTES] = {0};
    worker->checksum = UINT64_C(0xcbf29ce484222325);
    bool missing = settings->workload == NEGATIVE;
    while (worker->count < worker->limit && !atomic_load_explicit(&run->stop, memory_order_relaxed)) {
        uint64_t start = 0, end;
        if (worker->samples != NULL) {
            if (!fdb_monotonic_ns(&start)) {
                worker->status = FASTDB_IO_ERROR;
                break;
            }
            if (start >= run->deadline)
                break;
        }
        bool reading = random_word(worker) % 100 < settings->read_percent;
        uint64_t id = 2 * selected_id(worker, reading) + (missing ? 1 : 0);
        encode_key(key, id);
        worker->status = reading ? check_get(run, key, missing) :
                                  put(run, key, &worker->busy_retries);
        if (worker->status != FASTDB_OK)
            break;
        if (worker->samples != NULL) {
            if (!fdb_monotonic_ns(&end) || end < start) {
                worker->status = FASTDB_IO_ERROR;
                break;
            }
            uint64_t latency = end - start;
            worker->samples[worker->count] = latency;
            uint64_t *maximum = reading ? &worker->read_max_ns : &worker->write_max_ns;
            if (latency > *maximum)
                *maximum = latency;
        }
        worker->reads += reading;
        worker->writes += !reading;
        worker->misses += missing;
        worker->checksum = (worker->checksum ^ (2 * id + (reading ? 1 : 0))) * UINT64_C(0x100000001b3);
        ++worker->count;
    }
    if (worker->status != FASTDB_OK)
        atomic_store_explicit(&run->stop, true, memory_order_relaxed);
}

static void *work(void *context)
{
    Worker *worker = context;
    Run *run = worker->run;
    pthread_mutex_lock(&run->gate);
    while (!run->started)
        pthread_cond_wait(&run->ready, &run->gate);
    pthread_mutex_unlock(&run->gate);
    execute(worker);
    return NULL;
}

static int compare_latency(const void *left, const void *right)
{
    uint64_t a = *(const uint64_t *)left, b = *(const uint64_t *)right;
    return (a > b) - (a < b);
}

static uint64_t percentile(const uint64_t *samples, size_t count, size_t percent)
{
    return count == 0 ? 0 : samples[(count * percent + 99) / 100 - 1];
}

static FastDBStatus timed_run(Run *run, Report *report)
{
    size_t total = (size_t)run->settings->operations, threads = (size_t)run->settings->threads;
    uint64_t *samples = malloc(total * sizeof(*samples));
    if (samples == NULL)
        return FASTDB_OUT_OF_MEMORY;
    if (pthread_mutex_init(&run->gate, NULL) != 0) {
        free(samples);
        return FASTDB_IO_ERROR;
    }
    if (pthread_cond_init(&run->ready, NULL) != 0) {
        pthread_mutex_destroy(&run->gate);
        free(samples);
        return FASTDB_IO_ERROR;
    }
    Worker workers[MAX_THREADS];
    pthread_t ids[MAX_THREADS];
    size_t launched = 0, offset = 0;
    for (; launched < threads; ++launched) {
        size_t limit = total / threads + (launched < total % threads ? 1 : 0);
        workers[launched] = (Worker){.run = run, .offset = offset, .limit = limit,
            .seed = run->settings->seed ^ ((uint64_t)launched * UINT64_C(0x9e3779b97f4a7c15)),
            .samples = samples + offset};
        if (pthread_create(&ids[launched], NULL, work, &workers[launched]) != 0)
            break;
        offset += limit;
    }
    uint64_t start = 0, end;
    FastDBStatus status = FASTDB_OK;
    pthread_mutex_lock(&run->gate);
    if (launched != threads || !fdb_monotonic_ns(&start)) {
        atomic_store_explicit(&run->stop, true, memory_order_relaxed);
        status = FASTDB_IO_ERROR;
    }
    uint64_t duration = run->settings->duration_ms * UINT64_C(1000000);
    run->deadline = duration != 0 && duration <= UINT64_MAX - start ? start + duration : UINT64_MAX;
    run->started = true;
    pthread_cond_broadcast(&run->ready);
    pthread_mutex_unlock(&run->gate);
    for (size_t i = 0; i < launched; ++i) {
        if (pthread_join(ids[i], NULL) != 0)
            abort(); /* Joining a successfully started, joinable worker is an invariant. */
    }
    if (!fdb_monotonic_ns(&end) || end <= start)
        status = FASTDB_IO_ERROR;
    else
        report->elapsed_ns = end - start;
    pthread_cond_destroy(&run->ready);
    pthread_mutex_destroy(&run->gate);

    size_t completed = 0;
    for (size_t i = 0; i < launched; ++i) {
        Worker *worker = &workers[i];
        if (status == FASTDB_OK && worker->status != FASTDB_OK)
            status = worker->status;
        memmove(samples + completed, worker->samples, worker->count * sizeof(*samples));
        completed += worker->count;
        report->reads += worker->reads;
        report->writes += worker->writes;
        report->misses += worker->misses;
        report->busy_retries += worker->busy_retries;
        if (worker->read_max_ns > report->read_max_ns)
            report->read_max_ns = worker->read_max_ns;
        if (worker->write_max_ns > report->write_max_ns)
            report->write_max_ns = worker->write_max_ns;
        report->workload_checksum = (report->workload_checksum ^ worker->checksum) *
                                    UINT64_C(0x100000001b3);
    }
    if (status == FASTDB_OK) {
        report->operations = completed;
        qsort(samples, completed, sizeof(*samples), compare_latency);
        report->p50_ns = percentile(samples, completed, 50);
        report->p95_ns = percentile(samples, completed, 95);
        report->p99_ns = percentile(samples, completed, 99);
        report->max_ns = percentile(samples, completed, 100);
    }
    free(samples);
    return status;
}

static FastDBStatus configure(const Settings *s, const char *path, FastDBOptions *options)
{
    FastDBLimits limits;
    fastdb_limits_default(&limits);
    limits.max_key_bytes = (size_t)s->key_bytes;
    limits.max_value_bytes = (size_t)s->value_bytes;
    limits.max_memory_bytes = (size_t)s->memory_bytes;
    FastDBStatus status = fastdb_options_set_limits(options, &limits);
    if (status != FASTDB_OK || s->mode == FASTDB_MODE_MEMORY)
        return status;
    FastDBPersistentOptions storage;
    fastdb_persistent_options_default(&storage);
    storage.durability = s->durability;
    if (s->mode == FASTDB_MODE_LSM) {
        storage.target_block_bytes = (size_t)s->block_bytes;
        storage.bloom_bits_per_key = (unsigned int)s->bloom_bits;
    }
    status = fastdb_options_set_storage(options, s->mode, path, &storage);
    if (status != FASTDB_OK || s->mode != FASTDB_MODE_LSM)
        return status;
    FastDBCompactionOptions compact;
    fastdb_compaction_options_default(&compact);
    compact.enabled = s->compaction != DISABLED;
    compact.level0_file_trigger = (size_t)s->level0_trigger;
    status = fastdb_options_set_compaction(options, &compact);
    if (status == FASTDB_OK && s->compaction == SIZE_TIERED)
        status = fastdb_options_set_lsm_compaction_strategy(options, FASTDB_COMPACTION_SIZE_TIERED);
    if (status == FASTDB_OK)
        status = fastdb_options_set_lsm_block_cache(options, (size_t)s->cache_bytes);
    if (status == FASTDB_OK)
        status = fastdb_options_set_lsm_flush_threshold(options, (size_t)s->flush_bytes);
    return status;
}

static FastDBStatus maintain(Run *run, bool compact)
{
    if (run->settings->mode == FASTDB_MODE_MEMORY)
        return FASTDB_OK;
    for (size_t attempt = 0; attempt <= 100; ++attempt) {
        FastDBStatus status;
        if (compact)
            status = fastdb_compact(run->db);
        else if (run->settings->mode == FASTDB_MODE_LSM)
            status = fastdb_flush(run->db);
        else
            status = fastdb_checkpoint(run->db);
        if (status != FASTDB_BUSY || attempt == 100)
            return status;
        uint64_t ignored = 0;
        if (pause_on_busy(&ignored) != FASTDB_OK)
            return FASTDB_IO_ERROR;
    }
    return FASTDB_BUSY;
}

static FastDBStatus populate(Run *run)
{
    const Settings *s = run->settings;
    uint64_t per_chunk = s->memory_bytes / 4 / (s->value_bytes + s->key_bytes + 128);
    uint64_t by_index = (512 * 1024) / (s->key_bytes + 24);
    if (per_chunk > by_index)
        per_chunk = by_index;
    if (per_chunk > 4096)
        per_chunk = 4096;
    if (per_chunk == 0)
        per_chunk = 1;
    unsigned char key[MAX_KEY_BYTES] = {0};
    uint64_t ignored = 0;
    for (uint64_t i = 0; i < s->records; ++i) {
        if (s->mode == FASTDB_MODE_LSM && i != 0 && i % per_chunk == 0) {
            FastDBStatus status = maintain(run, false);
            if (status != FASTDB_OK)
                return status;
        }
        encode_key(key, 2 * i);
        FastDBStatus status = put(run, key, &ignored);
        if (status != FASTDB_OK)
            return status;
    }
    return maintain(run, false);
}

static FastDBStatus capture(FastDB *db, Measurement *out)
{
    FastDBStatus status = fastdb_stats(db, &out->engine);
    if (status == FASTDB_OK)
        status = fastdb_storage_stats(db, &out->storage);
    if (status == FASTDB_OK)
        status = fastdb_request_stats(db, &out->requests);
    if (status == FASTDB_OK)
        status = fastdb_block_cache_stats(db, &out->cache);
    return status;
}

static bool elapsed(uint64_t start, uint64_t *out)
{
    uint64_t now;
    if (!fdb_monotonic_ns(&now) || now < start)
        return false;
    *out = now - start;
    return true;
}

static void summarize(Report *r, const Settings *s, const Measurement *before,
                       const Measurement *measured, const Measurement *after)
{
    r->engine_bytes = measured->engine.memory_bytes;
    r->sstable_bytes = after->storage.sstable_bytes;
    r->checkpoint_bytes = after->storage.checkpoint_bytes;
    r->wal_bytes = after->storage.wal_bytes;
    r->logical_write_bytes = r->writes * (s->key_bytes + s->value_bytes);
    const FastDBStorageActivity *a = &after->storage.activity, *b = &before->storage.activity;
    r->wal_frame_bytes = a->wal_frame_bytes_appended - b->wal_frame_bytes_appended;
    r->flush_bytes = a->flush_output_bytes - b->flush_output_bytes;
    r->checkpoint_written_bytes = a->checkpoint_output_bytes - b->checkpoint_output_bytes;
    r->compaction_input_bytes = a->compaction_input_bytes - b->compaction_input_bytes;
    r->compaction_output_bytes = a->compaction_output_bytes - b->compaction_output_bytes;
    r->compaction_jobs = a->compaction_jobs_published - b->compaction_jobs_published;
    r->table_probes = measured->requests.table_probes - before->requests.table_probes;
    r->bloom_negatives = measured->requests.bloom.negatives - before->requests.bloom.negatives;
    r->bloom_positives = measured->requests.bloom.positives - before->requests.bloom.positives;
    r->bloom_false_positives =
        measured->requests.bloom.false_positives - before->requests.bloom.false_positives;
    r->cache_hits = measured->cache.hits - before->cache.hits;
    r->cache_misses = measured->cache.misses - before->cache.misses;
    r->wal_syncs = measured->requests.wal_sync.calls - before->requests.wal_sync.calls;
}

static FastDBStatus benchmark(Run *run, Report *report, const FastDBOptions *options)
{
    uint64_t start;
    if (!fdb_monotonic_ns(&start))
        return FASTDB_IO_ERROR;
    FastDBStatus status = populate(run);
    if (status != FASTDB_OK)
        return status;
    if (!elapsed(start, &report->load_ns) || !fdb_monotonic_ns(&start))
        return FASTDB_IO_ERROR;
    Worker warmup = {.run = run, .limit = (size_t)run->settings->warmup,
                     .seed = run->settings->seed ^ UINT64_C(0x517cc1b727220a95)};
    execute(&warmup);
    status = warmup.status == FASTDB_OK ? maintain(run, false) : warmup.status;
    if (status != FASTDB_OK)
        return status;
    if (!elapsed(start, &report->warmup_ns))
        return FASTDB_IO_ERROR;
    Measurement before, measured, after;
    status = capture(run->db, &before);
    if (status == FASTDB_OK)
        status = timed_run(run, report);
    if (status == FASTDB_OK)
        status = capture(run->db, &measured);
    if (status != FASTDB_OK)
        return status;

    if (!fdb_monotonic_ns(&start))
        return FASTDB_IO_ERROR;
    status = maintain(run, false);
    if (status == FASTDB_OK && run->settings->mode == FASTDB_MODE_LSM &&
        run->settings->compaction != DISABLED) {
        FastDBStorageStats before_compaction;
        status = fastdb_storage_stats(run->db, &before_compaction);
        uint64_t compaction_start;
        if (status != FASTDB_OK)
            return status;
        if (!fdb_monotonic_ns(&compaction_start))
            return FASTDB_IO_ERROR;
        status = maintain(run, true);
        if (status == FASTDB_OK && !elapsed(compaction_start, &report->compaction_ns))
            return FASTDB_IO_ERROR;
        if (status == FASTDB_OK)
            status = capture(run->db, &after);
        if (status == FASTDB_OK)
            report->manual_compaction_bytes = after.storage.activity.compaction_output_bytes -
                                            before_compaction.activity.compaction_output_bytes;
    } else if (status == FASTDB_OK) {
        status = capture(run->db, &after);
    }
    if (status != FASTDB_OK)
        return status;
    if (!elapsed(start, &report->maintenance_ns))
        return FASTDB_IO_ERROR;
    summarize(report, run->settings, &before, &measured, &after);

    if (run->settings->mode != FASTDB_MODE_MEMORY) {
        status = fastdb_close(run->db);
        if (status != FASTDB_BUSY)
            run->db = NULL;
        if (status != FASTDB_OK)
            return status;
        if (!fdb_monotonic_ns(&start))
            return FASTDB_IO_ERROR;
        status = fastdb_open(options, &run->db);
        if (status != FASTDB_OK)
            return status;
        if (!elapsed(start, &report->recovery_ns))
            return FASTDB_IO_ERROR;
        FastDBStats reopened;
        status = fastdb_stats(run->db, &reopened);
        if (status == FASTDB_OK && reopened.revision != after.engine.revision)
            status = FASTDB_CORRUPTION;
        if (status == FASTDB_OK) {
            unsigned char key[MAX_KEY_BYTES] = {0};
            encode_key(key, 2 * (run->settings->records - 1));
            status = check_get(run, key, false);
        }
    }
    struct rusage usage;
    if (status == FASTDB_OK && (getrusage(RUSAGE_SELF, &usage) != 0 || usage.ru_maxrss < 0))
        return FASTDB_IO_ERROR;
    if (status == FASTDB_OK)
        report->peak_rss_kib = (uint64_t)usage.ru_maxrss;
    return status;
}

static char *private_directory(void)
{
    const char *parent = getenv("TMPDIR");
    if (parent == NULL || *parent == '\0')
        parent = "/tmp";
    const char suffix[] = "/fastdb-bench.XXXXXXXX";
    size_t length = strlen(parent);
    if (length > SIZE_MAX - sizeof(suffix))
        return NULL;
    char *path = malloc(length + sizeof(suffix));
    if (path == NULL)
        return NULL;
    memcpy(path, parent, length);
    memcpy(path + length, suffix, sizeof(suffix));
    if (mkdtemp(path) == NULL) {
        free(path);
        return NULL;
    }
    return path;
}

static bool remove_fixture(const char *path)
{
    if (path == NULL)
        return true;
    DIR *dir = opendir(path);
    if (dir == NULL)
        return false;
    bool ok = true;
    for (;;) {
        errno = 0;
        const struct dirent *entry = readdir(dir);
        if (entry == NULL) {
            ok = errno == 0 && ok;
            break;
        }
        if (strcmp(entry->d_name, ".") != 0 && strcmp(entry->d_name, "..") != 0 &&
            unlinkat(dirfd(dir), entry->d_name, 0) != 0)
            ok = false;
    }
    if (closedir(dir) != 0)
        ok = false;
    return rmdir(path) == 0 && ok;
}

int main(int argc, char **argv)
{
    if (argc == 2 && strcmp(argv[1], "--help") == 0) {
        bench_usage();
        return EXIT_SUCCESS;
    }
    Settings settings;
    if (!bench_parse(argc, argv, &settings)) {
        fputs("Invalid benchmark arguments. See fastdb-bench --help.\n", stderr);
        return EXIT_FAILURE;
    }
    char *path = settings.mode == FASTDB_MODE_MEMORY ? NULL : private_directory();
    if (settings.mode != FASTDB_MODE_MEMORY && path == NULL) {
        fputs("Cannot create a private benchmark directory.\n", stderr);
        return EXIT_FAILURE;
    }
    unsigned char *value = malloc(settings.value_bytes == 0 ? 1 : (size_t)settings.value_bytes);
    Run run = {.settings = &settings, .value = value};
    atomic_init(&run.stop, false);
    FastDBOptions *options = NULL;
    FastDBStatus status = value == NULL ? FASTDB_OUT_OF_MEMORY : fastdb_options_create(&options);
    if (status == FASTDB_OK) {
        Worker payload = {.seed = settings.seed ^ UINT64_C(0x2d358dccaa6c78a5)};
        for (size_t i = 0; i < settings.value_bytes; ++i)
            value[i] = (unsigned char)random_word(&payload);
        status = configure(&settings, path, options);
    }
    if (status == FASTDB_OK)
        status = fastdb_open(options, &run.db);
    Report report = {0};
    if (status == FASTDB_OK)
        status = benchmark(&run, &report, options);
    if (run.db != NULL) {
        FastDBStatus closed = fastdb_close(run.db);
        if (status == FASTDB_OK)
            status = closed;
    }
    fastdb_options_destroy(options);
    free(value);
    if (!remove_fixture(path) && status == FASTDB_OK)
        status = FASTDB_IO_ERROR;
    free(path);
    if (status != FASTDB_OK) {
        fprintf(stderr, "Benchmark failed: %s\n", fastdb_status_string(status));
        return EXIT_FAILURE;
    }
    return bench_print(&settings, &report) ? EXIT_SUCCESS : EXIT_FAILURE;
}
