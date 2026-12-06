#include "disk_fixture.h"
#include "engine.h"
#include "manifest.h"
#include "wal.h"

#include <errno.h>
#include <inttypes.h>
#include <signal.h>
#include <sys/wait.h>

typedef enum Boundary {
    SEAL_SYNC,
    WAL_HEADER,
    NEW_WAL_SYNC,
    ROTATION_MANIFEST,
    ROTATION_DIRECTORY_SYNC,
    TORN_BATCH,
    BEFORE_BATCH_SYNC,
    AFTER_ACK,
    AFTER_ASYNC_ACK
} Boundary;

typedef enum Outcome { ABSENT, UNCERTAIN, COMPLETE } Outcome;

typedef struct Scenario {
    const char *name;
    Boundary boundary;
    int error;
    FastDBStatus status;
    Outcome recovered;
    size_t wal_files;
} Scenario;

typedef struct RotationProbe {
    const Scenario *scenario;
    int pipe;
    size_t renames;
    size_t hits;
    size_t frame_writes;
    size_t frame_syncs;
    bool armed;
    bool header_started;
} RotationProbe;

static const unsigned char retained[128] = {0xF1, 0, 0x81};
static const unsigned char replacement[128] = {0x85, 0, 0xFE};

static _Noreturn void announce_and_pause(int pipe, char event)
{
    CHECK(write(pipe, &event, 1) == 1);
    for (;;)
        (void)pause();
}

static FDBFsFault hit_boundary(RotationProbe *test)
{
    ++test->hits;
    if (test->scenario->error == 0)
        announce_and_pause(test->pipe, 'P');
    return (FDBFsFault){.error = test->scenario->error};
}

static FDBFsFault rotation_boundary(void *context, FDBFsOp operation, size_t requested)
{
    RotationProbe *test = context;
    if (!test->armed)
        return (FDBFsFault){0};
    Boundary boundary = test->scenario->boundary;
    if (operation == FDB_FS_RENAME) {
        ++test->renames;
        if (test->renames == 2 && boundary == ROTATION_MANIFEST)
            return hit_boundary(test);
    }
    if (operation == FDB_FS_WRITE && test->renames == 1 &&
        requested == FDB_WAL_HEADER_BYTES) {
        test->header_started = true;
        if (boundary == WAL_HEADER)
            return hit_boundary(test);
    }

    /* The reservation and rotation manifest renames precede the first frame in the new WAL. */
    if (operation == FDB_FS_WRITE && test->renames == 2) {
        ++test->frame_writes;
        if (boundary == TORN_BATCH && test->frame_writes == 1) {
            CHECK(requested > FDB_WAL_FRAME_BYTES + 2);
            return (FDBFsFault){.max_transfer = FDB_WAL_FRAME_BYTES + 2};
        }
        if (boundary == TORN_BATCH && test->frame_writes == 2)
            return hit_boundary(test);
    }
    if (operation == FDB_FS_SYNC) {
        if (test->frame_writes != 0)
            ++test->frame_syncs;
        if ((boundary == SEAL_SYNC && test->renames == 0) ||
            (boundary == NEW_WAL_SYNC && test->renames == 1 && test->header_started) ||
            (boundary == ROTATION_DIRECTORY_SYNC && test->renames == 2 && test->frame_writes == 0) ||
            (boundary == BEFORE_BATCH_SYNC && test->frame_writes != 0))
            return hit_boundary(test);
    }
    return (FDBFsFault){0};
}

