package store

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestSegmentedArtifactExactAndCrossChunkRange(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	content, lines := ownedJSONLLines(
		ownedLine{size: 600 << 10, ownerType: usage.LineSubjectRequest, ownerID: "request-a"},
		ownedLine{size: 600 << 10, ownerType: usage.LineSubjectRequest, ownerID: "request-a"},
		ownedLine{size: 700 << 10, ownerType: usage.LineSubjectRequest, ownerID: "request-b"},
		ownedLine{size: 400 << 10, ownerType: usage.LineSubjectSession, ownerID: "session"},
	)
	root := segmentedRootArtifact(content)
	manifest, err := BuildLineArtifactManifest(LineArtifactInput{Root: root, StreamID: "stream",
		Generation: 1, ObservationID: "raw-observation", Content: content, Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Segments) != 4 {
		t.Fatalf("segments = %d, want four owner-aligned chunks", len(manifest.Segments))
	}
	if err := db.Ingest(context.Background(), segmentedBatch(root, manifest)); err != nil {
		t.Fatal(err)
	}

	assertArtifactBytes(t, db, root.ID, content)
	offset := manifest.Segments[0].ByteLength - 31
	reader, err := db.OpenArtifactRange(context.Background(), root.ID, offset, 96)
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(reader)
	if err := errors.Join(readErr, reader.Close()); err != nil {
		t.Fatal(err)
	}
	if want := content[offset : offset+96]; !bytes.Equal(got, want) {
		t.Fatalf("range mismatch: got %d bytes", len(got))
	}
	owners, err := db.SegmentOwners(context.Background(), root.ID, manifest.Segments[0].ID)
	if err != nil || len(owners) != 1 || owners[0].SubjectID != "request-a" {
		t.Fatalf("segment owners = %#v, err=%v", owners, err)
	}
}

func TestSegmentedArtifactKeepsOversizedLineAsOneChunk(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	content, lines := ownedJSONLLines(ownedLine{size: 8 << 20, ownerType: usage.LineSubjectRequest, ownerID: "large"})
	root := segmentedRootArtifact(content)
	manifest, err := BuildLineArtifactManifest(LineArtifactInput{Root: root, StreamID: "large-stream",
		Generation: 1, ObservationID: "large-observation", Content: content, Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Segments) != 1 || manifest.Segments[0].ByteLength != int64(len(content)) {
		t.Fatalf("oversized line segments = %#v", manifest.Segments)
	}
	if err := db.Ingest(context.Background(), segmentedBatch(root, manifest)); err != nil {
		t.Fatal(err)
	}
	assertArtifactBytes(t, db, root.ID, content)
}

func TestOpenArtifactFallsBackToLegacySingleton(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	artifact := rawArtifact([]byte("legacy singleton\n"))
	if err := db.Ingest(context.Background(), rawArtifactBatch(artifact)); err != nil {
		t.Fatal(err)
	}
	assertArtifactBytes(t, db, artifact.ID, artifact.Content)
	segments, err := db.ArtifactSegments(context.Background(), artifact.ID)
	if err != nil || len(segments) != 1 || segments[0].ID != artifact.ID {
		t.Fatalf("legacy virtual segments = %#v, err=%v", segments, err)
	}
}

type ownedLine struct {
	size               int
	ownerType, ownerID string
}

func ownedJSONLLines(items ...ownedLine) ([]byte, []usage.ArtifactLineOwnership) {
	var content []byte
	lines := make([]usage.ArtifactLineOwnership, 0, len(items))
	for index, item := range items {
		start := int64(len(content))
		line := append(bytes.Repeat([]byte{'a' + byte(index%20)}, item.size-1), '\n')
		content = append(content, line...)
		lines = append(lines, usage.ArtifactLineOwnership{ByteStart: start, ByteLength: int64(len(line)),
			LineIndex: int64(index), SubjectType: item.ownerType, SubjectID: item.ownerID})
	}
	return content, lines
}

func segmentedRootArtifact(content []byte) usage.Artifact {
	return usage.Artifact{ID: usage.ComputeArtifactID(content), SourceID: usage.SourceCodex,
		MediaType: "application/x-ndjson", SizeBytes: int64(len(content)), CapturedAt: time.Unix(100, 0).UTC(),
		CaptureLevel: usage.CaptureLevelRequestReported}
}

func segmentedBatch(root usage.Artifact, manifest usage.ArtifactManifest) usage.IngestBatch {
	return usage.IngestBatch{Status: usage.CollectStatusComplete, Artifacts: []usage.Artifact{root},
		Observations: []usage.Observation{{ID: manifest.ObservationID, SourceID: root.SourceID,
			SubjectType: usage.LineSubjectSession, SubjectID: "session", Kind: "raw", ObservedAt: root.CapturedAt,
			CaptureLevel: root.CaptureLevel, ArtifactID: root.ID}}, ArtifactManifests: []usage.ArtifactManifest{manifest}}
}

func assertArtifactBytes(t *testing.T, db *Store, id string, want []byte) {
	t.Helper()
	reader, err := db.OpenArtifact(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(reader)
	if err := errors.Join(readErr, reader.Close()); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("artifact bytes = %d, want %d", len(got), len(want))
	}
}
