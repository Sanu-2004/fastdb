//go:build linux

package httpapi

import (
	"strconv"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

var databaseProfiles = map[string]fastdb.Profile{
	"cache": fastdb.ProfileCache, "balanced": fastdb.ProfileBalanced,
	"read_optimized": fastdb.ProfileReadOptimized, "write_optimized": fastdb.ProfileWriteOptimized,
	"durable": fastdb.ProfileDurable, "low_memory": fastdb.ProfileLowMemory,
}

var walDurabilities = map[string]fastdb.Durability{
	"sync": fastdb.DurabilitySync, "async": fastdb.DurabilityAsync,
	"interval": fastdb.DurabilityInterval, "group_commit": fastdb.DurabilityGroupCommit,
}

var compactionStrategies = map[string]fastdb.CompactionStrategy{
	"leveled": fastdb.CompactionLeveled, "size_tiered": fastdb.CompactionSizeTiered,
}

type databaseSettings struct {
	MemoryBytes        *string `json:"max_memory_bytes,omitempty"`
	KeyBytes           *string `json:"max_key_bytes,omitempty"`
	ValueBytes         *string `json:"max_value_bytes,omitempty"`
	BatchOperations    *string `json:"max_batch_operations,omitempty"`
	Durability         *string `json:"durability,omitempty"`
	CacheBytes         *string `json:"block_cache_bytes,omitempty"`
	AutoCompaction     *bool   `json:"automatic_compaction,omitempty"`
	CompactionStrategy *string `json:"compaction_strategy,omitempty"`
}

func (input createDatabaseRequest) options(mode fastdb.Mode) (fastdb.Options, error) {
	options := fastdb.Options{Mode: mode}
	if input.Profile != nil {
		profile, exists := databaseProfiles[*input.Profile]
		if !exists {
			return fastdb.Options{}, fastdb.InvalidArgument
		}
		options.Profile = &profile
	}
	if input.Settings == nil {
		return options, nil
	}
	if mode != fastdb.Memory {
		options.Path = "." // Used only for validation. The registry owns the actual path.
	}
	config, err := fastdb.ResolveOptions(options)
	if err != nil {
		return fastdb.Options{}, err
	}
	if err := input.Settings.apply(&config, options.Path); err != nil {
		return fastdb.Options{}, err
	}
	return fastdb.Options{Mode: mode, Config: &config}, nil
}

func (settings databaseSettings) apply(config *fastdb.Config, path string) error {
	if (config.Mode == fastdb.Memory && settings.Durability != nil) ||
		(config.Mode != fastdb.LSM && (settings.CacheBytes != nil || settings.AutoCompaction != nil || settings.CompactionStrategy != nil)) {
		return fastdb.InvalidArgument
	}
	for _, limit := range []struct {
		input  *string
		target *uint
	}{
		{settings.MemoryBytes, &config.Limits.MaxMemoryBytes},
		{settings.KeyBytes, &config.Limits.MaxKeyBytes},
		{settings.ValueBytes, &config.Limits.MaxValueBytes},
		{settings.BatchOperations, &config.Limits.MaxBatchOperations},
		{settings.CacheBytes, &config.BlockCacheBytes},
	} {
		if limit.input != nil {
			value, err := parseDecimal(*limit.input)
			if err != nil || uint64(uint(value)) != value {
				return fastdb.InvalidArgument
			}
			*limit.target = uint(value)
		}
	}
	if settings.Durability != nil {
		policy, exists := walDurabilities[*settings.Durability]
		if !exists {
			return fastdb.InvalidArgument
		}
		if policy != config.Storage.Durability {
			config.Storage.Durability = policy
			config.WALIntervalMS = 0
			config.GroupCommit = fastdb.GroupCommitOptions{}
			if policy == fastdb.DurabilityGroupCommit {
				profile := fastdb.ProfileWriteOptimized
				defaults, err := fastdb.ResolveOptions(fastdb.Options{Mode: config.Mode, Profile: &profile, Path: path})
				if err != nil {
					return err
				}
				config.GroupCommit = defaults.GroupCommit
			}
		}
	}
	if settings.AutoCompaction != nil {
		config.Compaction.Enabled = *settings.AutoCompaction
	}
	if settings.CompactionStrategy != nil {
		strategy, exists := compactionStrategies[*settings.CompactionStrategy]
		if !exists {
			return fastdb.InvalidArgument
		}
		config.CompactionStrategy = strategy
	}
	return nil
}

func configuredDatabase(config fastdb.Config) databaseSettings {
	decimalOption := func(value uint) *string {
		text := strconv.FormatUint(uint64(value), 10)
		return &text
	}
	settings := databaseSettings{
		MemoryBytes: decimalOption(config.Limits.MaxMemoryBytes), KeyBytes: decimalOption(config.Limits.MaxKeyBytes),
		ValueBytes: decimalOption(config.Limits.MaxValueBytes), BatchOperations: decimalOption(config.Limits.MaxBatchOperations),
	}
	if config.Mode != fastdb.Memory {
		for name, policy := range walDurabilities {
			if policy == config.Storage.Durability {
				settings.Durability = &name
				break
			}
		}
	}
	if config.Mode == fastdb.LSM {
		settings.CacheBytes = decimalOption(config.BlockCacheBytes)
		settings.AutoCompaction = &config.Compaction.Enabled
		for name, strategy := range compactionStrategies {
			if strategy == config.CompactionStrategy {
				settings.CompactionStrategy = &name
				break
			}
		}
	}
	return settings
}
