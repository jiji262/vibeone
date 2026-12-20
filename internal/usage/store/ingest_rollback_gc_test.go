package store

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

func TestIngestCollectsPublishedRawAfterTransactionFailureAcrossReopen(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	db := openTestStore(t)
	artifact := rawArtifact([]byte("rollback secret raw"))
	batch := failedPublishedArtifactBatch(artifact)
	if err := db.Ingest(context.Background(), batch); err == nil {
		t.Fatal("ingest unexpectedly committed invalid request")
	}
	path := db.path
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if reader, err := NewBlobStore().Open(context.Background(), artifact.ID); err == nil {
		_ = reader.Close()
		t.Fatal("rolled-back published raw survived store reopen")
	}
	assertUsageTablesEmpty(t, reopened, "logical_requests", "artifacts", "artifact_refs")
}

func TestIngestKeepsFailedPublishedBlobReferencedByLiveFact(t *testing.T) {
	usagetest.WithRawEvidence(t)
	t.Setenv("HOME", t.TempDir())
	db := openTestStore(t)
	artifact := rawArtifact([]byte("shared rollback raw"))
	at := time.Unix(100, 0).UTC()
	live := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Events: []usage.Event{{ID: "live-event", Type: "raw", At: at,
			CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID}},
		Artifacts: []usage.Artifact{artifact}}
	if err := db.Ingest(context.Background(), live); err != nil {
		t.Fatal(err)
	}
	if err := db.Ingest(context.Background(), failedPublishedArtifactBatch(artifact)); err == nil {
		t.Fatal("ingest unexpectedly committed invalid request")
	}
	reader, err := NewBlobStore().Open(context.Background(), artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	content, readErr := io.ReadAll(reader)
	if err := reader.Close(); readErr != nil || err != nil || string(content) != "shared rollback raw" {
		t.Fatalf("shared raw=%q readErr=%v closeErr=%v", content, readErr, err)
	}
}

func TestIngestKeepsFailedPublishedBlobWithPeerPendingLease(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	db := openTestStore(t)
	blobs := NewBlobStore()
	peer := putGCArtifact(t, blobs, "peer rollback raw")
	artifact := rawArtifact([]byte("peer rollback raw"))
	if err := db.Ingest(context.Background(), failedPublishedArtifactBatch(artifact)); err == nil {
		t.Fatal("ingest unexpectedly committed invalid request")
	}
	if exists, err := blobExistsForTest(artifact.ID); err != nil || !exists {
		t.Fatalf("peer-pending rollback blob exists=%v err=%v", exists, err)
	}
	if !isPendingArtifact(peer.ID) {
		t.Fatal("failed ingest consumed peer pending lease")
	}
	clearPendingArtifactLeases([]usage.Artifact{peer})
}

func TestIngestCleansPublishedRawAfterPrimaryContextCancellation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	db := openTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	blobs := NewBlobStore().(*localBlobStore)
	db.publisher = &cancelingLockedPublisher{blobs: blobs, cancel: cancel}
	artifact := rawArtifact([]byte("canceled transaction secret"))

	err := db.Ingest(ctx, rawArtifactBatch(artifact))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ingest error = %v, want context cancellation", err)
	}
	if exists, statErr := blobExistsForTest(artifact.ID); statErr != nil || exists {
		t.Fatalf("canceled ingest CAS exists=%v err=%v", exists, statErr)
	}
	if isPendingArtifact(artifact.ID) {
		t.Fatal("canceled ingest leaked pending artifact")
	}
}

func TestIngestJoinsPrimaryAndRollbackCleanupErrors(t *testing.T) {
	usagetest.WithRawEvidence(t)
	t.Setenv("HOME", t.TempDir())
	db := openTestStore(t)
	artifact := rawArtifact([]byte("joined rollback error secret"))
	cleanupFailure := errors.New("rollback cache invalidation failed")
	originalInvalidate := invalidateFilteredBlobSnapshot
	invalidateFilteredBlobSnapshot = func(string) error { return cleanupFailure }
	t.Cleanup(func() { invalidateFilteredBlobSnapshot = originalInvalidate })

	err := db.Ingest(context.Background(), failedPublishedArtifactBatch(artifact))
	invalidateFilteredBlobSnapshot = originalInvalidate
	if !errors.Is(err, cleanupFailure) {
		t.Fatalf("ingest error = %v, want cleanup error", err)
	}
	if !strings.Contains(err.Error(), "usage session missing-session does not exist") {
		t.Fatalf("ingest error lost primary transaction failure: %v", err)
	}
	if exists, statErr := blobExistsForTest(artifact.ID); statErr != nil || exists {
		t.Fatalf("joined-error rollback CAS exists=%v err=%v", exists, statErr)
	}
	assertUsageTablesEmpty(t, db, "logical_requests", "artifacts", "artifact_refs")
}

type cancelingLockedPublisher struct {
	blobs  *localBlobStore
	cancel context.CancelFunc
}

func (publisher *cancelingLockedPublisher) Put(ctx context.Context, source io.Reader) (usage.Artifact, error) {
	return publisher.blobs.Put(ctx, source)
}

func (publisher *cancelingLockedPublisher) putWhileMutationLocked(
	ctx context.Context,
	source io.Reader,
) (usage.Artifact, error) {
	artifact, err := publisher.blobs.putWhileMutationLocked(ctx, source)
	publisher.cancel()
	return artifact, err
}

func failedPublishedArtifactBatch(artifact usage.Artifact) usage.IngestBatch {
	at := time.Unix(100, 0).UTC()
	return usage.IngestBatch{Status: usage.CollectStatusComplete,
		Requests: []usage.LogicalRequest{{ID: "invalid-request", SessionID: "missing-session",
			SourceID: usage.SourceRelay, CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at}},
		Artifacts: []usage.Artifact{artifact}}
}
