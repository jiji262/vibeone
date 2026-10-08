package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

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

func TestReconcileReclaimsDeadBlobCacheSession(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	lease, snapshot := createPreviousProcessSnapshot(t)
	report, err := testCachedBlobStore(1, 1).Reconcile(context.Background(), db.db)
	if err != nil {
		t.Fatal(err)
	}
	for _, relative := range []string{lease, snapshot} {
		requireReportedTempRemoval(t, report, relative)
		requireSecureFileMissing(t, relative, "dead session file retained after reconcile: "+relative)
	}
}

func TestReconcileRemovesOrphanBlobCacheSnapshot(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	lease, snapshot := createPreviousProcessSnapshot(t)
	if err := os.Remove(filepath.Join(appdata.UsageDataRootPath(), lease)); err != nil {
		t.Fatal(err)
	}
	report, err := testCachedBlobStore(1, 1).Reconcile(context.Background(), db.db)
	if err != nil {
		t.Fatal(err)
	}
	requireReportedTempRemoval(t, report, snapshot)
	requireSecureFileMissing(t, snapshot, "orphan snapshot without lease retained after reconcile")
}

func TestReconcileKeepsLivePeerBlobCacheSession(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	peer := newBlobSnapshotCache(1, 1)
	if err := peer.ensureSession(); err != nil {
		t.Fatal(err)
	}
	// peer 不再被引用时 GC 的 finalizer 会关掉租约 fd、释放 flock,活会话就变成「死」的。
	// 用 Cleanup 让 peer 活到测试结束再放锁,并主动 GC 一次,结论不靠 GC 时机。
	t.Cleanup(func() { _ = peer.session.lock.Release() })
	lease, snapshot := createOwnSessionSnapshot(t, peer)
	runtime.GC()
	report, err := testCachedBlobStore(1, 1).Reconcile(context.Background(), db.db)
	if err != nil {
		t.Fatal(err)
	}
	requireBlobCacheFilesKept(t, report, lease, snapshot)
}

func TestReconcileKeepsOwnBlobCacheSessionByName(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	store := testCachedBlobStore(1, 1)
	if err := store.cache.ensureSession(); err != nil {
		t.Fatal(err)
	}
	lease, snapshot := createOwnSessionSnapshot(t, store.cache)
	// 放掉自己的会话锁,模拟按进程计的锁语义:只剩「按名字跳过自己」这一层保护。
	if err := store.cache.session.lock.Release(); err != nil {
		t.Fatal(err)
	}
	report, err := store.Reconcile(context.Background(), db.db)
	if err != nil {
		t.Fatal(err)
	}
	requireBlobCacheFilesKept(t, report, lease, snapshot)
}

func TestReconcileKeepsOwnSnapshotsWhoseLeaseIsElsewhere(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	store := testCachedBlobStore(1, 1)
	if err := store.cache.ensureSession(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.cache.session.lock.Release() })
	lease, snapshot := createOwnSessionSnapshot(t, store.cache)
	// 进程级共享缓存的会话只建一次;测试换了 HOME 后,新根下有它的快照却没有它的租约。
	if err := os.Remove(filepath.Join(appdata.UsageDataRootPath(), lease)); err != nil {
		t.Fatal(err)
	}
	report, err := store.Reconcile(context.Background(), db.db)
	if err != nil {
		t.Fatal(err)
	}
	requireBlobCacheFilesKept(t, report, snapshot)
}

func requireReportedTempRemoval(t *testing.T, report ReconcileReport, relative string) {
	t.Helper()
	if path := filepath.Join(appdata.UsageDataRootPath(), relative); !contains(report.RemovedTempFiles, path) {
		t.Fatalf("removed temp files = %v, want %s", report.RemovedTempFiles, path)
	}
}

func requireBlobCacheFilesKept(t *testing.T, report ReconcileReport, relatives ...string) {
	t.Helper()
	for _, relative := range relatives {
		requireSecureFilePresent(t, relative, "live session file removed by reconcile: "+relative)
		if path := filepath.Join(appdata.UsageDataRootPath(), relative); contains(report.RemovedTempFiles, path) {
			t.Fatalf("reconcile reported live session file %s as removed", path)
		}
	}
}

func TestBlobCacheReclaimHonorsCancellation(t *testing.T) {
	setUsageHome(t)
	deadLease, deadSnapshot := createPreviousProcessSnapshot(t)
	orphanLease, orphan := createPreviousProcessSnapshot(t)
	if err := os.Remove(filepath.Join(appdata.UsageDataRootPath(), orphanLease)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// 已持守卫:扫描与删除都要先看 ctx。
	if removed, err := reclaimBlobCacheSessionsLocked(ctx, ""); !errors.Is(err, context.Canceled) || len(removed) != 0 {
		t.Fatalf("canceled reclaim under guard removed %v, err %v", removed, err)
	}
	// 守卫被别人占着:等守卫也得随 ctx 退出,不能一直挂着。
	held, err := acquireBlobCacheRecoveryLock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	if removed, err := reclaimCanceledWhileWaitingForGuard(t); !errors.Is(err, context.Canceled) || len(removed) != 0 {
		t.Fatalf("canceled reclaim behind held guard removed %v, err %v", removed, err)
	}
	for _, relative := range []string{deadLease, deadSnapshot, orphan} {
		requireSecureFilePresent(t, relative, "canceled reclaim removed "+relative)
	}
}

// reclaimCanceledWhileWaitingForGuard 等回收停在守卫上(第一次取 Done() 来自加锁重试的 select)
// 再取消,返回回收的结果;取消后仍不返回就判挂起。
func reclaimCanceledWhileWaitingForGuard(t *testing.T) ([]string, error) {
	t.Helper()
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &lockWaitContext{Context: parent, waiting: make(chan struct{})}
	type result struct {
		removed []string
		err     error
	}
	done := make(chan result, 1)
	go func() {
		removed, err := reclaimBlobCacheSessions(ctx, "")
		done <- result{removed: removed, err: err}
	}()
	select {
	case <-ctx.waiting:
	case outcome := <-done:
		t.Fatalf("reclaim returned before waiting for the held guard: %v, %v", outcome.removed, outcome.err)
	case <-time.After(hangGuardTimeout):
		t.Fatalf("reclaim did not reach the recovery guard within %s", hangGuardTimeout)
	}
	cancel()
	select {
	case outcome := <-done:
		return outcome.removed, outcome.err
	case <-time.After(hangGuardTimeout):
		t.Fatalf("canceled reclaim stayed blocked on the recovery guard for %s", hangGuardTimeout)
		return nil, nil
	}
}
