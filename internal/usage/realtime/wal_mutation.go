package realtime

import (
	"encoding/json"
	"time"
)

func (wal *segmentWAL) appendUnique(record json.RawMessage, id string, _ func(json.RawMessage) (string, error)) error {
	frame, err := encodeFrame(wal.schema, record)
	if err != nil {
		return err
	}
	if err := wal.validateFrameSize(frame); err != nil {
		return err
	}
	wal.mu.Lock()
	defer wal.mu.Unlock()
	lock, err := wal.acquireProcessLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := wal.refreshIndexLocked(); err != nil {
		return err
	}
	if wal.poisoned != nil {
		return wal.poisoned
	}
	if _, exists := wal.index[id]; exists {
		return nil
	}
	return wal.appendNewLocked(id, frame)
}

func (wal *segmentWAL) appendNewLocked(id string, frame []byte) error {
	if err := wal.repairPendingTailLocked(); err != nil {
		return err
	}
	if _, exists := wal.index[id]; exists {
		return nil
	}
	plan, err := wal.planNewAppendLocked(id, int64(len(frame)))
	if err != nil {
		return err
	}
	if err := wal.requireStateCapacity(plan.stateRequired); err != nil {
		return err
	}
	if err := wal.requireCapacity(plan.required, true); err != nil {
		return err
	}
	return wal.commitNewAppendLocked(id, frame, plan)
}

type newAppendPlan struct {
	location                    walLocation
	reserve                     walStateOp
	required, stateRequired     int64
	reservationAlreadyPersisted bool
}

func (wal *segmentWAL) planNewAppendLocked(id string, length int64) (newAppendPlan, error) {
	location, err := wal.planDataAppendLocked(length)
	if err != nil {
		return newAppendPlan{}, err
	}
	putSize, err := wal.putStateSize(id, length)
	if err != nil {
		return newAppendPlan{}, err
	}
	plan := newAppendPlan{location: location, required: length + putSize, stateRequired: putSize}
	_, plan.reservationAlreadyPersisted = wal.reserved[id]
	plan.reserve = reserveStateOperation(id, length, location)
	if !plan.reservationAlreadyPersisted {
		reserveSize, err := wal.stateOperationSize(plan.reserve)
		if err != nil {
			return newAppendPlan{}, err
		}
		plan.required += reserveSize
		plan.stateRequired += reserveSize
	}
	return plan, nil
}

func (wal *segmentWAL) commitNewAppendLocked(id string, frame []byte, plan newAppendPlan) error {
	if !plan.reservationAlreadyPersisted {
		if _, err := wal.appendStateLocked(plan.reserve); err != nil {
			return err
		}
	}
	location, err := wal.appendDataLockedAt(frame, &plan.location)
	if err != nil {
		return err
	}
	wal.nextOrder++
	location.Order = wal.nextOrder
	_, err = wal.appendStateLocked(walStateOp{Kind: statePut, ID: id, Location: &location})
	if wal.staleBytes > 0 {
		wal.enqueueCompactionLocked()
	}
	return err
}

func (wal *segmentWAL) remove(id string, _ func(json.RawMessage) (string, error)) error {
	wal.mu.Lock()
	defer wal.mu.Unlock()
	lock, err := wal.acquireProcessLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := wal.refreshIndexLocked(); err != nil {
		return err
	}
	if wal.poisoned != nil {
		return wal.poisoned
	}
	if err := wal.repairPendingTailLocked(); err != nil {
		return err
	}
	location, exists := wal.index[id]
	if !exists {
		return ErrRecordNotFound
	}
	ackSize, err := wal.stateOperationSize(walStateOp{Kind: stateAck, ID: id})
	if err != nil {
		return err
	}
	if err := wal.requireCapacity(ackSize, false); err != nil {
		return err
	}
	if err := wal.requireStateCapacity(ackSize); err != nil {
		return err
	}
	if _, err := wal.appendStateLocked(walStateOp{Kind: stateAck, ID: id}); err != nil {
		return err
	}
	wal.staleBytes += location.Length
	wal.scheduleCompactionLocked()
	return nil
}

