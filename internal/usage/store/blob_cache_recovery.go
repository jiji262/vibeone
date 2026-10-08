package store

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"cursor/internal/appdata"
	"cursor/internal/filelock"
)

const blobCacheSessionPrefix = "cache-session-"
const blobCacheRecoveryLock = "tmp/cache-recovery.lock"

type blobCacheSession struct {
	lease  string // 租约文件名,恢复按名字跳过自己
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
	lease := filepath.Base(relative)
	cache.session = &blobCacheSession{lease: lease, prefix: "cache-" + lease + "-", lock: lock}
	return nil
}

// sessionLease 返回本缓存会话的租约文件名,未建会话时为空。必须在拿恢复守卫之前调用:
// ensureSession 持 cache.mu 等守卫,反过来持守卫再拿 cache.mu 会死锁。
func (cache *blobSnapshotCache) sessionLease() string {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.session == nil {
		return ""
	}
	return cache.session.lease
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
		own := cache.sessionLease()
		guard, err := acquireBlobCacheRecoveryLock()
		if err == nil {
			recoverBlobCacheSessions(own)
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

// recoverBlobCacheSessions 回收已死会话;own 是调用方自己的租约,即使探测像是空闲也不碰。
func recoverBlobCacheSessions(own string) {
	_ = appdata.SecureWalk(usageTempRelativeRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry == nil || entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 ||
			!strings.HasPrefix(entry.Name(), blobCacheSessionPrefix) || entry.Name() == own {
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
	// 只试一次:租约被占说明会话还活着,空闲就必须回收;用短 deadline 代替会在调度慢时把空闲当成被占。
	lock, err := filelock.TryAcquireFile(file)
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
