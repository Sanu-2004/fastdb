#include "disk_fixture.h"
#include "engine.h"
#include "wal.h"

#include <inttypes.h>
#include <signal.h>
#include <sys/wait.h>

typedef enum Boundary {
    WAL_HEADER,
    ROTATION_MANIFEST,
    TORN_BATCH,
    BEFORE_BATCH_SYNC,
    AFTER_ACK
} Boundary;

typedef struct RotationCrash {
    Boundary boundary;
    int pipe;
    size_t renames;
    bool armed;
    bool frame_started;
} RotationCrash;

static const unsigned char retained[128] = {0xF1, 0, 0x81};
static const unsigned char replacement[128] = {0x85, 0, 0xFE};

static _Noreturn void announce_and_pause(int pipe, char event)
{
    CHECK(write(pipe, &event, 1) == 1);
    for (;;)
        (void)pause();
}

static FDBFsFault rotation_boundary(void *context, FDBFsOp operation, size_t requested)
{
    RotationCrash *test = context;
    if (!test->armed)
        return (FDBFsFault){0};
    if (operation == FDB_FS_RENAME) {
        ++test->renames;
        if (test->renames == 2 && test->boundary == ROTATION_MANIFEST)
            announce_and_pause(test->pipe, 'P');
    }
    if (operation == FDB_FS_WRITE && test->renames == 1 &&
        requested == FDB_WAL_HEADER_BYTES && test->boundary == WAL_HEADER)
        announce_and_pause(test->pipe, 'P');

    /* The reservation and rotation manifest renames precede the first frame in the new WAL. */
    if (operation == FDB_FS_WRITE && test->renames == 2) {
        if (test->boundary == TORN_BATCH && test->frame_started)
            announce_and_pause(test->pipe, 'P');
        CHECK(requested > FDB_WAL_FRAME_BYTES + 2);
        test->frame_started = true;
        if (test->boundary == TORN_BATCH)
            return (FDBFsFault){.max_transfer = FDB_WAL_FRAME_BYTES + 2};
    }
    if (operation == FDB_FS_SYNC && test->frame_started && test->boundary == BEFORE_BATCH_SYNC)
        announce_and_pause(test->pipe, 'P');
    return (FDBFsFault){0};
}

static void write_at_rotation(FastDBOptions *options, Boundary boundary, int pipe)
{
    RotationCrash test = {.boundary = boundary, .pipe = pipe};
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
    OK(fastdb_batch_commit(db, batch));
    CHECK(boundary == AFTER_ACK && test.renames == 2 && test.frame_started);
    OK(fastdb_storage_stats(db, &storage));
    CHECK(storage.wal_files == 2);
    announce_and_pause(pipe, 'A');
}

static uint64_t check_recovered_batch(FastDB *db, Boundary boundary)
{
    expect_value(db, (FastDBSlice){"keep", 4}, (FastDBSlice){retained, sizeof(retained)}, 2);
    FastDBStorageStats storage;
    OK(fastdb_storage_stats(db, &storage));
    CHECK(storage.wal_files == (boundary < TORN_BATCH ? 1U : 2U));
    bool committed;
    OK(fastdb_exists(db, "new", 3, &committed));
    if (boundary == AFTER_ACK)
        CHECK(committed);
    if (boundary < BEFORE_BATCH_SYNC)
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
    OK(fastdb_put(db, "resume", 6, NULL, 0));
    expect_value(db, (FastDBSlice){"resume", 6}, (FastDBSlice){0}, stats.revision + 1);
    printf("recovered revision=%" PRIu64 " batch=%s wal_files=%zu\n", stats.revision,
           committed ? "complete" : "absent", storage.wal_files);
    return stats.revision + 1;
}

static void crash_and_reopen(FastDBMode mode, Boundary boundary)
{
    printf("WAL rotation crash: mode=%d boundary=%d\n", mode, boundary);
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

    int events[2];
    CHECK(pipe(events) == 0);
    pid_t child = fork();
    CHECK(child >= 0);
    if (child == 0) {
        CHECK(close(events[0]) == 0);
        write_at_rotation(options, boundary, events[1]);
        _exit(1);
    }
    CHECK(close(events[1]) == 0);
    char event;
    CHECK(read(events[0], &event, 1) == 1 && event == (boundary == AFTER_ACK ? 'A' : 'P'));
    CHECK(kill(child, SIGKILL) == 0);
    int status;
    CHECK(waitpid(child, &status, 0) == child);
    CHECK(WIFSIGNALED(status) && WTERMSIG(status) == SIGKILL);
    CHECK(close(events[0]) == 0);

    OK(fastdb_open(options, &db));
    uint64_t resume_revision = check_recovered_batch(db, boundary);
    OK(fastdb_close(db));
    OK(fastdb_open(options, &db));
    expect_value(db, (FastDBSlice){"resume", 6}, (FastDBSlice){0}, resume_revision);
    OK(fastdb_close(db));
    fastdb_options_destroy(options);
    remove_disk_fixture(path);
}

int main(void)
{
    for (Boundary boundary = WAL_HEADER; boundary <= AFTER_ACK; ++boundary) {
        crash_and_reopen(FASTDB_MODE_LSM, boundary);
        crash_and_reopen(FASTDB_MODE_MEMORY_PERSISTENT, boundary);
    }
}
