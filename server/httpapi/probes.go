//go:build linux

package httpapi

import (
	"encoding/json"
	"net/http"
	"path"
	"strings"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

type responseError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		w.Header().Set("Retry-After", "1")
		writeError(w, r, http.StatusServiceUnavailable, "server_busy", "request capacity is full")
		return
	}
	if r.URL.Path != "/" && path.Clean(r.URL.Path) != strings.TrimSuffix(r.URL.Path, "/") {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "request path is invalid")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/") {
		if s.requestRate != nil && !s.requestRate.allow() {
			w.Header().Set("Retry-After", "1")
			writeError(w, r, http.StatusTooManyRequests, "rate_limited", "the versioned API request rate limit is exhausted")
			return
		}
		authorized, ok := s.authenticateVersioned(w, r)
		if !ok {
			return
		}
		r = authorized
		if keys := r.Header.Values("Idempotency-Key"); len(keys) != 0 {
			_, pattern := s.routes.Handler(r)
			if r.Method != http.MethodPatch || pattern != documentRecordPattern || jsonMediaType(r) != "application/json" {
				writeError(w, r, http.StatusBadRequest, "idempotency_unsupported", "idempotency keys apply to typed document PATCH")
				return
			}
			if len(keys) != 1 || !idempotencyKeyPattern.MatchString(keys[0]) {
				writeAPIError(w, r, fastdb.InvalidArgument)
				return
			}
		}
	}
	s.routes.ServeHTTP(w, r)
}

func (s *Server) probe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET or HEAD")
		return
	}
	if hasQuery(r) || hasBody(r) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "probes accept no query parameters or body")
		return
	}
	if r.URL.Path == "/ready" && !s.ready() {
		writeError(w, r, http.StatusServiceUnavailable, "not_ready", "server is not ready")
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		Status string `json:"status"`
	}{Status: "ok"})
}

func hasQuery(r *http.Request) bool {
	return r.URL.RawQuery != "" || r.URL.ForceQuery
}

func hasBody(r *http.Request) bool {
	return r.ContentLength != 0 || len(r.TransferEncoding) != 0
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	writeJSON(w, r, status, struct {
		Error responseError `json:"error"`
	}{Error: responseError{Code: code, Message: message}})
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		// Probe response types are fixed. A disconnected client may stop
		// reading after the status was sent.
		_ = json.NewEncoder(w).Encode(body)
	}
}
