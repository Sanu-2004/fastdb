package documents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

const (
	maxQueryInputBytes  = 64 << 10
	defaultQueryLimit   = 50
	maxQueryLimit       = 100
	maxQueryScanned     = 4096
	maxQueryScanBytes   = 16 << 20
	maxQueryResultBytes = 4 << 20
	maxQueryDuration    = 5 * time.Second
)

// QueryResult owns the matching documents in ID order. HasMore indicates
// that at least one more document matched the filter in the same snapshot.
type QueryResult struct {
	Documents []Document
	HasMore   bool
	Stats     QueryStats
}

// QueryStats counts the successfully read native pages and the live documents
// examined by the filter, including any lookahead match.
type QueryStats struct {
	Plan             string
	SnapshotRevision uint64
	Pages            int
	Examined         int
	ScannedBytes     int
	ReturnedBytes    int
}

type collectionQuery struct {
	filter queryFilter
	limit  int
}

// Query runs a bounded collection scan against one native snapshot. Only
// filter and limit are accepted. Failed or canceled queries return no rows.
func (s *Store) Query(ctx context.Context, collection string, input []byte) (QueryResult, error) {
	if ctx == nil {
		return QueryResult{}, fastdb.InvalidArgument
	}
	ctx, cancel := context.WithTimeout(ctx, maxQueryDuration)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return QueryResult{}, err
	}
	query, err := parseCollectionQuery(input)
	if err != nil {
		return QueryResult{}, err
	}
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return QueryResult{}, err
	}
	scope, err := namespace.Collection(namespace.Documents, entry.ID)
	if err != nil {
		return QueryResult{}, err
	}
	view, err := s.db.Snapshot()
	if err != nil {
		return QueryResult{}, err
	}
	defer view.Close()
	revision, err := view.Revision()
	if err != nil {
		return QueryResult{}, err
	}
	result, err := s.scanQuery(ctx, view, scope, query, revision)
	if err != nil {
		return QueryResult{}, err
	}
	if err := s.checkCollection(entry); err != nil {
		return QueryResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return QueryResult{}, err
	}
	return result, nil
}

func parseCollectionQuery(input []byte) (collectionQuery, error) {
	if len(input) > maxQueryInputBytes {
		return collectionQuery{}, fastdb.LimitExceeded
	}
	request, err := decodeObject(input)
	if err != nil {
		return collectionQuery{}, err
	}
	query := collectionQuery{limit: defaultQueryLimit}
	for key, value := range request {
		switch key {
		case "filter":
			budget := maxQueryTerms
			query.filter, err = parseQueryFilter(value, 1, &budget)
			if err != nil {
				return collectionQuery{}, err
			}
		case "limit":
			number, ok := value.(json.Number)
			if !ok {
				return collectionQuery{}, fastdb.InvalidArgument
			}
			query.limit, err = strconv.Atoi(number.String())
			if err != nil || query.limit < 1 {
				return collectionQuery{}, fastdb.InvalidArgument
			}
			if query.limit > maxQueryLimit {
				return collectionQuery{}, fastdb.LimitExceeded
			}
		default:
			return collectionQuery{}, fastdb.InvalidArgument
		}
	}
	return query, nil
}

func (s *Store) scanQuery(ctx context.Context, view *fastdb.Snapshot, scope namespace.Space, query collectionQuery, revision uint64) (QueryResult, error) {
	result := QueryResult{
		Documents: make([]Document, 0, query.limit),
		Stats:     QueryStats{Plan: "collection_scan", SnapshotRevision: revision},
	}
	var after []byte
	pageLimit := min(64, s.scanRecords)
	for {
		if err := ctx.Err(); err != nil {
			return QueryResult{}, err
		}
		if result.Stats.Examined == maxQueryScanned {
			return QueryResult{}, fastdb.LimitExceeded
		}
		pageLimit = min(pageLimit, uint(maxQueryScanned-result.Stats.Examined))
		page, usedLimit, err := s.scanDocumentPage(view, scope, after, pageLimit)
		if err != nil {
			return QueryResult{}, err
		}
		pageLimit = usedLimit
		result.Stats.Pages++
		after, err = s.collectQueryPage(ctx, page, scope, query, &result)
		page.Close()
		if err != nil {
			return QueryResult{}, err
		}
		if after == nil {
			return result, nil
		}
	}
}

func (s *Store) collectQueryPage(ctx context.Context, page *fastdb.Iterator, scope namespace.Space, query collectionQuery, result *QueryResult) ([]byte, error) {
	var last []byte
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row, err := page.Next()
		if errors.Is(err, io.EOF) {
			return nextDocumentPage(page, last)
		}
		if err != nil {
			return nil, err
		}
		if len(row.Value) > maxQueryScanBytes-result.Stats.ScannedBytes {
			return nil, fastdb.LimitExceeded
		}
		result.Stats.ScannedBytes += len(row.Value)
		result.Stats.Examined++
		id, object, err := s.scanDocumentObject(scope, row)
		if err != nil {
			return nil, err
		}
		last = id
		if !query.filter.matches(object) {
			continue
		}
		if len(result.Documents) == query.limit {
			result.HasMore = true
			return nil, nil
		}
		if len(row.Value) > maxQueryResultBytes-result.Stats.ReturnedBytes {
			return nil, fastdb.LimitExceeded
		}
		result.Stats.ReturnedBytes += len(row.Value)
		result.Documents = append(result.Documents, Document{ID: string(id), Revision: row.Revision, JSON: row.Value})
	}
}
