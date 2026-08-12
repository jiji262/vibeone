package realtime

import (
	"encoding/json"
	"fmt"
)

func stateRecordsContainReset(records []json.RawMessage) (bool, error) {
	for _, record := range records {
		var operation walStateOp
		if err := json.Unmarshal(record, &operation); err != nil {
			return false, err
		}
		if operation.Kind == stateReset {
			return true, nil
		}
	}
	return false, nil
}

func (wal *segmentWAL) applyStateRecord(data json.RawMessage, valid map[string]string) error {
	var operation walStateOp
	if err := json.Unmarshal(data, &operation); err != nil {
		return err
	}
	switch operation.Kind {
	case stateReset:
		wal.resetStateRecords()
	case stateSeal:
		return nil
	case stateReserve:
		wal.applyReserveState(operation)
	case stateAck:
		wal.applyAckState(operation.ID)
	case stateRetry:
		return wal.applyRetryState(operation)
	case statePut:
		wal.applyPutState(operation, valid)
	default:
		return fmt.Errorf("unknown realtime WAL state operation %q", operation.Kind)
	}
	return nil
}

func (wal *segmentWAL) resetStateRecords() {
	wal.index, wal.reserved = make(map[string]walLocation), make(map[string]int64)
	wal.reservedAt = make(map[string]walLocation)
	wal.retries = make(map[string]walRetryDelta)
}

func (wal *segmentWAL) applyReserveState(operation walStateOp) {
	wal.reserved[operation.ID] = operation.Bytes
	if operation.Location != nil {
		wal.reservedAt[operation.ID] = *operation.Location
	}
}

func (wal *segmentWAL) applyAckState(id string) {
	delete(wal.index, id)
	delete(wal.reserved, id)
	delete(wal.reservedAt, id)
	delete(wal.retries, id)
}

func (wal *segmentWAL) applyRetryState(operation walStateOp) error {
	if operation.Attempt == nil || operation.NextAt == nil {
		return fmt.Errorf("incomplete realtime WAL retry state")
	}
	wal.retries[operation.ID] = walRetryDelta{Attempt: *operation.Attempt, NextAttempt: *operation.NextAt, Present: true}
	return nil
}

func (wal *segmentWAL) applyPutState(operation walStateOp, valid map[string]string) {
	if operation.Location == nil || (valid != nil && valid[locationKey(*operation.Location)] != operation.ID) {
		return
	}
	wal.index[operation.ID] = *operation.Location
	wal.noteSegmentEnd(*operation.Location)
	delete(wal.reserved, operation.ID)
	delete(wal.reservedAt, operation.ID)
	wal.nextOrder = max(wal.nextOrder, operation.Location.Order)
}

func (wal *segmentWAL) noteSegmentEnd(location walLocation) {
	end := location.Offset + location.Length
	wal.segmentEnds[location.Segment] = max(wal.segmentEnds[location.Segment], end)
}
