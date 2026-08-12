package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/realtime"
)

const (
	runtimeGapSource = "runtime"
	runtimeGapAction = "review_local_usage_diagnostics"
)

type DiagnosticGapStore interface {
	RecordDiagnosticGap(context.Context, usage.DataGap) error
}

type RuntimeGapSink struct {
	store  DiagnosticGapStore
	health *RuntimeHealth
	now    func() time.Time
}

func NewRuntimeGapSink(store DiagnosticGapStore, health *RuntimeHealth) (*RuntimeGapSink, error) {
	if store == nil || health == nil {
		return nil, errors.New("runtime gap sink dependencies are required")
	}
	return &RuntimeGapSink{store: store, health: health, now: time.Now}, nil
}
func (sink *RuntimeGapSink) RecordSequenceGap(ctx context.Context, gap realtime.SequenceGap) error {
	data, err := sequenceDiagnosticGap(gap, sink.now())
	if err != nil {
		return err
	}
	return sink.persist(ctx, data)
}
func (sink *RuntimeGapSink) RecordRawBodyGap(ctx context.Context, gap otel.RawBodyGap) error {
	return sink.persist(ctx, rawBodyDiagnosticGap(gap, sink.now()))
}
func (sink *RuntimeGapSink) RawBodyCallback() otel.RawBodyGapCallback {
	return func(ctx context.Context, gap otel.RawBodyGap) {
		if err := sink.RecordRawBodyGap(ctx, gap); err != nil {
			sink.health.setFailure("raw_body_gap_persist_failed")
			return
		}
		sink.health.RecordRawBodyGap()
	}
}
func (sink *RuntimeGapSink) persist(ctx context.Context, gap usage.DataGap) error {
	if ctx == nil {
		ctx = context.Background()
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := sink.store.RecordDiagnosticGap(writeCtx, gap); err != nil {
		sink.health.setFailure("runtime_gap_persist_failed")
		return err
	}
	return nil
}

func sequenceDiagnosticGap(gap realtime.SequenceGap, now time.Time) (usage.DataGap, error) {
	start, err := usage.CheckedSequence(gap.SequenceStart)
	if err != nil && gap.SequenceStart != 0 {
		return usage.DataGap{}, err
	}
	end, err := usage.CheckedSequence(gap.SequenceEnd)
	if err != nil && gap.SequenceEnd != 0 {
		return usage.DataGap{}, err
	}
	at := now.UTC().Truncate(time.Microsecond)
	return usage.DataGap{ID: runtimeGapID("sequence", gap.ProducerID, gap.SourceID, gap.Reason,
		strconv.FormatUint(gap.SequenceStart, 10), strconv.FormatUint(gap.SequenceEnd, 10)),
		SourceID: safeGapCode(gap.SourceID, runtimeGapSource), ProducerID: safeGapCode(gap.ProducerID, ""),
		SequenceStart: start, SequenceEnd: end, Recoverable: gap.Recoverable, Exact: gap.Exact,
		Action: runtimeGapAction, From: gap.From.UTC(), To: gap.To.UTC(),
		Reason: safeGapCode(gap.Reason, "runtime_gap"), RecordedAt: at}, nil
}
func rawBodyDiagnosticGap(gap otel.RawBodyGap, now time.Time) usage.DataGap {
	at := now.UTC().Truncate(time.Microsecond)
	reason := safeGapCode(gap.Reason, "raw_body_gap")
	return usage.DataGap{ID: runtimeGapID("raw", reason, gap.Path), SourceID: runtimeGapSource,
		Recoverable: gap.Recoverable, Action: safeGapCode(gap.Action, runtimeGapAction),
		From: at, To: at, Reason: reason, RecordedAt: at}
}
func runtimeGapID(values ...string) string {
	digest := sha256.New()
	for _, value := range values {
		_, _ = digest.Write([]byte(value))
		_, _ = digest.Write([]byte{0})
	}
	return "runtime-gap-" + hex.EncodeToString(digest.Sum(nil)[:16])
}
func safeGapCode(value, fallback string) string {
	if safeRuntimeCode(value) {
		return value
	}
	return fallback
}
