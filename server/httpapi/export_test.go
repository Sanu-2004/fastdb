//go:build linux

package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/kv"
	"github.com/Sanu-2004/fastdb/server/namespace"
	"github.com/Sanu-2004/fastdb/server/registry"
)

const rawExportPath = "/api/v1/databases/archive/export"
const rawExportInput = `{"format":"raw_jsonl"}`

func exportRequest(ctx context.Context, token, body string) *http.Request {
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1"+rawExportPath, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:31000"
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

func withExportRaw(t *testing.T, s *Server, work func(*fastdb.DB, *kv.Raw)) {
	t.Helper()
	lease, err := s.registry.Acquire("archive")
	check(t, err)
	defer lease.Release()
	check(t, lease.WithDB(func(db *fastdb.DB) error {
		raw, err := kv.Open(db)
		if err != nil {
			return err
		}
		work(db, raw)
		return nil
	}))
}

type exportFixtureLine struct {
	Type, Key, Value, Revision, Format, SHA256, Code string
	Count                                            int
}

func exportLines(t *testing.T, rec *httptest.ResponseRecorder) ([]exportFixtureLine, [][]byte) {
	t.Helper()
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/x-ndjson" ||
		rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected export response %d with headers %v", rec.Code, rec.Header())
	}
	body := rec.Body.Bytes()
	if len(body) == 0 || body[len(body)-1] != '\n' {
		t.Fatal("expected newline-terminated export")
	}
	raw := bytes.Split(body[:len(body)-1], []byte{'\n'})
	lines := make([]exportFixtureLine, len(raw))
	for i, line := range raw {
		check(t, json.Unmarshal(line, &lines[i]))
	}
	return lines, raw
}

func verifyExportEnd(t *testing.T, rec *httptest.ResponseRecorder, count int) []exportFixtureLine {
	t.Helper()
	lines, raw := exportLines(t, rec)
	if len(lines) != count+2 || lines[0].Type != "header" || lines[0].Format != "fastdb-raw-jsonl-v1" {
		t.Fatalf("expected a versioned header and %d records, got %d frames", count, len(lines))
	}
	digest := sha256.New()
	for i := 1; i <= count; i++ {
		if lines[i].Type != "record" {
			t.Fatalf("unexpected frame %d of type %q", i, lines[i].Type)
		}
		digest.Write(raw[i])
		digest.Write([]byte{'\n'})
	}
	end := lines[len(lines)-1]
	if end.Type != "end" || end.Count != count || end.SHA256 != hex.EncodeToString(digest.Sum(nil)) {
		t.Fatalf("invalid export completion frame: %+v", end)
	}
	return lines
}

func TestRawExportAuthorizationAndValidation(t *testing.T) {
	config, admin := authConfig(t)
	s, err := Open(config)
	check(t, err)
	t.Cleanup(func() { check(t, s.Shutdown(context.Background())) })
	for _, name := range []string{"archive", "other"} {
		_, err = s.registry.Create(name, fastdb.Options{Mode: fastdb.Memory})
		check(t, err)
	}
	reader, readToken, err := s.registry.IssueAPIKey("reader")
	check(t, err)
	writer, writeToken, err := s.registry.IssueAPIKey("writer")
	check(t, err)
	manager, manageToken, err := s.registry.IssueAPIKey("manager")
	check(t, err)
	check(t, s.registry.SetPermissions("archive", map[string]registry.Permission{
		reader.ID: registry.ReadOnly, writer.ID: registry.ReadWrite, manager.ID: registry.Admin,
	}))
	request := func(token, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := exportRequest(t.Context(), token, body)
		r.URL.Path = path
		rec := httptest.NewRecorder()
		s.http.Handler.ServeHTTP(rec, r)
		return rec
	}
	assertHTTP(t, request("", rawExportPath, rawExportInput).Result(), 401, "unauthorized")
	for _, token := range []string{readToken, writeToken} {
		assertHTTP(t, request(token, rawExportPath, rawExportInput).Result(), 403, "forbidden")
	}
	assertHTTP(t, request(manageToken, "/api/v1/databases/other/export", rawExportInput).Result(), 403, "forbidden")
	for _, body := range []string{`{}`, `{"format":"csv"}`, `{"format":"raw_jsonl","prefix":"AA=="}`} {
		assertHTTP(t, request(admin, rawExportPath, body).Result(), 400, "invalid_argument")
	}
	assertHTTP(t, request(admin, rawExportPath, `{"format":"raw_jsonl","path":"outside"}`).Result(), 400, "invalid_json")
	verifyExportEnd(t, request(manageToken, rawExportPath, rawExportInput), 0)
}

type exportHookWriter struct {
	http.ResponseWriter
	beforeFirstWrite func()
}

func (w *exportHookWriter) Write(data []byte) (int, error) {
	if hook := w.beforeFirstWrite; hook != nil {
		w.beforeFirstWrite = nil
		hook()
	}
	return w.ResponseWriter.Write(data)
}

