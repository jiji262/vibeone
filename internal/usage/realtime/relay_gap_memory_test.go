package realtime

import "testing"

func TestRelayQueueCoalescesSequentialDropsWithoutSnapshot(t *testing.T) {
	queue := NewRelayQueue(1)
	if !queue.TrySubmit(testEnvelope("producer", 1)) {
		t.Fatal("failed to fill relay queue")
	}
	for sequence := uint64(2); sequence <= 10_001; sequence++ {
		if queue.TrySubmit(testEnvelope("producer", sequence)) {
			t.Fatalf("full queue accepted sequence %d", sequence)
		}
	}
	nodes := 0
	for node := queue.gaps.Load(); node != nil; node = node.next.Load() {
		nodes++
	}
	if nodes != 1 {
		t.Fatalf("sequential drops retained %d gap nodes, want 1", nodes)
	}
	gaps := queue.IrrecoverableGaps()
	if len(gaps) != 1 || gaps[0].SequenceStart != 2 || gaps[0].SequenceEnd != 10_001 {
		t.Fatalf("coalesced gaps = %#v", gaps)
	}
}
