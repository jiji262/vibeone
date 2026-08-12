package realtime

import (
	"errors"
	"os"
	"path/filepath"
)

func (wal *segmentWAL) appendDataLocked(frame []byte) (walLocation, error) {
	return wal.appendDataLockedAt(frame, nil)
}

func (wal *segmentWAL) appendDataLockedAt(frame []byte, expected *walLocation) (walLocation, error) {
	if wal.poisoned != nil {
		return walLocation{}, wal.poisoned
	}
	if err := wal.openDataAppendLocked(int64(len(frame))); err != nil {
		return walLocation{}, err
	}
	location := walLocation{Segment: filepath.Base(wal.activePath), Offset: wal.activeSize, Length: int64(len(frame))}
	if expected != nil && !samePhysicalLocation(location, *expected) {
		return walLocation{}, errors.New("realtime WAL append location changed while process lock held")
	}
	return wal.writeDataFrameLocked(location, frame)
}

func (wal *segmentWAL) openDataAppendLocked(length int64) error {
	if err := wal.closeActive(); err != nil {
		return err
	}
	if err := wal.reopenActive(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := wal.rotateIfNeeded(length); err != nil {
		return err
	}
	if wal.active == nil {
		if err := wal.createSegment(); err != nil {
			return err
		}
	}
	return nil
}

func (wal *segmentWAL) writeDataFrameLocked(location walLocation, frame []byte) (walLocation, error) {
	if err := writeFull(wal.active, frame); err != nil {
		return walLocation{}, wal.rollbackAppendLocked(location, err)
	}
	wal.activeSize += int64(len(frame))
	if err := wal.active.Sync(); err != nil {
		return walLocation{}, wal.rollbackAppendLocked(location, err)
	}
	wal.diskUsed += int64(len(frame))
	wal.noteSegmentEnd(location)
	return location, wal.closeActive()
}

func (wal *segmentWAL) repairPendingTailLocked() error {
	if err := wal.closeActive(); err != nil {
		return err
	}
	if err := wal.reopenActive(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := wal.closeActive(); err != nil {
		return err
	}
	wal.reserved = make(map[string]int64)
	wal.reservedAt = make(map[string]walLocation)
	wal.scheduleCompactionLocked()
	return nil
}

func reserveStateOperation(id string, length int64, location walLocation) walStateOp {
	return walStateOp{Kind: stateReserve, ID: id, Bytes: length, Location: &location}
}

func (wal *segmentWAL) rollbackAppendLocked(location walLocation, cause error) error {
	path := filepath.Join(wal.root, location.Segment)
	closeErr := wal.closeActive()
	truncateErr := wal.fsTruncate(path, location.Offset)
	if truncateErr == nil {
		wal.segmentEnds[location.Segment] = location.Offset
		wal.diskUsed, _ = wal.computeDiskUsage()
		return errors.Join(cause, closeErr)
	}
	wal.poisoned = errors.Join(cause, closeErr, truncateErr)
	return wal.poisoned
}
