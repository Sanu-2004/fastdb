package documents

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
)

const (
	maxUpdateTerms    = 128
	maxUpdateAttempts = 32
)

// ErrConditionFailed means the predicate evaluated false. It wraps Conflict.
var ErrConditionFailed = fmt.Errorf("document condition failed: %w", fastdb.Conflict)

type typedEdit struct {
	name  string
	path  []string
	value any
}

// Update applies typed operators to the selected document. An expected
// revision of zero opts into bounded retries against the current document ID
// within the same collection incarnation. Each retry reevaluates conditions.
func (s *Store) Update(collection, id string, expectedRevision uint64, input []byte) (Document, error) {
	if !validID(id) {
		return Document{}, fastdb.InvalidArgument
	}
	edits, conditions, err := s.decodeUpdate(input)
	if err != nil {
		return Document{}, err
	}
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return Document{}, err
	}
	key, err := s.documentKey(entry, id)
	if err != nil {
		return Document{}, err
	}
	for range maxUpdateAttempts {
		object, revision, err := s.prepareTypedUpdate(entry, key, id, expectedRevision, edits, conditions)
		if err != nil {
			return Document{}, err
		}
		encoded, err := s.encodeDocument(object)
		if err != nil {
			return Document{}, err
		}
		result, err := s.writeDocumentAt(entry, key, id, revision, encoded, object)
		if expectedRevision != 0 || !errors.Is(err, fastdb.Conflict) {
			return result, err
		}
	}
	return Document{}, fastdb.Conflict
}

func (s *Store) prepareTypedUpdate(entry collections.Entry, key []byte, id string, expectedRevision uint64, edits []typedEdit, conditions []updateCondition) (map[string]any, uint64, error) {
	doc, object, err := s.readDocumentObject(entry, key, id)
	if errors.Is(err, fastdb.NotFound) && expectedRevision != 0 {
		return nil, 0, fastdb.Conflict
	}
	if err != nil {
		return nil, 0, err
	}
	if expectedRevision != 0 && doc.Revision != expectedRevision {
		return nil, 0, fastdb.Conflict
	}
	for _, condition := range conditions {
		if !condition.matches(object) {
			return nil, 0, ErrConditionFailed
		}
	}
	for _, edit := range edits {
		if err := edit.apply(object); err != nil {
			return nil, 0, fmt.Errorf("update %s: %w", edit.name, err)
		}
	}
	if !withinDocumentDepth(object, 1) {
		return nil, 0, fastdb.LimitExceeded
	}
	return object, doc.Revision, nil
}

func (s *Store) decodeUpdate(input []byte) ([]typedEdit, []updateCondition, error) {
	if uint(len(input)) > s.docBytes {
		return nil, nil, fastdb.LimitExceeded
	}
	request, err := decodeObject(input)
	if err != nil {
		return nil, nil, err
	}
	update, ok := request["update"].(map[string]any)
	rawConditions, hasConditions := request["condition"]
	if !ok || len(request) > 2 || (len(request) == 2 && !hasConditions) {
		return nil, nil, fastdb.InvalidArgument
	}
	edits, err := parseTypedEdits(update)
	if err != nil {
		return nil, nil, err
	}
	if !hasConditions {
		return edits, nil, nil
	}
	conditions, err := parseUpdateConditions(rawConditions, maxUpdateTerms-len(edits))
	return edits, conditions, err
}

func parseTypedEdits(update map[string]any) ([]typedEdit, error) {
	var edits []typedEdit
	for name, fields := range update {
		switch name {
		case "$set", "$unset", "$inc", "$push", "$pull", "$addToSet":
		default:
			return nil, fastdb.InvalidArgument
		}
		entries, ok := fields.(map[string]any)
		if !ok || len(entries) == 0 {
			return nil, fastdb.InvalidArgument
		}
		if len(entries) > maxUpdateTerms-len(edits) {
			return nil, fastdb.LimitExceeded
		}
		for target, value := range entries {
			path, err := patchPointer(target)
			if err != nil {
				return nil, err
			}
			if len(path) == 0 || protectedPatchPath(path) {
				return nil, fastdb.InvalidArgument
			}
			if name == "$inc" {
				if _, ok := value.(json.Number); !ok {
					return nil, fastdb.InvalidArgument
				}
			}
			if name == "$unset" && value != true {
				return nil, fastdb.InvalidArgument
			}
			edits = append(edits, typedEdit{name, path, value})
		}
	}
	if len(edits) == 0 {
		return nil, fastdb.InvalidArgument
	}
	slices.SortFunc(edits, func(a, b typedEdit) int { return slices.Compare(a.path, b.path) })
	for i := 1; i < len(edits); i++ {
		current, previous := edits[i].path, edits[i-1].path
		if len(previous) <= len(current) && slices.Equal(previous, current[:len(previous)]) {
			return nil, fastdb.InvalidArgument
		}
	}
	return edits, nil
}

func (edit typedEdit) apply(object map[string]any) error {
	last := len(edit.path) - 1
	parent, found := patchLookup(object, edit.path[:last])
	if !found {
		return fastdb.InvalidArgument
	}
	token := edit.path[last]
	switch parent := parent.(type) {
	case map[string]any:
		switch edit.name {
		case "$unset":
			delete(parent, token)
			return nil
		case "$pull":
			if _, exists := parent[token]; !exists {
				return nil
			}
		}
		current, exists := parent[token]
		value, err := edit.replacement(current, exists)
		if err != nil {
			return err
		}
		parent[token] = value
		return nil
	case []any:
		index, ok := patchIndex(token, len(parent), false)
		if !ok {
			return fastdb.InvalidArgument
		}
		value, err := edit.replacement(parent[index], true)
		if err != nil {
			return err
		}
		parent[index] = value
		return nil
	default:
		return fastdb.InvalidArgument
	}
}

func (edit typedEdit) replacement(value any, exists bool) (any, error) {
	switch edit.name {
	case "$set":
		return edit.value, nil
	case "$unset":
		return nil, nil
	case "$inc":
		delta := edit.value.(json.Number)
		if !exists {
			return delta, nil
		}
		number, ok := value.(json.Number)
		if !ok {
			return nil, fastdb.InvalidArgument
		}
		return addDecimal(number, delta)
	}
	array, ok := value.([]any)
	if exists && !ok {
		return nil, fastdb.InvalidArgument
	}
	switch edit.name {
	case "$pull":
		return slices.DeleteFunc(array, func(v any) bool { return patchEqual(v, edit.value) }), nil
	case "$addToSet":
		if slices.ContainsFunc(array, func(v any) bool { return patchEqual(v, edit.value) }) {
			return array, nil
		}
	}
	return append(array, edit.value), nil
}
