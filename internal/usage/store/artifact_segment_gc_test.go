package store

import (
	"context"
	"os"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage"
)

func TestSegmentGCNeverDeletesChunkSharedByLiveRoots(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	common, commonLines := ownedJSONLLines(ownedLine{size: 64, ownerType: usage.LineSubjectRequest, ownerID: "shared"})
	rootA, manifestA := ingestSharedRoot(t, db, "a", append(append([]byte{}, common...), []byte("tail-a\n")...),
		append(commonLines, usage.ArtifactLineOwnership{ByteStart: int64(len(common)), ByteLength: 7, LineIndex: 1,
			SubjectType: usage.LineSubjectSession, SubjectID: "session-a"}))
	rootB, manifestB := ingestSharedRoot(t, db, "b", append(append([]byte{}, common...), []byte("tail-b\n")...),
		append(commonLines, usage.ArtifactLineOwnership{ByteStart: int64(len(common)), ByteLength: 7, LineIndex: 1,
			SubjectType: usage.LineSubjectSession, SubjectID: "session-b"}))
	sharedID := manifestA.Segments[0].ID
	if sharedID != manifestB.Segments[0].ID {
		t.Fatal("fixture did not share physical chunk")
	}

	rewriteSharedRoot(t, db, "a", rootA.ID, []byte("new-a\n"))
	assertBlobExists(t, sharedID, true)
	rewriteSharedRoot(t, db, "b", rootB.ID, []byte("new-b\n"))
	assertBlobExists(t, sharedID, false)
}

func TestReconcileFinishesCommittedManifestGCPostCrash(t *testing.T) {
	setUsageHome(t)
	db := openTestStore(t)
	content, lines := ownedJSONLLines(ownedLine{size: 64, ownerType: usage.LineSubjectRequest, ownerID: "request"})
	root := segmentedRootArtifact(content)
	manifest, err := BuildLineArtifactManifest(LineArtifactInput{Root: root, StreamID: "crash-stream",
		Generation: 1, ObservationID: "crash-observation", Content: content, Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ingest(context.Background(), segmentedBatch(root, manifest)); err != nil {
		t.Fatal(err)
	}
	oldChunk := manifest.Segments[0].ID
	delta := []byte("after-crash\n")
	deltaLines := []usage.ArtifactLineOwnership{{ByteStart: int64(len(content)), ByteLength: int64(len(delta)),
		LineIndex: 1, SubjectType: usage.LineSubjectRequest, SubjectID: "request"}}
	content = append(content, delta...)
	next := segmentedRootArtifact(content)
	manifest, err = db.PlanLineArtifactAppend(context.Background(), LineArtifactAppendInput{
		PreviousRootID: root.ID, Root: next, StreamID: "crash-stream", Generation: 1,
		ObservationID: "crash-observation", Delta: delta, Lines: deltaLines})
	if err != nil {
		t.Fatal(err)
	}
	published, err := db.publishArtifactManifestContents(context.Background(), []usage.ArtifactManifest{manifest})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ingestTransaction(context.Background(), segmentedBatch(next, manifest)); err != nil {
		t.Fatal(err)
	}
	clearPendingArtifactLeases(published)
	path := db.path
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if _, err := NewBlobStore().Reconcile(context.Background(), reopened.db); err != nil {
		t.Fatal(err)
	}
	assertBlobExists(t, oldChunk, false)
	assertArtifactBytes(t, reopened, next.ID, content)
}

func ingestSharedRoot(t *testing.T, db *Store, suffix string, content []byte,
	lines []usage.ArtifactLineOwnership,
) (usage.Artifact, usage.ArtifactManifest) {
	t.Helper()
	root := segmentedRootArtifact(content)
	manifest, err := BuildLineArtifactManifest(LineArtifactInput{Root: root, StreamID: "stream-" + suffix,
		Generation: 1, ObservationID: "observation-" + suffix, Content: content, Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ingest(context.Background(), segmentedBatch(root, manifest)); err != nil {
		t.Fatal(err)
	}
	return root, manifest
}

func rewriteSharedRoot(t *testing.T, db *Store, suffix, previous string, content []byte) {
	t.Helper()
	root := segmentedRootArtifact(content)
	lines := []usage.ArtifactLineOwnership{{ByteStart: 0, ByteLength: int64(len(content)), LineIndex: 0,
		SubjectType: usage.LineSubjectSession, SubjectID: "session-" + suffix}}
	manifest, err := BuildLineArtifactManifest(LineArtifactInput{Root: root, StreamID: "stream-" + suffix,
		Generation: 2, ObservationID: "observation-" + suffix, Content: content, Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	manifest.PreviousRootID = previous
	if err := db.Ingest(context.Background(), segmentedBatch(root, manifest)); err != nil {
		t.Fatal(err)
	}
}

func assertBlobExists(t *testing.T, id string, want bool) {
	t.Helper()
	path, err := appdata.UsageBlobPath(id)
	if err != nil {
		t.Fatal(err)
	}
	_, err = os.Stat(path)
	if got := err == nil; got != want {
		t.Fatalf("blob %s exists=%v, want %v (err=%v)", id, got, want, err)
	}
}
