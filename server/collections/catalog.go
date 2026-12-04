// Package collections manages collection identities and retirement metadata.
package collections

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"regexp"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

const (
	nameTag    = 1
	retiredTag = 2
	counterTag = 3
)

var collectionName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// Entry identifies one live collection incarnation.
type Entry struct {
	Name     string
	ID       namespace.CollectionID
	Revision uint64
}

// Page is one bounded page of live collection names.
type Page struct {
	Entries []Entry
	More    bool
}

// Catalog uses the caller's open database. The caller owns its lifetime.
type Catalog struct {
	db     *fastdb.DB
	limits fastdb.Limits
}

// Open binds collection metadata to an existing native database.
func Open(db *fastdb.DB) (*Catalog, error) {
	if db == nil {
		return nil, fastdb.InvalidArgument
	}
	config, err := db.Config()
	if err != nil {
		return nil, err
	}
	if config.EvictionPolicy != fastdb.EvictionNone {
		return nil, fastdb.Unsupported
	}
	return &Catalog{db: db, limits: config.Limits}, nil
}

func logicalKey(tag byte, suffix []byte) []byte {
	return append([]byte{'c', tag}, suffix...)
}

func (c *Catalog) systemKey(tag byte, suffix []byte) ([]byte, error) {
	return namespace.System().EncodeKey(logicalKey(tag, suffix), c.limits.MaxKeyBytes)
}

func (c *Catalog) nameKey(name string) ([]byte, error) {
	if !collectionName.MatchString(name) {
		return nil, fastdb.InvalidArgument
	}
	return c.systemKey(nameTag, []byte(name))
}

func decodeEntry(name string, value []byte, revision uint64) (Entry, error) {
	id, err := decodeID(value)
	if err != nil || revision == 0 {
		return Entry{}, fastdb.Corruption
	}
	return Entry{Name: name, ID: id, Revision: revision}, nil
}

func decodeID(value []byte) (namespace.CollectionID, error) {
	if len(value) != len(namespace.CollectionID{}) {
		return namespace.CollectionID{}, fastdb.Corruption
	}
	id := namespace.CollectionID(value)
	if binary.BigEndian.Uint64(id[:8]) != 0 || binary.BigEndian.Uint64(id[8:]) == 0 {
		return namespace.CollectionID{}, fastdb.Corruption
	}
	return id, nil
}

// Get resolves the current incarnation of name.
func (c *Catalog) Get(name string) (Entry, error) {
	key, err := c.nameKey(name)
	if err != nil {
		return Entry{}, err
	}
	value, revision, err := c.db.Get(key)
	if err != nil {
		return Entry{}, err
	}
	return decodeEntry(name, value, revision)
}

// List captures a page of live names after the optional exclusive cursor.
func (c *Catalog) List(after string, limit uint) (Page, error) {
	prefix := logicalKey(nameTag, nil)
	var cursor []byte
	if after != "" {
		if !collectionName.MatchString(after) {
			return Page{}, fastdb.InvalidArgument
		}
		cursor = logicalKey(nameTag, []byte(after))
	}
	bounds, err := namespace.System().PrefixRange(prefix, cursor, c.limits.MaxKeyBytes)
	if err != nil {
		return Page{}, err
	}
	it, err := c.db.ScanRange(bounds, limit)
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
		key, err := namespace.System().DecodeKey(row.Key)
		if err != nil || !bytes.HasPrefix(key, prefix) || !collectionName.Match(key[len(prefix):]) {
			return Page{}, fastdb.Corruption
		}
		entry, err := decodeEntry(string(key[len(prefix):]), row.Value, row.Revision)
		if err != nil {
			return Page{}, err
		}
		page.Entries = append(page.Entries, entry)
	}
}

