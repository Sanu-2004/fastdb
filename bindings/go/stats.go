package fastdb

/*
#include <fastdb/fastdb.h>
*/
import "C"

// LatencyBucketCount is the number of native latency histogram buckets.
const LatencyBucketCount = C.FASTDB_LATENCY_BUCKETS

// Stats reports the current revision and charged engine memory.
type Stats struct {
	Revision      uint64
	RecordCount   uint
	MemoryBytes   uint
	IteratorBytes uint
	OpenIterators uint
}

// Stats reports the current revision and charged engine memory.
func (db *DB) Stats() (Stats, error) {
	h, err := db.pin()
	if err != nil {
		return Stats{}, err
	}
	defer h.mu.RUnlock()
	var in C.FastDBStats
	if err := statusError(C.fastdb_stats(h.db, &in)); err != nil {
		return Stats{}, err
	}
	return Stats{
		Revision:      uint64(in.revision),
		RecordCount:   uint(in.record_count),
		MemoryBytes:   uint(in.memory_bytes),
		IteratorBytes: uint(in.iterator_bytes),
		OpenIterators: uint(in.open_iterators),
	}, nil
}

// BlockCacheStats reports cache activity and allocated and reserved bytes.
type BlockCacheStats struct {
	Hits        uint64
	Misses      uint64
	Evictions   uint64
	MemoryBytes uint
	MaxBytes    uint
	Entries     uint
}

// BlockCacheStats reports cache activity and allocated and reserved bytes.
func (db *DB) BlockCacheStats() (BlockCacheStats, error) {
	h, err := db.pin()
	if err != nil {
		return BlockCacheStats{}, err
	}
	defer h.mu.RUnlock()
	var in C.FastDBBlockCacheStats
	if err := statusError(C.fastdb_block_cache_stats(h.db, &in)); err != nil {
		return BlockCacheStats{}, err
	}
	return BlockCacheStats{
		Hits:        uint64(in.hits),
		Misses:      uint64(in.misses),
		Evictions:   uint64(in.evictions),
		MemoryBytes: uint(in.memory_bytes),
		MaxBytes:    uint(in.max_bytes),
		Entries:     uint(in.entries),
	}, nil
}

// StorageLevelStats counts stored files and bytes at one LSM level.
type StorageLevelStats struct {
	Files uint
	Bytes uint64
}

func storageLevelStats(in C.FastDBStorageLevelStats) StorageLevelStats {
	return StorageLevelStats{
		Files: uint(in.files),
		Bytes: uint64(in.bytes),
	}
}

// StorageActivity counts appends and maintenance publications over the open handle's lifetime.
type StorageActivity struct {
	WALFrameBytesAppended   uint64
	FlushFilesPublished     uint64
	FlushOutputBytes        uint64
	CheckpointsPublished    uint64
	CheckpointOutputBytes   uint64
	CompactionJobsPublished uint64
	CompactionJobErrors     uint64
	CompactionInputBytes    uint64
	CompactionOutputBytes   uint64
}

func storageActivity(in C.FastDBStorageActivity) StorageActivity {
	return StorageActivity{
		WALFrameBytesAppended:   uint64(in.wal_frame_bytes_appended),
		FlushFilesPublished:     uint64(in.flush_files_published),
		FlushOutputBytes:        uint64(in.flush_output_bytes),
		CheckpointsPublished:    uint64(in.checkpoints_published),
		CheckpointOutputBytes:   uint64(in.checkpoint_output_bytes),
		CompactionJobsPublished: uint64(in.compaction_jobs_published),
		CompactionJobErrors:     uint64(in.compaction_job_errors),
		CompactionInputBytes:    uint64(in.compaction_input_bytes),
		CompactionOutputBytes:   uint64(in.compaction_output_bytes),
	}
}

// StorageStats reports the referenced storage inventory and maintenance activity.
type StorageStats struct {
	Mode                     Mode
	ActiveMemtableBytes      uint
	FrozenMemtableBytes      uint
	SnapshotBytes            uint
	ReservedEngineBytes      uint
	CompactionWorkspaceBytes uint
	CatalogGeneration        uint64
	WALFiles                 uint
	WALBytes                 uint64
	ActiveWALBytes           uint64
	CheckpointFiles          uint
	CheckpointBytes          uint64
	SSTableFiles             uint
	SSTableBytes             uint64
	Levels                   []StorageLevelStats
	Activity                 StorageActivity
}

