package realtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAlignedCanonicalTruncationFallsBackToData(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool := compactedCaptureForTest(t, root, "aligned", 3)
	statePath := spool.wal.statePath
	truncateLastStateFrames(t, statePath, 2)
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayCaptureCount(t, restarted); got != 3 {
		t.Fatalf("aligned canonical truncation hid data: %d", got)
	}
}

func compactedCaptureForTest(t *testing.T, root, producer string, count uint64) *CaptureSpool {
	t.Helper()
	spool, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	submitCaptureRange(t, spool, producer, 1, count)
	if err := spool.wal.compact(); err != nil {
		t.Fatal(err)
	}
	return spool
}

func truncateLastStateFrames(t *testing.T, path string, count int) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	records, _, err := decodeFrames(data, captureSchema+walStateSchema)
	if err != nil {
		t.Fatal(err)
	}
	truncate := len(data)
	for _, record := range records[len(records)-count:] {
		frame, err := encodeFrame(captureSchema+walStateSchema, record)
		if err != nil {
			t.Fatal(err)
		}
		truncate -= len(frame)
	}
	if err := os.Truncate(path, int64(truncate)); err != nil {
		t.Fatal(err)
	}
}

func TestCanonicalRestartRecoversReservedDurableFrame(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.SubmitDurable(context.Background(), testEnvelope("canonical-crash", 1)); err != nil {
		t.Fatal(err)
	}
	if err := spool.wal.compact(); err != nil {
		t.Fatal(err)
	}
	envelope := testEnvelope("canonical-crash", 2)
	record, err := encodeCaptureRecord(envelope)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := encodeFrame(captureSchema, record)
	if err != nil {
		t.Fatal(err)
	}
	appendDataWithoutPut(t, spool.wal, captureKey(envelope.ProducerID, envelope.Sequence, envelope.EnvelopeID), frame, true)
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayCaptureCount(t, restarted); got != 2 {
		t.Fatalf("canonical reset hid reserved durable frame: %d", got)
	}
}

func TestTornCanonicalSuffixKeepsDurableAck(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool := compactedCaptureForTest(t, root, "torn-suffix", 2)
	if err := spool.AckEnvelope(testEnvelope("torn-suffix", 1)); err != nil {
		t.Fatal(err)
	}
	statePath := spool.wal.statePath
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(statePath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte{0, 0, 1}); err != nil {
		t.Fatal(err)
	}
	if err := syncClose(file); err != nil {
		t.Fatal(err)
	}
	restarted, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayCaptureCount(t, restarted); got != 1 {
		t.Fatalf("torn suffix revived durable ack: %d", got)
	}
}

func TestRestartRemovesSupersededStateBeforeAdmission(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpoolWithBudget(root, 1024, 8192)
	if err != nil {
		t.Fatal(err)
	}
	submitCaptureRange(t, spool, "state-cleanup", 1, 2)
	oldPath := spool.wal.statePath
	oldData, err := os.ReadFile(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.wal.compact(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldPath, oldData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := openCaptureSpoolWithBudget(root, 1024, 8192)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	paths, err := restarted.wal.statePaths()
	if err != nil || len(paths) != 1 {
		t.Fatalf("superseded state files = %v, err=%v", paths, err)
	}
	if err := restarted.SubmitDurable(context.Background(), testEnvelope("state-cleanup", 3)); err != nil {
		t.Fatalf("superseded state blocked admission: %v", err)
	}
}

func TestRestartRemovesSmallCompactionOrphanBeforeAdmission(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool := compactedCaptureForTest(t, root, "data-orphan", 1)
	segments := walSegments(t, root)
	orphan := filepath.Join(root, "00000000000000000002.wal")
	data, err := os.ReadFile(segments[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphan, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := openCaptureSpoolWithBudget(root, 1024, 8192)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	assertSegmentCount(t, root, 1)
	if err := restarted.SubmitDurable(context.Background(), testEnvelope("data-orphan", 2)); err != nil {
		t.Fatalf("small orphan blocked admission: %v", err)
	}
}

func TestReserveWithoutDataDoesNotResurrectAckedIdentity(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	envelope := testEnvelope("reserve-only", 1)
	if err := spool.SubmitDurable(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if err := spool.AckEnvelope(envelope); err != nil {
		t.Fatal(err)
	}
	record, err := encodeCaptureRecord(envelope)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := encodeFrame(captureSchema, record)
	if err != nil {
		t.Fatal(err)
	}
	appendReserveWithoutData(t, spool.wal, captureKey(envelope.ProducerID, envelope.Sequence, envelope.EnvelopeID), frame)
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayCaptureCount(t, restarted); got != 0 {
		t.Fatalf("reserve-only crash resurrected acked identity: %d", got)
	}
}

func TestRestartSchedulesDirtyStateCompaction(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpoolWithBudget(root, 1024, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	statePath := spool.wal.statePath
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	appendStateFramesForTest(t, spool.wal, statePath, spool.wal.mutationReserve()/2+1)
	restarted, err := openCaptureSpoolWithBudget(root, 1024, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	deadline := time.Now().Add(3 * time.Second)
	for restarted.wal.compactionCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if restarted.wal.compactionCount() == 0 {
		t.Fatal("restart did not schedule dirty state compaction")
	}
}

func appendStateFramesForTest(t *testing.T, wal *segmentWAL, path string, minimum int64) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var written int64
	for index := 0; written < minimum; index++ {
		_, frame, err := wal.encodeStateOperation(walStateOp{Kind: stateAck, ID: stringID(index)})
		if err != nil {
			t.Fatal(err)
		}
		if err := writeFull(file, frame); err != nil {
			t.Fatal(err)
		}
		written += int64(len(frame))
	}
	if err := file.Sync(); err != nil {
		t.Fatal(err)
	}
}

func appendReserveWithoutData(t *testing.T, wal *segmentWAL, id string, frame []byte) {
	t.Helper()
	wal.mu.Lock()
	defer wal.mu.Unlock()
	lock, err := wal.acquireProcessLock()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	planned, err := wal.planDataAppendLocked(int64(len(frame)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wal.appendStateLocked(reserveStateOperation(id, int64(len(frame)), planned)); err != nil {
		t.Fatal(err)
	}
}
