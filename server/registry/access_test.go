//go:build linux

package registry

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestAPIKeyCatalogStoresDigestAndPinsGrantedRegistration(t *testing.T) {
	root := privateRoot(t)
	r := openRegistry(t, root)
	db, err := r.Create("store", fastdb.Options{Mode: fastdb.Memory})
	check(t, err)
	key, encoded, err := r.IssueAPIKey("operator")
	check(t, err)
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	check(t, err)
	digest := sha256.Sum256(raw)
	if len(raw) != 32 || !ValidID(key.ID) || key.Name != "operator" {
		t.Fatal("invalid issued key metadata")
	}
	data, err := os.ReadFile(filepath.Join(root, "registry.json"))
	check(t, err)
	if bytes.Contains(data, []byte(encoded)) || !bytes.Contains(data, []byte(hex.EncodeToString(digest[:]))) {
		t.Fatal("key catalog did not store only a digest")
	}
	check(t, r.SetAPIKeyGrants("store", map[string]Permission{key.ID: ReadOnly}))
	check(t, r.Close())
	r = openRegistry(t, root)
	got, err := r.AuthenticateAPIKey(digest)
	check(t, err)
	if got != key.ID {
		t.Fatal("credential identity changed after reopen")
	}
	_, err = r.PinAccess("store", key.ID, ReadWrite)
	wantError(t, err, ErrAccessDenied)
	release, err := r.PinAccess("store", key.ID, ReadOnly)
	check(t, err)
	defer release()
	wantError(t, r.Delete("store", db.ID), fastdb.Busy)
	wantError(t, r.Close(), fastdb.Busy)
	check(t, r.RevokeAPIKey(key.ID))
	_, err = r.AuthenticateAPIKey(digest)
	wantError(t, err, fastdb.NotFound)
	_, err = r.PinAccess("store", key.ID, ReadOnly)
	wantError(t, err, ErrAccessDenied)
	release()
	check(t, r.Close())
	r = openRegistry(t, root)
	_, err = r.AuthenticateAPIKey(digest)
	wantError(t, err, fastdb.NotFound)
	entry, err := r.Lookup("store")
	check(t, err)
	if len(entry.Permissions) != 0 {
		t.Fatal("revocation did not durably remove the grant")
	}
}

func TestAPIKeyPublicationUncertaintyFailsClosed(t *testing.T) {
	root := privateRoot(t)
	r := openRegistry(t, root)
	r.syncCatalog = func() error { return os.ErrPermission }
	_, raw, err := r.IssueAPIKey("uncertain")
	wantError(t, err, fastdb.CommitUncertain)
	if raw != "" {
		t.Fatal("issuance with uncertain commit returned a key")
	}
	_, err = r.AuthenticateAPIKey([32]byte{})
	wantError(t, err, fastdb.CommitUncertain)
	check(t, r.Close())
	r = openRegistry(t, root)
	keys, err := r.ListAPIKeys()
	check(t, err)
	if len(keys) != 1 || keys[0].Name != "uncertain" {
		t.Fatal("reopen did not load the published credential metadata")
	}
	check(t, r.RevokeAPIKey(keys[0].ID))
}

func TestAPIKeyCatalogRejectsAmbiguousCredentials(t *testing.T) {
	id := strings.Repeat("a", 32)
	hash := strings.Repeat("b", 64)
	key := `{"id":"` + id + `","name":"reader","sha256":"` + hash + `"}`
	for _, payload := range []string{
		`{"version":1,"entries":[],"api_keys":[` + key + `,` + key + `]}`,
		`{"version":1,"entries":[],"api_keys":[` + key + `],"api_keys":[]}`,
		`{"version":1,"entries":[],"api_keys":[{"id":"` + id + `","name":"reader","sha256":"` + hash + `","key":"unexpected"}]}`,
	} {
		root := privateRoot(t)
		check(t, os.WriteFile(filepath.Join(root, "registry.json"), []byte(payload), 0600))
		r, err := Open(root)
		if r != nil {
			check(t, r.Close())
		}
		wantError(t, err, fastdb.Corruption)
	}
}
