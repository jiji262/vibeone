package realtime

import (
	"context"
	"errors"
	"testing"
)

func TestRelayQueueCloseDrainsAcceptedEnvelopesAndRejectsNewOnes(t *testing.T) {
	queue := NewRelayQueue(2)
	if !queue.TrySubmit(testEnvelope("p", 1)) || !queue.TrySubmit(testEnvelope("p", 2)) {
		t.Fatal("queue rejected accepted envelopes")
	}
	queue.Close()
	if queue.TrySubmit(testEnvelope("p", 3)) {
		t.Fatal("closed queue accepted envelope")
	}
	for sequence := uint64(1); sequence <= 2; sequence++ {
		envelope, err := queue.Receive(context.Background())
		if err != nil || envelope.Sequence != sequence {
			t.Fatalf("Receive() = %#v, %v", envelope, err)
		}
		queue.Complete(envelope)
	}
	if _, err := queue.Receive(context.Background()); !errors.Is(err, ErrRelayQueueClosed) {
		t.Fatalf("Receive() after drain error = %v", err)
	}
	if queue.PendingCount() != 0 {
		t.Fatalf("pending = %d", queue.PendingCount())
	}
	gaps := queue.IrrecoverableGaps()
	if len(gaps) != 1 || gaps[0].SequenceStart != 3 || gaps[0].Reason != "relay_queue_closed" {
		t.Fatalf("close gaps = %#v", gaps)
	}
}

func TestRelayQueueRecordPendingGapsIncludesWorkerEnvelope(t *testing.T) {
	queue := NewRelayQueue(2)
	queue.TrySubmit(testEnvelope("p", 4))
	queue.TrySubmit(testEnvelope("p", 5))
	inFlight, err := queue.Receive(context.Background())
	if err != nil || inFlight.Sequence != 4 {
		t.Fatalf("Receive() = %#v, %v", inFlight, err)
	}
	queue.Close()
	queue.RecordPendingGaps("relay_shutdown_deadline")
	gaps := queue.IrrecoverableGaps()
	if len(gaps) != 2 || gaps[0].SequenceStart != 4 || gaps[0].Exact || gaps[1].SequenceStart != 5 || !gaps[1].Exact {
		t.Fatalf("pending gaps = %#v", gaps)
	}
	if queue.PendingCount() != 0 {
		t.Fatalf("pending = %d", queue.PendingCount())
	}
}
