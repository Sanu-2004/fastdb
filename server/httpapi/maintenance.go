//go:build linux

package httpapi

import (
	"encoding/base64"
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
	expected, err := databaseTargetID(r)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	entry, err := s.registry.Lookup(name)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	if expected != "" && entry.ID != expected {
		writeAPIError(w, r, fastdb.Conflict)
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

type storageLevelResponse struct {
	Files string `json:"files"`
	Bytes string `json:"bytes"`
}

type storageStatsResponse struct {
	Generation               string                 `json:"generation"`
	ActiveMemtableBytes      string                 `json:"active_memtable_bytes"`
	FrozenMemtableBytes      string                 `json:"frozen_memtable_bytes"`
	WALFiles                 string                 `json:"wal_files"`
	WALBytes                 string                 `json:"wal_bytes"`
	ActiveWALBytes           string                 `json:"active_wal_bytes"`
	WALFrameBytesAppended    string                 `json:"wal_frame_bytes_appended"`
	CompactionWorkspaceBytes string                 `json:"compaction_workspace_bytes"`
	CompactionJobsPublished  string                 `json:"compaction_jobs_published"`
	CompactionJobErrors      string                 `json:"compaction_job_errors"`
	Levels                   []storageLevelResponse `json:"levels"`
}

func storageStatsDetails(stats fastdb.StorageStats) storageStatsResponse {
	result := storageStatsResponse{
		Generation: decimal(stats.CatalogGeneration), ActiveMemtableBytes: decimal(uint64(stats.ActiveMemtableBytes)),
		FrozenMemtableBytes: decimal(uint64(stats.FrozenMemtableBytes)), WALFiles: decimal(uint64(stats.WALFiles)),
		WALBytes: decimal(stats.WALBytes), ActiveWALBytes: decimal(stats.ActiveWALBytes),
		WALFrameBytesAppended:    decimal(stats.Activity.WALFrameBytesAppended),
		CompactionWorkspaceBytes: decimal(uint64(stats.CompactionWorkspaceBytes)),
		CompactionJobsPublished:  decimal(stats.Activity.CompactionJobsPublished),
		CompactionJobErrors:      decimal(stats.Activity.CompactionJobErrors), Levels: make([]storageLevelResponse, len(stats.Levels)),
	}
	for i, level := range stats.Levels {
		result.Levels[i] = storageLevelResponse{Files: decimal(uint64(level.Files)), Bytes: decimal(level.Bytes)}
	}
	return result
}

type compactionPublicationResponse struct {
	Generation  string   `json:"generation"`
	InputBytes  string   `json:"input_bytes"`
	OutputBytes string   `json:"output_bytes"`
	Inputs      []string `json:"input_ids"`
	Outputs     []string `json:"output_ids"`
}

func compactionDetails(job *fastdb.CompactionPublication) *compactionPublicationResponse {
	if job == nil {
		return nil
	}
	details := &compactionPublicationResponse{Generation: decimal(job.Generation),
		InputBytes: decimal(job.InputBytes), OutputBytes: decimal(job.OutputBytes),
		Inputs: make([]string, len(job.Inputs)), Outputs: make([]string, len(job.Outputs))}
	for i, id := range job.Inputs {
		details.Inputs[i] = decimal(id)
	}
	for i, id := range job.Outputs {
		details.Outputs[i] = decimal(id)
	}
	return details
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
	var stats fastdb.StorageStats
	var publication *fastdb.CompactionPublication
	if err := s.withDatabase(r, func(db *fastdb.DB) error {
		var err error
		page, err = db.StorageCatalog(input.generation, input.offset, input.limit)
		if err != nil {
			return err
		}
		stats, err = db.StorageStats()
		if err != nil || stats.Activity.CompactionJobsPublished == 0 {
			return err
		}
		publication, err = db.LastCompaction()
		return err
	}); err != nil {
		writeAPIError(w, r, err)
		return
	}
	output := struct {
		Generation     string                         `json:"generation"`
		Files          []storageFileResponse          `json:"files"`
		NextOffset     string                         `json:"next_offset,omitempty"`
		Stats          storageStatsResponse           `json:"stats"`
		LastCompaction *compactionPublicationResponse `json:"last_compaction,omitempty"`
	}{Generation: decimal(page.Generation), Files: make([]storageFileResponse, 0, len(page.Files)),
		Stats: storageStatsDetails(stats), LastCompaction: compactionDetails(publication)}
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

func (s *Server) databaseStorageFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET or HEAD")
		return
	}
	id, idErr := parseDecimal(r.PathValue("file"))
	query, queryErr := url.ParseQuery(r.URL.RawQuery)
	values := query["generation"]
	if idErr != nil || id == 0 || hasBody(r) || queryErr != nil || len(query) != 1 || len(values) != 1 {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	generation, err := parseDecimal(values[0])
	if err != nil || generation == 0 {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	var details fastdb.SSTableDetails
	if err := s.withDatabase(r, func(db *fastdb.DB) error {
		var err error
		details, err = db.StorageFileDetails(generation, id)
		return err
	}); err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		Min        string `json:"min_key"`
		Max        string `json:"max_key"`
		Records    string `json:"records"`
		Tombstones string `json:"tombstones"`
	}{base64.RawURLEncoding.EncodeToString(details.MinKey), base64.RawURLEncoding.EncodeToString(details.MaxKey),
		decimal(details.Records), decimal(details.Tombstones)})
}
