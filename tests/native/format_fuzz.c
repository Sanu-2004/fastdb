#include "disk_fixture.h"
#include "crc32c.h"
#include "manifest.h"
#include "sstable_format.h"
#include "wal.h"

#include <errno.h>
#include <inttypes.h>

enum { MAX_IMAGE = 4096, DEFAULT_ROUNDS = 256, MAX_ROUNDS = 100000 };

typedef struct Image {
    unsigned char bytes[MAX_IMAGE];
    size_t size;
} Image;

typedef struct Corpus {
    Image record, manifest, wal, tables[2];
} Corpus;

static const FDBWalLimits wal_limits = {16, 64, 16, 512, MAX_IMAGE};
static const FDBManifestLimits manifest_limits = {16, MAX_IMAGE, 16, 3};
static const FDBSSTLimits table_limits = {16, 64, 256, 256, 1024, 256, 10, false, 0};
static const FDBRecord rows[] = {
    {{"a\0", 2}, {"\xff\0xyz", 5}, 1, 500, FDB_PUT},
    {{"b", 1}, {0}, 2, 0, FDB_DELETE},
    {{"c", 1}, {"empty follows", 13}, 3, 0, FDB_PUT},
};

static uint32_t next_random(uint32_t *state)
{
    uint32_t value = *state;
    value ^= value << 13;
    value ^= value >> 17;
    value ^= value << 5;
    return *state = value;
}

static void mutate(const Image *seed, Image *image, uint32_t *random, size_t first, size_t last)
{
    CHECK(first < last && last <= seed->size);
    *image = *seed;
    switch (next_random(random) % 5) {
    case 0:
        break;
    case 1:
        image->size = next_random(random) % seed->size;
        break;
    default: {
        size_t edits = 1 + next_random(random) % 4;
        for (size_t i = 0; i < edits; ++i) {
            size_t offset = first + next_random(random) % (last - first);
            image->bytes[offset] ^= (unsigned char)(1U << (next_random(random) % 8));
        }
    }
    }
}

static void read_image(const FDBDirectory *dir, const char *name, Image *image)
{
    int fd;
    uint64_t size;
    OK(fdb_dir_open_file(dir, name, FDB_FILE_READ, &fd));
    OK(fdb_fs_size(fd, &size));
    CHECK(size > 0 && size <= MAX_IMAGE);
    OK(fdb_fs_read(NULL, fd, 0, image->bytes, (size_t)size, &image->size));
    CHECK(image->size == size);
    OK(fdb_fs_close(fd));
}

static void write_image(const FDBDirectory *dir, const char *name, const Image *image)
{
    int fd;
    size_t written;
    OK(fdb_dir_open_file(dir, name, FDB_FILE_READ_WRITE, &fd));
    OK(fdb_fs_truncate(NULL, fd, image->size));
    OK(fdb_fs_write(NULL, fd, 0, image->bytes, image->size, &written));
    CHECK(written == image->size);
    OK(fdb_fs_close(fd));
}

static void seed_corpus(const FDBDirectory *dir, Corpus *corpus)
{
    OK(fdb_record_encode(&rows[0], corpus->record.bytes, MAX_IMAGE, &corpus->record.size));
    FDBManifest manifest;
    OK(fdb_manifest_new(FDB_MODE_LSM, &manifest));
    /* The test corpus is independent of the operating system's random database ID. */
    memset(manifest.database_id, 0x71, sizeof(manifest.database_id));
    OK(fdb_manifest_publish(dir, &manifest_limits, 0, &manifest));
    uint64_t file_id;
    OK(fdb_manifest_reserve_file(dir, &manifest_limits, &manifest, &file_id));
    const FDBManifestEntry entry = {.id = file_id, .kind = FDB_FILE_WAL, .bytes = FDB_WAL_HEADER_BYTES};
    uint64_t generation = manifest.generation++;
    manifest.count = 1;
    manifest.entries = &entry;
    OK(fdb_manifest_publish(dir, &manifest_limits, generation, &manifest));
    read_image(dir, "MANIFEST", &corpus->manifest);

    FDBWal wal;
    OK(fdb_wal_create(dir, "wal-fuzz", 1, 0, &wal_limits, &wal));
    OK(fdb_wal_append(&wal, rows, sizeof(rows) / sizeof(rows[0]), true));
    OK(fdb_wal_close(&wal));
    read_image(dir, "wal-fuzz", &corpus->wal);

    for (size_t i = 0; i < 2; ++i) {
        FDBSSTLimits options = table_limits;
        options.partitioned = i != 0;
        FDBSSTWriter *writer;
        OK(fdb_sst_writer_open(dir, "table-fuzz", 2, &options, &writer));
        for (size_t row = 0; row < sizeof(rows) / sizeof(rows[0]); ++row)
            OK(fdb_sst_writer_add(writer, &rows[row]));
        FDBSSTProperties properties;
        OK(fdb_sst_writer_finish(writer, &properties));
        OK(fdb_sst_writer_destroy(writer));
        read_image(dir, "table-fuzz", &corpus->tables[i]);
        if (i == 0)
            OK(fdb_dir_unlink(dir, "table-fuzz"));
    }
}

