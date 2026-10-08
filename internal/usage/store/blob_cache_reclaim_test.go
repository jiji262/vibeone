package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/appdata"
)

func TestBlobSnapshotCacheRecoveryKeepsOwnSessionByName(t *testing.T) {
	setUsageHome(t)
	cache := newBlobSnapshotCache(1, 1)
	if err := cache.ensureSession(); err != nil {
		t.Fatal(err)
	}
	lease, snapshot := createOwnSessionSnapshot(t, cache)
	// 模拟按进程计的锁语义(fcntl 仿真的 flock):自己的租约在探测里像是空闲的,
	// 只剩「按名字跳过自己」这一层保护。
	if err := cache.session.lock.Release(); err != nil {
		t.Fatal(err)
	}
	if err := cache.recoverSnapshots(); err != nil {
		t.Fatal(err)
	}
	requireSecureFilePresent(t, lease, "own session lease removed by recovery")
	requireSecureFilePresent(t, snapshot, "own session snapshot removed by recovery")
}

// createOwnSessionSnapshot 在 cache 自己的会话下建一份快照,返回租约与快照的相对路径。
func createOwnSessionSnapshot(t *testing.T, cache *blobSnapshotCache) (string, string) {
	t.Helper()
	leaseName := strings.TrimSuffix(strings.TrimPrefix(cache.session.prefix, "cache-"), "-")
	file, snapshot, err := appdata.SecureCreateTemp(usageTempRelativeRoot, cache.session.prefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(usageTempRelativeRoot, leaseName), snapshot
}

func requireSecureFilePresent(t *testing.T, relative, missingMessage string) {
	t.Helper()
	file, err := appdata.SecureOpenFile(relative, os.O_RDONLY, 0)
	if err != nil {
		t.Fatalf("%s: %v", missingMessage, err)
	}
	_ = file.Close()
}
