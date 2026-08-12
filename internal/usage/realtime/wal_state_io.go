package realtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func (wal *segmentWAL) appendStateLocked(operation walStateOp) (int64, error) {
	record, frame, err := wal.encodeStateOperation(operation)
	if err != nil {
		return 0, err
	}
	if wal.stateOffset+int64(len(frame)) > wal.quarantineReserve() {
		return 0, wal.stateCapacityError(wal.stateOffset, int64(len(frame)), wal.quarantineReserve())
	}
	file, err := wal.fsOpen(wal.statePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, err
	}
	if err := writeFull(file, frame); err != nil {
		return 0, wal.rollbackStateAppend(file, err)
	}
	if err := file.Sync(); err != nil {
		return 0, wal.rollbackStateAppend(file, err)
	}
	if err := file.Close(); err != nil {
		return 0, err
	}
	wal.stateOffset += int64(len(frame))
	wal.diskUsed += int64(len(frame))
	wal.mutationOps++
	if err := wal.applyStateRecord(record, nil); err != nil {
		return 0, err
	}
	return int64(len(frame)), wal.refreshStateMetadataLocked()
}

func (wal *segmentWAL) rollbackStateAppend(file *os.File, cause error) error {
	closeErr := file.Close()
	truncateErr := wal.fsTruncate(wal.statePath, wal.stateOffset)
	if truncateErr == nil {
		wal.diskUsed, _ = wal.computeDiskUsage()
		return errors.Join(cause, closeErr)
	}
	wal.poisoned = errors.Join(cause, closeErr, truncateErr)
	return wal.poisoned
}

func (wal *segmentWAL) requireStateCapacity(required int64) error {
	if required <= wal.stateAdmissionLimit()-wal.stateOffset {
		return nil
	}
	return wal.stateCapacityError(wal.stateOffset, required, wal.stateAdmissionLimit())
}

func (wal *segmentWAL) requireStatePhysicalCapacity(required int64) error {
	if required <= wal.quarantineReserve()-wal.stateOffset {
		return nil
	}
	return wal.stateCapacityError(wal.stateOffset, required, wal.quarantineReserve())
}

func (wal *segmentWAL) stateAdmissionLimit() int64 {
	return wal.quarantineReserve() - wal.mutationReserve()
}

func (wal *segmentWAL) encodeStateOperation(operation walStateOp) ([]byte, []byte, error) {
	record, err := json.Marshal(operation)
	if err != nil {
		return nil, nil, err
	}
	frame, err := encodeFrame(wal.schema+walStateSchema, record)
	return record, frame, err
}

func (wal *segmentWAL) stateOperationSize(operation walStateOp) (int64, error) {
	_, frame, err := wal.encodeStateOperation(operation)
	return int64(len(frame)), err
}

func (wal *segmentWAL) createStateFileLocked() error {
	wal.nextState++
	wal.statePath = filepath.Join(wal.root, fmt.Sprintf("%020d%s", wal.nextState, walStateSuffix))
	file, err := wal.fsOpen(wal.statePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := syncClose(file); err != nil {
		return err
	}
	wal.stateOffset = 0
	wal.stateBaseOffset = 0
	wal.mutationOps = 0
	return wal.fsSyncRoot()
}

func retryStateOperation(id string, retry walRetryDelta) walStateOp {
	attempt, next := retry.Attempt, retry.NextAttempt
	return walStateOp{Kind: stateRetry, ID: id, Attempt: &attempt, NextAt: &next}
}
