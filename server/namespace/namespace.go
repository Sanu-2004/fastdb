// Package namespace encodes disjoint key spaces for managed FastDB records.
package namespace

import (
	"bytes"
	"math"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const (
	formatVersion = 1
	headerSize    = 2
	collectionLen = 16
	rawTag        = 1
	systemTag     = 5
)

// CollectionID is the stable identity of a collection incarnation.
type CollectionID [collectionLen]byte

// CollectionKind distinguishes records sharing a collection ID.
type CollectionKind uint8

const (
	Documents CollectionKind = 2
	Schemas   CollectionKind = 3
	Indexes   CollectionKind = 4
)

// Space is an immutable encoding scope. Its zero value is invalid.
type Space struct {
	header [headerSize + collectionLen]byte
	size   int
}

// Raw returns the scope for user binary key/value records.
func Raw() Space {
	return Space{header: [headerSize + collectionLen]byte{formatVersion, rawTag}, size: headerSize}
}

// System returns the scope for database-wide internal records.
func System() Space {
	return Space{header: [headerSize + collectionLen]byte{formatVersion, systemTag}, size: headerSize}
}

// Collection returns the scope for one kind of collection record.
func Collection(kind CollectionKind, id CollectionID) (Space, error) {
	if (kind != Documents && kind != Schemas && kind != Indexes) || id == (CollectionID{}) {
		return Space{}, fastdb.InvalidArgument
	}
	space := Space{
		header: [headerSize + collectionLen]byte{formatVersion, byte(kind)},
		size:   headerSize + collectionLen,
	}
	copy(space.header[headerSize:], id[:])
	return space, nil
}

// EncodeKey copies a nonempty key into this scope, including its header.
func (s Space) EncodeKey(key []byte, maxKeyBytes uint) ([]byte, error) {
	if len(key) == 0 {
		return nil, fastdb.InvalidArgument
	}
	return s.EncodePrefix(key, maxKeyBytes)
}

// EncodePrefix creates a native scan prefix. An empty prefix selects the
// whole scope. The limit applies to the complete encoded prefix.
func (s Space) EncodePrefix(prefix []byte, maxKeyBytes uint) ([]byte, error) {
	if s.size == 0 {
		return nil, fastdb.InvalidArgument
	}
	if len(prefix) > math.MaxInt-s.size || uint(s.size+len(prefix)) > maxKeyBytes {
		return nil, fastdb.LimitExceeded
	}
	result := make([]byte, s.size+len(prefix))
	copy(result, s.header[:s.size])
	copy(result[s.size:], prefix)
	return result, nil
}

// DecodeKey verifies the complete scope and returns an owned copy of the
// original key.
func (s Space) DecodeKey(encoded []byte) ([]byte, error) {
	if s.size == 0 || len(encoded) <= s.size || !bytes.HasPrefix(encoded, s.header[:s.size]) {
		return nil, fastdb.InvalidArgument
	}
	return bytes.Clone(encoded[s.size:]), nil
}

// PrefixRange builds bounds for a page of matching logical keys. An optional
// after key must be in the prefix and is excluded from the page.
func (s Space) PrefixRange(prefix, after []byte, maxKeyBytes uint) (fastdb.Range, error) {
	start, err := s.EncodePrefix(prefix, maxKeyBytes)
	if err != nil {
		return fastdb.Range{}, err
	}
	end := bytes.Clone(start)
	for len(end) > 0 && end[len(end)-1] == 0xff {
		end = end[:len(end)-1]
	}
	// The format version is less than 0xff, so a successor always exists.
	end[len(end)-1]++
	bounds := fastdb.Range{Start: start, End: end}
	if len(after) != 0 {
		if !bytes.HasPrefix(after, prefix) {
			return fastdb.Range{}, fastdb.InvalidArgument
		}
		bounds.Start, err = s.EncodeKey(after, maxKeyBytes)
		bounds.StartExclusive = true
	}
	return bounds, err
}