static void check_fenced(FastDB *db, FastDBMode mode)
{
    FastDBStats stats;
    STATUS(fastdb_stats(db, &stats), FASTDB_COMMIT_UNCERTAIN);
    bool exists = true;
    STATUS(fastdb_exists(db, "keep", 4, &exists), FASTDB_COMMIT_UNCERTAIN);
    CHECK(!exists);
    STATUS(fastdb_put(db, "blocked", 7, NULL, 0), FASTDB_COMMIT_UNCERTAIN);
    if (mode == FASTDB_MODE_LSM) {
        STATUS(fastdb_flush(db), FASTDB_COMMIT_UNCERTAIN);
        STATUS(fastdb_compact(db), FASTDB_COMMIT_UNCERTAIN);
    } else {
        STATUS(fastdb_checkpoint(db), FASTDB_COMMIT_UNCERTAIN);
    }
    STATUS(fastdb_close(db), FASTDB_COMMIT_UNCERTAIN);
}

static void write_at_rotation(FastDBOptions *options, const Scenario *scenario, int pipe)
{
    RotationProbe test = {.scenario = scenario, .pipe = pipe};
    const FDBFs fs = {rotation_boundary, &test};
    FastDB *db;
    OK(fdb_open_with_fs(options, &fs, &db));
    FastDBStorageStats storage;
    OK(fastdb_storage_stats(db, &storage));
    CHECK(storage.wal_files == 1);

    FastDBBatch *batch;
    OK(fastdb_batch_create(options, &batch));
    OK(fastdb_batch_expect(batch, "k", 1, 1));
    OK(fastdb_batch_expect(batch, "new", 3, 0));
    OK(fastdb_batch_delete(batch, "k", 1));
    OK(fastdb_batch_put(batch, "new", 3, replacement, sizeof(replacement)));
    test.armed = true;
    STATUS(fastdb_batch_commit(db, batch), scenario->status);
    fastdb_batch_destroy(batch);
    test.armed = false;
    if (scenario->boundary >= AFTER_ACK) {
        CHECK(test.renames == 2 && test.frame_writes == 1);
        CHECK(test.frame_syncs == (scenario->boundary == AFTER_ACK ? 1U : 0U));
        OK(fastdb_storage_stats(db, &storage));
        CHECK(storage.wal_files == 2);
        announce_and_pause(pipe, 'A');
    }
    CHECK(scenario->error != 0 && test.hits == 1);
    if (scenario->status == FASTDB_COMMIT_UNCERTAIN) {
        check_fenced(db, options->mode);
        return;
    }
    if (scenario->status == FASTDB_IO_ERROR) {
        expect_value(db, (FastDBSlice){"k", 1}, (FastDBSlice){"old", 3}, 1);
        expect_value(db, (FastDBSlice){"keep", 4}, (FastDBSlice){retained, sizeof(retained)}, 2);
        expect_missing(db, (FastDBSlice){"new", 3});
    }
    OK(fastdb_close(db));
}

static uint64_t check_recovered_batch(FastDB *db, const Scenario *scenario)
{
    expect_value(db, (FastDBSlice){"keep", 4}, (FastDBSlice){retained, sizeof(retained)}, 2);
    FastDBStorageStats storage;
    OK(fastdb_storage_stats(db, &storage));
    CHECK(storage.wal_files == scenario->wal_files);
    bool committed;
    OK(fastdb_exists(db, "new", 3, &committed));
    if (scenario->recovered == COMPLETE)
        CHECK(committed);
    if (scenario->recovered == ABSENT)
        CHECK(!committed);
    if (committed) {
        expect_missing(db, (FastDBSlice){"k", 1});
        expect_value(db, (FastDBSlice){"new", 3}, (FastDBSlice){replacement, sizeof(replacement)}, 4);
    } else {
        expect_value(db, (FastDBSlice){"k", 1}, (FastDBSlice){"old", 3}, 1);
        expect_missing(db, (FastDBSlice){"new", 3});
    }
    FastDBStats stats;
    OK(fastdb_stats(db, &stats));
    CHECK(stats.revision == (committed ? 4U : 2U));
    expect_missing(db, (FastDBSlice){"blocked", 7});
    OK(fastdb_put(db, "resume", 6, NULL, 0));
    expect_value(db, (FastDBSlice){"resume", 6}, (FastDBSlice){0}, stats.revision + 1);
    printf("recovered revision=%" PRIu64 " batch=%s wal_files=%zu\n", stats.revision,
           committed ? "complete" : "absent", storage.wal_files);
    return stats.revision + 1;
}

