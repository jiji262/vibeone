package realtime

import (
	"errors"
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
		limit: limit, maxSegmentSize: oversizedSegmentLimit(limit), lockPath: filepath.Join(root, ".spool.lock"),
		quarantineLimit: QuarantineDiskLimit, quarantineGroupLimit: quarantineMaxGroups}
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

// fsRemoveQuarantineEntry 删隔离区里的单个条目。不能复用 fsRemove:secure 分支的
// SecureRemove 要先用 O_RDWR 打开目标钉住 inode,而隔离区是明示可见、鼓励用户手动清理的
// 目录,里面可能躺着悬空符号链接(ELOOP)或 fifo/socket(非 regular)——那些条目在
// SecureRemove 下永远删不掉,还会把错误冒泡成「spool 打不开」。
func (wal *segmentWAL) fsRemoveQuarantineEntry(path string) error {
	if !wal.secure {
		return os.Remove(path)
	}
	return appdata.SecureUnlink(wal.fsRelative(path))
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

// fsPublishNoReplace 把 source 移到 target:目标已存在时失败,不覆盖。
// 用 rename 语义而不是「复制后截断」,隔离一个 128MiB 段也只是常数时间。
func (wal *segmentWAL) fsPublishNoReplace(source, target string) error {
	if wal.moveHook != nil {
		return wal.moveHook(source, target)
	}
	if !wal.secure {
		if err := os.Link(source, target); err != nil {
			return err
		}
		return os.Remove(source)
	}
	return appdata.PublishUsageAtomicNoReplace(wal.fsRelative(source), wal.fsRelative(target))
}

// fsReadSubdir 列出 root 下某个子目录;子目录不存在视为空,隔离区尚未建立时也能统计。
func (wal *segmentWAL) fsReadSubdir(name string) ([]os.DirEntry, error) {
	var entries []os.DirEntry
	var err error
	if !wal.secure {
		entries, err = os.ReadDir(filepath.Join(wal.root, name))
	} else {
		entries, err = appdata.SecureReadDir(filepath.Join(wal.relativeRoot, name))
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return entries, err
}
