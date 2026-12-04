package documents

import (
	"errors"
	"io"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

const (
	maxCompatibilityDocuments = 10000
	maxCompatibilityBytes     = 64 << 20
	maxCompatibilityExamples  = 16
)

// IncompatibleDocument is a sample of an existing document that failed review.
type IncompatibleDocument struct {
	ID         string
	Validation Validation
}

// Compatibility summarizes one stable view and a bounded set of examples.
type Compatibility struct {
	SnapshotRevision uint64
	Checked          uint
	Invalid          uint
	Examples         []IncompatibleDocument
}

// CheckCompatibility reviews a proposed policy without changing stored state.
func (s *Store) CheckCompatibility(collection string, spec SchemaSpec) (Compatibility, error) {
	compiled, err := compilePolicy(spec)
	if err != nil {
		return Compatibility{}, err
	}
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return Compatibility{}, err
	}
	return s.reviewSchema(entry, compiled)
}

func (s *Store) reviewSchema(entry collections.Entry, compiled *Schema) (Compatibility, error) {
	if compiled == nil {
		stats, err := s.db.Stats()
		if err != nil {
			return Compatibility{}, err
		}
		return Compatibility{SnapshotRevision: stats.Revision}, s.checkCollection(entry)
	}
	view, err := s.db.Snapshot()
	if err != nil {
		return Compatibility{}, err
	}
	defer view.Close()
	revision, err := view.Revision()
	if err != nil {
		return Compatibility{}, err
	}
	scope, err := namespace.Collection(namespace.Documents, entry.ID)
	if err != nil {
		return Compatibility{}, err
	}
	report := Compatibility{SnapshotRevision: revision}
	var after []byte
	var size uint
	limit := min(128, s.scanRecords)
	for {
		page, usedLimit, err := s.scanDocumentPage(view, scope, after, limit)
		if err != nil {
			return Compatibility{}, err
		}
		limit = usedLimit
		after, err = s.reviewSchemaPage(page, scope, compiled, &report, &size)
		page.Close()
		if err != nil {
			return Compatibility{}, err
		}
		if after == nil {
			return report, s.checkCollection(entry)
		}
	}
}

func (s *Store) reviewSchemaPage(page *fastdb.Iterator, scope namespace.Space, compiled *Schema, report *Compatibility, size *uint) ([]byte, error) {
	var last []byte
	for {
		row, err := page.Next()
		if errors.Is(err, io.EOF) {
			return nextDocumentPage(page, last)
		}
		if err != nil {
			return nil, err
		}
		if report.Checked == maxCompatibilityDocuments || uint(len(row.Value)) > maxCompatibilityBytes-*size {
			return nil, fastdb.LimitExceeded
		}
		id, object, err := s.scanDocumentObject(scope, row)
		if err != nil {
			return nil, err
		}
		last = id
		validation, err := compiled.validateObject(object)
		if err != nil {
			return nil, err
		}
		*size += uint(len(row.Value))
		report.Checked++
		if !validation.Valid {
			report.Invalid++
			if len(report.Examples) < maxCompatibilityExamples {
				report.Examples = append(report.Examples, IncompatibleDocument{ID: string(last), Validation: validation})
			}
		}
	}
}
