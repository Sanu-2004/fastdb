//go:build linux

package registry

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestInterruptedRestoreRollsBackOnRegistryReopen(t *testing.T) {
	root := privateRoot(t)
	r := openRegistry(t, root)
	source, err := r.Create("store", fastdb.Options{Mode: fastdb.MemoryPersistent})
	check(t, err)
	useDB(t, r, source.Name, func(db *fastdb.DB) error {
		return db.Put([]byte("key"), []byte("value"))
	})
	backup, err := r.CreateBackup(t.Context(), source.Name, source.ID)
	check(t, err)
	abandoned, err := r.register("abandoned", fastdb.Options{Mode: fastdb.MemoryPersistent}, Restoring)
	check(t, err)
	partial := filepath.Join(root, databaseDir(abandoned.ID))
	check(t, os.Mkdir(partial, 0700))
	check(t, os.WriteFile(filepath.Join(partial, "MANIFEST"), []byte("interrupted"), 0600))
	for _, name := range []string{backupStage, restoreStage} {
		check(t, os.Mkdir(filepath.Join(root, name), 0700))
		check(t, os.WriteFile(filepath.Join(root, name, "partial"), nil, 0600))
	}
	check(t, r.Close())

	reopened := openRegistry(t, root)
	_, err = reopened.Lookup("abandoned")
	wantError(t, err, fastdb.NotFound)
	for _, path := range []string{partial, filepath.Join(root, backupStage), filepath.Join(root, restoreStage)} {
		_, err := os.Stat(path)
		wantError(t, err, os.ErrNotExist)
	}
	restored, err := reopened.RestoreBackup(context.Background(), backup.ID, "abandoned")
	check(t, err)
	if restored.ID == abandoned.ID || restored.ID == source.ID {
		t.Fatal("restore reused an earlier registry identity")
	}
	useDB(t, reopened, restored.Name, func(db *fastdb.DB) error {
		value, _, err := db.Get([]byte("key"))
		if err == nil && string(value) != "value" {
			t.Fatalf("restored value = %q", value)
		}
		return err
	})
}
