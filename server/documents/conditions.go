package documents

import (
	"encoding/json"
	"slices"
	"strings"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

type updateCondition struct {
	path  []string
	name  string
	value any
}

func parseUpdateConditions(input any, limit int) ([]updateCondition, error) {
	paths, ok := input.(map[string]any)
	if !ok {
		return nil, fastdb.InvalidArgument
	}
	var result []updateCondition
	for target, input := range paths {
		path, err := patchPointer(target)
		if err != nil {
			return nil, err
		}
		if len(path) == 0 {
			return nil, fastdb.InvalidArgument
		}
		predicates, ok := input.(map[string]any)
		if !ok || len(predicates) == 0 {
			return nil, fastdb.InvalidArgument
		}
		if len(predicates) > limit-len(result) {
			return nil, fastdb.LimitExceeded
		}
		for name, value := range predicates {
			switch name {
			case "$eq", "$ne":
			case "$lt", "$lte", "$gt", "$gte":
				switch value.(type) {
				case string, json.Number:
				default:
					return nil, fastdb.InvalidArgument
				}
			case "$exists":
				if _, ok := value.(bool); !ok {
					return nil, fastdb.InvalidArgument
				}
			case "$in":
				list, ok := value.([]any)
				if !ok {
					return nil, fastdb.InvalidArgument
				}
				if len(list) > maxUpdateTerms {
					return nil, fastdb.LimitExceeded
				}
			default:
				return nil, fastdb.InvalidArgument
			}
			result = append(result, updateCondition{path, name, value})
		}
	}
	return result, nil
}

func (c updateCondition) matches(object map[string]any) bool {
	value, found := patchLookup(object, c.path)
	if c.name == "$exists" {
		return found == c.value.(bool)
	}
	if !found {
		return false
	}
	switch c.name {
	case "$eq":
		return patchEqual(value, c.value)
	case "$ne":
		return !patchEqual(value, c.value)
	case "$in":
		return slices.ContainsFunc(c.value.([]any), func(v any) bool { return patchEqual(value, v) })
	}
	order, comparable := compareConditionValues(value, c.value)
	if !comparable {
		return false
	}
	switch c.name {
	case "$lt":
		return order < 0
	case "$lte":
		return order <= 0
	case "$gt":
		return order > 0
	case "$gte":
		return order >= 0
	default:
		return false
	}
}

func compareConditionValues(a, b any) (int, bool) {
	switch a := a.(type) {
	case string:
		b, ok := b.(string)
		return strings.Compare(a, b), ok
	case json.Number:
		if b, ok := b.(json.Number); ok {
			return compareNumbers(a, b)
		}
	}
	return 0, false
}
