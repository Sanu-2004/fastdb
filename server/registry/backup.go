//go:build linux

package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

const (
	backupStage   = ".fastdb-backup-stage"
	restoreStage  = ".fastdb-restore-stage"
	backupIndex   = "BACKUP.json"
	backupVersion = 1
	maxBackups    = 16
	maxBackupSize = 512 << 20
	maxIndexSize  = 32 << 10
)

var backupFileName = regexp.MustCompile(`^(MANIFEST|(wal|sst|chk)-[0-9]{20})$`)

// BackupInfo describes a durable physical backup without exposing local paths.
type BackupInfo struct {
	ID       string `json:"id"`
	SourceID string `json:"source_id"`
	Revision uint64 `json:"revision,string"`
	Bytes    int64  `json:"bytes,string"`
}

type backupFile struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type backupIndexFile struct {
	Version int           `json:"version"`
	Info    BackupInfo    `json:"backup"`
	Config  fastdb.Config `json:"config"`
	Files   []backupFile  `json:"files"`
}

// CreateBackup captures an open persistent database. Publication becomes
// durable after syncing the staged files, the staging directory and the root.
func (r *Registry) CreateBackup(ctx context.Context, source, expectedID string) (info BackupInfo, result error) {
	if !r.transfer.TryLock() {
		return info, fastdb.Busy
	}
	defer r.transfer.Unlock()
	entry, err := r.Lookup(source)
	if err != nil {
		return info, err
	}
	if expectedID != "" && entry.ID != expectedID {
		return info, fastdb.Conflict
	}
	if entry.Config.Mode == fastdb.Memory {
		return info, fastdb.Unsupported
	}
	ids, err := r.backupIDs()
	if err != nil {
		return info, err
	}
	if len(ids) >= maxBackups {
		return info, fastdb.LimitExceeded
	}
	lease, err := r.AcquireByID(source, entry.ID)
	if err != nil {
		return info, err
	}
	var capture *fastdb.Backup
	err = lease.WithDB(func(db *fastdb.DB) error {
		capture, err = db.CaptureBackup()
		return err
	})
	lease.Release()
	if err != nil {
		return info, err
	}
	defer func() { result = errors.Join(result, capture.Close()) }()
	info.SourceID, info.Revision = entry.ID, capture.Revision
	for _, file := range capture.Files {
		if file.Size <= 0 || file.Size > maxBackupSize-info.Bytes {
			return BackupInfo{}, fastdb.LimitExceeded
		}
		info.Bytes += file.Size
	}
	info.ID, err = newDatabaseID()
	if err != nil {
		return BackupInfo{}, err
	}
	if slices.Contains(ids, info.ID) {
		return BackupInfo{}, fastdb.Conflict
	}
	stage, err := r.makeTransferStage(backupStage)
	if err != nil {
		return BackupInfo{}, err
	}
	published := false
	defer func() {
		result = errors.Join(result, stage.Close())
		if !published {
			result = errors.Join(result, r.discardTransferStage(backupStage))
		}
	}()
	index := backupIndexFile{Version: backupVersion, Info: info, Config: entry.Config}
	for _, file := range capture.Files {
		sum, err := writeBackupFile(ctx, stage, file.Name, io.NewSectionReader(file.File, 0, file.Size), file.Size)
		if err != nil {
			return BackupInfo{}, err
		}
		index.Files = append(index.Files, backupFile{file.Name, file.Size, sum})
	}
	if err := capture.Close(); err != nil {
		return BackupInfo{}, errors.Join(fastdb.IOError, err)
	}
	data, err := json.Marshal(index)
	if err != nil {
		return BackupInfo{}, err
	}
	file, err := createTransferFile(stage, backupIndex)
	if err != nil {
		return BackupInfo{}, err
	}
	if err := finishStagedFile(file, data); err != nil {
		return BackupInfo{}, errors.Join(fastdb.IOError, err)
	}
	if err := stage.Sync(); err != nil {
		return BackupInfo{}, errors.Join(fastdb.IOError, err)
	}
	if err := ctx.Err(); err != nil {
		return BackupInfo{}, err
	}
	if err := r.renameTransfer(backupStage, "backup-"+info.ID); err != nil {
		return BackupInfo{}, err
	}
	published = true
	if err := r.root.Sync(); err != nil {
		return info, errors.Join(fastdb.CommitUncertain, err)
	}
	return info, nil
}

// ListBackups returns published backups owned by the current source registration.
func (r *Registry) ListBackups(source string) ([]BackupInfo, error) {
	return r.ListBackupsIfID(source, "")
}

// ListBackupsIfID lists backups tied to the selected registration.
func (r *Registry) ListBackupsIfID(source, expectedID string) ([]BackupInfo, error) {
	if !r.transfer.TryLock() {
		return nil, fastdb.Busy
	}
	defer r.transfer.Unlock()
	entry, err := r.Lookup(source)
	if err != nil {
		return nil, err
	}
	if expectedID != "" && entry.ID != expectedID {
		return nil, fastdb.Conflict
	}
	ids, err := r.backupIDs()
	if err != nil {
		return nil, err
	}
	items := make([]BackupInfo, 0)
	for _, id := range ids {
		dir, index, err := r.readBackup(id)
		if err != nil {
			return nil, err
		}
		if err := dir.Close(); err != nil {
			return nil, errors.Join(fastdb.IOError, err)
		}
		if index.Info.SourceID == entry.ID {
			items = append(items, index.Info)
		}
	}
	return items, nil
}

