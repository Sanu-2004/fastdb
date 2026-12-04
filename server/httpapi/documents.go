//go:build linux

package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/documents"
	"github.com/Sanu-2004/fastdb/server/registry"
)

const maxViolationPathBytes = 512

type documentViolation struct {
	InstancePath string `json:"instance_path"`
	KeywordPath  string `json:"keyword_path"`
}

type documentResponse struct {
	Document          json.RawMessage     `json:"document"`
	Revision          string              `json:"revision"`
	Warnings          []documentViolation `json:"warnings,omitempty"`
	WarningsTruncated bool                `json:"warnings_truncated,omitempty"`
}

func documentViolations(issues []documents.Violation, truncated bool) ([]documentViolation, bool) {
	result := make([]documentViolation, 0, len(issues))
	for _, issue := range issues {
		if len(issue.InstancePath) > maxViolationPathBytes || len(issue.KeywordPath) > maxViolationPathBytes {
			truncated = true
			continue
		}
		result = append(result, documentViolation{InstancePath: issue.InstancePath, KeywordPath: issue.KeywordPath})
	}
	return result, truncated
}

func writeDocumentError(w http.ResponseWriter, r *http.Request, err error) {
	var violation *documents.SchemaViolationError
	if !errors.As(err, &violation) {
		writeAPIError(w, r, err)
		return
	}
	issues, truncated := documentViolations(violation.Validation.Issues, violation.Validation.Truncated)
	type schemaError struct {
		responseError
		Violations []documentViolation `json:"violations"`
		Truncated  bool                `json:"truncated,omitempty"`
	}
	writeJSON(w, r, http.StatusUnprocessableEntity, struct {
		Error schemaError `json:"error"`
	}{Error: schemaError{
		responseError: responseError{Code: "schema_violation", Message: "document violates its collection schema"},
		Violations:    issues,
		Truncated:     truncated,
	}})
}

func writeDocument(w http.ResponseWriter, r *http.Request, status int, incarnation string, doc documents.Document) {
	warnings, truncated := documentViolations(doc.Warnings, doc.WarningsTruncated)
	revision := decimal(doc.Revision)
	w.Header().Set("ETag", strconv.Quote(incarnation+"."+revision))
	writeJSON(w, r, status, documentResponse{
		Document: doc.JSON, Revision: revision, Warnings: warnings, WarningsTruncated: truncated,
	})
}

func (s *Server) withDocuments(r *http.Request, work func(*documents.Store, string) error) error {
	return s.withDatabaseIncarnation(r, func(db *fastdb.DB, incarnation string) error {
		store, err := documents.Open(db)
		if err != nil {
			return err
		}
		return work(store, incarnation)
	})
}

func (s *Server) insertDocument(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use POST")
		return
	}
	if hasQuery(r) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	input, err := s.readJSONBody(w, r)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	var doc documents.Document
	var incarnation string
	collection := r.PathValue("collection")
	if err := s.withDocuments(r, func(store *documents.Store, identity string) error {
		incarnation = identity
		created, err := store.Insert(collection, input)
		doc = created
		return err
	}); err != nil {
		writeDocumentError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/databases/"+r.PathValue("db")+"/collections/"+collection+
		"/documents/"+binaryEncoding.EncodeToString([]byte(doc.ID)))
	writeDocument(w, r, http.StatusCreated, incarnation, doc)
}

func (s *Server) document(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete:
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET, HEAD, PUT or DELETE")
		return
	}
	encodedID := r.PathValue("id")
	id, err := decodeBinary(encodedID, false)
	if err != nil || !strings.HasSuffix(r.URL.EscapedPath(), "/"+encodedID) ||
		hasQuery(r) || (r.Method != http.MethodPut && hasBody(r)) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	if r.Method == http.MethodPut || r.Method == http.MethodDelete {
		s.editDocument(w, r, string(id))
		return
	}
	var doc documents.Document
	var incarnation string
	if err := s.withDocuments(r, func(store *documents.Store, identity string) error {
		incarnation = identity
		current, err := store.Get(r.PathValue("collection"), string(id))
		doc = current
		return err
	}); err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeDocument(w, r, http.StatusOK, incarnation, doc)
}

type documentMatch struct {
	incarnation string
	revision    uint64
}

func parseDocumentMatch(r *http.Request) (documentMatch, error) {
	values := r.Header.Values("If-Match")
	if len(values) == 0 {
		return documentMatch{}, &apiError{http.StatusPreconditionRequired, "precondition_required", "supply the document ETag in If-Match"}
	}
	if len(values) != 1 {
		return documentMatch{}, fastdb.InvalidArgument
	}
	tag := strings.Trim(values[0], " \t")
	if len(tag) < 2 || tag[0] != '"' || tag[len(tag)-1] != '"' {
		return documentMatch{}, fastdb.InvalidArgument
	}
	incarnation, encoded, ok := strings.Cut(tag[1:len(tag)-1], ".")
	if !ok || !registry.ValidID(incarnation) {
		return documentMatch{}, fastdb.InvalidArgument
	}
	revision, err := parseDecimal(encoded)
	if err != nil || revision == fastdb.ExpectAbsent {
		return documentMatch{}, fastdb.InvalidArgument
	}
	return documentMatch{incarnation: incarnation, revision: revision}, nil
}

func staleDocument() error {
	return &apiError{http.StatusPreconditionFailed, "precondition_failed", "the document ETag no longer matches"}
}

func checkDocumentRevision(store *documents.Store, collection, id string, expected uint64) error {
	doc, err := store.Get(collection, id)
	if errors.Is(err, fastdb.NotFound) || (err == nil && doc.Revision != expected) {
		return staleDocument()
	}
	return err
}

func (s *Server) editDocument(w http.ResponseWriter, r *http.Request, id string) {
	match, err := parseDocumentMatch(r)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	var input []byte
	if r.Method == http.MethodPut {
		input, err = s.readJSONBody(w, r)
		if err != nil {
			writeAPIError(w, r, err)
			return
		}
	}
	collection := r.PathValue("collection")
	var doc documents.Document
	err = s.withDocuments(r, func(store *documents.Store, incarnation string) error {
		if incarnation != match.incarnation {
			return staleDocument()
		}
		if err := checkDocumentRevision(store, collection, id, match.revision); err != nil {
			return err
		}
		if err := r.Context().Err(); err != nil {
			return err
		}
		var editErr error
		if r.Method == http.MethodPut {
			doc, editErr = store.Replace(collection, id, match.revision, input)
		} else {
			editErr = store.Delete(collection, id, match.revision)
		}
		// The native batch checks the revision again at commit. A conflict
		// can also come from a unique index or changed collection metadata.
		if errors.Is(editErr, fastdb.Conflict) || errors.Is(editErr, fastdb.NotFound) {
			if err := checkDocumentRevision(store, collection, id, match.revision); err != nil {
				return err
			}
		}
		return editErr
	})
	if err != nil {
		writeDocumentError(w, r, err)
		return
	}
	if r.Method == http.MethodDelete {
		writeNoContent(w)
		return
	}
	writeDocument(w, r, http.StatusOK, match.incarnation, doc)
}
