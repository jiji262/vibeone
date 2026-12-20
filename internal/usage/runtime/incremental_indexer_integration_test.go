package runtime

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/store"
	"cursor/internal/usage/usagetest"
)

func TestIndexedIngestSearchesSegmentOwnersAndLegacyRealtimeImmediately(t *testing.T) {
	usagetest.WithRawEvidence(t)
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	indexer, err := NewIncrementalIndexer(db, db)
	if err != nil {
		t.Fatal(err)
	}
	ingest, err := NewIndexedIngest(db, indexer)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 8, 11, 1, 0, 0, 0, time.UTC)
	batch := segmentedSearchBatch(t, at)
	if err := ingest.Ingest(ctx, batch); err != nil {
		t.Fatal(err)
	}
	if err := ingest.DrainSearchIndex(ctx); err != nil {
		t.Fatal(err)
	}
	filter := incrementalSearchFilter(at)
	assertSearchOwner(t, db, filter, "alpha-owner-sentinel", "request-a")
	assertSearchOwner(t, db, filter, "beta-owner-sentinel", "request-b")
	replacement := replacementSearchBatch(t, at.Add(2*time.Minute), batch.ArtifactManifests[0])
	if err := ingest.Ingest(ctx, replacement); err != nil {
		t.Fatal(err)
	}
	if err := ingest.DrainSearchIndex(ctx); err != nil {
		t.Fatal(err)
	}
	assertSearchMissing(t, db, filter, "alpha-owner-sentinel")
	assertSearchOwner(t, db, filter, "alpha-rechunked-sentinel", "request-a")

	realtime := []byte(`{"response":"realtime-singleton-sentinel"}`)
	artifact := searchArtifact(realtime, at.Add(time.Minute))
	event := usage.Event{ID: "realtime-event", SessionID: "session", RequestID: "request-b",
		Type: "response", At: at.Add(time.Minute), CaptureLevel: usage.CaptureLevelTransportFull,
		ArtifactID: artifact.ID}
	if err := ingest.Ingest(ctx, usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{artifact}, Events: []usage.Event{event}}); err != nil {
		t.Fatal(err)
	}
	if err := ingest.DrainSearchIndex(ctx); err != nil {
		t.Fatal(err)
	}
	assertSearchOwner(t, db, filter, "realtime-singleton-sentinel", "request-b")
}

func TestDeleteSegmentOwnerClearsOnlyItsIncrementalTerms(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	indexer, _ := NewIncrementalIndexer(db, db)
	ingest, _ := NewIndexedIngest(db, indexer)
	at := time.Date(2026, 8, 11, 1, 0, 0, 0, time.UTC)
	if err := ingest.Ingest(ctx, segmentedSearchBatch(t, at)); err != nil {
		t.Fatal(err)
	}
	if err := ingest.DrainSearchIndex(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"request-a"}, Filter: incrementalSearchFilter(at),
	}}, store.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	assertSearchMissing(t, db, incrementalSearchFilter(at), "alpha-owner-sentinel")
	assertSearchOwner(t, db, incrementalSearchFilter(at), "beta-owner-sentinel", "request-b")
}

