//go:build linux

package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"hash"
	"io"
	"net/http"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

const (
	rawExportPageSize    = 64
	maxRawExportRecords  = 4096
	maxRawExportBytes    = 4 << 20
	exportTerminalBytes  = 128
	rawExportContentType = "application/x-ndjson"
)

func (s *Server) exportRaw(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	if hasQuery(r) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	var input struct {
		Format string `json:"format"`
		Prefix string `json:"prefix"`
	}
	if err := s.decodeJSON(w, r, &input); err != nil {
		writeAPIError(w, r, err)
		return
	}
	prefix, err := decodeBinary(input.Prefix, true)
	if err != nil || input.Format != "raw_jsonl" {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	if err := s.withDatabase(r, func(db *fastdb.DB) error {
		return writeRawExport(w, r.Context(), db, prefix)
	}); err != nil {
		writeAPIError(w, r, err)
	}
}

func writeRawExport(w http.ResponseWriter, ctx context.Context, db *fastdb.DB, prefix []byte) error {
	config, err := db.Config()
	if err != nil {
		return err
	}
	scope := namespace.Raw()
	bounds, err := scope.PrefixRange(prefix, nil, config.Limits.MaxKeyBytes)
	if err != nil {
		return err
	}
	view, err := db.Snapshot()
	if err != nil {
		return err
	}
	defer view.Close()
	revision, err := view.Revision()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	w.Header().Set("Content-Type", rawExportContentType)
	w.Header().Set("Cache-Control", "no-store")
	stream := rawExportStream{out: w, digest: sha256.New()}
	err = stream.frame(struct {
		Type     string `json:"type"`
		Format   string `json:"format"`
		Revision string `json:"revision"`
	}{"header", "fastdb-raw-jsonl-v1", decimal(revision)})
	if err == nil {
		limit := min(config.Limits.MaxScanRecords, rawExportPageSize)
		err = stream.records(ctx, view, scope, bounds, limit)
	}
	if stream.failed || ctx.Err() != nil {
		return nil
	}
	// The HTTP response may have started. A terminal frame distinguishes a
	// usable export from a partial stream regardless of the HTTP status.
	if err != nil {
		_ = stream.frame(struct {
			Type string `json:"type"`
			Code string `json:"code"`
		}{"error", resolveAPIError(err).code})
		return nil
	}
	_ = stream.frame(struct {
		Type   string `json:"type"`
		Count  int    `json:"count"`
		SHA256 string `json:"sha256"`
	}{"end", stream.count, hex.EncodeToString(stream.digest.Sum(nil))})
	return nil
}

type rawExportStream struct {
	out          io.Writer
	digest       hash.Hash
	bytes, count int
	failed       bool
}

func (s *rawExportStream) write(line []byte) error {
	n, err := s.out.Write(line)
	s.bytes += n
	if err == nil && n != len(line) {
		err = io.ErrShortWrite
	}
	s.failed = err != nil
	return err
}

func (s *rawExportStream) frame(value any) error {
	line, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return s.write(append(line, '\n'))
}

func (s *rawExportStream) records(ctx context.Context, view *fastdb.Snapshot, scope namespace.Space, bounds fastdb.Range, limit uint) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := view.ScanRange(bounds, limit)
		if errors.Is(err, fastdb.LimitExceeded) && limit > 1 {
			// The native scan also enforces a byte and memory budget.
			limit /= 2
			continue
		}
		if err != nil {
			return err
		}
		last, more, err := s.writePage(ctx, scope, page)
		if err != nil || !more {
			return err
		}
		bounds.Start, bounds.StartExclusive = last, true
	}
}

func (s *rawExportStream) writePage(ctx context.Context, scope namespace.Space, page *fastdb.Iterator) ([]byte, bool, error) {
	defer page.Close()
	var last []byte
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		row, err := page.Next()
		if err == io.EOF {
			more, err := page.HasMore()
			return last, more, err
		}
		if err != nil {
			return nil, false, err
		}
		key, err := scope.DecodeKey(row.Key)
		if err != nil {
			return nil, false, fastdb.Corruption
		}
		if err := s.record(key, row.Value, row.Revision); err != nil {
			return nil, false, err
		}
		last = row.Key
	}
}

func (s *rawExportStream) record(key, value []byte, revision uint64) error {
	// Check the encoded payload before allocating strings or JSON bytes.
	remaining := maxRawExportBytes - exportTerminalBytes - s.bytes
	if s.count == maxRawExportRecords || len(key) > remaining || len(value) > remaining ||
		binaryEncoding.EncodedLen(len(key))+binaryEncoding.EncodedLen(len(value)) > remaining {
		return fastdb.LimitExceeded
	}
	body, err := json.Marshal(struct {
		Type     string `json:"type"`
		Key      string `json:"key"`
		Value    string `json:"value"`
		Revision string `json:"revision"`
	}{"record", binaryEncoding.EncodeToString(key), binaryEncoding.EncodeToString(value), decimal(revision)})
	if err != nil {
		return err
	}
	line := append(body, '\n')
	if len(line) > remaining {
		return fastdb.LimitExceeded
	}
	if err := s.write(line); err != nil {
		return err
	}
	s.digest.Write(line)
	s.count++
	return nil
}
