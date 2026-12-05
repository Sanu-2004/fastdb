#include "disk_fixture.h"

#include <errno.h>
#include <inttypes.h>
#include <stdatomic.h>

enum { KEYS = 48, VALUE_CAPACITY = 24, DEFAULT_STEPS = 1024 };

typedef struct Key {
    unsigned char bytes[3];
    size_t size;
} Key;

typedef struct Value {
    unsigned char bytes[VALUE_CAPACITY];
    size_t size;
} Value;

typedef struct Record {
    Value value;
    uint64_t revision;
    uint64_t expires;
} Record;

typedef struct View {
    Record records[KEYS];
    uint64_t revision;
    uint64_t time;
} View;

typedef struct Exercise {
    FastDB *db;
    FastDBSnapshot *snapshot;
    View live;
    View captured;
    uint32_t rng;
} Exercise;

typedef enum Operation {
    PUT, PUT_TTL, REMOVE, GET, CAS, BATCH, RANGE, PREFIX, ADVANCE, SNAPSHOT,
    OPERATION_COUNT
} Operation;

static const char *const operation_names[] = {
    "put", "put_ttl", "delete", "get", "cas", "batch", "range", "prefix", "advance_time", "snapshot"
};
static const char *trace_mode;
static const char *trace_operation;
static uint32_t trace_seed;
static size_t trace_step;
static _Atomic uint64_t clock_ms;

FastDBStatus __wrap_fdb_read_time(uint64_t *milliseconds);

FastDBStatus __wrap_fdb_read_time(uint64_t *milliseconds)
{
    *milliseconds = atomic_load_explicit(&clock_ms, memory_order_relaxed);
    return FASTDB_OK;
}

static void report_context(void)
{
    fprintf(stderr, "seed=0x%08" PRIx32 " mode=%s step=%zu operation=%s\n",
            trace_seed, trace_mode, trace_step, trace_operation);
}

#define REQUIRE(condition) do { \
    if (!(condition)) { \
        report_context(); \
        fprintf(stderr, "%s:%d: %s\n", __FILE__, __LINE__, #condition); \
        abort(); \
    } \
} while (0)

#define REQUIRE_STATUS(expression, expected) do { \
    FastDBStatus observed = (expression); \
    FastDBStatus wanted_status = (expected); \
    if (observed != wanted_status) { \
        report_context(); \
        fprintf(stderr, "%s:%d: %s returned %s, expected %s\n", __FILE__, __LINE__, \
                #expression, fastdb_status_string(observed), fastdb_status_string(wanted_status)); \
        abort(); \
    } \
} while (0)

static uint32_t random_word(Exercise *test)
{
    uint32_t word = test->rng;
    word ^= word << 13;
    word ^= word >> 17;
    word ^= word << 5;
    test->rng = word;
    return word;
}

/* Each group sorts as [p], [p,0], [p,0,255], [p,255]. The reference
 * traversal uses these slot numbers without consulting FastDB's comparator. */
static Key key_at(size_t slot)
{
    Key key = {.bytes = {(unsigned char)((slot / 4) * 23), 0, 255}, .size = 1};
    switch (slot % 4) {
    case 1: key.size = 2; break;
    case 2: key.size = 3; break;
    case 3: key.bytes[1] = 255; key.size = 2; break;
    default: break;
    }
    return key;
}

static Value next_value(Exercise *test)
{
    Value value = {.size = random_word(test) % (VALUE_CAPACITY + 1)};
    for (size_t i = 0; i < value.size; ++i)
        value.bytes[i] = (unsigned char)random_word(test);
    return value;
}

static uint64_t visible_revision(const View *view, size_t slot)
{
    const Record *record = &view->records[slot];
    return record->expires != 0 && record->expires <= view->time ? 0 : record->revision;
}

static void put_reference(View *view, size_t slot, Value value, uint64_t ttl)
{
    view->records[slot] = (Record){value, ++view->revision, ttl == 0 ? 0 : view->time + ttl};
}

static void delete_reference(View *view, size_t slot)
{
    view->records[slot] = (Record){0};
    ++view->revision;
}

