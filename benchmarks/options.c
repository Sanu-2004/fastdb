#include "bench.h"

#include <errno.h>
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static const char *const mode_names[] = {"memory", "memory_persistent", "lsm"};
static const char *const durability_names[] = {"sync", "async", "interval", "group_commit"};
static const char *const workload_names[] = {"sequential", "random", "hot-key", "negative", "mixed"};
static const char *const format_names[] = {"text", "json", "csv"};
static const char *const compaction_names[] = {"leveled", "size_tiered", "disabled"};

#define ARRAY_LENGTH(values) (sizeof(values) / sizeof(*(values)))

void bench_usage(void)
{
    puts("Usage: fastdb-bench [--mode memory|memory_persistent|lsm]\n"
         "  --workload sequential|random|hot-key|negative|mixed  --format text|json|csv\n"
         "  --operations N  --records N  --threads N  --warmup N  --duration-ms N\n"
         "  --seed N  --key-bytes N  --value-bytes N  --read-percent N  --memory-bytes N\n"
         "  --durability sync|async|interval|group_commit\n"
         "  --block-bytes N  --bloom-bits N  --cache-bytes N  --flush-bytes N\n"
         "  --compaction leveled|size_tiered|disabled  --level0-trigger N");
}

static int named_value(const char *name, const char *const *values, size_t count)
{
    for (size_t i = 0; i < count; ++i) {
        if (strcmp(name, values[i]) == 0)
            return (int)i;
    }
    return -1;
}

static bool number(const char *text, uint64_t min, uint64_t max, uint64_t *out)
{
    if (*text < '0' || *text > '9')
        return false;
    char *end;
    errno = 0;
    uintmax_t value = strtoumax(text, &end, 10);
    if (errno != 0 || *end != '\0' || value < min || value > max)
        return false;
    *out = (uint64_t)value;
    return true;
}

bool bench_parse(int argc, char **argv, Settings *settings)
{
    enum { MIB = 1024 * 1024 };
    *settings = (Settings){
        .operations = 10000, .records = 1000, .threads = 1, .seed = 1,
        .key_bytes = 16, .value_bytes = 256, .read_percent = UINT64_MAX,
        .memory_bytes = 64 * MIB, .block_bytes = 16384, .bloom_bits = 10, .level0_trigger = 4,
        .workload = MIXED,
    };
    const struct NumericOption {
        const char *name;
        uint64_t min, max;
        uint64_t *out;
        bool lsm_only;
    } numeric[] = {
        {"--operations", 1, 1000000, &settings->operations, false},
        {"--records", 1, 1000000, &settings->records, false},
        {"--threads", 1, 64, &settings->threads, false},
        {"--warmup", 0, 1000000, &settings->warmup, false},
        {"--duration-ms", 1, 3600000, &settings->duration_ms, false},
        {"--seed", 0, UINT64_MAX, &settings->seed, false},
        {"--key-bytes", 8, 4096, &settings->key_bytes, false},
        {"--value-bytes", 0, MIB, &settings->value_bytes, false},
        {"--read-percent", 0, 100, &settings->read_percent, false},
        {"--memory-bytes", 1, SIZE_MAX, &settings->memory_bytes, false},
        {"--block-bytes", 64, MIB, &settings->block_bytes, true},
        {"--bloom-bits", 0, 30, &settings->bloom_bits, true},
        {"--cache-bytes", 0, SIZE_MAX, &settings->cache_bytes, true},
        {"--flush-bytes", 0, SIZE_MAX, &settings->flush_bytes, true},
        {"--level0-trigger", 1, 128, &settings->level0_trigger, true},
    };
    int mode = FASTDB_MODE_MEMORY, durability = -1, workload = MIXED, format = TEXT, compaction = -1;
    const struct NamedOption {
        const char *name;
        const char *const *choices;
        size_t count;
        int *out;
    } named[] = {
        {"--mode", mode_names, ARRAY_LENGTH(mode_names), &mode},
        {"--durability", durability_names, ARRAY_LENGTH(durability_names), &durability},
        {"--workload", workload_names, ARRAY_LENGTH(workload_names), &workload},
        {"--format", format_names, ARRAY_LENGTH(format_names), &format},
        {"--compaction", compaction_names, ARRAY_LENGTH(compaction_names), &compaction},
    };
    bool lsm_options = false;
    for (int arg = 1; arg < argc; arg += 2) {
        if (arg + 1 == argc)
            return false;
        const char *name = argv[arg], *value = argv[arg + 1];
        bool found = false;
        for (size_t i = 0; i < ARRAY_LENGTH(numeric); ++i) {
            if (strcmp(name, numeric[i].name) != 0)
                continue;
            if (!number(value, numeric[i].min, numeric[i].max, numeric[i].out))
                return false;
            lsm_options |= numeric[i].lsm_only;
            found = true;
            break;
        }
        if (found)
            continue;
        for (size_t i = 0; i < ARRAY_LENGTH(named); ++i) {
            if (strcmp(name, named[i].name) != 0)
                continue;
            *named[i].out = named_value(value, named[i].choices, named[i].count);
            if (*named[i].out < 0)
                return false;
            found = true;
            break;
        }
        if (!found)
            return false;
    }
    settings->mode = (FastDBMode)mode;
    settings->durability = durability < 0 ? FASTDB_DURABILITY_SYNC : (FastDBDurability)durability;
    settings->workload = (Workload)workload;
    settings->format = (Format)format;
    settings->compaction = compaction < 0 ? LEVELED : (Compaction)compaction;
    if (settings->read_percent == UINT64_MAX)
        settings->read_percent = workload == NEGATIVE ? 100 : 80;
    return (mode != FASTDB_MODE_MEMORY || durability < 0) &&
           (mode == FASTDB_MODE_LSM || (!lsm_options && compaction < 0)) &&
           (workload != NEGATIVE || settings->read_percent == 100) &&
           settings->threads <= settings->operations;
}

