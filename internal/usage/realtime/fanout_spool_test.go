package realtime

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestFanoutSpoolPersistsRetryAndRequiresExplicitAck(t *testing.T) {
	root := filepath.Join(t.TempDir(), "fanout")
	spool, err := openFanoutSpool(root, SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	record := FanoutRecord{
		FanoutID: "fanout-1", Signal: "traces", DestinationID: "upstream",
		Endpoint: "https://collector.example/v1/traces", Protocol: "http/protobuf",
		GRPCCompressor: "gzip", Body: []byte("payload"), NextAttempt: time.Unix(1, 0).UTC(),
	}
	if err := spool.Append(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	if err := spool.Replay(context.Background(), func(context.Context, FanoutRecord) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := replayFanoutCount(t, spool); got != 1 {
		t.Fatalf("callback success implicitly acked record, count = %d", got)
	}
	record.Attempt = 2
	record.NextAttempt = time.Unix(10, 0).UTC()
	if err := spool.Reschedule(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	var replayed FanoutRecord
	if err := spool.Replay(context.Background(), func(_ context.Context, got FanoutRecord) error {
		replayed = got
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if replayed.Attempt != 2 || replayed.GRPCCompressor != "gzip" || !replayed.NextAttempt.Equal(record.NextAttempt) {
		t.Fatalf("replayed retry = %#v", replayed)
	}
	if err := spool.Ack(record.FanoutID); err != nil {
		t.Fatal(err)
	}
	if got := replayFanoutCount(t, spool); got != 0 {
		t.Fatalf("acked fanout replayed %d times", got)
	}
}

func TestFanoutSpoolPreservesKnownEmptyBody(t *testing.T) {
	spool, err := openFanoutSpool(t.TempDir(), SegmentSizeLimit)
	if err != nil {
		t.Fatal(err)
	}
	record := FanoutRecord{FanoutID: "empty", Protocol: "grpc", Body: make([]byte, 0)}
	if err := spool.Append(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	if err := spool.Replay(context.Background(), func(_ context.Context, got FanoutRecord) error {
		if got.Body == nil {
			t.Fatal("known empty fanout body became nil during WAL replay")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func replayFanoutCount(t *testing.T, spool *FanoutSpool) int {
	t.Helper()
	count := 0
	if err := spool.Replay(context.Background(), func(context.Context, FanoutRecord) error {
		count++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return count
}
