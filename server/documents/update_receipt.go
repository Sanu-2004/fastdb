package documents

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

const (
	updateReceiptVersion   = 1
	updateReceiptMaxBytes  = 64 << 10
	updateReceiptTTLMillis = 10 * 60 * 1000
)

var (
	ErrIdempotencyConflict = errors.New("idempotency key belongs to a different request")
	ErrIdempotencyCapacity = errors.New("idempotency receipt slot is in use")
)

type receiptImage struct {
	Version     int               `json:"version"`
	Token       [sha256.Size]byte `json:"token"`
	Fingerprint [sha256.Size]byte `json:"fingerprint"`
	JSON        json.RawMessage   `json:"document"`
	Warnings    []Violation       `json:"warnings,omitempty"`
	Truncated   bool              `json:"truncated,omitempty"`
}

type updateReceipt struct {
	key   []byte
	image receiptImage
}

// UpdateOnce atomically stores a typed update and its retry receipt.
// token identifies a caller-scoped idempotency key. The caller must enforce
// authorization and bind its principal to token. The original revision is
// required on every attempt, including replay.
func (s *Store) UpdateOnce(collection, id string, expected uint64, input []byte, token [sha256.Size]byte) (Document, error) {
	if expected == 0 || !validID(id) {
		return Document{}, fastdb.InvalidArgument
	}
	if uint(len(input)) > s.docBytes {
		return Document{}, fastdb.LimitExceeded
	}
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return Document{}, err
	}
	key, err := s.documentKey(entry, id)
	if err != nil {
		return Document{}, err
	}
	// One byte selects one of 256 database-wide slots. A live collision
	// applies backpressure without removing another request's receipt.
	receiptKey, err := namespace.System().EncodeKey([]byte{'i', 'd', updateReceiptVersion, token[0]}, s.keyBytes)
	if err != nil {
		return Document{}, err
	}
	digest := sha256.New()
	digest.Write(entry.ID[:])
	digest.Write(binary.LittleEndian.AppendUint64(nil, expected))
	bodyHash := sha256.Sum256(input)
	digest.Write(bodyHash[:])
	digest.Write([]byte(id))
	receipt := updateReceipt{key: receiptKey, image: receiptImage{
		Version: updateReceiptVersion, Token: token, Fingerprint: [sha256.Size]byte(digest.Sum(nil)),
	}}
	read := func() (Document, error) {
		return s.readUpdateReceipt(entry, id, receipt)
	}
	if existing, err := read(); !errors.Is(err, fastdb.NotFound) {
		return existing, err
	}
	edits, conditions, err := s.decodeUpdate(input)
	if err != nil {
		return Document{}, err
	}
	object, revision, err := s.prepareTypedUpdate(entry, key, id, expected, edits, conditions)
	var result Document
	if err == nil {
		var encoded []byte
		encoded, err = s.encodeDocument(object)
		if err == nil {
			result, err = s.writeDocumentWithReceipt(entry, key, id, revision, encoded, object, &receipt)
		}
	}
	// A competing attempt may have committed before the document read
	// or the batch check. Return its durable receipt if present.
	if errors.Is(err, fastdb.Conflict) {
		if existing, receiptErr := read(); !errors.Is(receiptErr, fastdb.NotFound) {
			return existing, receiptErr
		}
	}
	return result, err
}

func (s *Store) readUpdateReceipt(entry collections.Entry, id string, receipt updateReceipt) (Document, error) {
	value, revision, err := s.db.Get(receipt.key)
	if err != nil {
		return Document{}, err
	}
	var image receiptImage
	if len(value) > updateReceiptMaxBytes || json.Unmarshal(value, &image) != nil ||
		image.Version != updateReceiptVersion || revision == 0 || revision == math.MaxUint64 {
		return Document{}, fastdb.Corruption
	}
	if image.Token != receipt.image.Token {
		return Document{}, ErrIdempotencyCapacity
	}
	if image.Fingerprint != receipt.image.Fingerprint {
		return Document{}, ErrIdempotencyConflict
	}
	if _, err := s.storedObject(image.JSON, id); err != nil {
		return Document{}, err
	}
	if err := s.checkCollection(entry); err != nil {
		return Document{}, err
	}
	// The receipt immediately precedes its document in the same batch.
	return Document{ID: id, Revision: revision + 1, JSON: image.JSON, Warnings: image.Warnings, WarningsTruncated: image.Truncated}, nil
}

func (receipt *updateReceipt) stage(batch *fastdb.Batch) error {
	value, err := json.Marshal(receipt.image)
	if err != nil {
		return err
	}
	if len(value) > updateReceiptMaxBytes {
		return fastdb.LimitExceeded
	}
	if err := batch.Expect(receipt.key, fastdb.ExpectAbsent); err != nil {
		return err
	}
	return batch.PutWithTTL(receipt.key, value, updateReceiptTTLMillis)
}
