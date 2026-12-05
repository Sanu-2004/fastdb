//go:build linux

package httpapi

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

type maintenanceFixture struct {
	ID, Database, Operation, State string
	ErrorCode                      string `json:"error_code"`
	ResourceID                     string `json:"resource_id"`
}

func enqueueTestJob(t *testing.T, client *http.Client, endpoint, key string) maintenanceFixture {
	t.Helper()
	request, err := http.NewRequest("POST", endpoint, nil)
	check(t, err)
	request.Header.Set("Prefer", "respond-async")
	if key != "" {
		request.Header.Set("Authorization", "Bearer "+key)
	}
	response, err := client.Do(request)
	check(t, err)
	job := readResponse[maintenanceFixture](t, response, 202)
	if response.Header.Get("Location") != "/api/v1/jobs/"+job.ID ||
		response.Header.Get("Preference-Applied") != "respond-async" || len(job.ID) != 32 {
		t.Fatal("missing asynchronous job metadata")
	}
	return job
}

func awaitJob(t *testing.T, client *http.Client, endpoint, state, key string) maintenanceFixture {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		job := readResponse[maintenanceFixture](t, authRequest(t, client, "GET", endpoint, "", key), 200)
		if job.State == state {
			return job
		}
		select {
		case <-timer.C:
			t.Fatalf("job state = %q, wanted %q", job.State, state)
		case <-tick.C:
		}
	}
}

func TestMaintenanceJobsLimitCancelAndDrain(t *testing.T) {
	s, _ := openTestServer(t, 0)
	s.jobs = newMaintenanceQueue(1, 8)
	block, entered := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(block) })
	defer release()
	s.maintenanceAction = func(db *fastdb.DB, operation string) error {
		close(entered)
		<-block
		return db.Flush()
	}
	client, base, done := startTestServer(t, s)
	const db = "/api/v1/databases/store"
	readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+"/api/v1/databases", `{"name":"store","mode":"lsm"}`), 201)
	first := enqueueTestJob(t, client, base+db+"/flush", "")
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not start")
	}
	active := base + "/api/v1/jobs/" + first.ID
	awaitJob(t, client, active, "running", "")
	assertHTTP(t, sendJSON(t, client, "DELETE", active, ""), 409, "conflict")
	assertHTTP(t, sendJSON(t, client, "POST", base+db+"/close", ""), 503, "busy")
	queued := enqueueTestJob(t, client, base+db+"/compact", "")
	queuedURL := base + "/api/v1/jobs/" + queued.ID
	awaitJob(t, client, queuedURL, "queued", "")
	request, err := http.NewRequest("POST", base+db+"/compact", nil)
	check(t, err)
	request.Header.Set("Prefer", "respond-async")
	response, err := client.Do(request)
	check(t, err)
	assertHTTP(t, response, 503, "job_queue_full")
	assertBytes(t, sendJSON(t, client, "DELETE", queuedURL, ""), 204, nil)
	awaitJob(t, client, queuedURL, "canceled", "")
	waiting := enqueueTestJob(t, client, base+db+"/compact", "")
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	status(t, s.Shutdown(ctx), context.DeadlineExceeded)
	snapshot, err := s.jobs.lookup(waiting.ID)
	check(t, err)
	if snapshot.State != "canceled" {
		t.Fatalf("queued job during shutdown = %+v", snapshot)
	}
	release()
	check(t, s.Shutdown(context.Background()))
	check(t, <-done)
	snapshot, err = s.jobs.lookup(first.ID)
	check(t, err)
	if snapshot.State != "succeeded" {
		t.Fatalf("running job did not drain: %+v", snapshot)
	}
}

