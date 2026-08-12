package otel

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"time"

	"cursor/internal/usage/overlay"
)

const (
	localTokenBytes                = 32
	DefaultAddress                 = "127.0.0.1:18082"
	DefaultTokenHeader             = "X-CursorHub-Usage-Token"
	MaxHTTPWireBytes               = 16 << 20
	MaxHTTPDecodedBytes            = 64 << 20
	GRPCMaxRecvMsgSize             = 16 << 20
	MaxBodyBytes                   = MaxHTTPDecodedBytes // Deprecated: use transport-specific limits.
	defaultFanoutEnqueueTimeout    = 2 * time.Second
	maximumFanoutEnqueueTimeout    = 5 * time.Second
	defaultFanoutDiagnosticTimeout = 250 * time.Millisecond
	maximumFanoutDiagnosticTimeout = 2 * time.Second
)

// Sequencer supplies the durable producer identity allocated by realtime.
type Sequencer interface {
	ProducerID() string
	NextSequence() uint64
}

// ReceiverConfig contains the shared authentication and identity inputs.
type ReceiverConfig struct {
	Token                string
	SourceTokens         map[overlay.Source]string
	TokenHeader          string
	Sequencer            Sequencer
	Fanout               *FanoutPlanner
	Diagnostics          FanoutDiagnosticSink
	FanoutEnqueueTimeout time.Duration
	DiagnosticTimeout    time.Duration
}

// Config preserves the short constructor name for existing callers.
type Config = ReceiverConfig

const (
	FanoutEnqueueFailedAfterCapture   = "fanout_enqueue_failed_after_capture"
	FanoutSourceUnknownAfterCapture   = "fanout_source_unknown_after_capture"
	FanoutSourceAmbiguousAfterCapture = "fanout_source_ambiguous_after_capture"
)

// FanoutDiagnostic is safe to persist: it excludes endpoints, headers, bodies, and errors.
type FanoutDiagnostic struct {
	Code          string    `json:"code"`
	FanoutID      string    `json:"fanoutId,omitempty"`
	DestinationID string    `json:"destinationId,omitempty"`
	Source        string    `json:"source,omitempty"`
	Signal        string    `json:"signal"`
	Protocol      string    `json:"protocol"`
	OccurredAt    time.Time `json:"occurredAt"`
}

// FanoutDiagnosticSink durably persists receiver-side outbox loss diagnostics before returning nil.
// Implementations must honor context cancellation so OTLP acknowledgements remain bounded.
type FanoutDiagnosticSink interface {
	RecordFanoutDiagnostic(context.Context, FanoutDiagnostic) error
}

// GenerateLocalToken creates the private bearer/custom-header token.
func GenerateLocalToken() (string, error) {
	raw := make([]byte, localTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate OTLP token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