static FastDBStatus fuzz_record(const Image *seed, Image *image, uint32_t *random)
{
    mutate(seed, image, random, 0, seed->size);
    FDBRecord decoded;
    size_t consumed;
    FastDBStatus status = fdb_record_decode(image->bytes, image->size, 16, 64, &decoded, &consumed);
    if (status == FASTDB_OK) {
        unsigned char output[FDB_RECORD_HEADER_BYTES + 16 + 64];
        size_t written;
        OK(fdb_record_encode(&decoded, output, sizeof(output), &written));
        CHECK(written == consumed && written <= image->size && memcmp(output, image->bytes, written) == 0);
    } else {
        CHECK(consumed == 0);
    }
    return status;
}

static FastDBStatus fuzz_manifest(const FDBDirectory *dir, const Image *seed, Image *image, uint32_t *random)
{
    mutate(seed, image, random, 0, seed->size - 4);
    if (image->size == seed->size && next_random(random) % 2 == 0)
        fdb_encode_u32(image->bytes + image->size - 4, fdb_crc32c(image->bytes, image->size - 4));
    write_image(dir, "MANIFEST", image);
    FDBManifestLoad catalog;
    FastDBStatus status = fdb_manifest_load(dir, &manifest_limits, &catalog);
    if (status == FASTDB_OK) {
        CHECK(catalog.view.count <= manifest_limits.max_files);
        fdb_manifest_release(&catalog);
    }
    return status;
}

static FastDBStatus count_wal_rows(void *context, const unsigned char *bytes, size_t size,
                                  size_t count, uint64_t first)
{
    size_t *seen = context;
    CHECK(*seen == 0 && count > 0 && count <= wal_limits.max_batch_operations && first == 1);
    for (size_t i = 0; i < count; ++i) {
        FDBRecord record;
        size_t used;
        OK(fdb_record_decode(bytes, size, 16, 64, &record, &used));
        CHECK(record.sequence == first + i && used <= size);
        bytes += used;
        size -= used;
    }
    CHECK(size == 0);
    *seen = count;
    return FASTDB_OK;
}

static FastDBStatus fuzz_wal(const FDBDirectory *dir, const Image *seed, Image *image, uint32_t *random)
{
    if (next_random(random) % 2 == 0) {
        const size_t payload = FDB_WAL_HEADER_BYTES + FDB_WAL_FRAME_BYTES;
        mutate(seed, image, random, payload, seed->size);
        if (image->size == seed->size) {
            unsigned char *frame = image->bytes + FDB_WAL_HEADER_BYTES;
            fdb_encode_u32(frame + 12, fdb_crc32c(image->bytes + payload, image->size - payload));
            fdb_encode_u32(frame + 28, fdb_crc32c(frame, 28));
        }
    } else {
        mutate(seed, image, random, 0, seed->size);
    }
    write_image(dir, "wal-fuzz", image);
    size_t rows_seen = 0;
    const FDBWalReplay replay = {.visit = count_wal_rows, .context = &rows_seen};
    FDBWal wal;
    FastDBStatus status = fdb_wal_open(dir, "wal-fuzz", 1, 0, &wal_limits, FDB_WAL_REPAIR_TAIL, &replay, &wal);
    if (status == FASTDB_OK) {
        CHECK(wal.sequence == rows_seen && wal.offset <= image->size);
        OK(fdb_wal_close(&wal));
    }
    return status;
}

static FastDBStatus fuzz_table(const FDBDirectory *dir, const Image *seed, Image *image, uint32_t *random)
{
    if (next_random(random) % 2 == 0) {
        size_t block_start = SST_HEADER_BYTES;
        size_t block_end = block_start + SST_BLOCK_HEADER_BYTES +
                           fdb_decode_u32(seed->bytes + block_start + 4) +
                           SST_OFFSET_BYTES * fdb_decode_u32(seed->bytes + block_start + 8);
        CHECK(block_end <= seed->size);
        mutate(seed, image, random, block_start + SST_BLOCK_HEADER_BYTES, block_end);
        if (image->size == seed->size)
            fdb_encode_u32(image->bytes + block_start + 12,
                           fdb_crc32c(image->bytes + block_start + SST_BLOCK_HEADER_BYTES,
                                      block_end - block_start - SST_BLOCK_HEADER_BYTES));
    } else {
        mutate(seed, image, random, 0, seed->size);
    }
    write_image(dir, "table-fuzz", image);
    FDBSSTReader *reader;
    FastDBStatus status = fdb_sst_reader_open(dir, "table-fuzz", 2, &table_limits, &reader);
    if (status == FASTDB_OK) {
        status = fdb_sst_reader_verify(reader);
        OK(fdb_sst_reader_close(reader));
    }
    return status;
}

