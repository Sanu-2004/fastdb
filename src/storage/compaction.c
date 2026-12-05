#include "compaction.h"
#include "recovery.h"

#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef struct Build {
    FDBWalSet *set;
    const FDBCompactionPlan *plan;
    const uint64_t *input_ids;
    FDBManifestLoad candidate;
    size_t key_bytes;
    uint64_t output_begin;
    uint64_t next_output_id;
    uint64_t end_output_id;
    uint64_t input_bytes;
    uint64_t output_bytes;
} Build;

static FastDBStatus add_entry(Build *build, FDBManifestEntry entry)
{
    FDBManifestLoad *candidate = &build->candidate;
    size_t size;
    if (!fdb_add_size(build->key_bytes, entry.min_key.size, &size) ||
        !fdb_add_size(size, entry.max_key.size, &size) ||
        !fdb_manifest_can_fit(&build->set->catalog_limits, candidate->view.count + 1, size))
        return FASTDB_LIMIT_EXCEEDED;
    unsigned char *next = candidate->image + build->key_bytes;
    fdb_manifest_copy_bounds(&entry, &next);
    candidate->entries[candidate->view.count++] = entry;
    build->key_bytes = size;
    return FASTDB_OK;
}

static FastDBStatus take_output_id(void *context, uint64_t *id)
{
    Build *build = context;
    if (build->next_output_id == build->end_output_id)
        return FASTDB_LIMIT_EXCEEDED;
    *id = build->next_output_id++;
    return FASTDB_OK;
}

static FastDBStatus finished(void *context, const char *temporary_name,
                              const FDBSSTProperties *props, bool suffix)
{
    (void)temporary_name;
    Build *build = context;
    FastDBStatus status = add_entry(build, (FDBManifestEntry){
        .id = props->id, .kind = FDB_FILE_SSTABLE, .bytes = props->file_bytes,
        .level = suffix ? build->plan->source_level : build->plan->destination_level,
        .sequence_begin = props->min_sequence, .sequence_end = props->max_sequence,
        .min_key = props->min_key, .max_key = props->max_key,
    });
    if (status == FASTDB_OK)
        build->output_bytes = fdb_saturating_add_u64(build->output_bytes, props->file_bytes);
    return status;
}

static bool selected(uint64_t id, const uint64_t *input_ids, size_t count)
{
    for (size_t i = 0; i < count; ++i) {
        if (input_ids[i] == id)
            return true;
    }
    return false;
}

static const FDBManifestEntry *find_input(const FDBManifest *manifest, uint64_t id)
{
    for (size_t i = 0; i < manifest->count; ++i) {
        if (manifest->entries[i].id == id && manifest->entries[i].kind == FDB_FILE_SSTABLE)
            return &manifest->entries[i];
    }
    return NULL;
}

static bool ranges_overlap(FastDBSlice left_min, FastDBSlice left_max,
                           FastDBSlice right_min, FastDBSlice right_max)
{
    return fdb_compare(left_min, right_max) <= 0 && fdb_compare(right_min, left_max) <= 0;
}

uint64_t fdb_compaction_gc_anchor(const FDBManifest *manifest, const FDBCompactionPolicy *policy,
                                   const FDBCompactionPlan *plan, const uint64_t *input_ids)
{
    if (policy->strategy == FASTDB_COMPACTION_SIZE_TIERED ||
        plan->destination_level != policy->levels - 1 || plan->split_after.size != 0)
        return 0;
    FastDBSlice minimum = {0}, maximum = {0};
    uint64_t anchor = 0;
    for (size_t i = 0; i < plan->count; ++i) {
        const FDBManifestEntry *entry = find_input(manifest, input_ids[i]);
        if (entry == NULL)
            return 0;
        if (i == 0 || fdb_compare(entry->min_key, minimum) < 0)
            minimum = entry->min_key;
        if (i == 0 || fdb_compare(entry->max_key, maximum) > 0)
            maximum = entry->max_key;
        if (entry->sequence_end > anchor)
            anchor = entry->sequence_end;
    }
    for (size_t i = 0; i < manifest->count; ++i) {
        const FDBManifestEntry *entry = &manifest->entries[i];
        /* Newer tables cannot contain an older value exposed by dropping these masks. */
        if (entry->kind == FDB_FILE_SSTABLE && entry->sequence_begin <= anchor &&
            ranges_overlap(minimum, maximum, entry->min_key, entry->max_key) &&
            !selected(entry->id, input_ids, plan->count))
            return 0;
    }
    return anchor;
}

