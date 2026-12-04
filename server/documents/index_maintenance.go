package documents

import (
	"bytes"
	"errors"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

type uniqueTransition struct {
	index  resolvedIndex
	tuple  []byte
	remove string
	add    string
}

func (s *Store) stageIndexUpdates(batch *fastdb.Batch, entry collections.Entry, writes []documentWrite) error {
	scope, err := indexSpace(entry)
	if err != nil {
		return err
	}
	catalog, err := s.readIndexCatalog(scope, s.db.Get)
	if err != nil || len(catalog.Indexes) == 0 {
		return err
	}
	indexes := make([]resolvedIndex, 0, len(catalog.Indexes))
	for _, definition := range catalog.Indexes {
		index, err := resolveIndex(definition)
		if err != nil {
			return fastdb.Corruption
		}
		indexes = append(indexes, index)
	}
	docSpace, err := namespace.Collection(namespace.Documents, entry.ID)
	if err != nil {
		return err
	}
	unique := make(map[string]uniqueTransition)
	for _, write := range writes {
		id, before, after, err := s.indexDocumentImages(docSpace, write)
		if err != nil {
			return err
		}
		for _, index := range indexes {
			if err := s.stageIndexUpdate(batch, scope, index, id, before, after, unique); err != nil {
				return err
			}
		}
	}
	for key, change := range unique {
		if err := s.stageUniqueTransition(batch, docSpace, []byte(key), change); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) indexDocumentImages(space namespace.Space, write documentWrite) (string, map[string]any, map[string]any, error) {
	rawID, err := space.DecodeKey(write.key)
	if err != nil || !validID(string(rawID)) {
		return "", nil, nil, fastdb.Corruption
	}
	id := string(rawID)
	var before, after map[string]any
	if write.revision != fastdb.ExpectAbsent {
		value, revision, err := s.db.Get(write.key)
		if errors.Is(err, fastdb.NotFound) || (err == nil && revision != write.revision) {
			return "", nil, nil, fastdb.Conflict
		}
		if err != nil {
			return "", nil, nil, err
		}
		before, err = s.storedObject(value, id)
		if err != nil {
			return "", nil, nil, err
		}
	}
	if write.value != nil {
		after, err = s.storedObject(write.value, id)
		if err != nil {
			return "", nil, nil, err
		}
	}
	return id, before, after, nil
}

func (s *Store) stageIndexUpdate(batch *fastdb.Batch, scope namespace.Space, index resolvedIndex, id string, before, after map[string]any, unique map[string]uniqueTransition) error {
	var oldTuple, newTuple []byte
	var err error
	if before != nil {
		oldTuple, err = index.tuple(before)
		if err != nil {
			return err
		}
	}
	if after != nil {
		newTuple, err = index.tuple(after)
		if err != nil {
			return err
		}
	}
	if bytes.Equal(oldTuple, newTuple) {
		return nil
	}
	if before != nil {
		key, err := scope.EncodeKey(index.entrySuffix(oldTuple, id), s.keyBytes)
		if err != nil {
			return err
		}
		if err := batch.Delete(key); err != nil {
			return err
		}
		if index.Unique {
			if err := s.recordUniqueTransition(scope, index, oldTuple, id, false, unique); err != nil {
				return err
			}
		}
	}
	if after != nil {
		key, err := scope.EncodeKey(index.entrySuffix(newTuple, id), s.keyBytes)
		if err != nil {
			return err
		}
		if err := batch.Put(key, []byte(id)); err != nil {
			return err
		}
		if index.Unique {
			return s.recordUniqueTransition(scope, index, newTuple, id, true, unique)
		}
	}
	return nil
}

func (s *Store) recordUniqueTransition(scope namespace.Space, index resolvedIndex, tuple []byte, id string, add bool, unique map[string]uniqueTransition) error {
	key, err := scope.EncodeKey(append(indexPrefix(indexUniqueKind, index.ID), tuple...), s.keyBytes)
	if err != nil {
		return err
	}
	change := unique[string(key)]
	change.index, change.tuple = index, tuple
	if add {
		if change.add != "" && change.add != id {
			return fastdb.Conflict
		}
		change.add = id
	} else {
		if change.remove != "" && change.remove != id {
			return fastdb.Corruption
		}
		change.remove = id
	}
	unique[string(key)] = change
	return nil
}

func (s *Store) stageUniqueTransition(batch *fastdb.Batch, docSpace namespace.Space, key []byte, change uniqueTransition) error {
	owner, revision, err := s.db.Get(key)
	if err != nil && !errors.Is(err, fastdb.NotFound) {
		return err
	}
	if err == nil && (!validID(string(owner)) || revision == 0) {
		return fastdb.Corruption
	}
	if change.remove != "" && string(owner) != change.remove {
		// A concurrent document mutation may already have moved this claim.
		return fastdb.Conflict
	}
	if err == nil && string(owner) != change.remove && string(owner) != change.add {
		if err := s.guardStaleUniqueOwner(batch, docSpace, string(owner), change); err != nil {
			return err
		}
	}
	if err := batch.Expect(key, revision); err != nil {
		return err
	}
	if change.add == "" {
		return batch.Delete(key)
	}
	return batch.Put(key, []byte(change.add))
}

func (s *Store) guardStaleUniqueOwner(batch *fastdb.Batch, docSpace namespace.Space, id string, change uniqueTransition) error {
	key, err := docSpace.EncodeKey([]byte(id), s.keyBytes)
	if err != nil {
		return err
	}
	value, revision, err := s.db.Get(key)
	if errors.Is(err, fastdb.NotFound) {
		return batch.Expect(key, fastdb.ExpectAbsent)
	}
	if err != nil {
		return err
	}
	object, err := s.storedObject(value, id)
	if err != nil {
		return err
	}
	tuple, err := change.index.tuple(object)
	if err != nil {
		return err
	}
	if bytes.Equal(tuple, change.tuple) {
		return fastdb.Conflict
	}
	return batch.Expect(key, revision)
}