func (r *Registry) backupIDs() ([]string, error) {
	dir, err := r.openDirectory(".")
	if err != nil {
		return nil, errors.Join(fastdb.IOError, err)
	}
	defer dir.Close()
	var ids []string
	for {
		names, err := dir.Readdirnames(64)
		for _, name := range names {
			if id, ok := strings.CutPrefix(name, "backup-"); ok && ValidID(id) {
				ids = append(ids, id)
				if len(ids) > maxBackups {
					return nil, fastdb.LimitExceeded
				}
			}
		}
		if err == io.EOF {
			slices.Sort(ids)
			return ids, nil
		}
		if err != nil {
			return nil, errors.Join(fastdb.IOError, err)
		}
	}
}

func (r *Registry) readBackup(id string) (*os.File, backupIndexFile, error) {
	var index backupIndexFile
	if !ValidID(id) {
		return nil, index, fastdb.InvalidArgument
	}
	dir, err := r.openDirectory("backup-" + id)
	if errors.Is(err, os.ErrNotExist) {
		return nil, index, fastdb.NotFound
	}
	if err != nil {
		return nil, index, err
	}
	err = func() error {
		file, err := openTransferFile(dir, backupIndex)
		if err != nil {
			return err
		}
		data, readErr := io.ReadAll(io.LimitReader(file, maxIndexSize+1))
		if err := errors.Join(readErr, file.Close()); err != nil {
			return errors.Join(fastdb.IOError, err)
		}
		if len(data) > maxIndexSize || json.Unmarshal(data, &index, json.RejectUnknownMembers(true)) != nil {
			return fastdb.Corruption
		}
		return index.validate(id)
	}()
	if err != nil {
		return nil, index, errors.Join(err, dir.Close())
	}
	return dir, index, nil
}

func (b *backupIndexFile) validate(id string) error {
	if b.Version != backupVersion || b.Info.ID != id || !ValidID(b.Info.SourceID) ||
		len(b.Files) == 0 || len(b.Files) > fastdb.BackupMaxFiles ||
		(b.Config.Mode != fastdb.MemoryPersistent && b.Config.Mode != fastdb.LSM) {
		return fastdb.Corruption
	}
	config, err := resolveConfig(fastdb.Options{Mode: b.Config.Mode, Config: &b.Config})
	if err != nil || config != b.Config {
		return fastdb.Corruption
	}
	seen := make(map[string]bool, len(b.Files))
	var total int64
	for _, file := range b.Files {
		hash, err := hex.DecodeString(file.SHA256)
		if !backupFileName.MatchString(file.Name) || seen[file.Name] ||
			file.Size <= 0 || file.Size > maxBackupSize-total || len(hash) != sha256.Size ||
			err != nil || hex.EncodeToString(hash) != file.SHA256 {
			return fastdb.Corruption
		}
		seen[file.Name] = true
		total += file.Size
	}
	if !seen["MANIFEST"] || b.Info.Bytes != total {
		return fastdb.Corruption
	}
	return nil
}

func (r *Registry) makeTransferStage(name string) (*os.File, error) {
	if err := syscall.Mkdirat(int(r.root.Fd()), name, 0700); err != nil {
		return nil, errors.Join(fastdb.IOError, err)
	}
	dir, err := r.openDirectory(name)
	if err != nil {
		return nil, errors.Join(err, r.discardTransferStage(name))
	}
	return dir, nil
}

// Staging directories contain only flat native files and an optional index.
func (r *Registry) discardTransferStage(name string) error {
	dir, err := r.openDirectory(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		names, err := dir.Readdirnames(64)
		for _, file := range names {
			if err := syscall.Unlinkat(int(dir.Fd()), file); err != nil {
				return errors.Join(fastdb.IOError, err)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return errors.Join(fastdb.IOError, err)
		}
	}
	if err := os.Remove(r.rootPath(name)); err != nil {
		return errors.Join(fastdb.IOError, err)
	}
	return r.root.Sync()
}

func (r *Registry) rootPath(name string) string {
	return fmt.Sprintf("/proc/self/fd/%d/%s", r.root.Fd(), name)
}

func (r *Registry) renameTransfer(from, to string) error {
	if _, err := os.Lstat(r.rootPath(to)); err == nil {
		return fastdb.Conflict
	} else if !errors.Is(err, os.ErrNotExist) {
		return errors.Join(fastdb.IOError, err)
	}
	if err := syscall.Renameat(int(r.root.Fd()), from, int(r.root.Fd()), to); err != nil {
		return errors.Join(fastdb.IOError, err)
	}
	return nil
}

func createTransferFile(dir *os.File, name string) (*os.File, error) {
	fd, err := syscall.Openat(int(dir.Fd()), name, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, errors.Join(fastdb.IOError, err)
	}
	return os.NewFile(uintptr(fd), name), nil
}

func openTransferFile(dir *os.File, name string) (*os.File, error) {
	fd, err := syscall.Openat(int(dir.Fd()), name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ELOOP) {
		return nil, fastdb.Corruption
	}
	if err != nil {
		return nil, errors.Join(fastdb.IOError, err)
	}
	file := os.NewFile(uintptr(fd), name)
	stat, err := file.Stat()
	if err != nil {
		return nil, errors.Join(fastdb.IOError, err, file.Close())
	}
	if !stat.Mode().IsRegular() || stat.Mode().Perm()&0077 != 0 ||
		stat.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || stat.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, errors.Join(fastdb.Corruption, file.Close())
	}
	return file, nil
}

type backupReader struct {
	context.Context
	io.Reader
}

func (r backupReader) Read(buf []byte) (int, error) {
	if err := r.Context.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(buf)
}

func writeBackupFile(ctx context.Context, dir *os.File, name string, source io.Reader, size int64) (string, error) {
	file, err := createTransferFile(dir, name)
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	written, err := io.Copy(io.MultiWriter(digest, file), backupReader{ctx, io.LimitReader(source, size)})
	if err == nil && written != size {
		err = fastdb.Corruption
	}
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}