static FastDBStatus validate_inputs(const Build *build, FastDBCompactionStrategy strategy)
{
    const FDBManifest *manifest = &build->set->catalog.view;
    if (strategy == FASTDB_COMPACTION_SIZE_TIERED) {
        /* L0 outputs may overlap any retained file. Reserved input IDs are immutable. */
        for (size_t i = 0; i < build->plan->count; ++i) {
            if (find_input(manifest, build->input_ids[i]) == NULL)
                return FASTDB_CONFLICT;
        }
        return FASTDB_OK;
    }
    const FDBManifestEntry *source = find_input(manifest, build->input_ids[0]);
    if (source == NULL || source->level != build->plan->source_level)
        return FASTDB_CONFLICT;
    FastDBSlice output_max = build->plan->split_after.size == 0 ? source->max_key :
                             build->plan->split_after;
    for (size_t i = 1; i < build->plan->count; ++i) {
        const FDBManifestEntry *entry = find_input(manifest, build->input_ids[i]);
        if (entry == NULL || entry->level != build->plan->destination_level ||
            !ranges_overlap(source->min_key, output_max, entry->min_key, entry->max_key))
            return FASTDB_CONFLICT;
    }
    for (size_t i = 0; i < manifest->count; ++i) {
        const FDBManifestEntry *entry = &manifest->entries[i];
        if (entry->kind == FDB_FILE_SSTABLE &&
            entry->level == build->plan->destination_level &&
            ranges_overlap(source->min_key, output_max, entry->min_key, entry->max_key) &&
            !selected(entry->id, build->input_ids, build->plan->count))
            return FASTDB_CONFLICT;
    }
    return FASTDB_OK;
}

static FastDBStatus allocate_candidate(Build *build)
{
    FDBWalSet *set = build->set;
    FDBManifestLoad *candidate = &build->candidate;
    const FDBManifestLimits *limits = &set->catalog_limits;
    if (limits->max_files > SIZE_MAX / sizeof(*candidate->entries))
        return FASTDB_LIMIT_EXCEEDED;
    candidate->entries = malloc(limits->max_files * sizeof(*candidate->entries));
    candidate->image = malloc(limits->max_bytes);
    if (candidate->image == NULL || candidate->entries == NULL)
        return FASTDB_OUT_OF_MEMORY;
    candidate->view = set->catalog.view;
    candidate->view.entries = candidate->entries;
    candidate->view.count = 0;
    return FASTDB_OK;
}

static FastDBStatus copy_retained(Build *build)
{
    FDBWalSet *set = build->set;
    for (size_t i = 0; i < set->catalog.view.count; ++i) {
        if (selected(set->catalog.view.entries[i].id, build->input_ids, build->plan->count))
            continue;
        FastDBStatus status = add_entry(build, set->catalog.view.entries[i]);
        if (status != FASTDB_OK)
            return status;
    }
    return FASTDB_OK;
}

