//go:build linux

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestNativeHTTPErrorMapping(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
		code string
	}{
		{fastdb.InvalidArgument, 400, "invalid_argument"},
		{fastdb.NotFound, 404, "not_found"},
		{fastdb.Conflict, 409, "conflict"},
		{fastdb.LimitExceeded, 413, "limit_exceeded"},
		{fastdb.Unsupported, 422, "unsupported"},
		{fastdb.Busy, 503, "busy"},
		{fastdb.Closed, 503, "closed"},
		{fastdb.OutOfMemory, 503, "out_of_memory"},
		{fastdb.CommitUncertain, 503, "commit_uncertain"},
		{errors.Join(fastdb.IOError, fastdb.CommitUncertain), 503, "commit_uncertain"},
		{fastdb.IOError, 500, "io_error"},
		{fastdb.Corruption, 500, "corruption"},
		{context.Canceled, 408, "request_canceled"},
		{context.DeadlineExceeded, 504, "deadline_exceeded"},
		{errors.New("credential-hidden"), 500, "internal_error"},
	} {
		rec := httptest.NewRecorder()
		writeAPIError(rec, httptest.NewRequest(http.MethodGet, "/", nil), fmt.Errorf("/private/db/path: %w", tc.err))
		body := rec.Body.String()
		assertHTTP(t, rec.Result(), tc.want, tc.code)
		if strings.Contains(body, "/private") || strings.Contains(body, "credential-hidden") ||
			tc.code == "commit_uncertain" && rec.Header().Get("Retry-After") != "" {
			t.Fatalf("unsafe error response: %s", body)
		}
	}
}

func TestRequestScopedNativeLease(t *testing.T) {
	s, _ := openTestServer(t, 3)
	_, err := s.registry.Create("local", fastdb.Options{})
	check(t, err)
	entered, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	s.routes.HandleFunc("POST /fixture/{db}", func(w http.ResponseWriter, r *http.Request) {
		err := s.withDatabase(r, func(db *fastdb.DB) error {
			close(entered)
			<-release
			return db.Put([]byte("leased"), []byte("ok"))
		})
		if err != nil {
			writeAPIError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	client, address, _ := startTestServer(t, s)
	req, err := http.NewRequest(http.MethodPost, address+"/fixture/local", nil)
	check(t, err)
	type result struct {
		response *http.Response
		err      error
	}
	complete := make(chan result, 1)
	go func() {
		response, err := client.Do(req)
		complete <- result{response, err}
	}()
	select {
	case <-entered:
	case got := <-complete:
		t.Fatalf("request returned before acquiring the lease: %+v", got)
	case <-time.After(3 * time.Second):
		t.Fatal("request did not acquire the lease")
	}
	status(t, s.registry.CloseDatabase("local"), fastdb.Busy)
	close(release)
	got := <-complete
	check(t, got.err)
	check(t, got.response.Body.Close())
	if got.response.StatusCode != 204 {
		t.Fatalf("leased request returned %d", got.response.StatusCode)
	}
	check(t, s.registry.CloseDatabase("local"))

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	canceledRequest := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(canceled)
	canceledRequest.SetPathValue("db", "local")
	err = s.withDatabase(canceledRequest, func(*fastdb.DB) error {
		t.Error("a canceled request reached native code")
		return nil
	})
	status(t, err, context.Canceled)

	badPath := httptest.NewRequest(http.MethodGet, "/", nil)
	badPath.SetPathValue("db", "../outside")
	err = s.withDatabase(badPath, func(*fastdb.DB) error {
		t.Error("an invalid name reached native code")
		return nil
	})
	status(t, err, fastdb.InvalidArgument)
}

func TestBoundedStrictJSONRequests(t *testing.T) {
	s, _ := openTestServer(t, 0)
	s.maxRequestBytes = 64
	s.routes.HandleFunc("POST /fixture", func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Label string `json:"label"`
		}
		if err := s.decodeJSON(w, r, &payload); err != nil {
			writeAPIError(w, r, err)
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]string{"status": payload.Label})
	})
	for _, tc := range []struct {
		media, body string
		want        int
		code        string
	}{
		{"application/json; charset=utf-8", `{"label":"ok"}`, 200, ""},
		{"", `{"label":"ok"}`, 415, "unsupported_media_type"},
		{"application/json; charset=latin1", `{"label":"ok"}`, 415, "unsupported_media_type"},
		{"application/json", `{"label":"ok","extra":1}`, 400, "invalid_json"},
		{"application/json", `{"label":"ok","\u006cabel":"duplicate"}`, 400, "invalid_json"},
		{"application/json", `{"label":"ok"} {}`, 400, "invalid_json"},
		{"application/json", `null`, 400, "invalid_json"},
		{"application/json", `{"Label":"ok"}`, 400, "invalid_json"},
		{"application/json", `{"label":"\ud800"}`, 400, "invalid_json"},
		{"application/json", `{"label":"` + strings.Repeat("x", 65) + `"}`, 413, "body_too_large"},
	} {
		r := httptest.NewRequest(http.MethodPost, "/fixture", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.media)
		rec := httptest.NewRecorder()
		s.http.Handler.ServeHTTP(rec, r)
		assertHTTP(t, rec.Result(), tc.want, tc.code)
	}
}
