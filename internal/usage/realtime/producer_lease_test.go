package realtime

import (
	"errors"
	"sync"
	"testing"
)

func TestProducerRelayLeasesNeverReturnTheSameRange(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sequencer, err := OpenProducerSequencer("relay", 2)
	if err != nil {
		t.Fatal(err)
	}
	first, err := sequencer.RelayLease()
	if err != nil {
		t.Fatal(err)
	}
	second, err := sequencer.RelayLease()
	if err != nil {
		t.Fatal(err)
	}
	if first.ProducerID != sequencer.ProducerID() || first.Start != 1 || first.End != 2 {
		t.Fatalf("first relay lease = %#v", first)
	}
	if second.ProducerID != first.ProducerID || second.Start != 3 || second.End != 4 {
		t.Fatalf("second relay lease overlaps first: %#v / %#v", first, second)
	}
}

func TestProducerReportsOutOfOrderDurableWindowOverflow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sequencer, err := OpenProducerSequencer("otel", maxOutOfOrderDurable+2)
	if err != nil {
		t.Fatal(err)
	}
	err = sequencer.MarkDurablySpooled(maxOutOfOrderDurable + 2)
	if !errors.Is(err, ErrDurableSequenceWindowExceeded) {
		t.Fatalf("far-ahead durable sequence error = %v", err)
	}
}

func TestProducerRelayLeaseReservationSurvivesRestart(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	first, err := OpenProducerSequencer("relay", 4)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := first.RelayLease()
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := OpenProducerSequencer("relay", 4)
	if err != nil {
		t.Fatal(err)
	}
	afterRestart, err := restarted.RelayLease()
	if err != nil {
		t.Fatal(err)
	}
	if afterRestart.Start <= lease.End || afterRestart.Start != 5 || afterRestart.End != 8 {
		t.Fatalf("restart lease = %#v after %#v", afterRestart, lease)
	}
}

func TestConcurrentProducerRelayLeasesAreDisjoint(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sequencer, err := OpenProducerSequencer("relay", 2)
	if err != nil {
		t.Fatal(err)
	}
	leases := make(chan RelaySequenceLease, 2)
	var wait sync.WaitGroup
	for range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			lease, leaseErr := sequencer.RelayLease()
			if leaseErr != nil {
				t.Errorf("RelayLease: %v", leaseErr)
				return
			}
			leases <- lease
		}()
	}
	wait.Wait()
	close(leases)
	first, second := <-leases, <-leases
	if first.Start > second.Start {
		first, second = second, first
	}
	if first.End >= second.Start {
		t.Fatalf("concurrent leases overlap: %#v / %#v", first, second)
	}
}

func TestProducerOutOfOrderDurableTrackingIsBounded(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sequencer, err := OpenProducerSequencer("otel", maxOutOfOrderDurable+8)
	if err != nil {
		t.Fatal(err)
	}
	for sequence := uint64(2); sequence <= maxOutOfOrderDurable+8; sequence++ {
		err := sequencer.MarkDurablySpooled(sequence)
		if err != nil && !errors.Is(err, ErrDurableSequenceWindowExceeded) {
			t.Fatal(err)
		}
	}
	if got := len(sequencer.durableSeen); got > int(maxOutOfOrderDurable) {
		t.Fatalf("out-of-order durable tracking grew to %d", got)
	}
}
