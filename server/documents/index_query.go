package documents

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

func (s *Store) queryIndex(space namespace.Space, query collectionQuery, get func([]byte) ([]byte, uint64, error)) (resolvedIndex, error) {
	catalog, err := s.readIndexCatalog(space, get)
	if err != nil {
		return resolvedIndex{}, err
	}
	i := slices.IndexFunc(catalog.Indexes, func(index Index) bool { return index.Name == query.index })
	if i < 0 {
		return resolvedIndex{}, fastdb.NotFound
	}
	index := catalog.Indexes[i]
	if len(index.Fields) != len(query.sort) {
		return resolvedIndex{}, fastdb.Unsupported
	}
	for i, field := range index.Fields {
		if field != query.sort[i].QueryOrder {
			return resolvedIndex{}, fastdb.Unsupported
		}
	}
	return resolveIndex(index)
}

func (index resolvedIndex) filterPrefix(filter queryFilter) []byte {
	prefix := indexPrefix(indexEntryKind, index.ID)
	for _, field := range index.fields {
		match := slices.IndexFunc(filter.conditions, func(condition updateCondition) bool {
			return condition.name == "$eq" && slices.Equal(condition.path, field.path)
		})
		if match < 0 {
			break
		}
		rank, err := rankQueryValue(filter.conditions[match].value, true)
		if err != nil {
			break
		}
		prefix = appendIndexAtom(prefix, rank, field.Direction == "desc")
	}
	return prefix
}

func (s *Store) scanIndexedQuery(ctx context.Context, view *fastdb.Snapshot, entry collections.Entry, docs namespace.Space, query collectionQuery, anchor string, revision uint64) (QueryResult, error) {
	space, err := indexSpace(entry)
	if err != nil {
		return QueryResult{}, err
	}
	index, err := s.queryIndex(space, query, view.Get)
	if err != nil {
		return QueryResult{}, err
	}
	prefix := index.filterPrefix(query.filter)
	if _, err := space.EncodePrefix(prefix, s.keyBytes); errors.Is(err, fastdb.LimitExceeded) {
		// A long literal cannot occur as an indexed key. Keep the residual
		// filter and use the ordinary index interval.
		prefix = indexPrefix(indexEntryKind, index.ID)
	} else if err != nil {
		return QueryResult{}, err
	}
	var after []byte
	if anchor != "" {
		doc, object, err := s.indexedDocument(view, docs, anchor)
		if err != nil {
			return QueryResult{}, err
		}
		if doc.ID == "" || !query.filter.matches(object) {
			return QueryResult{}, fastdb.Conflict
		}
		tuple, err := index.tuple(object)
		if err != nil {
			return QueryResult{}, err
		}
		after = index.entrySuffix(tuple, anchor)
	}
	// Entries arrive already ordered, so the regular result collector
	// applies projection and the one-row lookahead without a sort buffer.
	query.sort = nil
	scan := queryScan{query: query, result: QueryResult{
		Documents: make([]Document, 0, query.limit),
		Stats:     QueryStats{Plan: queryIndexScan, Index: index.Name, SnapshotRevision: revision},
	}}
	pageLimit := min(64, s.scanRecords)
	for {
		if err := ctx.Err(); err != nil {
			return QueryResult{}, err
		}
		if scan.result.Stats.Examined == maxQueryScanned {
			return QueryResult{}, fastdb.LimitExceeded
		}
		pageLimit = min(pageLimit, uint(maxQueryScanned-scan.result.Stats.Examined))
		page, used, err := s.scanScopedPage(view, space, prefix, after, pageLimit)
		if err != nil {
			return QueryResult{}, err
		}
		pageLimit = used
		scan.result.Stats.Pages++
		after, err = s.collectIndexPage(ctx, view, docs, space, index, page, &scan)
		page.Close()
		if err != nil {
			return QueryResult{}, err
		}
		if after == nil {
			return scan.result, nil
		}
	}
}

func (s *Store) collectIndexPage(ctx context.Context, view *fastdb.Snapshot, docs, space namespace.Space, index resolvedIndex, page *fastdb.Iterator, scan *queryScan) ([]byte, error) {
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
		last, err = space.DecodeKey(row.Key)
		if err != nil || row.Revision == 0 || !validID(string(row.Value)) {
			return nil, fastdb.Corruption
		}
		doc, object, err := s.indexedDocument(view, docs, string(row.Value))
		if err != nil {
			return nil, err
		}
		size := len(row.Key) + len(row.Value) + len(doc.JSON)
		if size > maxQueryScanBytes-scan.result.Stats.ScannedBytes {
			return nil, fastdb.LimitExceeded
		}
		scan.result.Stats.ScannedBytes += size
		scan.result.Stats.Examined++
		if doc.ID == "" {
			continue
		}
		tuple, err := index.tuple(object)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(last, index.entrySuffix(tuple, doc.ID)) || !scan.query.filter.matches(object) {
			continue
		}
		if err := scan.add(doc, object); err != nil {
			return nil, err
		}
		if scan.result.HasMore {
			return nil, nil
		}
	}
}

func (s *Store) indexedDocument(view *fastdb.Snapshot, docs namespace.Space, id string) (Document, map[string]any, error) {
	key, err := docs.EncodeKey([]byte(id), s.keyBytes)
	if err != nil {
		return Document{}, nil, err
	}
	value, revision, err := view.Get(key)
	if errors.Is(err, fastdb.NotFound) {
		return Document{}, nil, nil
	}
	if err != nil {
		return Document{}, nil, err
	}
	if revision == 0 {
		return Document{}, nil, fastdb.Corruption
	}
	object, err := s.storedObject(value, id)
	if err != nil {
		return Document{}, nil, err
	}
	return Document{ID: id, Revision: revision, JSON: value}, object, nil
}
