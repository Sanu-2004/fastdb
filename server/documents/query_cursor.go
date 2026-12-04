package documents

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

const (
	queryCursorLifetime = 5 * time.Minute
	queryCursorVersion  = 1
	queryCursorHeader   = 1 + len(namespace.CollectionID{}) + 8 + 8 + sha256.Size
	maxQueryCursorBytes = queryCursorHeader + maxIDBytes + sha256.Size
	maxQueryCursorToken = (maxQueryCursorBytes*8 + 5) / 6
)

type queryCursor struct {
	anchor   string
	revision uint64
	expires  int64
}

func (s *Store) encodeQueryCursor(collection namespace.CollectionID, digest [sha256.Size]byte, cursor queryCursor) string {
	data := make([]byte, 0, queryCursorHeader+len(cursor.anchor)+sha256.Size)
	data = append(data, queryCursorVersion)
	data = append(data, collection[:]...)
	data = binary.BigEndian.AppendUint64(data, cursor.revision)
	data = binary.BigEndian.AppendUint64(data, uint64(cursor.expires))
	data = append(data, digest[:]...)
	data = append(data, cursor.anchor...)
	mac := hmac.New(sha256.New, s.cursorKey[:])
	mac.Write(data)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(data))
}

func (s *Store) decodeQueryCursor(collection namespace.CollectionID, digest [sha256.Size]byte, token string) (queryCursor, error) {
	if len(token) > maxQueryCursorToken {
		return queryCursor{}, fastdb.InvalidArgument
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(data) <= queryCursorHeader+sha256.Size || len(data) > maxQueryCursorBytes {
		return queryCursor{}, fastdb.InvalidArgument
	}
	message, signature := data[:len(data)-sha256.Size], data[len(data)-sha256.Size:]
	mac := hmac.New(sha256.New, s.cursorKey[:])
	mac.Write(message)
	if !hmac.Equal(mac.Sum(nil), signature) || message[0] != queryCursorVersion {
		return queryCursor{}, fastdb.InvalidArgument
	}
	collectionEnd := 1 + len(collection)
	if !hmac.Equal(message[1:collectionEnd], collection[:]) ||
		!hmac.Equal(message[collectionEnd+16:queryCursorHeader], digest[:]) ||
		!validID(string(message[queryCursorHeader:])) {
		return queryCursor{}, fastdb.InvalidArgument
	}
	cursor := queryCursor{
		revision: binary.BigEndian.Uint64(message[collectionEnd:]),
		expires:  int64(binary.BigEndian.Uint64(message[collectionEnd+8:])),
		anchor:   string(message[queryCursorHeader:]),
	}
	if time.Now().Unix() >= cursor.expires {
		return queryCursor{}, fastdb.Conflict
	}
	return cursor, nil
}
