package realtime

import (
	"context"
	"sync/atomic"
	"testing"
)

func TestZeroRelayQueueFailsOpen(t *testing.T) {
	var queue RelayQueue
	if queue.Ready() || queue.TrySubmit(testEnvelope("p", 1)) {
		t.Fatal("zero relay queue reported ready or accepted an envelope")
	}
	queue.RecordGap(SequenceGap{ProducerID: "p", SequenceStart: 1, SequenceEnd: 1})
	if gaps := queue.IrrecoverableGaps(); len(gaps) != 0 {
		t.Fatalf("zero relay queue stored gaps: %#v", gaps)
	}
}

func TestRelayWorkerRejectsZeroQueue(t *testing.T) {
	queue := &RelayQueue{}
	err := RunRelayWorkerWithOptions(context.Background(), RelayWorkerOptions{
		Queue: queue, Sink: &countingDurableSink{},
	})
	if err == nil {
		t.Fatal("relay worker accepted an uninitialized queue")
	}
}

func TestRelaySubmitFactoryDoesNotBuildWhenFull(t *testing.T) {
	queue := NewRelayQueue(1)
	if !queue.TrySubmit(testEnvelope("p", 1)) {
		t.Fatal("initial envelope rejected")
	}
	var builds atomic.Int64
	if queue.TrySubmitFactory(testEnvelope("p", 2), func() CaptureEnvelope {
		builds.Add(1)
		return testEnvelope("p", 2)
	}) {
		t.Fatal("full queue accepted factory envelope")
	}
	if builds.Load() != 0 {
		t.Fatalf("full queue invoked expensive builder %d times", builds.Load())
	}
}

func TestRelaySubmitFactoryBuildsOnceAndCommitsOwnedEnvelope(t *testing.T) {
	queue := NewRelayQueue(1)
	metadata := testEnvelope("p", 1)
	var builds atomic.Int64
	if !queue.TrySubmitFactory(metadata, func() CaptureEnvelope {
		builds.Add(1)
		owned := metadata
		owned.Payload = []byte("owned")
		return owned
	}) {
		t.Fatal("ready queue rejected factory envelope")
	}
	got, err := queue.Receive(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if builds.Load() != 1 || string(got.Payload) != "owned" {
		t.Fatalf("factory builds/payload = %d/%q", builds.Load(), got.Payload)
	}
}

func TestRelaySubmitFactoryReleasesSlotAfterPanicOrInvalidBuild(t *testing.T) {
	queue := NewRelayQueue(1)
	metadata := testEnvelope("p", 1)
	if queue.TrySubmitFactory(metadata, func() CaptureEnvelope { panic("builder failed") }) {
		t.Fatal("panicking builder was accepted")
	}
	if queue.TrySubmitFactory(metadata, func() CaptureEnvelope { return CaptureEnvelope{} }) {
		t.Fatal("invalid builder result was accepted")
	}
	if !queue.TrySubmit(testEnvelope("p", 2)) {
		t.Fatal("failed factory did not release queue reservation")
	}
}
