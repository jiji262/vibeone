package realtime

import (
	"encoding/json"
	"errors"
	"os"
)

var errStateNotCanonical = errors.New("realtime WAL state is not canonical")
var errStateUnsealed = errors.New("realtime WAL canonical state is not sealed")

func (wal *segmentWAL) loadCanonicalIndexLocked(path string) error {
	records, baseOffset, mutations, err := wal.decodeCanonicalState(path)
	if err != nil {
		return err
	}
	snapshot := wal.takeIndexSnapshot()
	wal.resetStateRecords()
	wal.segmentEnds = make(map[string]int64)
	if err := wal.applyCanonicalRecords(records); err != nil {
		wal.restoreIndexSnapshot(snapshot)
		return err
	}
	if err := wal.finishCanonicalLoad(path, baseOffset, mutations); err != nil {
		wal.restoreIndexSnapshot(snapshot)
		return err
	}
	return nil
}

func (wal *segmentWAL) decodeCanonicalState(path string) ([]json.RawMessage, int64, int, error) {
	data, err := wal.readBoundedFile(path, max(wal.diskBudget, int64(maxFramePayload+walFrameOverhead)))
	if err != nil {
		return nil, 0, 0, err
	}
	records, _, err := decodeFrames(data, wal.schema+walStateSchema)
	if err != nil || len(records) == 0 {
		return nil, 0, 0, errors.Join(errStateNotCanonical, err)
	}
	var first walStateOp
	if err := json.Unmarshal(records[0], &first); err != nil || first.Kind != stateReset {
		return nil, 0, 0, errors.Join(errStateNotCanonical, err)
	}
	if !stateRecordsContainKind(records, stateSeal) {
		return nil, 0, 0, errors.Join(errStateNotCanonical, errStateUnsealed)
	}
	baseOffset, mutations, err := wal.stateJournalMetrics(records)
	return records, baseOffset, mutations, err
}

func (wal *segmentWAL) applyCanonicalRecords(records []json.RawMessage) error {
	for _, record := range records {
		if err := wal.applyStateRecord(record, nil); err != nil {
			return err
		}
	}
	return nil
}

func (wal *segmentWAL) finishCanonicalLoad(path string, baseOffset int64, mutations int) error {
	info, err := wal.fileInfo(path)
	if err != nil {
		return err
	}
	wal.statePath, wal.stateOffset, wal.stateBaseOffset, wal.stateInfo = path, info.Size(), baseOffset, info
	wal.noteStateNumber(path)
	wal.mutationOps = mutations
	wal.diskUsed, err = wal.computeDiskUsage()
	if err == nil {
		err = wal.recomputeStaleBytesLocked()
	}
	return err
}

type walIndexSnapshot struct {
	index       map[string]walLocation
	reserved    map[string]int64
	reservedAt  map[string]walLocation
	retries     map[string]walRetryDelta
	segmentEnds map[string]int64
	statePath   string
	stateOffset int64
	stateBase   int64
	stateInfo   os.FileInfo
	diskUsed    int64
	staleBytes  int64
	nextOrder   uint64
	nextState   uint64
	mutationOps int
}

func (wal *segmentWAL) takeIndexSnapshot() walIndexSnapshot {
	return walIndexSnapshot{index: wal.index, reserved: wal.reserved, reservedAt: wal.reservedAt, retries: wal.retries,
		segmentEnds: wal.segmentEnds, statePath: wal.statePath, stateOffset: wal.stateOffset,
		stateBase: wal.stateBaseOffset,
		stateInfo: wal.stateInfo, diskUsed: wal.diskUsed, staleBytes: wal.staleBytes, nextOrder: wal.nextOrder,
		nextState: wal.nextState, mutationOps: wal.mutationOps}
}

func (wal *segmentWAL) restoreIndexSnapshot(snapshot walIndexSnapshot) {
	wal.index, wal.reserved, wal.reservedAt = snapshot.index, snapshot.reserved, snapshot.reservedAt
	wal.retries = snapshot.retries
	wal.segmentEnds, wal.statePath = snapshot.segmentEnds, snapshot.statePath
	wal.stateOffset, wal.diskUsed, wal.staleBytes = snapshot.stateOffset, snapshot.diskUsed, snapshot.staleBytes
	wal.stateBaseOffset = snapshot.stateBase
	wal.stateInfo = snapshot.stateInfo
	wal.nextOrder = snapshot.nextOrder
	wal.nextState, wal.mutationOps = snapshot.nextState, snapshot.mutationOps
}

func (wal *segmentWAL) stateJournalMetricsLocked(path string) (int64, int, error) {
	data, err := wal.readBoundedFile(path, max(wal.diskBudget, int64(maxFramePayload+walFrameOverhead)))
	if err != nil {
		return 0, 0, err
	}
	records, _, err := decodeFrames(data, wal.schema+walStateSchema)
	if err != nil {
		return 0, 0, err
	}
	return wal.stateJournalMetrics(records)
}

func (wal *segmentWAL) stateJournalMetrics(records []json.RawMessage) (int64, int, error) {
	var offset, base int64
	mutations, canonical := 0, recordsStartWithReset(records)
	counting := !canonical
	for _, record := range records {
		operation, length, err := wal.measureStateRecord(record)
		if err != nil {
			return 0, 0, err
		}
		offset += length
		if operation.Kind == stateSeal {
			base, mutations = offset, 0
			counting = true
		} else if counting {
			mutations++
		}
	}
	if canonical && base == 0 {
		return 0, 0, errStateUnsealed
	}
	return base, mutations, nil
}

func (wal *segmentWAL) measureStateRecord(record json.RawMessage) (walStateOp, int64, error) {
	var operation walStateOp
	if err := json.Unmarshal(record, &operation); err != nil {
		return walStateOp{}, 0, err
	}
	frame, err := encodeFrame(wal.schema+walStateSchema, record)
	return operation, int64(len(frame)), err
}

func recordsStartWithReset(records []json.RawMessage) bool {
	if len(records) == 0 {
		return false
	}
	var operation walStateOp
	return json.Unmarshal(records[0], &operation) == nil && operation.Kind == stateReset
}

func stateRecordsContainKind(records []json.RawMessage, kind string) bool {
	for _, record := range records {
		var operation walStateOp
		if json.Unmarshal(record, &operation) == nil && operation.Kind == kind {
			return true
		}
	}
	return false
}
