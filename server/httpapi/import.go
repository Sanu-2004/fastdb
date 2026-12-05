//go:build linux

package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/kv"
)

func (s *Server) importRaw(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	if hasQuery(r) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	if media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil ||
		media != rawExportContentType || len(params) != 0 {
		writeError(w, r, http.StatusUnsupportedMediaType, "unsupported_media_type", "use application/x-ndjson")
		return
	}
	if r.Body == nil {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	body := s.limitBody(w, r.Body, min(s.maxRequestBytes, maxRawExportBytes))
	var imported int
	var revision uint64
	err := s.withRaw(r, func(raw *kv.Raw) error {
		ops, err := readRawImport(r.Context(), body)
		if err != nil || len(ops) == 0 {
			return err
		}
		imported = len(ops)
		revision, err = raw.BatchRevision(ops)
		return err
	})
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		Imported int    `json:"imported"`
		Revision string `json:"revision"`
	}{imported, decimal(revision)})
}

type importLine struct {
	Type     string  `json:"type"`
	Format   *string `json:"format"`
	Revision *string `json:"revision"`
	Key      *string `json:"key"`
	Value    *string `json:"value"`
	Count    *int    `json:"count"`
	SHA256   *string `json:"sha256"`
}

func readRawImport(ctx context.Context, body io.Reader) ([]kv.Operation, error) {
	r := bufio.NewReader(body)
	_, head, err := readImportLine(ctx, r)
	if err != nil {
		return nil, err
	}
	if head.Type != "header" || head.Format == nil || *head.Format != "fastdb-raw-jsonl-v1" ||
		head.Revision == nil || head.Key != nil || head.Value != nil || head.Count != nil || head.SHA256 != nil {
		return nil, fastdb.InvalidArgument
	}
	captured, err := parseDecimal(*head.Revision)
	if err != nil {
		return nil, err
	}
	var ops []kv.Operation
	var last []byte
	digest := sha256.New()
	for {
		line, frame, err := readImportLine(ctx, r)
		if err != nil {
			return nil, err
		}
		if frame.Type == "end" {
			if frame.Count == nil || *frame.Count != len(ops) || frame.SHA256 == nil ||
				*frame.SHA256 != hex.EncodeToString(digest.Sum(nil)) ||
				frame.Key != nil || frame.Value != nil || frame.Revision != nil || frame.Format != nil {
				return nil, fastdb.InvalidArgument
			}
			_, err := r.ReadByte()
			if err != io.EOF {
				return nil, importReadError(ctx, err)
			}
			return ops, ctx.Err()
		}
		if len(ops) == maxRawExportRecords {
			return nil, fastdb.LimitExceeded
		}
		key, value, err := frame.record(captured)
		if err != nil || bytes.Compare(last, key) >= 0 {
			return nil, fastdb.InvalidArgument
		}
		ops = append(ops, kv.Operation{Kind: kv.Put, Key: key, Value: value})
		last = key
		digest.Write(line)
	}
}

func (f importLine) record(captured uint64) ([]byte, []byte, error) {
	if f.Type != "record" || f.Key == nil || f.Value == nil || f.Revision == nil ||
		f.Count != nil || f.SHA256 != nil || f.Format != nil {
		return nil, nil, fastdb.InvalidArgument
	}
	revision, err := parseDecimal(*f.Revision)
	if err != nil || revision == 0 || revision > captured {
		return nil, nil, fastdb.InvalidArgument
	}
	key, err := decodeBinary(*f.Key, false)
	if err != nil {
		return nil, nil, err
	}
	value, err := decodeBinary(*f.Value, true)
	return key, value, err
}

func readImportLine(ctx context.Context, r *bufio.Reader) ([]byte, importLine, error) {
	var frame importLine
	if err := ctx.Err(); err != nil {
		return nil, frame, err
	}
	line, err := r.ReadBytes('\n')
	if err != nil {
		return nil, frame, importReadError(ctx, err)
	}
	if json.Unmarshal(line, &frame, json.RejectUnknownMembers(true)) != nil {
		return nil, frame, fastdb.InvalidArgument
	}
	return line, frame, nil
}

func importReadError(ctx context.Context, err error) error {
	if canceled := ctx.Err(); canceled != nil {
		return canceled
	}
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		return &apiError{http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds the configured limit"}
	}
	return fastdb.InvalidArgument
}
