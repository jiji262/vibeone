package otel

import (
	"context"
	"errors"
	"testing"
	"time"

	"cursor/internal/usage/realtime"
)

func TestBoundedEncodingReturnsWhenSlowEncoderContextIsCanceled(t *testing.T) {
	planner := &FanoutPlanner{encodeSlots: make(chan struct{}, 1)}
	entered := make(chan struct{})
	release := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := planner.runBoundedEncode(ctx, func() (fanoutEncodedPlan, error) {
			close(entered)
			<-release
			return fanoutEncodedPlan{}, nil
		})
		done <- err
	}()
	<-entered
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("slow encoder cancellation = %v", err)
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("slow encoder exceeded cancellation bound")
	}
	close(release)
}

func TestExpiredEncodingContextNeverAppends(t *testing.T) {
	destination := mustDestination(t, DestinationConfig{
		Protocol: "http", Endpoint: "https://collector.example/v1/logs", ContentType: "application/json",
	})
	appender := &recordingFanoutAppender{}
	planner := NewFanoutPlanner(snapshotWithDestination(t, SignalLogs, destination), appender, FanoutPlannerOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := planner.AppendGRPC(ctx, SignalLogs,
		realtime.CaptureEnvelope{EnvelopeID: "expired"}, logRequest())
	if !errors.Is(err, context.Canceled) || len(appender.records) != 0 {
		t.Fatalf("expired encoding appended: err=%v records=%d", err, len(appender.records))
	}
}