static void compare_get(Exercise *test, size_t slot, bool snapshot)
{
    const View *view = snapshot ? &test->captured : &test->live;
    const Key key = key_at(slot);
    const Value *expected = &view->records[slot].value;
    uint64_t wanted = visible_revision(view, slot);
    void *value = test;
    size_t size = SIZE_MAX;
    uint64_t revision = UINT64_MAX, expiration = UINT64_MAX;
    FastDBStatus status = snapshot
        ? fastdb_snapshot_get(test->snapshot, key.bytes, key.size, &value, &size, &revision)
        : fastdb_get_with_metadata(test->db, key.bytes, key.size, &value, &size, &revision, &expiration);
    REQUIRE_STATUS(status, wanted == 0 ? FASTDB_NOT_FOUND : FASTDB_OK);
    REQUIRE(revision == wanted);
    if (wanted == 0) {
        REQUIRE(value == NULL && size == 0);
    } else {
        REQUIRE(value != NULL && size == expected->size);
        REQUIRE(memcmp(value, expected->bytes, size) == 0);
        fastdb_free(value);
    }
    if (!snapshot)
        REQUIRE(expiration == (wanted == 0 ? 0 : view->records[slot].expires));
}

static void compare_scan(Exercise *test, size_t first, bool prefix, size_t limit, bool snapshot)
{
    const View *view = snapshot ? &test->captured : &test->live;
    size_t end = first + 1 + random_word(test) % (KEYS - first);
    size_t start = first;
    FastDBIterator *iterator = NULL;
    if (prefix) {
        start = first - first % 4;
        end = start + 4;
        Key group = key_at(start);
        FastDBSlice filter = {group.bytes, 1};
        REQUIRE_STATUS(snapshot ? fastdb_snapshot_scan_prefix(test->snapshot, filter, limit, &iterator)
                                 : fastdb_scan_prefix(test->db, filter, limit, &iterator), FASTDB_OK);
    } else {
        Key low = key_at(start), high = key_at(end < KEYS ? end : 0);
        bool exclusive = (random_word(test) & 1u) != 0;
        FastDBRange range = {
            .start = {low.bytes, low.size},
            .end = end == KEYS ? (FastDBSlice){0} : (FastDBSlice){high.bytes, high.size},
            .start_exclusive = exclusive,
        };
        REQUIRE_STATUS(snapshot ? fastdb_snapshot_scan_range(test->snapshot, &range, limit, &iterator)
                                 : fastdb_scan_range(test->db, &range, limit, &iterator), FASTDB_OK);
        if (exclusive)
            ++start;
    }

    size_t seen = 0;
    bool more = false;
    FastDBSlice key, value;
    uint64_t revision;
    for (size_t slot = start; slot < end; ++slot) {
        uint64_t wanted = visible_revision(view, slot);
        if (wanted == 0)
            continue;
        if (seen == limit) {
            more = true;
            break;
        }
        Key expected_key = key_at(slot);
        const Value *expected_value = &view->records[slot].value;
        REQUIRE_STATUS(fastdb_iterator_next(iterator, &key, &value, &revision), FASTDB_OK);
        REQUIRE(revision == wanted && key.size == expected_key.size && value.size == expected_value->size);
        REQUIRE(memcmp(key.data, expected_key.bytes, key.size) == 0);
        REQUIRE(value.size == 0 || memcmp(value.data, expected_value->bytes, value.size) == 0);
        ++seen;
    }
    REQUIRE_STATUS(fastdb_iterator_next(iterator, &key, &value, &revision), FASTDB_NOT_FOUND);
    REQUIRE(fastdb_iterator_has_more(iterator) == more);
    fastdb_iterator_close(iterator);
}

