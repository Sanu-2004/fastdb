package fastdb

/*
#include <fastdb/fastdb.h>
#include <stdlib.h>
*/
import "C"

import (
	"strings"
	"unsafe"
)

// Profile selects a native configuration preset.
type Profile uint32

const (
	ProfileCache          Profile = C.FASTDB_PROFILE_CACHE
	ProfileBalanced       Profile = C.FASTDB_PROFILE_BALANCED
	ProfileReadOptimized  Profile = C.FASTDB_PROFILE_READ_OPTIMIZED
	ProfileWriteOptimized Profile = C.FASTDB_PROFILE_WRITE_OPTIMIZED
	ProfileDurable        Profile = C.FASTDB_PROFILE_DURABLE
	ProfileLowMemory      Profile = C.FASTDB_PROFILE_LOW_MEMORY
)

// Durability selects the persistent WAL acknowledgement policy.
type Durability uint32

const (
	DurabilitySync        Durability = C.FASTDB_DURABILITY_SYNC
	DurabilityAsync       Durability = C.FASTDB_DURABILITY_ASYNC
	DurabilityInterval    Durability = C.FASTDB_DURABILITY_INTERVAL
	DurabilityGroupCommit Durability = C.FASTDB_DURABILITY_GROUP_COMMIT
)

// CompactionStrategy selects the native LSM compaction policy.
type CompactionStrategy uint32

const (
	CompactionLeveled    CompactionStrategy = C.FASTDB_COMPACTION_LEVELED
	CompactionSizeTiered CompactionStrategy = C.FASTDB_COMPACTION_SIZE_TIERED
)

// Compression selects the codec for new persistent tables.
type Compression uint32

const (
	CompressionNone Compression = C.FASTDB_COMPRESSION_NONE
	CompressionLZ4  Compression = C.FASTDB_COMPRESSION_LZ4
	CompressionZstd Compression = C.FASTDB_COMPRESSION_ZSTD
)

// EvictionPolicy selects the memory-only eviction policy.
type EvictionPolicy uint32

const (
	EvictionNone EvictionPolicy = C.FASTDB_EVICTION_NONE
	EvictionFIFO EvictionPolicy = C.FASTDB_EVICTION_FIFO
	EvictionLRU  EvictionPolicy = C.FASTDB_EVICTION_LRU
	EvictionLFU  EvictionPolicy = C.FASTDB_EVICTION_LFU
)

// Options selects the mode, path and configuration at open.
// Persistent modes require an existing Path. Memory requires an empty Path.
// Set either Profile or Config to replace mode defaults.
type Options struct {
	Mode    Mode
	Path    string
	Profile *Profile
	Config  *Config

	// Nonzero batch limits override defaults, profiles or explicit config.
	MaxBatchOperations uint
	MaxBatchBytes      uint
}

// Limits bounds keys, values, memory, batches and scan pages.
type Limits struct {
	MaxKeyBytes        uint
	MaxValueBytes      uint
	MaxMemoryBytes     uint
	MaxBatchOperations uint
	MaxBatchBytes      uint
	MaxScanRecords     uint
	MaxScanBytes       uint
	MaxOpenIterators   uint
}

// PersistentOptions configures the WAL and table/catalog resource limits.
type PersistentOptions struct {
	Durability            Durability
	MaxWALSegmentBytes    uint64
	MaxWALFrameBytes      uint
	TargetBlockBytes      uint
	MaxIndexBytes         uint
	MaxFilterBytes        uint
	MaxCatalogFiles       uint
	MaxCatalogBytes       uint
	BloomBitsPerKey       uint32
	CheckpointWALSegments uint
	MinFreeBytes          uint64
	MaxOpenFiles          uint
}

// GroupCommitOptions bounds the group commit queue and collection delay.
type GroupCommitOptions struct {
	MaxPendingRequests uint
	MaxPendingBytes    uint
	CollectionDelayMS  uint32
}

// CompactionOptions configures LSM compaction scheduling and workspace.
type CompactionOptions struct {
	Enabled           bool
	MaxLevels         uint32
	Level0FileTrigger uint
	Level1Bytes       uint64
	LevelMultiplier   uint32
	MaxMergeInputs    uint
	MaxWorkingBytes   uint
	TargetFileBytes   uint64
}

// Config is a by-value native configuration snapshot. Inactive fields are zero.
type Config struct {
	Mode                Mode
	Limits              Limits
	Storage             PersistentOptions
	GroupCommit         GroupCommitOptions
	Compaction          CompactionOptions
	CompactionStrategy  CompactionStrategy
	Compression         Compression
	EvictionPolicy      EvictionPolicy
	MaxLiveBytes        uint
	FlushThresholdBytes uint
	ArenaChunkBytes     uint
	BlockCacheBytes     uint
	WALIntervalMS       uint32
	PartitionedSSTables bool
	OperationMetrics    bool
}

// ResolveOptions validates options and returns normalized settings without opening a database.
func ResolveOptions(options Options) (Config, error) {
	native, config, err := nativeOpenOptions(options)
	if err != nil {
		return Config{}, err
	}
	C.fastdb_options_destroy(native)
	return configFromNative(config), nil
}