typedef enum FieldType { STRING_FIELD, INTEGER_FIELD, REAL_FIELD } FieldType;
typedef struct Field {
    const char *name;
    FieldType type;
    union { const char *string; uint64_t integer; double real; } value;
    bool unavailable;
} Field;

static void print_value(const Field *field, Format format)
{
    if (field->unavailable) {
        if (format != CSV)
            fputs(format == JSON ? "null" : "n/a", stdout);
    } else if (field->type == INTEGER_FIELD) {
        printf("%" PRIu64, field->value.integer);
    } else if (field->type == REAL_FIELD) {
        printf("%.6f", field->value.real);
    } else if (format == JSON) {
        printf("\"%s\"", field->value.string);
    } else {
        fputs(field->value.string, stdout);
    }
}

bool bench_print(const Settings *s, const Report *r)
{
#define NUM(name, integer_value) {name, INTEGER_FIELD, {.integer = (integer_value)}, false}
#define STR(name, string_value) {name, STRING_FIELD, {.string = (string_value)}, false}
#define RATIO(name, a, b) {name, REAL_FIELD, {.real = (double)(a) / ((b) != 0 ? (double)(b) : 1)}, (b) == 0}
    uint64_t disk = r->wal_bytes + r->sstable_bytes + r->checkpoint_bytes;
    uint64_t written = r->wal_frame_bytes + r->flush_bytes +
                       r->checkpoint_written_bytes + r->compaction_output_bytes;
    uint64_t logical_dataset = s->records * (s->key_bytes + s->value_bytes);
    const Field fields[] = {
        STR("mode", mode_names[s->mode]), STR("workload", workload_names[s->workload]),
        STR("durability", s->mode == FASTDB_MODE_MEMORY ? "none" : durability_names[s->durability]),
        STR("compaction", s->mode == FASTDB_MODE_LSM ? compaction_names[s->compaction] : "none"),
        STR("fastdb_version", fastdb_version()),
        NUM("records", s->records), NUM("operations_cap", s->operations),
        NUM("threads", s->threads), NUM("warmup", s->warmup), NUM("duration_ms", s->duration_ms),
        NUM("seed", s->seed), NUM("key_bytes", s->key_bytes), NUM("value_bytes", s->value_bytes),
        NUM("read_percent", s->read_percent), NUM("memory_cap_bytes", s->memory_bytes),
        NUM("block_bytes", s->mode == FASTDB_MODE_LSM ? s->block_bytes : 0),
        NUM("bloom_bits", s->mode == FASTDB_MODE_LSM ? s->bloom_bits : 0),
        NUM("cache_bytes", s->cache_bytes), NUM("flush_threshold_bytes", s->flush_bytes),
        NUM("level0_trigger", s->mode == FASTDB_MODE_LSM ? s->level0_trigger : 0),
        NUM("operations", r->operations), NUM("reads", r->reads), NUM("writes", r->writes),
        NUM("misses", r->misses), NUM("busy_retries", r->busy_retries),
        NUM("workload_checksum", r->workload_checksum),
        NUM("elapsed_ns", r->elapsed_ns), RATIO("ops_per_second", (double)r->operations * 1e9, r->elapsed_ns),
        NUM("p50_ns", r->p50_ns), NUM("p95_ns", r->p95_ns), NUM("p99_ns", r->p99_ns), NUM("max_ns", r->max_ns),
        NUM("read_max_ns", r->read_max_ns), NUM("write_max_ns", r->write_max_ns),
        NUM("load_ns", r->load_ns), NUM("warmup_ns", r->warmup_ns),
        NUM("maintenance_ns", r->maintenance_ns), NUM("recovery_ns", r->recovery_ns),
        NUM("peak_rss_kib", r->peak_rss_kib), NUM("engine_bytes", r->engine_bytes),
        NUM("disk_bytes", disk), NUM("sstable_bytes", r->sstable_bytes),
        NUM("checkpoint_bytes", r->checkpoint_bytes), NUM("wal_bytes", r->wal_bytes),
        NUM("wal_frame_bytes", r->wal_frame_bytes), NUM("flush_output_bytes", r->flush_bytes),
        NUM("checkpoint_output_bytes", r->checkpoint_written_bytes),
        NUM("compaction_output_bytes", r->compaction_output_bytes),
        NUM("compaction_input_bytes", r->compaction_input_bytes), NUM("compaction_jobs", r->compaction_jobs),
        NUM("compaction_ns", r->compaction_ns), NUM("manual_compaction_bytes", r->manual_compaction_bytes),
        RATIO("manual_compaction_bytes_per_second", (double)r->manual_compaction_bytes * 1e9, r->compaction_ns),
        NUM("table_probes", r->table_probes), NUM("cache_hits", r->cache_hits),
        NUM("cache_misses", r->cache_misses), NUM("wal_syncs", r->wal_syncs),
        NUM("bloom_negatives", r->bloom_negatives), NUM("bloom_positives", r->bloom_positives),
        NUM("bloom_false_positives", r->bloom_false_positives),
        NUM("logical_write_bytes", r->logical_write_bytes), NUM("logical_dataset_bytes", logical_dataset),
        RATIO("read_amp_table_probes_per_get", r->table_probes, r->reads),
        RATIO("write_amp_stored_bytes_per_logical_byte", written, r->logical_write_bytes),
        RATIO("space_amp_referenced_bytes_per_logical_byte", disk, logical_dataset),
    };
#undef NUM
#undef STR
#undef RATIO
    if (s->format == JSON)
        putchar('{');
    else if (s->format == CSV) {
        for (size_t i = 0; i < ARRAY_LENGTH(fields); ++i)
            printf("%s%s", i == 0 ? "" : ",", fields[i].name);
        putchar('\n');
    } else {
        printf("FastDB benchmark %.2f ops/s\n", (double)r->operations * 1e9 / (double)r->elapsed_ns);
    }
    for (size_t i = 0; i < ARRAY_LENGTH(fields); ++i) {
        if (s->format == JSON)
            printf("%s\"%s\":", i == 0 ? "" : ",", fields[i].name);
        else if (s->format == CSV && i != 0)
            putchar(',');
        else if (s->format == TEXT)
            printf("%s=", fields[i].name);
        print_value(&fields[i], s->format);
        if (s->format == TEXT)
            putchar('\n');
    }
    if (s->format == JSON)
        putchar('}');
    if (s->format != TEXT)
        putchar('\n');
    return fflush(stdout) == 0 && !ferror(stdout);
}
