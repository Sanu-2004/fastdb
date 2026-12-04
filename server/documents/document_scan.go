package documents

import (
	"errors"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

func (s *Store) scanDocumentPage(view *fastdb.Snapshot, scope namespace.Space, after []byte, limit uint) (*fastdb.Iterator, uint, error) {
	return s.scanScopedPage(view, scope, nil, after, limit)
}

func (s *Store) scanScopedPage(view *fastdb.Snapshot, scope namespace.Space, prefix, after []byte, limit uint) (*fastdb.Iterator, uint, error) {
	bounds, err := scope.PrefixRange(prefix, after, s.keyBytes)
	if err != nil {
		return nil, 0, err
	}
	for {
		page, err := view.ScanRange(bounds, limit)
		if !errors.Is(err, fastdb.LimitExceeded) || limit <= 1 {
			return page, limit, err
		}
		limit /= 2
	}
}

func nextDocumentPage(page *fastdb.Iterator, last []byte) ([]byte, error) {
	more, err := page.HasMore()
	if !more || err != nil {
		return nil, err
	}
	if last == nil {
		return nil, fastdb.Corruption
	}
	return last, nil
}

func (s *Store) scanDocumentObject(scope namespace.Space, row fastdb.Record) ([]byte, map[string]any, error) {
	id, err := scope.DecodeKey(row.Key)
	if err != nil || !validID(string(id)) || row.Revision == 0 {
		return nil, nil, fastdb.Corruption
	}
	object, err := s.storedObject(row.Value, string(id))
	return id, object, err
}
