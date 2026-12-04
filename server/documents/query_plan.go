package documents

import (
	"context"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const (
	queryCollectionScan     = "collection_scan"
	queryCollectionScanSort = "collection_scan_sort"
)

// QueryPlan describes the selected scan and its resource limits. It does
// not include execution counters.
type QueryPlan struct {
	Strategy       string
	Order          []QueryOrder
	Limit          int
	MaxScanned     int
	MaxScanBytes   int
	MaxResultBytes int
	MaxSortBytes   int
}

// ExplainQuery selects the same plan as Query without acquiring a snapshot
// or reading document rows.
func (s *Store) ExplainQuery(ctx context.Context, collection string, input []byte) (QueryPlan, error) {
	if ctx == nil {
		return QueryPlan{}, fastdb.InvalidArgument
	}
	if err := ctx.Err(); err != nil {
		return QueryPlan{}, err
	}
	query, err := parseCollectionQuery(input)
	if err != nil {
		return QueryPlan{}, err
	}
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return QueryPlan{}, err
	}
	if query.token != "" {
		cursor, err := s.decodeQueryCursor(entry.ID, query.digest, query.token)
		if err != nil {
			return QueryPlan{}, err
		}
		stats, err := s.db.Stats()
		if err != nil {
			return QueryPlan{}, err
		}
		if cursor.revision != stats.Revision {
			return QueryPlan{}, fastdb.Conflict
		}
	}
	if err := ctx.Err(); err != nil {
		return QueryPlan{}, err
	}
	plan := QueryPlan{
		Strategy: query.strategy(), Limit: query.limit,
		MaxScanned: maxQueryScanned, MaxScanBytes: maxQueryScanBytes, MaxResultBytes: maxQueryResultBytes,
		Order: make([]QueryOrder, 0, len(query.sort)+1),
	}
	var hasID bool
	for _, field := range query.sort {
		plan.Order = append(plan.Order, field.QueryOrder)
		hasID = hasID || field.Field == "/_id"
	}
	if !hasID {
		plan.Order = append(plan.Order, QueryOrder{Field: "/_id", Direction: "asc"})
	}
	if len(query.sort) != 0 {
		plan.MaxSortBytes = maxQuerySortBytes
	}
	return plan, nil
}

func (query collectionQuery) strategy() string {
	if len(query.sort) == 0 {
		return queryCollectionScan
	}
	return queryCollectionScanSort
}
