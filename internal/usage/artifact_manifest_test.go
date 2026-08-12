package usage

import (
	"bytes"
	"testing"
	"time"
)

func TestValidateIngestBatchAcceptsContiguousSegmentManifest(t *testing.T) {
	first, second := append(bytes.Repeat([]byte("a"), 7), '\n'), append(bytes.Repeat([]byte("b"), 3), '\n')
	content := append(append([]byte{}, first...), second...)
	root := artifactFixture(content)
	manifest := ArtifactManifest{RootID: root.ID, StreamID: "stream", Generation: 1,
		ObservationID: "observation", TotalBytes: root.SizeBytes, Segments: []ArtifactSegment{
			{ID: ComputeArtifactID(first), StartOffset: 0, ByteLength: int64(len(first)), SourceStart: 0,
				FirstLine: 0, LineCount: 1, OwnerType: LineSubjectRequest, OwnerID: "request", Content: first,
				Lines: []ArtifactLineOwnership{{ByteStart: 0, ByteLength: int64(len(first)), LineIndex: 0,
					SubjectType: LineSubjectRequest, SubjectID: "request"}}},
			{ID: ComputeArtifactID(second), StartOffset: int64(len(first)), ByteLength: int64(len(second)), SourceStart: int64(len(first)),
				FirstLine: 1, LineCount: 1, OwnerType: LineSubjectSession, OwnerID: "session", Content: second,
				Lines: []ArtifactLineOwnership{{ByteStart: int64(len(first)), ByteLength: int64(len(second)), LineIndex: 1,
					SubjectType: LineSubjectSession, SubjectID: "session"}}},
		}}
	batch := manifestBatch(root, manifest)

	if err := ValidateIngestBatch(batch); err != nil {
		t.Fatal(err)
	}
}

func TestValidateIngestBatchRejectsInvalidSegmentManifest(t *testing.T) {
	content := []byte("one\ntwo\n")
	root := artifactFixture(content)
	base := ArtifactManifest{RootID: root.ID, StreamID: "stream", Generation: 1,
		ObservationID: "observation", TotalBytes: root.SizeBytes, Segments: []ArtifactSegment{
			ownedSegment(content[:4], 0, 0, LineSubjectRequest, "request"),
			ownedSegment(content[4:], 4, 1, LineSubjectSession, "session"),
		}}
	tests := []struct {
		name   string
		mutate func(*ArtifactManifest)
	}{
		{name: "gap", mutate: func(item *ArtifactManifest) { item.Segments[1].StartOffset++ }},
		{name: "chunk identity", mutate: func(item *ArtifactManifest) { item.Segments[0].Content[0] = 'x' }},
		{name: "root size", mutate: func(item *ArtifactManifest) { item.TotalBytes++ }},
		{name: "reuse source", mutate: func(item *ArtifactManifest) { item.ReusePrefix = 1 }},
		{name: "cross owner", mutate: func(item *ArtifactManifest) { item.Segments[0].Lines[0].SubjectID = "other" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manifest := cloneManifestFixture(base)
			test.mutate(&manifest)
			batch := manifestBatch(root, manifest)
			if err := ValidateIngestBatch(batch); err == nil {
				t.Fatal("invalid manifest was accepted")
			}
		})
	}
}

func manifestBatch(root Artifact, manifest ArtifactManifest) IngestBatch {
	return IngestBatch{Status: CollectStatusComplete, Artifacts: []Artifact{root},
		Observations: []Observation{{ID: manifest.ObservationID, SourceID: root.SourceID, SubjectType: LineSubjectSession,
			SubjectID: "session", Kind: "raw", ObservedAt: root.CapturedAt, CaptureLevel: root.CaptureLevel, ArtifactID: root.ID}},
		ArtifactManifests: []ArtifactManifest{manifest}}
}

func ownedSegment(content []byte, offset, line int64, ownerType, ownerID string) ArtifactSegment {
	return ArtifactSegment{ID: ComputeArtifactID(content), StartOffset: offset, ByteLength: int64(len(content)),
		SourceStart: offset, FirstLine: line, LineCount: 1, OwnerType: ownerType, OwnerID: ownerID, Content: content,
		Lines: []ArtifactLineOwnership{{ByteStart: offset, ByteLength: int64(len(content)), LineIndex: line,
			SubjectType: ownerType, SubjectID: ownerID}}}
}

func artifactFixture(content []byte) Artifact {
	return Artifact{ID: ComputeArtifactID(content), SourceID: SourceCodex, SizeBytes: int64(len(content)),
		CapturedAt: time.Unix(1, 0).UTC(), CaptureLevel: CaptureLevelRequestReported}
}

func cloneManifestFixture(item ArtifactManifest) ArtifactManifest {
	clone := item
	clone.Segments = append([]ArtifactSegment{}, item.Segments...)
	for index := range clone.Segments {
		clone.Segments[index].Content = append([]byte{}, item.Segments[index].Content...)
	}
	return clone
}
