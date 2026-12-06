#include "fastdb/fastdb.h"

#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

enum { MAX_PAIRS = 192, BASE_PAIRS = 24 };

static void check(int condition, const char *message)
{
    if (!condition) {
        fprintf(stderr, "FAIL %s\n", message);
        exit(EXIT_FAILURE);
    }
}

static void ok(FastDBStatus status, const char *operation)
{
    if (status != FASTDB_OK) {
        fprintf(stderr, "FAIL %s status=%d\n", operation, (int)status);
        exit(EXIT_FAILURE);
    }
}

static void key_for(unsigned int number, unsigned int side, char key[32])
{
    int length = snprintf(key, 32, "order-%03u-%u", number, side);
    check(length > 0 && length < 32, "key length");
}

static void commit_pair(FastDB *db, const FastDBOptions *options, unsigned int number)
{
    FastDBBatch *batch;
    ok(fastdb_batch_create(options, &batch), "create batch");
    for (unsigned int side = 0; side < 2; side++) {
        char key[32];
        key_for(number, side, key);
        const unsigned char value[] = {(unsigned char)number, 0, 255, (unsigned char)side};
        ok(fastdb_batch_put(batch, key, strlen(key), value, sizeof(value)), "stage pair");
    }
    uint64_t revision;
    ok(fastdb_batch_commit_with_revision(db, batch, &revision), "commit pair");
    fastdb_batch_destroy(batch);
    check(revision == 2U * number, "commit revision");
}

static unsigned int verify(FastDB *db, unsigned int acknowledged)
{
    unsigned int recovered = 0;
    for (unsigned int number = 1; number <= MAX_PAIRS; number++) {
        unsigned int present = 0;
        for (unsigned int side = 0; side < 2; side++) {
            char key[32];
            key_for(number, side, key);
            void *value = NULL;
            size_t size = 0;
            uint64_t revision = 0;
            FastDBStatus status = fastdb_get_with_revision(db, key, strlen(key), &value, &size,
                                                            &revision);
            if (status == FASTDB_NOT_FOUND)
                continue;
            ok(status, "read recovered record");
            const unsigned char expected[] = {(unsigned char)number, 0, 255, (unsigned char)side};
            check(size == sizeof(expected) && memcmp(value, expected, size) == 0,
                  "recovered value");
            check(revision == 2U * number - 1U + side, "recovered revision");
            fastdb_free(value);
            present++;
        }
        check(present != 1, "torn pair");
        if (present == 2) {
            check(number == recovered + 1, "hole in recovered prefix");
            recovered = number;
        }
    }
    FastDBStats stats;
    ok(fastdb_stats(db, &stats), "recovered stats");
    check(stats.revision == 2U * recovered, "recovered high-water mark");
    check(recovered >= acknowledged, "lost acknowledged pair");
    printf("RECOVERED %u\n", recovered);
    return recovered;
}

static void publish(FastDB *db, FastDBMode mode)
{
    ok(mode == FASTDB_MODE_LSM ? fastdb_flush(db) : fastdb_checkpoint(db), "publish base");
}

int main(int argc, char **argv)
{
    check(argc == 6, "usage: readiness-guest mode phase database acknowledged durability");
    setvbuf(stdout, NULL, _IONBF, 0);
    FastDBMode mode = FASTDB_MODE_MEMORY_PERSISTENT;
    if (strcmp(argv[1], "lsm") == 0)
        mode = FASTDB_MODE_LSM;
    else
        check(strcmp(argv[1], "memory_persistent") == 0, "mode");
    char *end;
    unsigned long witness = strtoul(argv[4], &end, 10);
    check(argv[4] != end && *end == '\0' && witness <= MAX_PAIRS, "acknowledgment witness");

    FastDBOptions *options;
    ok(fastdb_options_create(&options), "options");
    FastDBPersistentOptions storage;
    fastdb_persistent_options_default(&storage);
    storage.durability = FASTDB_DURABILITY_SYNC;
    if (strcmp(argv[5], "group_commit") == 0)
        storage.durability = FASTDB_DURABILITY_GROUP_COMMIT;
    else
        check(strcmp(argv[5], "sync") == 0, "durability");
    ok(fastdb_options_set_storage(options, mode, argv[3], &storage), "storage");
    FastDB *db;
    ok(fastdb_open(options, &db), "open");
    if (strcmp(argv[2], "write") == 0) {
        for (unsigned int number = 1; number <= MAX_PAIRS; number++) {
            commit_pair(db, options, number);
            if (number == BASE_PAIRS)
                publish(db, mode);
            printf("ACK %u\n", number);
        }
        check(0, "guest writer exhausted before host cut");
    } else {
        unsigned int recovered = verify(db, (unsigned int)witness);
        if (strcmp(argv[2], "continue") == 0) {
            check(recovered < MAX_PAIRS, "continued pair budget");
            commit_pair(db, options, recovered + 1);
            publish(db, mode);
            printf("CONTINUED %u\n", recovered + 1);
            for (;;)
                pause();
        }
        check(strcmp(argv[2], "verify") == 0 && recovered == witness, "final reopen");
    }
    ok(fastdb_close(db), "close");
    fastdb_options_destroy(options);
    return EXIT_SUCCESS;
}
