//go:build linux

package fastdb

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCaptureBackupSurvivesLaterPublication(t *testing.T) {
	for _, fixture := range []struct {
		name    string
		mode    Mode
		publish func(*DB) error
	}{
		{"lsm", LSM, (*DB).Flush},
		{"persistent-memory", MemoryPersistent, (*DB).Checkpoint},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			source := Options{Mode: fixture.mode, Path: t.TempDir()}
			db, err := Open(source)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(db.Put([]byte("table"), []byte("original")))
			must(db.PutWithTTL([]byte("future"), []byte("retains TTL"), 75))
			must(fixture.publish(db))
			must(db.Put([]byte("wal"), []byte("original")))
			stats, err := db.Stats()
			must(err)
			capture, err := db.CaptureBackup()
			must(err)
			defer capture.Close()
			if capture.Revision != stats.Revision || len(capture.Files) < 3 {
				t.Fatalf("capture revision %d and files %d, expected revision %d and manifest, WAL and data file", capture.Revision, len(capture.Files), stats.Revision)
			}
			must(db.Put([]byte("wal"), []byte("after capture")))
			must(db.Delete([]byte("table")))
			must(db.Put([]byte("later"), nil))
			must(fixture.publish(db))
			if fixture.mode == LSM {
				must(db.Compact())
			}
			must(db.Close())
			restoredPath := t.TempDir()
			for _, file := range capture.Files {
				dest, err := os.Create(filepath.Join(restoredPath, file.Name))
				must(err)
				n, copyErr := io.Copy(dest, io.NewSectionReader(file.File, 0, file.Size))
				must(dest.Close())
				must(copyErr)
				if n != file.Size {
					t.Fatalf("captured %s shortened to %d bytes", file.Name, n)
				}
			}
			must(capture.Close())
			restored, err := Open(Options{Mode: fixture.mode, Path: restoredPath})
			must(err)
			defer restored.Close()
			state, err := restored.Stats()
			must(err)
			if state.Revision != capture.Revision {
				t.Fatalf("restored revision %d, want %d", state.Revision, capture.Revision)
			}
			for _, key := range []string{"table", "wal"} {
				got, _, err := restored.Get([]byte(key))
				must(err)
				if string(got) != "original" {
					t.Fatalf("captured %s = %q", key, got)
				}
			}
			time.Sleep(80 * time.Millisecond)
			for _, key := range []string{"later", "future"} {
				if _, _, err := restored.Get([]byte(key)); !errors.Is(err, NotFound) {
					t.Fatalf("captured %s: %v", key, err)
				}
			}
			must(restored.Put([]byte("next"), nil))
			_, revision, err := restored.Get([]byte("next"))
			must(err)
			if revision <= capture.Revision {
				t.Fatal("restore reused an existing revision")
			}
		})
	}
}
