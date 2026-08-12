package store

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/filelock"
)

const blobCacheSessionPrefix = "cache-session-"
const blobCacheRecoveryLock = "tmp/cache-recovery.lock"

type blobCacheSession struct {
	prefix string
	lock   *filelock.Lock
}

func (cache *blobSnapshotCache) ensureSession() error {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.session != nil {
		return nil
	}
	guard, err := acquireBlobCacheRecoveryLock()
	if err != nil {
		return err
	}
	defer guard.Release()
	file, relative, err := appdata.SecureCreateTemp(usageTempRelativeRoot, blobCacheSessionPrefix)
	if err != nil {
		return err
	}
	lock, err := filelock.AcquireFile(file)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		if lock != nil {
			_ = lock.Release()
		}
		_ = removeUsageFile(relative)
		return fmt.Errorf("lock blob cache session: %w", firstBlobCacheError(err, closeErr))
	}
	cache.session = &blobCacheSession{prefix: "cache-" + filepath.Base(relative) + "-", lock: lock}
	return nil
}

func firstBlobCacheError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func (cache *blobSnapshotCache) recoverSnapshots() error {
	cache.recovery.Do(func() {
		guard, err := acquireBlobCacheRecoveryLock()
		if err == nil {
			recoverBlobCacheSessions()
			_ = guard.Release()
		}
	})
	return nil
}

func acquireBlobCacheRecoveryLock() (*filelock.Lock, error) {
	if err := appdata.EnsureUsageSubdir(usageTempRelativeRoot); err != nil {
		return nil, err
	}
	return filelock.Acquire(filepath.Join(appdata.UsageDataRootPath(), blobCacheRecoveryLock))
}

func recoverBlobCacheSessions() {
	_ = appdata.SecureWalk(usageTempRelativeRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry == nil || entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 || !strings.HasPrefix(entry.Name(), blobCacheSessionPrefix) {
			return nil
		}
		recoverBlobCacheSession(path, entry.Name())
		return nil
	})
}

func recoverBlobCacheSession(path, name string) {
	relative, err := relativeWalkPath(path)
	if err != nil {
		return
	}
	file, err := appdata.SecureOpenFile(relative, os.O_RDWR, 0)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	lock, err := filelock.AcquireFileContext(ctx, file)
	cancel()
	_ = file.Close()
	if err != nil {
		return
	}
	defer lock.Release()
	removeBlobCacheSessionSnapshots("cache-" + name + "-")
	_ = removeUsageFile(relative)
}

func removeBlobCacheSessionSnapshots(prefix string) {
	_ = appdata.SecureWalk(usageTempRelativeRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry == nil || entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 || !strings.HasPrefix(entry.Name(), prefix) {
			return nil
		}
		relative, err := relativeWalkPath(path)
		if err == nil {
			_ = removeUsageFile(relative)
		}
		return nil
	})
}
