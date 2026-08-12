package otel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strconv"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
)

func (watcher *RawBodyWatcher) envelope(capture rawBodyCapture) realtime.CaptureEnvelope {
	cursor, file := capture.cursor, capture.file
	key := cursorKey(cursor)
	digest := sha256.Sum256([]byte(key))
	return realtime.CaptureEnvelope{EnvelopeID: "sha256:" + hex.EncodeToString(digest[:]),
		ProducerID: watcher.producerID, Sequence: capture.sequence, Source: usage.SourceClaude,
		Kind: "claude_raw_api_body", OccurredAt: file.modified.UTC(), Payload: capture.payload,
		ContentType: "application/json", Attributes: map[string]string{"path": filepath.ToSlash(file.relative),
			"file_identity": cursor.Identity, "file_size": strconv.FormatInt(cursor.Size, 10), "sha256": cursor.SHA256}}
}

func cursorKey(cursor RawBodyCursor) string {
	return cursor.Identity + "\x00" + cursor.Path + "\x00" + strconv.FormatInt(cursor.Size, 10) + "\x00" + cursor.SHA256
}

func validateRawBodySequence(sequence uint64) (string, error) {
	if sequence == 0 {
		return "producer_sequence_lease_exhausted", errors.New("raw body producer sequence lease exhausted")
	}
	if _, err := usage.CheckedSequence(sequence); err != nil {
		return "producer_sequence_invalid", err
	}
	return "", nil
}

func (watcher *RawBodyWatcher) gap(ctx context.Context, relative, reason string, err error) {
	if watcher.onGap == nil {
		return
	}
	watcher.onGap(ctx, RawBodyGap{Path: safeGapPath(relative), Reason: reason, Recoverable: true,
		Action: "retry the next stable poll", Err: safeGapError(reason, err)})
}
