package documents

import fastdb "github.com/Sanu-2004/fastdb/bindings/go"

const (
	maxQueryTerms       = 128
	maxQueryFilterDepth = 8
)

type queryFilter struct {
	conditions []updateCondition
	and        []queryFilter
	or         []queryFilter
}

func parseQueryFilter(input any, depth int, remaining *int) (queryFilter, error) {
	object, ok := input.(map[string]any)
	if !ok || (depth > 1 && len(object) == 0) {
		return queryFilter{}, fastdb.InvalidArgument
	}
	if depth > maxQueryFilterDepth || *remaining == 0 {
		return queryFilter{}, fastdb.LimitExceeded
	}
	*remaining -= 1
	fields := make(map[string]any, len(object))
	for key, value := range object {
		if key != "$and" && key != "$or" {
			fields[key] = value
		}
	}
	conditions, err := parseUpdateConditions(fields, *remaining)
	if err != nil {
		return queryFilter{}, err
	}
	*remaining -= len(conditions)
	and, err := parseQueryGroup(object, "$and", depth, remaining)
	if err != nil {
		return queryFilter{}, err
	}
	or, err := parseQueryGroup(object, "$or", depth, remaining)
	if err != nil {
		return queryFilter{}, err
	}
	return queryFilter{conditions: conditions, and: and, or: or}, nil
}

func parseQueryGroup(object map[string]any, name string, depth int, remaining *int) ([]queryFilter, error) {
	input, present := object[name]
	if !present {
		return nil, nil
	}
	list, ok := input.([]any)
	if !ok || len(list) == 0 {
		return nil, fastdb.InvalidArgument
	}
	if len(list) > *remaining {
		return nil, fastdb.LimitExceeded
	}
	group := make([]queryFilter, 0, len(list))
	for _, entry := range list {
		filter, err := parseQueryFilter(entry, depth+1, remaining)
		if err != nil {
			return nil, err
		}
		group = append(group, filter)
	}
	return group, nil
}

func (filter queryFilter) matches(object map[string]any) bool {
	for _, condition := range filter.conditions {
		if !condition.matches(object) {
			return false
		}
	}
	for _, child := range filter.and {
		if !child.matches(object) {
			return false
		}
	}
	if len(filter.or) == 0 {
		return true
	}
	for _, child := range filter.or {
		if child.matches(object) {
			return true
		}
	}
	return false
}
