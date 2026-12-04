//go:build linux

package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestRequestRateAdmissionRejectsWritesBeforeDispatch(t *testing.T) {
	s, err := Open(Config{DataRoot: privateRoot(t), LocalDevelopment: true,
		ListenAddress: "127.0.0.1:0", RequestsPerSecond: 2, RequestBurst: 2})
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	if s.requestRate == nil {
		t.Fatal("configured rate limiter was not installed")
	}
	now := time.Unix(1000, 0)
	s.requestRate = newRequestLimiter(2, 2, func() time.Time { return now })
	const route = "/api/v1/databases"
	request := func(method, path, body string) *http.Response {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		s.http.Handler.ServeHTTP(w, r)
		return w.Result()
	}
	list := func() {
		t.Helper()
		readResponse[struct{ Databases []apiDatabaseFixture }](t, request("GET", route, ""), 200)
	}
	throttled := func(response *http.Response) {
		t.Helper()
		if response.Header.Get("Retry-After") != "1" {
			t.Fatalf("retry hint = %q", response.Header.Get("Retry-After"))
		}
		assertHTTP(t, response, 429, "rate_limited")
	}
	list()
	assertHTTP(t, request("GET", "/health", ""), 200, "")
	list()
	const create = `{"name":"limited","mode":"memory"}`
	throttled(request("POST", route, create))
	_, err = s.registry.Lookup("limited")
	status(t, err, fastdb.NotFound)
	assertHTTP(t, request("GET", "/health", ""), 200, "")

	now = now.Add(250 * time.Millisecond)
	throttled(request("POST", route, create))
	now = now.Add(250 * time.Millisecond)
	readResponse[apiDatabaseFixture](t, request("POST", route, create), 201)
	throttled(request("GET", route, ""))

	now = now.Add(30 * time.Second)
	list()
	list()
	throttled(request("GET", route, ""))
}

func TestRequestRateConcurrentAdmissionDoesNotOverspend(t *testing.T) {
	now := time.Unix(1000, 0)
	limiter := newRequestLimiter(3, 3, func() time.Time { return now })
	var admitted atomic.Int32
	var group sync.WaitGroup
	start := make(chan struct{})
	for range 20 {
		group.Go(func() {
			<-start
			if limiter.allow() {
				admitted.Add(1)
			}
		})
	}
	close(start)
	group.Wait()
	if got := admitted.Load(); got != 3 {
		t.Fatalf("simultaneous admissions = %d, want 3", got)
	}
}

func TestRequestRateConfiguration(t *testing.T) {
	base := Config{DataRoot: privateRoot(t), LocalDevelopment: true}
	got, err := ResolveConfig(base)
	check(t, err)
	if got.RequestBurst != 0 || got.RequestsPerSecond != 0 {
		t.Fatalf("unexpected default rate settings: %+v", got)
	}
	withRate := base
	withRate.RequestsPerSecond = 7
	got, err = ResolveConfig(withRate)
	check(t, err)
	if got.RequestBurst != 7 {
		t.Fatalf("rate without burst resolved to %d", got.RequestBurst)
	}
	for _, invalid := range [][2]int{{-1, 0}, {0, 1}, {2, -1}, {10001, 0}, {1, 10001}} {
		config := base
		config.RequestsPerSecond, config.RequestBurst = invalid[0], invalid[1]
		_, err := ResolveConfig(config)
		status(t, err, fastdb.InvalidArgument)
	}
}
