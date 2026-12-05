//go:build linux

package httpapi

import (
	"bytes"
	"encoding/base64"
	"mime"
	"net/http"
	"strconv"
	"strings"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/kv"
	"github.com/Sanu-2004/fastdb/server/registry"
)

const (
	maxKVBatchOperations = 1024
	defaultKVScanLimit   = 100
	maxKVScanLimit       = 256
	binaryMediaType      = "application/octet-stream"
	rawIncarnationHeader = "FastDB-Database-Incarnation"
)

var binaryEncoding = base64.RawURLEncoding.Strict()

func decodeBinary(input string, allowEmpty bool) ([]byte, error) {
	data, err := binaryEncoding.DecodeString(input)
	if err != nil || (!allowEmpty && len(data) == 0) || binaryEncoding.EncodeToString(data) != input {
		return nil, fastdb.InvalidArgument
	}
	return data, nil
}

func decimal(value uint64) string { return strconv.FormatUint(value, 10) }

func parseDecimal(input string) (uint64, error) {
	value, err := strconv.ParseUint(input, 10, 64)
	if err != nil || decimal(value) != input {
		return 0, fastdb.InvalidArgument
	}
	return value, nil
}

func writeNoContent(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) withRaw(r *http.Request, work func(*kv.Raw) error) error {
	return s.withRawIncarnation(r, func(raw *kv.Raw, _ string) error { return work(raw) })
}

func (s *Server) withRawIncarnation(r *http.Request, work func(*kv.Raw, string) error) error {
	expected := r.Header.Values(rawIncarnationHeader)
	if len(expected) > 1 || (len(expected) == 1 && !registry.ValidID(expected[0])) {
		return fastdb.InvalidArgument
	}
	return s.withDatabaseIncarnation(r, func(db *fastdb.DB, incarnation string) error {
		if len(expected) == 1 && expected[0] != incarnation {
			return fastdb.Conflict
		}
		raw, err := kv.Open(db)
		if err != nil {
			return err
		}
		return work(raw, incarnation)
	})
}

func (s *Server) kvKey(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete:
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "use GET, HEAD, PUT or DELETE")
		return
	}
	if hasQuery(r) || (r.Method != http.MethodPut && hasBody(r)) {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}
	encoded := r.PathValue("key")
	escaped := r.URL.EscapedPath()
	key, err := decodeBinary(encoded, false)
	if err != nil || escaped[strings.LastIndexByte(escaped, '/')+1:] != encoded {
		writeAPIError(w, r, fastdb.InvalidArgument)
		return
	}

	var value []byte
	var revision, expiry uint64
	var incarnation string
	if r.Method == http.MethodPut {
		media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != binaryMediaType || len(params) != 0 {
			writeError(w, r, http.StatusUnsupportedMediaType, "unsupported_media_type", "use application/octet-stream")
			return
		}
		value, err = s.readRequestBody(w, r)
		if err != nil {
			writeAPIError(w, r, err)
			return
		}
	}
	err = s.withRawIncarnation(r, func(raw *kv.Raw, identity string) error {
		incarnation = identity
		switch r.Method {
		case http.MethodPut:
			revision, err = raw.BatchRevision([]kv.Operation{{Kind: kv.Put, Key: key, Value: value}})
		case http.MethodDelete:
			err = raw.Delete(key)
		default:
			value, revision, expiry, err = raw.GetWithMetadata(key)
		}
		return err
	})
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	switch r.Method {
	case http.MethodPut:
		w.Header().Set("ETag", strconv.Quote(decimal(revision)))
		writeNoContent(w)
	case http.MethodDelete:
		writeNoContent(w)
	default:
		if int64(len(value)) > s.maxRequestBytes {
			writeAPIError(w, r, fastdb.LimitExceeded)
			return
		}
		w.Header().Set("ETag", strconv.Quote(decimal(revision)))
		w.Header().Set("Content-Type", binaryMediaType)
		w.Header().Set(rawIncarnationHeader, incarnation)
		w.Header().Set("FastDB-Expires-At-Ms", decimal(expiry))
		w.Header().Set("Content-Length", strconv.Itoa(len(value)))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(value)
		}
	}
}

type kvBatchOperation struct {
	Op       string  `json:"op"`
	Key      string  `json:"key"`
	Value    *string `json:"value"`
	TTL      *string `json:"ttl_ms"`
	Revision *string `json:"revision"`
}

func (input kvBatchOperation) operation() (kv.Operation, error) {
	key, err := decodeBinary(input.Key, false)
	if err != nil {
		return kv.Operation{}, err
	}
	op := kv.Operation{Key: key}
	switch input.Op {
	case "put":
		if input.Value == nil || input.Revision != nil {
			return kv.Operation{}, fastdb.InvalidArgument
		}
		op.Kind = kv.Put
		op.Value, err = decodeBinary(*input.Value, true)
		if err == nil && input.TTL != nil {
			op.TTLMS, err = parseDecimal(*input.TTL)
		}
	case "delete":
		if input.Value != nil || input.TTL != nil || input.Revision != nil {
			return kv.Operation{}, fastdb.InvalidArgument
		}
		op.Kind = kv.Delete
	case "expect":
		if input.Value != nil || input.TTL != nil || input.Revision == nil {
			return kv.Operation{}, fastdb.InvalidArgument
		}
		op.Kind = kv.Expect
		op.Revision, err = parseDecimal(*input.Revision)
	default:
		return kv.Operation{}, fastdb.InvalidArgument
	}
	return op, err
}

