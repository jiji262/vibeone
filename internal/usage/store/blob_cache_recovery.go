package store

import (
	"context"
	"fmt"
	"path/filepath"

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
	guard, err := acquireBlobCacheRecoveryLock(context.Background())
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
	cache.session = &blobCacheSession{lease: lease, prefix: blobCacheSessionSnapshotPrefix(lease), lock: lock}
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
		// 首次打开时尽力回收一次;失败只是晚点删,启动维护的对账还会再收。
		_, _ = reclaimBlobCacheSessions(context.Background(), cache.sessionLease())
	})
	return nil
}

func acquireBlobCacheRecoveryLock(ctx context.Context) (*filelock.Lock, error) {
	if err := appdata.EnsureUsageSubdir(usageTempRelativeRoot); err != nil {
		return nil, err
	}
	return filelock.AcquireContext(ctx, filepath.Join(appdata.UsageDataRootPath(), blobCacheRecoveryLock))
}

// blobCacheSessionSnapshotPrefix 是某个会话的快照名前缀,租约名即会话标识。
func blobCacheSessionSnapshotPrefix(lease string) string {
	return "cache-" + lease + "-"
}
