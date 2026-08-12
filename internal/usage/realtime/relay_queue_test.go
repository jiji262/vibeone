package realtime

import (
	"context"
	"errors"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type countingDurableSink struct{ calls atomic.Int64 }

func (sink *countingDurableSink) SubmitDurable(context.Context, CaptureEnvelope) error {
	sink.calls.Add(1)
	return nil
}

func TestRelayTrySubmitNeverTouchesDiskOrBlocks(t *testing.T) {
	queue := NewRelayQueue(1024)
	sink := &countingDurableSink{}
	for sequence := uint64(1); sequence <= 1024; sequence++ {
		if !queue.TrySubmit(testEnvelope("p", sequence)) {
			t.Fatalf("queue rejected sequence %d before capacity", sequence)
		}
	}
	started := time.Now()
	if queue.TrySubmit(testEnvelope("p", 1025)) {
		t.Fatal("full queue accepted another envelope")
	}
	if elapsed := time.Since(started); elapsed >= time.Millisecond {
		t.Fatalf("full queue return took %s, want <1ms", elapsed)
	}
	if sink.calls.Load() != 0 {
		t.Fatalf("TrySubmit performed durable work: %d calls", sink.calls.Load())
	}
}

func TestQueueFullAccumulatesIrrecoverableSequenceGap(t *testing.T) {
	queue := NewRelayQueue(1)
	if !queue.TrySubmit(testEnvelope("p", 7)) {
		t.Fatal("first envelope rejected")
	}
	for sequence := uint64(8); sequence <= 10; sequence++ {
		if queue.TrySubmit(testEnvelope("p", sequence)) {
			t.Fatalf("full queue accepted sequence %d", sequence)
		}
	}
	gaps := queue.IrrecoverableGaps()
	if len(gaps) != 1 {
		t.Fatalf("gaps = %#v, want one exact range", gaps)
	}
	gap := gaps[0]
	if gap.ProducerID != "p" || gap.SequenceStart != 8 || gap.SequenceEnd != 10 || gap.Recoverable {
		t.Fatalf("gap = %#v, want producer p irreversible 8..10", gap)
	}
}

func TestSequenceGapTrackerMergesExplicitNonblockingRanges(t *testing.T) {
	var tracker SequenceGapTracker = NewRelayQueue(1)
	tracker.RecordGap(SequenceGap{ProducerID: "p", SourceID: "relay", SequenceStart: 3, SequenceEnd: 4, Exact: true})
	queue := tracker.(*RelayQueue)
	queue.RecordGap(SequenceGap{ProducerID: "p", SourceID: "relay", SequenceStart: 5, SequenceEnd: 5, Exact: true})
	gaps := queue.IrrecoverableGaps()
	if len(gaps) != 1 || gaps[0].SequenceStart != 3 || gaps[0].SequenceEnd != 5 {
		t.Fatalf("explicit gaps = %#v, want merged 3..5", gaps)
	}
}

func TestSequenceGapTrackerAcceptsUnknownLeaseExhaustionRange(t *testing.T) {
	queue := NewRelayQueue(1)
	queue.RecordGap(SequenceGap{ProducerID: "p", SourceID: "relay", Reason: "producer_sequence_lease_exhausted"})
	gaps := queue.IrrecoverableGaps()
	if len(gaps) != 1 || gaps[0].SequenceStart != 0 || gaps[0].SequenceEnd != 0 || gaps[0].Exact {
		t.Fatalf("lease exhaustion gap = %#v, want one inexact 0..0 range", gaps)
	}
}

func TestRelayTrySubmitRejectsMissingIdentity(t *testing.T) {
	queue := NewRelayQueue(1)
	envelope := testEnvelope("p", 1)
	envelope.EnvelopeID = ""
	if queue.TrySubmit(envelope) {
		t.Fatal("queue accepted envelope without exactly-once identity")
	}
	valid := testEnvelope("p", 2)
	if !queue.TrySubmit(valid) {
		t.Fatal("invalid envelope occupied queue capacity")
	}
	gaps := queue.IrrecoverableGaps()
	if len(gaps) != 1 || gaps[0].Reason != "capture_envelope_invalid" {
		t.Fatalf("invalid envelope gap = %#v", gaps)
	}
}

func TestQueueFullConcurrentDropsStillProduceExactRange(t *testing.T) {
	queue := NewRelayQueue(1)
	if !queue.TrySubmit(testEnvelope("p", 1)) {
		t.Fatal("first envelope rejected")
	}
	var wait sync.WaitGroup
	for sequence := uint64(2); sequence <= 100; sequence++ {
		wait.Add(1)
		go func(sequence uint64) {
			defer wait.Done()
			queue.TrySubmit(testEnvelope("p", sequence))
		}(sequence)
	}
	wait.Wait()
	gaps := queue.IrrecoverableGaps()
	if len(gaps) != 1 || gaps[0].SequenceStart != 2 || gaps[0].SequenceEnd != 100 {
		t.Fatalf("concurrent gaps = %#v, want exact range 2..100", gaps)
	}
}

func TestNewOwnedEnvelopeDeepCopiesAllNestedEvidence(t *testing.T) {
	original := testEnvelope("p", 1)
	original.Attributes = map[string]string{"top": "before"}
	original.Headers = http.Header{"X-Test": []string{"before"}}
	original.Payload = []byte("before")
	original.Records = []SemanticRecord{{
		Kind: "span", Attributes: map[string]string{"record": "before"}, OccurredAt: original.OccurredAt,
	}}
	owned := NewOwnedEnvelope(original)
	original.Attributes["top"] = "after"
	original.Headers["X-Test"][0] = "after"
	original.Payload[0] = 'X'
	original.Records[0].Attributes["record"] = "after"
	if owned.Attributes["top"] != "before" || owned.Headers.Get("X-Test") != "before" || string(owned.Payload) != "before" {
		t.Fatalf("owned envelope changed with caller memory: %#v", owned)
	}
	if owned.Records[0].Attributes["record"] != "before" {
		t.Fatalf("owned semantic record changed: %#v", owned.Records[0])
	}
}

func TestNewOwnedEnvelopePreservesKnownEmptyEvidence(t *testing.T) {
	original := testEnvelope("p", 1)
	original.Payload = make([]byte, 0)
	original.Headers = http.Header{"X-Empty": make([]string, 0)}
	original.Records = make([]SemanticRecord, 0)
	owned := NewOwnedEnvelope(original)
	if owned.Payload == nil || owned.Headers["X-Empty"] == nil || owned.Records == nil {
		t.Fatalf("known empty nested evidence became nil: %#v", owned)
	}
}

func TestRelayTrySubmitOwnsCallerMemoryBeforeReturning(t *testing.T) {
	queue := NewRelayQueue(1)
	envelope := testEnvelope("p", 1)
	envelope.Payload = []byte("before")
	envelope.Headers = http.Header{"X-Test": []string{"before"}}
	if !queue.TrySubmit(envelope) {
		t.Fatal("valid envelope rejected")
	}
	envelope.Payload[0] = 'X'
	envelope.Headers["X-Test"][0] = "after"
	got, err := queue.Receive(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Payload) != "before" || got.Headers.Get("X-Test") != "before" {
		t.Fatalf("queue retained caller-owned memory: payload=%q headers=%v", got.Payload, got.Headers)
	}
}

type scriptedDurableSink struct {
	mu       sync.Mutex
	failures int
	failure  error
	warning  error
	stored   []uint64
}

func (sink *scriptedDurableSink) WatermarkError() error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	err := sink.warning
	sink.warning = nil
	return err
}

