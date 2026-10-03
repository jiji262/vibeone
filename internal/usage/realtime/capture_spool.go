package realtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"path/filepath"
	"sync"

	"cursor/internal/appdata"
)

const captureSchema = "vibeone.usage.capture/v1"

// CaptureSpool is the durable capture WAL used by Relay workers and OTLP.
type CaptureSpool struct {
	wal          *segmentWAL
	watermarkMu  sync.Mutex
	watermarkErr error
}

func OpenCaptureSpool(root ...string) (*CaptureSpool, error) {
	if len(root) != 0 {
		return nil, ErrProductionRootOverride
	}
	if err := appdata.EnsureAssistantHome(); err != nil {
		return nil, err
	}
	wal, err := openSecureSegmentWAL(appdata.UsageCaptureSpoolRootPath(), captureSchema, SegmentSizeLimit)
	if err != nil {
		return nil, err
	}
	return newCaptureSpool(wal, CaptureSpoolDiskBudget)
}

func openCaptureSpool(root string, limit int64) (*CaptureSpool, error) {
	return openCaptureSpoolWithBudget(root, limit, testSpoolBudget(limit))
}

// captureSpoolRelativeRoot 返回 capture spool 相对 usage 数据根的路径,
// secure fs 的全部入口都只接受相对路径。
func captureSpoolRelativeRoot() string {
	relative, err := filepath.Rel(appdata.UsageDataRootPath(), appdata.UsageCaptureSpoolRootPath())
	if err != nil {
		return "capture-spool"
	}
	return relative
}

func openCaptureSpoolWithBudget(root string, limit, budget int64) (*CaptureSpool, error) {
	wal, err := openSegmentWAL(root, captureSchema, limit)
	if err != nil {
		return nil, err
	}
	return newCaptureSpool(wal, budget)
}

func newCaptureSpool(wal *segmentWAL, budget int64) (*CaptureSpool, error) {
	if err := wal.initialize(CaptureSpoolKind, budget, captureRecordKey); err != nil {
		return nil, err
	}
	return &CaptureSpool{wal: wal}, nil
}

// SubmitDurable returns only after the record and frame checksums are synced.
func (spool *CaptureSpool) SubmitDurable(ctx context.Context, envelope CaptureEnvelope) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ValidateCaptureEnvelope(envelope); err != nil {
		return err
	}
	envelope.OccurredAt = envelope.OccurredAt.UTC()
	key := captureKey(envelope.ProducerID, envelope.Sequence, envelope.EnvelopeID)
	record, err := encodeCaptureRecord(envelope)
	if err != nil {
		return err
	}
	if err := spool.wal.appendUnique(record, key, captureRecordKey); err != nil {
		return err
	}
	spool.setWatermarkError(markEnvelopeDurablySpooled(envelope))
	return nil
}

// WatermarkError reports producer-state persistence separately from WAL durability.
func (spool *CaptureSpool) WatermarkError() error {
	spool.watermarkMu.Lock()
	defer spool.watermarkMu.Unlock()
	return spool.watermarkErr
}

func (spool *CaptureSpool) setWatermarkError(err error) {
	spool.watermarkMu.Lock()
	spool.watermarkErr = err
	spool.watermarkMu.Unlock()
}

// Replay enumerates durable records without implicitly acknowledging them.
func (spool *CaptureSpool) Replay(ctx context.Context, consume func(context.Context, CaptureEnvelope) error) error {
	return spool.wal.replay(func(data json.RawMessage) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		record, err := decodeCaptureRecord(data)
		if err != nil {
			return err
		}
		return consume(ctx, record.Envelope)
	})
}

// Ack removes one exact composite identity after the agent commits it.
func (spool *CaptureSpool) Ack(producerID string, sequence uint64, envelopeID string) error {
	key := captureKey(producerID, sequence, envelopeID)
	return spool.wal.remove(key, captureRecordKey)
}

func (spool *CaptureSpool) AckEnvelope(envelope CaptureEnvelope) error {
	return spool.Ack(envelope.ProducerID, envelope.Sequence, envelope.EnvelopeID)
}

func (spool *CaptureSpool) Close() error { return spool.wal.close() }

func (spool *CaptureSpool) Root() string { return spool.wal.root }

func (spool *CaptureSpool) PendingCount() (int64, error) { return spool.wal.count() }

func (spool *CaptureSpool) QuarantinedTails() []CorruptTail {
	return spool.wal.QuarantinedTails()
}

func testSpoolBudget(limit int64) int64 {
	return max(8<<20, 2*oversizedSegmentLimit(limit)+(2<<20))
}

func encodeCaptureRecord(envelope CaptureEnvelope) (json.RawMessage, error) {
	envelopeData, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	record := CaptureRecord{Envelope: envelope, CRC32: crc32.ChecksumIEEE(envelopeData)}
	return json.Marshal(record)
}

func decodeCaptureRecord(data json.RawMessage) (CaptureRecord, error) {
	var record CaptureRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return CaptureRecord{}, err
	}
	envelopeData, err := json.Marshal(record.Envelope)
	if err != nil {
		return CaptureRecord{}, err
	}
	if crc32.ChecksumIEEE(envelopeData) != record.CRC32 {
		return CaptureRecord{}, fmt.Errorf("capture record: %w", ErrChecksum)
	}
	return record, nil
}

func captureRecordKey(data json.RawMessage) (string, error) {
	record, err := decodeCaptureRecord(data)
	if err != nil {
		return "", err
	}
	return captureKey(record.Envelope.ProducerID, record.Envelope.Sequence, record.Envelope.EnvelopeID), nil
}

func captureKey(producerID string, sequence uint64, envelopeID string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s", producerID, sequence, envelopeID)))
	return hex.EncodeToString(sum[:])
}