// Create allocates a fresh incarnation and commits the name and ID together.
func (c *Catalog) Create(name string) (Entry, error) {
	key, err := c.nameKey(name)
	if err != nil {
		return Entry{}, err
	}
	counter, err := c.systemKey(counterTag, nil)
	if err != nil {
		return Entry{}, err
	}
	for range 32 {
		exists, err := c.db.Exists(key)
		if err != nil {
			return Entry{}, err
		}
		if exists {
			return Entry{}, fastdb.Conflict
		}
		number, revision, err := c.readCounter(counter)
		if err != nil {
			return Entry{}, err
		}
		if number == math.MaxUint64 {
			return Entry{}, fastdb.LimitExceeded
		}
		var id namespace.CollectionID
		binary.BigEndian.PutUint64(id[8:], number+1)
		err = c.commit(func(batch *fastdb.Batch) error {
			if err := batch.Expect(key, fastdb.ExpectAbsent); err != nil {
				return err
			}
			if err := batch.Expect(counter, revision); err != nil {
				return err
			}
			if err := batch.Put(counter, id[8:]); err != nil {
				return err
			}
			return batch.Put(key, id[:])
		})
		if errors.Is(err, fastdb.Conflict) {
			continue
		}
		if err != nil {
			return Entry{}, err
		}
		entry, err := c.Get(name)
		if errors.Is(err, fastdb.NotFound) || (err == nil && entry.ID != id) {
			return Entry{}, fastdb.Conflict
		}
		return entry, err
	}
	return Entry{}, fastdb.Busy
}

func (c *Catalog) readCounter(key []byte) (uint64, uint64, error) {
	value, revision, err := c.db.Get(key)
	if errors.Is(err, fastdb.NotFound) {
		return 0, fastdb.ExpectAbsent, nil
	}
	if err != nil {
		return 0, 0, err
	}
	if len(value) != 8 || binary.BigEndian.Uint64(value) == 0 {
		return 0, 0, fastdb.Corruption
	}
	return binary.BigEndian.Uint64(value), revision, nil
}

// Guard adds a live-incarnation condition to a managed mutation batch.
func (c *Catalog) Guard(batch *fastdb.Batch, entry Entry) error {
	current, err := c.Get(entry.Name)
	if errors.Is(err, fastdb.NotFound) || (err == nil && current != entry) {
		return fastdb.Conflict
	}
	if err != nil {
		return err
	}
	key, err := c.nameKey(entry.Name)
	if err != nil {
		return err
	}
	return batch.Expect(key, entry.Revision)
}

// StageMetadataChange advances the collection revision in the same batch
// as a change to metadata that managed writes depend on.
func (c *Catalog) StageMetadataChange(batch *fastdb.Batch, entry Entry) error {
	if err := c.Guard(batch, entry); err != nil {
		return err
	}
	key, err := c.nameKey(entry.Name)
	if err != nil {
		return err
	}
	// Keep the value in a byte array independent of Entry, which also
	// contains a Go string pointer.
	id := entry.ID
	return batch.Put(key, id[:])
}

// Drop atomically removes the live name and records retirement of its ID.
func (c *Catalog) Drop(name string, id namespace.CollectionID) error {
	entry, err := c.Get(name)
	if err != nil {
		return err
	}
	if entry.ID != id {
		return fastdb.Conflict
	}
	key, err := c.nameKey(name)
	if err != nil {
		return err
	}
	retired, err := c.systemKey(retiredTag, id[:])
	if err != nil {
		return err
	}
	return c.commit(func(batch *fastdb.Batch) error {
		if err := batch.Expect(key, entry.Revision); err != nil {
			return err
		}
		if err := batch.Expect(retired, fastdb.ExpectAbsent); err != nil {
			return err
		}
		if err := batch.Delete(key); err != nil {
			return err
		}
		return batch.Put(retired, nil)
	})
}

func (c *Catalog) commit(stage func(*fastdb.Batch) error) error {
	batch, err := c.db.NewBatch()
	if err != nil {
		return err
	}
	defer batch.Close()
	if err := stage(batch); err != nil {
		return err
	}
	return batch.Commit()
}