func TestMaintenanceJobAuthorizationAndRegistrationReuse(t *testing.T) {
	config, admin := authConfig(t)
	s, err := Open(config)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	block, entered := make(chan struct{}), make(chan struct{})
	defer closeUnlessClosed(block)
	s.maintenanceAction = func(db *fastdb.DB, operation string) error {
		if operation == "flush" {
			close(entered)
			<-block
		}
		return db.Flush()
	}
	client, base, _ := startTestServer(t, s)
	const dbs = "/api/v1/databases"
	const keyPath = "/api/v1/auth/keys"
	do := func(method, path, body, key string) *http.Response {
		return authRequest(t, client, method, base+path, body, key)
	}
	readResponse[apiDatabaseFixture](t, do("POST", dbs, `{"name":"working","mode":"lsm"}`, admin), 201)
	original := readResponse[apiDatabaseFixture](t, do("POST", dbs, `{"name":"target","mode":"lsm"}`, admin), 201)
	readResponse[apiDatabaseFixture](t, do("POST", dbs, `{"name":"revoked","mode":"lsm"}`, admin), 201)
	manager := readResponse[accessKeyFixture](t, do("POST", keyPath, `{"name":"manager"}`, admin), 201)
	reader := readResponse[accessKeyFixture](t, do("POST", keyPath, `{"name":"reader"}`, admin), 201)
	assign := func() {
		readResponse[struct{ Grants map[string]string }](t, do("PUT", dbs+"/target/permissions",
			`{"grants":{"`+manager.ID+`":"admin","`+reader.ID+`":"read"}}`, admin), 200)
	}
	assign()
	readResponse[struct{ Grants map[string]string }](t, do("PUT", dbs+"/revoked/permissions",
		`{"grants":{"`+manager.ID+`":"admin"}}`, admin), 200)
	_ = enqueueTestJob(t, client, base+dbs+"/working/flush", admin)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("queue worker did not block")
	}
	waiting := enqueueTestJob(t, client, base+dbs+"/target/compact", manager.Key)
	revoked := enqueueTestJob(t, client, base+dbs+"/revoked/compact", manager.Key)
	const jobs = "/api/v1/jobs/"
	assertHTTP(t, do("GET", jobs+waiting.ID, "", ""), 401, "unauthorized")
	assertHTTP(t, do("GET", jobs+waiting.ID, "", reader.Key), 403, "forbidden")
	assertHTTP(t, do("DELETE", jobs+waiting.ID, "", reader.Key), 403, "forbidden")
	awaitJob(t, client, base+jobs+waiting.ID, "queued", manager.Key)
	assertBytes(t, do("DELETE", dbs+"/target", `{"confirm_id":"`+original.ID+`"}`, admin), 204, nil)
	readResponse[apiDatabaseFixture](t, do("POST", dbs, `{"name":"target","mode":"lsm"}`, admin), 201)
	assign()
	readResponse[struct{ Grants map[string]string }](t, do("PUT", dbs+"/revoked/permissions", `{"grants":{}}`, admin), 200)
	assertHTTP(t, do("GET", jobs+waiting.ID, "", manager.Key), 403, "forbidden")
	closeUnlessClosed(block)
	failed := awaitJob(t, client, base+jobs+waiting.ID, "failed", admin)
	if failed.ErrorCode != "conflict" {
		t.Fatalf("old registration job = %+v", failed)
	}
	denied := awaitJob(t, client, base+jobs+revoked.ID, "failed", admin)
	if denied.ErrorCode != "forbidden" {
		t.Fatalf("queued job with revoked grant = %+v", denied)
	}
}

func closeUnlessClosed(channel chan struct{}) {
	select {
	case <-channel:
	default:
		close(channel)
	}
}

