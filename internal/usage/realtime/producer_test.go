package realtime

import (
	"bytes"
	"context"
	"math"
	"os"
	"sync"
	"testing"

	"cursor/internal/appdata"
)

func TestProducerLeaseNeverReservesBeyondSQLiteSequenceRange(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sequencer, err := OpenProducerSequencer("relay", uint64(math.MaxInt64))
	if err != nil {
		t.Fatal(err)
	}
	if got := sequencer.ReservedHighWatermark(); got != uint64(math.MaxInt64) {
		t.Fatalf("reserved high = %d, want MaxInt64", got)
	}
	if err := sequencer.ExtendLease(); err == nil {
		t.Fatal("producer extended its lease beyond MaxInt64")
	}
	t.Setenv("HOME", t.TempDir())
	if _, err := OpenProducerSequencer("relay", uint64(math.MaxInt64)+1); err == nil {
		t.Fatal("producer accepted an initial lease beyond MaxInt64")
	}
}

func TestProducerSequenceLeaseSurvivesRestart(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	first, err := OpenProducerSequencer("relay", 8)
	if err != nil {
		t.Fatal(err)
	}
	producerID := first.ProducerID()
	if producerID == "" {
		t.Fatal("producer ID must be durable UUID")
	}
	if got := first.NextSequence(); got != 1 {
		t.Fatalf("first sequence = %d, want 1", got)
	}
	high := first.ReservedHighWatermark()
	restarted, err := OpenProducerSequencer("relay", 8)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.ProducerID() != producerID {
		t.Fatalf("producer ID changed across restart: %q != %q", restarted.ProducerID(), producerID)
	}
	if got := restarted.NextSequence(); got <= high {
		t.Fatalf("restart sequence = %d, want beyond reserved high watermark %d", got, high)
	}
}

func TestProducerStatePersistsNamedDualWatermarks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := OpenProducerSequencer("relay", 8); err != nil {
		t.Fatal(err)
	}
	path, err := appdata.UsageProducerStatePath("relay")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range [][]byte{[]byte(`"reserved_high"`), []byte(`"durably_spooled"`)} {
		if !bytes.Contains(data, field) {
			t.Fatalf("producer state %s lacks field %s", data, field)
		}
	}
}

func TestProducerSequenceLeaseDoesNotSkipAfterExtension(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sequencer, err := OpenProducerSequencer("relay", 2)
	if err != nil {
		t.Fatal(err)
	}
	if first, second := sequencer.NextSequence(), sequencer.NextSequence(); first != 1 || second != 2 {
		t.Fatalf("initial lease = %d,%d, want 1,2", first, second)
	}
	if got := sequencer.NextSequence(); got != 0 {
		t.Fatalf("exhausted lease returned %d, want 0", got)
	}
	if err := sequencer.ExtendLease(); err != nil {
		t.Fatal(err)
	}
	if got := sequencer.NextSequence(); got != 3 {
		t.Fatalf("extended lease started at %d, want 3", got)
	}
}

func TestProducerSequenceLeaseConcurrentOpenReservesDisjointRanges(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const workers = 8
	start := make(chan struct{})
	results := make(chan *ProducerSequencer, workers)
	errors := make(chan error, workers)
	var wait sync.WaitGroup
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			sequencer, err := OpenProducerSequencer("relay", 2)
			if err != nil {
				errors <- err
				return
			}
			results <- sequencer
		}()
	}
	close(start)
	wait.Wait()
	close(results)
	close(errors)
	for err := range errors {
		t.Fatal(err)
	}
	seen := make(map[uint64]bool, workers)
	producerID := ""
	for sequencer := range results {
		if producerID == "" {
			producerID = sequencer.ProducerID()
		}
		if sequencer.ProducerID() != producerID {
			t.Fatalf("concurrent open created producer IDs %q and %q", producerID, sequencer.ProducerID())
		}
		sequence := sequencer.NextSequence()
		if sequence == 0 || seen[sequence] {
			t.Fatalf("concurrent lease produced duplicate/zero sequence %d", sequence)
		}
		seen[sequence] = true
	}
}

