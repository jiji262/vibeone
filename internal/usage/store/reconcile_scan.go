package store

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/logger"
)

// cleanBlobTemps 是对账的临时文件清扫:先按年龄清过期临时文件(跳过会话管理的文件),
// 再按租约锁回收已死缓存会话的快照与租约。ownLease 是本 store 缓存自己的租约名。
// 回收只是尽力而为:除了 ctx 结束,它的失败只记日志,不能连累后面的 CAS 回收与启动健康标记。
func cleanBlobTemps(ctx context.Context, now time.Time, ownLease string) ([]string, error) {
	removed, err := cleanStaleBlobTemps(ctx, now)
	if err != nil {
		return nil, err
	}
	reclaimed, err := reclaimBlobCacheSessions(ctx, ownLease)
	if err != nil && ctx.Err() != nil {
		return nil, err
	}
	if err != nil {
		logger.Errorf("用量缓存回收已退出会话的临时文件失败,留到下次对账: %v", err)
	}
	removed = append(removed, reclaimed...)
	sort.Strings(removed)
	return removed, nil
}

func cleanStaleBlobTemps(ctx context.Context, now time.Time) ([]string, error) {
	removed := make([]string, 0)
	err := appdata.SecureWalk(usageTempRelativeRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if entry == nil || entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 || !isBlobTempName(entry.Name()) {
			return nil
		}
		relative, err := relativeWalkPath(path)
		if err != nil {
			return err
		}
		info, err := secureUsageFileInfo(relative)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil || !info.Mode().IsRegular() || isSessionManagedBlobCache(entry.Name()) || now.Sub(info.ModTime()) < staleBlobTempAge {
			return err
		}
		if err := removeUsageFile(relative); err != nil {
			return fmt.Errorf("remove stale usage blob temp: %w", err)
		}
		removed = append(removed, path)
		return nil
	})
	sort.Strings(removed)
	return removed, err
}

func scanBlobCAS(ctx context.Context) (map[string]string, error) {
	blobs := make(map[string]string)
	err := appdata.SecureWalk(usageBlobRelativeRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if entry == nil || entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		relative, err := relativeWalkPath(path)
		if err != nil {
			return err
		}
		info, err := secureUsageFileInfo(relative)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil || !info.Mode().IsRegular() {
			return err
		}
		if id, valid := blobIDFromRelativePath(relative); valid {
			blobs[id] = relative
		}
		return nil
	})
	return blobs, err
}

func secureUsageFileInfo(relative string) (os.FileInfo, error) {
	file, err := appdata.SecureOpenFile(relative, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return file.Stat()
}

func relativeWalkPath(path string) (string, error) {
	relative, err := filepath.Rel(appdata.UsageDataRootPath(), path)
	if err != nil || filepath.IsAbs(relative) || strings.HasPrefix(relative, "..") {
		return "", fmt.Errorf("usage walk escaped root: %s", path)
	}
	return relative, nil
}

func blobIDFromRelativePath(relative string) (string, bool) {
	name := filepath.Base(relative)
	if filepath.Ext(name) != ".gz" {
		return "", false
	}
	id := "sha256:" + strings.TrimSuffix(name, ".gz")
	want, _, err := safeBlobRelativePath(id)
	return id, err == nil && filepath.Clean(relative) == filepath.Clean(want)
}
