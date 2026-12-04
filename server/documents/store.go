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
	ID                string
	Revision          uint64
	JSON              json.RawMessage
	Warnings          []Violation
	WarningsTruncated bool
}

// Store uses the caller's open native database.
type Store struct {
	db          *fastdb.DB
	catalog     *collections.Catalog
	keyBytes    uint
	docBytes    uint
	scanRecords uint
	cursorKey   [32]byte
}

// Open binds the document API to an open native database.
func Open(db *fastdb.DB) (*Store, error) {
	var cursorKey [32]byte
	if _, err := rand.Read(cursorKey[:]); err != nil {
		return nil, err
	}
	return OpenWithCursorKey(db, cursorKey)
}

// OpenWithCursorKey lets a service share an incarnation-scoped secret across
// short-lived stores. The caller must keep the random signing key private.
func OpenWithCursorKey(db *fastdb.DB, cursorKey [32]byte) (*Store, error) {
	if cursorKey == ([32]byte{}) {
		return nil, fastdb.InvalidArgument
	}
	catalog, err := collections.Open(db)
	if err != nil {
		return nil, err
	}
	config, err := db.Config()
	if err != nil {
		return nil, err
	}
	return &Store{db: db, catalog: catalog, keyBytes: config.Limits.MaxKeyBytes,
		docBytes:    min(maxDocumentBytes, config.Limits.MaxValueBytes),
		scanRecords: config.Limits.MaxScanRecords, cursorKey: cursorKey}, nil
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
	if err := setDocumentID(object, id); err != nil {
		return Document{}, err
	}
	return s.writeDocument(collection, id, expectedRevision, object)
}

func setDocumentID(object map[string]any, id string) error {
	if value, exists := object["_id"]; exists {
		supplied, ok := value.(string)
		if !ok || supplied != id {
			return fastdb.InvalidArgument
		}
	}
	object["_id"] = id
	return nil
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
	_, err = s.commitDocument(entry, key, expectedRevision, nil, nil)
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
	encoded, err := s.encodeDocument(object)
	if err != nil {
		return Document{}, err
	}
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return Document{}, err
	}
	key, err := s.documentKey(entry, id)
	if err != nil {
		return Document{}, err
	}
	return s.writeDocumentAt(entry, key, id, expectedRevision, encoded, object)
}

func (s *Store) encodeDocument(object map[string]any) ([]byte, error) {
	encoded, err := json.Marshal(object)
	if err != nil {
		return nil, err
	}
	if uint(len(encoded)) > s.docBytes {
		return nil, fastdb.LimitExceeded
	}
	return encoded, nil
}

func (s *Store) writeDocumentAt(entry collections.Entry, key []byte, id string, expectedRevision uint64, encoded []byte, object map[string]any) (Document, error) {
	return s.writeDocumentWithReceipt(entry, key, id, expectedRevision, encoded, object, nil)
}

func (s *Store) writeDocumentWithReceipt(entry collections.Entry, key []byte, id string, expectedRevision uint64,
	encoded []byte, object map[string]any, receipt *updateReceipt) (Document, error) {
	policy, err := s.loadPolicy(entry)
	if err != nil {
		return Document{}, err
	}
	compiled, err := compileStoredPolicy(policy.SchemaSpec)
	if err != nil {
		return Document{}, err
	}
	validation, err := validateDocumentWrite(policy.Mode, compiled, object)
	if err != nil {
		return Document{}, err
	}
	if receipt != nil {
		receipt.image.JSON = encoded
		receipt.image.Warnings = validation.Issues
		receipt.image.Truncated = validation.Truncated
	}
	revision, err := s.commitDocuments(entry, []documentWrite{{key: key, revision: expectedRevision, value: encoded}}, &policy, receipt)
	if err != nil {
		return Document{}, err
	}
	return Document{ID: id, Revision: revision, JSON: encoded,
		Warnings: validation.Issues, WarningsTruncated: validation.Truncated}, nil
}

// A nil document value stages deletion. An encoded JSON object is non-nil.
func (s *Store) commitDocument(entry collections.Entry, key []byte, expectedRevision uint64, value []byte, policy *schemaPolicy) (uint64, error) {
	return s.commitDocuments(entry, []documentWrite{{key: key, revision: expectedRevision, value: value}}, policy, nil)
}

type documentWrite struct {
	key      []byte
	revision uint64
	value    []byte
}

func (s *Store) commitDocuments(entry collections.Entry, writes []documentWrite, policy *schemaPolicy, receipt *updateReceipt) (uint64, error) {
	batch, err := s.db.NewBatch()
	if err != nil {
		return 0, err
	}
	defer batch.Close()
	if err := s.catalog.Guard(batch, entry); err != nil {
		return 0, err
	}
	if policy != nil {
		if err := batch.Expect(policy.key, policy.revision); err != nil {
			return 0, err
		}
	}
	if err := s.stageIndexUpdates(batch, entry, writes); err != nil {
		return 0, err
	}
	if receipt != nil {
		if err := receipt.stage(batch); err != nil {
			return 0, err
		}
	}
	// Keep the final mutation revisions consecutive for document callers.
	for _, write := range writes {
		if err := batch.Expect(write.key, write.revision); err != nil {
			return 0, err
		}
		if write.value == nil {
			err = batch.Delete(write.key)
		} else {
			err = batch.Put(write.key, write.value)
		}
		if err != nil {
			return 0, err
		}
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
	doc, _, err := s.readDocumentObject(entry, key, id)
	return doc, err
}

func (s *Store) readDocumentObject(entry collections.Entry, key []byte, id string) (Document, map[string]any, error) {
	value, revision, err := s.db.Get(key)
	if err != nil {
		return Document{}, nil, err
	}
	object, err := s.storedObject(value, id)
	if err != nil {
		return Document{}, nil, err
	}
	if revision == 0 {
		return Document{}, nil, fastdb.Corruption
	}
	if err := s.checkCollection(entry); err != nil {
		return Document{}, nil, err
	}
	return Document{ID: id, Revision: revision, JSON: value}, object, nil
}

func (s *Store) storedObject(value []byte, id string) (map[string]any, error) {
	if uint(len(value)) > s.docBytes {
		return nil, fastdb.LimitExceeded
	}
	object, err := decodeObject(value)
	if err != nil {
		return nil, fastdb.Corruption
	}
	storedID, _ := object["_id"].(string)
	_, hasRevision := object["_rev"]
	if storedID != id || hasRevision {
		return nil, fastdb.Corruption
	}
	return object, nil
}

func (s *Store) checkCollection(entry collections.Entry) error {
	current, err := s.catalog.Get(entry.Name)
	if errors.Is(err, fastdb.NotFound) || (err == nil && current != entry) {
		return fastdb.Conflict
	}
	return err
}
