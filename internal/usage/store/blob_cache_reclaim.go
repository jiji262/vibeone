package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"cursor/internal/appdata"
	"cursor/internal/filelock"
)

// blobCacheTempFile 是 tmp 下的一个缓存会话文件:path 是 SecureWalk 给的路径(进对账报告),
// relative 是相对 usage 根的路径(删除用)。
type blobCacheTempFile struct {
	name, path, relative string
}

// blobCacheSessionFiles 是一次扫描到的全部租约与快照。持有恢复守卫期间租约集合不会变:
// 建租约(ensureSession)和删租约都只在守卫下进行。
type blobCacheSessionFiles struct {
	leases, snapshots []blobCacheTempFile
}

// reclaimBlobCacheSessions 在恢复守卫下回收已死会话的快照与租约,以及租约已不存在的孤儿快照,
// 返回删掉的路径。own 是调用方缓存自己的租约名,必须在拿守卫之前读好(见 sessionLease)。
func reclaimBlobCacheSessions(ctx context.Context, own string) ([]string, error) {
	// 先不拿守卫看一眼:一个会话文件都没有(facts-only 下的常态)就不建守卫文件、不抢守卫。
	// 这一眼只用来跳过,删什么以守卫下重新扫描的结果为准。
	files, err := listBlobCacheSessionFiles(ctx)
	if err != nil || len(files.leases)+len(files.snapshots) == 0 {
		return nil, err
	}
	guard, err := acquireBlobCacheRecoveryLock(ctx)
	if err != nil {
		return nil, err
	}
	defer guard.Release()
	return reclaimBlobCacheSessionsLocked(ctx, own)
}

// reclaimBlobCacheSessionsLocked 要求调用方已持恢复守卫。快照先于租约删:某个死会话的快照删不掉时
// 保留它的租约,下次照样认得出这批快照属于死会话。活会话的租约在它第一份快照之前建好、最后才删,
// 所以找不到租约的快照只可能是孤儿。单个文件删不掉不挡其他会话,失败汇总返回;ctx 结束立即返回。
func reclaimBlobCacheSessionsLocked(ctx context.Context, own string) ([]string, error) {
	files, err := listBlobCacheSessionFiles(ctx)
	if err != nil {
		return nil, err
	}
	dead := lockDeadBlobCacheLeases(files.leases, own)
	defer releaseBlobCacheLeaseLocks(dead)
	var result blobCacheReclaimResult
	keptLeases := make(map[string]bool)
	for _, snapshot := range files.snapshots {
		owner := blobCacheSnapshotOwner(snapshot.name, files.leases, own)
		if owner != "" && dead[owner] == nil {
			continue
		}
		removed, err := result.remove(ctx, snapshot)
		if err != nil {
			return result.removed, err
		}
		if !removed {
			keptLeases[owner] = true
		}
	}
	for _, lease := range files.leases {
		if dead[lease.name] == nil || keptLeases[lease.name] {
			continue
		}
		if _, err := result.remove(ctx, lease); err != nil {
			return result.removed, err
		}
	}
	return result.removed, errors.Join(result.failures...)
}

func listBlobCacheSessionFiles(ctx context.Context) (blobCacheSessionFiles, error) {
	var files blobCacheSessionFiles
	snapshotPrefix := "cache-" + blobCacheSessionPrefix // 与 isSessionManagedBlobCache 同一判据
	err := appdata.SecureWalk(usageTempRelativeRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil || entry == nil || !entry.Type().IsRegular() {
			return walkErr
		}
		name := entry.Name()
		isLease, isSnapshot := strings.HasPrefix(name, blobCacheSessionPrefix), strings.HasPrefix(name, snapshotPrefix)
		if !isLease && !isSnapshot {
			return nil
		}
		relative, err := relativeWalkPath(path)
		if err != nil {
			return err
		}
		file := blobCacheTempFile{name: name, path: path, relative: relative}
		if isLease {
			files.leases = append(files.leases, file)
		} else {
			files.snapshots = append(files.snapshots, file)
		}
		return nil
	})
	return files, err
}

// lockDeadBlobCacheLeases 逐个探测租约,返回属主已退出的那些并持有其锁直到删完。
// 跳过 own;被占(ErrLocked)或探测出错一律当作活着——拿不准就不删。
func lockDeadBlobCacheLeases(leases []blobCacheTempFile, own string) map[string]*filelock.Lock {
	dead := make(map[string]*filelock.Lock)
	for _, lease := range leases {
		if lease.name == own {
			continue
		}
		if lock := tryLockBlobCacheLease(lease.relative); lock != nil {
			dead[lease.name] = lock
		}
	}
	return dead
}

func tryLockBlobCacheLease(relative string) *filelock.Lock {
	file, err := appdata.SecureOpenFile(relative, os.O_RDWR, 0)
	if err != nil {
		return nil
	}
	// 只试一次:被占说明会话还活着,空闲就必须回收;短 deadline 会在调度慢时把空闲当成被占。
	lock, err := filelock.TryAcquireFile(file)
	_ = file.Close()
	if err != nil {
		return nil
	}
	return lock
}

func releaseBlobCacheLeaseLocks(locks map[string]*filelock.Lock) {
	for _, lock := range locks {
		_ = lock.Release()
	}
}

// blobCacheSnapshotOwner 返回快照所属租约名,空串表示租约已不存在(孤儿)。own 一律当作存在:
// 调用方自己的会话必然活着,即使它的租约不在当前数据根下(进程级共享缓存只建一次会话)。
func blobCacheSnapshotOwner(snapshot string, leases []blobCacheTempFile, own string) string {
	if own != "" && strings.HasPrefix(snapshot, blobCacheSessionSnapshotPrefix(own)) {
		return own
	}
	for _, lease := range leases {
		if strings.HasPrefix(snapshot, blobCacheSessionSnapshotPrefix(lease.name)) {
			return lease.name
		}
	}
	return ""
}

// removeReclaimedBlobCacheUsageFile 是回收删除单个会话文件的入口,测试替换它来制造删除失败。
var removeReclaimedBlobCacheUsageFile = removeUsageFile

// blobCacheReclaimResult 累积一轮回收:删掉的路径,以及删不掉的文件各自的错误。
type blobCacheReclaimResult struct {
	removed  []string
	failures []error
}

// remove 删一个会话文件并记账。删不掉只记进 failures、返回 false,不中断回收;ctx 结束才返回错误。
func (result *blobCacheReclaimResult) remove(ctx context.Context, file blobCacheTempFile) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := removeReclaimedBlobCacheUsageFile(file.relative); err != nil {
		result.failures = append(result.failures, fmt.Errorf("remove dead blob cache session file %s: %w", file.name, err))
		return false, nil
	}
	result.removed = append(result.removed, file.path)
	return true, nil
}
