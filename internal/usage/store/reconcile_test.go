package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

func TestReconcileCleansStaleTempAndReportsCrashFixtures(t *testing.T) {
	setUsageHome(t)
	ctx := context.Background()
	dbStore, err := Open(ctx, appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	dbStore.AwaitStartupMaintenance()
	defer dbStore.Close()

	staleTemp := createStaleTemp(t)
	blobs := NewBlobStore()
	orphan, err := blobs.Put(ctx, bytes.NewReader([]byte("blob-only")))
	if err != nil {
		t.Fatal(err)
	}
	clearPendingArtifacts([]usage.Artifact{orphan}) // Simulate restart after file publish and before DB commit.
	missingID := "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	insertArtifactRef(t, dbStore.db, missingID)

	report, err := blobs.Reconcile(ctx, dbStore.db)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(report.RemovedTempFiles, staleTemp) {
		t.Fatalf("removed temp = %v, want %s", report.RemovedTempFiles, staleTemp)
	}
	if !contains(report.OrphanBlobIDs, orphan.ID) || !contains(report.MissingBlobIDs, missingID) {
		t.Fatalf("reconcile report = %#v", report)
	}
	if !contains(report.GarbageCollectedIDs, orphan.ID) {
		t.Fatalf("garbage collected = %v, want %s", report.GarbageCollectedIDs, orphan.ID)
	}
	assertMissing(t, staleTemp)
	orphanPath, _ := appdata.UsageBlobPath(orphan.ID)
	assertMissing(t, orphanPath)
}

func TestReconcileNeverDeletesReferencedBlob(t *testing.T) {
	setUsageHome(t)
	ctx := context.Background()
	dbStore, err := Open(ctx, appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	dbStore.AwaitStartupMaintenance()
	defer dbStore.Close()

	blobs := NewBlobStore()
	artifact, err := blobs.Put(ctx, bytes.NewReader([]byte("referenced")))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, artifact)
	insertArtifactRef(t, dbStore.db, artifact.ID)
	report, err := blobs.Reconcile(ctx, dbStore.db)
	if err != nil {
		t.Fatal(err)
	}
	if contains(report.OrphanBlobIDs, artifact.ID) || contains(report.GarbageCollectedIDs, artifact.ID) {
		t.Fatalf("referenced blob reported as garbage: %#v", report)
	}
	path, _ := appdata.UsageBlobPath(artifact.ID)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("referenced blob removed: %v", err)
	}
}

func TestReconcileKeepsPendingBlobUntilIngestCommit(t *testing.T) {
	setUsageHome(t)
	ctx := context.Background()
	dbStore, err := Open(ctx, appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	dbStore.AwaitStartupMaintenance()
	defer dbStore.Close()

	blobs := NewBlobStore()
	artifact, err := blobs.Put(ctx, bytes.NewReader([]byte("pending")))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, artifact)
	report, err := blobs.Reconcile(ctx, dbStore.db)
	if err != nil {
		t.Fatal(err)
	}
	if contains(report.GarbageCollectedIDs, artifact.ID) {
		t.Fatalf("pending blob was garbage collected: %#v", report)
	}
	path, _ := appdata.UsageBlobPath(artifact.ID)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("pending blob removed before ingest: %v", err)
	}
}

func TestReconcileConcurrentIngestNeverDeletesReferencedBlob(t *testing.T) {
	usagetest.WithRawEvidence(t)
	setUsageHome(t)
	ctx := context.Background()
	dbStore, err := Open(ctx, appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	dbStore.AwaitStartupMaintenance()
	defer dbStore.Close()
	blobs := NewBlobStore()
	artifact, err := blobs.Put(ctx, bytes.NewReader([]byte("concurrent")))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, artifact)
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{artifact}, Events: []usage.Event{{
			ID: "concurrent-event", Type: "raw", At: time.Now().UTC(),
			CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID,
		}}}
	start := make(chan struct{})
	errs := make(chan error, 2)
	go func() { <-start; errs <- dbStore.Ingest(ctx, batch) }()
	go func() { <-start; _, err := blobs.Reconcile(ctx, dbStore.db); errs <- err }()
	close(start)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	path, _ := appdata.UsageBlobPath(artifact.ID)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("concurrent ingest lost referenced blob: %v", err)
	}
}

