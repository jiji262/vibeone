package store

import (
	"context"
	"errors"
	"os"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage"
)

func TestLineArtifactHundredAppendsKeepsOnlyFinalCAS(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	content, lines := ownedJSONLLines(ownedLine{size: 12 << 10, ownerType: usage.LineSubjectRequest, ownerID: "request"})
	root := segmentedRootArtifact(content)
	manifest, err := BuildLineArtifactManifest(LineArtifactInput{Root: root, StreamID: "append-stream",
		Generation: 1, ObservationID: "append-observation", Content: content, Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ingest(context.Background(), segmentedBatch(root, manifest)); err != nil {
		t.Fatal(err)
	}
	previous := root.ID
	for index := 1; index <= 100; index++ {
		delta, deltaLines := ownedJSONLLines(ownedLine{size: 12 << 10,
			ownerType: usage.LineSubjectRequest, ownerID: "request"})
		deltaLines[0].ByteStart, deltaLines[0].LineIndex = int64(len(content)), int64(index)
		content = append(content, delta...)
		root = segmentedRootArtifact(content)
		manifest, err = db.PlanLineArtifactAppend(context.Background(), LineArtifactAppendInput{
			PreviousRootID: previous, Root: root, StreamID: "append-stream", Generation: 1,
			ObservationID: "append-observation", Delta: delta, Lines: deltaLines})
		if err != nil {
			t.Fatalf("append %d: %v", index, err)
		}
		if err := db.Ingest(context.Background(), segmentedBatch(root, manifest)); err != nil {
			t.Fatalf("ingest append %d: %v", index, err)
		}
		previous = root.ID
	}
	assertArtifactBytes(t, db, root.ID, content)
	blobs, err := scanBlobCAS(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	segments, err := db.ArtifactSegments(context.Background(), root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(blobs) != len(uniqueSegmentIDs(segments)) {
		t.Fatalf("CAS blobs = %d, live chunks = %d", len(blobs), len(uniqueSegmentIDs(segments)))
	}
	if got := rowCount(t, db, "artifact_manifests"); got != 1 {
		t.Fatalf("retained manifests = %d, want 1", got)
	}
}

func TestAppendPlannerDoesNotReadSealedPrefix(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	content, lines := ownedJSONLLines(
		ownedLine{size: 600 << 10, ownerType: usage.LineSubjectRequest, ownerID: "request"},
		ownedLine{size: 600 << 10, ownerType: usage.LineSubjectRequest, ownerID: "request"},
		ownedLine{size: 100 << 10, ownerType: usage.LineSubjectRequest, ownerID: "request"},
	)
	root := segmentedRootArtifact(content)
	manifest, err := BuildLineArtifactManifest(LineArtifactInput{Root: root, StreamID: "bounded-stream",
		Generation: 1, ObservationID: "bounded-observation", Content: content, Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ingest(context.Background(), segmentedBatch(root, manifest)); err != nil {
		t.Fatal(err)
	}
	sealedPath, err := appdata.UsageBlobPath(manifest.Segments[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(sealedPath); err != nil {
		t.Fatal(err)
	}
	delta, deltaLines := ownedJSONLLines(ownedLine{size: 10 << 10, ownerType: usage.LineSubjectRequest, ownerID: "request"})
	deltaLines[0].ByteStart, deltaLines[0].LineIndex = int64(len(content)), 3
	content = append(content, delta...)
	root = segmentedRootArtifact(content)
	if _, err := db.PlanLineArtifactAppend(context.Background(), LineArtifactAppendInput{
		PreviousRootID: manifest.RootID, Root: root, StreamID: manifest.StreamID, Generation: 1,
		ObservationID: manifest.ObservationID, Delta: delta, Lines: deltaLines}); err != nil {
		t.Fatalf("planner read a sealed prefix: %v", err)
	}
}

func TestAppendCrossesChunkTargetWithoutSplittingLines(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	content, lines := ownedJSONLLines(ownedLine{size: int(usage.ArtifactSegmentTargetBytes - 100),
		ownerType: usage.LineSubjectRequest, ownerID: "request"})
	root := segmentedRootArtifact(content)
	manifest, err := BuildLineArtifactManifest(LineArtifactInput{Root: root, StreamID: "cross-stream",
		Generation: 1, ObservationID: "cross-observation", Content: content, Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ingest(context.Background(), segmentedBatch(root, manifest)); err != nil {
		t.Fatal(err)
	}
	delta, deltaLines := ownedJSONLLines(ownedLine{size: 200, ownerType: usage.LineSubjectRequest, ownerID: "request"})
	deltaLines[0].ByteStart, deltaLines[0].LineIndex = int64(len(content)), 1
	content = append(content, delta...)
	next := segmentedRootArtifact(content)
	manifest, err = db.PlanLineArtifactAppend(context.Background(), LineArtifactAppendInput{
		PreviousRootID: root.ID, Root: next, StreamID: "cross-stream", Generation: 1,
		ObservationID: "cross-observation", Delta: delta, Lines: deltaLines})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ingest(context.Background(), segmentedBatch(next, manifest)); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Segments) != 2 {
		t.Fatalf("segments = %d, want two complete-line chunks", len(manifest.Segments))
	}
	assertArtifactBytes(t, db, next.ID, content)
}

func TestAppendFromLegacySingletonRequiresFullRebuild(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	legacy := rawArtifact([]byte("legacy\n"))
	if err := db.Ingest(context.Background(), rawArtifactBatch(legacy)); err != nil {
		t.Fatal(err)
	}
	input := LineArtifactAppendInput{PreviousRootID: legacy.ID, Root: segmentedRootArtifact([]byte("legacy\nnext\n")),
		StreamID: "legacy", Generation: 1, ObservationID: "legacy-observation", Delta: []byte("next\n")}
	if _, err := db.PlanLineArtifactAppend(context.Background(), input); !errors.Is(err, ErrArtifactAppendRequiresRebuild) {
		t.Fatalf("legacy append error = %v", err)
	}
	content, lines := ownedJSONLLines(ownedLine{size: 7, ownerType: usage.LineSubjectSession, ownerID: "session"},
		ownedLine{size: 5, ownerType: usage.LineSubjectSession, ownerID: "session"})
	if _, err := BuildLineArtifactManifest(LineArtifactInput{Root: segmentedRootArtifact(content), StreamID: "legacy",
		Generation: 2, ObservationID: "legacy-observation", Content: content, Lines: lines}); err != nil {
		t.Fatalf("full rebuild fallback: %v", err)
	}
}

func uniqueSegmentIDs(items []usage.ArtifactSegment) map[string]struct{} {
	ids := make(map[string]struct{}, len(items))
	for _, item := range items {
		ids[item.ID] = struct{}{}
	}
	return ids
}