func (sink *scriptedDurableSink) SubmitDurable(_ context.Context, envelope CaptureEnvelope) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.failures > 0 {
		sink.failures--
		if sink.failure != nil {
			return sink.failure
		}
		return errors.New("disk temporarily unavailable")
	}
	sink.stored = append(sink.stored, envelope.Sequence)
	return nil
}

func TestRunRelayWorkerRetriesTransientFailureWithoutExiting(t *testing.T) {
	queue := NewRelayQueue(2)
	queue.TrySubmit(testEnvelope("p", 1))
	sink := &scriptedDurableSink{failures: 2}
	health := NewRelayWorkerHealth()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunRelayWorkerWithOptions(ctx, RelayWorkerOptions{
			Queue: queue, Sink: sink, InitialBackoff: time.Millisecond, MaxBackoff: 2 * time.Millisecond, Health: health,
		})
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		sink.mu.Lock()
		stored := len(sink.stored)
		sink.mu.Unlock()
		if stored == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	snapshot := health.Snapshot()
	if snapshot.RetryCount != 2 || len(snapshot.Gaps) != 0 {
		t.Fatalf("worker health = %#v, want two retries and no gap", snapshot)
	}
}

func TestRunRelayWorkerRecordsPermanentFailureAndContinues(t *testing.T) {
	queue := NewRelayQueue(2)
	queue.TrySubmit(testEnvelope("p", 7))
	queue.TrySubmit(testEnvelope("p", 8))
	sink := &scriptedDurableSink{failures: 1, failure: os.ErrPermission}
	health := NewRelayWorkerHealth()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunRelayWorkerWithOptions(ctx, RelayWorkerOptions{Queue: queue, Sink: sink, Health: health})
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		sink.mu.Lock()
		stored := len(sink.stored)
		sink.mu.Unlock()
		if len(health.Snapshot().Gaps) != 0 && stored == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	snapshot := health.Snapshot()
	if len(snapshot.Gaps) != 1 || snapshot.Gaps[0].SequenceStart != 7 || !snapshot.Gaps[0].Exact {
		t.Fatalf("permanent failure health = %#v", snapshot)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.stored) != 1 || sink.stored[0] != 8 {
		t.Fatalf("worker stopped after permanent error, stored = %v", sink.stored)
	}
}

func TestRunRelayWorkerDoesNotReportGapAfterDurableWatermarkFailure(t *testing.T) {
	queue := NewRelayQueue(2)
	queue.TrySubmit(testEnvelope("p", 7))
	queue.TrySubmit(testEnvelope("p", 8))
	sink := &scriptedDurableSink{warning: os.ErrPermission}
	health := NewRelayWorkerHealth()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunRelayWorkerWithOptions(ctx, RelayWorkerOptions{Queue: queue, Sink: sink, Health: health})
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		sink.mu.Lock()
		stored := len(sink.stored)
		sink.mu.Unlock()
		if stored >= 1 && health.Snapshot().LastError != "" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	snapshot := health.Snapshot()
	if len(snapshot.Gaps) != 0 || snapshot.LastError == "" {
		t.Fatalf("durable watermark failure health = %#v", snapshot)
	}
}
