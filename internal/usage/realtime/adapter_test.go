package realtime

import (
	"bytes"
	"context"
	"errors"
	"math"
	"net/http"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"

	"cursor/internal/usage/usagetest"
)

func TestAdapterRejectsSequenceBeyondSQLiteRange(t *testing.T) {
	envelope := testEnvelope("producer-a", uint64(math.MaxInt64)+1)
	if _, err := MapEnvelope(envelope); err == nil {
		t.Fatal("adapter accepted sequence beyond SQLite int64 range")
	}
}

type recordingIngestClient struct {
	mu      sync.Mutex
	batches []usage.IngestBatch
	fail    error
}

type recordingEvidenceStore struct {
	evidence []Evidence
	artifact usage.Artifact
	fail     error
}

func (store *recordingEvidenceStore) PutEvidence(_ context.Context, evidence Evidence) (usage.Artifact, error) {
	if store.fail != nil {
		return usage.Artifact{}, store.fail
	}
	store.evidence = append(store.evidence, evidence)
	return store.artifact, nil
}

func (client *recordingIngestClient) Ingest(_ context.Context, batch usage.IngestBatch) error {
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.fail != nil {
		err := client.fail
		client.fail = nil
		return err
	}
	client.batches = append(client.batches, batch)
	return nil
}

func TestEnvelopeDedupeUsesProducerSequenceAndEnvelopeID(t *testing.T) {
	client := &recordingIngestClient{}
	adapter := NewAdapter(client)
	envelope := testEnvelope("producer-a", 12)
	for range 2 {
		if err := adapter.Ingest(context.Background(), envelope); err != nil {
			t.Fatal(err)
		}
	}
	if len(client.batches) != 1 {
		t.Fatalf("exact retry ingested %d times, want once", len(client.batches))
	}
	changedSequence := envelope
	changedSequence.Sequence++
	changedID := envelope
	changedID.EnvelopeID += "-other"
	for _, distinct := range []CaptureEnvelope{changedSequence, changedID} {
		if err := adapter.Ingest(context.Background(), distinct); err != nil {
			t.Fatal(err)
		}
	}
	if len(client.batches) != 3 {
		t.Fatalf("composite identities ingested %d batches, want 3", len(client.batches))
	}
}

