package store

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

func TestDeleteRequestDrainsSegmentedArtifactChunks(t *testing.T) {
	usagetest.WithRawEvidence(t)
	setUsageHome(t)
	ctx := context.Background()
	db := openTestStore(t)
	deleted := segmentedDeleteFixture(t, "deleted", 600<<10)
	retained := segmentedDeleteFixture(t, "retained", 601<<10)
	if deleted.manifest.Segments[0].ID != retained.manifest.Segments[0].ID {
		t.Fatal("fixture roots must share their first physical chunk")
	}
	batch := segmentedDeleteBatch(deleted, retained)
	if err := db.Ingest(ctx, batch); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"request:deleted-request"},
	}}, DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	sharedID := deleted.manifest.Segments[0].ID
	exclusiveID := deleted.manifest.Segments[1].ID
	assertBlobPresence(t, sharedID, true)
	assertBlobPresence(t, exclusiveID, false)
	for _, id := range []string{sharedID, exclusiveID} {
		assertNoArtifactTombstone(t, db, id)
	}
	if got := rowCount(t, db, "segment_gc_pending"); got != 1 {
		t.Fatalf("pending segment GC rows = %d, want shared chunk only", got)
	}
}

type segmentedDeleteArtifact struct {
	root     usage.Artifact
	manifest usage.ArtifactManifest
	label    string
}

func segmentedDeleteFixture(t *testing.T, label string, secondSize int) segmentedDeleteArtifact {
	t.Helper()
	content, lines := ownedJSONLLines(
		ownedLine{size: 600 << 10, ownerType: usage.LineSubjectRequest, ownerID: label + "-request"},
		ownedLine{size: secondSize, ownerType: usage.LineSubjectRequest, ownerID: label + "-request"},
	)
	root := segmentedRootArtifact(bytes.Clone(content))
	manifest, err := BuildLineArtifactManifest(LineArtifactInput{Root: root, StreamID: label + "-stream",
		Generation: 1, ObservationID: label + "-observation", Content: content, Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	return segmentedDeleteArtifact{root: root, manifest: manifest, label: label}
}

func segmentedDeleteBatch(deleted, retained segmentedDeleteArtifact) usage.IngestBatch {
	at := time.Unix(300, 0).UTC()
	return usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{deleted.root, retained.root},
		Sessions: []usage.Session{
			segmentedDeleteSession(deleted.label, at), segmentedDeleteSession(retained.label, at)},
		Requests: []usage.LogicalRequest{
			segmentedDeleteRequest(deleted.label, at), segmentedDeleteRequest(retained.label, at)},
		Observations: []usage.Observation{
			segmentedDeleteObservation(deleted, at), segmentedDeleteObservation(retained, at)},
		ArtifactManifests: []usage.ArtifactManifest{deleted.manifest, retained.manifest}}
}

func segmentedDeleteSession(label string, at time.Time) usage.Session {
	return usage.Session{ID: label + "-session", SourceID: usage.SourceCodex, NativeID: label,
		CaptureLevel: usage.CaptureLevelSessionOnly, StartedAt: at, EndedAt: at}
}

func segmentedDeleteRequest(label string, at time.Time) usage.LogicalRequest {
	return usage.LogicalRequest{ID: label + "-request", SessionID: label + "-session", StartedAt: at,
		CaptureLevel: usage.CaptureLevelRequestReported}
}

func segmentedDeleteObservation(item segmentedDeleteArtifact, at time.Time) usage.Observation {
	return usage.Observation{ID: item.manifest.ObservationID, SourceID: item.root.SourceID,
		SubjectType: usage.LineSubjectRequest, SubjectID: item.label + "-request", Kind: "raw", ObservedAt: at,
		CaptureLevel: item.root.CaptureLevel, ArtifactID: item.root.ID}
}

func assertBlobPresence(t *testing.T, id string, want bool) {
	t.Helper()
	path, err := appdata.UsageBlobPath(id)
	if err != nil {
		t.Fatal(err)
	}
	_, err = os.Stat(path)
	if (err == nil) != want || (err != nil && !os.IsNotExist(err)) {
		t.Fatalf("usage blob %s exists=%t, want %t: %v", id, err == nil, want, err)
	}
}

func assertNoArtifactTombstone(t *testing.T, db *Store, id string) {
	t.Helper()
	var count int
	if err := db.db.QueryRow(`SELECT COUNT(*) FROM tombstones
		WHERE entity_type='artifact' AND canonical_id=?`, id).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("chunk artifact tombstones = %d, want 0 for %s", count, id)
	}
}
