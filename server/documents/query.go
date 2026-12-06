package documents

import (
	"context"
	"crypto/sha256"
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

// QueryResult owns the matching documents in the requested order. HasMore indicates
// that at least one more document matched the filter in the same snapshot.
type QueryResult struct {
	Documents  []Document
	HasMore    bool
	NextCursor string
	Stats      QueryStats
}

// QueryStats counts the successfully read native pages and the live documents
// examined by the filter, including any lookahead match.
type QueryStats struct {
	Plan             string
	Index            string
	SnapshotRevision uint64
	Pages            int
	Examined         int
	ScannedBytes     int
	ReturnedBytes    int
}

type collectionQuery struct {
	filter     queryFilter
	limit      int
	projection *projectionNode
	sort       []querySortField
	index      string
	token      string
	digest     [sha256.Size]byte
}

// Query runs a bounded collection scan against one native snapshot.
// Failed or canceled queries return no rows.
func (s *Store) Query(ctx context.Context, collection string, input []byte) (QueryResult, error) {
	return s.query(ctx, collection, input, false)
}

// QueryWithSnapshotWait includes snapshot admission in the query deadline.
func (s *Store) QueryWithSnapshotWait(ctx context.Context, collection string, input []byte) (QueryResult, error) {
	return s.query(ctx, collection, input, true)
}

func (s *Store) query(ctx context.Context, collection string, input []byte, wait bool) (QueryResult, error) {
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
	var cursor queryCursor
	if query.token != "" {
		cursor, err = s.decodeQueryCursor(entry.ID, query.digest, query.token)
		if err != nil {
			return QueryResult{}, err
		}
	}
	scope, err := namespace.Collection(namespace.Documents, entry.ID)
	if err != nil {
		return QueryResult{}, err
	}
	var view *fastdb.Snapshot
	if wait {
		view, err = s.db.SnapshotContext(ctx)
	} else {
		view, err = s.db.Snapshot()
	}
	if err != nil {
		return QueryResult{}, err
	}
	defer view.Close()
	revision, err := view.Revision()
	if err != nil {
		return QueryResult{}, err
	}
	if cursor.anchor != "" && cursor.revision != revision {
		return QueryResult{}, fastdb.Conflict
	}
	var result QueryResult
	if query.index == "" {
		result, err = s.scanQuery(ctx, view, scope, query, cursor.anchor, revision)
	} else {
		result, err = s.scanIndexedQuery(ctx, view, entry, scope, query, cursor.anchor, revision)
	}
	if err != nil {
		return QueryResult{}, err
	}
	if err := s.checkCollection(entry); err != nil {
		return QueryResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return QueryResult{}, err
	}
	now := time.Now()
	if cursor.anchor != "" && now.Unix() >= cursor.expires {
		return QueryResult{}, fastdb.Conflict
	}
	if result.HasMore {
		if cursor.anchor == "" {
			cursor = queryCursor{revision: revision, expires: now.Add(queryCursorLifetime).Unix()}
		}
		cursor.anchor = result.Documents[len(result.Documents)-1].ID
		result.NextCursor = s.encodeQueryCursor(entry.ID, query.digest, cursor)
	}
	return result, nil
}

func parseCollectionQuery(input []byte) (collectionQuery, error) {
	// A continuation adds its token and JSON field to the original request.
	if len(input) > maxQueryInputBytes+maxQueryCursorToken+16 {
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
		case "projection":
			query.projection, err = parseProjection(value)
			if err != nil {
				return collectionQuery{}, err
			}
		case "sort":
			query.sort, err = parseQuerySort(value)
			if err != nil {
				return collectionQuery{}, err
			}
		case "index":
			name, ok := value.(string)
			if !ok || !indexName.MatchString(name) {
				return collectionQuery{}, fastdb.InvalidArgument
			}
			query.index = name
		case "cursor":
			token, ok := value.(string)
			if !ok || token == "" || len(token) > maxQueryCursorToken {
				return collectionQuery{}, fastdb.InvalidArgument
			}
			query.token = token
		default:
			return collectionQuery{}, fastdb.InvalidArgument
		}
	}
	if query.token == "" && len(input) > maxQueryInputBytes {
		return collectionQuery{}, fastdb.LimitExceeded
	}
	delete(request, "cursor")
	request["limit"] = query.limit
	normalized, err := json.Marshal(request)
	if err != nil {
		return collectionQuery{}, err
	}
	if len(normalized) > maxQueryInputBytes {
		return collectionQuery{}, fastdb.LimitExceeded
	}
	query.digest = sha256.Sum256(normalized)
	return query, nil
}

func (s *Store) scanQuery(ctx context.Context, view *fastdb.Snapshot, scope namespace.Space, query collectionQuery, anchor string, revision uint64) (QueryResult, error) {
	scan := queryScan{
		query: query,
		result: QueryResult{
			Documents: make([]Document, 0, query.limit),
			Stats:     QueryStats{Plan: query.strategy(), SnapshotRevision: revision},
		},
	}
	var after []byte
	if len(query.sort) == 0 && anchor != "" {
		after = []byte(anchor)
	}
	pageLimit := min(64, s.scanRecords)
	for {
		if err := ctx.Err(); err != nil {
			return QueryResult{}, err
		}
		if scan.result.Stats.Examined == maxQueryScanned {
			return QueryResult{}, fastdb.LimitExceeded
		}
		pageLimit = min(pageLimit, uint(maxQueryScanned-scan.result.Stats.Examined))
		page, usedLimit, err := s.scanDocumentPage(view, scope, after, pageLimit)
		if err != nil {
			return QueryResult{}, err
		}
		pageLimit = usedLimit
		scan.result.Stats.Pages++
		after, err = s.collectQueryPage(ctx, page, scope, &scan)
		page.Close()
		if err != nil {
			return QueryResult{}, err
		}
		if after == nil {
			return scan.finish(ctx, anchor)
		}
	}
}

func (s *Store) collectQueryPage(ctx context.Context, page *fastdb.Iterator, scope namespace.Space, scan *queryScan) ([]byte, error) {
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
		if len(row.Value) > maxQueryScanBytes-scan.result.Stats.ScannedBytes {
			return nil, fastdb.LimitExceeded
		}
		scan.result.Stats.ScannedBytes += len(row.Value)
		scan.result.Stats.Examined++
		id, object, err := s.scanDocumentObject(scope, row)
		if err != nil {
			return nil, err
		}
		last = id
		if !scan.query.filter.matches(object) {
			continue
		}
		if err := scan.add(Document{ID: string(id), Revision: row.Revision, JSON: row.Value}, object); err != nil {
			return nil, err
		}
		if scan.result.HasMore {
			return nil, nil
		}
	}
}