static void conditional_batch(Exercise *test, size_t slot)
{
    size_t other = (slot + 1 + random_word(test) % (KEYS - 1)) % KEYS;
    Key key = key_at(slot), second = key_at(other);
    Value value = next_value(test);
    uint64_t ttl = random_word(test) % 15u;
    bool accept = (random_word(test) & 1u) != 0;
    uint64_t expected = accept ? visible_revision(&test->live, slot) : test->live.revision + 1;
    FastDBBatch *batch;
    REQUIRE_STATUS(fastdb_batch_create(NULL, &batch), FASTDB_OK);
    REQUIRE_STATUS(fastdb_batch_expect(batch, key.bytes, key.size, expected), FASTDB_OK);
    REQUIRE_STATUS(fastdb_batch_put_with_ttl(batch, key.bytes, key.size, value.bytes, value.size, ttl), FASTDB_OK);
    REQUIRE_STATUS(fastdb_batch_delete(batch, second.bytes, second.size), FASTDB_OK);
    uint64_t revision = UINT64_MAX;
    REQUIRE_STATUS(fastdb_batch_commit_with_revision(test->db, batch, &revision),
                   accept ? FASTDB_OK : FASTDB_CONFLICT);
    fastdb_batch_destroy(batch);
    if (accept) {
        put_reference(&test->live, slot, value, ttl);
        delete_reference(&test->live, other);
    }
    REQUIRE(revision == (accept ? test->live.revision : 0));
    compare_get(test, other, false);
}

static void release_snapshot(Exercise *test)
{
    if (test->snapshot != NULL) {
        fastdb_snapshot_release(test->snapshot);
        test->snapshot = NULL;
    }
}

static void verify_live(Exercise *test)
{
    FastDBStats stats;
    REQUIRE_STATUS(fastdb_stats(test->db, &stats), FASTDB_OK);
    REQUIRE(stats.revision == test->live.revision);
    for (size_t slot = 0; slot < KEYS; ++slot)
        compare_get(test, slot, false);
}

static void step(Exercise *test, size_t slot, Operation operation)
{
    Key key = key_at(slot);
    switch (operation) {
    case PUT:
    case PUT_TTL: {
        Value value = next_value(test);
        uint64_t ttl = operation == PUT_TTL ? 1u + random_word(test) % 15u : 0;
        REQUIRE_STATUS(fastdb_put_with_ttl(test->db, key.bytes, key.size, value.bytes, value.size, ttl), FASTDB_OK);
        put_reference(&test->live, slot, value, ttl);
        break;
    }
    case REMOVE:
        REQUIRE_STATUS(fastdb_delete(test->db, key.bytes, key.size), FASTDB_OK);
        delete_reference(&test->live, slot);
        break;
    case GET:
        break; /* Every operation is followed by a point comparison. */
    case CAS: {
        Value value = next_value(test);
        bool accept = (random_word(test) & 1u) != 0;
        uint64_t expected = accept ? visible_revision(&test->live, slot) : test->live.revision + 1;
        REQUIRE_STATUS(fastdb_compare_and_swap(test->db, key.bytes, key.size, expected, value.bytes, value.size),
                       accept ? FASTDB_OK : FASTDB_CONFLICT);
        if (accept)
            put_reference(&test->live, slot, value, 0);
        break;
    }
    case BATCH:
        conditional_batch(test, slot);
        break;
    case RANGE:
    case PREFIX: {
        bool prefer_snapshot = (random_word(test) & 1u) != 0;
        bool snapshot = prefer_snapshot && test->snapshot != NULL;
        size_t limit = 1u + random_word(test) % 9u;
        compare_scan(test, slot, operation == PREFIX, limit, snapshot);
        break;
    }
    case ADVANCE:
        test->live.time += 1u + random_word(test) % 9u;
        atomic_store_explicit(&clock_ms, test->live.time, memory_order_relaxed);
        break;
    case SNAPSHOT:
        if (test->snapshot != NULL) {
            compare_get(test, slot, true);
            release_snapshot(test);
        } else {
            REQUIRE_STATUS(fastdb_snapshot_create(test->db, &test->snapshot), FASTDB_OK);
            test->captured = test->live;
            REQUIRE(fastdb_snapshot_revision(test->snapshot) == test->captured.revision);
        }
        break;
    case OPERATION_COUNT:
        abort();
    }
    compare_get(test, slot, false);
    if (test->snapshot != NULL)
        compare_get(test, slot, true);
}

