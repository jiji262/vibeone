package store

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

func TestBlobRangeReusesSnapshotAcrossPaginatedOffsets(t *testing.T) {
	setUsageHome(t)
	store := testCachedBlobStore(4, 4<<20)
	payload := bytes.Repeat([]byte("0123456789abcdef"), 1<<17)
	artifact, err := store.Put(context.Background(), bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, artifact)
	const page = int64(256 << 10)
	for _, offset := range []int64{0, page, 2 * page, 3 * page} {
		got := readBlobRange(t, store, artifact.ID, offset, page)
		if !bytes.Equal(got, payload[offset:offset+page]) {
			t.Fatalf("range at %d differs", offset)
		}
	}
	if _, _, builds := blobCacheStats(store.cache); builds != 1 {
		t.Fatalf("verified snapshot builds = %d, want 1", builds)
	}
}

func TestDefaultBlobSnapshotCacheBoundsLargeArtifacts(t *testing.T) {
	cache := newBlobSnapshotCache(defaultBlobCacheEntries, defaultBlobCacheBytes)
	if !cache.cacheable(65 << 20) {
		t.Fatal("65 MiB artifact should fit the bounded default disk cache")
	}
	if cache.cacheable(defaultBlobCacheBytes + 1) {
		t.Fatal("artifact larger than the disk budget must not be cached")
	}
}

func TestBlobSnapshotCacheEvictsByEntryAndByteBounds(t *testing.T) {
	setUsageHome(t)
	store := testCachedBlobStore(1, 300<<10)
	first, err := store.Put(context.Background(), bytes.NewReader(bytes.Repeat([]byte("a"), 256<<10)))
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Put(context.Background(), bytes.NewReader(bytes.Repeat([]byte("b"), 256<<10)))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, first, second)
	for _, id := range []string{first.ID, second.ID, first.ID} {
		_ = readBlobRange(t, store, id, 0, 1)
	}
	entries, size, builds := blobCacheStats(store.cache)
	if entries != 1 || size > 300<<10 || builds != 3 {
		t.Fatalf("cache entries/bytes/builds = %d/%d/%d", entries, size, builds)
	}
}

func TestBlobSnapshotCacheKeepsMostRecentlyReadEntry(t *testing.T) {
	setUsageHome(t)
	store := testCachedBlobStore(2, 1<<20)
	first := putCacheFixture(t, store, "first")
	second := putCacheFixture(t, store, "second")
	third := putCacheFixture(t, store, "third")
	clearArtifactsOnCleanup(t, first, second, third)
	for _, id := range []string{first.ID, second.ID, first.ID, third.ID, first.ID, second.ID} {
		_ = readBlobRange(t, store, id, 0, 1)
	}
	if _, _, builds := blobCacheStats(store.cache); builds != 4 {
		t.Fatalf("verified snapshot builds = %d, want 4", builds)
	}
}

func TestBlobSnapshotCacheRevalidatesChangedCASIdentity(t *testing.T) {
	setUsageHome(t)
	store := testCachedBlobStore(2, 1<<20)
	artifact, err := store.Put(context.Background(), strings.NewReader(strings.Repeat("original", 4096)))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, artifact)
	_ = readBlobRange(t, store, artifact.ID, 0, 8)
	path, _ := appdata.UsageBlobPath(artifact.ID)
	writeCompressedFixture(t, path, []byte("tampered replacement"))
	reader, err := store.OpenRange(context.Background(), artifact.ID, 0, 8)
	if reader != nil {
		_ = reader.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("changed CAS identity reader=%T err=%v", reader, err)
	}
}

func TestDeleteDefaultGCTargetsOnlyDeletedArtifacts(t *testing.T) {
	usagetest.WithRawEvidence(t)
	setUsageHome(t)
	ctx := context.Background()
	dbStore, err := Open(ctx, appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dbStore.Close() })
	// 生产路径的 Open 会在后台做 blob 对账垃圾回收;先等它结束,避免它删掉测试随后造出的 blob 或孤儿。
	dbStore.AwaitStartupMaintenance()
	blobs := testCachedBlobStore(4, 4<<20)
	dbStore.publisher = blobs
	target := rawArtifact([]byte("targeted delete"))
	if err := dbStore.Ingest(ctx, deletableArtifactBatch(target)); err != nil {
		t.Fatal(err)
	}
	reader, err := blobs.Open(ctx, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	_ = reader.Close()
	orphan, err := blobs.Put(ctx, strings.NewReader("unrelated orphan"))
	if err != nil {
		t.Fatal(err)
	}
	clearPendingArtifacts([]usage.Artifact{orphan})
	if _, err := dbStore.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"cache-delete-session"},
	}}, DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	targetPath, _ := appdata.UsageBlobPath(target.ID)
	assertMissing(t, targetPath)
	orphanPath, _ := appdata.UsageBlobPath(orphan.ID)
	if _, err := os.Stat(orphanPath); err != nil {
		t.Fatalf("targeted GC removed unrelated orphan: %v", err)
	}
	if entries, _, _ := blobCacheStats(blobs.cache); entries != 0 {
		t.Fatalf("deleted artifact remained in verified cache: %d entries", entries)
	}
}

