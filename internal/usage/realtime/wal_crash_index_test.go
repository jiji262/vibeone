package realtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestAppendRepairsPartialTailBeforeNewFrame(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.SubmitDurable(context.Background(), testEnvelope("tail", 1)); err != nil {
		t.Fatal(err)
	}
	segments := walSegments(t, root)
	file, err := os.OpenFile(segments[len(segments)-1], os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte{0, 0, 1}); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if err := spool.SubmitDurable(context.Background(), testEnvelope("tail", 2)); err != nil {
		t.Fatal(err)
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayCaptureCount(t, restarted); got != 2 {
		t.Fatalf("partial tail swallowed acknowledged append: replayed=%d", got)
	}
}

func TestRestartRebuildsDurableAppendMissingIndexPut(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	envelope := testEnvelope("crash", 1)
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
	if got := replayCaptureCount(t, restarted); got != 1 {
		t.Fatalf("durable frame missing index put replayed %d times, want 1", got)
	}
}

func TestCrossProcessAppendRecoversReservedDurableFrame(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	first, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	second, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	envelope := testEnvelope("reserved", 1)
	record, err := encodeCaptureRecord(envelope)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := encodeFrame(captureSchema, record)
	if err != nil {
		t.Fatal(err)
	}
	appendDataWithoutPut(t, first.wal, captureKey(envelope.ProducerID, envelope.Sequence, envelope.EnvelopeID), frame, true)
	if err := second.SubmitDurable(context.Background(), testEnvelope("reserved", 2)); err != nil {
		t.Fatal(err)
	}
	_ = first.Close()
	_ = second.Close()
	restarted, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayCaptureCount(t, restarted); got != 2 {
		t.Fatalf("reserved durable frame lost across process append: %d", got)
	}
}

func TestCrossProcessReadersRecoverReservedDurableFrame(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	first, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	second, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	envelope := testEnvelope("reader-reserved", 1)
	record, err := encodeCaptureRecord(envelope)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := encodeFrame(captureSchema, record)
	if err != nil {
		t.Fatal(err)
	}
	appendDataWithoutPut(t, first.wal, captureKey(envelope.ProducerID, envelope.Sequence, envelope.EnvelopeID), frame, true)
	if count, err := second.PendingCount(); err != nil || count != 1 {
		t.Fatalf("pending count after crash-window append = %d, %v", count, err)
	}
	if got := replayCaptureCount(t, second); got != 1 {
		t.Fatalf("replay after crash-window append = %d, want 1", got)
	}
	_ = first.Close()
	_ = second.Close()
}

func TestCompactionRecoversReservedDurableFrame(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	first, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	second, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	envelope := testEnvelope("compact-reserved", 1)
	record, err := encodeCaptureRecord(envelope)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := encodeFrame(captureSchema, record)
	if err != nil {
		t.Fatal(err)
	}
	appendDataWithoutPut(t, first.wal, captureKey(envelope.ProducerID, envelope.Sequence, envelope.EnvelopeID), frame, true)
	if err := second.wal.compact(); err != nil {
		t.Fatal(err)
	}
	_ = first.Close()
	_ = second.Close()
	restarted, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayCaptureCount(t, restarted); got != 1 {
		t.Fatalf("compaction lost crash-window append: %d", got)
	}
}

func TestRestartIgnoresUncommittedRescheduleData(t *testing.T) {
	root := filepath.Join(t.TempDir(), "fanout")
	spool, err := openFanoutSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	record := FanoutRecord{FanoutID: "retry", Protocol: "grpc", Body: []byte("body")}
	if err := spool.Append(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	record.Attempt = 9
	data, err := encodeFanoutRecord(record)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := encodeFrame(fanoutSchema, data)
	if err != nil {
		t.Fatal(err)
	}
	appendDataWithoutPut(t, spool.wal, record.FanoutID, frame, false)
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := openFanoutSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayFanoutAttempt(t, restarted, record.FanoutID); got != 0 {
		t.Fatalf("uncommitted reschedule became visible after restart: attempt=%d", got)
	}
}

func TestFanoutAckTombstoneSurvivesRestart(t *testing.T) {
	root := filepath.Join(t.TempDir(), "fanout")
	spool, err := openFanoutSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	record := FanoutRecord{FanoutID: "acked", Protocol: "grpc", Body: []byte("body")}
	if err := spool.Append(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	if err := spool.Ack(record.FanoutID); err != nil {
		t.Fatal(err)
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := openFanoutSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayFanoutCount(t, restarted); got != 0 {
		t.Fatalf("acked fanout replayed after restart %d times", got)
	}
}

func TestCorruptCanonicalStateFallsBackToLiveData(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	first := testEnvelope("canonical", 1)
	for sequence := uint64(1); sequence <= 4; sequence++ {
		if err := spool.SubmitDurable(context.Background(), testEnvelope("canonical", sequence)); err != nil {
			t.Fatal(err)
		}
	}
	if err := spool.AckEnvelope(first); err != nil {
		t.Fatal(err)
	}
	if err := spool.wal.compact(); err != nil {
		t.Fatal(err)
	}
	statePath := spool.wal.statePath
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	corruptLastByte(t, statePath)
	restarted, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayCaptureCount(t, restarted); got != 3 {
		t.Fatalf("corrupt canonical state hid live data: %d", got)
	}
}

func appendDataWithoutPut(t *testing.T, wal *segmentWAL, id string, frame []byte, reserve bool) {
	t.Helper()
	wal.mu.Lock()
	defer wal.mu.Unlock()
	lock, err := wal.acquireProcessLock()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if reserve {
		planned, err := wal.planDataAppendLocked(int64(len(frame)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := wal.appendStateLocked(reserveStateOperation(id, int64(len(frame)), planned)); err != nil {
			t.Fatal(err)
		}
		if _, err := wal.appendDataLockedAt(frame, &planned); err != nil {
			t.Fatal(err)
		}
		return
	}
	if _, err := wal.appendDataLocked(frame); err != nil {
		t.Fatal(err)
	}
}