static FastDBStatus write_outputs(Build *build, const FDBCompactionPolicy *policy,
                                   FDBMergeLimits limits,
                                   pthread_mutex_t *mutex)
{
    FDBWalSet *set = build->set;
    size_t count = build->plan->count;
    size_t outputs = set->catalog_limits.max_files - (set->catalog.view.count - count);
    if (policy->strategy == FASTDB_COMPACTION_SIZE_TIERED) {
        /* Reject a split that cannot reduce the number of runs. */
        if (outputs >= count)
            outputs = count - 1;
        if (limits.target_output_bytes < build->plan->input_bytes)
            limits.target_output_bytes = build->plan->input_bytes;
    }
    if (limits.max_outputs > outputs)
        limits.max_outputs = outputs;
    uint64_t ids_left = UINT64_MAX - set->catalog.view.next_file_id;
    if (limits.max_outputs > ids_left)
        limits.max_outputs = (size_t)ids_left;
    if (limits.max_outputs == 0 || count > limits.max_working_bytes / sizeof(FDBSSTReader *) ||
        set->catalog.view.generation >= UINT64_MAX - 1)
        return FASTDB_LIMIT_EXCEEDED;
    limits.max_working_bytes -= count * sizeof(FDBSSTReader *);
    limits.split_after = build->plan->split_after;
    void *split_key = NULL;
    if (mutex != NULL && limits.split_after.size != 0) {
        split_key = malloc(limits.split_after.size);
        if (split_key == NULL)
            return FASTDB_OUT_OF_MEMORY;
        memcpy(split_key, limits.split_after.data, limits.split_after.size);
        limits.split_after.data = split_key;
    }
    const FDBSSTReader **readers = calloc(count, sizeof(*readers));
    if (readers == NULL) {
        free(split_key);
        return FASTDB_OUT_OF_MEMORY;
    }
    FastDBStatus status = fdb_manifest_reserve_files(set->dir, &set->catalog_limits, &set->catalog.view,
                                                     limits.max_outputs, &build->next_output_id);
    build->output_begin = build->next_output_id;
    build->end_output_id = set->catalog.view.next_file_id;
    for (size_t i = 0; status == FASTDB_OK && i < count; ++i) {
        const FDBManifestEntry *entry = find_input(&set->catalog.view, build->input_ids[i]);
        if (entry == NULL) {
            status = FASTDB_CONFLICT;
            break;
        }
        FDBSSTReader *reader;
        status = fdb_catalog_open_table(set->dir, entry, &limits.output_table, &reader);
        readers[i] = reader;
        build->input_bytes = fdb_saturating_add_u64(build->input_bytes, entry->bytes);
    }
    if (status == FASTDB_OK) {
        const FDBMergeOutput output = {take_output_id, finished, build};
        if (mutex != NULL) {
            set->compaction_outputs_reserved = true;
            set->compaction_output_begin = build->output_begin;
            set->compaction_output_end = build->end_output_id;
            pthread_mutex_unlock(mutex);
        }
        status = fdb_sst_merge_split(set->dir, readers, count, &limits, &output);
        if (mutex != NULL) {
            pthread_mutex_lock(mutex);
            set->compaction_outputs_reserved = false;
            set->compaction_output_begin = 0;
            set->compaction_output_end = 0;
        }
        if (set->poisoned)
            status = FASTDB_COMMIT_UNCERTAIN;
        for (size_t i = 0; status == FASTDB_OK && i < count; ++i) {
            if (build->input_ids[i] != fdb_sst_reader_properties(readers[i])->id)
                status = FASTDB_CONFLICT;
        }
        if (status == FASTDB_OK && mutex != NULL)
            status = validate_inputs(build, policy->strategy);
        if (status == FASTDB_OK && mutex != NULL && limits.gc_anchor != 0 &&
            limits.gc_anchor != fdb_compaction_gc_anchor(&set->catalog.view, policy,
                                                         build->plan, build->input_ids))
            status = FASTDB_CONFLICT;
    }
    for (size_t i = 0; i < count; ++i) {
        FastDBStatus closed = fdb_sst_reader_close((FDBSSTReader *)readers[i]);
        if (status == FASTDB_OK)
            status = closed;
    }
    free(readers);
    free(split_key);
    return status;
}

