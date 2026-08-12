package realtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestQuarantineDirectorySyncPrecedesSourceTruncate(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.SubmitDurable(context.Background(), testEnvelope("p", 1)); err != nil {
		t.Fatal(err)
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	segments, err := filepath.Glob(filepath.Join(root, "*.wal"))
	if err != nil || len(segments) != 1 {
		t.Fatalf("segments = %v, err = %v", segments, err)
	}
	corruptLastByte(t, segments[0])
	before, err := os.Stat(segments[0])
	if err != nil {
		t.Fatal(err)
	}
	syncFailure := errors.New("quarantine directory sync failed")
	spool.wal.syncSubdirHook = func(string) error { return syncFailure }
	if _, err := spool.wal.readSegment(segments[0], true); !errors.Is(err, syncFailure) {
		t.Fatalf("quarantine error = %v, want directory sync failure", err)
	}
	after, err := os.Stat(segments[0])
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != before.Size() {
		t.Fatalf("source truncated before quarantine directory sync: %d -> %d", before.Size(), after.Size())
	}
}

func TestQuarantineTruncateFailureRemovesArtifactForRetry(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.SubmitDurable(context.Background(), testEnvelope("retry", 1)); err != nil {
		t.Fatal(err)
	}
	segments := walSegments(t, root)
	corruptLastByte(t, segments[0])
	injected := errors.New("injected truncate failure")
	spool.wal.truncateHook = func(string, int64) error { return injected }
	if _, err := spool.wal.readSegment(segments[0], true); !errors.Is(err, injected) {
		t.Fatalf("quarantine truncate error = %v", err)
	}
	assertQuarantineArtifactCount(t, root, 0)
	spool.wal.truncateHook = nil
	if _, err := spool.wal.readSegment(segments[0], true); err != nil {
		t.Fatal(err)
	}
	assertQuarantineArtifactCount(t, root, 1)
}

func assertQuarantineArtifactCount(t *testing.T, root string, want int) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(root, "quarantine", "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != want {
		t.Fatalf("quarantine artifacts = %v, want %d", paths, want)
	}
}
