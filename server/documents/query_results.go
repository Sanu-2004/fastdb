package documents

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

type queryScan struct {
	query     collectionQuery
	result    QueryResult
	sorted    []sortedQueryRow
	sortBytes int
}

func (scan *queryScan) add(doc Document, object map[string]any) error {
	if len(scan.query.sort) == 0 && len(scan.result.Documents) == scan.query.limit {
		scan.result.HasMore = true
		return nil
	}
	sourceBytes := len(doc.JSON)
	if scan.query.projection != nil {
		value, _ := scan.query.projection.project(object)
		projected := value.(map[string]any)
		projected["_id"] = doc.ID
		var err error
		doc.JSON, err = json.Marshal(projected)
		if err != nil {
			return err
		}
	}
	if len(scan.query.sort) == 0 {
		return scan.appendResult(doc)
	}
	// Charge original JSON, output JSON, and conservative per-row and
	// per-rank overhead before retaining another sort candidate.
	cost := sourceBytes + len(doc.JSON) + len(doc.ID) + 128 + 128*len(scan.query.sort)
	if cost > maxQuerySortBytes-scan.sortBytes {
		return fastdb.LimitExceeded
	}
	var orderKey []byte
	for _, field := range scan.query.sort {
		key, present := patchLookup(object, field.path)
		rank, err := rankQueryValue(key, present)
		if err != nil {
			return err
		}
		orderKey = appendIndexAtom(orderKey, rank, field.Direction == "desc")
	}
	orderKey = appendIndexAtom(orderKey, queryRank{kind: queryString, text: doc.ID}, false)
	scan.sortBytes += cost
	scan.sorted = append(scan.sorted, sortedQueryRow{document: doc, orderKey: orderKey})
	return nil
}

func (scan *queryScan) appendResult(doc Document) error {
	if len(doc.JSON) > maxQueryResultBytes-scan.result.Stats.ReturnedBytes {
		return fastdb.LimitExceeded
	}
	scan.result.Stats.ReturnedBytes += len(doc.JSON)
	scan.result.Documents = append(scan.result.Documents, doc)
	return nil
}

func (scan *queryScan) finish(ctx context.Context, anchor string) (QueryResult, error) {
	if len(scan.query.sort) == 0 {
		return scan.result, nil
	}
	slices.SortFunc(scan.sorted, func(a, b sortedQueryRow) int { return bytes.Compare(a.orderKey, b.orderKey) })
	if err := ctx.Err(); err != nil {
		return QueryResult{}, err
	}
	start := 0
	if anchor != "" {
		i := slices.IndexFunc(scan.sorted, func(row sortedQueryRow) bool { return row.document.ID == anchor })
		if i < 0 {
			return QueryResult{}, fastdb.Conflict
		}
		start = i + 1
	}
	end := min(start+scan.query.limit, len(scan.sorted))
	for _, row := range scan.sorted[start:end] {
		if err := scan.appendResult(row.document); err != nil {
			return QueryResult{}, err
		}
	}
	scan.result.HasMore = end < len(scan.sorted)
	return scan.result, nil
}
