//go:build linux

package registry

import (
	"bytes"
	"encoding/json"
	jsonV2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const (
	catalogName    = "registry.json"
	tempName       = "registry.tmp"
	catalogVersion = 1
	maxCatalogSize = 1 << 20
)

type catalog struct {
	Version int            `json:"version"`
	Entries []Entry        `json:"entries"`
	APIKeys []apiKeyRecord `json:"api_keys,omitempty"`
}

type catalogState struct {
	entries map[string]Entry
	keys    map[string]apiKeyRecord
}

func readCatalog(rootFD int) (catalogState, error) {
	fd, err := syscall.Openat(rootFD, catalogName, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) {
		return catalogState{entries: make(map[string]Entry), keys: make(map[string]apiKeyRecord)}, nil
	}
	if err != nil {
		return catalogState{}, fmt.Errorf("open registry catalog: %w", err)
	}
	file := os.NewFile(uintptr(fd), catalogName)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return catalogState{}, fmt.Errorf("stat registry catalog: %w", err)
	}
	stat := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 ||
		stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return catalogState{}, fmt.Errorf("%w: registry catalog must be a private regular file", fastdb.Corruption)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxCatalogSize+1))
	if err != nil {
		return catalogState{}, fmt.Errorf("read registry catalog: %w", err)
	}
	if len(data) > maxCatalogSize {
		return catalogState{}, fmt.Errorf("%w: registry catalog exceeds %d bytes", fastdb.Corruption, maxCatalogSize)
	}

	var image struct {
		Version int             `json:"version"`
		Entries json.RawMessage `json:"entries"`
		APIKeys json.RawMessage `json:"api_keys"`
	}
	if err := jsonV2.Unmarshal(data, &image, jsonV2.RejectUnknownMembers(true)); err != nil {
		return catalogState{}, fmt.Errorf("%w: invalid registry catalog", fastdb.Corruption)
	}
	if image.Version != catalogVersion {
		return catalogState{}, fmt.Errorf("%w: invalid registry version", fastdb.Corruption)
	}
	entries, err := readEntries(image.Entries)
	if err != nil {
		return catalogState{}, err
	}
	keys, err := readAPIKeys(image.APIKeys)
	return catalogState{entries: entries, keys: keys}, err
}

func readEntries(data json.RawMessage) (map[string]Entry, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if token, err := decoder.Token(); err != nil || token != json.Delim('[') {
		return nil, fmt.Errorf("%w: registry entries must be an array", fastdb.Corruption)
	}
	names := make(map[string]Entry)
	ids := make(map[string]struct{})
	for decoder.More() {
		if len(names) >= maxEntries {
			return nil, fmt.Errorf("%w: registry exceeds %d entries", fastdb.Corruption, maxEntries)
		}
		var entry Entry
		if err := decoder.Decode(&entry); err != nil {
			return nil, fmt.Errorf("%w: decode registry entry: %v", fastdb.Corruption, err)
		}
		_, duplicateName := names[entry.Name]
		_, duplicateID := ids[entry.ID]
		if !databaseName.MatchString(entry.Name) || !databaseID.MatchString(entry.ID) ||
			duplicateName || duplicateID || !validState(entry.State) || !validPermissions(entry.Permissions) {
			return nil, fmt.Errorf("%w: invalid registry entry or duplicate name or ID", fastdb.Corruption)
		}
		options := fastdb.Options{Mode: entry.Config.Mode, Config: &entry.Config}
		config, err := resolveConfig(options)
		if errors.Is(err, fastdb.InvalidArgument) || (err == nil && config != entry.Config) {
			return nil, fmt.Errorf("%w: invalid configuration of %q", fastdb.Corruption, entry.Name)
		}
		if err != nil {
			return nil, fmt.Errorf("resolve configuration of %q: %w", entry.Name, err)
		}
		names[entry.Name] = entry
		ids[entry.ID] = struct{}{}
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim(']') {
		return nil, fmt.Errorf("%w: incomplete registry entries", fastdb.Corruption)
	}
	return names, nil
}

func writeCatalog(root *os.File, entries []Entry, keys []apiKeyRecord, syncRoot func() error) error {
	data, err := json.Marshal(catalog{Version: catalogVersion, Entries: entries, APIKeys: keys})
	if err != nil {
		return fmt.Errorf("encode registry catalog: %w", err)
	}
	if len(data) > maxCatalogSize {
		return fastdb.LimitExceeded
	}
	rootFD := int(root.Fd())
	fd, err := syscall.Openat(rootFD, tempName, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return fmt.Errorf("create staged registry catalog: %w", err)
	}
	file := os.NewFile(uintptr(fd), tempName)
	if err := finishStagedFile(file, data); err != nil {
		return errors.Join(err, syscall.Unlinkat(rootFD, tempName))
	}
	if err := syscall.Renameat(rootFD, tempName, rootFD, catalogName); err != nil {
		return errors.Join(fmt.Errorf("publish registry catalog: %w", err), syscall.Unlinkat(rootFD, tempName))
	}
	if err := syncRoot(); err != nil {
		return fmt.Errorf("%w: sync published registry catalog: %w", fastdb.CommitUncertain, err)
	}
	return nil
}

func finishStagedFile(file *os.File, data []byte) error {
	if _, err := file.Write(data); err != nil {
		return errors.Join(fmt.Errorf("write staged registry catalog: %w", err), file.Close())
	}
	return errors.Join(file.Sync(), file.Close())
}