func segmentedSearchBatch(t *testing.T, at time.Time) usage.IngestBatch {
	t.Helper()
	first := []byte(`{"prompt":"alpha-owner-sentinel"}` + "\n")
	second := []byte(`{"prompt":"beta-owner-sentinel"}` + "\n")
	content := append(append([]byte{}, first...), second...)
	root := searchArtifact(nil, at)
	root.ID, root.SizeBytes = usage.ComputeArtifactID(content), int64(len(content))
	lines := []usage.ArtifactLineOwnership{
		{ByteLength: int64(len(first)), SubjectType: usage.LineSubjectRequest,
			SubjectID: "request-a", Confidence: usage.OwnershipExact},
		{ByteStart: int64(len(first)), ByteLength: int64(len(second)), LineIndex: 1,
			SubjectType: usage.LineSubjectRequest, SubjectID: "request-b", Confidence: usage.OwnershipExact},
	}
	manifest, err := store.BuildLineArtifactManifest(store.LineArtifactInput{Root: root, StreamID: "search-stream",
		Generation: 1, ObservationID: "search-observation", Content: content, Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	device := usage.DeviceIdentity{ID: "device"}
	terminal := usage.TerminalIdentity{ID: "terminal"}
	session := usage.Session{ID: "session", SourceID: usage.SourceCodex, NativeID: "session", Project: "vibeone",
		Device: device, Terminal: terminal, CaptureLevel: usage.CaptureLevelRequestReported,
		StartedAt: at, EndedAt: at.Add(time.Hour)}
	requests := []usage.LogicalRequest{
		searchRequest("request-a", at, device, terminal), searchRequest("request-b", at.Add(time.Minute), device, terminal),
	}
	observation := usage.Observation{ID: manifest.ObservationID, SourceID: usage.SourceCodex,
		SubjectType: usage.LineSubjectSession, SubjectID: session.ID, Kind: "raw", ObservedAt: at,
		CaptureLevel: root.CaptureLevel, ArtifactID: root.ID}
	return usage.IngestBatch{Status: usage.CollectStatusComplete, Sessions: []usage.Session{session}, Requests: requests,
		Artifacts: []usage.Artifact{root}, ArtifactManifests: []usage.ArtifactManifest{manifest},
		Observations: []usage.Observation{observation}}
}

func replacementSearchBatch(t *testing.T, at time.Time, previous usage.ArtifactManifest) usage.IngestBatch {
	t.Helper()
	first := []byte(`{"prompt":"alpha-rechunked-sentinel"}` + "\n")
	second := []byte(`{"prompt":"beta-owner-sentinel"}` + "\n")
	content := append(append([]byte{}, first...), second...)
	root := searchArtifact(nil, at)
	root.ID, root.SizeBytes = usage.ComputeArtifactID(content), int64(len(content))
	lines := []usage.ArtifactLineOwnership{
		{ByteLength: int64(len(first)), SubjectType: usage.LineSubjectRequest,
			SubjectID: "request-a", Confidence: usage.OwnershipExact},
		{ByteStart: int64(len(first)), ByteLength: int64(len(second)), LineIndex: 1,
			SubjectType: usage.LineSubjectRequest, SubjectID: "request-b", Confidence: usage.OwnershipExact},
	}
	manifest, err := store.BuildLineArtifactManifest(store.LineArtifactInput{Root: root, StreamID: previous.StreamID,
		Generation: previous.Generation + 1, ObservationID: previous.ObservationID, Content: content, Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	manifest.PreviousRootID = previous.RootID
	observation := usage.Observation{ID: manifest.ObservationID, SourceID: usage.SourceCodex,
		SubjectType: usage.LineSubjectSession, SubjectID: "session", Kind: "raw", ObservedAt: at,
		CaptureLevel: root.CaptureLevel, ArtifactID: root.ID}
	return usage.IngestBatch{Status: usage.CollectStatusComplete, Artifacts: []usage.Artifact{root},
		ArtifactManifests: []usage.ArtifactManifest{manifest}, Observations: []usage.Observation{observation}}
}

func searchRequest(id string, at time.Time, device usage.DeviceIdentity, terminal usage.TerminalIdentity) usage.LogicalRequest {
	return usage.LogicalRequest{ID: id, SessionID: "session", SourceID: usage.SourceCodex, NativeID: id,
		Model: "gpt-5", Device: device, Terminal: terminal, CaptureLevel: usage.CaptureLevelRequestReported,
		StartedAt: at, EndedAt: at.Add(time.Second)}
}

func searchArtifact(content []byte, at time.Time) usage.Artifact {
	return usage.Artifact{ID: usage.ComputeArtifactID(content), SourceID: usage.SourceCodex,
		MediaType: "application/x-ndjson", SizeBytes: int64(len(content)), Content: content,
		CapturedAt: at, CaptureLevel: usage.CaptureLevelRequestReported}
}

func incrementalSearchFilter(at time.Time) usage.DashboardFilter {
	return usage.DashboardFilter{FromUTC: at.Add(-time.Hour), ToUTC: at.Add(2 * time.Hour), Timezone: "UTC"}
}

func assertSearchOwner(t *testing.T, db *store.Store, filter usage.DashboardFilter, text, owner string) {
	t.Helper()
	result, err := db.Search(context.Background(), usage.SearchQuery{Filter: filter, Text: text, Limit: 20})
	if err != nil || len(result.Items) == 0 {
		t.Fatalf("search %q = %#v err=%v", text, result, err)
	}
	for _, item := range result.Items {
		if item.EntityType != "request" || item.EntityID != owner {
			t.Fatalf("search %q leaked owner: %#v", text, result.Items)
		}
	}
}

func assertSearchMissing(t *testing.T, db *store.Store, filter usage.DashboardFilter, text string) {
	t.Helper()
	result, err := db.Search(context.Background(), usage.SearchQuery{Filter: filter, Text: text, Limit: 20})
	if err != nil || len(result.Items) != 0 {
		t.Fatalf("search %q after delete = %#v err=%v", text, result, err)
	}
}
