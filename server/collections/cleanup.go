package collections

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

// CleanupResult reports progress on one retirement. Completing an empty
// retirement counts as work and deletes zero collection records.
type CleanupResult struct {
	Worked  bool
	Deleted uint
}

func (c *Catalog) checkCleanupLimit(limit uint) error {
	if limit == 0 {
		return fastdb.InvalidArgument
	}
	if limit > c.limits.MaxScanRecords || c.limits.MaxBatchOperations < 3 ||
		limit > c.limits.MaxBatchOperations-2 {
		return fastdb.LimitExceeded
	}
	return nil
}

// Cleanup performs one bounded step for the oldest retired incarnation.
func (c *Catalog) Cleanup(limit uint) (CleanupResult, error) {
	if err := c.checkCleanupLimit(limit); err != nil {
		return CleanupResult{}, err
	}
	marker, err := c.oldestRetirement()
	if errors.Is(err, io.EOF) {
		return CleanupResult{}, nil
	}
	if err != nil {
		return CleanupResult{}, err
	}
	logical, err := namespace.System().DecodeKey(marker.Key)
	prefix := logicalKey(retiredTag, nil)
	if err != nil || !bytes.HasPrefix(logical, prefix) || len(marker.Value) != 0 || marker.Revision == 0 {
		return CleanupResult{}, fastdb.Corruption
	}
	id, err := decodeID(logical[len(prefix):])
	if err != nil {
		return CleanupResult{}, err
	}
	for _, kind := range []namespace.CollectionKind{namespace.Documents, namespace.Schemas, namespace.Indexes} {
		keys, err := c.retiredKeys(kind, id, limit)
		if err != nil {
			return CleanupResult{}, err
		}
		if len(keys) != 0 {
			for {
				result, err := c.removePage(marker, keys)
				if !errors.Is(err, fastdb.LimitExceeded) || len(keys) == 1 {
					return result, err
				}
				keys = keys[:len(keys)/2]
			}
		}
	}
	err = c.commit(func(batch *fastdb.Batch) error {
		if err := batch.Expect(marker.Key, marker.Revision); err != nil {
			return err
		}
		return batch.Delete(marker.Key)
	})
	return CleanupResult{Worked: err == nil}, err
}

func (c *Catalog) oldestRetirement() (fastdb.Record, error) {
	prefix, err := namespace.System().EncodePrefix(logicalKey(retiredTag, nil), c.limits.MaxKeyBytes)
	if err != nil {
		return fastdb.Record{}, err
	}
	it, err := c.db.ScanPrefix(prefix, 1)
	if err != nil {
		return fastdb.Record{}, err
	}
	defer it.Close()
	return it.Next()
}

func (c *Catalog) retiredKeys(kind namespace.CollectionKind, id namespace.CollectionID, limit uint) ([][]byte, error) {
	space, err := namespace.Collection(kind, id)
	if err != nil {
		return nil, err
	}
	prefix, err := space.EncodePrefix(nil, c.limits.MaxKeyBytes)
	if err != nil {
		return nil, err
	}
	var it *fastdb.Iterator
	for {
		it, err = c.db.ScanStoredKeysPrefix(prefix, limit)
		if !errors.Is(err, fastdb.LimitExceeded) || limit == 1 {
			break
		}
		limit /= 2
	}
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var keys [][]byte
	for {
		row, err := it.Next()
		if errors.Is(err, io.EOF) {
			return keys, nil
		}
		if err != nil {
			return nil, err
		}
		if len(row.Key) <= len(prefix) || !bytes.HasPrefix(row.Key, prefix) {
			return nil, fastdb.Corruption
		}
		keys = append(keys, row.Key)
	}
}

func (c *Catalog) removePage(marker fastdb.Record, keys [][]byte) (CleanupResult, error) {
	var deleted uint
	err := c.commit(func(batch *fastdb.Batch) error {
		if err := batch.Expect(marker.Key, marker.Revision); err != nil {
			return err
		}
		// Advance the marker revision to exclude a concurrent cleanup batch.
		if err := batch.Put(marker.Key, nil); err != nil {
			return err
		}
		for _, key := range keys {
			if err := batch.Delete(key); err != nil {
				if deleted != 0 && errors.Is(err, fastdb.LimitExceeded) {
					break
				}
				return err
			}
			deleted++
		}
		return nil
	})
	if err != nil {
		return CleanupResult{}, err
	}
	return CleanupResult{Worked: true, Deleted: deleted}, nil
}

// RunCleanup runs one cleanup step per interval until cancellation or failure.
// The caller retains the database lease for the duration of the worker.
func (c *Catalog) RunCleanup(ctx context.Context, interval time.Duration, limit uint) error {
	if ctx == nil || interval <= 0 {
		return fastdb.InvalidArgument
	}
	if err := c.checkCleanupLimit(limit); err != nil {
		return err
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			_, err := c.Cleanup(limit)
			if err != nil && !errors.Is(err, fastdb.Busy) && !errors.Is(err, fastdb.Conflict) {
				return err
			}
		}
	}
}
