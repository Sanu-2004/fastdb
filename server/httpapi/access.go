//go:build linux

package httpapi

import (
	"net/http"
	"strings"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/registry"
)

func (s *Server) apiKeys(w http.ResponseWriter, r *http.Request) {
	if !requireServerAdmin(w, r) {
		return
	}
	switch r.Method {
	case http.MethodPost:
		var input struct {
			Name string `json:"name"`
		}
		if err := s.decodeAction(w, r, &input); err != nil {
			writeAPIError(w, r, err)
			return
		}
		if err := r.Context().Err(); err != nil {
			writeAPIError(w, r, err)
			return
		}
		key, secret, err := s.registry.IssueAPIKey(input.Name)
		if err != nil {
			writeAPIError(w, r, err)
			return
		}
		w.Header().Set("Location", "/api/v1/auth/keys/"+key.ID)
		writeJSON(w, r, http.StatusCreated, struct {
			registry.APIKey
			Key string `json:"key"`
		}{APIKey: key, Key: secret})
	case http.MethodGet, http.MethodHead:
		if hasQuery(r) || hasBody(r) {
			writeAPIError(w, r, fastdb.InvalidArgument)
			return
		}
		keys, err := s.registry.ListAPIKeys()
		if err != nil {
			writeAPIError(w, r, err)
			return
		}
		writeJSON(w, r, http.StatusOK, struct {
			Keys []registry.APIKey `json:"keys"`
		}{Keys: keys})
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET, HEAD or POST")
	}
}

func (s *Server) revokeAPIKey(w http.ResponseWriter, r *http.Request) {
	if !requireServerAdmin(w, r) {
		return
	}
	if r.Method != http.MethodDelete {
		w.Header().Set("Allow", "DELETE")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use DELETE")
		return
	}
	id := r.PathValue("keyID")
	if hasQuery(r) || hasBody(r) || !registry.ValidID(id) ||
		!strings.HasSuffix(r.URL.EscapedPath(), "/"+id) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	if err := r.Context().Err(); err != nil {
		writeAPIError(w, r, err)
		return
	}
	if err := s.registry.RevokeAPIKey(id); err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeNoContent(w)
}

type databaseGrants struct {
	Grants map[string]registry.Permission `json:"grants"`
}

func (s *Server) databasePermissions(w http.ResponseWriter, r *http.Request) {
	if !requireServerAdmin(w, r) {
		return
	}
	name := r.PathValue("db")
	if !registry.ValidName(name) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	expectedID, err := databaseTargetID(r)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	var result databaseGrants
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if hasQuery(r) || hasBody(r) {
			writeAPIError(w, r, fastdb.InvalidArgument)
			return
		}
		entry, err := s.registry.Lookup(name)
		if err != nil {
			writeAPIError(w, r, err)
			return
		}
		if expectedID != "" && entry.ID != expectedID {
			writeAPIError(w, r, fastdb.Conflict)
			return
		}
		result.Grants = entry.Permissions
		if result.Grants == nil {
			result.Grants = make(map[string]registry.Permission)
		}
	case http.MethodPut:
		var input struct {
			databaseGrants
			Expected map[string]registry.Permission `json:"expected_grants"`
		}
		if err := s.decodeAction(w, r, &input); err != nil {
			writeAPIError(w, r, err)
			return
		}
		result = input.databaseGrants
		if result.Grants == nil {
			writeAPIError(w, r, fastdb.InvalidArgument)
			return
		}
		if err := r.Context().Err(); err != nil {
			writeAPIError(w, r, err)
			return
		}
		if err := s.registry.SetAPIKeyGrantsIf(name, expectedID, input.Expected, result.Grants); err != nil {
			writeAPIError(w, r, err)
			return
		}
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET, HEAD or PUT")
		return
	}
	writeJSON(w, r, http.StatusOK, result)
}
