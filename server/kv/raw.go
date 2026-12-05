// Package kv exposes raw user operations in the managed raw namespace.
package kv

import (
	"errors"
	"io"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

// Raw uses an open native database whose lifetime is owned by the caller.
type Raw struct {
	db     *fastdb.DB
	limits fastdb.Limits
}

// Open binds raw operations without exposing internal namespaces.
func Open(db *fastdb.DB) (*Raw, error) {
	if db == nil {
		return nil, fastdb.InvalidArgument
	}
	config, err := db.Config()
	if err != nil {
		return nil, err
	}
	return &Raw{db: db, limits: config.Limits}, nil
}

func (r *Raw) key(key []byte) ([]byte, error) {
	return namespace.Raw().EncodeKey(key, r.limits.MaxKeyBytes)
}

// Get returns a raw user's value and native revision.
func (r *Raw) Get(key []byte) ([]byte, uint64, error) {
	value, revision, _, err := r.GetWithMetadata(key)
	return value, revision, err
}

// GetWithMetadata also returns the expiration as Unix milliseconds, or zero.
func (r *Raw) GetWithMetadata(key []byte) ([]byte, uint64, uint64, error) {
	encoded, err := r.key(key)
	if err != nil {
		return nil, 0, 0, err
	}
	return r.db.GetWithMetadata(encoded)
}

// Exists checks for a raw user's key.
func (r *Raw) Exists(key []byte) (bool, error) {
	encoded, err := r.key(key)
	if err != nil {
		return false, err
	}
	return r.db.Exists(encoded)
}

// Put stores a raw user's value.
func (r *Raw) Put(key, value []byte) error {
	return r.PutWithTTL(key, value, 0)
}

// PutWithTTL stores a raw user's value with TTL in milliseconds.
func (r *Raw) PutWithTTL(key, value []byte, ttlMS uint64) error {
	encoded, err := r.key(key)
	if err != nil {
		return err
	}
	return r.db.PutWithTTL(encoded, value, ttlMS)
}

// Delete removes a raw user's key.
func (r *Raw) Delete(key []byte) error {
	encoded, err := r.key(key)
	if err != nil {
		return err
	}
	return r.db.Delete(encoded)
}

// CompareAndSwap replaces one key when its revision matches.
func (r *Raw) CompareAndSwap(key []byte, revision uint64, value []byte) error {
	encoded, err := r.key(key)
	if err != nil {
		return err
	}
	return r.db.CompareAndSwap(encoded, revision, value)
}

// OperationKind identifies a conditional batch action.
type OperationKind uint8

const (
	Put OperationKind = iota + 1
	Delete
	Expect
)

// Operation contains a logical raw key. TTLMS applies to Put and Revision
// is the expected native revision for Expect.
type Operation struct {
	Kind     OperationKind
	Key      []byte
	Value    []byte
	TTLMS    uint64
	Revision uint64
}

// Batch atomically applies scoped user operations in native batch order.
func (r *Raw) Batch(ops []Operation) error {
	_, err := r.BatchRevision(ops)
	return err
}

// BatchRevision returns the last mutation revision, or zero for a check-only batch.
func (r *Raw) BatchRevision(ops []Operation) (uint64, error) {
	if len(ops) == 0 {
		return 0, fastdb.InvalidArgument
	}
	if uint(len(ops)) > r.limits.MaxBatchOperations {
		return 0, fastdb.LimitExceeded
	}
	batch, err := r.db.NewBatch()
	if err != nil {
		return 0, err
	}
	defer batch.Close()
	for _, op := range ops {
		key, err := r.key(op.Key)
		if err != nil {
			return 0, err
		}
		switch op.Kind {
		case Put:
			err = batch.PutWithTTL(key, op.Value, op.TTLMS)
		case Delete:
			err = batch.Delete(key)
		case Expect:
			err = batch.Expect(key, op.Revision)
		default:
			return 0, fastdb.InvalidArgument
		}
		if err != nil {
			return 0, err
		}
	}
	return batch.CommitWithRevision()
}

// Page owns one bounded page of raw rows with logical keys.
type Page struct {
	Records []fastdb.Record
	More    bool
}

// ScanPrefix captures one raw page after an optional exclusive logical key.
func (r *Raw) ScanPrefix(prefix, after []byte, limit uint) (Page, error) {
	bounds, err := namespace.Raw().PrefixRange(prefix, after, r.limits.MaxKeyBytes)
	if err != nil {
		return Page{}, err
	}
	return r.scan(bounds, limit)
}

// ScanRange captures one raw page. Empty bounds stay within the raw scope.
func (r *Raw) ScanRange(bounds fastdb.Range, limit uint) (Page, error) {
	physical, err := namespace.Raw().PrefixRange(nil, nil, r.limits.MaxKeyBytes)
	if err != nil {
		return Page{}, err
	}
	if len(bounds.Start) != 0 {
		physical.Start, err = r.key(bounds.Start)
		if err != nil {
			return Page{}, err
		}
		physical.StartExclusive = bounds.StartExclusive
	}
	if len(bounds.End) != 0 {
		physical.End, err = r.key(bounds.End)
		if err != nil {
			return Page{}, err
		}
	}
	return r.scan(physical, limit)
}

func (r *Raw) scan(bounds fastdb.Range, limit uint) (Page, error) {
	it, err := r.db.ScanRange(bounds, limit)
	if err != nil {
		return Page{}, err
	}
	defer it.Close()
	var page Page
	for {
		row, err := it.Next()
		if errors.Is(err, io.EOF) {
			page.More, err = it.HasMore()
			return page, err
		}
		if err != nil {
			return Page{}, err
		}
		row.Key, err = namespace.Raw().DecodeKey(row.Key)
		if err != nil {
			return Page{}, fastdb.Corruption
		}
		page.Records = append(page.Records, row)
	}
}