static FastDBStatus rename_outputs(const Build *build, size_t count)
{
    const FDBManifest *candidate = &build->candidate.view;
    for (size_t i = 0; i < count; ++i) {
        char temporary[sizeof(".sst-18446744073709551615.tmp")];
        char final_name[sizeof("sst-18446744073709551615")];
        uint64_t id = candidate->entries[i].id;
        (void)snprintf(temporary, sizeof(temporary), ".sst-%020" PRIu64 ".tmp", id);
        (void)snprintf(final_name, sizeof(final_name), "sst-%020" PRIu64, id);
        FastDBStatus status = fdb_dir_rename_new(build->set->dir, temporary, final_name);
        if (status != FASTDB_OK)
            return status;
    }
    return fdb_dir_sync(build->set->dir);
}

static int order_by_id(const void *a, const void *b)
{
    uint64_t left = ((const FDBManifestEntry *)a)->id;
    uint64_t right = ((const FDBManifestEntry *)b)->id;
    return (left > right) - (left < right);
}

static FastDBStatus publish(Build *build, uint32_t levels, size_t outputs)
{
    FDBWalSet *set = build->set;
    FDBManifest *next = &build->candidate.view;
    uint64_t generation = set->catalog.view.generation;
    if (outputs == 0 || build->next_output_id - build->output_begin != outputs)
        return FASTDB_CORRUPTION;
    if (generation == UINT64_MAX)
        return FASTDB_LIMIT_EXCEEDED;
    next->generation = generation + 1;
    next->next_file_id = set->catalog.view.next_file_id;
    next->sequence = set->catalog.view.sequence;
    FastDBStatus status = fdb_compaction_check_levels(next, levels);
    if (status == FASTDB_OK)
        status = rename_outputs(build, outputs);
    if (status == FASTDB_OK)
        qsort(build->candidate.entries, next->count, sizeof(*next->entries), order_by_id);
    if (status == FASTDB_OK)
        status = fdb_manifest_publish(set->dir, &set->catalog_limits, generation, next);
    if (status != FASTDB_OK)
        return status;
    FastDBStorageActivity *activity = &set->activity;
    activity->compaction_jobs_published = fdb_saturating_add_u64(activity->compaction_jobs_published, 1);
    activity->compaction_input_bytes = fdb_saturating_add_u64(activity->compaction_input_bytes,
                                                            build->input_bytes);
    activity->compaction_output_bytes = fdb_saturating_add_u64(activity->compaction_output_bytes,
                                                             build->output_bytes);
    if (set->last_compaction_inputs != NULL) {
        memcpy(set->last_compaction_inputs, build->input_ids, build->plan->count * sizeof(uint64_t));
        set->last_compaction_output_begin = build->output_begin;
        set->last_compaction = (FastDBCompactionPublication){
            next->generation, build->input_bytes, build->output_bytes, build->plan->count, outputs,
        };
    }
    status = fdb_wal_set_install_catalog(set, &build->candidate);
    return status == FASTDB_OK ? fdb_storage_reclaim_orphans(set) : status;
}

FastDBStatus fdb_compact_once(FDBWalSet *set, const FDBCompactionPolicy *policy,
                               const FDBCompactionPlan *plan, const uint64_t *input_ids,
                               const FDBMergeLimits *limits, pthread_mutex_t *mutex)
{
    if (set->poisoned)
        return FASTDB_COMMIT_UNCERTAIN;
    Build build = {.set = set, .plan = plan, .input_ids = input_ids};
    FastDBStatus status = allocate_candidate(&build);
    if (status == FASTDB_OK)
        status = write_outputs(&build, policy, *limits, mutex);
    size_t outputs = build.candidate.view.count;
    if (status == FASTDB_OK)
        status = copy_retained(&build);
    if (status == FASTDB_OK)
        status = publish(&build, policy->levels, outputs);
    if (status == FASTDB_COMMIT_UNCERTAIN)
        set->poisoned = true;
    if (status != FASTDB_OK)
        set->activity.compaction_job_errors = fdb_saturating_add_u64(set->activity.compaction_job_errors, 1);
    fdb_manifest_release(&build.candidate);
    return status;
}
