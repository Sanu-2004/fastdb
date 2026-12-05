package documents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"slices"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

type indexChange uint8

const (
	indexCreate indexChange = iota
	indexRebuild
	indexDrop
)

// CreateIndex builds and publishes a bounded index in one native commit.
func (s *Store) CreateIndex(ctx context.Context, collection string, spec IndexSpec) (Index, error) {
	return s.CreateIndexForCollection(ctx, collection, namespace.CollectionID{}, spec)
}

// CreateIndexForCollection guards a queued build against collection replacement.
// A zero ID uses the current registration for synchronous clients.
func (s *Store) CreateIndexForCollection(ctx context.Context, collection string, id namespace.CollectionID, spec IndexSpec) (Index, error) {
	return s.changeIndex(ctx, collection, spec.Name, spec, 0, indexCreate, id)
}

// RebuildIndex replaces the specified incarnation with a fresh index.
func (s *Store) RebuildIndex(ctx context.Context, collection, name string, expectedID uint64) (Index, error) {
	if name == "" {
		return Index{}, fastdb.InvalidArgument
	}
	return s.changeIndex(ctx, collection, name, IndexSpec{}, expectedID, indexRebuild, namespace.CollectionID{})
}

// DropIndex removes the specified incarnation and its live entries.
func (s *Store) DropIndex(ctx context.Context, collection, name string, expectedID uint64) error {
	if name == "" {
		return fastdb.InvalidArgument
	}
	_, err := s.changeIndex(ctx, collection, name, IndexSpec{}, expectedID, indexDrop, namespace.CollectionID{})
	return err
}

// RebuildIndexByID selects the index in the same snapshot used for the rebuild.
func (s *Store) RebuildIndexByID(ctx context.Context, collection string, expectedID uint64) (Index, error) {
	return s.changeIndex(ctx, collection, "", IndexSpec{}, expectedID, indexRebuild, namespace.CollectionID{})
}

// DropIndexByID selects the index in the same snapshot used for the removal.
func (s *Store) DropIndexByID(ctx context.Context, collection string, expectedID uint64) error {
	_, err := s.changeIndex(ctx, collection, "", IndexSpec{}, expectedID, indexDrop, namespace.CollectionID{})
	return err
}

func (s *Store) changeIndex(ctx context.Context, collection, name string, spec IndexSpec, expected uint64, change indexChange, collectionID namespace.CollectionID) (Index, error) {
	if ctx == nil || (name != "" && !indexName.MatchString(name)) || (change != indexCreate && expected == 0) {
		return Index{}, fastdb.InvalidArgument
	}
	if change == indexCreate {
		if err := ValidateIndexSpec(spec); err != nil {
			return Index{}, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, maxQueryDuration)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Index{}, err
	}
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return Index{}, err
	}
	if collectionID != (namespace.CollectionID{}) && entry.ID != collectionID {
		return Index{}, fastdb.Conflict
	}
	space, err := indexSpace(entry)
	if err != nil {
		return Index{}, err
	}
	view, err := s.db.Snapshot()
	if err != nil {
		return Index{}, err
	}
	defer view.Close()
	revision, err := view.Revision()
	if err != nil {
		return Index{}, err
	}
	catalog, err := s.readIndexCatalog(space, view.Get)
	if err != nil {
		return Index{}, err
	}
	old, next, err := catalog.change(name, spec, expected, revision, change)
	if err != nil {
		return Index{}, err
	}
	encoded, err := json.Marshal(catalog)
	if err != nil {
		return Index{}, err
	}
	if len(encoded) > maxIndexCatalogBytes {
		return Index{}, fastdb.LimitExceeded
	}
	key, err := s.indexCatalogKey(space)
	if err != nil {
		return Index{}, err
	}
	batch, err := s.db.NewBatch()
	if err != nil {
		return Index{}, err
	}
	defer batch.Close()
	if err := s.catalog.StageMetadataChange(batch, entry); err != nil {
		return Index{}, err
	}
	if err := batch.ExpectDatabaseRevision(revision); err != nil {
		return Index{}, err
	}
	if old.ID != 0 {
		if err := s.stageIndexRemoval(ctx, view, space, batch, old); err != nil {
			return Index{}, err
		}
	}
	if next.ID != 0 {
		resolved, err := resolveIndex(next)
		if err != nil {
			return Index{}, err
		}
		// Refuse an empty index whose shortest possible tuple and ID
		// cannot fit in the configured native key space.
		minimum := make([]byte, len(resolved.fields))
		if _, err := space.EncodeKey(resolved.entrySuffix(minimum, "a"), s.keyBytes); err != nil {
			return Index{}, err
		}
		if err := s.stageIndexBuild(ctx, view, entry, space, batch, resolved); err != nil {
			return Index{}, err
		}
	}
	if err := batch.Put(key, encoded); err != nil {
		return Index{}, err
	}
	view.Close()
	if err := ctx.Err(); err != nil {
		return Index{}, err
	}
	if err := batch.Commit(); err != nil {
		return Index{}, err
	}
	return next, nil
}