func TestAdapterRecentIdentityCacheIsBounded(t *testing.T) {
	client := &recordingIngestClient{}
	adapter := NewAdapter(client)
	for sequence := uint64(1); sequence <= 1100; sequence++ {
		if err := adapter.Ingest(context.Background(), testEnvelope("producer-a", sequence)); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(adapter.seen); got > 1024 {
		t.Fatalf("adapter retained %d committed identities, want at most 1024", got)
	}
}

func TestAdapterRetriesAfterClientFailureAndMapsEvidenceSafely(t *testing.T) {
	usagetest.WithRawEvidence(t)
	client := &recordingIngestClient{fail: errors.New("temporary")}
	evidence := &recordingEvidenceStore{artifact: usage.Artifact{ID: usage.ComputeArtifactID([]byte("raw")), SizeBytes: 3}}
	adapter := NewAdapter(client, evidence)
	envelope := testEnvelope("producer-a", 12)
	envelope.SessionID = "session-1"
	envelope.RequestID = "request-1"
	envelope.AttemptID = "attempt-1"
	envelope.Payload = []byte("raw")
	envelope.ContentType = "application/json"
	if err := adapter.Ingest(context.Background(), envelope); err == nil {
		t.Fatal("client failure was hidden")
	}
	if err := adapter.Ingest(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if len(client.batches) != 1 {
		t.Fatalf("successful retry batches = %d, want 1", len(client.batches))
	}
	batch := client.batches[0]
	if batch.Status != usage.CollectStatusComplete || len(batch.Events) != 1 || len(batch.Observations) != 1 || len(batch.Artifacts) != 1 {
		t.Fatalf("mapped batch = %#v", batch)
	}
	observation := batch.Observations[0]
	if observation.SubjectType != "attempt" || observation.SubjectID != envelope.AttemptID {
		t.Fatalf("observation correlation = %#v, want explicit attempt", observation)
	}
	if batch.Events[0].ArtifactID != batch.Artifacts[0].ID {
		t.Fatal("event and observation must reference the same raw artifact")
	}
}

func TestAdapterStoresByteExactEvidenceBeforeIngest(t *testing.T) {
	usagetest.WithRawEvidence(t)
	client := &recordingIngestClient{}
	artifactID := usage.ComputeArtifactID([]byte("stored evidence"))
	evidence := &recordingEvidenceStore{artifact: usage.Artifact{ID: artifactID, SourceID: "cas-default", SizeBytes: 321}}
	adapter := NewAdapter(client, evidence)
	envelope := testEnvelope("producer-a", 1)
	envelope.Payload = []byte{0, 1, 2, 255}
	envelope.Headers = http.Header{"x-z": {"last"}, "X-A": {"first", "second"}}
	if err := adapter.Ingest(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if len(evidence.evidence) != 1 || !bytes.Equal(evidence.evidence[0].Body, envelope.Payload) {
		t.Fatalf("stored body = %#v", evidence.evidence)
	}
	if len(evidence.evidence) != 1 {
		t.Fatalf("production evidence writes = %d, want exactly one", len(evidence.evidence))
	}
	wantHeaders := CanonicalHeaderBytes(envelope.Headers)
	if !bytes.Equal(evidence.evidence[0].CanonicalHeaders, wantHeaders) {
		t.Fatalf("canonical headers = %q, want %q", evidence.evidence[0].CanonicalHeaders, wantHeaders)
	}
	batch := client.batches[0]
	if len(batch.Artifacts) != 1 || batch.Artifacts[0].ID != artifactID || batch.Events[0].ArtifactID != artifactID {
		t.Fatalf("artifact was not backfilled: %#v", batch)
	}
	if batch.Artifacts[0].SizeBytes != 321 {
		t.Fatalf("CAS artifact size was overwritten: %#v", batch.Artifacts[0])
	}
	if batch.Artifacts[0].SourceID != envelope.Source {
		t.Fatalf("CAS artifact source was not mapped from envelope: %#v", batch.Artifacts[0])
	}
	if batch.Artifacts[0].MediaType != usage.EvidenceMediaType {
		t.Fatalf("CAS artifact media type = %q, want %q", batch.Artifacts[0].MediaType, usage.EvidenceMediaType)
	}
}

func TestAdapterStoresKnownEmptyPayloadAsEvidence(t *testing.T) {
	usagetest.WithRawEvidence(t)
	client := &recordingIngestClient{}
	evidence := &recordingEvidenceStore{artifact: usage.Artifact{ID: usage.ComputeArtifactID(nil)}}
	adapter := NewAdapter(client, evidence)
	envelope := testEnvelope("producer-a", 1)
	envelope.Payload = make([]byte, 0)
	if err := adapter.Ingest(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if len(evidence.evidence) != 1 || evidence.evidence[0].Body == nil {
		t.Fatalf("known empty payload evidence = %#v", evidence.evidence)
	}
}

func TestAdapterEvidenceFailureNeverCallsIngest(t *testing.T) {
	usagetest.WithRawEvidence(t)
	client := &recordingIngestClient{}
	evidence := &recordingEvidenceStore{fail: errors.New("CAS unavailable")}
	adapter := NewAdapter(client, evidence)
	envelope := testEnvelope("producer-a", 1)
	envelope.Payload = []byte("raw")
	if err := adapter.Ingest(context.Background(), envelope); err == nil {
		t.Fatal("evidence failure was hidden")
	}
	if len(client.batches) != 0 {
		t.Fatalf("ingest called before evidence durability: %#v", client.batches)
	}
}

func TestAdapterMapsSemanticRecordsToDistinctFactsSharingArtifact(t *testing.T) {
	usagetest.WithRawEvidence(t)
	client := &recordingIngestClient{}
	artifactID := usage.ComputeArtifactID([]byte("one raw payload"))
	evidence := &recordingEvidenceStore{artifact: usage.Artifact{ID: artifactID, SizeBytes: 15}}
	adapter := NewAdapter(client, evidence)
	envelope := testEnvelope("producer-a", 1)
	envelope.Payload = []byte("one raw payload")
	envelope.Records = []SemanticRecord{
		{Kind: "span", RequestID: "request-1", OccurredAt: envelope.OccurredAt},
		{Kind: "span", RequestID: "request-2", OccurredAt: envelope.OccurredAt.Add(time.Second)},
	}
	if err := adapter.Ingest(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	batch := client.batches[0]
	if len(batch.Events) != 2 || len(batch.Observations) != 2 || len(batch.Artifacts) != 1 {
		t.Fatalf("multi-record batch = %#v", batch)
	}
	if batch.Events[0].ID == batch.Events[1].ID || batch.Events[0].ArtifactID != artifactID || batch.Events[1].ArtifactID != artifactID {
		t.Fatalf("multi-record identity/artifact = %#v", batch.Events)
	}
	if batch.Events[0].RequestID != "request-1" || batch.Events[1].RequestID != "request-2" {
		t.Fatalf("multi-record correlation = %#v", batch.Events)
	}
}

func TestReplayKeepsEnvelopePendingUntilEvidenceAndIngestCommit(t *testing.T) {
	usagetest.WithRawEvidence(t)
	spool, err := openCaptureSpool(t.TempDir(), SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	envelope := testEnvelope("producer-a", 1)
	envelope.Payload = []byte("raw")
	if err := spool.SubmitDurable(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	client := &recordingIngestClient{}
	evidence := &recordingEvidenceStore{fail: errors.New("CAS unavailable")}
	adapter := NewAdapter(client, evidence)
	if err := spool.Replay(context.Background(), func(ctx context.Context, got CaptureEnvelope) error {
		if err := adapter.Ingest(ctx, got); err != nil {
			return err
		}
		return spool.AckEnvelope(got)
	}); err == nil {
		t.Fatal("evidence failure was hidden")
	}
	if got := replayCaptureCount(t, spool); got != 1 {
		t.Fatalf("failed evidence envelope pending count = %d, want 1", got)
	}
	evidence.fail = nil
	evidence.artifact = usage.Artifact{ID: usage.ComputeArtifactID([]byte("raw")), SizeBytes: 3}
	if err := spool.Replay(context.Background(), func(ctx context.Context, got CaptureEnvelope) error {
		if err := adapter.Ingest(ctx, got); err != nil {
			return err
		}
		return spool.AckEnvelope(got)
	}); err != nil {
		t.Fatal(err)
	}
	if got := replayCaptureCount(t, spool); got != 0 {
		t.Fatalf("committed evidence envelope pending count = %d, want 0", got)
	}
}
