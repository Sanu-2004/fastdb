//go:build linux

package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/registry"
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

type requestPrincipal struct {
	serverAdmin bool
	keyID       string
}

type principalContextKey struct{}

func principal(r *http.Request) requestPrincipal {
	current, _ := r.Context().Value(principalContextKey{}).(requestPrincipal)
	return current
}

func (s *Server) authenticateVersioned(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	if !sameOrigin(r) || (r.TLS == nil && !loopbackHost(r.Host)) {
		writeError(w, r, http.StatusForbidden, "forbidden", "the request host or origin is not allowed")
		return nil, false
	}
	current := requestPrincipal{serverAdmin: s.localDevelopment}
	if !current.serverAdmin {
		if digest, ok := bearerDigest(r); ok {
			if subtle.ConstantTimeCompare(digest[:], s.adminKeyHash[:]) == 1 {
				current.serverAdmin = true
			} else {
				keyID, err := s.registry.AuthenticateAPIKey(digest)
				if err != nil && !errors.Is(err, fastdb.NotFound) {
					writeAPIError(w, r, err)
					return nil, false
				}
				current.keyID = keyID
			}
		}
		if !current.serverAdmin && current.keyID == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="fastdb"`)
			writeError(w, r, http.StatusUnauthorized, "unauthorized", "a valid bearer key is required")
			return nil, false
		}
	}
	return r.WithContext(context.WithValue(r.Context(), principalContextKey{}, current)), true
}

func bearerDigest(r *http.Request) ([sha256.Size]byte, bool) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return [sha256.Size]byte{}, false
	}
	scheme, encoded, separated := strings.Cut(values[0], " ")
	if !separated || !strings.EqualFold(scheme, "Bearer") || len(encoded) != binaryEncoding.EncodedLen(32) {
		return [sha256.Size]byte{}, false
	}
	key, err := decodeBinary(encoded, false)
	if err != nil || len(key) != 32 {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256(key), true
}

func requireServerAdmin(w http.ResponseWriter, r *http.Request) bool {
	if principal(r).serverAdmin {
		return true
	}
	writeError(w, r, http.StatusForbidden, "forbidden", "server administrator access is required")
	return false
}

func (s *Server) databaseAccess(read, change registry.Permission, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		current := principal(r)
		if !current.serverAdmin {
			required := change
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				required = read
			}
			release, err := s.registry.PinAccess(r.PathValue("db"), current.keyID, required)
			if err != nil {
				writeAPIError(w, r, err)
				return
			}
			defer release()
		}
		next(w, r)
	}
}
