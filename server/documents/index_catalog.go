package documents

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"regexp"
	"slices"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

const (
	indexFormat          = 1
	maxIndexes           = 8
	maxIndexFields       = 4
	maxIndexPathBytes    = 128
	maxIndexCatalogBytes = 16 << 10
	indexEntryKind       = 'e'
	indexUniqueKind      = 'u'
)

var indexName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// IndexSpec defines an ordered scalar index within a collection.
type IndexSpec struct {
	Name   string
	Fields []QueryOrder
	Unique bool
}

// Index is an authoritative index incarnation. Rebuild creates a fresh ID.
type Index struct {
	IndexSpec
	ID uint64
}

type indexCatalog struct {
	Format    int
	HighWater uint64
	Indexes   []Index
}

type resolvedIndex struct {
	Index
	fields []querySortField
}

// ValidateIndexSpec checks a bounded index definition without starting a build.
func ValidateIndexSpec(spec IndexSpec) error {
	_, err := resolveIndex(Index{IndexSpec: spec})
	return err
}

func resolveIndex(index Index) (resolvedIndex, error) {
	if !indexName.MatchString(index.Name) || len(index.Fields) == 0 {
		return resolvedIndex{}, fastdb.InvalidArgument
	}
	if len(index.Fields) > maxIndexFields {
		return resolvedIndex{}, fastdb.LimitExceeded
	}
	fields := make([]querySortField, 0, len(index.Fields))
	for _, order := range index.Fields {
		if len(order.Field) > maxIndexPathBytes {
			return resolvedIndex{}, fastdb.LimitExceeded
		}
		path, err := patchPointer(order.Field)
		if err != nil {
			return resolvedIndex{}, err
		}
		if len(path) == 0 || path[0] == "_rev" || (order.Direction != "asc" && order.Direction != "desc") {
			return resolvedIndex{}, fastdb.InvalidArgument
		}
		for _, previous := range fields {
			if slices.Equal(previous.path, path) {
				return resolvedIndex{}, fastdb.InvalidArgument
			}
		}
		fields = append(fields, querySortField{QueryOrder: order, path: path})
	}
	return resolvedIndex{Index: index, fields: fields}, nil
}

func indexPrefix(kind byte, id uint64) []byte {
	return binary.BigEndian.AppendUint64([]byte{'i', indexFormat, kind}, id)
}

func (s *Store) indexCatalogKey(space namespace.Space) ([]byte, error) {
	return space.EncodeKey([]byte{'i', indexFormat, 'c'}, s.keyBytes)
}

func (s *Store) readIndexCatalog(space namespace.Space, get func([]byte) ([]byte, uint64, error)) (indexCatalog, error) {
	key, err := s.indexCatalogKey(space)
	if errors.Is(err, fastdb.LimitExceeded) {
		return indexCatalog{Format: indexFormat}, nil
	}
	if err != nil {
		return indexCatalog{}, err
	}
	data, _, err := get(key)
	if errors.Is(err, fastdb.NotFound) {
		return indexCatalog{Format: indexFormat}, nil
	}
	if err != nil {
		return indexCatalog{}, err
	}
	var catalog indexCatalog
	if len(data) > maxIndexCatalogBytes {
		return indexCatalog{}, fastdb.Corruption
	}
	if _, err := decodeObject(data); err != nil {
		return indexCatalog{}, fastdb.Corruption
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&catalog); err != nil || catalog.Format != indexFormat ||
		catalog.HighWater == 0 || len(catalog.Indexes) > maxIndexes {
		return indexCatalog{}, fastdb.Corruption
	}
	ids := make(map[uint64]bool, len(catalog.Indexes))
	names := make(map[string]bool, len(catalog.Indexes))
	for _, index := range catalog.Indexes {
		if _, err := resolveIndex(index); err != nil || index.ID == 0 || index.ID > catalog.HighWater ||
			ids[index.ID] || names[index.Name] {
			return indexCatalog{}, fastdb.Corruption
		}
		ids[index.ID], names[index.Name] = true, true
	}
	return catalog, nil
}

// ListIndexes returns the currently published indexes.
func (s *Store) ListIndexes(collection string) ([]Index, error) {
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return nil, err
	}
	space, err := indexSpace(entry)
	if err != nil {
		return nil, err
	}
	indexes, err := s.readIndexCatalog(space, s.db.Get)
	if err != nil {
		return nil, err
	}
	if err := s.checkCollection(entry); err != nil {
		return nil, err
	}
	return indexes.Indexes, nil
}

func indexSpace(entry collections.Entry) (namespace.Space, error) {
	return namespace.Collection(namespace.Indexes, entry.ID)
}

func (index resolvedIndex) tuple(object map[string]any) ([]byte, error) {
	var tuple []byte
	for _, field := range index.fields {
		value, present := patchLookup(object, field.path)
		rank, err := rankQueryValue(value, present)
		if err != nil {
			return nil, err
		}
		tuple = appendIndexAtom(tuple, rank, field.Direction == "desc")
	}
	return tuple, nil
}

func (index resolvedIndex) entrySuffix(tuple []byte, id string) []byte {
	base := append(indexPrefix(indexEntryKind, index.ID), tuple...)
	return appendIndexAtom(base, queryRank{kind: queryString, text: id}, false)
}
