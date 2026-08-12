package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/otel"
)

const (
	fanoutDiagnosticTimeout  = 5 * time.Second
	fanoutDiagnosticSource   = "otel"
	fanoutDiagnosticProducer = "otel-receiver"
	fanoutDiagnosticReason   = "original exporter fanout was not queued after local capture"
	fanoutDiagnosticAction   = "verify the original exporter configuration"
)

type diagnosticGapStore interface {
	RecordDiagnosticGap(context.Context, usage.DataGap) error
}

// PersistentFanoutDiagnosticSink converts receiver diagnostics into sanitized data gaps.
type PersistentFanoutDiagnosticSink struct{ store diagnosticGapStore }

var _ otel.FanoutDiagnosticSink = (*PersistentFanoutDiagnosticSink)(nil)

func NewPersistentFanoutDiagnosticSink(store diagnosticGapStore) (*PersistentFanoutDiagnosticSink, error) {
	if store == nil {
		return nil, errors.New("fanout diagnostic store is required")
	}
	return &PersistentFanoutDiagnosticSink{store: store}, nil
}

func (sink *PersistentFanoutDiagnosticSink) RecordFanoutDiagnostic(
	ctx context.Context,
	diagnostic otel.FanoutDiagnostic,
) error {
	if ctx == nil {
		return errors.New("fanout diagnostic context is required")
	}
	writeCtx, cancel := context.WithTimeout(ctx, fanoutDiagnosticTimeout)
	defer cancel()
	if err := sink.store.RecordDiagnosticGap(writeCtx, diagnosticGap(diagnostic)); err != nil {
		return fmt.Errorf("persist fanout diagnostic: %w", err)
	}
	return nil
}

func diagnosticGap(diagnostic otel.FanoutDiagnostic) usage.DataGap {
	at := diagnostic.OccurredAt.UTC().Truncate(time.Microsecond)
	return usage.DataGap{
		ID: stableFanoutDiagnosticID(diagnostic), SourceID: fanoutDiagnosticSource,
		ProducerID: fanoutDiagnosticProducer, Recoverable: false,
		Action: fanoutDiagnosticAction, From: at, To: at,
		Reason: fanoutDiagnosticReason, RecordedAt: at,
	}
}

func stableFanoutDiagnosticID(diagnostic otel.FanoutDiagnostic) string {
	digest := sha256.New()
	writeHashField(digest, diagnostic.Code)
	writeHashField(digest, diagnostic.FanoutID)
	writeHashField(digest, diagnostic.DestinationID)
	writeHashField(digest, diagnostic.Signal)
	writeHashField(digest, diagnostic.Protocol)
	return "otel-fanout-" + hex.EncodeToString(digest.Sum(nil)[:16])
}

func writeHashField(digest hash.Hash, value string) {
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(value)))
	_, _ = digest.Write(size[:])
	_, _ = digest.Write([]byte(value))
}
