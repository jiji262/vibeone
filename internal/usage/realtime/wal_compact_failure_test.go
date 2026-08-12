package realtime

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestCompactionWriteFailureRemovesPartialSegment(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpoolWithBudget(root, 4096, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	submitCaptureRange(t, spool, "compact-failure", 1, 3)
	if err := spool.AckEnvelope(testEnvelope("compact-failure", 1)); err != nil {
		t.Fatal(err)
	}
	injected := errors.New("injected compaction write failure")
	spool.wal.compactionWriteHook = func() error { return injected }
	if err := spool.wal.compact(); !errors.Is(err, injected) {
		t.Fatalf("compaction error = %v", err)
	}
	assertSegmentCount(t, root, 1)
	spool.wal.compactionWriteHook = nil
	if err := spool.wal.compact(); err != nil {
		t.Fatal(err)
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := openCaptureSpoolWithBudget(root, 4096, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayCaptureCount(t, restarted); got != 2 {
		t.Fatalf("records after compaction retry = %d, want 2", got)
	}
}

func TestCanonicalWriteFailureRemovesTempAndRecountsUsage(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpoolWithBudget(root, 4096, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.SubmitDurable(context.Background(), testEnvelope("state-failure", 1)); err != nil {
		t.Fatal(err)
	}
	injected := errors.New("injected canonical write failure")
	spool.wal.stateWriteHook = func() error { return injected }
	if err := spool.wal.compact(); !errors.Is(err, injected) {
		t.Fatalf("canonical compaction error = %v", err)
	}
	assertNoStateCompactionTemps(t, root)
	used, err := spool.wal.computeDiskUsage()
	if err != nil || used != spool.wal.diskUsed {
		t.Fatalf("disk usage after state failure = %d/%d, err=%v", used, spool.wal.diskUsed, err)
	}
	spool.wal.stateWriteHook = nil
	if err := spool.wal.compact(); err != nil {
		t.Fatal(err)
	}
}

func assertSegmentCount(t *testing.T, root string, want int) {
	t.Helper()
	if segments := walSegments(t, root); len(segments) != want {
		t.Fatalf("WAL segments = %v, want %d", segments, want)
	}
}

func assertNoStateCompactionTemps(t *testing.T, root string) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(root, ".state-compact*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 0 {
		t.Fatalf("state compaction temps remained: %v", paths)
	}
}
