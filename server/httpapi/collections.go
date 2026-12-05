//go:build linux

package httpapi

import (
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

const maxCollectionPage = 256

type collectionResponse struct {
	Name     string `json:"name"`
	ID       string `json:"id"`
	Revision string `json:"revision"`
}

func collectionDetails(entry collections.Entry) collectionResponse {
	return collectionResponse{
		Name: entry.Name, ID: hex.EncodeToString(entry.ID[:]), Revision: decimal(entry.Revision),
	}
}

func (s *Server) withCollections(r *http.Request, work func(*collections.Catalog) error) error {
	return s.withDatabase(r, func(db *fastdb.DB) error {
		catalog, err := collections.Open(db)
		if err != nil {
			return err
		}
		return work(catalog)
	})
}

func (s *Server) collections(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.listCollections(w, r)
	case http.MethodPost:
		s.createCollection(w, r)
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET, HEAD or POST")
	}
}

func (s *Server) createCollection(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name string `json:"name"`
	}
	if err := s.decodeAction(w, r, &input); err != nil {
		writeAPIError(w, r, err)
		return
	}
	var entry collections.Entry
	if err := s.withCollections(r, func(catalog *collections.Catalog) error {
		created, err := catalog.Create(input.Name)
		entry = created
		return err
	}); err != nil {
		writeAPIError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/databases/"+r.PathValue("db")+"/collections/"+entry.Name)
	writeJSON(w, r, http.StatusCreated, collectionDetails(entry))
}

func collectionListQuery(r *http.Request) (string, uint, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || r.URL.ForceQuery {
		return "", 0, fastdb.InvalidArgument
	}
	limit := uint(64)
	var after string
	for key, values := range query {
		if len(values) != 1 {
			return "", 0, fastdb.InvalidArgument
		}
		switch key {
		case "after":
			after = values[0]
		case "limit":
			count, err := parseDecimal(values[0])
			if err != nil || count == 0 || count > maxCollectionPage {
				return "", 0, fastdb.InvalidArgument
			}
			limit = uint(count)
		default:
			return "", 0, fastdb.InvalidArgument
		}
	}
	return after, limit, nil
}

func (s *Server) listCollections(w http.ResponseWriter, r *http.Request) {
	if hasBody(r) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	after, limit, err := collectionListQuery(r)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	var page collections.Page
	if err := s.withCollections(r, func(catalog *collections.Catalog) error {
		current, err := catalog.List(after, limit)
		page = current
		return err
	}); err != nil {
		writeAPIError(w, r, err)
		return
	}
	output := struct {
		Collections []collectionResponse `json:"collections"`
		More        bool                 `json:"more"`
		NextAfter   string               `json:"next_after,omitempty"`
	}{Collections: make([]collectionResponse, 0, len(page.Entries)), More: page.More}
	for _, entry := range page.Entries {
		output.Collections = append(output.Collections, collectionDetails(entry))
	}
	if page.More {
		output.NextAfter = page.Entries[len(page.Entries)-1].Name
	}
	writeJSON(w, r, http.StatusOK, output)
}

func (s *Server) collection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodDelete:
	default:
		w.Header().Set("Allow", "GET, HEAD, DELETE")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET, HEAD or DELETE")
		return
	}
	name := r.PathValue("collection")
	if !strings.HasSuffix(r.URL.EscapedPath(), "/"+name) ||
		hasQuery(r) || (r.Method != http.MethodDelete && hasBody(r)) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	if r.Method == http.MethodDelete {
		s.dropCollection(w, r, name)
		return
	}
	var entry collections.Entry
	if err := s.withCollections(r, func(catalog *collections.Catalog) error {
		current, err := catalog.Get(name)
		entry = current
		return err
	}); err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, collectionDetails(entry))
}

func (s *Server) dropCollection(w http.ResponseWriter, r *http.Request, name string) {
	var input struct {
		ConfirmID string `json:"confirm_id"`
	}
	if err := s.decodeJSON(w, r, &input); err != nil {
		writeAPIError(w, r, err)
		return
	}
	id, err := parseCollectionID(input.ConfirmID)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	if err := s.withCollections(r, func(catalog *collections.Catalog) error {
		return catalog.Drop(name, id)
	}); err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeNoContent(w)
}

func parseCollectionID(value string) (namespace.CollectionID, error) {
	var id namespace.CollectionID
	if len(value) != hex.EncodedLen(len(id)) {
		return id, fastdb.InvalidArgument
	}
	_, err := hex.Decode(id[:], []byte(value))
	if err != nil || id == (namespace.CollectionID{}) || hex.EncodeToString(id[:]) != value {
		return id, fastdb.InvalidArgument
	}
	return id, nil
}
