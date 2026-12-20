package store

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

func TestIngestCollectsPrepublishedRawDroppedByTombstoneFilter(t *testing.T) {
	usagetest.WithRawEvidence(t)
	t.Setenv("HOME", t.TempDir())
	db := openTestStore(t)
	insertTestTombstone(t, db, "request", "deleted-request")
	blobs := NewBlobStore()
	artifact, err := blobs.Put(context.Background(), bytes.NewReader([]byte("late raw evidence")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clearPendingArtifactLeases([]usage.Artifact{artifact}) })
	reader, err := blobs.Open(context.Background(), artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(reader); err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	artifact.SourceID = usage.SourceRelay
	artifact.CapturedAt = time.Unix(100, 0).UTC()
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Events: []usage.Event{{ID: "late-event", RequestID: "deleted-request", Type: "raw",
			At: artifact.CapturedAt, CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID}},
		Artifacts: []usage.Artifact{artifact}}

	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	assertUsageTablesEmpty(t, db, "events", "artifacts", "artifact_refs")
	if exists, err := blobExistsForTest(artifact.ID); err != nil || exists {
		t.Fatalf("filtered prepublished blob exists=%v err=%v", exists, err)
	}
	if reader, err := blobs.Open(context.Background(), artifact.ID); err == nil {
		_ = reader.Close()
		t.Fatal("filtered prepublished blob remained readable through cache")
	}
}

func TestIngestKeepsFilteredBlobReferencedByLiveFact(t *testing.T) {
	usagetest.WithRawEvidence(t)
	t.Setenv("HOME", t.TempDir())
	db := openTestStore(t)
	blobs := NewBlobStore()
	artifact := putGCArtifact(t, blobs, "shared raw evidence")
	at := time.Unix(100, 0).UTC()
	live := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Events: []usage.Event{{ID: "live-event", Type: "raw", At: at,
			CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID}},
		Artifacts: []usage.Artifact{artifact}}
	if err := db.Ingest(context.Background(), live); err != nil {
		t.Fatal(err)
	}
	insertTestTombstone(t, db, "request", "deleted-request")
	duplicate := putGCArtifact(t, blobs, "shared raw evidence")
	late := filteredEventBatch(duplicate, "deleted-request", at.Add(time.Second))
	if err := db.Ingest(context.Background(), late); err != nil {
		t.Fatal(err)
	}
	if exists, err := blobExistsForTest(artifact.ID); err != nil || !exists {
		t.Fatalf("referenced filtered blob exists=%v err=%v", exists, err)
	}
	if got := rowCount(t, db, "artifact_refs"); got != 1 {
		t.Fatalf("live artifact refs = %d, want 1", got)
	}
}

func TestIngestKeepsFilteredBlobWithAnotherPendingPublisher(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	db := openTestStore(t)
	insertTestTombstone(t, db, "request", "deleted-request")
	blobs := NewBlobStore()
	first := putGCArtifact(t, blobs, "concurrent raw evidence")
	second := putGCArtifact(t, blobs, "concurrent raw evidence")
	if err := db.Ingest(context.Background(), filteredEventBatch(
		first, "deleted-request", time.Unix(100, 0).UTC())); err != nil {
		t.Fatal(err)
	}
	if exists, err := blobExistsForTest(first.ID); err != nil || !exists {
		t.Fatalf("peer-pending filtered blob exists=%v err=%v", exists, err)
	}
	if !isPendingArtifact(second.ID) {
		t.Fatal("peer pending artifact lease was consumed")
	}
	clearPendingArtifactLeases([]usage.Artifact{second})
}

