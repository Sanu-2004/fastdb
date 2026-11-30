package fastdb

import (
	"testing"
)

func TestResolveAndOpenConfig(t *testing.T) {
	profile := ProfileLowMemory
	path := t.TempDir()
	cfg, err := ResolveOptions(Options{Mode: LSM, Path: path, Profile: &profile})
	requireOK(t, err)
	if cfg.Mode != LSM || cfg.Limits.MaxOpenIterators != 4 || cfg.Storage.MaxOpenFiles != 24 {
		t.Fatalf("unexpected low memory profile: %+v", cfg)
	}
	cfg.Limits.MaxKeyBytes = 5
	cfg.Limits.MaxScanRecords = 2
	cfg.Limits.MaxOpenIterators = 1
	cfg.Storage.Durability = DurabilityInterval
	cfg.WALIntervalMS = 42
	cfg.PartitionedSSTables = true
	cfg.CompactionStrategy = CompactionSizeTiered
	cfg.BlockCacheBytes = 1 << 20
	cfg.ArenaChunkBytes = 4096
	cfg.FlushThresholdBytes = 64 << 10
	cfg.OperationMetrics = true
	db := openForTest(t, Options{Mode: LSM, Path: path, Config: &cfg, MaxBatchOperations: 3})
	want := cfg
	want.Limits.MaxBatchOperations = 3
	got, err := db.Config()
	requireOK(t, err)
	if got != want {
		t.Fatalf("actual config = %+v, want %+v", got, want)
	}
	cfg.Limits.MaxKeyBytes = 200
	requireStatus(t, db.Put([]byte("beyond"), nil), LimitExceeded)
	requireOK(t, db.Put([]byte("ok"), nil))
	iter, err := db.ScanRange(Range{}, 1)
	requireOK(t, err)
	defer iter.Close()
	_, err = db.ScanRange(Range{}, 1)
	requireStatus(t, err, LimitExceeded)
	_, err = db.ScanRange(Range{}, 3)
	requireStatus(t, err, LimitExceeded)
	batch := newBatchForTest(t, db)
	requireStatus(t, batch.Put([]byte("beyond"), nil), LimitExceeded)
}

func TestConfigRejectsInapplicableSettings(t *testing.T) {
	memory, err := ResolveOptions(Options{})
	requireOK(t, err)
	memory.Storage.MaxOpenFiles = 5
	_, err = ResolveOptions(Options{Config: &memory})
	requireStatus(t, err, InvalidArgument)
	memory.Storage.MaxOpenFiles = 0
	memory.EvictionPolicy = EvictionFIFO
	memory.MaxLiveBytes = 1024
	db := openForTest(t, Options{Config: &memory})
	got, err := db.Config()
	requireOK(t, err)
	if got != memory {
		t.Fatalf("eviction config = %+v, want %+v", got, memory)
	}
	profile := ProfileBalanced
	_, err = ResolveOptions(Options{Profile: &profile})
	requireStatus(t, err, InvalidArgument)
	_, err = ResolveOptions(Options{Config: &memory, Profile: &profile})
	requireStatus(t, err, InvalidArgument)
}

func TestNativeStats(t *testing.T) {
	if Version() == "" {
		t.Fatal("native version is empty")
	}
	profile := ProfileReadOptimized
	options := Options{Mode: LSM, Path: t.TempDir(), Profile: &profile}
	cfg, err := ResolveOptions(options)
	requireOK(t, err)
	cfg.OperationMetrics = true
	options.Config, options.Profile = &cfg, nil
	db := openForTest(t, options)
	key := []byte("key")
	requireOK(t, db.Put(key, []byte("value")))
	requireOK(t, db.Flush())
	expectRecord(t, db, key, []byte("value"), 1)
	expectRecord(t, db, key, []byte("value"), 1)
	expectMissing(t, db, []byte("missing"))

	stats, err := db.Stats()
	requireOK(t, err)
	if stats.Revision != 1 || stats.MemoryBytes == 0 || stats.OpenIterators != 0 {
		t.Fatalf("unexpected DB stats: %+v", stats)
	}
	storage, err := db.StorageStats()
	requireOK(t, err)
	if storage.SSTableFiles != 1 || len(storage.Levels) == 0 || storage.Levels[0].Files != 1 ||
		storage.Activity.FlushFilesPublished != 1 || storage.Activity.WALFrameBytesAppended == 0 {
		t.Fatalf("unexpected storage stats: %+v", storage)
	}
	request, err := db.RequestStats()
	requireOK(t, err)
	if !request.OperationsEnabled || request.Get.Calls != 3 || request.Get.NotFound != 1 ||
		request.Get.ValueBytes != 10 || request.Put.Calls != 1 || request.WALSync.Calls == 0 {
		t.Fatalf("unexpected request stats: %+v", request)
	}
	cache, err := db.BlockCacheStats()
	requireOK(t, err)
	if cache.MaxBytes != cfg.BlockCacheBytes || cache.Hits == 0 || cache.Misses == 0 {
		t.Fatalf("unexpected block cache stats: %+v", cache)
	}
	requireOK(t, db.Close())
	_, err = db.Stats()
	requireStatus(t, err, Closed)
}
