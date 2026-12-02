package documents

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestSchemaValidatesLocalRefsAndExactNumbers(t *testing.T) {
	schema, err := CompileSchema([]byte(`{
		"$schema":"https://json-schema.org/draft/2020-12/schema",
		"$id":"https://example.invalid/spec",
		"$defs":{"number":{"const":9007199254740993}},
		"type":"object",
		"required":["value","email"],
		"additionalProperties":false,
		"properties":{
			"value":{"$ref":"#/$defs/number"},
			"email":{"type":"string","format":"email"}
		}
	}`))
	check(t, err)
	result, err := schema.Validate([]byte(`{"value":9007199254740993,"email":"mail@example.net"}`))
	check(t, err)
	if !result.Valid || len(result.Issues) != 0 || result.Truncated {
		t.Fatalf("valid schema result = %+v", result)
	}
	result, err = schema.Validate([]byte(`{"value":9007199254740992,"email":"bad email"}`))
	check(t, err)
	if result.Valid || len(result.Issues) != 2 || result.Truncated {
		t.Fatalf("invalid schema result = %+v", result)
	}
	seen := map[Violation]bool{}
	for _, issue := range result.Issues {
		seen[issue] = true
	}
	for _, issue := range []Violation{{InstancePath: "/value", KeywordPath: "/const"}, {InstancePath: "/email", KeywordPath: "/format"}} {
		if !seen[issue] {
			t.Errorf("missing violation %+v in %+v", issue, result)
		}
	}
	_, err = schema.Validate([]byte(`{"value":1,"val\u0075e":2}`))
	status(t, err, fastdb.InvalidArgument)
}

func TestSchemaDoesNotLoadExternalResources(t *testing.T) {
	var called atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		_, _ = fmt.Fprint(w, `{"type":"object"}`)
	}))
	defer srv.Close()
	fixture := filepath.Join(t.TempDir(), "schema.json")
	check(t, os.WriteFile(fixture, []byte(`{"type":"object"}`), 0600))
	fileURL := (&url.URL{Scheme: "file", Path: fixture}).String()
	for _, external := range []string{srv.URL + "/schema", fileURL} {
		data, err := json.Marshal(map[string]any{
			"type":       "object",
			"properties": map[string]any{"nested": map[string]string{"$ref": external}},
		})
		check(t, err)
		_, err = CompileSchema(data)
		status(t, err, fastdb.InvalidArgument)
	}
	if called.Load() != 0 {
		t.Fatalf("compiler sent %d HTTP requests", called.Load())
	}
}

func TestSchemaRejectsMalformedAndUnsupportedInput(t *testing.T) {
	for _, source := range []string{
		`{"$schema":"http://json-schema.org/draft-07/schema#"}`,
		`{"type":"bogus"}`,
		`{"properties":{"f":{"type":"string","t\u0079pe":"object"}}}`,
		`{"$ref":"#/$defs/absent"}`,
		`[]`, `false null`, "\u00a0true",
	} {
		_, err := CompileSchema([]byte(source))
		status(t, err, fastdb.InvalidArgument)
	}
	_, err := CompileSchema([]byte(strings.Repeat(" ", (1<<16)+1)))
	status(t, err, fastdb.LimitExceeded)
	for _, valid := range []bool{true, false} {
		schema, err := CompileSchema(fmt.Append(nil, valid))
		check(t, err)
		result, err := schema.Validate([]byte(`{"array":[]}`))
		check(t, err)
		if result.Valid != valid {
			t.Fatalf("boolean %v gave %+v", valid, result)
		}
	}
}

func TestSchemaDryRunBoundsDiagnosticsAndEscapesPointers(t *testing.T) {
	schema, err := CompileSchema([]byte(`{"properties":{"a/b~c":{"type":"array","items":{"type":"string"}}}}`))
	check(t, err)
	input := []byte(`{"a/b~c":[` + strings.Repeat("1,", 39) + "1]}")
	report, err := schema.Validate(input)
	check(t, err)
	if report.Valid || !report.Truncated || len(report.Issues) != 32 ||
		report.Issues[0] != (Violation{InstancePath: "/a~1b~0c/0", KeywordPath: "/type"}) {
		t.Fatalf("bounded report = %+v", report)
	}
	_, err = schema.Validate([]byte(strings.Repeat(" ", (1<<20)+1)))
	status(t, err, fastdb.LimitExceeded)
}
