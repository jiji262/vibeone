// Package realtime defines durable, transport-neutral realtime usage capture.
package realtime

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// CaptureEnvelope is the immutable identity and evidence for one observation.
type CaptureEnvelope struct {
	EnvelopeID      string            `json:"envelopeId"`
	ProducerID      string            `json:"producerId"`
	Sequence        uint64            `json:"sequence"`
	Source          string            `json:"source"`
	Kind            string            `json:"kind"`
	SessionID       string            `json:"sessionId,omitempty"`
	RequestID       string            `json:"requestId,omitempty"`
	AttemptID       string            `json:"attemptId,omitempty"`
	OccurredAt      time.Time         `json:"occurredAt"`
	Attributes      map[string]string `json:"attributes,omitempty"`
	Headers         http.Header       `json:"headers,omitempty"`
	Payload         []byte            `json:"payload"`
	ContentType     string            `json:"contentType,omitempty"`
	ContentEncoding string            `json:"contentEncoding,omitempty"`
	Records         []SemanticRecord  `json:"records,omitempty"`
}

// SemanticRecord lets one raw transport envelope yield multiple query facts.
type SemanticRecord struct {
	Kind       string            `json:"kind"`
	SessionID  string            `json:"sessionId,omitempty"`
	RequestID  string            `json:"requestId,omitempty"`
	AttemptID  string            `json:"attemptId,omitempty"`
	OccurredAt time.Time         `json:"occurredAt"`
	Attributes map[string]string `json:"attributes,omitempty"`
}

// RelaySink is the only capture dependency allowed on a Relay request path.
type RelaySink interface {
	TrySubmit(CaptureEnvelope) bool
}

// SequenceGapTracker records non-recoverable producer ranges without I/O.
type SequenceGapTracker interface {
	RecordGap(SequenceGap)
}

// DurableSink confirms only after an envelope is durably captured.
type DurableSink interface {
	SubmitDurable(context.Context, CaptureEnvelope) error
}

// CaptureRecord is the capture-WAL schema. CRC32 covers the envelope payload.
type CaptureRecord struct {
	Envelope CaptureEnvelope `json:"envelope"`
	CRC32    uint32          `json:"crc32"`
}

// TLSSnapshot freezes the exporter TLS inputs at capture time.
type TLSSnapshot struct {
	ServerName         string `json:"serverName,omitempty"`
	InsecureSkipVerify bool   `json:"insecureSkipVerify,omitempty"`
	CABundle           []byte `json:"caBundle,omitempty"`
	ClientCert         []byte `json:"clientCert,omitempty"`
	ClientKey          []byte `json:"clientKey,omitempty"`
}

// FanoutRecord is isolated from CaptureRecord and preserves retry transport.
type FanoutRecord struct {
	FanoutID        string              `json:"fanoutId"`
	Signal          string              `json:"signal"`
	DestinationID   string              `json:"destinationId"`
	Endpoint        string              `json:"endpoint"`
	Protocol        string              `json:"protocol"`
	GRPCMethod      string              `json:"grpcMethod,omitempty"`
	GRPCCompressor  string              `json:"grpcCompressor,omitempty"`
	ContentType     string              `json:"contentType,omitempty"`
	ContentEncoding string              `json:"contentEncoding,omitempty"`
	TLS             TLSSnapshot         `json:"tls"`
	Metadata        map[string][]string `json:"metadata,omitempty"`
	Attempt         uint32              `json:"attempt"`
	NextAttempt     time.Time           `json:"nextAttempt"`
	Body            []byte              `json:"body"`
	Headers         http.Header         `json:"headers,omitempty"`
	CRC32           uint32              `json:"crc32"`
}

// SequenceGap is an exact, irrecoverable producer sequence range.
type SequenceGap struct {
	ProducerID    string    `json:"producerId"`
	SourceID      string    `json:"sourceId"`
	SequenceStart uint64    `json:"sequenceStart"`
	SequenceEnd   uint64    `json:"sequenceEnd"`
	Recoverable   bool      `json:"recoverable"`
	From          time.Time `json:"from"`
	To            time.Time `json:"to"`
	Reason        string    `json:"reason"`
	Exact         bool      `json:"exact"`
}

// RelaySequenceLease is one durable, exclusively claimed producer range.
type RelaySequenceLease struct {
	ProducerID string `json:"producerId"`
	Start      uint64 `json:"start"`
	End        uint64 `json:"end"`
}

// ValidateCaptureEnvelope enforces the exactly-once identity boundary.
func ValidateCaptureEnvelope(envelope CaptureEnvelope) error {
	if envelope.EnvelopeID == "" || envelope.ProducerID == "" || envelope.Sequence == 0 {
		return fmt.Errorf("capture envelope requires envelope, producer, and sequence identity")
	}
	if envelope.Source == "" || envelope.Kind == "" || envelope.OccurredAt.IsZero() {
		return fmt.Errorf("capture envelope requires source, kind, and occurrence time")
	}
	if len(envelope.Payload) > CaptureEnvelopeSizeLimit {
		return fmt.Errorf("%w: payload=%d limit=%d", ErrRecordTooLarge, len(envelope.Payload), CaptureEnvelopeSizeLimit)
	}
	return nil
}
