package realtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCaptureSpoolAccepts64MiBEnvelopeBoundary(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	first := testEnvelope("p", 1)
	if err := spool.SubmitDurable(context.Background(), first); err != nil {
		t.Fatalf("record before oversized envelope: %v", err)
	}
	payload := make([]byte, (64<<20)+1)
	payload[0], payload[(64<<20)-1] = 0x7a, 0x6b
	large := testEnvelope("p", 2)
	large.Payload = payload[:64<<20]
	if err := spool.SubmitDurable(context.Background(), large); err != nil {
		t.Fatalf("64MiB envelope rejected: %v", err)
	}

	next := testEnvelope("p", 3)
	if err := spool.SubmitDurable(context.Background(), next); err != nil {
		t.Fatalf("record after oversized envelope: %v", err)
	}
	overflow := testEnvelope("p", 4)
	overflow.Payload = payload
	if err := spool.SubmitDurable(context.Background(), overflow); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("64MiB+1 error = %v, want ErrRecordTooLarge", err)
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}

	segments := walSegments(t, root)
	if len(segments) != 3 {
		t.Fatalf("segments = %v, want ordinary/oversized/ordinary", segments)
	}
	assertSegmentSize(t, segments[0], SegmentSizeLimit, true)
	assertSegmentSize(t, segments[1], SegmentSizeLimit, false)
	assertSegmentSize(t, segments[2], SegmentSizeLimit, true)
	assertRestartedPayloads(t, root, []int{len(first.Payload), 64 << 20, len(next.Payload)})
}

func TestFanoutSpoolReschedules64MiBBodyWithStateDelta(t *testing.T) {
	root := filepath.Join(t.TempDir(), "fanout")
	spool, err := openFanoutSpoolWithBudget(root, SegmentSizeLimit, FanoutSpoolDiskBudget)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	record := FanoutRecord{FanoutID: "large-retry", Protocol: "grpc", Body: make([]byte, 64<<20)}
	if err := spool.Append(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	record.Attempt = 1
	record.NextAttempt = time.Unix(10, 0).UTC()
	if err := spool.Reschedule(context.Background(), record); err != nil {
		t.Fatalf("64MiB retry state was not lightweight: %v", err)
	}
	if got := replayFanoutAttempt(t, spool, record.FanoutID); got != 1 {
		t.Fatalf("64MiB retry attempt = %d, want 1", got)
	}
}

func TestOversizedSegmentCRCQuarantinesOnlyItsRecord(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	createCorruptOversizedFixture(t, root)
	restarted, err := openCaptureSpool(root, 512)
	if err != nil {
		t.Fatal(err)
	}
	sequences := replayCaptureSequences(t, restarted)
	if len(sequences) != 1 || sequences[0] != 2 {
		t.Fatalf("replayed sequences = %v, want [2]", sequences)
	}
	if got := restarted.QuarantinedTails(); len(got) != 1 || got[0].Cause != ErrChecksum.Error() {
		t.Fatalf("quarantined tails = %#v", got)
	}
}

func createCorruptOversizedFixture(t *testing.T, root string) {
	t.Helper()
	spool, err := openCaptureSpool(root, 512)
	if err != nil {
		t.Fatal(err)
	}
	large := testEnvelope("p", 1)
	large.Payload = make([]byte, 800)
	if err := spool.SubmitDurable(context.Background(), large); err != nil {
		t.Fatalf("scaled oversized envelope rejected: %v", err)
	}
	if err := spool.SubmitDurable(context.Background(), testEnvelope("p", 2)); err != nil {
		t.Fatal(err)
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	segments := walSegments(t, root)
	if len(segments) != 2 {
		t.Fatalf("segments = %v, want 2", segments)
	}
	corruptLastByte(t, segments[0])
}

func replayCaptureSequences(t *testing.T, spool *CaptureSpool) []uint64 {
	t.Helper()
	var sequences []uint64
	if err := spool.Replay(context.Background(), func(_ context.Context, envelope CaptureEnvelope) error {
		sequences = append(sequences, envelope.Sequence)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return sequences
}

func walSegments(t *testing.T, root string) []string {
	t.Helper()
	segments, err := filepath.Glob(filepath.Join(root, "*.wal"))
	if err != nil {
		t.Fatal(err)
	}
	return segments
}

func assertSegmentSize(t *testing.T, path string, limit int64, wantOrdinary bool) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if gotOrdinary := info.Size() <= limit; gotOrdinary != wantOrdinary {
		t.Fatalf("segment %s size = %d, ordinary=%t want %t", path, info.Size(), gotOrdinary, wantOrdinary)
	}
}

func assertRestartedPayloads(t *testing.T, root string, want []int) {
	t.Helper()
	restarted, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	var got []int
	if err := restarted.Replay(context.Background(), func(_ context.Context, envelope CaptureEnvelope) error {
		got = append(got, len(envelope.Payload))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("restarted payload sizes = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("restarted payload sizes = %v, want %v", got, want)
		}
	}
}