func TestReconcileIntegrityScanDoesNotBlockIngest(t *testing.T) {
	setUsageHome(t)
	ctx := context.Background()
	dbStore, err := Open(ctx, appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	dbStore.AwaitStartupMaintenance()
	// 用 Cleanup 而不是 defer:Cleanup 后进先出,下面放行对账的 Cleanup 会先于关库执行。
	t.Cleanup(func() { _ = dbStore.Close() })
	scan := holdIntegrityScan(t, NewBlobStore().(*localBlobStore), dbStore.db)
	select {
	case <-scan.started:
	case <-scan.done:
		t.Fatalf("Reconcile() returned before integrity scan: %v", scan.err)
	}
	// 确定性判据:锁顺序一旦颠倒,检查开始时写者锁已被占用,这里立即失败,不靠计时。
	if scan.writerHeld {
		t.Fatal("integrity scan ran under the unique writer lock")
	}
	ingested := make(chan error, 1)
	go func() { ingested <- dbStore.Ingest(ctx, usage.IngestBatch{Status: usage.CollectStatusComplete}) }()
	select {
	case err := <-ingested:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(hangGuardTimeout):
		t.Fatal("integrity scan blocked the unique writer")
	}
	scan.finish()
	if scan.err != nil {
		t.Fatal(scan.err)
	}
}

// heldIntegrityScan 让一次对账停在完整性检查里,直到 finish 放行。
type heldIntegrityScan struct {
	started, release, done chan struct{}
	releaseOnce            sync.Once
	writerHeld             bool  // close(started) 之前写入
	err                    error // close(done) 之前写入
}

// holdIntegrityScan 后台启动对账并卡在 inspect;Cleanup 保证任何失败路径都放行并等它退出。
func holdIntegrityScan(t *testing.T, blobs *localBlobStore, db *sql.DB) *heldIntegrityScan {
	t.Helper()
	scan := &heldIntegrityScan{started: make(chan struct{}), release: make(chan struct{}), done: make(chan struct{})}
	blobs.inspect = func(context.Context, map[string]string) ([]string, error) {
		// 非阻塞探测唯一写者锁:拿得到就立刻还回去,拿不到说明检查跑在锁内。
		select {
		case <-usageMutationMu.token:
			usageMutationMu.Unlock()
		default:
			scan.writerHeld = true
		}
		close(scan.started)
		<-scan.release
		return nil, nil
	}
	go func() {
		defer close(scan.done)
		_, scan.err = blobs.Reconcile(context.Background(), db)
	}()
	t.Cleanup(scan.finish)
	return scan
}

func (scan *heldIntegrityScan) finish() {
	scan.releaseOnce.Do(func() { close(scan.release) })
	<-scan.done
}

func TestReconcileReportsCorruptGzipAndRawHash(t *testing.T) {
	setUsageHome(t)
	ctx := context.Background()
	dbStore, err := Open(ctx, appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	dbStore.AwaitStartupMaintenance()
	defer dbStore.Close()

	gzipID := "sha256:" + strings.Repeat("c", 64)
	gzipPath, _ := appdata.UsageBlobPath(gzipID)
	if err := os.MkdirAll(filepath.Dir(gzipPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gzipPath, []byte("not gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	hashID := "sha256:" + strings.Repeat("d", 64)
	hashPath, _ := appdata.UsageBlobPath(hashID)
	writeCompressedFixture(t, hashPath, []byte("valid gzip with mismatched raw hash"))
	insertArtifactRef(t, dbStore.db, gzipID)
	insertArtifactRef(t, dbStore.db, hashID)

	report, err := NewBlobStore().Reconcile(ctx, dbStore.db)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(report.CorruptBlobIDs, gzipID) || !contains(report.CorruptBlobIDs, hashID) {
		t.Fatalf("corrupt blobs = %v, want %s and %s", report.CorruptBlobIDs, gzipID, hashID)
	}
}

func TestBlobReaderHonorsCanceledContextAfterAuthentication(t *testing.T) {
	setUsageHome(t)
	store := NewBlobStore()
	artifact, err := store.Put(context.Background(), strings.NewReader("context-bound artifact"))
	if err != nil {
		t.Fatal(err)
	}
	clearArtifactsOnCleanup(t, artifact)
	ctx, cancel := context.WithCancel(context.Background())
	reader, err := store.Open(ctx, artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := reader.Read(make([]byte, 1)); !errors.Is(err, context.Canceled) {
		t.Fatalf("read after cancellation = %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
}

func createStaleTemp(t *testing.T) string {
	t.Helper()
	if err := os.MkdirAll(appdata.UsageTempRootPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(appdata.UsageTempRootPath(), "blob-interrupted")
	if err := os.WriteFile(path, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * staleBlobTempAge)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	return path
}

func insertArtifactRef(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO artifacts
		(id, canonical_id, content_hash, source_tool, size_bytes, captured_at, capture_level)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, id, id, id, usage.SourceCodex, 1, time.Now().UnixMilli(), usage.CaptureLevelSessionOnly)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO artifact_refs(artifact_id, entity_type, entity_id, field)
		VALUES (?, 'test', 'fixture', 'artifact_id')`, id); err != nil {
		t.Fatal(err)
	}
}

func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("path still exists %s: %v", path, err)
	}
}

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