// Config returns the effective configuration of an open database.
func (db *DB) Config() (Config, error) {
	h, err := db.pin()
	if err != nil {
		return Config{}, err
	}
	defer h.mu.RUnlock()
	var config C.FastDBConfig
	if err := statusError(C.fastdb_config(h.db, &config)); err != nil {
		return Config{}, err
	}
	return configFromNative(config), nil
}

func nativeOpenOptions(options Options) (*C.FastDBOptions, C.FastDBConfig, error) {
	var path *C.char
	switch options.Mode {
	case Memory:
		if options.Path != "" {
			return nil, C.FastDBConfig{}, InvalidArgument
		}
	case MemoryPersistent, LSM:
		if options.Path == "" || strings.IndexByte(options.Path, 0) >= 0 {
			return nil, C.FastDBConfig{}, InvalidArgument
		}
		path = C.CString(options.Path)
		defer C.free(unsafe.Pointer(path))
	default:
		return nil, C.FastDBConfig{}, InvalidArgument
	}
	if options.Config != nil && (options.Profile != nil || options.Config.Mode != options.Mode) {
		return nil, C.FastDBConfig{}, InvalidArgument
	}

	var native *C.FastDBOptions
	if err := statusError(C.fastdb_options_create(&native)); err != nil {
		return nil, C.FastDBConfig{}, err
	}
	var config C.FastDBConfig
	if err := configureNative(native, path, options, &config); err != nil {
		C.fastdb_options_destroy(native)
		return nil, C.FastDBConfig{}, err
	}
	return native, config, nil
}

func configureNative(native *C.FastDBOptions, path *C.char, options Options, config *C.FastDBConfig) error {
	if options.Config != nil {
		*config = options.Config.native()
	} else {
		mode := C.FastDBMode(options.Mode)
		var status C.FastDBStatus
		if options.Profile == nil {
			status = C.fastdb_options_set_storage(native, mode, path, nil)
		} else {
			status = C.fastdb_options_set_profile(native, C.FastDBStorageProfile(*options.Profile), mode, path)
		}
		if err := statusError(status); err != nil {
			return err
		}
		if err := statusError(C.fastdb_options_config(native, config)); err != nil {
			return err
		}
	}

	if options.MaxBatchOperations != 0 {
		config.limits.max_batch_operations = C.size_t(options.MaxBatchOperations)
	}
	if options.MaxBatchBytes != 0 {
		config.limits.max_batch_bytes = C.size_t(options.MaxBatchBytes)
	}
	if options.Config != nil || options.MaxBatchOperations != 0 || options.MaxBatchBytes != 0 {
		if err := statusError(C.fastdb_options_set_config(native, path, config)); err != nil {
			return err
		}
		return statusError(C.fastdb_options_config(native, config))
	}
	return nil
}

func limitsFromNative(in C.FastDBLimits) Limits {
	return Limits{
		MaxKeyBytes:        uint(in.max_key_bytes),
		MaxValueBytes:      uint(in.max_value_bytes),
		MaxMemoryBytes:     uint(in.max_memory_bytes),
		MaxBatchOperations: uint(in.max_batch_operations),
		MaxBatchBytes:      uint(in.max_batch_bytes),
		MaxScanRecords:     uint(in.max_scan_records),
		MaxScanBytes:       uint(in.max_scan_bytes),
		MaxOpenIterators:   uint(in.max_open_iterators),
	}
}

func (in Limits) native() C.FastDBLimits {
	return C.FastDBLimits{
		max_key_bytes:        C.size_t(in.MaxKeyBytes),
		max_value_bytes:      C.size_t(in.MaxValueBytes),
		max_memory_bytes:     C.size_t(in.MaxMemoryBytes),
		max_batch_operations: C.size_t(in.MaxBatchOperations),
		max_batch_bytes:      C.size_t(in.MaxBatchBytes),
		max_scan_records:     C.size_t(in.MaxScanRecords),
		max_scan_bytes:       C.size_t(in.MaxScanBytes),
		max_open_iterators:   C.size_t(in.MaxOpenIterators),
	}
}

func persistentOptionsFromNative(in C.FastDBPersistentOptions) PersistentOptions {
	return PersistentOptions{
		Durability:            Durability(in.durability),
		MaxWALSegmentBytes:    uint64(in.max_wal_segment_bytes),
		MaxWALFrameBytes:      uint(in.max_wal_frame_bytes),
		TargetBlockBytes:      uint(in.target_block_bytes),
		MaxIndexBytes:         uint(in.max_index_bytes),
		MaxFilterBytes:        uint(in.max_filter_bytes),
		MaxCatalogFiles:       uint(in.max_catalog_files),
		MaxCatalogBytes:       uint(in.max_catalog_bytes),
		BloomBitsPerKey:       uint32(in.bloom_bits_per_key),
		CheckpointWALSegments: uint(in.checkpoint_wal_segments),
		MinFreeBytes:          uint64(in.min_free_bytes),
		MaxOpenFiles:          uint(in.max_open_files),
	}
}