static void exercise(FastDBMode mode, const char *name, uint32_t seed, size_t steps)
{
    trace_mode = name;
    trace_operation = "open";
    trace_step = 0;
    trace_seed = seed;
    Exercise test = {.live.time = 1000, .rng = seed};
    atomic_store_explicit(&clock_ms, test.live.time, memory_order_relaxed);
    char path[] = "/tmp/fastdb-differential.XXXXXXXX";
    FastDBOptions *options = NULL;
    if (mode != FASTDB_MODE_MEMORY) {
        REQUIRE(mkdtemp(path) != NULL);
        REQUIRE_STATUS(fastdb_options_create(&options), FASTDB_OK);
        FastDBPersistentOptions storage;
        fastdb_persistent_options_default(&storage);
        storage.durability = FASTDB_DURABILITY_SYNC;
        REQUIRE_STATUS(fastdb_options_set_storage(options, mode, path, &storage), FASTDB_OK);
    }
    REQUIRE_STATUS(fastdb_open(options, &test.db), FASTDB_OK);
    for (trace_step = 1; trace_step <= steps; ++trace_step) {
        size_t slot = random_word(&test) % KEYS;
        Operation operation = (Operation)(random_word(&test) % OPERATION_COUNT);
        trace_operation = operation_names[operation];
        step(&test, slot, operation);
        if (mode != FASTDB_MODE_MEMORY && trace_step % 64 == 0) {
            release_snapshot(&test);
            trace_operation = mode == FASTDB_MODE_LSM ? "flush" : "checkpoint";
            REQUIRE_STATUS(mode == FASTDB_MODE_LSM ? fastdb_flush(test.db) : fastdb_checkpoint(test.db), FASTDB_OK);
            if (mode == FASTDB_MODE_LSM && trace_step % 256 == 0) {
                trace_operation = "compact";
                REQUIRE_STATUS(fastdb_compact(test.db), FASTDB_OK);
            }
            verify_live(&test);
        }
        if (mode != FASTDB_MODE_MEMORY && trace_step % 257 == 0) {
            release_snapshot(&test);
            trace_operation = "reopen";
            REQUIRE_STATUS(fastdb_close(test.db), FASTDB_OK);
            REQUIRE_STATUS(fastdb_open(options, &test.db), FASTDB_OK);
            verify_live(&test);
        }
    }
    trace_operation = "final comparison";
    release_snapshot(&test);
    verify_live(&test);
    REQUIRE_STATUS(fastdb_close(test.db), FASTDB_OK);
    if (options != NULL) {
        fastdb_options_destroy(options);
        remove_disk_fixture(path);
    }
    printf("PASS seed=0x%08" PRIx32 " mode=%s steps=%zu revision=%" PRIu64 "\n",
           seed, name, steps, test.live.revision);
}

static bool number(const char *input, uintmax_t maximum, uintmax_t *out)
{
    if (*input < '0' || *input > '9')
        return false;
    errno = 0;
    char *end;
    uintmax_t value = strtoumax(input, &end, 0);
    if (errno != 0 || *end != '\0' || value == 0 || value > maximum)
        return false;
    *out = value;
    return true;
}

int main(int argc, char **argv)
{
    uintmax_t seed = UINT32_C(0x92a64e73), steps = DEFAULT_STEPS;
    if (argc > 3 || (argc > 1 && !number(argv[1], UINT32_MAX, &seed)) ||
        (argc > 2 && !number(argv[2], 1000000, &steps))) {
        fprintf(stderr, "usage: %s [nonzero uint32 seed] [1 to 1000000 steps per mode]\n", argv[0]);
        return 2;
    }
    exercise(FASTDB_MODE_MEMORY, "memory", (uint32_t)seed, (size_t)steps);
    exercise(FASTDB_MODE_MEMORY_PERSISTENT, "memory_persistent", (uint32_t)seed, (size_t)steps);
    exercise(FASTDB_MODE_LSM, "lsm", (uint32_t)seed, (size_t)steps);
    return 0;
}
