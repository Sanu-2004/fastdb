//go:build linux

package registry

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"maps"
	"slices"
	"sync"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const maxAPIKeys = 128

// ErrAccessDenied covers both absent and ungranted registrations.
var ErrAccessDenied = errors.New("database access denied")

// APIKey is the public metadata of one named service credential.
type APIKey struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type apiKeyRecord struct {
	APIKey
	Digest string `json:"sha256"`
	hash   [sha256.Size]byte
}

func readAPIKeys(data []byte) (map[string]apiKeyRecord, error) {
	keys := make(map[string]apiKeyRecord)
	if len(data) == 0 {
		return keys, nil
	}
	input := bytes.TrimSpace(data)
	var records []apiKeyRecord
	if len(input) == 0 || input[0] != '[' ||
		json.Unmarshal(input, &records, json.RejectUnknownMembers(true)) != nil || len(records) > maxAPIKeys {
		return nil, fastdb.Corruption
	}
	names := make(map[string]bool, len(records))
	digests := make(map[string]bool, len(records))
	for _, record := range records {
		if !ValidID(record.ID) || !ValidName(record.Name) || keys[record.ID].ID != "" ||
			names[record.Name] || digests[record.Digest] || len(record.Digest) != hex.EncodedLen(sha256.Size) {
			return nil, fastdb.Corruption
		}
		if _, err := hex.Decode(record.hash[:], []byte(record.Digest)); err != nil ||
			hex.EncodeToString(record.hash[:]) != record.Digest || record.hash == ([sha256.Size]byte{}) {
			return nil, fastdb.Corruption
		}
		keys[record.ID], names[record.Name], digests[record.Digest] = record, true, true
	}
	return keys, nil
}

func orderedAPIKeys(keys map[string]apiKeyRecord) []apiKeyRecord {
	result := slices.Collect(maps.Values(keys))
	slices.SortFunc(result, func(a, b apiKeyRecord) int { return cmp.Compare(a.Name, b.Name) })
	return result
}

// IssueAPIKey publishes a digest and returns the bearer secret once. The
// new ID has no database grants until a server administrator assigns them.
func (r *Registry) IssueAPIKey(name string) (APIKey, string, error) {
	if !ValidName(name) {
		return APIKey{}, "", fastdb.InvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.usable(); err != nil {
		return APIKey{}, "", err
	}
	if len(r.keys) >= maxAPIKeys {
		return APIKey{}, "", fastdb.LimitExceeded
	}
	id, err := newDatabaseID()
	if err != nil {
		return APIKey{}, "", err
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return APIKey{}, "", err
	}
	hash := sha256.Sum256(secret[:])
	for _, key := range r.keys {
		if key.Name == name || key.ID == id || key.hash == hash {
			return APIKey{}, "", fastdb.Conflict
		}
	}
	key := APIKey{ID: id, Name: name}
	next := maps.Clone(r.keys)
	next[id] = apiKeyRecord{APIKey: key, Digest: hex.EncodeToString(hash[:]), hash: hash}
	if err := r.publishCatalog(r.entries, next); err != nil {
		return APIKey{}, "", err
	}
	return key, base64.RawURLEncoding.EncodeToString(secret[:]), nil
}

// ListAPIKeys copies public metadata without any bearer secrets or digests.
func (r *Registry) ListAPIKeys() ([]APIKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.usable(); err != nil {
		return nil, err
	}
	result := make([]APIKey, 0, len(r.keys))
	for _, key := range orderedAPIKeys(r.keys) {
		result = append(result, key.APIKey)
	}
	return result, nil
}

// AuthenticateAPIKey resolves a computed bearer digest against active keys.
func (r *Registry) AuthenticateAPIKey(hash [sha256.Size]byte) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.usable(); err != nil {
		return "", err
	}
	var id string
	for _, key := range r.keys {
		if subtle.ConstantTimeCompare(key.hash[:], hash[:]) == 1 {
			id = key.ID
		}
	}
	if id == "" {
		return "", fastdb.NotFound
	}
	return id, nil
}

// RevokeAPIKey removes the credential and all of its grants in one publication.
func (r *Registry) RevokeAPIKey(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.usable(); err != nil {
		return err
	}
	if !ValidID(id) {
		return fastdb.InvalidArgument
	}
	if r.keys[id].ID == "" {
		return fastdb.NotFound
	}
	keys := maps.Clone(r.keys)
	delete(keys, id)
	entries := maps.Clone(r.entries)
	for name, entry := range entries {
		if _, granted := entry.Permissions[id]; granted {
			entry = copyEntry(entry)
			delete(entry.Permissions, id)
			entries[name] = entry
		}
	}
	return r.publishCatalog(entries, keys)
}

// SetAPIKeyGrants replaces grants and requires all principals to be active keys.
func (r *Registry) SetAPIKeyGrants(name string, grants map[string]Permission) error {
	return r.SetAPIKeyGrantsIf(name, "", nil, grants)
}

// SetAPIKeyGrantsIf checks the selected registration and reviewed assignments
// under the same lock as their replacement. A nil expected map disables that check.
func (r *Registry) SetAPIKeyGrantsIf(name, expectedID string, expected, grants map[string]Permission) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.usable(); err != nil {
		return err
	}
	entry, ok := r.entries[name]
	if !ok {
		return fastdb.NotFound
	}
	if (expectedID != "" && entry.ID != expectedID) ||
		(expected != nil && !maps.Equal(expected, entry.Permissions)) {
		return fastdb.Conflict
	}
	for id := range grants {
		if r.keys[id].ID == "" {
			return fastdb.InvalidArgument
		}
	}
	return r.setPermissions(name, grants)
}

// PinAccess authorizes one request and prevents registration replacement until
// its release function runs. Revocation stops new admissions.
func (r *Registry) PinAccess(name, id string, required Permission) (func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.usable(); err != nil {
		return nil, err
	}
	entry, ok := r.entries[name]
	if !ok || entry.State == Deleting || r.keys[id].ID == "" ||
		!permits(entry.Permissions[id], required) {
		return nil, ErrAccessDenied
	}
	r.accessPins[entry.ID]++
	return sync.OnceFunc(func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.accessPins[entry.ID]--
		if r.accessPins[entry.ID] == 0 {
			delete(r.accessPins, entry.ID)
		}
	}), nil
}

func permits(granted, required Permission) bool {
	switch required {
	case ReadOnly:
		return granted == ReadOnly || granted == ReadWrite || granted == Admin
	case ReadWrite:
		return granted == ReadWrite || granted == Admin
	case Admin:
		return granted == Admin
	default:
		return false
	}
}
