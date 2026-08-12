package realtime

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"cursor/internal/appdata"
)

func openSecureSegmentWAL(root, schema string, limit int64) (*segmentWAL, error) {
	if limit <= 0 {
		limit = SegmentSizeLimit
	}
	relative, err := filepath.Rel(appdata.UsageDataRootPath(), root)
	outside := relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator))
	if err != nil || filepath.IsAbs(relative) || outside {
		return nil, fmt.Errorf("secure WAL root outside usage data root: %s", root)
	}
	if err := appdata.EnsureUsageSubdir(relative); err != nil {
		return nil, err
	}
	wal := &segmentWAL{root: root, relativeRoot: relative, secure: true, schema: schema,
		limit: limit, maxSegmentSize: oversizedSegmentLimit(limit), lockPath: filepath.Join(root, ".spool.lock")}
	if err := wal.prepareProcessLock(); err != nil {
		return nil, err
	}
	if err := wal.withProcessLock(wal.recover); err != nil {
		return nil, err
	}
	return wal, nil
}

func (wal *segmentWAL) fsOpen(path string, flag int, perm os.FileMode) (*os.File, error) {
	if !wal.secure {
		return os.OpenFile(path, flag, perm)
	}
	return appdata.SecureOpenFile(wal.fsRelative(path), flag, perm)
}

func (wal *segmentWAL) fsCreateTemp(subdir, pattern string) (*os.File, string, error) {
	if !wal.secure {
		directory := filepath.Join(wal.root, subdir)
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return nil, "", err
		}
		file, err := os.CreateTemp(directory, pattern)
		if err != nil {
			return nil, "", err
		}
		return file, file.Name(), nil
	}
	directory := filepath.Join(wal.relativeRoot, subdir)
	return appdata.SecureCreateTemp(directory, pattern)
}

func (wal *segmentWAL) fsFinalize(temp, final string) error {
	if !wal.secure {
		if err := os.Rename(temp, final); err != nil {
			return err
		}
		return syncDirectory(filepath.Dir(final))
	}
	return appdata.FinalizeUsageAtomic(temp, wal.fsRelative(final))
}

func (wal *segmentWAL) fsRemove(path string) error {
	if !wal.secure {
		return os.Remove(path)
	}
	return appdata.SecureRemove(wal.fsRelative(path))
}

func (wal *segmentWAL) fsDiscardTemp(path string) {
	if !wal.secure {
		_ = os.Remove(path)
		return
	}
	_ = appdata.SecureRemove(path)
}

func (wal *segmentWAL) fsRemoveTemp(path string) error {
	if !wal.secure {
		return os.Remove(path)
	}
	return appdata.SecureRemove(path)
}

func (wal *segmentWAL) fsReadDir() ([]os.DirEntry, error) {
	if !wal.secure {
		return os.ReadDir(wal.root)
	}
	return appdata.SecureReadDir(wal.relativeRoot)
}

func (wal *segmentWAL) fsSyncRoot() error {
	if !wal.secure {
		return syncDirectory(wal.root)
	}
	return appdata.SyncUsageDirectory(wal.relativeRoot)
}

func (wal *segmentWAL) fsSyncSubdir(name string) error {
	if wal.syncSubdirHook != nil {
		return wal.syncSubdirHook(name)
	}
	if !wal.secure {
		return syncDirectory(filepath.Join(wal.root, name))
	}
	return appdata.SyncUsageDirectory(filepath.Join(wal.relativeRoot, name))
}

func (wal *segmentWAL) fsEnsureSubdir(name string) error {
	if !wal.secure {
		return os.MkdirAll(filepath.Join(wal.root, name), 0o700)
	}
	return appdata.EnsureUsageSubdir(filepath.Join(wal.relativeRoot, name))
}

func (wal *segmentWAL) fsTruncate(path string, size int64) error {
	if wal.truncateHook != nil {
		if err := wal.truncateHook(path, size); err != nil {
			return err
		}
	}
	file, err := wal.fsOpen(path, os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := file.Truncate(size); err != nil {
		return err
	}
	return file.Sync()
}

func (wal *segmentWAL) fsRelative(path string) string {
	relative, _ := filepath.Rel(wal.root, path)
	return filepath.Join(wal.relativeRoot, relative)
}

func (wal *segmentWAL) fsAbsolute(path string) string {
	if !wal.secure {
		return path
	}
	return filepath.Join(appdata.UsageDataRootPath(), path)
}

func syncDirectory(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
