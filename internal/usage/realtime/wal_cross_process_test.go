package realtime

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
)

func TestCaptureSpoolWriterSurvivesConcurrentReaderAckRewrite(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	writer, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	first := testEnvelope("producer", 1)
	if err := writer.SubmitDurable(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	reader, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.AckEnvelope(first); err != nil {
		t.Fatal(err)
	}
	second := testEnvelope("producer", 2)
	if err := writer.SubmitDurable(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	var replayed []uint64
	if err := reader.Replay(context.Background(), func(_ context.Context, envelope CaptureEnvelope) error {
		replayed = append(replayed, envelope.Sequence)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(replayed) != 1 || replayed[0] != second.Sequence {
		t.Fatalf("replayed after cross-process rewrite = %v, want [%d]", replayed, second.Sequence)
	}
}

func TestCaptureSpoolSerializesConcurrentProcessWriters(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	const limit = int64(2048)
	first, err := openCaptureSpool(root, limit)
	if err != nil {
		t.Fatal(err)
	}
	second, err := openCaptureSpool(root, limit)
	if err != nil {
		t.Fatal(err)
	}
	const perWriter = 20
	var wait sync.WaitGroup
	for writerIndex, writer := range []*CaptureSpool{first, second} {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for index := 1; index <= perWriter; index++ {
				sequence := uint64(writerIndex*perWriter + index)
				envelope := testEnvelope("p", sequence)
				envelope.Payload = make([]byte, 600)
				if submitErr := writer.SubmitDurable(context.Background(), envelope); submitErr != nil {
					t.Errorf("submit %d: %v", sequence, submitErr)
					return
				}
			}
		}()
	}
	wait.Wait()
	reader, err := openCaptureSpool(root, limit)
	if err != nil {
		t.Fatal(err)
	}
	if got := replayCaptureCount(t, reader); got != 2*perWriter {
		t.Fatalf("cross-process writer replay count = %d, want %d", got, 2*perWriter)
	}
}

func TestCrossProcessRefreshAfterStateRotationSurvivesRestart(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	first, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	old := testEnvelope("rotation", 1)
	if err := first.SubmitDurable(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	second, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	submitCaptureRange(t, second, "rotation", 2, 12)
	if err := second.AckEnvelope(old); err != nil {
		t.Fatal(err)
	}
	beforeDecode := first.wal.segmentDecodeCount()
	if err := second.wal.compact(); err != nil {
		t.Fatal(err)
	}
	assertPendingWithoutDecode(t, first, 11, beforeDecode)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := openCaptureSpoolWithBudget(root, 1024, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayCaptureCount(t, restarted); got != 11 {
		t.Fatalf("state rotation lost records after restart: %d", got)
	}
}

func submitCaptureRange(t *testing.T, spool *CaptureSpool, producer string, first, last uint64) {
	t.Helper()
	for sequence := first; sequence <= last; sequence++ {
		if err := spool.SubmitDurable(context.Background(), testEnvelope(producer, sequence)); err != nil {
			t.Fatal(err)
		}
	}
}

func assertPendingWithoutDecode(t *testing.T, spool *CaptureSpool, want int64, before uint64) {
	t.Helper()
	for attempt := 0; attempt < 2; attempt++ {
		if count, err := spool.PendingCount(); err != nil || count != want {
			t.Fatalf("pending after state rotation = %d, err=%v", count, err)
		}
	}
	if after := spool.wal.segmentDecodeCount(); after != before {
		t.Fatalf("state rotation decoded data backlog: before=%d after=%d", before, after)
	}
}
