package realtime

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestThresholdCompactionRunsInBackground(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpoolWithBudget(root, 512, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	spool.wal.compactAfterOps = 4
	seedAckedCompaction(t, spool, 8, 6)
	waitForCompaction(t, spool.wal)
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	assertRestartedCaptureCount(t, root, 2)
}

func TestAppendOnlyStateJournalCompactsAtThreshold(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpoolWithBudget(root, 512, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	spool.wal.compactAfterOps = 4
	for sequence := uint64(1); sequence <= 3; sequence++ {
		if err := spool.SubmitDurable(context.Background(), testEnvelope("append-only", sequence)); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for spool.wal.compactionCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if spool.wal.compactionCount() == 0 {
		t.Fatal("append-only state journal did not compact")
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := openCaptureSpoolWithBudget(root, 512, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayCaptureCount(t, restarted); got != 3 {
		t.Fatalf("append-only compaction replayed %d, want 3", got)
	}
}

func seedAckedCompaction(t *testing.T, spool *CaptureSpool, total, acked uint64) {
	t.Helper()
	for sequence := uint64(1); sequence <= total; sequence++ {
		envelope := testEnvelope("compact", sequence)
		if err := spool.SubmitDurable(context.Background(), envelope); err != nil {
			t.Fatal(err)
		}
		if sequence <= acked {
			if err := spool.AckEnvelope(envelope); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func waitForCompaction(t *testing.T, wal *segmentWAL) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for wal.compactionCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if wal.compactionCount() == 0 {
		t.Fatal("threshold did not schedule background compaction")
	}
}

func assertRestartedCaptureCount(t *testing.T, root string, want int) {
	t.Helper()
	restarted, err := openCaptureSpoolWithBudget(root, 512, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayCaptureCount(t, restarted); got != want {
		t.Fatalf("records after compaction = %d, want %d", got, want)
	}
}