func (wal *segmentWAL) replace(id string, replacement json.RawMessage, _ func(json.RawMessage) (string, error)) error {
	frame, err := encodeFrame(wal.schema, replacement)
	if err != nil {
		return err
	}
	if err := wal.validateFrameSize(frame); err != nil {
		return err
	}
	wal.mu.Lock()
	defer wal.mu.Unlock()
	lock, err := wal.acquireProcessLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := wal.refreshIndexLocked(); err != nil {
		return err
	}
	return wal.replaceLocked(id, frame)
}

func (wal *segmentWAL) replaceLocked(id string, frame []byte) error {
	if wal.poisoned != nil {
		return wal.poisoned
	}
	if err := wal.repairPendingTailLocked(); err != nil {
		return err
	}
	previous, exists := wal.index[id]
	if !exists {
		return ErrRecordNotFound
	}
	putSize, err := wal.putStateSize(id, int64(len(frame)))
	if err != nil {
		return err
	}
	if err := wal.requireCapacity(int64(len(frame))+putSize, true); err != nil {
		return err
	}
	if err := wal.requireStateCapacity(putSize); err != nil {
		return err
	}
	location, err := wal.appendDataLocked(frame)
	if err != nil {
		return err
	}
	wal.nextOrder++
	location.Order = wal.nextOrder
	if _, err := wal.appendStateLocked(walStateOp{Kind: statePut, ID: id, Location: &location}); err != nil {
		return err
	}
	wal.staleBytes += previous.Length
	wal.scheduleCompactionLocked()
	return nil
}

func (wal *segmentWAL) reschedule(id string, attempt uint32, next time.Time) error {
	wal.mu.Lock()
	defer wal.mu.Unlock()
	lock, err := wal.acquireProcessLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := wal.refreshIndexLocked(); err != nil {
		return err
	}
	if wal.poisoned != nil {
		return wal.poisoned
	}
	if err := wal.repairPendingTailLocked(); err != nil {
		return err
	}
	if _, exists := wal.index[id]; !exists {
		return ErrRecordNotFound
	}
	operation := walStateOp{Kind: stateRetry, ID: id, Attempt: &attempt, NextAt: &next}
	size, err := wal.stateOperationSize(operation)
	if err != nil {
		return err
	}
	if err := wal.requireCapacity(size, false); err != nil {
		return err
	}
	if err := wal.requireStateCapacity(size); err != nil {
		return err
	}
	_, err = wal.appendStateLocked(operation)
	wal.scheduleCompactionLocked()
	return err
}

func (wal *segmentWAL) requireCapacity(required int64, preserveMutationReserve bool) error {
	limit := wal.diskBudget - wal.quarantineReserve()
	if preserveMutationReserve {
		limit -= wal.mutationReserve()
	}
	if required <= limit-wal.diskUsed {
		return nil
	}
	reclaimable := wal.staleBytes > 0 || wal.stateDirtyBytes() > 0
	if reclaimable {
		wal.enqueueCompactionLocked()
	}
	return &SpoolCapacityError{Spool: wal.spoolKind, Used: wal.diskUsed, Required: required,
		Limit: limit, Reclaimable: reclaimable}
}

func (wal *segmentWAL) stateCapacityError(used, required, limit int64) *SpoolCapacityError {
	err := &SpoolCapacityError{Spool: wal.spoolKind, Used: used, Required: required, Limit: limit,
		Reclaimable: wal.staleBytes > 0 || wal.stateDirtyBytes() > 0}
	if err.Reclaimable {
		wal.enqueueCompactionLocked()
	}
	return err
}

func (wal *segmentWAL) quarantineReserve() int64 {
	return min(max(WALMutationReserve, wal.maxSegmentSize), wal.diskBudget/2)
}

func (wal *segmentWAL) mutationReserve() int64 {
	return min(WALMutationReserve, wal.diskBudget/4)
}

func (wal *segmentWAL) putStateSize(id string, length int64) (int64, error) {
	location := walLocation{Segment: "00000000000000000000.wal", Offset: int64(^uint64(0) >> 1),
		Length: length, Order: ^uint64(0)}
	return wal.stateOperationSize(walStateOp{Kind: statePut, ID: id, Location: &location})
}
