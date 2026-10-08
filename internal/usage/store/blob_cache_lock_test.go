package store

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/appdata"
)

func TestBlobSnapshotCacheDoesNotBlockHitsOrInvalidationDuringBuild(t *testing.T) {
	setUsageHome(t)
	store := testCachedBlobStore(4, 32<<20)
	small := putCacheFixture(t, store, "cached small artifact")
	invalidated := putCacheFixture(t, store, "invalidate me")
	large, err := store.Put(context.Background(), bytes.NewReader(bytes.Repeat([]byte("large"), 1<<20)))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, small, invalidated, large)
	if got := readBlobRange(t, store, small.ID, 0, 6); string(got) != "cached" {
		t.Fatalf("cached content = %q", got)
	}
	_ = readBlobRange(t, store, invalidated.ID, 0, 1)

	started, release := make(chan struct{}), make(chan struct{})
	store.cache.buildSnapshot = func(input blobSnapshotBuild) (builtBlobSnapshot, error) {
		close(started)
		<-release
		return buildVerifiedRawSnapshot(input)
	}
	largeDone := openAndCloseBlob(store, large.ID)
	<-started
	hitDone := openAndCloseBlob(store, small.ID)
	invalidateDone := make(chan error, 1)
	go func() { invalidateDone <- store.cache.invalidate(invalidated.ID) }()
	assertCacheOperationCompletes(t, "cached hit", hitDone)
	assertCacheOperationCompletes(t, "invalidation", invalidateDone)
	close(release)
	assertCacheOperationCompletes(t, "large build", largeDone)
}

func TestBlobSnapshotCacheDoesNotReuseDeletedSourceAfterInvalidation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot unlink the in-flight source handle")
	}
	setUsageHome(t)
	store := testCachedBlobStore(2, 1<<20)
	artifact := putCacheFixture(t, store, "deleted while building")
	clearArtifactsOnCleanup(t, artifact)
	started, release := make(chan struct{}), make(chan struct{})
	store.cache.buildSnapshot = func(input blobSnapshotBuild) (builtBlobSnapshot, error) {
		close(started)
		<-release
		return buildVerifiedRawSnapshot(input)
	}
	builderDone := openAndCloseBlob(store, artifact.ID)
	<-started
	waiterDone := openAndCloseBlob(store, artifact.ID)
	waitForBlobSnapshotWaiter(t, store.cache)
	relative, _, err := safeBlobRelativePath(artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := removeUsageFile(relative); err != nil {
		t.Fatal(err)
	}
	if err := store.cache.invalidate(artifact.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	assertCacheOperationCompletes(t, "builder", builderDone)
	select {
	case err := <-waiterDone:
		if err == nil {
			t.Fatal("waiter reused a deleted compressed source")
		}
	case <-time.After(hangGuardTimeout):
		t.Fatalf("waiter remained blocked %s after invalidation", hangGuardTimeout)
	}
}

func TestBlobSnapshotCacheCompletesConcurrentUncachedReads(t *testing.T) {
	setUsageHome(t)
	store := testCachedBlobStore(1, 1)
	artifact, err := store.Put(context.Background(), bytes.NewReader(bytes.Repeat([]byte("large"), 1<<20)))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, artifact)
	started, release := make(chan struct{}), make(chan struct{})
	var builds atomic.Int32
	store.cache.buildSnapshot = func(input blobSnapshotBuild) (builtBlobSnapshot, error) {
		if builds.Add(1) == 1 {
			close(started)
			<-release
		}
		return buildVerifiedRawSnapshot(input)
	}
	owner := openAndCloseBlob(store, artifact.ID)
	<-started
	first, second := openAndCloseBlob(store, artifact.ID), openAndCloseBlob(store, artifact.ID)
	waitForBlobSnapshotWaiters(t, store.cache, 2)
	close(release)
	assertCacheOperationCompletes(t, "owner", owner)
	assertCacheOperationCompletes(t, "first waiter", first)
	assertCacheOperationCompletes(t, "second waiter", second)
	assertBlobSnapshotBuilds(t, &builds, 1)
}

func assertBlobSnapshotBuilds(t *testing.T, builds *atomic.Int32, want int32) {
	t.Helper()
	if got := builds.Load(); got != want {
		t.Fatalf("concurrent uncached snapshot builds = %d, want %d", got, want)
	}
}

