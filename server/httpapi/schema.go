//go:build linux

package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/documents"
)

var schemaModes = [...]string{"schemaless", "strict", "warn"}

type schemaInput struct {
	Mode   string          `json:"mode"`
	Schema json.RawMessage `json:"schema"`
}

func (input schemaInput) spec() (documents.SchemaSpec, error) {
	for mode, name := range schemaModes {
		if name == input.Mode {
			return documents.SchemaSpec{Mode: documents.SchemaMode(mode), JSON: input.Schema}, nil
		}
	}
	return documents.SchemaSpec{}, fastdb.InvalidArgument
}

type schemaResponse struct {
	Mode    string          `json:"mode"`
	Version string          `json:"version"`
	Schema  json.RawMessage `json:"schema,omitempty"`
}

func schemaDetails(policy documents.SchemaVersion) schemaResponse {
	return schemaResponse{Mode: schemaModes[policy.Mode], Version: decimal(policy.Version), Schema: policy.JSON}
}

type validationResponse struct {
	Valid      bool                `json:"valid"`
	Violations []documentViolation `json:"violations"`
	Truncated  bool                `json:"truncated,omitempty"`
}

func validationDetails(validation documents.Validation) validationResponse {
	issues, truncated := documentViolations(validation.Issues, validation.Truncated)
	return validationResponse{Valid: validation.Valid, Violations: issues, Truncated: truncated}
}

type compatibilityExample struct {
	ID         string             `json:"id"`
	Validation validationResponse `json:"validation"`
}

type compatibilityResponse struct {
	SnapshotRevision string                 `json:"snapshot_revision"`
	Checked          uint                   `json:"checked"`
	Invalid          uint                   `json:"invalid"`
	Examples         []compatibilityExample `json:"examples"`
}

func compatibilityDetails(report documents.Compatibility) compatibilityResponse {
	output := compatibilityResponse{
		SnapshotRevision: decimal(report.SnapshotRevision), Checked: report.Checked, Invalid: report.Invalid,
		Examples: make([]compatibilityExample, 0, len(report.Examples)),
	}
	for _, example := range report.Examples {
		output.Examples = append(output.Examples, compatibilityExample{
			ID: example.ID, Validation: validationDetails(example.Validation),
		})
	}
	return output
}

func (s *Server) schema(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.getSchema(w, r)
	case http.MethodPut:
		s.putSchema(w, r)
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET, HEAD or PUT")
	}
}

func schemaVersionQuery(r *http.Request) (uint64, error) {
	if hasBody(r) {
		return 0, fastdb.InvalidArgument
	}
	if !hasQuery(r) {
		return 0, nil
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	values := query["version"]
	if err != nil || len(query) != 1 || len(values) != 1 {
		return 0, fastdb.InvalidArgument
	}
	version, err := parseDecimal(values[0])
	if err != nil || version == 0 {
		return 0, fastdb.InvalidArgument
	}
	return version, nil
}

func (s *Server) getSchema(w http.ResponseWriter, r *http.Request) {
	version, err := schemaVersionQuery(r)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	collection := r.PathValue("collection")
	var policy documents.SchemaVersion
	var identity string
	err = s.withDocuments(r, func(store *documents.Store, incarnation string) error {
		identity = incarnation
		var err error
		if version == 0 {
			policy, err = store.GetSchema(collection)
		} else {
			policy, err = store.SchemaAt(collection, version)
		}
		return err
	})
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	w.Header().Set(databaseIncarnationHeader, identity)
	writeJSON(w, r, http.StatusOK, schemaDetails(policy))
}

func (s *Server) putSchema(w http.ResponseWriter, r *http.Request) {
	var input struct {
		schemaInput
		ExpectedVersion    string  `json:"expected_version"`
		AllowIncompatible  bool    `json:"allow_incompatible"`
		ExpectedCollection *string `json:"expected_collection_id"`
		ExpectedSnapshot   *string `json:"expected_snapshot_revision"`
	}
	if err := s.decodeAction(w, r, &input); err != nil {
		writeAPIError(w, r, err)
		return
	}
	spec, err := input.spec()
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	expected, err := parseDecimal(input.ExpectedVersion)
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	options := documents.SchemaChangeOptions{AllowIncompatible: input.AllowIncompatible}
	if input.ExpectedCollection != nil {
		id, err := parseCollectionID(*input.ExpectedCollection)
		if err != nil {
			writeAPIError(w, r, err)
			return
		}
		options.ExpectedCollection = &id
	}
	if input.ExpectedSnapshot != nil {
		revision, err := parseDecimal(*input.ExpectedSnapshot)
		if err != nil {
			writeAPIError(w, r, err)
			return
		}
		options.ExpectedSnapshot = &revision
	}
	var policy documents.SchemaVersion
	var report documents.Compatibility
	var identity string
	err = s.withDocuments(r, func(store *documents.Store, incarnation string) error {
		identity = incarnation
		var err error
		policy, report, err = store.SetSchema(r.PathValue("collection"), expected, spec, options)
		return err
	})
	if errors.Is(err, documents.ErrIncompatibleSchema) {
		type schemaConflict struct {
			responseError
			Compatibility compatibilityResponse `json:"compatibility"`
		}
		writeJSON(w, r, http.StatusConflict, struct {
			Error schemaConflict `json:"error"`
		}{Error: schemaConflict{
			responseError: responseError{Code: "incompatible_schema", Message: "existing documents violate the proposed schema"},
			Compatibility: compatibilityDetails(report),
		}})
		return
	}
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	w.Header().Set(databaseIncarnationHeader, identity)
	writeJSON(w, r, http.StatusOK, struct {
		schemaResponse
		Compatibility compatibilityResponse `json:"compatibility"`
	}{schemaResponse: schemaDetails(policy), Compatibility: compatibilityDetails(report)})
}

func (s *Server) validateSchema(w http.ResponseWriter, r *http.Request) {
	input, ok := s.readCollectionPost(w, r)
	if !ok {
		return
	}
	var validation documents.Validation
	if err := s.withDocuments(r, func(store *documents.Store, _ string) error {
		result, err := store.ValidateSchema(r.PathValue("collection"), input)
		validation = result
		return err
	}); err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, validationDetails(validation))
}

func (s *Server) schemaCompatibility(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	var input schemaInput
	if err := s.decodeAction(w, r, &input); err != nil {
		writeAPIError(w, r, err)
		return
	}
	spec, err := input.spec()
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	var report documents.Compatibility
	if err := s.withDocuments(r, func(store *documents.Store, _ string) error {
		result, err := store.CheckCompatibility(r.PathValue("collection"), spec)
		report = result
		return err
	}); err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, compatibilityDetails(report))
}
