package documents

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const (
	maxQuerySortFields = 8
	maxQuerySortBytes  = 4 << 20
)

// QueryOrder describes one field in the effective result order.
type QueryOrder struct {
	Field     string
	Direction string
}

type querySortField struct {
	QueryOrder
	path []string
}

func parseQuerySort(input any) ([]querySortField, error) {
	fields, ok := input.([]any)
	if !ok {
		return nil, fastdb.InvalidArgument
	}
	if len(fields) > maxQuerySortFields {
		return nil, fastdb.LimitExceeded
	}
	order := make([]querySortField, 0, len(fields))
	for _, field := range fields {
		item, ok := field.(map[string]any)
		if !ok || len(item) != 2 {
			return nil, fastdb.InvalidArgument
		}
		rawPath, _ := item["field"].(string)
		path, err := patchPointer(rawPath)
		if err != nil {
			return nil, err
		}
		direction, _ := item["direction"].(string)
		if len(path) == 0 || (direction != "asc" && direction != "desc") {
			return nil, fastdb.InvalidArgument
		}
		for _, previous := range order {
			if slices.Equal(previous.path, path) {
				return nil, fastdb.InvalidArgument
			}
		}
		order = append(order, querySortField{QueryOrder: QueryOrder{Field: rawPath, Direction: direction}, path: path})
	}
	return order, nil
}

type decimalOrder struct {
	sign      int
	magnitude int
	digits    string
}

func orderedDecimal(number json.Number) decimalOrder {
	coefficient, exponent := decimalParts(number)
	if coefficient.Sign() == 0 {
		return decimalOrder{}
	}
	digits := strings.TrimPrefix(coefficient.String(), "-")
	return decimalOrder{
		sign:      coefficient.Sign(),
		magnitude: len(digits) + exponent,
		digits:    strings.TrimRight(digits, "0"),
	}
}

func (a decimalOrder) compare(b decimalOrder) int {
	if a.sign != b.sign {
		return cmp.Compare(a.sign, b.sign)
	}
	if a.magnitude != b.magnitude {
		return a.sign * cmp.Compare(a.magnitude, b.magnitude)
	}
	return a.sign * strings.Compare(a.digits, b.digits)
}

const (
	queryMissing = iota
	queryNull
	queryFalse
	queryTrue
	queryNumber
	queryString
)

type queryRank struct {
	kind    int
	text    string
	decimal decimalOrder
}

func rankQueryValue(value any, found bool) (queryRank, error) {
	if !found {
		return queryRank{kind: queryMissing}, nil
	}
	switch value := value.(type) {
	case nil:
		return queryRank{kind: queryNull}, nil
	case bool:
		if value {
			return queryRank{kind: queryTrue}, nil
		}
		return queryRank{kind: queryFalse}, nil
	case json.Number:
		return queryRank{kind: queryNumber, decimal: orderedDecimal(value)}, nil
	case string:
		return queryRank{kind: queryString, text: value}, nil
	default:
		return queryRank{}, fastdb.Unsupported
	}
}

func (a queryRank) compare(b queryRank) int {
	if a.kind != b.kind {
		return cmp.Compare(a.kind, b.kind)
	}
	switch a.kind {
	case queryNumber:
		return a.decimal.compare(b.decimal)
	case queryString:
		return strings.Compare(a.text, b.text)
	default:
		return 0
	}
}

type sortedQueryRow struct {
	document Document
	ranks    []queryRank
}

func compareQueryRows(order []querySortField, a, b sortedQueryRow) int {
	for i, field := range order {
		if result := a.ranks[i].compare(b.ranks[i]); result != 0 {
			if field.Direction == "desc" {
				return -result
			}
			return result
		}
	}
	return strings.Compare(a.document.ID, b.document.ID)
}
