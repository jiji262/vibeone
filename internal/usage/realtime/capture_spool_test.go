package realtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/appdata"
)

func TestCaptureAndFanoutUseDifferentSchemasAndRoots(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if appdata.UsageCaptureSpoolRootPath() == appdata.UsageFanoutSpoolRootPath() {
		t.Fatal("capture and fanout roots must differ")
	}
	capture, err := OpenCaptureSpool()
	if err != nil {
		t.Fatal(err)
	}
	if err := capture.SubmitDurable(context.Background(), testEnvelope("p", 1)); err != nil {
		t.Fatal(err)
	}
	if err := capture.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = openFanoutSpool(appdata.UsageCaptureSpoolRootPath(), SegmentSizeLimit)
	if !errors.Is(err, ErrSchemaMismatch) {
		t.Fatalf("fanout opened capture schema: %v", err)
	}
}

func TestProductionSpoolConstructorsRejectRootOverride(t *testing.T) {
	root := t.TempDir()
	if _, err := OpenCaptureSpool(root); !errors.Is(err, ErrProductionRootOverride) {
		t.Fatalf("capture root override error = %v", err)
	}
	if _, err := OpenFanoutSpool(root); !errors.Is(err, ErrProductionRootOverride) {
		t.Fatalf("fanout root override error = %v", err)
	}
}

func TestProductionSpoolRejectsSymlinkedUsageRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dataRoot := filepath.Join(home, ".cursorhub", "data")
	if err := os.MkdirAll(dataRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dataRoot, "usage")); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenCaptureSpool(); err == nil {
		t.Fatal("production spool followed symlinked usage root")
	}
}

func TestCaptureSpoolCRCQuarantinesOnlyCorruptTail(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	for sequence := uint64(1); sequence <= 2; sequence++ {
		if err := spool.SubmitDurable(context.Background(), testEnvelope("p", sequence)); err != nil {
			t.Fatal(err)
		}
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	segments, err := filepath.Glob(filepath.Join(root, "*.wal"))
	if err != nil || len(segments) != 1 {
		t.Fatalf("segments = %v, err = %v", segments, err)
	}
	corruptLastByte(t, segments[0])
	recovered, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	var sequences []uint64
	if err := recovered.Replay(context.Background(), func(_ context.Context, envelope CaptureEnvelope) error {
		sequences = append(sequences, envelope.Sequence)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(sequences) != 1 || sequences[0] != 1 {
		t.Fatalf("replayed sequences = %v, want intact prefix [1]", sequences)
	}
	if len(recovered.QuarantinedTails()) != 1 {
		t.Fatalf("quarantined tails = %#v, want one", recovered.QuarantinedTails())
	}
}

func TestCaptureSpoolReplayAckAndPendingDedupe(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	envelope := testEnvelope("p", 42)
	spool, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.SubmitDurable(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if err := spool.SubmitDurable(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if got := replayCaptureCount(t, spool); got != 1 {
		t.Fatalf("pending duplicates replayed %d times, want 1", got)
	}
	if err := spool.AckEnvelope(envelope); err != nil {
		t.Fatal(err)
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if got := replayCaptureCount(t, restarted); got != 0 {
		t.Fatalf("acked envelope replayed after restart %d times", got)
	}
}

func TestCaptureSpoolDedupesAcrossProcessInstances(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	first, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	second, err := openCaptureSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	defer second.Close()
	envelope := testEnvelope("p", 43)
	if err := first.SubmitDurable(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if err := second.SubmitDurable(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if got := replayCaptureCount(t, first); got != 1 {
		t.Fatalf("cross-process duplicate replayed %d times, want 1", got)
	}
}

func TestCaptureSpoolReplayPreservesKnownEmptyPayload(t *testing.T) {
	spool, err := openCaptureSpool(t.TempDir(), SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	envelope := testEnvelope("p", 1)
	envelope.Payload = make([]byte, 0)
	if err := spool.SubmitDurable(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if err := spool.Replay(context.Background(), func(_ context.Context, got CaptureEnvelope) error {
		if got.Payload == nil {
			t.Fatal("known empty payload became nil during WAL replay")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCaptureAndFanoutAckUnknownRequireExplicitIdempotency(t *testing.T) {
	capture, err := openCaptureSpool(filepath.Join(t.TempDir(), "capture"), SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	if err := capture.Ack("missing", 1, "missing"); !errors.Is(err, ErrRecordNotFound) {
		t.Fatalf("capture unknown ack = %v, want ErrRecordNotFound", err)
	}
	fanout, err := openFanoutSpool(filepath.Join(t.TempDir(), "fanout"), SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	if err := fanout.Ack("missing"); !errors.Is(err, ErrRecordNotFound) {
		t.Fatalf("fanout unknown ack = %v, want ErrRecordNotFound", err)
	}
}

func TestCaptureSpoolRejectsRecordLargerThanOversizedSegment(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, 512)
	if err != nil {
		t.Fatal(err)
	}
	envelope := testEnvelope("p", 1)
	envelope.Payload = make([]byte, 4096)
	if err := spool.SubmitDurable(context.Background(), envelope); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("oversize submit error = %v, want ErrRecordTooLarge", err)
	}
	segments, _ := filepath.Glob(filepath.Join(root, "*.wal"))
	for _, segment := range segments {
		info, statErr := os.Stat(segment)
		if statErr != nil || info.Size() > 512 {
			t.Fatalf("oversize segment %s size=%d err=%v", segment, info.Size(), statErr)
		}
	}
}

func TestCaptureSpoolReplayAllowsCommitThenAckInsideConsumer(t *testing.T) {
	spool, err := openCaptureSpool(filepath.Join(t.TempDir(), "capture"), SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	envelope := testEnvelope("p", 1)
	if err := spool.SubmitDurable(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- spool.Replay(context.Background(), func(_ context.Context, got CaptureEnvelope) error {
			return spool.AckEnvelope(got)
		})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Replay held the WAL lock while consumer acknowledged")
	}
}

func TestCaptureSpoolRotatesAtConfiguredBoundary(t *testing.T) {
	root := filepath.Join(t.TempDir(), "capture")
	spool, err := openCaptureSpool(root, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for sequence := uint64(1); sequence <= 3; sequence++ {
		envelope := testEnvelope("p", sequence)
		envelope.Payload = make([]byte, 600)
		if err := spool.SubmitDurable(context.Background(), envelope); err != nil {
			t.Fatal(err)
		}
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	segments, _ := filepath.Glob(filepath.Join(root, "*.wal"))
	if len(segments) < 2 {
		t.Fatalf("segments = %v, want rotation", segments)
	}
	for _, segment := range segments {
		info, statErr := os.Stat(segment)
		if statErr != nil || info.Size() > 2048 {
			t.Fatalf("rotated segment %s size=%d err=%v", segment, info.Size(), statErr)
		}
	}
	if SegmentSizeLimit != 16<<20 {
		t.Fatalf("production segment limit = %d, want 16MiB", SegmentSizeLimit)
	}
}

func replayCaptureCount(t *testing.T, spool *CaptureSpool) int {
	t.Helper()
	count := 0
	if err := spool.Replay(context.Background(), func(context.Context, CaptureEnvelope) error {
		count++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return count
}

func corruptLastByte(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 0xff
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