func TestProducerSequenceLeaseExtensionUsesPersistedHighWatermark(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	first, err := OpenProducerSequencer("relay", 2)
	if err != nil {
		t.Fatal(err)
	}
	second, err := OpenProducerSequencer("relay", 2)
	if err != nil {
		t.Fatal(err)
	}
	if first.NextSequence() != 1 || first.NextSequence() != 2 || second.NextSequence() != 3 {
		t.Fatal("initial leases were not disjoint")
	}
	if err := first.ExtendLease(); err != nil {
		t.Fatal(err)
	}
	if got := first.NextSequence(); got != 5 {
		t.Fatalf("extended lease started at %d, want persisted high watermark + 1 = 5", got)
	}
}

func TestProducerRestartReportsPotentialLossBeyondDurablySpooledWatermark(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sequencer, err := OpenProducerSequencer("relay", 4)
	if err != nil {
		t.Fatal(err)
	}
	envelope := testEnvelope(sequencer.ProducerID(), sequencer.NextSequence())
	spool, err := OpenCaptureSpool()
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.SubmitDurable(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if got := sequencer.DurablySpooledHighWatermark(); got != 1 {
		t.Fatalf("durably spooled watermark = %d, want 1", got)
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := OpenProducerSequencer("relay", 4)
	if err != nil {
		t.Fatal(err)
	}
	loss := restarted.RestartPotentialLoss()
	if loss == nil || loss.SequenceStart != 2 || loss.SequenceEnd != 4 || loss.Exact || loss.Reason != "potential-crash-loss" {
		t.Fatalf("restart potential loss = %#v, want inexact 2..4 potential-crash-loss", loss)
	}
}

func TestProducerRestartKeepsPotentialLossVisibleAfterNewLeaseFsync(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	first, err := OpenProducerSequencer("relay", 4)
	if err != nil {
		t.Fatal(err)
	}
	spool, err := OpenCaptureSpool()
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.SubmitDurable(context.Background(), testEnvelope(first.ProducerID(), first.NextSequence())); err != nil {
		t.Fatal(err)
	}
	restarted, err := OpenProducerSequencer("relay", 4)
	if err != nil {
		t.Fatal(err)
	}
	sequence := restarted.NextSequence()
	if sequence != 5 {
		t.Fatalf("restart sequence = %d, want 5", sequence)
	}
	if err := spool.SubmitDurable(context.Background(), testEnvelope(restarted.ProducerID(), sequence)); err != nil {
		t.Fatalf("advance after reported potential loss: %v", err)
	}
	if got := restarted.DurablySpooledHighWatermark(); got != 1 {
		t.Fatalf("restart durable watermark skipped potential loss: %d", got)
	}
	again, err := OpenProducerSequencer("relay", 4)
	if err != nil {
		t.Fatal(err)
	}
	loss := again.RestartPotentialLoss()
	if loss == nil || loss.SequenceStart != 2 || loss.SequenceEnd != 8 || loss.Exact {
		t.Fatalf("next restart potential loss = %#v, want inexact 2..8", loss)
	}
}

func TestProducerDurableWatermarkAdvancesAcrossOutOfOrderFsync(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sequencer, err := OpenProducerSequencer("otel", 4)
	if err != nil {
		t.Fatal(err)
	}
	first := sequencer.NextSequence()
	second := sequencer.NextSequence()
	spool, err := OpenCaptureSpool()
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.SubmitDurable(context.Background(), testEnvelope(sequencer.ProducerID(), second)); err != nil {
		t.Fatalf("out-of-order durable submit failed: %v", err)
	}
	if got := sequencer.DurablySpooledHighWatermark(); got != 0 {
		t.Fatalf("durable watermark skipped missing sequence: %d", got)
	}
	if err := spool.SubmitDurable(context.Background(), testEnvelope(sequencer.ProducerID(), first)); err != nil {
		t.Fatal(err)
	}
	if got := sequencer.DurablySpooledHighWatermark(); got != second {
		t.Fatalf("durable watermark = %d, want %d after gap filled", got, second)
	}
}