// StorageStats reports the referenced storage inventory and maintenance activity.
func (db *DB) StorageStats() (StorageStats, error) {
	h, err := db.pin()
	if err != nil {
		return StorageStats{}, err
	}
	defer h.mu.RUnlock()
	var in C.FastDBStorageStats
	if err := statusError(C.fastdb_storage_stats(h.db, &in)); err != nil {
		return StorageStats{}, err
	}
	if uint32(in.level_count) > uint32(len(in.levels)) {
		return StorageStats{}, Corruption
	}
	levels := make([]StorageLevelStats, int(in.level_count))
	for i := range levels {
		levels[i] = storageLevelStats(in.levels[i])
	}
	return StorageStats{
		Mode:                     Mode(in.mode),
		ActiveMemtableBytes:      uint(in.active_memtable_bytes),
		FrozenMemtableBytes:      uint(in.frozen_memtable_bytes),
		SnapshotBytes:            uint(in.snapshot_bytes),
		ReservedEngineBytes:      uint(in.reserved_engine_bytes),
		CompactionWorkspaceBytes: uint(in.compaction_workspace_bytes),
		CatalogGeneration:        uint64(in.catalog_generation),
		WALFiles:                 uint(in.wal_files),
		WALBytes:                 uint64(in.wal_bytes),
		ActiveWALBytes:           uint64(in.active_wal_bytes),
		CheckpointFiles:          uint(in.checkpoint_files),
		CheckpointBytes:          uint64(in.checkpoint_bytes),
		SSTableFiles:             uint(in.sstable_files),
		SSTableBytes:             uint64(in.sstable_bytes),
		Levels:                   levels,
		Activity:                 storageActivity(in.activity),
	}, nil
}

// OperationStats counts direct operation results and timing.
type OperationStats struct {
	Calls          uint64
	NotFound       uint64
	Errors         uint64
	ValueBytes     uint64
	LatencyNS      uint64
	LatencyBuckets [LatencyBucketCount]uint64
}

func operationStats(in C.FastDBOperationStats) OperationStats {
	var buckets [LatencyBucketCount]uint64
	for i := range buckets {
		buckets[i] = uint64(in.latency_buckets[i])
	}
	return OperationStats{
		Calls:          uint64(in.calls),
		NotFound:       uint64(in.not_found),
		Errors:         uint64(in.errors),
		ValueBytes:     uint64(in.value_bytes),
		LatencyNS:      uint64(in.latency_ns),
		LatencyBuckets: buckets,
	}
}

// WALSyncStats counts native WAL sync attempts and measured latency.
type WALSyncStats struct {
	Calls      uint64
	Errors     uint64
	TimedCalls uint64
	LatencyNS  uint64
}

func walSyncStats(in C.FastDBWalSyncStats) WALSyncStats {
	return WALSyncStats{
		Calls:      uint64(in.calls),
		Errors:     uint64(in.errors),
		TimedCalls: uint64(in.timed_calls),
		LatencyNS:  uint64(in.latency_ns),
	}
}

// BloomStats counts native Bloom lookup outcomes and corruption observations.
type BloomStats struct {
	Checks                       uint64
	Positives                    uint64
	Negatives                    uint64
	FalsePositives               uint64
	CorruptPartitionObservations uint64
	CorruptPartitionsAtOpen      uint
}

func bloomStats(in C.FastDBBloomStats) BloomStats {
	return BloomStats{
		Checks:                       uint64(in.checks),
		Positives:                    uint64(in.positives),
		Negatives:                    uint64(in.negatives),
		FalsePositives:               uint64(in.false_positives),
		CorruptPartitionObservations: uint64(in.corrupt_partition_observations),
		CorruptPartitionsAtOpen:      uint(in.corrupt_partitions_at_open),
	}
}

// RequestStats reports per-handle operations and persistent read/write diagnostics.
type RequestStats struct {
	OperationsEnabled bool
	Get               OperationStats
	Put               OperationStats
	Delete            OperationStats
	WALSync           WALSyncStats
	Bloom             BloomStats
	TableProbes       uint64
}

// RequestStats reports per-handle operations and persistent read/write diagnostics.
func (db *DB) RequestStats() (RequestStats, error) {
	h, err := db.pin()
	if err != nil {
		return RequestStats{}, err
	}
	defer h.mu.RUnlock()
	var in C.FastDBRequestStats
	if err := statusError(C.fastdb_request_stats(h.db, &in)); err != nil {
		return RequestStats{}, err
	}
	return RequestStats{
		OperationsEnabled: bool(in.operations_enabled),
		Get:               operationStats(in.get),
		Put:               operationStats(in.put),
		Delete:            operationStats(in.delete_key),
		WALSync:           walSyncStats(in.wal_sync),
		Bloom:             bloomStats(in.bloom),
		TableProbes:       uint64(in.table_probes),
	}, nil
}
