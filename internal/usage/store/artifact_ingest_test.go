package store

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
)

type fakeArtifactPublisher struct {
	result  usage.Artifact
	err     error
	calls   int
	content []byte
}

func (publisher *fakeArtifactPublisher) Put(_ context.Context, source io.Reader) (usage.Artifact, error) {
	publisher.calls++
	publisher.content, _ = io.ReadAll(source)
	return publisher.result, publisher.err
}

func TestIngestPublishesRawArtifactBeforeFacts(t *testing.T) {
	store := openTestStore(t)
	artifact := rawArtifact([]byte("secret-raw"))
	publisher := &fakeArtifactPublisher{result: artifact}
	store.publisher = publisher

	if err := store.Ingest(context.Background(), rawArtifactBatch(artifact)); err != nil {
		t.Fatal(err)
	}
	if publisher.calls != 1 || string(publisher.content) != "secret-raw" {
		t.Fatalf("publisher calls/content = %d/%q", publisher.calls, publisher.content)
	}
	if got := rowCount(t, store, "artifacts"); got != 1 {
		t.Fatalf("artifact count = %d, want 1", got)
	}
	var payload string
	if err := store.db.QueryRow("SELECT payload_json FROM usage_event_journal").Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(payload, "secret-raw") {
		t.Fatal("event journal contains raw artifact content")
	}
}

func TestIngestCASFailureDoesNotAdvanceFactsOrCheckpoint(t *testing.T) {
	store := openTestStore(t)
	artifact := rawArtifact([]byte("raw"))
	store.publisher = &fakeArtifactPublisher{err: errors.New("disk full")}

	if err := store.Ingest(context.Background(), rawArtifactBatch(artifact)); err == nil {
		t.Fatal("ingest succeeded after CAS failure")
	}
	for _, table := range []string{"artifacts", "collector_cursors", "usage_event_journal"} {
		if got := rowCount(t, store, table); got != 0 {
			t.Fatalf("%s count = %d, want 0", table, got)
		}
	}
}

func TestIngestRejectsCASIdentityOrSizeMismatch(t *testing.T) {
	artifact := rawArtifact([]byte("raw"))
	tests := []struct {
		name   string
		result usage.Artifact
	}{
		{name: "identity", result: usage.Artifact{ID: "sha256:mismatch", SizeBytes: artifact.SizeBytes}},
		{name: "size", result: usage.Artifact{ID: artifact.ID, SizeBytes: artifact.SizeBytes + 1}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := openTestStore(t)
			store.publisher = &fakeArtifactPublisher{result: test.result}
			if err := store.Ingest(context.Background(), rawArtifactBatch(artifact)); err == nil {
				t.Fatal("ingest accepted mismatched CAS result")
			}
			if got := rowCount(t, store, "artifacts"); got != 0 {
				t.Fatalf("artifact count = %d, want 0", got)
			}
		})
	}
}

func TestIngestPublishesNonNilEmptyContentOnce(t *testing.T) {
	store := openTestStore(t)
	artifact := rawArtifact([]byte{})
	publisher := &fakeArtifactPublisher{result: artifact}
	store.publisher = publisher
	batch := rawArtifactBatch(artifact)
	batch.Artifacts = append(batch.Artifacts, artifact)

	if err := store.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if publisher.calls != 1 || publisher.content == nil {
		t.Fatalf("publisher calls/content = %d/%v", publisher.calls, publisher.content)
	}
}

func TestIngestClearsOnePendingMarkerPerArtifactID(t *testing.T) {
	store := openTestStore(t)
	artifact := rawArtifact([]byte("duplicate"))
	store.publisher = &fakeArtifactPublisher{result: artifact}
	batch := rawArtifactBatch(artifact)
	batch.Artifacts = append(batch.Artifacts, artifact)
	markPendingArtifact(artifact.ID)
	markPendingArtifact(artifact.ID)
	t.Cleanup(func() { clearPendingArtifacts([]usage.Artifact{artifact}) })

	if err := store.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if !isPendingArtifact(artifact.ID) {
		t.Fatal("ingest cleared another producer's pending marker")
	}
}

