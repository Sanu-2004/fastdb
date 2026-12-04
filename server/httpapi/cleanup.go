//go:build linux

package httpapi

import (
	"context"
	"errors"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
)

const retiredCleanupInterval = time.Second
const retiredCleanupRecords = 64

func (s *Server) cleanupRetired(ctx context.Context) {
	ticker := time.NewTicker(retiredCleanupInterval)
	defer ticker.Stop()
	// Report a persistent failure once until that database recovers.
	failed := map[string]bool{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			entries, err := s.registry.List()
			if err != nil {
				// Readiness already reports an unusable registry.
				continue
			}
			nextFailures := make(map[string]bool)
			for _, entry := range entries {
				if ctx.Err() != nil {
					return
				}
				err := s.cleanupDatabase(entry.Name)
				if err == nil || errors.Is(err, fastdb.Closed) || errors.Is(err, fastdb.NotFound) ||
					errors.Is(err, fastdb.Unsupported) || errors.Is(err, fastdb.Conflict) || errors.Is(err, fastdb.Busy) {
					continue
				}
				if !failed[entry.ID] {
					s.logger.Warn("collection retirement cleanup failed", "database_id", entry.ID, "error_code", resolveAPIError(err).code)
				}
				nextFailures[entry.ID] = true
			}
			failed = nextFailures
		}
	}
}

func (s *Server) cleanupDatabase(name string) error {
	lease, err := s.registry.Acquire(name)
	if err != nil {
		return err
	}
	defer lease.Release()
	return lease.WithDB(func(db *fastdb.DB) error {
		catalog, err := collections.Open(db)
		if err != nil {
			return err
		}
		config, err := db.Config()
		if err != nil {
			return err
		}
		if config.Limits.MaxBatchOperations <= 2 {
			return fastdb.Unsupported
		}
		limit := min(retiredCleanupRecords, config.Limits.MaxScanRecords, config.Limits.MaxBatchOperations-2)
		_, err = catalog.Cleanup(limit)
		return err
	})
}