func (in PersistentOptions) native() C.FastDBPersistentOptions {
	return C.FastDBPersistentOptions{
		durability:              C.FastDBDurability(in.Durability),
		max_wal_segment_bytes:   C.uint64_t(in.MaxWALSegmentBytes),
		max_wal_frame_bytes:     C.size_t(in.MaxWALFrameBytes),
		target_block_bytes:      C.size_t(in.TargetBlockBytes),
		max_index_bytes:         C.size_t(in.MaxIndexBytes),
		max_filter_bytes:        C.size_t(in.MaxFilterBytes),
		max_catalog_files:       C.size_t(in.MaxCatalogFiles),
		max_catalog_bytes:       C.size_t(in.MaxCatalogBytes),
		bloom_bits_per_key:      C.uint(in.BloomBitsPerKey),
		checkpoint_wal_segments: C.size_t(in.CheckpointWALSegments),
		min_free_bytes:          C.uint64_t(in.MinFreeBytes),
		max_open_files:          C.size_t(in.MaxOpenFiles),
	}
}

func groupCommitOptionsFromNative(in C.FastDBGroupCommitOptions) GroupCommitOptions {
	return GroupCommitOptions{
		MaxPendingRequests: uint(in.max_pending_requests),
		MaxPendingBytes:    uint(in.max_pending_bytes),
		CollectionDelayMS:  uint32(in.collection_delay_ms),
	}
}

func (in GroupCommitOptions) native() C.FastDBGroupCommitOptions {
	return C.FastDBGroupCommitOptions{
		max_pending_requests: C.size_t(in.MaxPendingRequests),
		max_pending_bytes:    C.size_t(in.MaxPendingBytes),
		collection_delay_ms:  C.uint32_t(in.CollectionDelayMS),
	}
}

func compactionOptionsFromNative(in C.FastDBCompactionOptions) CompactionOptions {
	return CompactionOptions{
		Enabled:           bool(in.enabled),
		MaxLevels:         uint32(in.max_levels),
		Level0FileTrigger: uint(in.level0_file_trigger),
		Level1Bytes:       uint64(in.level1_bytes),
		LevelMultiplier:   uint32(in.level_multiplier),
		MaxMergeInputs:    uint(in.max_merge_inputs),
		MaxWorkingBytes:   uint(in.max_working_bytes),
		TargetFileBytes:   uint64(in.target_file_bytes),
	}
}

func (in CompactionOptions) native() C.FastDBCompactionOptions {
	return C.FastDBCompactionOptions{
		enabled:             C.bool(in.Enabled),
		max_levels:          C.uint32_t(in.MaxLevels),
		level0_file_trigger: C.size_t(in.Level0FileTrigger),
		level1_bytes:        C.uint64_t(in.Level1Bytes),
		level_multiplier:    C.uint32_t(in.LevelMultiplier),
		max_merge_inputs:    C.size_t(in.MaxMergeInputs),
		max_working_bytes:   C.size_t(in.MaxWorkingBytes),
		target_file_bytes:   C.uint64_t(in.TargetFileBytes),
	}
}

func configFromNative(in C.FastDBConfig) Config {
	return Config{
		Mode:                Mode(in.mode),
		Limits:              limitsFromNative(in.limits),
		Storage:             persistentOptionsFromNative(in.storage),
		GroupCommit:         groupCommitOptionsFromNative(in.group_commit),
		Compaction:          compactionOptionsFromNative(in.compaction),
		CompactionStrategy:  CompactionStrategy(in.compaction_strategy),
		Compression:         Compression(in.compression),
		EvictionPolicy:      EvictionPolicy(in.eviction_policy),
		MaxLiveBytes:        uint(in.max_live_bytes),
		FlushThresholdBytes: uint(in.flush_threshold_bytes),
		ArenaChunkBytes:     uint(in.arena_chunk_bytes),
		BlockCacheBytes:     uint(in.block_cache_bytes),
		WALIntervalMS:       uint32(in.wal_interval_ms),
		PartitionedSSTables: bool(in.partitioned_sstables),
		OperationMetrics:    bool(in.operation_metrics),
	}
}

func (in Config) native() C.FastDBConfig {
	return C.FastDBConfig{
		mode:                  C.FastDBMode(in.Mode),
		limits:                in.Limits.native(),
		storage:               in.Storage.native(),
		group_commit:          in.GroupCommit.native(),
		compaction:            in.Compaction.native(),
		compaction_strategy:   C.FastDBCompactionStrategy(in.CompactionStrategy),
		compression:           C.FastDBCompression(in.Compression),
		eviction_policy:       C.FastDBEvictionPolicy(in.EvictionPolicy),
		max_live_bytes:        C.size_t(in.MaxLiveBytes),
		flush_threshold_bytes: C.size_t(in.FlushThresholdBytes),
		arena_chunk_bytes:     C.size_t(in.ArenaChunkBytes),
		block_cache_bytes:     C.size_t(in.BlockCacheBytes),
		wal_interval_ms:       C.uint32_t(in.WALIntervalMS),
		partitioned_sstables:  C.bool(in.PartitionedSSTables),
		operation_metrics:     C.bool(in.OperationMetrics),
	}
}