func TestIngestDoesNotClearAnotherMarkerBeforePublishing(t *testing.T) {
	artifact := rawArtifact([]byte("shared content"))
	tests := []struct {
		name  string
		batch usage.IngestBatch
		err   error
	}{
		{name: "invalid content", batch: rawArtifactBatch(artifact)},
		{name: "publisher failed", batch: rawArtifactBatch(artifact), err: errors.New("publish failed")},
	}
	tests[0].batch.Artifacts[0].SizeBytes++
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := openTestStore(t)
			store.publisher = &fakeArtifactPublisher{err: test.err}
			markPendingArtifact(artifact.ID)
			t.Cleanup(func() { clearPendingArtifacts([]usage.Artifact{artifact}) })
			if err := store.Ingest(context.Background(), test.batch); err == nil {
				t.Fatal("ingest unexpectedly succeeded")
			}
			if !isPendingArtifact(artifact.ID) {
				t.Fatal("ingest cleared another producer's pending marker")
			}
		})
	}
}

func TestIngestPublishesContentToDefaultCAS(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open(context.Background(), appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	// 生产路径的 Open 会在后台做 blob 对账垃圾回收;先等它结束,避免它删掉测试随后造出的 blob 或孤儿。
	store.AwaitStartupMaintenance()
	artifact := rawArtifact([]byte("durable raw evidence"))
	if err := store.Ingest(context.Background(), rawArtifactBatch(artifact)); err != nil {
		t.Fatal(err)
	}
	reader, err := NewBlobStore().Open(context.Background(), artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	content, readErr := io.ReadAll(reader)
	if err := errors.Join(readErr, reader.Close()); err != nil {
		t.Fatal(err)
	}
	if string(content) != "durable raw evidence" {
		t.Fatalf("CAS content = %q", content)
	}
}

func TestIngestDBFailureDoesNotLeaveCASOrphan(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := Open(context.Background(), appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	// 生产路径的 Open 会在后台做 blob 对账垃圾回收;先等它结束,避免它删掉测试随后造出的 blob 或孤儿。
	store.AwaitStartupMaintenance()
	artifact := rawArtifact([]byte("orphan after rollback"))
	batch := rawArtifactBatch(artifact)
	batch.Requests = []usage.LogicalRequest{{
		ID: "request", SessionID: "missing", SourceID: usage.SourceCodex,
		CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: time.Unix(10, 0).UTC(),
	}}
	if err := store.Ingest(context.Background(), batch); err == nil {
		t.Fatal("ingest succeeded with missing session")
	}
	if exists, err := blobExistsForTest(artifact.ID); err != nil || exists {
		t.Fatalf("rolled-back CAS exists=%v err=%v", exists, err)
	}
	report, err := NewBlobStore().Reconcile(context.Background(), store.db)
	if err != nil {
		t.Fatal(err)
	}
	if contains(report.OrphanBlobIDs, artifact.ID) || contains(report.GarbageCollectedIDs, artifact.ID) {
		t.Fatalf("rollback artifact remained for reconciliation: %#v", report)
	}
}

func rawArtifact(content []byte) usage.Artifact {
	return usage.Artifact{
		ID: usage.ComputeArtifactID(content), SourceID: usage.SourceCodex,
		SizeBytes: int64(len(content)), CapturedAt: time.Unix(10, 0).UTC(),
		CaptureLevel: usage.CaptureLevelTransportFull, Content: content,
	}
}

func rawArtifactBatch(artifact usage.Artifact) usage.IngestBatch {
	return usage.IngestBatch{
		Status: usage.CollectStatusComplete, Artifacts: []usage.Artifact{artifact},
		Checkpoint: &usage.CollectorCheckpoint{
			CollectorID: usage.SourceCodex, Scope: "raw", Cursor: "done", UpdatedAt: time.Unix(20, 0).UTC(),
		},
	}
}
