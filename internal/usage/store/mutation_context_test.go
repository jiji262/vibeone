package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestStoreMutationLocksHonorContextCancellation(t *testing.T) {
	t.Run("ingest", testCanceledIngest)
	t.Run("settings", testCanceledSettings)
	t.Run("search index", testCanceledSearchIndex)
	t.Run("bucket registration", testCanceledBucketRegistration)
	t.Run("bucket rebuild", testCanceledBucketRebuild)
	t.Run("export persistence", testCanceledExportPersistence)
}

func testCanceledIngest(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	content := []byte("must not reach CAS")
	artifact := usage.Artifact{ID: usage.ComputeArtifactID(content), SourceID: usage.SourceCodex,
		SizeBytes: int64(len(content)), Content: content, CapturedAt: time.Unix(1, 0).UTC(),
		CaptureLevel: usage.CaptureLevelTransportFull}
	call := func(ctx context.Context) error {
		return db.Ingest(ctx, usage.IngestBatch{Status: usage.CollectStatusComplete,
			Artifacts: []usage.Artifact{artifact}})
	}
	assertCanceledMutation(t, call)
	assertTablesEmpty(t, db, "artifacts", "usage_event_journal")
	assertNoCASFiles(t)
}

func testCanceledSettings(t *testing.T) {
	db := openTestStore(t)
	call := func(ctx context.Context) error {
		return db.CompareAndSwapSettings(ctx, 0, usage.DefaultSettings())
	}
	assertCanceledMutation(t, call)
	assertTablesEmpty(t, db, "settings", "usage_event_journal")
}

func testCanceledSearchIndex(t *testing.T) {
	db := openTestStore(t)
	call := func(ctx context.Context) error { return db.IndexSearchDocuments(ctx, nil) }
	assertCanceledMutation(t, call)
	assertTablesEmpty(t, db, "search_documents", "usage_event_journal")
}

func testCanceledBucketRegistration(t *testing.T) {
	db := openTestStore(t)
	call := func(ctx context.Context) error { return db.ensureBucketCache(ctx, "UTC", "cancel-v1") }
	assertCanceledMutation(t, call)
	assertTablesEmpty(t, db, "bucket_cache_timezones", "usage_buckets")
}

func testCanceledBucketRebuild(t *testing.T) {
	db := openTestStore(t)
	registerSentinelBucket(t, db, "UTC", "cancel-v1")
	call := func(ctx context.Context) error { return db.rebuildOneBucketCache(ctx, "UTC", "cancel-v1") }
	assertCanceledMutation(t, call)
	if got := rowCount(t, db, "usage_buckets"); got != 2 {
		t.Fatalf("canceled bucket rebuild changed %d rows", got)
	}
}

func testCanceledExportPersistence(t *testing.T) {
	db := openTestStore(t)
	artifact := usage.Artifact{ID: usage.ComputeArtifactID([]byte("export")), SourceID: usage.SourceRelay,
		SizeBytes: 6, CapturedAt: time.Unix(1, 0).UTC(), CaptureLevel: usage.CaptureLevelTransportFull}
	call := func(ctx context.Context) error {
		_, err := db.persistExportArtifact(ctx, usage.ExportRequest{Filter: queryTestFilter(), Format: "json"}, artifact)
		return err
	}
	assertCanceledMutation(t, call)
	assertTablesEmpty(t, db, "artifacts", "artifact_refs", "usage_event_journal")
}

func TestPendingStoreMutationLocksHonorContextCancellation(t *testing.T) {
	t.Run("delete", testCanceledDelete)
	t.Run("blob put", testCanceledBlobPut)
	t.Run("blob garbage collection", testCanceledBlobGarbageCollection)
	t.Run("reconcile", testCanceledReconcile)
}

func testCanceledDelete(t *testing.T) {
	db := openTestStore(t)
	call := func(ctx context.Context) error {
		_, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
			Identities: []string{"session:missing"}}}, DeleteOptions{})
		return err
	}
	assertCanceledMutation(t, call)
	assertTablesEmpty(t, db, "tombstones", "usage_event_journal")
}

func testCanceledBlobPut(t *testing.T) {
	setUsageHome(t)
	reader := newEOFSignalReader([]byte("must not be published"))
	var artifact usage.Artifact
	call := func(ctx context.Context) error {
		var err error
		artifact, err = NewBlobStore().Put(ctx, reader)
		return err
	}
	assertCanceledMutationAfter(t, call, func() { waitMutationSignal(t, reader.eof, "blob input") })
	if artifact.ID != "" {
		clearPendingArtifacts([]usage.Artifact{artifact})
	}
	assertNoUsageFiles(t)
}

func testCanceledBlobGarbageCollection(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	call := func(ctx context.Context) error { return db.garbageCollectArtifactIDs(ctx, nil) }
	assertCanceledMutation(t, call)
	assertNoUsageFiles(t)
}

func testCanceledReconcile(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	ready, proceed := make(chan struct{}), make(chan struct{})
	blobs := &localBlobStore{now: time.Now, cache: sharedBlobSnapshots,
		inspect: func(context.Context, map[string]string) ([]string, error) {
			close(ready)
			<-proceed
			return nil, nil
		}}
	call := func(ctx context.Context) error {
		_, err := blobs.Reconcile(ctx, db.db)
		return err
	}
	assertCanceledMutationAfter(t, call, func() {
		waitMutationSignal(t, ready, "reconcile inspection")
		close(proceed)
	})
	assertTablesEmpty(t, db, "artifacts", "usage_event_journal")
	assertNoUsageFiles(t)
}

func TestStoreMutationDeadlinesLeaveStateUnchanged(t *testing.T) {
	t.Run("delete", testDeadlineDelete)
	t.Run("blob put", testDeadlineBlobPut)
	t.Run("reconcile", testDeadlineReconcile)
}

func testDeadlineDelete(t *testing.T) {
	db := openTestStore(t)
	call := func(ctx context.Context) error {
		_, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
			Identities: []string{"session:missing"}}}, DeleteOptions{})
		return err
	}
	assertMutationDeadlineAfter(t, call, func() {})
	assertTablesEmpty(t, db, "tombstones", "usage_event_journal")
}

func testDeadlineBlobPut(t *testing.T) {
	setUsageHome(t)
	reader := newEOFSignalReader([]byte("deadline must not publish"))
	var artifact usage.Artifact
	call := func(ctx context.Context) error {
		var err error
		artifact, err = NewBlobStore().Put(ctx, reader)
		return err
	}
	assertMutationDeadlineAfter(t, call, func() { waitMutationSignal(t, reader.eof, "blob input") })
	if artifact.ID != "" {
		clearPendingArtifacts([]usage.Artifact{artifact})
	}
	assertNoUsageFiles(t)
}

func testDeadlineReconcile(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	call := func(ctx context.Context) error {
		_, err := NewBlobStore().Reconcile(ctx, db.db)
		return err
	}
	assertMutationDeadlineAfter(t, call, func() {})
	assertTablesEmpty(t, db, "artifacts", "usage_event_journal")
	assertNoUsageFiles(t)
}
