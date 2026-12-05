//go:build linux

package httpapi

import (
	"net/http"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/registry"
)

func (s *Server) databaseBackups(w http.ResponseWriter, r *http.Request) {
	if hasQuery(r) || hasBody(r) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	id, err := databaseTargetID(r)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	switch r.Method {
	case http.MethodPost:
		if r.Header.Get("Prefer") == "respond-async" {
			s.submitMaintenance(w, r, "backup")
			return
		}
		info, err := s.registry.CreateBackup(r.Context(), r.PathValue("db"), id)
		if err != nil {
			writeAPIError(w, r, err)
			return
		}
		writeJSON(w, r, http.StatusCreated, info)
	case http.MethodGet, http.MethodHead:
		backups, err := s.registry.ListBackupsIfID(r.PathValue("db"), id)
		if err != nil {
			writeAPIError(w, r, err)
			return
		}
		writeJSON(w, r, http.StatusOK, struct {
			Backups []registry.BackupInfo `json:"backups"`
		}{backups})
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET, HEAD or POST")
	}
}

func (s *Server) restoreDatabase(w http.ResponseWriter, r *http.Request) {
	if !requireServerAdmin(w, r) || !requirePost(w, r) {
		return
	}
	if hasQuery(r) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	var input struct {
		Name string `json:"name"`
	}
	if err := s.decodeJSON(w, r, &input); err != nil {
		writeAPIError(w, r, err)
		return
	}
	backup := r.PathValue("backup")
	if !registry.ValidID(backup) || !registry.ValidName(input.Name) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	if r.Header.Get("Prefer") == "respond-async" {
		s.submitJob(w, r, maintenanceJob{
			Database: input.Name, Operation: "restore", backupID: backup, submitter: principal(r),
		})
		return
	}
	entry, err := s.registry.RestoreBackup(r.Context(), backup, input.Name)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/databases/"+entry.Name)
	writeJSON(w, r, http.StatusCreated, databaseDetails(entry))
}

func (s *Server) databaseCheckpoints(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		s.maintain(w, r, "checkpoint")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET, HEAD or POST")
		return
	}
	if !databaseReadRequest(w, r) {
		return
	}
	var stats fastdb.StorageStats
	err := s.withDatabase(r, func(db *fastdb.DB) error {
		var err error
		stats, err = db.StorageStats()
		if err == nil && stats.Mode != fastdb.MemoryPersistent {
			return fastdb.Unsupported
		}
		return err
	})
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		Files string `json:"files"`
		Bytes string `json:"bytes"`
	}{decimal(uint64(stats.CheckpointFiles)), decimal(stats.CheckpointBytes)})
}