static void kill_writer(FastDBOptions *options, const Scenario *scenario)
{
    int events[2];
    CHECK(pipe(events) == 0);
    pid_t child = fork();
    CHECK(child >= 0);
    if (child == 0) {
        CHECK(close(events[0]) == 0);
        write_at_rotation(options, scenario, events[1]);
        _exit(1);
    }
    CHECK(close(events[1]) == 0);
    char event;
    CHECK(read(events[0], &event, 1) == 1 && event == (scenario->boundary >= AFTER_ACK ? 'A' : 'P'));
    CHECK(kill(child, SIGKILL) == 0);
    int status;
    CHECK(waitpid(child, &status, 0) == child);
    CHECK(WIFSIGNALED(status) && WTERMSIG(status) == SIGKILL);
    CHECK(close(events[0]) == 0);
}

static void lose_unsynced_frame(const char *path, const FastDBOptions *options)
{
    /* Model a permitted loss of the unsynced tail. The earlier segment is untouched. */
    FDBDirectory dir;
    OK(fdb_dir_lock(path, NULL, &dir));
    const FDBManifestLimits limits = {options->storage.max_catalog_files,
                                      options->storage.max_catalog_bytes,
                                      options->limits.max_key_bytes, FASTDB_STORAGE_MAX_LEVELS};
    FDBManifestLoad catalog;
    OK(fdb_manifest_load(&dir, &limits, &catalog));
    CHECK(catalog.view.count == 2);
    CHECK(catalog.view.entries[0].kind == FDB_FILE_WAL && catalog.view.entries[0].sequence_end == 2);
    const FDBManifestEntry *active = &catalog.view.entries[1];
    CHECK(active->kind == FDB_FILE_WAL && active->bytes == FDB_WAL_HEADER_BYTES &&
          active->sequence_begin == 2);
    char name[sizeof("wal-18446744073709551615")];
    CHECK(snprintf(name, sizeof(name), "wal-%020" PRIu64, active->id) == (int)sizeof(name) - 1);
    int fd;
    OK(fdb_dir_open_file(&dir, name, FDB_FILE_READ_WRITE, &fd));
    uint64_t size;
    OK(fdb_fs_size(fd, &size));
    CHECK(size > FDB_WAL_HEADER_BYTES);
    OK(fdb_fs_truncate(&dir.fs, fd, FDB_WAL_HEADER_BYTES));
    OK(fdb_fs_sync(&dir.fs, fd));
    OK(fdb_fs_close(fd));
    fdb_manifest_release(&catalog);
    OK(fdb_dir_close(&dir));
}

static void run_scenario(FastDBMode mode, const Scenario *scenario)
{
    printf("WAL rotation mode=%d: %s\n", mode, scenario->name);
    fflush(stdout);
    char path[] = "/tmp/fastdb-rotation-crash.XXXXXXXX";
    CHECK(mkdtemp(path) != NULL);
    FastDBOptions *options = disk_options_with_mode(path, mode, FASTDB_DURABILITY_SYNC);
    if (mode == FASTDB_MODE_MEMORY_PERSISTENT) {
        FastDBPersistentOptions storage = options->storage;
        storage.checkpoint_wal_segments = 4;
        OK(fastdb_options_set_storage(options, mode, path, &storage));
    }
    FastDB *db;
    OK(fastdb_open(options, &db));
    FastDBBatch *batch;
    OK(fastdb_batch_create(options, &batch));
    OK(fastdb_batch_put(batch, "k", 1, "old", 3));
    OK(fastdb_batch_put(batch, "keep", 4, retained, sizeof(retained)));
    OK(fastdb_batch_commit(db, batch));
    fastdb_batch_destroy(batch);
    OK(fastdb_close(db));

    const FastDBPersistentOptions synchronous = options->storage;
    if (scenario->boundary == AFTER_ASYNC_ACK) {
        FastDBPersistentOptions asynchronous = synchronous;
        asynchronous.durability = FASTDB_DURABILITY_ASYNC;
        OK(fastdb_options_set_storage(options, mode, path, &asynchronous));
    }
    if (scenario->error == 0)
        kill_writer(options, scenario);
    else
        write_at_rotation(options, scenario, -1);
    if (scenario->boundary == AFTER_ASYNC_ACK) {
        if (scenario->recovered == ABSENT)
            lose_unsynced_frame(path, options);
        OK(fastdb_options_set_storage(options, mode, path, &synchronous));
    }

    OK(fastdb_open(options, &db));
    uint64_t resume_revision = check_recovered_batch(db, scenario);
    OK(fastdb_close(db));
    OK(fastdb_open(options, &db));
    expect_value(db, (FastDBSlice){"resume", 6}, (FastDBSlice){0}, resume_revision);
    OK(fastdb_close(db));
    fastdb_options_destroy(options);
    remove_disk_fixture(path);
}

