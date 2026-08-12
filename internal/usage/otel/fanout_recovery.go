package otel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"cursor/internal/usage/realtime"

	"google.golang.org/protobuf/proto"
)

// ErrFanoutCaptureInvalid marks a durable capture that cannot be replayed.
var ErrFanoutCaptureInvalid = errors.New("fanout captured envelope is invalid")

// ErrFanoutSnapshotUnavailable keeps replay pending until the capture-time
// exporter snapshot can be resolved. It is a retryable recovery error.
var ErrFanoutSnapshotUnavailable = errors.New("fanout capture-time exporter snapshot is unavailable")

// FanoutEnsureDisposition tells replay whether the capture may be acknowledged.
type FanoutEnsureDisposition string

const (
	FanoutEnsureSucceeded FanoutEnsureDisposition = "succeeded"
	FanoutEnsureTerminal  FanoutEnsureDisposition = "terminal"
	FanoutEnsureRetryable FanoutEnsureDisposition = "retryable"
)

// ClassifyFanoutEnsureError separates terminal capture/source defects from
// retryable outbox, capacity, context, and storage failures.
func ClassifyFanoutEnsureError(err error) FanoutEnsureDisposition {
	if err == nil {
		return FanoutEnsureSucceeded
	}
	if errors.Is(err, ErrFanoutCaptureInvalid) || errors.Is(err, ErrFanoutSourceUnknown) ||
		errors.Is(err, ErrFanoutSourceAmbiguous) {
		return FanoutEnsureTerminal
	}
	return FanoutEnsureRetryable
}

// EnsureEnvelope idempotently reconstructs the original exporter outbox entry
// from a durably replayed capture. The appender de-duplicates its stable FanoutID.
func (planner *FanoutPlanner) EnsureEnvelope(
	ctx context.Context,
	envelope realtime.CaptureEnvelope,
) (realtime.FanoutRecord, error) {
	if envelope.Attributes[FanoutSnapshotAttribute] == "" ||
		envelope.Attributes[FanoutSnapshotAttribute] != planner.SnapshotID() {
		return realtime.FanoutRecord{}, ErrFanoutSnapshotUnavailable
	}
	signal, err := signalFromEnvelope(envelope)
	if err != nil {
		return realtime.FanoutRecord{}, err
	}
	message, _ := exportMessages(signal)
	if envelope.Attributes[fanoutReencodedAttribute] == "true" {
		if err := proto.Unmarshal(envelope.Payload, message); err != nil {
			return realtime.FanoutRecord{}, invalidCapture("decode gRPC protobuf")
		}
		return planner.AppendGRPC(ctx, signal, envelope, message)
	}
	if err := decodeCapturedHTTP(envelope, message); err != nil {
		return realtime.FanoutRecord{}, err
	}
	return planner.AppendHTTP(ctx, signal, envelope, message)
}

func decodeCapturedHTTP(envelope realtime.CaptureEnvelope, message proto.Message) error {
	contentType := envelope.ContentType
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/x-protobuf"
	}
	mediaType, err := parseHTTPContentType(contentType)
	if err != nil {
		return invalidCapture("decode HTTP content type")
	}
	_, decoded, err := readEntity(io.NopCloser(bytes.NewReader(envelope.Payload)), envelope.ContentEncoding)
	if err != nil {
		return invalidCapture("decode HTTP entity")
	}
	if err := unmarshalHTTP(decoded, mediaType, message); err != nil {
		return invalidCapture("decode HTTP payload")
	}
	return nil
}

func signalFromEnvelope(envelope realtime.CaptureEnvelope) (Signal, error) {
	if signal, ok := parseFanoutSignal(envelope.Attributes[FanoutSignalAttribute]); ok {
		return signal, nil
	}
	if signal, ok := signalFromKind(envelope.Kind); ok {
		return signal, nil
	}
	for _, record := range envelope.Records {
		if signal, ok := signalFromKind(record.Kind); ok {
			return signal, nil
		}
	}
	return "", invalidCapture("signal unavailable")
}

func invalidCapture(reason string) error {
	return fmt.Errorf("%w: %s", ErrFanoutCaptureInvalid, reason)
}

func parseFanoutSignal(value string) (Signal, bool) {
	signal := Signal(strings.ToLower(strings.TrimSpace(value)))
	switch signal {
	case SignalLogs, SignalTraces, SignalMetrics:
		return signal, true
	default:
		return "", false
	}
}

func signalFromKind(kind string) (Signal, bool) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "otel_log":
		return SignalLogs, true
	case "otel_span":
		return SignalTraces, true
	case "otel_metric":
		return SignalMetrics, true
	default:
		return "", false
	}
}
