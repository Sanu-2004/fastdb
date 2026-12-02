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
	if uint(len(input)) > s.docBytes {
		return Document{}, fastdb.LimitExceeded
	}
	object, err := decodeObject(input)
	if err != nil {
		return Document{}, err
	}
	if _, exists := object["_rev"]; exists {
		return Document{}, fastdb.InvalidArgument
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
	batch, err := s.db.NewBatch()
	if err != nil {
		return Document{}, err
	}
	defer batch.Close()
	if err := s.catalog.Guard(batch, entry); err != nil {
		return Document{}, err
	}
	if err := batch.Expect(key, fastdb.ExpectAbsent); err != nil {
		return Document{}, err
	}
	if err := batch.Put(key, encoded); err != nil {
		return Document{}, err
	}
	if err := batch.Commit(); err != nil {
		return Document{}, err
	}
	doc, err := s.readDocument(entry, key, id)
	if errors.Is(err, fastdb.NotFound) {
		return Document{}, fastdb.Conflict
	}
	return doc, err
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