func TestConcurrentReconcileIsIdempotent(t *testing.T) {
	setUsageHome(t)
	ctx := context.Background()
	dbStore, err := Open(ctx, appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dbStore.Close() })
	// 生产路径的 Open 会在后台做 blob 对账垃圾回收;先等它结束,避免它删掉测试随后造出的 blob 或孤儿。
	dbStore.AwaitStartupMaintenance()
	blobs := testCachedBlobStore(2, 1<<20)
	orphan, err := blobs.Put(ctx, strings.NewReader("double reconcile"))
	if err != nil {
		t.Fatal(err)
	}
	clearPendingArtifacts([]usage.Artifact{orphan})
	release := make(chan struct{})
	var arrived atomic.Int32
	blobs.inspect = func(ctx context.Context, paths map[string]string) ([]string, error) {
		if arrived.Add(1) == 2 {
			close(release)
		}
		<-release
		return inspectBlobIntegrity(ctx, paths)
	}
	var wait sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wait.Add(1)
		go func() { defer wait.Done(); _, err := blobs.Reconcile(ctx, dbStore.db); errs <- err }()
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestConcurrentStaleTempCleanupIsIdempotent(t *testing.T) {
	setUsageHome(t)
	for range 20 {
		createStaleTemp(t)
		start := make(chan struct{})
		errs := make(chan error, 2)
		for range 2 {
			go func() { <-start; _, err := cleanStaleBlobTemps(context.Background(), time.Now().UTC()); errs <- err }()
		}
		close(start)
		for range 2 {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestReconcileCleansCrashedRawCacheSnapshot(t *testing.T) {
	setUsageHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(appdata.UsageTempRootPath(), "cache-crash")
	if err := os.WriteFile(path, []byte("sensitive raw cache"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * staleBlobTempAge)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	removed, err := cleanStaleBlobTemps(context.Background(), time.Now().UTC())
	if err != nil || !contains(removed, path) {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	assertMissing(t, path)
}

func testCachedBlobStore(entries int, bytes int64) *localBlobStore {
	return &localBlobStore{now: time.Now, inspect: inspectBlobIntegrity, cache: newBlobSnapshotCache(entries, bytes)}
}

func putCacheFixture(t *testing.T, store *localBlobStore, content string) usage.Artifact {
	t.Helper()
	artifact, err := store.Put(context.Background(), strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	return artifact
}

func blobCacheStats(cache *blobSnapshotCache) (int, int64, uint64) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	return len(cache.entries), cache.totalBytes, cache.builds
}

func readBlobRange(t *testing.T, store *localBlobStore, id string, offset, limit int64) []byte {
	t.Helper()
	reader, err := store.OpenRange(context.Background(), id, offset, limit)
	if err != nil {
		t.Fatal(err)
	}
	content, readErr := io.ReadAll(reader)
	if err := errorsJoin(readErr, reader.Close()); err != nil {
		t.Fatal(err)
	}
	return content
}

func deletableArtifactBatch(artifact usage.Artifact) usage.IngestBatch {
	batch := rawArtifactBatch(artifact)
	batch.Sessions = []usage.Session{{ID: "cache-delete-session", SourceID: usage.SourceCodex,
		NativeID: "cache-delete-native", CaptureLevel: usage.CaptureLevelSessionOnly,
		StartedAt: artifact.CapturedAt, EndedAt: artifact.CapturedAt}}
	batch.Events = []usage.Event{{ID: "cache-delete-event", SessionID: "cache-delete-session",
		Type: "raw", At: artifact.CapturedAt, CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID}}
	return batch
}

func errorsJoin(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
