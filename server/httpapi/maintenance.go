//go:build linux

package httpapi

import (
	"errors"
	"net/http"
	"net/url"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/registry"
)

func (s *Server) maintain(w http.ResponseWriter, r *http.Request, operation string) {
	if !requirePost(w, r) {
		return
	}
	if hasQuery(r) || hasBody(r) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	if r.Header.Get("Prefer") == "respond-async" {
		s.submitMaintenance(w, r, operation)
		return
	}
	if err := s.withDatabase(r, func(db *fastdb.DB) error {
		return s.maintenanceAction(db, operation)
	}); err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeNoContent(w)
}

func (s *Server) submitMaintenance(w http.ResponseWriter, r *http.Request, operation string) {
	if err := r.Context().Err(); err != nil {
		writeAPIError(w, r, err)
		return
	}
	name := r.PathValue("db")
	if !registry.ValidName(name) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	entry, err := s.registry.Lookup(name)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	if entry.Config.Mode == fastdb.Memory || (operation == "compact" && entry.Config.Mode != fastdb.LSM) ||
		(operation == "checkpoint" && entry.Config.Mode != fastdb.MemoryPersistent) {
		writeAPIError(w, r, fastdb.Unsupported)
		return
	}
	s.submitJob(w, r, maintenanceJob{
		Database: name, Operation: operation, databaseID: entry.ID, submitter: principal(r),
	})
}

func (s *Server) submitJob(w http.ResponseWriter, r *http.Request, pending maintenanceJob) {
	if err := r.Context().Err(); err != nil {
		writeAPIError(w, r, err)
		return
	}
	job, err := s.jobs.submit(pending)
	if err != nil {
		if errors.Is(err, queueFull) {
			w.Header().Set("Retry-After", "1")
		}
		writeAPIError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/jobs/"+job.ID)
	w.Header().Set("Preference-Applied", "respond-async")
	writeJSON(w, r, http.StatusAccepted, job)
}

func runMaintenance(db *fastdb.DB, operation string) error {
	if operation == "compact" {
		return db.Compact()
	}
	if operation == "checkpoint" {
		return db.Checkpoint()
	}
	config, err := db.Config()
	if err != nil {
		return err
	}
	switch config.Mode {
	case fastdb.LSM:
		return db.Flush()
	case fastdb.MemoryPersistent:
		return db.Checkpoint()
	default:
		return fastdb.Unsupported
	}
}

func (s *Server) databaseFlush(w http.ResponseWriter, r *http.Request) {
	s.maintain(w, r, "flush")
}

func (s *Server) databaseCompact(w http.ResponseWriter, r *http.Request) {
	s.maintain(w, r, "compact")
}

type storageFileResponse struct {
	ID            string                 `json:"id"`
	Kind          fastdb.StorageFileKind `json:"kind"`
	Bytes         string                 `json:"bytes"`
	SequenceBegin string                 `json:"sequence_begin"`
	SequenceEnd   string                 `json:"sequence_end"`
	Level         uint32                 `json:"level"`
	Active        bool                   `json:"active"`
}

type storageRequest struct {
	generation uint64
	offset     uint
	limit      uint
}

func parseStorageRequest(r *http.Request) (storageRequest, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || r.URL.ForceQuery {
		return storageRequest{}, fastdb.InvalidArgument
	}
	input := storageRequest{limit: 64}
	for key, values := range query {
		if len(values) != 1 {
			return storageRequest{}, fastdb.InvalidArgument
		}
		value, err := parseDecimal(values[0])
		if err != nil {
			return storageRequest{}, err
		}
		switch key {
		case "generation":
			input.generation = value
		case "offset":
			if value > uint64(^uint(0)) {
				return storageRequest{}, fastdb.InvalidArgument
			}
			input.offset = uint(value)
		case "limit":
			if value == 0 || value > fastdb.StoragePageMax {
				return storageRequest{}, fastdb.InvalidArgument
			}
			input.limit = uint(value)
		default:
			return storageRequest{}, fastdb.InvalidArgument
		}
	}
	if input.generation == 0 && input.offset != 0 {
		return storageRequest{}, fastdb.InvalidArgument
	}
	return input, nil
}

func (s *Server) databaseStorage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET or HEAD")
		return
	}
	if hasBody(r) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	input, err := parseStorageRequest(r)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	var page fastdb.StoragePage
	if err := s.withDatabase(r, func(db *fastdb.DB) error {
		current, err := db.StorageCatalog(input.generation, input.offset, input.limit)
		page = current
		return err
	}); err != nil {
		writeAPIError(w, r, err)
		return
	}
	output := struct {
		Generation string                `json:"generation"`
		Files      []storageFileResponse `json:"files"`
		NextOffset string                `json:"next_offset,omitempty"`
	}{Generation: decimal(page.Generation), Files: make([]storageFileResponse, 0, len(page.Files))}
	for _, file := range page.Files {
		output.Files = append(output.Files, storageFileResponse{
			ID: decimal(file.ID), Bytes: decimal(file.Bytes), Kind: file.Kind,
			SequenceBegin: decimal(file.SequenceBegin), SequenceEnd: decimal(file.SequenceEnd),
			Level: file.Level, Active: file.Active,
		})
	}
	if page.NextOffset != 0 {
		output.NextOffset = decimal(uint64(page.NextOffset))
	}
	writeJSON(w, r, http.StatusOK, output)
}
