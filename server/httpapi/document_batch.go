//go:build linux

package httpapi

import (
	"encoding/json"
	"net/http"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/documents"
)

const maxDocumentBatchOps = 128

type batchDocumentInput struct {
	Op      documents.DocumentMutationKind `json:"op"`
	ID      string                         `json:"id"`
	IfMatch *string                        `json:"if_match"`
	Body    json.RawMessage                `json:"body"`
}

type documentBatchResult struct {
	documentResponse
	ID   string `json:"id"`
	ETag string `json:"etag,omitempty"`
}

func (input batchDocumentInput) mutation(incarnation string) (documents.DocumentMutation, error) {
	mutation := documents.DocumentMutation{Kind: input.Op, ID: input.ID, JSON: input.Body}
	switch input.Op {
	case documents.MutationInsert:
		if input.IfMatch != nil || len(input.Body) == 0 {
			return mutation, fastdb.InvalidArgument
		}
		return mutation, nil
	case documents.MutationReplace, documents.MutationUpdate, documents.MutationDelete:
		if input.IfMatch == nil || (input.Op == documents.MutationDelete) != (len(input.Body) == 0) {
			return mutation, fastdb.InvalidArgument
		}
	default:
		return mutation, fastdb.InvalidArgument
	}
	match, err := decodeDocumentMatch(*input.IfMatch)
	if err != nil {
		return mutation, err
	}
	if match.incarnation != incarnation {
		return mutation, fastdb.Conflict
	}
	mutation.ExpectedRevision = match.revision
	return mutation, nil
}

func (s *Server) documentBatch(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	var input struct {
		Operations []batchDocumentInput `json:"operations"`
	}
	if err := s.decodeAction(w, r, &input); err != nil {
		writeAPIError(w, r, err)
		return
	}
	if len(input.Operations) > maxDocumentBatchOps {
		writeAPIError(w, r, fastdb.LimitExceeded)
		return
	}
	var results []documentBatchResult
	err := s.withDocuments(r, func(store *documents.Store, incarnation string) error {
		mutations := make([]documents.DocumentMutation, 0, len(input.Operations))
		for _, operation := range input.Operations {
			mutation, err := operation.mutation(incarnation)
			if err != nil {
				return err
			}
			mutations = append(mutations, mutation)
		}
		docs, err := store.WriteBatch(r.PathValue("collection"), mutations)
		if err != nil {
			return err
		}
		results = make([]documentBatchResult, 0, len(docs))
		for _, doc := range docs {
			result := documentBatchResult{documentResponse: documentResult(doc), ID: doc.ID}
			if doc.JSON != nil {
				result.ETag = documentETag(incarnation, doc.Revision)
			}
			results = append(results, result)
		}
		return nil
	})
	if err != nil {
		writeDocumentError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		Results []documentBatchResult `json:"results"`
	}{Results: results})
}
