//go:build linux

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/registry"
)

func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func status(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

func privateRoot(t testing.TB) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "data")
	check(t, os.Mkdir(root, 0700))
	return root
}

func openTestServer(t *testing.T, maxConcurrent int) (*Server, string) {
	t.Helper()
	root := privateRoot(t)
	s, err := Open(Config{DataRoot: root, ListenAddress: "127.0.0.1:0",
		LocalDevelopment: true, MaxConcurrentRequests: maxConcurrent})
	check(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		check(t, s.Shutdown(ctx))
	})
	return s, root
}

func startTestServer(t testing.TB, s *Server) (*http.Client, string, <-chan error) {
	t.Helper()
	listener := &observedListener{Listener: s.listener, started: make(chan struct{})}
	s.listener = listener
	done := make(chan error, 1)
	go func() { done <- s.Serve() }()
	select {
	case <-listener.started:
	case err := <-done:
		t.Fatalf("Serve exited before accepting: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not start")
	}
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 3 * time.Second}, "http://" + s.Addr().String(), done
}

type observedListener struct {
	net.Listener
	started chan struct{}
}

func (l *observedListener) Accept() (net.Conn, error) {
	select {
	case <-l.started:
	default:
		close(l.started)
	}
	return l.Listener.Accept()
}

func TestServerLocalConfiguration(t *testing.T) {
	root := privateRoot(t)
	for _, config := range []Config{
		{DataRoot: root, ListenAddress: "127.0.0.1:0"},
		{DataRoot: root, ListenAddress: "0.0.0.0:0", LocalDevelopment: true},
		{DataRoot: root, ListenAddress: "[::]:0", LocalDevelopment: true},
		{DataRoot: root, ListenAddress: "localhost:0", LocalDevelopment: true},
		{DataRoot: root, ListenAddress: "127.0.0.1:abc", LocalDevelopment: true},
		{DataRoot: root, ListenAddress: "127.0.0.1:0", LocalDevelopment: true, MaxConcurrentRequests: -1},
	} {
		_, err := Open(config)
		status(t, err, fastdb.InvalidArgument)
	}
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	defer occupied.Close()
	_, err = Open(Config{DataRoot: root, ListenAddress: occupied.Addr().String(), LocalDevelopment: true})
	if err == nil {
		t.Fatal("accepted an occupied address")
	}
	r, err := registry.Open(root)
	check(t, err)
	check(t, r.Close())
}

func TestServerHealthReadinessAndJSONValidation(t *testing.T) {
	s, _ := openTestServer(t, 2)
	pending := httptest.NewRecorder()
	s.http.Handler.ServeHTTP(pending, httptest.NewRequest(http.MethodGet, "/ready", nil))
	assertHTTP(t, pending.Result(), 503, "not_ready")

	client, base, done := startTestServer(t, s)
	for _, tc := range []struct {
		method, path, body string
		status             int
		code               string
	}{
		{"GET", "/health", "", 200, ""},
		{"GET", "/ready", "", 200, ""},
		{"HEAD", "/ready", "", 200, ""},
		{"POST", "/ready", "", 405, "method_not_allowed"},
		{"GET", "/health?detail=1", "", 400, "invalid_request"},
		{"GET", "/health", "payload", 400, "invalid_request"},
		{"GET", "/ready/", "", 404, "not_found"},
	} {
		req, err := http.NewRequest(tc.method, base+tc.path, strings.NewReader(tc.body))
		check(t, err)
		resp, err := client.Do(req)
		check(t, err)
		if tc.method == "HEAD" {
			body, err := io.ReadAll(resp.Body)
			check(t, err)
			check(t, resp.Body.Close())
			if len(body) != 0 || resp.StatusCode != tc.status {
				t.Fatalf("HEAD returned %d with body %q", resp.StatusCode, body)
			}
			continue
		}
		if tc.status == 405 && resp.Header.Get("Allow") != "GET, HEAD" {
			t.Fatalf("Allow = %q", resp.Header.Get("Allow"))
		}
		assertHTTP(t, resp, tc.status, tc.code)
	}
	check(t, s.Shutdown(context.Background()))
	check(t, <-done)
}