func (catalog *indexCatalog) change(name string, spec IndexSpec, expected, revision uint64, change indexChange) (Index, Index, error) {
	pos := slices.IndexFunc(catalog.Indexes, func(index Index) bool {
		if name == "" {
			return index.ID == expected
		}
		return index.Name == name
	})
	var old Index
	if change == indexCreate {
		if pos >= 0 {
			return Index{}, Index{}, fastdb.Conflict
		}
		if len(catalog.Indexes) >= maxIndexes {
			return Index{}, Index{}, fastdb.LimitExceeded
		}
	} else {
		if pos < 0 || catalog.Indexes[pos].ID != expected {
			return Index{}, Index{}, fastdb.Conflict
		}
		old = catalog.Indexes[pos]
		spec = old.IndexSpec
		catalog.Indexes = slices.Delete(catalog.Indexes, pos, pos+1)
	}
	if change == indexDrop {
		return old, Index{}, nil
	}
	// The batch guards the snapshot revision and consumes revisions on
	// publication. A new collection cannot reuse any published index ID.
	catalog.HighWater = max(catalog.HighWater, revision)
	if catalog.HighWater == math.MaxUint64 {
		return Index{}, Index{}, fastdb.LimitExceeded
	}
	catalog.HighWater++
	next := Index{IndexSpec: spec, ID: catalog.HighWater}
	catalog.Indexes = append(catalog.Indexes, next)
	return old, next, nil
}

func (s *Store) stageIndexRemoval(ctx context.Context, view *fastdb.Snapshot, space namespace.Space, batch *fastdb.Batch, old Index) error {
	kinds := []byte{indexEntryKind}
	if old.Unique {
		kinds = append(kinds, indexUniqueKind)
	}
	for _, kind := range kinds {
		err := s.walkIndexScope(ctx, view, space, indexPrefix(kind, old.ID), func(row fastdb.Record) error {
			return batch.Delete(row.Key)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) stageIndexBuild(ctx context.Context, view *fastdb.Snapshot, entry collections.Entry, space namespace.Space, batch *fastdb.Batch, index resolvedIndex) error {
	docSpace, err := namespace.Collection(namespace.Documents, entry.ID)
	if err != nil {
		return err
	}
	owners := make(map[string]struct{})
	return s.walkIndexScope(ctx, view, docSpace, nil, func(row fastdb.Record) error {
		id, object, err := s.scanDocumentObject(docSpace, row)
		if err != nil {
			return err
		}
		tuple, err := index.tuple(object)
		if err != nil {
			return err
		}
		key, err := space.EncodeKey(index.entrySuffix(tuple, string(id)), s.keyBytes)
		if err != nil {
			return err
		}
		if index.Unique {
			unique, err := space.EncodeKey(append(indexPrefix(indexUniqueKind, index.ID), tuple...), s.keyBytes)
			if err != nil {
				return err
			}
			if _, exists := owners[string(unique)]; exists {
				return fastdb.Conflict
			}
			if err := batch.Put(unique, id); err != nil {
				return err
			}
			owners[string(unique)] = struct{}{}
		}
		return batch.Put(key, id)
	})
}

func (s *Store) walkIndexScope(ctx context.Context, view *fastdb.Snapshot, scope namespace.Space, prefix []byte, visit func(fastdb.Record) error) error {
	var after []byte
	var examined, size int
	limit := min(64, s.scanRecords)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, usedLimit, err := s.scanScopedPage(view, scope, prefix, after, limit)
		if err != nil {
			return err
		}
		limit = usedLimit
		after, err = readIndexBuildPage(ctx, page, scope, &examined, &size, visit)
		page.Close()
		if err != nil || after == nil {
			return err
		}
	}
}

func readIndexBuildPage(ctx context.Context, page *fastdb.Iterator, scope namespace.Space, examined, size *int, visit func(fastdb.Record) error) ([]byte, error) {
	var last []byte
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row, err := page.Next()
		if errors.Is(err, io.EOF) {
			return nextDocumentPage(page, last)
		}
		if err != nil {
			return nil, err
		}
		if *examined == maxQueryScanned || len(row.Value) > maxQueryScanBytes-*size {
			return nil, fastdb.LimitExceeded
		}
		*examined += 1
		*size += len(row.Value)
		last, err = scope.DecodeKey(row.Key)
		if err != nil || row.Revision == 0 {
			return nil, fastdb.Corruption
		}
		if err := visit(row); err != nil {
			return nil, err
		}
	}
}
