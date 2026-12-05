//go:build linux

package httpapi

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"regexp"
	"syscall"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const (
	studioIndexLimit = 1 << 20
	studioAssetLimit = 8 << 20
	studioTotalLimit = 32 << 20
	studioFileLimit  = 256
)

var studioAssetName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}\.(js|css)$`)

type studioBundle struct {
	page   []byte
	assets map[string]studioResource
}

type studioResource struct {
	data []byte
	etag string
}

// Load a bounded immutable copy before the server binds. Requests never use
// URL segments to open files and cannot observe a partially replaced bundle.
func loadStudio(directory string) (*studioBundle, error) {
	if directory == "" {
		return nil, nil
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, fmt.Errorf("open Studio directory: %w", err)
	}
	defer root.Close()
	page, err := readStudioResource(root, "index.html", studioIndexLimit)
	if err != nil {
		return nil, err
	}
	assets, err := root.OpenFile("assets", os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open Studio assets: %w", err)
	}
	defer assets.Close()
	entries, err := assets.ReadDir(studioFileLimit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("read Studio asset directory: %w", err)
	}
	if len(entries) > studioFileLimit {
		return nil, fmt.Errorf("Studio asset directory: %w", fastdb.LimitExceeded)
	}
	bundle := &studioBundle{page: page, assets: make(map[string]studioResource)}
	total := len(page)
	hasScript := false
	for _, entry := range entries {
		name := entry.Name()
		if !studioAssetName.MatchString(name) {
			continue
		}
		data, err := readStudioResource(root, path.Join("assets", name), min(studioAssetLimit, studioTotalLimit-total))
		if err != nil {
			return nil, err
		}
		total += len(data)
		bundle.assets[name] = studioResource{data: data, etag: fmt.Sprintf(`"%x"`, sha256.Sum256(data))}
		hasScript = hasScript || path.Ext(name) == ".js"
	}
	if !hasScript {
		return nil, fmt.Errorf("Studio bundle has no JavaScript asset: %w", fastdb.InvalidArgument)
	}
	return bundle, nil
}

func readStudioResource(root *os.Root, name string, limit int) ([]byte, error) {
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open Studio resource %q: %w", name, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat Studio resource %q: %w", name, err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, fmt.Errorf("Studio resource %q must be a nonempty regular file: %w", name, fastdb.InvalidArgument)
	}
	if info.Size() > int64(limit) {
		return nil, fmt.Errorf("Studio resource %q: %w", name, fastdb.LimitExceeded)
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("read Studio resource %q: %w", name, err)
	}
	if len(data) > limit {
		return nil, fmt.Errorf("Studio resource %q: %w", name, fastdb.LimitExceeded)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("Studio resource %q is empty: %w", name, fastdb.InvalidArgument)
	}
	return data, nil
}

func (s *Server) studioPage(w http.ResponseWriter, r *http.Request) {
	if !databaseReadRequest(w, r) {
		return
	}
	if s.studio == nil || (r.URL.EscapedPath() != "/studio" && r.URL.EscapedPath() != "/studio/") {
		writeAPIError(w, r, fastdb.NotFound)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	staticPageHeaders(w)
	if r.URL.Path == "/studio" {
		w.Header().Set("Location", "/studio/")
		w.WriteHeader(http.StatusPermanentRedirect)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(s.studio.page))
}

func (s *Server) studioAsset(w http.ResponseWriter, r *http.Request) {
	if !databaseReadRequest(w, r) {
		return
	}
	name := r.PathValue("asset")
	if s.studio == nil || r.URL.EscapedPath() != "/studio/assets/"+name {
		writeAPIError(w, r, fastdb.NotFound)
		return
	}
	resource, ok := s.studio.assets[name]
	if !ok {
		writeAPIError(w, r, fastdb.NotFound)
		return
	}
	mediaType := "text/javascript; charset=utf-8"
	if path.Ext(name) == ".css" {
		mediaType = "text/css; charset=utf-8"
	}
	staticPageHeaders(w)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("ETag", resource.etag)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(resource.data))
}
