package documents

import (
	"slices"
	"strconv"
	"strings"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

var pointerUnescape = strings.NewReplacer("~1", "/", "~0", "~")

func patchPointer(value any) ([]string, error) {
	path, ok := value.(string)
	if !ok {
		return nil, fastdb.InvalidArgument
	}
	if path == "" {
		return nil, nil
	}
	if path[0] != '/' {
		return nil, fastdb.InvalidArgument
	}
	if strings.Count(path, "/") > maxDepth {
		return nil, fastdb.LimitExceeded
	}
	tokens := strings.Split(path[1:], "/")
	for i, token := range tokens {
		for j := 0; j < len(token); j++ {
			if token[j] != '~' {
				continue
			}
			j++
			if j == len(token) || (token[j] != '0' && token[j] != '1') {
				return nil, fastdb.InvalidArgument
			}
		}
		tokens[i] = pointerUnescape.Replace(token)
	}
	return tokens, nil
}

func protectedPatchPath(path []string) bool {
	return len(path) != 0 && (path[0] == "_id" || path[0] == "_rev")
}

func patchIndex(token string, length int, insert bool) (int, bool) {
	if insert && token == "-" {
		return length, true
	}
	if token == "" || (len(token) > 1 && token[0] == '0') {
		return 0, false
	}
	for i := 0; i < len(token); i++ {
		if token[i] < '0' || token[i] > '9' {
			return 0, false
		}
	}
	index, err := strconv.Atoi(token)
	return index, err == nil && (index < length || (insert && index == length))
}

func patchLookup(value any, path []string) (any, bool) {
	for _, token := range path {
		switch parent := value.(type) {
		case map[string]any:
			var found bool
			value, found = parent[token]
			if !found {
				return nil, false
			}
		case []any:
			index, ok := patchIndex(token, len(parent), false)
			if !ok {
				return nil, false
			}
			value = parent[index]
		default:
			return nil, false
		}
	}
	return value, true
}

// Return the updated container to its parent because array length can change.
func patchChange(value any, path []string, operation string, replacement any) (any, error) {
	if len(path) == 0 {
		if operation == "remove" {
			return nil, fastdb.InvalidArgument
		}
		return replacement, nil
	}
	token, rest := path[0], path[1:]
	switch parent := value.(type) {
	case map[string]any:
		child, found := parent[token]
		if len(rest) == 0 && operation == "add" {
			parent[token] = replacement
			return parent, nil
		}
		if !found {
			return nil, fastdb.InvalidArgument
		}
		if len(rest) == 0 && operation == "remove" {
			delete(parent, token)
			return parent, nil
		}
		updated, err := patchChange(child, rest, operation, replacement)
		if err != nil {
			return nil, err
		}
		parent[token] = updated
		return parent, nil
	case []any:
		insert := len(rest) == 0 && operation == "add"
		index, ok := patchIndex(token, len(parent), insert)
		if !ok {
			return nil, fastdb.InvalidArgument
		}
		if insert {
			return slices.Insert(parent, index, replacement), nil
		}
		if len(rest) == 0 && operation == "remove" {
			return slices.Delete(parent, index, index+1), nil
		}
		updated, err := patchChange(parent[index], rest, operation, replacement)
		if err != nil {
			return nil, err
		}
		parent[index] = updated
		return parent, nil
	default:
		return nil, fastdb.InvalidArgument
	}
}
