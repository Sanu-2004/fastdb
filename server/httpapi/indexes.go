//go:build linux

package httpapi

import (
	"context"
	"net/http"
	"strings"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
	"github.com/Sanu-2004/fastdb/server/documents"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

type indexResponse struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Fields []documentOrder `json:"fields"`
	Unique bool            `json:"unique"`
}

type indexJob struct {
	spec         documents.IndexSpec
	collectionID namespace.CollectionID
	target       scopedRevision
}

func indexDetails(incarnation string, entry documents.Index) indexResponse {
	return indexResponse{
		ID: incarnationRevision(incarnation, entry.ID), Name: entry.Name,
		Fields: orderDetails(entry.Fields), Unique: entry.Unique,
	}
}

func (s *Server) indexes(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.listIndexes(w, r)
	case http.MethodPost:
		s.createIndex(w, r)
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET, HEAD or POST")
	}
}

func (s *Server) listIndexes(w http.ResponseWriter, r *http.Request) {
	if hasBody(r) || hasQuery(r) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	var result []indexResponse
	var identity string
	err := s.withDocuments(r, func(store *documents.Store, incarnation string) error {
		identity = incarnation
		indexes, err := store.ListIndexes(r.PathValue("collection"))
		if err != nil {
			return err
		}
		result = make([]indexResponse, 0, len(indexes))
		for _, entry := range indexes {
			result = append(result, indexDetails(incarnation, entry))
		}
		return nil
	})
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	w.Header().Set(databaseIncarnationHeader, identity)
	writeJSON(w, r, http.StatusOK, struct {
		Indexes []indexResponse `json:"indexes"`
	}{Indexes: result})
}

func (s *Server) createIndex(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name   string          `json:"name"`
		Fields []documentOrder `json:"fields"`
		Unique bool            `json:"unique"`
	}
	if err := s.decodeAction(w, r, &input); err != nil {
		writeAPIError(w, r, err)
		return
	}
	if len(input.Fields) > 4 {
		writeAPIError(w, r, fastdb.LimitExceeded)
		return
	}
	spec := documents.IndexSpec{Name: input.Name, Unique: input.Unique}
	for _, field := range input.Fields {
		spec.Fields = append(spec.Fields, documents.QueryOrder(field))
	}
	if r.Header.Get("Prefer") == "respond-async" {
		if err := documents.ValidateIndexSpec(spec); err != nil {
			writeAPIError(w, r, err)
			return
		}
		s.submitIndexJob(w, r, "create_index", indexJob{spec: spec})
		return
	}
	var result indexResponse
	err := s.withDocuments(r, func(store *documents.Store, incarnation string) error {
		index, err := store.CreateIndex(r.Context(), r.PathValue("collection"), spec)
		result = indexDetails(incarnation, index)
		return err
	})
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeIndex(w, r, http.StatusCreated, result)
}

func writeIndex(w http.ResponseWriter, r *http.Request, status int, index indexResponse) {
	w.Header().Set("Location", "/api/v1/databases/"+r.PathValue("db")+"/collections/"+
		r.PathValue("collection")+"/indexes/"+index.ID)
	writeJSON(w, r, status, index)
}

func (s *Server) dropIndex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		w.Header().Set("Allow", "DELETE")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use DELETE")
		return
	}
	s.editIndex(w, r, false)
}

func (s *Server) rebuildIndex(w http.ResponseWriter, r *http.Request) {
	if requirePost(w, r) {
		s.editIndex(w, r, true)
	}
}

func (s *Server) editIndex(w http.ResponseWriter, r *http.Request, rebuild bool) {
	raw := r.PathValue("index")
	suffix := "/" + raw
	if rebuild {
		suffix += "/rebuild"
	}
	if hasQuery(r) || hasBody(r) || !strings.HasSuffix(r.URL.EscapedPath(), suffix) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	target, err := parseScopedRevision(raw)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	if rebuild && r.Header.Get("Prefer") == "respond-async" {
		s.submitIndexJob(w, r, "rebuild_index", indexJob{target: target})
		return
	}
	var result indexResponse
	err = s.withDocuments(r, func(store *documents.Store, incarnation string) error {
		if target.incarnation != incarnation {
			return fastdb.Conflict
		}
		collection := r.PathValue("collection")
		if !rebuild {
			return store.DropIndexByID(r.Context(), collection, target.revision)
		}
		index, err := store.RebuildIndexByID(r.Context(), collection, target.revision)
		result = indexDetails(incarnation, index)
		return err
	})
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	if rebuild {
		writeIndex(w, r, http.StatusOK, result)
		return
	}
	writeNoContent(w)
}

func (s *Server) submitIndexJob(w http.ResponseWriter, r *http.Request, operation string, task indexJob) {
	name := r.PathValue("db")
	entry, err := s.registry.Lookup(name)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	collection := r.PathValue("collection")
	err = s.withDatabaseIncarnation(r, func(db *fastdb.DB, incarnation string) error {
		if task.target.incarnation != "" && incarnation != task.target.incarnation {
			return fastdb.Conflict
		}
		catalog, err := collections.Open(db)
		if err != nil {
			return err
		}
		current, err := catalog.Get(collection)
		if err != nil {
			return err
		}
		headers := r.Header.Values("FastDB-Collection-ID")
		if len(headers) > 1 {
			return fastdb.InvalidArgument
		}
		if len(headers) == 1 {
			expected, err := parseCollectionID(headers[0])
			if err != nil {
				return err
			}
			if expected != current.ID {
				return fastdb.Conflict
			}
		}
		task.collectionID, task.target.incarnation = current.ID, incarnation
		return nil
	})
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	s.submitJob(w, r, maintenanceJob{Database: name, Collection: collection, Operation: operation,
		databaseID: entry.ID, submitter: principal(r), index: task})
}

func executeIndexJob(db *fastdb.DB, incarnation string, job maintenanceJob) (string, error) {
	task := job.index
	if incarnation != task.target.incarnation {
		return "", fastdb.Conflict
	}
	store, err := documents.Open(db)
	if err != nil {
		return "", err
	}
	var index documents.Index
	if job.Operation == "create_index" {
		index, err = store.CreateIndexForCollection(context.Background(), job.Collection, task.collectionID, task.spec)
	} else {
		index, err = store.RebuildIndexByID(context.Background(), job.Collection, task.target.revision)
	}
	if err != nil {
		return "", err
	}
	return incarnationRevision(incarnation, index.ID), nil
}
