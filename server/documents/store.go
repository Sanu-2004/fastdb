// Package documents stores validated JSON objects in FastDB collections.
package documents

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"unicode/utf8"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

const (
	maxDocumentBytes = 1 << 20
	maxIDBytes       = 256
)

// Document contains a stored object and its native revision. The caller
// owns JSON.
type Document struct {
	ID       string
	Revision uint64
	JSON     json.RawMessage
}

// Store uses the caller's open native database.
type Store struct {
	db       *fastdb.DB
	catalog  *collections.Catalog
	keyBytes uint
	docBytes uint
}

// Open binds the document API to an open native database.
func Open(db *fastdb.DB) (*Store, error) {
	catalog, err := collections.Open(db)
	if err != nil {
		return nil, err
	}
	config, err := db.Config()
	if err != nil {
		return nil, err
	}
	return &Store{db: db, catalog: catalog, keyBytes: config.Limits.MaxKeyBytes,
		docBytes: min(maxDocumentBytes, config.Limits.MaxValueBytes)}, nil
}

func validID(id string) bool {
	return len(id) != 0 && len(id) <= maxIDBytes && utf8.ValidString(id)
}

func (s *Store) documentKey(entry collections.Entry, id string) ([]byte, error) {
	if !validID(id) {
		return nil, fastdb.InvalidArgument
	}
	space, err := namespace.Collection(namespace.Documents, entry.ID)
	if err != nil {
		return nil, err
	}
	return space.EncodeKey([]byte(id), s.keyBytes)
}

// Insert stores a validated object if the ID is absent. An omitted _id
// receives a generated ID. The native batch guards the collection revision.
func (s *Store) Insert(collection string, input []byte) (Document, error) {
	object, err := s.parseInput(input)
	if err != nil {
		return Document{}, err
	}
	var id string
	if value, exists := object["_id"]; exists {
		id, _ = value.(string)
		if !validID(id) {
			return Document{}, fastdb.InvalidArgument
		}
	} else {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return Document{}, err
		}
		id = hex.EncodeToString(random[:])
		object["_id"] = id
	}
	return s.writeDocument(collection, id, fastdb.ExpectAbsent, object)
}

// Replace writes a full replacement if the expected revision is still live.
// An omitted _id keeps the same ID. A supplied _id must equal id.
func (s *Store) Replace(collection, id string, expectedRevision uint64, input []byte) (Document, error) {
	if expectedRevision == fastdb.ExpectAbsent || !validID(id) {
		return Document{}, fastdb.InvalidArgument
	}
	object, err := s.parseInput(input)
	if err != nil {
		return Document{}, err
	}
	if value, exists := object["_id"]; exists {
		supplied, ok := value.(string)
		if !ok || supplied != id {
			return Document{}, fastdb.InvalidArgument
		}
	}
	object["_id"] = id
	return s.writeDocument(collection, id, expectedRevision, object)
}

// Delete removes a document only if its current revision matches.
func (s *Store) Delete(collection, id string, expectedRevision uint64) error {
	if expectedRevision == fastdb.ExpectAbsent || !validID(id) {
		return fastdb.InvalidArgument
	}
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return err
	}
	key, err := s.documentKey(entry, id)
	if err != nil {
		return err
	}
	_, err = s.commitDocument(entry, key, expectedRevision, nil)
	return err
}

func (s *Store) parseInput(input []byte) (map[string]any, error) {
	if uint(len(input)) > s.docBytes {
		return nil, fastdb.LimitExceeded
	}
	object, err := decodeObject(input)
	if err != nil {
		return nil, err
	}
	if _, exists := object["_rev"]; exists {
		return nil, fastdb.InvalidArgument
	}
	return object, nil
}

func (s *Store) writeDocument(collection, id string, expectedRevision uint64, object map[string]any) (Document, error) {
	encoded, err := json.Marshal(object)
	if err != nil {
		return Document{}, err
	}
	if uint(len(encoded)) > s.docBytes {
		return Document{}, fastdb.LimitExceeded
	}
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return Document{}, err
	}
	key, err := s.documentKey(entry, id)
	if err != nil {
		return Document{}, err
	}
	revision, err := s.commitDocument(entry, key, expectedRevision, encoded)
	if err != nil {
		return Document{}, err
	}
	return Document{ID: id, Revision: revision, JSON: encoded}, nil
}

// A nil document value stages deletion. An encoded JSON object is non-nil.
func (s *Store) commitDocument(entry collections.Entry, key []byte, expectedRevision uint64, value []byte) (uint64, error) {
	batch, err := s.db.NewBatch()
	if err != nil {
		return 0, err
	}
	defer batch.Close()
	if err := s.catalog.Guard(batch, entry); err != nil {
		return 0, err
	}
	if err := batch.Expect(key, expectedRevision); err != nil {
		return 0, err
	}
	if value == nil {
		err = batch.Delete(key)
	} else {
		err = batch.Put(key, value)
	}
	if err != nil {
		return 0, err
	}
	return batch.CommitWithRevision()
}

// Get reads a document by ID in the named collection.
func (s *Store) Get(collection, id string) (Document, error) {
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return Document{}, err
	}
	key, err := s.documentKey(entry, id)
	if err != nil {
		return Document{}, err
	}
	return s.readDocument(entry, key, id)
}

func (s *Store) readDocument(entry collections.Entry, key []byte, id string) (Document, error) {
	value, revision, err := s.db.Get(key)
	if err != nil {
		return Document{}, err
	}
	if uint(len(value)) > s.docBytes {
		return Document{}, fastdb.LimitExceeded
	}
	object, err := decodeObject(value)
	if err != nil {
		return Document{}, fastdb.Corruption
	}
	storedID, _ := object["_id"].(string)
	_, hasRevision := object["_rev"]
	if storedID != id || hasRevision || revision == 0 {
		return Document{}, fastdb.Corruption
	}
	current, err := s.catalog.Get(entry.Name)
	if errors.Is(err, fastdb.NotFound) || (err == nil && current != entry) {
		return Document{}, fastdb.Conflict
	}
	if err != nil {
		return Document{}, err
	}
	return Document{ID: id, Revision: revision, JSON: value}, nil
}
