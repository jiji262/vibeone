package realtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppendStateCapacityPreflightIsAtomic(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpoolWithBudget(root, 1024, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	envelope := testEnvelope("atomic-capacity", 1)
	frame := captureFrameForTest(t, envelope)
	planned, err := spool.wal.planDataAppendLocked(int64(len(frame)))
	if err != nil {
		t.Fatal(err)
	}
	reserveSize, err := spool.wal.stateOperationSize(reserveStateOperation(
		captureKey(envelope.ProducerID, envelope.Sequence, envelope.EnvelopeID), int64(len(frame)), planned))
	if err != nil {
		t.Fatal(err)
	}
	fillStateForTest(t, spool.wal, spool.wal.stateAdmissionLimit()-reserveSize)
	var capacity *SpoolCapacityError
	if err := spool.SubmitDurable(context.Background(), envelope); !errors.As(err, &capacity) {
		t.Fatalf("append with reserve-only state capacity = %v", err)
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := openCaptureSpoolWithBudget(root, 1024, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayCaptureCount(t, restarted); got != 0 {
		t.Fatalf("capacity-failed append became durable: %d", got)
	}
}

func TestReclaimableCapacityForcesCompactionEnqueue(t *testing.T) {
	wal := &segmentWAL{spoolKind: CaptureSpoolKind, diskBudget: 8192, maxSegmentSize: 4096,
		diskUsed: 4096, staleBytes: 1, compactCh: make(chan struct{}, 1)}
	err := wal.requireCapacity(1, false)
	var capacity *SpoolCapacityError
	if !errors.As(err, &capacity) || !capacity.Reclaimable || capacity.Irrecoverable() {
		t.Fatalf("reclaimable capacity = %#v, %v", capacity, err)
	}
	if len(wal.compactCh) != 1 {
		t.Fatal("capacity pressure did not force compaction enqueue")
	}
}

func TestDirtyStateTotalCapacityForcesCompactionEnqueue(t *testing.T) {
	wal := &segmentWAL{spoolKind: FanoutSpoolKind, diskBudget: 8192, maxSegmentSize: 4096,
		diskUsed: 4096, stateOffset: 1, compactCh: make(chan struct{}, 1)}
	err := wal.requireCapacity(1, false)
	var capacity *SpoolCapacityError
	if !errors.As(err, &capacity) || !capacity.Reclaimable {
		t.Fatalf("dirty-state capacity = %#v, %v", capacity, err)
	}
	if len(wal.compactCh) != 1 {
		t.Fatal("dirty state capacity did not force compaction enqueue")
	}
}

func captureFrameForTest(t *testing.T, envelope CaptureEnvelope) []byte {
	t.Helper()
	record, err := encodeCaptureRecord(envelope)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := encodeFrame(captureSchema, record)
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

func fillStateForTest(t *testing.T, wal *segmentWAL, target int64) {
	t.Helper()
	_, one, err := wal.encodeStateOperation(walStateOp{Kind: stateAck, ID: "x"})
	if err != nil {
		t.Fatal(err)
	}
	idLength := int(target) - len(one) + 1
	_, frame, err := wal.encodeStateOperation(walStateOp{Kind: stateAck, ID: strings.Repeat("x", idLength)})
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(frame)) != target {
		t.Fatalf("state filler = %d, want %d", len(frame), target)
	}
	file, err := os.OpenFile(wal.statePath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFull(file, frame); err != nil {
		t.Fatal(err)
	}
	if err := syncClose(file); err != nil {
		t.Fatal(err)
	}
}