static FastDBStatus fuzz_config(FastDBOptions *options, const FastDBConfig *seed, uint32_t *random)
{
    FastDBConfig config = *seed;
    const size_t values[] = {0, 1, 16, 512, 65536, UINT32_MAX, SIZE_MAX};
    size_t value = values[next_random(random) % (sizeof(values) / sizeof(values[0]))];
    switch (next_random(random) % 9) {
    case 0: config.limits.max_memory_bytes = value; break;
    case 1: config.limits.max_value_bytes = value; break;
    case 2: config.storage.max_wal_frame_bytes = value; break;
    case 3: config.storage.max_open_files = value; break;
    case 4: config.storage.max_index_bytes = value; break;
    case 5: config.compaction.target_file_bytes = value; break;
    case 6: config.compaction.max_levels = (uint32_t)value; break;
    case 7: config.block_cache_bytes = value; break;
    case 8: config.partitioned_sstables = true; break;
    }
    FastDBStatus status = fastdb_options_set_config(options, ".", &config);
    FastDBConfig current;
    OK(fastdb_options_config(options, &current));
    if (status == FASTDB_OK)
        OK(fastdb_options_set_config(options, ".", &current));
    OK(fastdb_options_set_config(options, ".", seed));
    return status;
}

static uint32_t parse_number(const char *argument, uint32_t maximum)
{
    char *end;
    errno = 0;
    unsigned long value = strtoul(argument, &end, 0);
    CHECK(errno == 0 && end != argument && *end == '\0' && value > 0 && value <= maximum);
    return (uint32_t)value;
}

int main(int argc, char **argv)
{
    CHECK(argc == 1 || argc == 3);
    uint32_t seed = argc == 3 ? parse_number(argv[1], UINT32_MAX) : UINT32_C(0xc2476a19);
    size_t rounds = argc == 3 ? parse_number(argv[2], MAX_ROUNDS) : DEFAULT_ROUNDS;
    CHECK(rounds >= 64);
    uint32_t random = seed;
    printf("format fuzz seed=0x%08" PRIx32 " rounds=%zu\n", seed, rounds);
    fflush(stdout);
    char path[] = "/tmp/fastdb-format-fuzz.XXXXXXXX";
    CHECK(mkdtemp(path) != NULL);
    FDBDirectory dir;
    OK(fdb_dir_lock(path, NULL, &dir));
    Corpus corpus = {0};
    seed_corpus(&dir, &corpus);
    FastDBOptions *options = disk_options(path, FASTDB_DURABILITY_SYNC);
    FastDBConfig config;
    OK(fastdb_options_config(options, &config));

    const char *names[] = {"record", "manifest", "wal", "flat_table", "partitioned_table", "config"};
    size_t accepted[sizeof(names) / sizeof(names[0])] = {0};
    Image image;
    for (size_t i = 0; i < rounds; ++i) {
        FastDBStatus results[sizeof(names) / sizeof(names[0])];
        results[0] = fuzz_record(&corpus.record, &image, &random);
        results[1] = fuzz_manifest(&dir, &corpus.manifest, &image, &random);
        results[2] = fuzz_wal(&dir, &corpus.wal, &image, &random);
        results[3] = fuzz_table(&dir, &corpus.tables[0], &image, &random);
        results[4] = fuzz_table(&dir, &corpus.tables[1], &image, &random);
        results[5] = fuzz_config(options, &config, &random);
        for (size_t j = 0; j < sizeof(results) / sizeof(results[0]); ++j) {
            FastDBStatus status = results[j];
            if (status == FASTDB_OK) {
                ++accepted[j];
            } else if (status != FASTDB_CORRUPTION && status != FASTDB_LIMIT_EXCEEDED &&
                       status != FASTDB_UNSUPPORTED && status != FASTDB_INVALID_ARGUMENT) {
                fprintf(stderr, "round=%zu target=%s unexpected %s\n", i, names[j], fastdb_status_string(status));
                abort();
            }
        }
    }
    for (size_t i = 0; i < sizeof(accepted) / sizeof(accepted[0]); ++i) {
        CHECK(accepted[i] > 0 && accepted[i] < rounds);
        printf("%s accepted=%zu rejected=%zu\n", names[i], accepted[i], rounds - accepted[i]);
    }
    fastdb_options_destroy(options);
    OK(fdb_dir_close(&dir));
    remove_disk_fixture(path);
}
