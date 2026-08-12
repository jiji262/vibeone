package realtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"cursor/internal/usage"
)

const (
	runtimeDiagnosticSource   = "runtime"
	runtimeDiagnosticKind     = "diagnostic_gap"
	runtimeDiagnosticProducer = "runtime-gap"
	diagnosticGapContentType  = "application/json"
	diagnosticGapMaxPayload   = 16 << 10
)

// DiagnosticGapRecorder persists already-sanitized durable capture diagnostics.
type DiagnosticGapRecorder interface {
	RecordDiagnosticGap(context.Context, usage.DataGap) error
}

func isDiagnosticGapEnvelope(envelope CaptureEnvelope) bool {
	return envelope.Source == runtimeDiagnosticSource && envelope.Kind == runtimeDiagnosticKind
}

func (adapter *Adapter) ingestDiagnosticGap(ctx context.Context, envelope CaptureEnvelope) error {
	gap, err := decodeDiagnosticGapEnvelope(envelope)
	if err != nil {
		return err
	}
	if adapter.diagnosticGaps == nil {
		return errors.New("realtime diagnostic gap recorder is unavailable")
	}
	key := captureKey(envelope.ProducerID, envelope.Sequence, envelope.EnvelopeID)
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	if _, exists := adapter.seen[key]; exists {
		return nil
	}
	if err := adapter.diagnosticGaps.RecordDiagnosticGap(ctx, gap); err != nil {
		return errors.New("realtime diagnostic gap persistence failed")
	}
	adapter.rememberIdentity(key)
	return nil
}

func decodeDiagnosticGapEnvelope(envelope CaptureEnvelope) (usage.DataGap, error) {
	if err := ValidateCaptureEnvelope(envelope); err != nil {
		return usage.DataGap{}, err
	}
	if envelope.ProducerID != runtimeDiagnosticProducer || envelope.ContentType != diagnosticGapContentType ||
		envelope.ContentEncoding != "" || len(envelope.Headers) != 0 {
		return usage.DataGap{}, errors.New("invalid runtime diagnostic envelope")
	}
	gap, err := decodeDiagnosticGap(envelope.Payload)
	if err != nil {
		return usage.DataGap{}, err
	}
	if envelope.EnvelopeID != "diagnostic-"+gap.ID || !envelope.OccurredAt.UTC().Equal(gap.RecordedAt) {
		return usage.DataGap{}, errors.New("invalid runtime diagnostic envelope")
	}
	return gap, nil
}

func decodeDiagnosticGap(payload []byte) (usage.DataGap, error) {
	if len(payload) == 0 || len(payload) > diagnosticGapMaxPayload {
		return usage.DataGap{}, errors.New("invalid runtime diagnostic payload")
	}
	var gap usage.DataGap
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&gap); err != nil {
		return usage.DataGap{}, errors.New("invalid runtime diagnostic payload")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return usage.DataGap{}, errors.New("invalid runtime diagnostic payload")
	}
	canonical, err := json.Marshal(gap)
	if err != nil || !bytes.Equal(canonical, payload) || !validDiagnosticGap(gap) {
		return usage.DataGap{}, errors.New("invalid runtime diagnostic payload")
	}
	return gap, nil
}

func validDiagnosticGap(gap usage.DataGap) bool {
	if !validGapCode(gap.ID) || !validGapCode(gap.SourceID) || !validOptionalGapCode(gap.ProducerID) ||
		!validGapCode(gap.Action) || !validGapCode(gap.Reason) || gap.SequenceStart < 0 || gap.SequenceEnd < 0 {
		return false
	}
	if gap.SequenceStart != 0 && gap.SequenceEnd != 0 && gap.SequenceStart > gap.SequenceEnd {
		return false
	}
	if gap.RecordedAt.IsZero() || gap.RecordedAt.Location() != time.UTC {
		return false
	}
	if gap.From.IsZero() != gap.To.IsZero() || (gap.From.Location() != time.UTC && !gap.From.IsZero()) ||
		(gap.To.Location() != time.UTC && !gap.To.IsZero()) {
		return false
	}
	return gap.From.IsZero() || !gap.From.After(gap.To)
}

func validOptionalGapCode(value string) bool { return value == "" || validGapCode(value) }

func validGapCode(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') && (character < '0' || character > '9') &&
			character != '_' && character != '-' {
			return false
		}
	}
	return true
}
