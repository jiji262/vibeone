package store

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage"
)

func TestPrepareLineArtifactAppendReturnsOnlyReusableMetadataAndOneTail(t *testing.T) {
	setUsageHome(t)
	fixture := prepareArtifactAppendFixture(t)
	seed, err := fixture.database.PrepareLineArtifactAppend(context.Background(), usage.ArtifactAppendRequest{
		PreviousRootID: fixture.manifest.RootID, StreamID: fixture.manifest.StreamID,
		Generation: fixture.manifest.Generation, ObservationID: fixture.manifest.ObservationID,
	})
	if err != nil {
		t.Fatal(err)
	}
	requireAppendSeedMetadata(t, seed, fixture)
	requireReusableSegments(t, seed, fixture.manifest)
	requireAppendSeedTail(t, seed, fixture)
}

type artifactAppendFixture struct {
	database *Store
	content  []byte
	manifest usage.ArtifactManifest
}

func prepareArtifactAppendFixture(t *testing.T) artifactAppendFixture {
	t.Helper()
	database := openTestStore(t)
	content, lines := ownedJSONLLines(
		ownedLine{size: 256 << 10, ownerType: usage.LineSubjectRequest, ownerID: "request-a"},
		ownedLine{size: 256 << 10, ownerType: usage.LineSubjectRequest, ownerID: "request-b"},
		ownedLine{size: 256 << 10, ownerType: usage.LineSubjectRequest, ownerID: "request-c"},
		ownedLine{size: 128 << 10, ownerType: usage.LineSubjectRequest, ownerID: "request-d"},
	)
	root := segmentedRootArtifact(content)
	manifest, err := BuildLineArtifactManifest(LineArtifactInput{Root: root, StreamID: "seed-stream",
		Generation: 1, ObservationID: "seed-observation", Content: content, Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Ingest(context.Background(), segmentedBatch(root, manifest)); err != nil {
		t.Fatal(err)
	}
	sealedPath, err := appdata.UsageBlobPath(manifest.Segments[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(sealedPath); err != nil {
		t.Fatal(err)
	}
	return artifactAppendFixture{database: database, content: content, manifest: manifest}
}

func requireAppendSeedMetadata(t *testing.T, seed usage.ArtifactAppendSeed, fixture artifactAppendFixture) {
	t.Helper()
	if seed.PreviousRootID != fixture.manifest.RootID || seed.PreviousBytes != int64(len(fixture.content)) {
		t.Fatalf("append seed root/bytes = %q/%d", seed.PreviousRootID, seed.PreviousBytes)
	}
	if len(seed.Reusable) != len(fixture.manifest.Segments) {
		t.Fatalf("reusable segments = %d, want %d", len(seed.Reusable), len(fixture.manifest.Segments))
	}
}

func requireReusableSegments(t *testing.T, seed usage.ArtifactAppendSeed, manifest usage.ArtifactManifest) {
	t.Helper()
	for index, segment := range seed.Reusable {
		if segment.Content != nil || segment.Lines != nil {
			t.Fatalf("reusable segment %d retained content or lines", index)
		}
	}
}

func requireAppendSeedTail(t *testing.T, seed usage.ArtifactAppendSeed, fixture artifactAppendFixture) {
	t.Helper()
	last := fixture.manifest.Segments[len(fixture.manifest.Segments)-1]
	wantTail := fixture.content[last.StartOffset : last.StartOffset+last.ByteLength]
	if !bytes.Equal(seed.TailContent, wantTail) || int64(len(seed.TailContent)) > usage.ArtifactSegmentTargetBytes {
		t.Fatalf("tail bytes = %d, want %d", len(seed.TailContent), len(wantTail))
	}
	if len(seed.TailLines) != int(last.LineCount) || seed.TailLines[0].SubjectID != last.OwnerID {
		t.Fatalf("tail ownership = %#v", seed.TailLines)
	}
}

func TestPrepareLineArtifactAppendRejectsStaleOrCanceledRequest(t *testing.T) {
	setUsageHome(t)
	database := openTestStore(t)
	content, lines := ownedJSONLLines(ownedLine{size: 64,
		ownerType: usage.LineSubjectSession, ownerID: "session"})
	root := segmentedRootArtifact(content)
	manifest, err := BuildLineArtifactManifest(LineArtifactInput{Root: root, StreamID: "stale-stream",
		Generation: 1, ObservationID: "stale-observation", Content: content, Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Ingest(context.Background(), segmentedBatch(root, manifest)); err != nil {
		t.Fatal(err)
	}
	request := usage.ArtifactAppendRequest{PreviousRootID: root.ID, StreamID: manifest.StreamID,
		Generation: manifest.Generation + 1, ObservationID: manifest.ObservationID}
	if _, err := database.PrepareLineArtifactAppend(context.Background(), request); !errors.Is(err, ErrArtifactAppendRequiresRebuild) {
		t.Fatalf("stale append seed error = %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := database.PrepareLineArtifactAppend(canceled, request); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled append seed error = %v", err)
	}
}
