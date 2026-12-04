package documents

import (
	"encoding/json"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
)

const maxDocumentBatchOperations = 128

// DocumentMutationKind selects a supported batch operation.
type DocumentMutationKind string

const (
	MutationInsert  DocumentMutationKind = "insert"
	MutationReplace DocumentMutationKind = "replace"
	MutationUpdate  DocumentMutationKind = "update"
	MutationDelete  DocumentMutationKind = "delete"
)

// DocumentMutation targets one explicit ID. Inserts require absence;
// every other kind requires a nonzero expected revision. An update uses
// the same JSON request as Store.Update.
type DocumentMutation struct {
	Kind             DocumentMutationKind
	ID               string
	ExpectedRevision uint64
	JSON             json.RawMessage
}

// WriteBatch atomically applies distinct document mutations in one collection.
// Successful results follow the given order, with nil JSON for deletions.
func (s *Store) WriteBatch(collection string, mutations []DocumentMutation) ([]Document, error) {
	if err := checkDocumentMutations(mutations); err != nil {
		return nil, err
	}
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return nil, err
	}
	var policy *schemaPolicy
	var compiled *Schema
	var storageBytes int
	results := make([]Document, len(mutations))
	writes := make([]documentWrite, len(mutations))
	for i, mutation := range mutations {
		key, err := s.documentKey(entry, mutation.ID)
		if err != nil {
			return nil, err
		}
		results[i].ID = mutation.ID
		writes[i] = documentWrite{key: key, revision: mutation.ExpectedRevision}
		if mutation.Kind == MutationDelete {
			continue
		}
		if policy == nil {
			loaded, err := s.loadPolicy(entry)
			if err != nil {
				return nil, err
			}
			policy = &loaded
			compiled, err = compileStoredPolicy(policy.SchemaSpec)
			if err != nil {
				return nil, err
			}
		}
		object, err := s.batchDocumentObject(entry, key, mutation)
		if err != nil {
			return nil, err
		}
		encoded, err := s.encodeDocument(object)
		if err != nil {
			return nil, err
		}
		if len(encoded) > maxDocumentBytes-storageBytes {
			return nil, fastdb.LimitExceeded
		}
		storageBytes += len(encoded)
		validation, err := validateDocumentWrite(policy.Mode, compiled, object)
		if err != nil {
			return nil, err
		}
		writes[i].value = encoded
		results[i].JSON = encoded
		results[i].Warnings = validation.Issues
		results[i].WarningsTruncated = validation.Truncated
	}
	lastRevision, err := s.commitDocuments(entry, writes, policy, nil)
	if err != nil {
		return nil, err
	}
	// The engine assigns one consecutive revision per mutation in staging
	// order. The collection, schema and document checks consume no revision.
	firstRevision := lastRevision - uint64(len(results)-1)
	for i := range results {
		results[i].Revision = firstRevision + uint64(i)
	}
	return results, nil
}

func (s *Store) batchDocumentObject(entry collections.Entry, key []byte, mutation DocumentMutation) (map[string]any, error) {
	if mutation.Kind == MutationUpdate {
		edits, conditions, err := s.decodeUpdate(mutation.JSON)
		if err != nil {
			return nil, err
		}
		object, _, err := s.prepareTypedUpdate(entry, key, mutation.ID, mutation.ExpectedRevision, edits, conditions)
		return object, err
	}
	object, err := s.parseInput(mutation.JSON)
	if err != nil {
		return nil, err
	}
	if err := setDocumentID(object, mutation.ID); err != nil {
		return nil, err
	}
	return object, nil
}

func checkDocumentMutations(mutations []DocumentMutation) error {
	if len(mutations) == 0 {
		return fastdb.InvalidArgument
	}
	if len(mutations) > maxDocumentBatchOperations {
		return fastdb.LimitExceeded
	}
	seen := make(map[string]struct{}, len(mutations))
	var inputBytes int
	for _, mutation := range mutations {
		if _, duplicate := seen[mutation.ID]; duplicate || !validID(mutation.ID) {
			return fastdb.InvalidArgument
		}
		seen[mutation.ID] = struct{}{}
		if len(mutation.JSON) > maxDocumentBytes-inputBytes {
			return fastdb.LimitExceeded
		}
		inputBytes += len(mutation.JSON)
		switch mutation.Kind {
		case MutationInsert:
			if mutation.ExpectedRevision != fastdb.ExpectAbsent {
				return fastdb.InvalidArgument
			}
		case MutationReplace, MutationUpdate:
			if mutation.ExpectedRevision == fastdb.ExpectAbsent {
				return fastdb.InvalidArgument
			}
		case MutationDelete:
			if mutation.ExpectedRevision == fastdb.ExpectAbsent || len(mutation.JSON) != 0 {
				return fastdb.InvalidArgument
			}
		default:
			return fastdb.InvalidArgument
		}
	}
	return nil
}
