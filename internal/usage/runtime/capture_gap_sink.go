package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
)

const (
	runtimeDiagnosticProducer = "runtime-gap"
	runtimeDiagnosticSource   = "runtime"
	runtimeDiagnosticKind     = "diagnostic_gap"
)

type CaptureGapSink struct {
	open   func() (RelayDurableSpool, error)
	health *RuntimeHealth
}

func NewCaptureGapSink(open func() (RelayDurableSpool, error)) (*CaptureGapSink, error) {
	return NewCaptureGapSinkWithHealth(open, nil)
}
func NewCaptureGapSinkWithHealth(open func() (RelayDurableSpool, error), health *RuntimeHealth) (*CaptureGapSink, error) {
	if open == nil {
		return nil, errors.New("capture gap spool opener is required")
	}
	if health == nil {
		health = NewRuntimeHealth()
	}
	return &CaptureGapSink{open: open, health: health}, nil
}
func (sink *CaptureGapSink) Health() *RuntimeHealth { return sink.health }
func (sink *CaptureGapSink) RecordSequenceGap(ctx context.Context, gap realtime.SequenceGap) (result error) {
	data, err := sequenceDiagnosticGap(gap, time.Now())
	if err != nil {
		return err
	}
	envelope, err := diagnosticGapEnvelope(data)
	if err != nil {
		return err
	}
	spool, err := sink.open()
	if err != nil {
		sink.health.setFailure("capture_gap_persist_failed")
		return err
	}
	defer func() {
		closeErr := spool.Close()
		if closeErr != nil {
			sink.health.setFailure("capture_gap_spool_close_failed")
		} else {
			sink.health.clearFailure("capture_gap_spool_close_failed")
		}
		result = errors.Join(result, closeErr)
	}()
	if ctx == nil {
		ctx = context.Background()
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	result = spool.SubmitDurable(writeCtx, envelope)
	if result == nil {
		sink.health.clearFailure("capture_gap_persist_failed")
	} else {
		sink.health.setFailure("capture_gap_persist_failed")
	}
	return result
}
func diagnosticGapEnvelope(gap usage.DataGap) (realtime.CaptureEnvelope, error) {
	payload, err := json.Marshal(gap)
	if err != nil {
		return realtime.CaptureEnvelope{}, err
	}
	sequence := diagnosticGapSequence(gap.ID)
	return realtime.CaptureEnvelope{EnvelopeID: "diagnostic-" + gap.ID, ProducerID: runtimeDiagnosticProducer,
		Sequence: sequence, Source: runtimeDiagnosticSource, Kind: runtimeDiagnosticKind,
		OccurredAt: gap.RecordedAt.UTC(), Payload: payload, ContentType: "application/json"}, nil
}
func diagnosticGapSequence(id string) uint64 {
	digest := sha256.Sum256([]byte(id))
	return binary.BigEndian.Uint64(digest[:8])%(uint64(^uint64(0)>>1)-1) + 1
}