func TestBlobSnapshotCacheRecoversSnapshotsFromPreviousProcess(t *testing.T) {
	setUsageHome(t)
	ownerRelative, relative := createPreviousProcessSnapshot(t)
	cache := newBlobSnapshotCache(1, 1)
	if err := cache.recoverSnapshots(); err != nil {
		t.Fatal(err)
	}
	requireSecureFileMissing(t, relative, "previous-process snapshot was retained")
	requireSecureFileMissing(t, ownerRelative, "stale session lease was retained")
}

func createPreviousProcessSnapshot(t *testing.T) (string, string) {
	t.Helper()
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	owner, ownerRelative, err := appdata.SecureCreateTemp(usageTempRelativeRoot, blobCacheSessionPrefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	file, relative, err := appdata.SecureCreateTemp(usageTempRelativeRoot, "cache-"+filepath.Base(ownerRelative)+"-")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("previous process snapshot"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return ownerRelative, relative
}

func requireSecureFileMissing(t *testing.T, relative, retainedMessage string) {
	t.Helper()
	if file, err := appdata.SecureOpenFile(relative, os.O_RDONLY, 0); err == nil {
		_ = file.Close()
		t.Fatal(retainedMessage)
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestBlobSnapshotCacheKeepsActivePeerSnapshots(t *testing.T) {
	setUsageHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	peer := newBlobSnapshotCache(1, 1)
	if err := peer.ensureSession(); err != nil {
		t.Fatal(err)
	}
	// 会话锁由 *os.File 持有:peer 一旦不再被引用,GC 的 finalizer 会关掉 fd、
	// 释放 flock,恢复就把「活着的」对端当成死会话清掉。用 Cleanup 让 peer
	// 活到测试结束再放锁,下面再主动 GC 一次,结论不靠 GC 时机。
	t.Cleanup(func() { _ = peer.session.lock.Release() })
	file, relative, err := appdata.SecureCreateTemp(usageTempRelativeRoot, peer.session.prefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	current := newBlobSnapshotCache(1, 1)
	if err := current.ensureSession(); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	if err := current.recoverSnapshots(); err != nil {
		t.Fatal(err)
	}
	file, err = appdata.SecureOpenFile(relative, os.O_RDONLY, 0)
	if err != nil {
		t.Fatalf("active peer snapshot removed: %v", err)
	}
	_ = file.Close()
}

func TestStaleCleanupKeepsActiveCacheSessionLeaseAndRecoveryLock(t *testing.T) {
	setUsageHome(t)
	cache := newBlobSnapshotCache(1, 1)
	if err := cache.ensureSession(); err != nil {
		t.Fatal(err)
	}
	lease := filepath.Join(appdata.UsageTempRootPath(), strings.TrimSuffix(strings.TrimPrefix(cache.session.prefix, "cache-"), "-"))
	guard := filepath.Join(appdata.UsageDataRootPath(), blobCacheRecoveryLock)
	old := time.Now().Add(-2 * staleBlobTempAge)
	for _, path := range []string{lease, guard} {
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cleanStaleBlobTemps(context.Background(), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{lease, guard} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("active cache control %s removed: %v", path, err)
		}
	}
}

func openAndCloseBlob(store *localBlobStore, id string) <-chan error {
	done := make(chan error, 1)
	go func() {
		reader, err := store.Open(context.Background(), id)
		if err == nil {
			err = reader.Close()
		}
		done <- err
	}()
	return done
}

func waitForBlobSnapshotWaiter(t *testing.T, cache *blobSnapshotCache) {
	waitForBlobSnapshotWaiters(t, cache, 1)
}

// blobSnapshotWaiterPollInterval 是轮询间隔,不是断言预算;等待上限由 hangGuardTimeout 决定。
const blobSnapshotWaiterPollInterval = time.Millisecond

func waitForBlobSnapshotWaiters(t *testing.T, cache *blobSnapshotCache, minimum uint64) {
	t.Helper()
	deadline := time.After(hangGuardTimeout)
	for {
		cache.mu.Lock()
		var waiters uint64
		for _, flight := range cache.inFlight {
			waiters += flight.waiters
		}
		cache.mu.Unlock()
		if waiters >= minimum {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("waiter did not join snapshot flight within %s", hangGuardTimeout)
		case <-time.After(blobSnapshotWaiterPollInterval):
		}
	}
}

func assertCacheOperationCompletes(t *testing.T, name string, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	case <-time.After(hangGuardTimeout):
		t.Fatalf("%s did not complete within %s", name, hangGuardTimeout)
	}
}