func (s *Server) kvBatch(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Operations []kvBatchOperation `json:"operations"`
	}
	if err := s.decodeAction(w, r, &input); err != nil {
		writeAPIError(w, r, err)
		return
	}
	if len(input.Operations) > maxKVBatchOperations {
		writeAPIError(w, r, fastdb.LimitExceeded)
		return
	}
	ops := make([]kv.Operation, 0, len(input.Operations))
	for _, action := range input.Operations {
		op, err := action.operation()
		if err != nil {
			writeAPIError(w, r, err)
			return
		}
		ops = append(ops, op)
	}
	s.commitKV(w, r, ops)
}

func (s *Server) kvCAS(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Key              string  `json:"key"`
		ExpectedRevision *string `json:"expected_revision"`
		Value            *string `json:"value"`
	}
	if err := s.decodeAction(w, r, &input); err != nil {
		writeAPIError(w, r, err)
		return
	}
	expect, err := (kvBatchOperation{Op: "expect", Key: input.Key, Revision: input.ExpectedRevision}).operation()
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	put, err := (kvBatchOperation{Op: "put", Key: input.Key, Value: input.Value}).operation()
	if err != nil {
		writeAPIError(w, r, err)
		return
	}
	s.commitKV(w, r, []kv.Operation{expect, put})
}

func (s *Server) decodeAction(w http.ResponseWriter, r *http.Request, input any) error {
	if hasQuery(r) {
		return fastdb.InvalidArgument
	}
	return s.decodeJSON(w, r, input)
}

func (s *Server) commitKV(w http.ResponseWriter, r *http.Request, ops []kv.Operation) {
	var revision uint64
	if err := s.withRaw(r, func(raw *kv.Raw) error {
		committed, err := raw.BatchRevision(ops)
		revision = committed
		return err
	}); err != nil {
		writeAPIError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		Revision string `json:"revision"`
	}{Revision: decimal(revision)})
}

type kvScanRequest struct {
	Prefix *string `json:"prefix"`
	Start  *string `json:"start"`
	End    *string `json:"end"`
	After  *string `json:"after"`
	Limit  *uint   `json:"limit"`
}

func optionalBinary(input *string, allowEmpty bool) ([]byte, error) {
	if input == nil {
		return nil, nil
	}
	return decodeBinary(*input, allowEmpty)
}

func (input kvScanRequest) scan(raw *kv.Raw) (kv.Page, error) {
	limit := uint(defaultKVScanLimit)
	if input.Limit != nil {
		limit = *input.Limit
	}
	if limit == 0 {
		return kv.Page{}, fastdb.InvalidArgument
	}
	if limit > maxKVScanLimit {
		return kv.Page{}, fastdb.LimitExceeded
	}
	after, err := optionalBinary(input.After, false)
	if err != nil {
		return kv.Page{}, err
	}
	if input.Start == nil && input.End == nil {
		prefix, err := optionalBinary(input.Prefix, true)
		if err != nil {
			return kv.Page{}, err
		}
		return raw.ScanPrefix(prefix, after, limit)
	}
	if input.Prefix != nil {
		return kv.Page{}, fastdb.InvalidArgument
	}
	start, err := optionalBinary(input.Start, false)
	if err != nil {
		return kv.Page{}, err
	}
	end, err := optionalBinary(input.End, false)
	if err != nil {
		return kv.Page{}, err
	}
	if end != nil && (bytes.Compare(start, end) >= 0 || bytes.Compare(after, end) >= 0) ||
		after != nil && bytes.Compare(after, start) < 0 {
		return kv.Page{}, fastdb.InvalidArgument
	}
	if after != nil {
		start = after
	}
	return raw.ScanRange(fastdb.Range{Start: start, End: end, StartExclusive: after != nil}, limit)
}

type kvScanRecord struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Revision string `json:"revision"`
}

func (s *Server) kvScan(w http.ResponseWriter, r *http.Request) {
	var input kvScanRequest
	if err := s.decodeAction(w, r, &input); err != nil {
		writeAPIError(w, r, err)
		return
	}
	var page kv.Page
	var incarnation string
	if err := s.withRawIncarnation(r, func(raw *kv.Raw, identity string) error {
		incarnation = identity
		data, err := input.scan(raw)
		page = data
		return err
	}); err != nil {
		writeAPIError(w, r, err)
		return
	}
	// All variable fields are ASCII. Include room for JSON punctuation,
	// the longest revision, and a repeated last key as continuation.
	cost := int64(64)
	for _, row := range page.Records {
		cost += int64(binaryEncoding.EncodedLen(len(row.Key))) +
			int64(binaryEncoding.EncodedLen(len(row.Value))) + 64
	}
	if page.More {
		cost += int64(binaryEncoding.EncodedLen(len(page.Records[len(page.Records)-1].Key)))
	}
	if cost > s.maxRequestBytes {
		writeAPIError(w, r, fastdb.LimitExceeded)
		return
	}
	output := struct {
		Records   []kvScanRecord `json:"records"`
		More      bool           `json:"more"`
		NextAfter string         `json:"next_after,omitempty"`
	}{Records: make([]kvScanRecord, 0, len(page.Records)), More: page.More}
	for _, row := range page.Records {
		output.Records = append(output.Records, kvScanRecord{
			Key:      binaryEncoding.EncodeToString(row.Key),
			Value:    binaryEncoding.EncodeToString(row.Value),
			Revision: decimal(row.Revision),
		})
	}
	if page.More {
		output.NextAfter = output.Records[len(output.Records)-1].Key
	}
	w.Header().Set(rawIncarnationHeader, incarnation)
	writeJSON(w, r, http.StatusOK, output)
}
