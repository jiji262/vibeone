package realtime

import (
	"context"
	"path/filepath"
	"testing"

	"cursor/internal/appdata"
)

func TestCaptureSpoolReturnsSuccessAfterWALFsyncWhenWatermarkFails(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sequencer, err := OpenProducerSequencer("relay", 2)
	if err != nil {
		t.Fatal(err)
	}
	sequencer.statePath = filepath.Join(appdata.UsageDataRootPath(), "missing", "relay.json")
	defer producerSequencers.Delete(sequencer.ProducerID())
	spool, err := OpenCaptureSpool()
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	envelope := testEnvelope(sequencer.ProducerID(), sequencer.NextSequence())
	if err := spool.SubmitDurable(context.Background(), envelope); err != nil {
		t.Fatalf("durably synced envelope returned failure: %v", err)
	}
}

func TestCaptureSpoolExposesWatermarkFailureForHealth(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sequencer, err := OpenProducerSequencer("relay", 2)
	if err != nil {
		t.Fatal(err)
	}
	sequencer.statePath = filepath.Join(appdata.UsageDataRootPath(), "missing", "relay.json")
	defer producerSequencers.Delete(sequencer.ProducerID())
	spool, err := OpenCaptureSpool()
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	envelope := testEnvelope(sequencer.ProducerID(), sequencer.NextSequence())
	_ = spool.SubmitDurable(context.Background(), envelope)
	if spool.WatermarkError() == nil {
		t.Fatal("watermark failure was not exposed to health reporting")
	}
}
