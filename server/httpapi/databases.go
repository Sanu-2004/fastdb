//go:build linux

package httpapi

import (
	"net/http"
	"strconv"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/registry"
)

type databaseResponse struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Mode             string `json:"mode"`
	State            string `json:"state"`
	OperationMetrics bool   `json:"operation_metrics"`
}

type createDatabaseRequest struct {
	Name     string            `json:"name"`
	Mode     string            `json:"mode"`
	Profile  *string           `json:"profile"`
	Settings *databaseSettings `json:"settings"`
}

type databaseStatsResponse struct {
	Revision      string `json:"revision"`
	RecordCount   string `json:"record_count"`
	MemoryBytes   string `json:"memory_bytes"`
	IteratorBytes string `json:"iterator_bytes"`
	OpenIterators string `json:"open_iterators"`
}

var databaseModes = map[string]fastdb.Mode{
	"memory":            fastdb.Memory,
	"memory_persistent": fastdb.MemoryPersistent,
	"lsm":               fastdb.LSM,
}

func databaseDetails(entry registry.Entry) databaseResponse {
	result := databaseResponse{
		ID: entry.ID, Name: entry.Name, State: string(entry.State),
		OperationMetrics: entry.Config.OperationMetrics,
	}
	if entry.State == registry.Registered {
		result.State = "registered"
	}
	for name, mode := range databaseModes {
		if mode == entry.Config.Mode {
			result.Mode = name
			break
		}
	}
	return result
}

func (s *Server) databases(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, HEAD, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET, HEAD or POST")
		return
	}
	if hasQuery(r) || r.Method != http.MethodPost && hasBody(r) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "the database endpoint does not accept query parameters or a read body")
		return
	}
	if err := r.Context().Err(); err != nil {
		writeAPIError(w, r, err)
		return
	}
	if r.Method == http.MethodPost {
		if requireServerAdmin(w, r) {
			s.createDatabase(w, r)
		}
		return
	}
	var entries []registry.Entry
	var err error
	if current := principal(r); current.serverAdmin {
		entries, err = s.registry.List()
	} else {
		entries, err = s.registry.ListForAPIKey(current.keyID)
	}
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	result := make([]databaseResponse, 0, len(entries))
	for _, entry := range entries {
		result = append(result, databaseDetails(entry))
	}
	writeJSON(w, r, http.StatusOK, struct {
		Databases []databaseResponse `json:"databases"`
	}{Databases: result})
}

func (s *Server) createDatabase(w http.ResponseWriter, r *http.Request) {
	var input createDatabaseRequest
	if err := s.decodeJSON(w, r, &input); err != nil {
		writeAPIError(w, r, err)
		return
	}
	mode, ok := databaseModes[input.Mode]
	if !ok || !registry.ValidName(input.Name) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	if err := r.Context().Err(); err != nil {
		writeAPIError(w, r, err)
		return
	}
	options, err := input.options(mode)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	entry, err := s.registry.Create(input.Name, options)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/databases/"+entry.Name)
	writeJSON(w, r, http.StatusCreated, databaseDetails(entry))
}

func databaseReadRequest(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET or HEAD")
		return false
	}
	if hasQuery(r) || hasBody(r) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "database reads accept no query parameters or body")
		return false
	}
	if err := r.Context().Err(); err != nil {
		writeAPIError(w, r, err)
		return false
	}
	return true
}

func (s *Server) database(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if !databaseReadRequest(w, r) {
			return
		}
	case http.MethodPatch, http.MethodDelete:
	default:
		w.Header().Set("Allow", "GET, HEAD, PATCH, DELETE")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET, HEAD, PATCH or DELETE")
		return
	}
	name := r.PathValue("db")
	if !registry.ValidName(name) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	switch r.Method {
	case http.MethodPatch:
		s.patchDatabase(w, r, name)
		return
	case http.MethodDelete:
		if requireServerAdmin(w, r) {
			s.deleteDatabase(w, r, name)
		}
		return
	}
	entry, open, err := s.registry.LookupStatus(name)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	current := principal(r)
	permission := entry.Permissions[current.keyID]
	writeJSON(w, r, http.StatusOK, struct {
		databaseResponse
		Open      bool             `json:"open"`
		CanManage bool             `json:"can_manage"`
		CanWrite  bool             `json:"can_write"`
		Settings  databaseSettings `json:"settings"`
	}{databaseDetails(entry), open, current.serverAdmin || permission == registry.Admin,
		current.serverAdmin || permission == registry.Admin || permission == registry.ReadWrite, configuredDatabase(entry.Config)})
}

func (s *Server) patchDatabase(w http.ResponseWriter, r *http.Request, name string) {
	var input struct {
		OperationMetrics *bool `json:"operation_metrics"`
	}
	if err := s.decodeAction(w, r, &input); err != nil {
		writeAPIError(w, r, err)
		return
	}
	if input.OperationMetrics == nil {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	if err := r.Context().Err(); err != nil {
		writeAPIError(w, r, err)
		return
	}
	id, err := databaseTargetID(r)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	entry, err := s.registry.SetOperationMetricsIfID(name, id, *input.OperationMetrics)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, databaseDetails(entry))
}

func (s *Server) deleteDatabase(w http.ResponseWriter, r *http.Request, name string) {
	var input struct {
		ConfirmID string `json:"confirm_id"`
	}
	if err := s.decodeAction(w, r, &input); err != nil {
		writeAPIError(w, r, err)
		return
	}
	if !registry.ValidID(input.ConfirmID) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	if err := r.Context().Err(); err != nil {
		writeAPIError(w, r, err)
		return
	}
	if err := s.registry.Delete(name, input.ConfirmID); err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeNoContent(w)
}

func (s *Server) databaseStats(w http.ResponseWriter, r *http.Request) {
	if !databaseReadRequest(w, r) {
		return
	}
	var stats fastdb.Stats
	if err := s.withDatabase(r, func(db *fastdb.DB) error {
		current, err := db.Stats()
		stats = current
		return err
	}); err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, databaseStatsResponse{
		Revision:      strconv.FormatUint(stats.Revision, 10),
		RecordCount:   strconv.FormatUint(uint64(stats.RecordCount), 10),
		MemoryBytes:   strconv.FormatUint(uint64(stats.MemoryBytes), 10),
		IteratorBytes: strconv.FormatUint(uint64(stats.IteratorBytes), 10),
		OpenIterators: strconv.FormatUint(uint64(stats.OpenIterators), 10),
	})
}

// The optional target ID binds a UI action to the registration it described.
// The registry checks it under the same lock as the mutation.
func databaseTargetID(r *http.Request) (string, error) {
	ids := r.Header.Values("FastDB-Database-ID")
	if len(ids) == 0 {
		return "", nil
	}
	if len(ids) != 1 || !registry.ValidID(ids[0]) {
		return "", fastdb.InvalidArgument
	}
	return ids[0], nil
}

func databaseLifecycle(action func(string, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use POST")
			return
		}
		if hasQuery(r) || hasBody(r) {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "lifecycle actions accept no query parameters or body")
			return
		}
		if err := r.Context().Err(); err != nil {
			writeAPIError(w, r, err)
			return
		}
		name := r.PathValue("db")
		if !registry.ValidName(name) {
			writeAPIError(w, r, fastdb.InvalidArgument)
			return
		}
		id, err := databaseTargetID(r)
		if err != nil {
			writeAPIError(w, r, err)
			return
		}
		if err := action(name, id); err != nil {
			writeAPIError(w, r, err)
			return
		}
		writeNoContent(w)
	}
}
