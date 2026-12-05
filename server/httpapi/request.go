//go:build linux

package httpapi

import (
	"bytes"
	json "encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/registry"
)

const databaseIncarnationHeader = "FastDB-Database-Incarnation"

// withDatabase holds the native handle until the synchronous callback
// returns. Callers must copy results and close native resources inside it.
func (s *Server) withDatabase(r *http.Request, work func(*fastdb.DB) error) error {
	if work == nil {
		return s.withDatabaseIncarnation(r, nil)
	}
	return s.withDatabaseIncarnation(r, func(db *fastdb.DB, _ string) error {
		return work(db)
	})
}

func (s *Server) withDatabaseIncarnation(r *http.Request, work func(*fastdb.DB, string) error) error {
	ctx := r.Context()
	if err := ctx.Err(); err != nil {
		return err
	}
	name := r.PathValue("db")
	if !registry.ValidName(name) || work == nil {
		return fastdb.InvalidArgument
	}
	expected := r.Header.Values(databaseIncarnationHeader)
	if len(expected) > 1 || (len(expected) == 1 && !registry.ValidID(expected[0])) {
		return fastdb.InvalidArgument
	}
	id, err := databaseTargetID(r)
	if err != nil {
		return err
	}
	var lease *registry.Lease
	if id == "" {
		lease, err = s.registry.Acquire(name)
	} else {
		lease, err = s.registry.AcquireByID(name, id)
	}
	if err != nil {
		return err
	}
	defer lease.Release()
	incarnation := lease.IncarnationID()
	if len(expected) == 1 && expected[0] != incarnation {
		return fastdb.Conflict
	}
	return lease.WithDB(func(db *fastdb.DB) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return work(db, incarnation)
	})
}

func (s *Server) decodeJSON(w http.ResponseWriter, r *http.Request, output any) error {
	input, err := s.readJSONBody(w, r)
	if err != nil {
		return err
	}
	input = bytes.Trim(input, " \t\r\n")
	if len(input) == 0 || input[0] != '{' || json.Unmarshal(input, output, json.RejectUnknownMembers(true)) != nil {
		return invalidJSON()
	}
	return nil
}

func (s *Server) readJSONBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	if jsonMediaType(r) != "application/json" {
		return nil, &apiError{http.StatusUnsupportedMediaType, "unsupported_media_type", "use application/json with UTF-8"}
	}
	return s.readRequestBody(w, r)
}

func jsonMediaType(r *http.Request) string {
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || (params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) {
		return ""
	}
	return media
}

func (s *Server) readRequestBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	if r.Body == nil {
		return nil, nil
	}
	input, err := io.ReadAll(s.limitBody(w, r.Body, s.maxRequestBytes))
	var overLimit *http.MaxBytesError
	if errors.As(err, &overLimit) {
		return nil, &apiError{http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds the configured limit"}
	}
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	if err != nil {
		return nil, &apiError{http.StatusBadRequest, "invalid_request", "could not read request body"}
	}
	return input, nil
}

func (s *Server) limitBody(w http.ResponseWriter, body io.ReadCloser, bytes int64) io.ReadCloser {
	// Pass net/http's original writer so it can close oversized requests.
	if observed, ok := w.(*observedResponse); ok {
		w = observed.Unwrap()
	}
	return http.MaxBytesReader(w, body, bytes)
}

func invalidJSON() error {
	return &apiError{http.StatusBadRequest, "invalid_json", "expected one valid JSON object with known fields"}
}

func requirePost(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodPost {
		return true
	}
	w.Header().Set("Allow", "POST")
	writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use POST")
	return false
}

func (s *Server) readCollectionPost(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if !requirePost(w, r) {
		return nil, false
	}
	if hasQuery(r) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return nil, false
	}
	input, err := s.readJSONBody(w, r)
	if err != nil {
		writeAPIError(w, r, err)
		return nil, false
	}
	return input, true
}