func TestIngestRestoresFilteredBlobWhenQuarantineRemovalFails(t *testing.T) {
	usagetest.WithRawEvidence(t)
	t.Setenv("HOME", t.TempDir())
	db := openTestStore(t)
	insertTestTombstone(t, db, "request", "deleted-request")
	artifact := putGCArtifact(t, NewBlobStore(), "retryable raw evidence")
	batch := filteredEventBatch(artifact, "deleted-request", time.Unix(100, 0).UTC())
	sentinel := errors.New("remove quarantine failed")
	originalRemove := removeQuarantinedUsageFile
	removeQuarantinedUsageFile = func(string) error { return sentinel }
	t.Cleanup(func() { removeQuarantinedUsageFile = originalRemove })

	err := db.Ingest(context.Background(), batch)
	removeQuarantinedUsageFile = originalRemove
	if !errors.Is(err, sentinel) {
		t.Fatalf("ingest error = %v, want %v", err, sentinel)
	}
	if exists, statErr := blobExistsForTest(artifact.ID); statErr != nil || !exists {
		t.Fatalf("restored filtered blob exists=%v err=%v", exists, statErr)
	}
	if isPendingArtifact(artifact.ID) {
		t.Fatal("failed filtered GC leaked pending lease")
	}
	assertUsageTablesEmpty(t, db, "events", "artifacts", "artifact_refs")
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if exists, statErr := blobExistsForTest(artifact.ID); statErr != nil || exists {
		t.Fatalf("retried filtered blob exists=%v err=%v", exists, statErr)
	}
}

func TestIngestRetriesFilteredSnapshotInvalidationAfterCASRemoval(t *testing.T) {
	usagetest.WithRawEvidence(t)
	t.Setenv("HOME", t.TempDir())
	db := openTestStore(t)
	insertTestTombstone(t, db, "request", "deleted-request")
	blobs := NewBlobStore()
	artifact := putGCArtifact(t, blobs, "cached retry raw evidence")
	cacheArtifactForTest(t, blobs, artifact.ID)
	snapshot := cachedSnapshotRelativeForTest(t, artifact.ID)
	batch := filteredEventBatch(artifact, "deleted-request", time.Unix(100, 0).UTC())
	sentinel := errors.New("invalidate snapshot failed")
	originalInvalidate := invalidateFilteredBlobSnapshot
	invalidateFilteredBlobSnapshot = func(string) error { return sentinel }
	t.Cleanup(func() { invalidateFilteredBlobSnapshot = originalInvalidate })

	err := db.Ingest(context.Background(), batch)
	invalidateFilteredBlobSnapshot = originalInvalidate
	if !errors.Is(err, sentinel) {
		t.Fatalf("ingest error = %v, want %v", err, sentinel)
	}
	if exists, statErr := secureBlobExists(snapshot); statErr != nil || !exists {
		t.Fatalf("failed snapshot remains=%v err=%v", exists, statErr)
	}
	if isPendingArtifact(artifact.ID) {
		t.Fatal("failed snapshot invalidation leaked pending lease")
	}
	assertUsageTablesEmpty(t, db, "events", "artifacts", "artifact_refs")
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if exists, statErr := secureBlobExists(snapshot); statErr != nil || exists {
		t.Fatalf("retried snapshot remains=%v err=%v", exists, statErr)
	}
}

func putGCArtifact(t *testing.T, blobs BlobStore, content string) usage.Artifact {
	t.Helper()
	artifact, err := blobs.Put(context.Background(), bytes.NewReader([]byte(content)))
	if err != nil {
		t.Fatal(err)
	}
	artifact.SourceID = usage.SourceRelay
	artifact.CapturedAt = time.Unix(100, 0).UTC()
	t.Cleanup(func() { clearPendingArtifactLeases([]usage.Artifact{artifact}) })
	return artifact
}

func filteredEventBatch(artifact usage.Artifact, requestID string, at time.Time) usage.IngestBatch {
	return usage.IngestBatch{Status: usage.CollectStatusComplete,
		Events: []usage.Event{{ID: "late-event", RequestID: requestID, Type: "raw", At: at,
			CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID}},
		Artifacts: []usage.Artifact{artifact}}
}

func blobExistsForTest(id string) (bool, error) {
	relative, _, err := safeBlobRelativePath(id)
	if err != nil {
		return false, err
	}
	return secureBlobExists(relative)
}

func cacheArtifactForTest(t *testing.T, blobs BlobStore, id string) {
	t.Helper()
	reader, err := blobs.Open(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, reader); err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
}

func cachedSnapshotRelativeForTest(t *testing.T, id string) string {
	t.Helper()
	key := filepath.Clean(appdata.UsageDataRootPath()) + "\x00" + id
	sharedBlobSnapshots.mu.Lock()
	defer sharedBlobSnapshots.mu.Unlock()
	entry := sharedBlobSnapshots.entries[key]
	if entry == nil {
		t.Fatal("verified blob snapshot was not cached")
	}
	return entry.relative
}
