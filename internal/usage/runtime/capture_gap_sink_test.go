package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
)

func TestCaptureGapSinkWritesDeterministicSanitizedEnvelope(t *testing.T) {
	spool := &captureGapSpoolStub{}
	sink, err := NewCaptureGapSink(func() (RelayDurableSpool, error) { return spool, nil })
	if err != nil {
		t.Fatal(err)
	}
	gap := realtime.SequenceGap{ProducerID: "relay-p", SourceID: "relay", SequenceStart: 2, SequenceEnd: 3,
		Reason: "relay_queue_full", From: time.Unix(2, 0), To: time.Unix(3, 0)}
	if err := sink.RecordSequenceGap(context.Background(), gap); err != nil {
		t.Fatal(err)
	}
	if err := sink.RecordSequenceGap(context.Background(), gap); err != nil {
		t.Fatal(err)
	}
	if len(spool.envelopes) != 2 || spool.envelopes[0].EnvelopeID != spool.envelopes[1].EnvelopeID {
		t.Fatalf("envelopes = %#v", spool.envelopes)
	}
	got := spool.envelopes[0]
	if got.Source != runtimeDiagnosticSource || got.Kind != runtimeDiagnosticKind || got.ProducerID != runtimeDiagnosticProducer {
		t.Fatalf("envelope = %#v", got)
	}
	var data usage.DataGap
	if err := json.Unmarshal(got.Payload, &data); err != nil || data.Reason != "relay_queue_full" {
		t.Fatalf("payload = %q, %v", got.Payload, err)
	}
}

type captureGapSpoolStub struct {
	envelopes      []realtime.CaptureEnvelope
	closeFailures  int
	submitFailures int
}

func (spool *captureGapSpoolStub) SubmitDurable(_ context.Context, envelope realtime.CaptureEnvelope) error {
	if spool.submitFailures > 0 {
		spool.submitFailures--
		return errors.New("submit interrupted")
	}
	spool.envelopes = append(spool.envelopes, envelope)
	return nil
}
func (spool *captureGapSpoolStub) Close() error {
	if spool.closeFailures > 0 {
		spool.closeFailures--
		return errors.New("close interrupted")
	}
	return nil
}

func TestCaptureGapSinkCloseFailureUpdatesRetryableHealth(t *testing.T) {
	spool := &captureGapSpoolStub{closeFailures: 1}
	sink, err := NewCaptureGapSink(func() (RelayDurableSpool, error) { return spool, nil })
	if err != nil {
		t.Fatal(err)
	}
	gap := realtime.SequenceGap{ProducerID: "relay-p", SourceID: "relay", SequenceStart: 2, SequenceEnd: 2, Reason: "relay_queue_full"}
	if err := sink.RecordSequenceGap(context.Background(), gap); err == nil {
		t.Fatal("close failure returned nil")
	}
	if got := sink.Health().Project(usage.AgentHealth{}); got.LastError != "capture_gap_spool_close_failed" {
		t.Fatalf("failure health = %#v", got)
	}
	if err := sink.RecordSequenceGap(context.Background(), gap); err != nil {
		t.Fatal(err)
	}
	if got := sink.Health().Project(usage.AgentHealth{}); got.LastError != "" {
		t.Fatalf("retry health = %#v", got)
	}
}

func TestCaptureGapSinkPersistFailureUpdatesRetryableHealth(t *testing.T) {
	spool := &captureGapSpoolStub{submitFailures: 1}
	sink, err := NewCaptureGapSink(func() (RelayDurableSpool, error) { return spool, nil })
	if err != nil {
		t.Fatal(err)
	}
	gap := realtime.SequenceGap{ProducerID: "relay-p", SourceID: "relay", SequenceStart: 2, SequenceEnd: 2, Reason: "relay_queue_full"}
	if err := sink.RecordSequenceGap(context.Background(), gap); err == nil {
		t.Fatal("submit failure returned nil")
	}
	if got := sink.Health().Project(usage.AgentHealth{}); got.LastError != "capture_gap_persist_failed" {
		t.Fatalf("failure health = %#v", got)
	}
	if err := sink.RecordSequenceGap(context.Background(), gap); err != nil {
		t.Fatal(err)
	}
	if got := sink.Health().Project(usage.AgentHealth{}); got.LastError != "" {
		t.Fatalf("retry health = %#v", got)
	}
}