func TestRawExportSnapshotAcrossPages(t *testing.T) {
	s, _ := openTestServer(t, 0)
	_, err := s.registry.Create("archive", fastdb.Options{Mode: fastdb.LSM})
	check(t, err)
	const count = 70
	revisions := make([]uint64, count)
	var captured uint64
	withExportRaw(t, s, func(db *fastdb.DB, raw *kv.Raw) {
		for i := range count {
			key, value := []byte{0, byte(i)}, []byte{0xff, 0, byte(i)}
			if i == 0 {
				value = nil
			}
			check(t, raw.Put(key, value))
			_, revision, err := raw.Get(key)
			check(t, err)
			revisions[i] = revision
		}
		check(t, raw.Put([]byte("other-prefix"), []byte("omit")))
		private, err := namespace.System().EncodeKey([]byte{0, 0}, 1024)
		check(t, err)
		check(t, db.Put(private, []byte("private metadata")))
		check(t, db.Flush())
		stats, err := db.Stats()
		check(t, err)
		captured = stats.Revision
	})
	rec := httptest.NewRecorder()
	w := &exportHookWriter{ResponseWriter: rec, beforeFirstWrite: func() {
		if rec.Header().Get("Content-Type") != "application/x-ndjson" {
			return
		}
		withExportRaw(t, s, func(_ *fastdb.DB, raw *kv.Raw) {
			check(t, raw.Put([]byte{0, 65}, []byte("changed")))
			check(t, raw.Delete([]byte{0, 66}))
			check(t, raw.Put([]byte{0, 80}, []byte("later insert")))
		})
	}}
	s.http.Handler.ServeHTTP(w, exportRequest(t.Context(), "", `{"format":"raw_jsonl","prefix":"AA"}`))
	lines := verifyExportEnd(t, rec, count)
	if lines[0].Revision != strconv.FormatUint(captured, 10) {
		t.Fatalf("wrong captured revision: %v", lines[0])
	}
	for i, row := range lines[1 : len(lines)-1] {
		key, err := base64.RawURLEncoding.DecodeString(row.Key)
		check(t, err)
		value, err := base64.RawURLEncoding.DecodeString(row.Value)
		check(t, err)
		want := []byte{0xff, 0, byte(i)}
		if i == 0 {
			want = nil
		}
		if !bytes.Equal(key, []byte{0, byte(i)}) || !bytes.Equal(value, want) ||
			row.Revision != strconv.FormatUint(revisions[i], 10) {
			t.Fatalf("unexpected exported row %d: %+v", i, row)
		}
	}
	rec = httptest.NewRecorder()
	s.http.Handler.ServeHTTP(rec, exportRequest(t.Context(), "", rawExportInput))
	verifyExportEnd(t, rec, count+1)
}

func TestRawExportByteLimitAndSnapshotRelease(t *testing.T) {
	s, _ := openTestServer(t, 0)
	_, err := s.registry.Create("archive", fastdb.Options{Mode: fastdb.Memory})
	check(t, err)
	withExportRaw(t, s, func(_ *fastdb.DB, raw *kv.Raw) {
		value := bytes.Repeat([]byte{0xff}, 768<<10)
		for i := range 6 {
			check(t, raw.Put([]byte{byte(i + 1)}, value))
		}
	})
	rec := httptest.NewRecorder()
	s.http.Handler.ServeHTTP(rec, exportRequest(t.Context(), "", rawExportInput))
	lines, _ := exportLines(t, rec)
	end := lines[len(lines)-1]
	if rec.Body.Len() > 4<<20 || len(lines) < 3 || end.Type != "error" || end.Code != "limit_exceeded" {
		t.Fatalf("expected bounded incomplete stream, got %d bytes across %d lines ending in %s/%s",
			rec.Body.Len(), len(lines), end.Type, end.Code)
	}
	for _, line := range lines {
		if line.Type == "end" {
			t.Fatal("incomplete stream contained a success marker")
		}
	}
	rec = httptest.NewRecorder()
	s.http.Handler.ServeHTTP(rec, exportRequest(t.Context(), "", `{"format":"raw_jsonl","prefix":"AQ"}`))
	verifyExportEnd(t, rec, 1)
}

func TestRawExportCancellationReleasesSnapshot(t *testing.T) {
	s, _ := openTestServer(t, 0)
	_, err := s.registry.Create("archive", fastdb.Options{Mode: fastdb.Memory})
	check(t, err)
	withExportRaw(t, s, func(_ *fastdb.DB, raw *kv.Raw) {
		check(t, raw.Put([]byte("one"), []byte("some data")))
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rec := httptest.NewRecorder()
	s.http.Handler.ServeHTTP(&exportHookWriter{ResponseWriter: rec, beforeFirstWrite: cancel},
		exportRequest(ctx, "", rawExportInput))
	lines, _ := exportLines(t, rec)
	if len(lines) != 1 || lines[0].Type != "header" {
		t.Fatalf("canceled export emitted %+v", lines)
	}
	rec = httptest.NewRecorder()
	s.http.Handler.ServeHTTP(rec, exportRequest(t.Context(), "", rawExportInput))
	verifyExportEnd(t, rec, 1)
}
