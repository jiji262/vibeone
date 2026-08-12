package realtime

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestSpoolBudgetsIndependentlyFitWorstCaseCaptureFrame(t *testing.T) {
	frame, fanoutFrame := worstCaptureFrame(t), worstFanoutFrame(t)
	assertFrameBudget(t, "capture", CaptureSpoolDiskBudget, frame)
	assertFrameBudget(t, "fanout", FanoutSpoolDiskBudget, fanoutFrame)
	quarantineReserve := oversizedSegmentLimit(SegmentSizeLimit)
	if int64(len(frame)) > CaptureSpoolDiskBudget-quarantineReserve-WALMutationReserve {
		t.Fatal("capture budget cannot retain quarantine and mutation headroom for the worst frame")
	}
	if int64(len(fanoutFrame)) > FanoutSpoolDiskBudget-quarantineReserve-WALMutationReserve {
		t.Fatal("fanout budget cannot retain quarantine and mutation headroom for the worst frame")
	}
	if CaptureSpoolDiskBudget == FanoutSpoolDiskBudget {
		t.Fatal("capture and fanout must have independently named budgets")
	}
}

func worstCaptureFrame(t *testing.T) []byte {
	t.Helper()
	envelope := testEnvelope("budget", 1)
	envelope.Payload = make([]byte, CaptureEnvelopeSizeLimit)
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

func worstFanoutFrame(t *testing.T) []byte {
	t.Helper()
	record, err := encodeFanoutRecord(FanoutRecord{FanoutID: "budget", Protocol: "grpc",
		Body: make([]byte, CaptureEnvelopeSizeLimit)})
	if err != nil {
		t.Fatal(err)
	}
	frame, err := encodeFrame(fanoutSchema, record)
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

func assertFrameBudget(t *testing.T, name string, budget int64, frame []byte) {
	t.Helper()
	if int64(len(frame))+WALMutationReserve > budget {
		t.Fatalf("%s budget=%d cannot fit frame=%d plus reserve=%d", name, budget, len(frame), WALMutationReserve)
	}
}

func TestCaptureCapacityErrorIsTypedAndGapCompatible(t *testing.T) {
	spool, err := openCaptureSpoolWithBudget(t.TempDir(), 512, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	capacity := terminalCaptureCapacity(t, spool)
	if capacity == nil || capacity.Spool != CaptureSpoolKind || capacity.GapReason() == "" {
		t.Fatalf("capture capacity error = %#v", capacity)
	}
	if !isIrrecoverableCapture(capacity) {
		t.Fatal("capture capacity must become an exact worker gap instead of retrying forever")
	}
	if used := directoryBytes(t, spool.Root()); used > 4096 {
		t.Fatalf("capture spool exceeded budget: %d", used)
	}
}

func TestFanoutCapacityUsesDropNewestHealthPolicy(t *testing.T) {
	spool, err := openFanoutSpoolWithBudget(t.TempDir(), 512, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	dropped := terminalFanoutDrop(t, spool)
	health := spool.Health()
	if dropped == nil || health.Policy != FanoutDropNewest || health.DroppedNewest != 1 {
		t.Fatalf("drop=%v health=%+v", dropped, health)
	}
	if used := directoryBytes(t, spool.Root()); used > 4096 {
		t.Fatalf("fanout spool exceeded budget: %d", used)
	}
}

func terminalCaptureCapacity(t *testing.T, spool *CaptureSpool) *SpoolCapacityError {
	t.Helper()
	for sequence := uint64(1); sequence < 100; sequence++ {
		err := spool.SubmitDurable(context.Background(), testEnvelope("capacity", sequence))
		var capacity *SpoolCapacityError
		if errors.As(err, &capacity) && capacity.Reclaimable {
			waitForNextCompaction(t, spool.wal)
			continue
		}
		if errors.As(err, &capacity) {
			return capacity
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return nil
}

func terminalFanoutDrop(t *testing.T, spool *FanoutSpool) *FanoutDropError {
	t.Helper()
	for index := 0; index < 100; index++ {
		err := spool.Append(context.Background(), FanoutRecord{
			FanoutID: stringID(index), Protocol: "grpc", Body: make([]byte, 128)})
		var capacity *SpoolCapacityError
		if errors.As(err, &capacity) && capacity.Reclaimable {
			waitForNextCompaction(t, spool.wal)
			continue
		}
		var dropped *FanoutDropError
		if errors.As(err, &dropped) {
			return dropped
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return nil
}

func TestAppendAndAckDoNotDecodeBacklog(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	for sequence := uint64(1); sequence <= 96; sequence++ {
		if err := spool.SubmitDurable(context.Background(), testEnvelope("scale", sequence)); err != nil {
			t.Fatal(err)
		}
	}
	second, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	before := second.wal.segmentDecodeCount()
	last := testEnvelope("scale", 97)
	if err := spool.SubmitDurable(context.Background(), last); err != nil {
		t.Fatal(err)
	}
	remote := testEnvelope("scale", 98)
	if err := second.SubmitDurable(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	if err := second.AckEnvelope(remote); err != nil {
		t.Fatal(err)
	}
	if after := second.wal.segmentDecodeCount(); after != before {
		t.Fatalf("append/ack decoded backlog: before=%d after=%d", before, after)
	}
}

func TestRescheduleDoesNotDecodeBacklog(t *testing.T) {
	fanout, err := openFanoutSpoolWithBudget(filepath.Join(t.TempDir(), "fanout"), 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer fanout.Close()
	var record FanoutRecord
	for index := 0; index < 96; index++ {
		record = FanoutRecord{FanoutID: stringID(index), Protocol: "grpc", Body: []byte("body")}
		if err := fanout.Append(context.Background(), record); err != nil {
			t.Fatal(err)
		}
	}
	before := fanout.wal.segmentDecodeCount()
	record.Attempt = 2
	if err := fanout.Reschedule(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	if after := fanout.wal.segmentDecodeCount(); after != before {
		t.Fatalf("reschedule decoded backlog: before=%d after=%d", before, after)
	}
}

func TestFanoutCapacityStillAllowsRetryStateToDrain(t *testing.T) {
	spool, err := openFanoutSpoolWithBudget(t.TempDir(), 512, 8192)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	retry := FanoutRecord{FanoutID: "retry", Protocol: "grpc", Body: []byte("original")}
	if err := spool.Append(context.Background(), retry); err != nil {
		t.Fatal(err)
	}
	fillFanoutUntilDrop(t, spool)
	retry.Attempt = 2
	retry.Body = make([]byte, 2000)
	if err := spool.Reschedule(context.Background(), retry); err != nil {
		t.Fatalf("lightweight reschedule wedged full fanout spool: %v", err)
	}
	if health := spool.Health(); health.RetryDeferred != 0 {
		t.Fatalf("fanout retry health = %+v", health)
	}
	if got := replayFanoutAttempt(t, spool, retry.FanoutID); got != 2 {
		t.Fatalf("durable retry state = %d, want 2", got)
	}
	replayed := findFanoutRecord(t, spool, retry.FanoutID)
	if string(replayed.Body) != "original" {
		t.Fatalf("metadata-only reschedule replaced body: %q", replayed.Body)
	}
}

func TestFanoutReschedulePersistsZeroRetryValues(t *testing.T) {
	spool, err := openFanoutSpoolWithBudget(t.TempDir(), 512, 8192)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	record := FanoutRecord{FanoutID: "zero-retry", Protocol: "grpc", Body: []byte("body"),
		Attempt: 5, NextAttempt: time.Unix(10, 0).UTC()}
	if err := spool.Append(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	record.Attempt, record.NextAttempt = 0, time.Time{}
	if err := spool.Reschedule(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	replayed := findFanoutRecord(t, spool, record.FanoutID)
	if replayed.Attempt != 0 || !replayed.NextAttempt.IsZero() {
		t.Fatalf("zero retry delta was ignored: %+v", replayed)
	}
}

func fillFanoutUntilDrop(t *testing.T, spool *FanoutSpool) {
	t.Helper()
	for index := 0; index < 100; index++ {
		err := spool.Append(context.Background(), FanoutRecord{
			FanoutID: stringID(index), Protocol: "grpc", Body: make([]byte, 128),
		})
		var capacity *SpoolCapacityError
		if errors.As(err, &capacity) && capacity.Reclaimable {
			waitForNextCompaction(t, spool.wal)
			continue
		}
		var dropped *FanoutDropError
		if errors.As(err, &dropped) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("fanout fixture did not reach drop-newest capacity")
}

func waitForNextCompaction(t *testing.T, wal *segmentWAL) {
	t.Helper()
	before := wal.compactionCount()
	deadline := time.Now().Add(3 * time.Second)
	for wal.compactionCount() == before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if wal.compactionCount() == before {
		t.Fatal("capacity pressure did not run compaction")
	}
}

func findFanoutRecord(t *testing.T, spool *FanoutSpool, id string) FanoutRecord {
	t.Helper()
	var found FanoutRecord
	if err := spool.Replay(context.Background(), func(_ context.Context, record FanoutRecord) error {
		if record.FanoutID == id {
			found = record
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return found
}
