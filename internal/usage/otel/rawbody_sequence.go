package otel

import (
	"context"

	"cursor/internal/usage/realtime"
)

// RawBodyCursorStore keeps committed dedupe cursors and in-flight sequence leases.
type RawBodyCursorStore interface {
	Contains(context.Context, RawBodyCursor) (bool, error)
	LoadSequence(context.Context, RawBodyCursor) (uint64, bool, error)
	ReserveSequence(context.Context, RawBodyCursor, uint64) (uint64, error)
	Save(context.Context, RawBodyCursor) error
}

type rawBodyCapture struct {
	file     rawBodySnapshot
	cursor   RawBodyCursor
	payload  []byte
	sequence uint64
}

func (watcher *RawBodyWatcher) prepareEnvelope(ctx context.Context, capture rawBodyCapture) (realtime.CaptureEnvelope, string, error) {
	sequence, reason, err := watcher.leaseSequence(ctx, capture.cursor)
	if err != nil {
		return realtime.CaptureEnvelope{}, reason, err
	}
	capture.sequence = sequence
	return watcher.envelope(capture), "", nil
}

func (watcher *RawBodyWatcher) leaseSequence(ctx context.Context, cursor RawBodyCursor) (uint64, string, error) {
	sequence, exists, err := watcher.cursors.LoadSequence(ctx, cursor)
	if err != nil {
		return 0, "sequence_lease_read", err
	}
	if !exists {
		if err := ctx.Err(); err != nil {
			return 0, "", err
		}
		sequence = watcher.sequencer.NextSequence()
		if reason, err := validateRawBodySequence(sequence); err != nil {
			return 0, reason, err
		}
		sequence, err = watcher.cursors.ReserveSequence(ctx, cursor, sequence)
		if err != nil {
			return 0, "sequence_lease_write", err
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, "", err
	}
	reason, err := validateRawBodySequence(sequence)
	return sequence, reason, err
}
