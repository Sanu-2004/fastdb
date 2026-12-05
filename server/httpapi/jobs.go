//go:build linux

package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/registry"
)

const (
	maintenanceQueueCapacity = 16
	maintenanceHistoryLimit  = 128
	maintenanceRetention     = 10 * time.Minute
)

var queueFull = &apiError{503, "job_queue_full", "the maintenance queue or history is full"}

type maintenanceJob struct {
	ID         string     `json:"id"`
	Database   string     `json:"database"`
	Collection string     `json:"collection,omitempty"`
	Operation  string     `json:"operation"`
	State      string     `json:"state"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	ErrorCode  string     `json:"error_code,omitempty"`
	ResourceID string     `json:"resource_id,omitempty"`

	databaseID string
	backupID   string
	submitter  requestPrincipal
	index      indexJob
}

type maintenanceQueue struct {
	mu                sync.Mutex
	jobs              map[string]*maintenanceJob
	pending           []*maintenanceJob
	capacity, history int
	wake              chan struct{}
	done              chan struct{}
	started, stopped  bool
}

func newMaintenanceQueue(capacity, history int) *maintenanceQueue {
	return &maintenanceQueue{
		jobs: make(map[string]*maintenanceJob), capacity: capacity, history: history,
		wake: make(chan struct{}, 1), done: make(chan struct{}),
	}
}

func (q *maintenanceQueue) start(execute func(maintenanceJob) (string, error)) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.started || q.stopped {
		return
	}
	q.started = true
	go q.run(execute)
}

func (q *maintenanceQueue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *maintenanceQueue) prune(now time.Time) {
	for id, job := range q.jobs {
		if job.FinishedAt != nil && now.Sub(*job.FinishedAt) >= maintenanceRetention {
			delete(q.jobs, id)
		}
	}
}

func (q *maintenanceQueue) submit(pending maintenanceJob) (maintenanceJob, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.started || q.stopped {
		return maintenanceJob{}, fastdb.Closed
	}
	now := time.Now()
	q.prune(now)
	if len(q.pending) == q.capacity || len(q.jobs) == q.history {
		return maintenanceJob{}, queueFull
	}
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return maintenanceJob{}, err
	}
	id := hex.EncodeToString(bytes[:])
	if q.jobs[id] != nil {
		return maintenanceJob{}, fastdb.Conflict
	}
	job := &pending
	job.ID, job.State, job.CreatedAt = id, "queued", now
	q.jobs[id] = job
	q.pending = append(q.pending, job)
	q.signal()
	return *job, nil
}

func (q *maintenanceQueue) lookup(id string) (maintenanceJob, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.prune(time.Now())
	if job := q.jobs[id]; job != nil {
		return *job, nil
	}
	return maintenanceJob{}, fastdb.NotFound
}

func (q *maintenanceQueue) cancel(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	job := q.jobs[id]
	if job == nil {
		return fastdb.NotFound
	}
	if job.State != "queued" {
		return fastdb.Conflict
	}
	pos := slices.Index(q.pending, job)
	q.pending = slices.Delete(q.pending, pos, pos+1)
	now := time.Now()
	job.State, job.FinishedAt = "canceled", &now
	return nil
}

func (q *maintenanceQueue) stop() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopped {
		return
	}
	q.stopped = true
	now := time.Now()
	for _, job := range q.pending {
		job.State, job.FinishedAt = "canceled", &now
	}
	q.pending = nil
	if q.started {
		q.signal()
	} else {
		close(q.done)
	}
}

func (q *maintenanceQueue) next() (*maintenanceJob, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopped {
		return nil, false
	}
	if len(q.pending) == 0 {
		return nil, true
	}
	job := q.pending[0]
	q.pending[0] = nil
	q.pending = q.pending[1:]
	now := time.Now()
	job.State, job.StartedAt = "running", &now
	return job, true
}

func (q *maintenanceQueue) run(execute func(maintenanceJob) (string, error)) {
	defer close(q.done)
	for range q.wake {
		for {
			job, running := q.next()
			if !running {
				return
			}
			if job == nil {
				break
			}
			resource, err := execute(*job)
			now := time.Now()
			q.mu.Lock()
			job.FinishedAt = &now
			job.State = "succeeded"
			if err != nil {
				job.State, job.ErrorCode = "failed", resolveAPIError(err).code
			} else {
				job.ResourceID = resource
			}
			q.mu.Unlock()
		}
	}
}

func (s *Server) jobAccess(job maintenanceJob, actor requestPrincipal) (func(), error) {
	if actor.serverAdmin {
		return func() {}, nil
	}
	if job.Operation == "restore" {
		return nil, registry.ErrAccessDenied
	}
	release, err := s.registry.PinAccess(job.Database, actor.keyID, registry.Admin)
	if err != nil {
		return nil, err
	}
	entry, err := s.registry.Lookup(job.Database)
	if err != nil || entry.ID != job.databaseID {
		release()
		if err != nil {
			return nil, err
		}
		return nil, registry.ErrAccessDenied
	}
	return release, nil
}

func (s *Server) executeJob(job maintenanceJob) (string, error) {
	if job.Operation == "restore" {
		if !job.submitter.serverAdmin {
			return "", registry.ErrAccessDenied
		}
		entry, err := s.registry.RestoreBackup(context.Background(), job.backupID, job.Database)
		return entry.ID, err
	}
	entry, err := s.registry.Lookup(job.Database)
	if errors.Is(err, fastdb.NotFound) || (err == nil && entry.ID != job.databaseID) {
		return "", fastdb.Conflict
	}
	if err != nil {
		return "", err
	}
	release, err := s.jobAccess(job, job.submitter)
	if err != nil {
		return "", err
	}
	defer release()
	if job.Operation == "backup" {
		info, err := s.registry.CreateBackup(context.Background(), job.Database, job.databaseID)
		return info.ID, err
	}
	lease, err := s.registry.AcquireByID(job.Database, job.databaseID)
	if err != nil {
		return "", err
	}
	defer lease.Release()
	if job.Operation == "create_index" || job.Operation == "rebuild_index" {
		var resource string
		err := lease.WithDB(func(db *fastdb.DB) error {
			var err error
			resource, err = executeIndexJob(db, lease.IncarnationID(), job)
			return err
		})
		return resource, err
	}
	return "", lease.WithDB(func(db *fastdb.DB) error { return s.maintenanceAction(db, job.Operation) })
}

func (s *Server) maintenanceJob(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodDelete:
	default:
		w.Header().Set("Allow", "GET, HEAD, DELETE")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET, HEAD or DELETE")
		return
	}
	id := r.PathValue("job")
	if hasQuery(r) || hasBody(r) || !registry.ValidID(id) || !strings.HasSuffix(r.URL.EscapedPath(), "/"+id) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	if err := r.Context().Err(); err != nil {
		writeAPIError(w, r, err)
		return
	}
	job, err := s.jobs.lookup(id)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	release, err := s.jobAccess(job, principal(r))
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	defer release()
	if r.Method == http.MethodDelete {
		if err := s.jobs.cancel(id); err != nil {
			writeAPIError(w, r, err)
			return
		}
		writeNoContent(w)
		return
	}
	writeJSON(w, r, http.StatusOK, job)
}
