//go:build linux

package httpapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func bootstrapAdminHash(value string) ([sha256.Size]byte, error) {
	var hash [sha256.Size]byte
	if len(value) != hex.EncodedLen(len(hash)) {
		return hash, fastdb.InvalidArgument
	}
	if _, err := hex.Decode(hash[:], []byte(value)); err != nil ||
		hash == ([sha256.Size]byte{}) || hex.EncodeToString(hash[:]) != value {
		return [sha256.Size]byte{}, fastdb.InvalidArgument
	}
	return hash, nil
}

func (s *Server) allowVersionedRequest(w http.ResponseWriter, r *http.Request) bool {
	if !localAPIRequest(r) {
		writeError(w, r, http.StatusForbidden, "forbidden", "the local API requires a loopback host and same-origin requests")
		return false
	}
	if s.localDevelopment || s.bootstrapAdminAuthenticated(r) {
		return true
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="fastdb"`)
	writeError(w, r, http.StatusUnauthorized, "unauthorized", "a valid administrator bearer key is required")
	return false
}

func (s *Server) bootstrapAdminAuthenticated(r *http.Request) bool {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return false
	}
	scheme, encoded, separated := strings.Cut(values[0], " ")
	if !separated || !strings.EqualFold(scheme, "Bearer") || len(encoded) != binaryEncoding.EncodedLen(32) {
		return false
	}
	key, err := decodeBinary(encoded, false)
	if err != nil || len(key) != 32 {
		return false
	}
	actual := sha256.Sum256(key)
	return subtle.ConstantTimeCompare(actual[:], s.adminKeyHash[:]) == 1
}