func TestMaintenanceJobPublishesNativeResult(t *testing.T) {
	s, _ := openTestServer(t, 0)
	client, base, _ := startTestServer(t, s)
	const root = "/api/v1/databases"
	readResponse[apiDatabaseFixture](t, sendJSON(t, client, "POST", base+root, `{"name":"store","mode":"lsm"}`), 201)
	db := base + root + "/store"
	assertBytes(t, octets(t, client, "PUT", db+"/kv/YQ", []byte("a")), 204, nil)
	job := enqueueTestJob(t, client, db+"/flush", "")
	awaitJob(t, client, base+"/api/v1/jobs/"+job.ID, "succeeded", "")
	catalog := readResponse[struct{ Files []struct{ Kind string } }](t, sendJSON(t, client, "GET", db+"/storage", ""), 200)
	for _, file := range catalog.Files {
		if file.Kind == "sstable" {
			return
		}
	}
	t.Fatalf("async flush did not publish an SSTable: %+v", catalog)
}

func TestVersionedTypedUpdateIdempotencyAcrossWALReopen(t *testing.T) {
	for _, mode := range []string{"lsm", "memory_persistent"} {
		t.Run(mode, func(t *testing.T) {
			s, root := openTestServer(t, 0)
			client, base, done := startTestServer(t, s)
			provisionDocuments(t, client, base, mode)
			_, original := readDocument(t, sendJSON(t, client, "POST", base+documentRoute, `{"_id":"order","n":1}`), 201)
			update := func(tag, key, input string) *http.Response {
				request, err := http.NewRequest("PATCH", base+documentPath("order"), strings.NewReader(input))
				check(t, err)
				request.Header.Set("Content-Type", "application/json")
				request.Header.Set("If-Match", tag)
				request.Header.Set("Idempotency-Key", key)
				response, err := client.Do(request)
				check(t, err)
				return response
			}
			const body = `{"update":{"$inc":{"/n":1}}}`
			var responses [2]*http.Response
			start := make(chan struct{})
			var calls sync.WaitGroup
			for i := range responses {
				calls.Go(func() {
					<-start
					responses[i] = update(original, "order-1", body)
				})
			}
			close(start)
			calls.Wait()
			if responses[0] == nil || responses[1] == nil {
				t.Fatal("update did not return both HTTP responses")
			}
			first, committed := readDocument(t, responses[0], 200)
			if string(first.Document["n"]) != "2" {
				t.Fatal("first update did not commit")
			}
			replay, replayTag := readDocument(t, responses[1], 200)
			if replayTag != committed || replay.Revision != first.Revision || string(replay.Document["n"]) != "2" {
				t.Fatal("retry did not return the original committed update")
			}
			assertHTTP(t, update(original, "order-1", `{"update":{"$inc":{"/n":9}}}`), 409, "idempotency_conflict")
			assertHTTP(t, update(committed, "bad key", body), 400, "invalid_argument")
			request, err := http.NewRequest("POST", base+documentRoute, strings.NewReader(`{"_id":"no"}`))
			check(t, err)
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Idempotency-Key", "insert")
			response, err := client.Do(request)
			check(t, err)
			assertHTTP(t, response, 400, "idempotency_unsupported")
			_, newer := readDocument(t, documentRequest(t, client, "PATCH", base+documentPath("order"), body, "application/json", committed), 200)
			check(t, s.Shutdown(context.Background()))
			check(t, <-done)
			reopened, err := Open(Config{DataRoot: root, ListenAddress: "127.0.0.1:0", LocalDevelopment: true})
			check(t, err)
			t.Cleanup(func() { check(t, reopened.Shutdown(context.Background())) })
			client, base, _ = startTestServer(t, reopened)
			assertBytes(t, sendJSON(t, client, "POST", base+documentDB+"/open", ""), 204, nil)
			assertOnlyDocumentWAL(t, client, base)
			recovered, recoveredTag := readDocument(t, update(original, "order-1", body), 200)
			if recoveredTag != committed || string(recovered.Document["n"]) != "2" {
				t.Fatal("WAL recovery lost the original idempotent response")
			}
			current, currentTag := readDocument(t, sendJSON(t, client, "GET", base+documentPath("order"), ""), 200)
			if currentTag != newer || string(current.Document["n"]) != "3" {
				t.Fatal("replay mutated the current document")
			}
		})
	}
}
