package realtime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

func (wal *segmentWAL) scheduleCompactionLocked() {
	threshold := wal.compactAfterOps > 0 && wal.mutationOps >= wal.compactAfterOps
	threshold = threshold || wal.stateDirtyBytes() >= wal.mutationReserve()/2
	if !threshold && wal.staleBytes < wal.mutationReserve()/2 {
		return
	}
	wal.enqueueCompactionLocked()
}

func (wal *segmentWAL) enqueueCompactionLocked() {
	select {
	case wal.compactCh <- struct{}{}:
	default:
	}
}

func (wal *segmentWAL) compactionLoop() {
	defer wal.compactWG.Done()
	for {
		select {
		case <-wal.compactCh:
			_ = wal.compact()
		case <-wal.stopCh:
			return
		}
	}
}

func (wal *segmentWAL) compact() error {
	wal.replayMu.Lock()
	defer wal.replayMu.Unlock()
	wal.mu.Lock()
	defer wal.mu.Unlock()
	lock, err := wal.acquireProcessLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	return wal.compactLocked()
}

func (wal *segmentWAL) compactLocked() error {
	if err := wal.refreshIndexLocked(); err != nil {
		return err
	}
	if err := wal.repairPendingTailLocked(); err != nil {
		return err
	}
	if wal.mutationOps == 0 && wal.staleBytes == 0 && wal.stateDirtyBytes() == 0 {
		return nil
	}
	if err := wal.closeActive(); err != nil {
		return err
	}
	return wal.compactCurrentStateLocked()
}

func (wal *segmentWAL) compactCurrentStateLocked() error {
	if wal.staleBytes > 0 {
		if err := wal.rotateStateForMoveLocked(); err != nil {
			return err
		}
		if err := wal.compactDataLocked(); err != nil {
			return err
		}
		if err := wal.recomputeStaleBytesLocked(); err != nil {
			return err
		}
	}
	if wal.staleBytes == 0 {
		rotated, err := wal.rotateStateLocked()
		if err != nil {
			return err
		}
		if rotated {
			wal.mutationOps = 0
		}
	}
	wal.compactions.Add(1)
	diskUsed, err := wal.computeDiskUsage()
	if err != nil {
		return err
	}
	wal.diskUsed = diskUsed
	return wal.recomputeStaleBytesLocked()
}

func (wal *segmentWAL) compactDataLocked() error {
	paths, err := wal.segmentPaths()
	if err != nil {
		return err
	}
	active := wal.activeBySegment()
	for _, path := range paths {
		records, readErr := wal.readLocatedSegment(path, true)
		if readErr != nil {
			return readErr
		}
		entries := active[filepath.Base(path)]
		if len(entries) == len(records) {
			continue
		}
		if len(entries) > 0 {
			moved, err := wal.moveActiveRecordsLocked(entries)
			if err != nil {
				return err
			}
			if !moved {
				continue
			}
		}
		if err := wal.removeSizedFileLocked(path); err != nil {
			return err
		}
		delete(wal.segmentEnds, filepath.Base(path))
	}
	return wal.fsSyncRoot()
}

func (wal *segmentWAL) activeBySegment() map[string][]walIndexEntry {
	result := make(map[string][]walIndexEntry)
	for id, location := range wal.index {
		result[location.Segment] = append(result[location.Segment], walIndexEntry{id: id, location: location})
	}
	for segment := range result {
		sort.Slice(result[segment], func(i, j int) bool {
			return result[segment][i].location.Offset < result[segment][j].location.Offset
		})
	}
	return result
}

func (wal *segmentWAL) moveActiveRecordsLocked(entries []walIndexEntry) (bool, error) {
	records, required, stateRequired, err := wal.collectActiveRecords(entries)
	if err != nil {
		return false, err
	}
	if required > wal.mutationReserve() || required > wal.diskBudget-wal.diskUsed {
		return false, nil
	}
	if err := wal.requireStatePhysicalCapacity(stateRequired); err != nil {
		return false, err
	}
	locations, err := wal.writeCompactedSegmentLocked(records, entries)
	if err != nil {
		return false, err
	}
	for index, entry := range entries {
		location := locations[index]
		if _, err := wal.appendStateLocked(walStateOp{Kind: statePut, ID: entry.id, Location: &location}); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (wal *segmentWAL) collectActiveRecords(entries []walIndexEntry) ([]json.RawMessage, int64, int64, error) {
	records := make([]json.RawMessage, 0, len(entries))
	var required, stateRequired int64
	for _, entry := range entries {
		record, err := wal.readLocation(entry.location)
		if err != nil {
			return nil, 0, 0, err
		}
		frame, err := encodeFrame(wal.schema, record)
		if err != nil {
			return nil, 0, 0, err
		}
		stateSize, err := wal.putStateSize(entry.id, int64(len(frame)))
		if err != nil {
			return nil, 0, 0, err
		}
		records = append(records, record)
		required += int64(len(frame)) + stateSize
		stateRequired += stateSize
	}
	return records, required, stateRequired, nil
}

func (wal *segmentWAL) writeCompactedSegmentLocked(records []json.RawMessage, entries []walIndexEntry) ([]walLocation, error) {
	wal.nextSegment++
	path := filepath.Join(wal.root, fmt.Sprintf("%020d.wal", wal.nextSegment))
	file, err := wal.fsOpen(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if wal.compactionWriteHook != nil {
		if err := wal.compactionWriteHook(); err != nil {
			return nil, wal.discardCompactionFileLocked(path, file, err)
		}
	}
	locations := make([]walLocation, 0, len(records))
	var offset int64
	for index, record := range records {
		frame, encodeErr := encodeFrame(wal.schema, record)
		if encodeErr != nil {
			return nil, wal.discardCompactionFileLocked(path, file, encodeErr)
		}
		if err := writeFull(file, frame); err != nil {
			return nil, wal.discardCompactionFileLocked(path, file, err)
		}
		locations = append(locations, walLocation{Segment: filepath.Base(path), Offset: offset,
			Length: int64(len(frame)), Order: entries[index].location.Order})
		offset += int64(len(frame))
	}
	if err := syncClose(file); err != nil {
		return nil, wal.discardCompactionFileLocked(path, nil, err)
	}
	if err := wal.fsSyncRoot(); err != nil {
		return nil, wal.discardCompactionFileLocked(path, nil, err)
	}
	wal.diskUsed += offset
	for _, location := range locations {
		wal.noteSegmentEnd(location)
	}
	return locations, nil
}

func (wal *segmentWAL) stateDirtyBytes() int64 {
	return max(int64(0), wal.stateOffset-wal.stateBaseOffset)
}

func (wal *segmentWAL) rotateStateForMoveLocked() error {
	if wal.quarantineReserve()-wal.stateOffset >= wal.mutationReserve() {
		return nil
	}
	rotated, err := wal.rotateStateLocked()
	if err != nil || rotated {
		return err
	}
	return wal.requireStatePhysicalCapacity(wal.mutationReserve())
}
