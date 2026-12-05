//go:build linux

package httpapi

import (
	"maps"
	"net/http"
	"slices"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func (s *Server) systemInfo(w http.ResponseWriter, r *http.Request) {
	if !requireServerAdmin(w, r) || !databaseReadRequest(w, r) {
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		API          string   `json:"api_version"`
		Native       string   `json:"native_version"`
		StorageModes []string `json:"storage_modes"`
	}{"v1", fastdb.Version(), slices.Sorted(maps.Keys(databaseModes))})
}
