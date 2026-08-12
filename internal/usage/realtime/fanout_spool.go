package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"sync"

	"cursor/internal/appdata"
)

const fanoutSchema = "cursorhub.usage.fanout/v1"

type FanoutCapacityPolicy string

const FanoutDropNewest FanoutCapacityPolicy = "drop_newest"

type FanoutSpoolHealth struct {
	Policy        FanoutCapacityPolicy
	DroppedNewest uint64
	RetryDeferred uint64
}

type FanoutDropError struct {
	FanoutID string
	Cause    *SpoolCapacityError
}

func (err *FanoutDropError) Error() string {
	return fmt.Sprintf("fanout %s dropped: %v", err.FanoutID, err.Cause)
}
func (err *FanoutDropError) Unwrap() error { return err.Cause }

// FanoutSpool stores exporter retries independently from capture records.
type FanoutSpool struct {
	wal      *segmentWAL
	healthMu sync.Mutex
	health   FanoutSpoolHealth
}

func OpenFanoutSpool(root ...string) (*FanoutSpool, error) {
	if len(root) != 0 {
		return nil, ErrProductionRootOverride
	}
	if err := appdata.EnsureAssistantHome(); err != nil {
		return nil, err
	}
	wal, err := openSecureSegmentWAL(appdata.UsageFanoutSpoolRootPath(), fanoutSchema, SegmentSizeLimit)
	if err != nil {
		return nil, err
	}
	return newFanoutSpool(wal, FanoutSpoolDiskBudget)
}

func openFanoutSpool(path string, limit int64) (*FanoutSpool, error) {
	return openFanoutSpoolWithBudget(path, limit, testSpoolBudget(limit))
}

func openFanoutSpoolWithBudget(path string, limit, budget int64) (*FanoutSpool, error) {
	wal, err := openSegmentWAL(path, fanoutSchema, limit)
	if err != nil {
		return nil, err
	}
	return newFanoutSpool(wal, budget)
}

func newFanoutSpool(wal *segmentWAL, budget int64) (*FanoutSpool, error) {
	if err := wal.initialize(FanoutSpoolKind, budget, fanoutRecordID); err != nil {
		return nil, err
	}
	return &FanoutSpool{wal: wal, health: FanoutSpoolHealth{Policy: FanoutDropNewest}}, nil
}

func (spool *FanoutSpool) Append(ctx context.Context, record FanoutRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if record.FanoutID == "" {
		return fmt.Errorf("fanout record requires identity")
	}
	record.NextAttempt = record.NextAttempt.UTC()
	data, err := encodeFanoutRecord(record)
	if err != nil {
		return err
	}
	err = spool.wal.appendUnique(data, record.FanoutID, fanoutRecordID)
	var capacity *SpoolCapacityError
	if errors.As(err, &capacity) {
		if capacity.Reclaimable {
			return capacity
		}
		spool.healthMu.Lock()
		spool.health.DroppedNewest++
		spool.healthMu.Unlock()
		return &FanoutDropError{FanoutID: record.FanoutID, Cause: capacity}
	}
	return err
}

// Replay never acknowledges; the exporter calls Ack only after upstream success.
func (spool *FanoutSpool) Replay(ctx context.Context, consume func(context.Context, FanoutRecord) error) error {
	return spool.wal.replayWithState(func(_ string, data json.RawMessage, retry walRetryDelta) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		record, err := decodeFanoutRecord(data)
		if err != nil {
			return err
		}
		if retry.Present {
			record.Attempt, record.NextAttempt = retry.Attempt, retry.NextAttempt
		}
		return consume(ctx, record)
	})
}

func (spool *FanoutSpool) Ack(fanoutID string) error {
	return spool.wal.remove(fanoutID, fanoutRecordID)
}

// Reschedule persists Attempt and NextAttempt; the appended payload remains immutable.
func (spool *FanoutSpool) Reschedule(ctx context.Context, record FanoutRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if record.FanoutID == "" {
		return fmt.Errorf("fanout record requires identity")
	}
	record.NextAttempt = record.NextAttempt.UTC()
	err := spool.wal.reschedule(record.FanoutID, record.Attempt, record.NextAttempt)
	var capacity *SpoolCapacityError
	if errors.As(err, &capacity) {
		spool.healthMu.Lock()
		spool.health.RetryDeferred++
		spool.healthMu.Unlock()
	}
	return err
}

func (spool *FanoutSpool) Close() error { return spool.wal.close() }

func (spool *FanoutSpool) Root() string { return spool.wal.root }

func (spool *FanoutSpool) PendingCount() (int64, error) { return spool.wal.count() }

func (spool *FanoutSpool) QuarantinedTails() []CorruptTail { return spool.wal.QuarantinedTails() }

func (spool *FanoutSpool) Health() FanoutSpoolHealth {
	spool.healthMu.Lock()
	defer spool.healthMu.Unlock()
	return spool.health
}

func encodeFanoutRecord(record FanoutRecord) (json.RawMessage, error) {
	record.CRC32 = 0
	payload, err := json.Marshal(record)
	if err != nil {
		return nil, err
	}
	record.CRC32 = crc32.ChecksumIEEE(payload)
	return json.Marshal(record)
}

func decodeFanoutRecord(data json.RawMessage) (FanoutRecord, error) {
	var record FanoutRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return FanoutRecord{}, err
	}
	want := record.CRC32
	record.CRC32 = 0
	payload, err := json.Marshal(record)
	if err != nil {
		return FanoutRecord{}, err
	}
	if crc32.ChecksumIEEE(payload) != want {
		return FanoutRecord{}, fmt.Errorf("fanout record: %w", ErrChecksum)
	}
	record.CRC32 = want
	return record, nil
}

func fanoutRecordID(data json.RawMessage) (string, error) {
	record, err := decodeFanoutRecord(data)
	if err != nil {
		return "", err
	}
	return record.FanoutID, nil
}
