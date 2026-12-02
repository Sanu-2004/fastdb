package documents

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

const (
	draft2020URL  = "https://json-schema.org/draft/2020-12/schema"
	schemaSource  = "https://fastdb.invalid/collection-schema.json"
	maxSchemaSize = 1 << 16
	maxViolations = 32
)

// Schema is a compiled Draft 2020-12 validator for dry runs.
type Schema struct {
	compiled *jsonschema.Schema
}

// Violation identifies a failing instance location and validation keyword.
// Both paths use JSON Pointer syntax.
type Violation struct {
	InstancePath string
	KeywordPath  string
}

// Validation is the result of checking a valid JSON document against a schema.
type Validation struct {
	Valid     bool
	Issues    []Violation
	Truncated bool
}

type embeddedOnlyLoader struct{}

func (embeddedOnlyLoader) Load(string) (any, error) {
	return nil, errors.New("external schema resource loading is disabled")
}

// CompileSchema compiles one JSON Schema object or boolean. References can
// resolve locally and compilation cannot fetch filesystem or network resources.
func CompileSchema(input []byte) (*Schema, error) {
	if len(input) > maxSchemaSize {
		return nil, fastdb.LimitExceeded
	}
	raw := bytes.Trim(input, " \t\r\n")
	var source any
	switch string(raw) {
	case "true":
		source = true
	case "false":
		source = false
	default:
		object, err := decodeObject(input)
		if err != nil {
			return nil, err
		}
		if rawDraft, exists := object["$schema"]; exists {
			draft, ok := rawDraft.(string)
			if !ok || draft != draft2020URL {
				return nil, fastdb.InvalidArgument
			}
		}
		source = object
	}

	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.UseLoader(embeddedOnlyLoader{})
	compiler.AssertFormat()
	if err := compiler.AddResource(schemaSource, source); err != nil {
		return nil, fmt.Errorf("%w: register schema: %v", fastdb.InvalidArgument, err)
	}
	compiled, err := compiler.Compile(schemaSource)
	if err != nil {
		return nil, fmt.Errorf("%w: compile schema: %v", fastdb.InvalidArgument, err)
	}
	return &Schema{compiled: compiled}, nil
}

// Validate dry-runs the schema against a JSON object without reading or
// writing a database. A schema mismatch returns diagnostics with no Go error.
func (s *Schema) Validate(input []byte) (Validation, error) {
	if s == nil || s.compiled == nil {
		return Validation{}, fastdb.InvalidArgument
	}
	if len(input) > maxDocumentBytes {
		return Validation{}, fastdb.LimitExceeded
	}
	object, err := decodeObject(input)
	if err != nil {
		return Validation{}, err
	}
	return s.validateObject(object)
}

func (s *Schema) validateObject(object map[string]any) (Validation, error) {
	err := s.compiled.Validate(object)
	if err == nil {
		return Validation{Valid: true}, nil
	}
	var mismatch *jsonschema.ValidationError
	if !errors.As(err, &mismatch) {
		return Validation{}, err
	}
	var result Validation
	collectViolations(mismatch, &result)
	return result, nil
}

func collectViolations(node *jsonschema.ValidationError, result *Validation) {
	if len(result.Issues) == maxViolations {
		result.Truncated = true
		return
	}
	if len(node.Causes) == 0 {
		result.Issues = append(result.Issues, Violation{
			InstancePath: jsonPointer(node.InstanceLocation),
			KeywordPath:  jsonPointer(node.ErrorKind.KeywordPath()),
		})
		return
	}
	for _, cause := range node.Causes {
		collectViolations(cause, result)
		if result.Truncated {
			return
		}
	}
}

var pointerEscapes = strings.NewReplacer("~", "~0", "/", "~1")

func jsonPointer(tokens []string) string {
	var b strings.Builder
	for _, token := range tokens {
		b.WriteByte('/')
		b.WriteString(pointerEscapes.Replace(token))
	}
	return b.String()
}