func assertHTTP(t *testing.T, response *http.Response, wantCode int, errorCode string) {
	t.Helper()
	defer response.Body.Close()
	if response.StatusCode != wantCode || response.Header.Get("Content-Type") != "application/json" ||
		response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("response status and headers = %d, %v", response.StatusCode, response.Header)
	}
	var body struct {
		Status string
		Error  struct{ Code, Message string }
	}
	check(t, json.NewDecoder(response.Body).Decode(&body))
	if errorCode == "" && body.Status != "ok" ||
		errorCode != "" && (body.Error.Code != errorCode || body.Error.Message == "") {
		t.Fatalf("response body = %+v, wanted error code %q", body, errorCode)
	}
}

func TestServerBoundsConcurrentRequestAdmission(t *testing.T) {
	s, _ := openTestServer(t, 1)
	s.slots <- struct{}{}
	tried := httptest.NewRecorder()
	s.http.Handler.ServeHTTP(tried, httptest.NewRequest(http.MethodGet, "/health", nil))
	assertHTTP(t, tried.Result(), 503, "server_busy")
	<-s.slots
	admitted := httptest.NewRecorder()
	s.http.Handler.ServeHTTP(admitted, httptest.NewRequest(http.MethodGet, "/health", nil))
	assertHTTP(t, admitted.Result(), 200, "")
}

func TestServerShutdownDrainsRequestWithNativeLease(t *testing.T) {
	s, root := openTestServer(t, 1)
	_, err := s.registry.Create("local", fastdb.Options{Mode: fastdb.LSM})
	check(t, err)
	entered := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	probes := s.http.Handler
	s.http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/lease-test" {
			probes.ServeHTTP(w, r)
			return
		}
		lease, err := s.registry.Acquire("local")
		if err != nil {
			w.WriteHeader(500)
			return
		}
		defer lease.Release()
		err = lease.WithDB(func(db *fastdb.DB) error {
			close(entered)
			<-release
			return db.Put([]byte("during-drain"), []byte("preserved"))
		})
		if err != nil {
			w.WriteHeader(500)
			return
		}
		w.WriteHeader(204)
	})
	client, base, done := startTestServer(t, s)
	type result struct {
		code int
		err  error
	}
	request := make(chan result, 1)
	go func() {
		resp, err := client.Get(base + "/lease-test")
		if err != nil {
			request <- result{err: err}
			return
		}
		request <- result{code: resp.StatusCode, err: resp.Body.Close()}
	}()
	select {
	case <-entered:
	case got := <-request:
		t.Fatalf("request exited before acquiring a lease: %+v", got)
	case <-time.After(3 * time.Second):
		t.Fatal("request did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	status(t, s.Shutdown(ctx), context.DeadlineExceeded)
	draining := httptest.NewRecorder()
	probes.ServeHTTP(draining, httptest.NewRequest(http.MethodGet, "/ready", nil))
	assertHTTP(t, draining.Result(), 503, "not_ready")
	_, err = registry.Open(root)
	status(t, err, fastdb.Busy)
	close(release)
	got := <-request
	check(t, got.err)
	if got.code != 204 {
		t.Fatalf("in-flight native request returned %d", got.code)
	}
	check(t, s.Shutdown(context.Background()))
	check(t, <-done)
	reg, err := registry.Open(root)
	check(t, err)
	defer func() { check(t, reg.Close()) }()
	check(t, reg.OpenDatabase("local"))
	lease, err := reg.Acquire("local")
	check(t, err)
	defer lease.Release()
	check(t, lease.WithDB(func(db *fastdb.DB) error {
		value, _, err := db.Get([]byte("during-drain"))
		if err == nil && string(value) != "preserved" {
			t.Fatalf("reopened write = %q", value)
		}
		return err
	}))
}

func TestServerShutdownBeforeServeReleasesOwnership(t *testing.T) {
	s, root := openTestServer(t, 0)
	address := s.Addr().String()
	check(t, s.Shutdown(context.Background()))
	check(t, s.Shutdown(context.Background()))
	status(t, s.Serve(), fastdb.Closed)
	conn, err := net.DialTimeout("tcp", address, time.Second)
	if err == nil {
		conn.Close()
		t.Fatal("listener survived shutdown before Serve")
	}
	reg, err := registry.Open(root)
	check(t, err)
	check(t, reg.Close())
}
