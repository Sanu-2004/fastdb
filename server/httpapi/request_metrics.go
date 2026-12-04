//go:build linux

package httpapi

import (
	"cmp"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

var httpLatencyBounds = [...]time.Duration{
	time.Millisecond, 5 * time.Millisecond, 10 * time.Millisecond, 25 * time.Millisecond,
	50 * time.Millisecond, 100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond,
	time.Second, 2500 * time.Millisecond, 5 * time.Second,
}

type requestMetricKey struct {
	route, method, statusClass string
}

type requestMeasurement struct {
	buckets [len(httpLatencyBounds) + 1]uint64
	count   uint64
	seconds float64
}

type requestTelemetry struct {
	mu   sync.Mutex
	rows map[requestMetricKey]requestMeasurement
}

func (m *requestTelemetry) record(key requestMetricKey, elapsed time.Duration) {
	bucket := len(httpLatencyBounds)
	for i, bound := range httpLatencyBounds {
		if elapsed <= bound {
			bucket = i
			break
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rows == nil {
		m.rows = make(map[requestMetricKey]requestMeasurement)
	}
	row := m.rows[key]
	row.buckets[bucket]++
	row.count++
	row.seconds += elapsed.Seconds()
	m.rows[key] = row
}

func (m *requestTelemetry) write(out *strings.Builder) {
	type sample struct {
		key         requestMetricKey
		measurement requestMeasurement
	}
	m.mu.Lock()
	rows := make([]sample, 0, len(m.rows))
	for key, measurement := range m.rows {
		rows = append(rows, sample{key, measurement})
	}
	m.mu.Unlock()
	slices.SortFunc(rows, func(a, b sample) int {
		return cmp.Or(cmp.Compare(a.key.route, b.key.route), cmp.Compare(a.key.method, b.key.method),
			cmp.Compare(a.key.statusClass, b.key.statusClass))
	})
	labels := func(key requestMetricKey) string {
		return fmt.Sprintf(`route=%q,method=%q,status_class=%q`, key.route, key.method, key.statusClass)
	}
	out.WriteString("# HELP fastdb_http_requests_total Completed HTTP requests.\n# TYPE fastdb_http_requests_total counter\n")
	for _, row := range rows {
		fmt.Fprintf(out, "fastdb_http_requests_total{%s} %d\n", labels(row.key), row.measurement.count)
	}
	out.WriteString("# HELP fastdb_http_request_duration_seconds Elapsed server handler time in seconds.\n# TYPE fastdb_http_request_duration_seconds histogram\n")
	for _, row := range rows {
		label := labels(row.key)
		var cumulative uint64
		for i, bound := range httpLatencyBounds {
			cumulative += row.measurement.buckets[i]
			fmt.Fprintf(out, "fastdb_http_request_duration_seconds_bucket{%s,le=\"%g\"} %d\n", label, bound.Seconds(), cumulative)
		}
		fmt.Fprintf(out, "fastdb_http_request_duration_seconds_bucket{%s,le=\"+Inf\"} %d\n", label, row.measurement.count)
		fmt.Fprintf(out, "fastdb_http_request_duration_seconds_sum{%s} %g\n", label, row.measurement.seconds)
		fmt.Fprintf(out, "fastdb_http_request_duration_seconds_count{%s} %d\n", label, row.measurement.count)
	}
}

type observedResponse struct {
	http.ResponseWriter
	route  string
	status int
}

func (w *observedResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *observedResponse) WriteHeader(code int) {
	if w.status == 0 && (code >= 200 || code == http.StatusSwitchingProtocols) {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *observedResponse) Write(content []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(content)
}

// registerRoute records only the server's static pattern. Request paths
// can contain database names, binary keys, IDs and other private values.
func (s *Server) registerRoute(pattern string, handler http.HandlerFunc) {
	route := pattern
	if _, path, ok := strings.Cut(pattern, " "); ok {
		route = path
	}
	s.routes.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if observed, ok := w.(*observedResponse); ok && route != "/" {
			observed.route = route
		}
		handler(w, r)
	})
}

func (s *Server) observeHTTP(w http.ResponseWriter, r *http.Request) {
	observed := &observedResponse{ResponseWriter: w, route: "unmatched"}
	start := time.Now()
	completed := false
	defer func() {
		status := observed.status
		if status == 0 {
			status = http.StatusOK
			if !completed {
				status = http.StatusInternalServerError
			}
		}
		method := r.Method
		switch method {
		case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			method = "OTHER"
		}
		class := "other"
		if status >= 100 && status <= 599 {
			class = [...]string{"1xx", "2xx", "3xx", "4xx", "5xx"}[status/100-1]
		}
		elapsed := time.Since(start)
		s.requestTelemetry.record(requestMetricKey{observed.route, method, class}, elapsed)
		s.logger.Info("HTTP request completed", "route", observed.route, "method", method,
			"status", status, "duration_ns", elapsed.Nanoseconds(), "aborted", !completed)
	}()
	s.handle(observed, r)
	completed = true
}

// net/http includes peer addresses and may include untrusted text in errors.
type transportLog struct{ logger *slog.Logger }

func (log transportLog) Write(text []byte) (int, error) {
	log.logger.Warn("HTTP transport error")
	return len(text), nil
}
