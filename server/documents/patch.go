package documents

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"slices"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const maxPatchOperations = 128

type patchOperation struct {
	name  string
	path  []string
	from  []string
	value any
}

// Patch applies a JSON Patch to a document at a nonzero expected revision.
// Changing operations commit together after schema validation. An empty
// patch or a patch containing only tests returns the current revision.
func (s *Store) Patch(collection, id string, expectedRevision uint64, input []byte) (Document, error) {
	if expectedRevision == fastdb.ExpectAbsent || !validID(id) {
		return Document{}, fastdb.InvalidArgument
	}
	if uint(len(input)) > s.docBytes {
		return Document{}, fastdb.LimitExceeded
	}
	operations, err := decodePatch(input)
	if err != nil {
		return Document{}, err
	}
	doc, err := s.Get(collection, id)
	if errors.Is(err, fastdb.NotFound) {
		return Document{}, fastdb.Conflict
	}
	if err != nil {
		return Document{}, err
	}
	if doc.Revision != expectedRevision {
		return Document{}, fastdb.Conflict
	}
	object, err := s.storedObject(doc.JSON, id)
	if err != nil {
		return Document{}, err
	}
	changed := false
	for index, op := range operations {
		if op.name == "test" {
			value, found := patchLookup(object, op.path)
			if !found || !patchEqual(value, op.value) {
				return Document{}, fmt.Errorf("patch operation %d: %w", index+1, fastdb.Conflict)
			}
			continue
		}
		object, err = s.applyPatchOperation(object, id, op)
		if err != nil {
			return Document{}, fmt.Errorf("patch operation %d: %w", index+1, err)
		}
		changed = true
	}
	if !changed {
		return doc, nil
	}
	return s.writeDocument(collection, id, expectedRevision, object)
}

func decodePatch(input []byte) ([]patchOperation, error) {
	decoder, err := strictJSONDecoder(input)
	if err != nil {
		return nil, err
	}
	token, err := decoder.Token()
	if err != nil || token != json.Delim('[') {
		return nil, fastdb.InvalidArgument
	}
	var operations []patchOperation
	for decoder.More() {
		if len(operations) == maxPatchOperations {
			return nil, fastdb.LimitExceeded
		}
		token, err := decoder.Token()
		if err != nil || token != json.Delim('{') {
			return nil, fastdb.InvalidArgument
		}
		// The operation wrapper does not consume the depth budget of its value.
		fields, err := readObject(decoder, 0)
		if err != nil {
			return nil, err
		}
		operation, err := parsePatchOperation(fields)
		if err != nil {
			return nil, fmt.Errorf("patch operation %d: %w", len(operations)+1, err)
		}
		operations = append(operations, operation)
	}
	token, err = decoder.Token()
	if err != nil || token != json.Delim(']') {
		return nil, fastdb.InvalidArgument
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fastdb.InvalidArgument
	}
	return operations, nil
}

func parsePatchOperation(fields map[string]any) (patchOperation, error) {
	name, _ := fields["op"].(string)
	path, err := patchPointer(fields["path"])
	if err != nil {
		return patchOperation{}, err
	}
	op := patchOperation{name: name, path: path}
	switch name {
	case "add", "replace", "test":
		value, present := fields["value"]
		if !present {
			return patchOperation{}, fastdb.InvalidArgument
		}
		op.value = value
	case "move", "copy":
		op.from, err = patchPointer(fields["from"])
		if err != nil {
			return patchOperation{}, err
		}
	case "remove":
	default:
		return patchOperation{}, fastdb.InvalidArgument
	}
	if name != "test" && protectedPatchPath(path) {
		return patchOperation{}, fastdb.InvalidArgument
	}
	if name == "move" && (protectedPatchPath(op.from) ||
		(len(op.from) < len(path) && slices.Equal(op.from, path[:len(op.from)]))) {
		return patchOperation{}, fastdb.InvalidArgument
	}
	return op, nil
}

func (s *Store) applyPatchOperation(object map[string]any, id string, op patchOperation) (map[string]any, error) {
	var root any = object
	if op.name == "move" || op.name == "copy" {
		value, found := patchLookup(root, op.from)
		if !found {
			return nil, fastdb.InvalidArgument
		}
		if op.name == "move" {
			if slices.Equal(op.from, op.path) {
				return object, nil
			}
			var err error
			root, err = patchChange(root, op.from, "remove", nil)
			if err != nil {
				return nil, err
			}
		} else {
			value = clonePatchValue(value)
		}
		op.name, op.value = "add", value
	}
	updated, err := patchChange(root, op.path, op.name, op.value)
	if err != nil {
		return nil, err
	}
	result, ok := updated.(map[string]any)
	if !ok {
		return nil, fastdb.InvalidArgument
	}
	if len(op.path) == 0 {
		if _, present := result["_rev"]; present {
			return nil, fastdb.InvalidArgument
		}
		if err := setDocumentID(result, id); err != nil {
			return nil, err
		}
	}
	// Revalidate each intermediate value before another copy can amplify it.
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return s.parseInput(encoded)
}

func clonePatchValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		clone := make(map[string]any, len(value))
		for key, member := range value {
			clone[key] = clonePatchValue(member)
		}
		return clone
	case []any:
		clone := make([]any, len(value))
		for i, element := range value {
			clone[i] = clonePatchValue(element)
		}
		return clone
	default:
		return value
	}
}

func patchEqual(a, b any) bool {
	switch a := a.(type) {
	case json.Number:
		b, ok := b.(json.Number)
		if !ok {
			return false
		}
		left, leftOK := new(big.Rat).SetString(string(a))
		right, rightOK := new(big.Rat).SetString(string(b))
		return leftOK && rightOK && left.Cmp(right) == 0
	case map[string]any:
		b, ok := b.(map[string]any)
		return ok && maps.EqualFunc(a, b, patchEqual)
	case []any:
		b, ok := b.([]any)
		return ok && slices.EqualFunc(a, b, patchEqual)
	default:
		// The strict decoder's remaining types are null, bool and string.
		return a == b
	}
}