int main(void)
{
    const Scenario scenarios[] = {
        {"kill before sealing sync", SEAL_SYNC, 0, FASTDB_OK, ABSENT, 1},
        {"kill before new WAL header", WAL_HEADER, 0, FASTDB_OK, ABSENT, 1},
        {"kill before new WAL sync", NEW_WAL_SYNC, 0, FASTDB_OK, ABSENT, 1},
        {"kill before manifest replace", ROTATION_MANIFEST, 0, FASTDB_OK, ABSENT, 1},
        {"kill after manifest replace", ROTATION_DIRECTORY_SYNC, 0, FASTDB_OK, ABSENT, 2},
        {"kill during a short frame write", TORN_BATCH, 0, FASTDB_OK, ABSENT, 2},
        {"kill before batch sync", BEFORE_BATCH_SYNC, 0, FASTDB_OK, UNCERTAIN, 2},
        {"kill after synchronous acknowledgment", AFTER_ACK, 0, FASTDB_OK, COMPLETE, 2},
        {"kill after asynchronous acknowledgment", AFTER_ASYNC_ACK, 0, FASTDB_OK, COMPLETE, 2},
        {"model loss after asynchronous acknowledgment", AFTER_ASYNC_ACK, 0, FASTDB_OK, ABSENT, 2},
        {"EIO sealing previous WAL", SEAL_SYNC, EIO, FASTDB_COMMIT_UNCERTAIN, ABSENT, 1},
        {"ENOSPC writing new WAL header", WAL_HEADER, ENOSPC, FASTDB_IO_ERROR, ABSENT, 1},
        {"EIO syncing new WAL", NEW_WAL_SYNC, EIO, FASTDB_IO_ERROR, ABSENT, 1},
        {"EIO replacing rotation manifest", ROTATION_MANIFEST, EIO, FASTDB_IO_ERROR, ABSENT, 1},
        {"EIO syncing directory after replace", ROTATION_DIRECTORY_SYNC, EIO,
         FASTDB_COMMIT_UNCERTAIN, ABSENT, 2},
        {"ENOSPC after short frame write", TORN_BATCH, ENOSPC, FASTDB_COMMIT_UNCERTAIN, ABSENT, 2},
        {"EIO syncing completed frame", BEFORE_BATCH_SYNC, EIO, FASTDB_COMMIT_UNCERTAIN, UNCERTAIN, 2},
        {"EINTR after short frame write", TORN_BATCH, EINTR, FASTDB_OK, COMPLETE, 2},
    };
    for (size_t i = 0; i < sizeof(scenarios) / sizeof(scenarios[0]); ++i) {
        run_scenario(FASTDB_MODE_LSM, &scenarios[i]);
        run_scenario(FASTDB_MODE_MEMORY_PERSISTENT, &scenarios[i]);
    }
}
