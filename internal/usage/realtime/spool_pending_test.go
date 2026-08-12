package realtime

import (
	"context"
	"path/filepath"
	"testing"
)

func TestCapturePendingCountRefreshesAcrossProcessInstances(t *testing.T) {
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
	envelope := testEnvelope("producer", 1)
	if err := first.SubmitDurable(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if got, err := second.PendingCount(); err != nil || got != 1 {
		t.Fatalf("second capture count = %d, err = %v", got, err)
	}
	if err := second.AckEnvelope(envelope); err != nil {
		t.Fatal(err)
	}
	if got, err := first.PendingCount(); err != nil || got != 0 {
		t.Fatalf("first capture count after remote ack = %d, err = %v", got, err)
	}
}

func TestFanoutPendingAndDedupeRefreshAcrossProcessInstances(t *testing.T) {
	root := filepath.Join(t.TempDir(), "fanout")
	first, err := openFanoutSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	second, err := openFanoutSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	defer second.Close()
	record := FanoutRecord{FanoutID: "fanout-1", Protocol: "grpc", Body: []byte("body")}
	if err := first.Append(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	if err := second.Append(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	if got, err := second.PendingCount(); err != nil || got != 1 {
		t.Fatalf("fanout count = %d, err = %v", got, err)
	}
	if got := replayFanoutCount(t, first); got != 1 {
		t.Fatalf("cross-process fanout duplicate replayed %d times", got)
	}
}
